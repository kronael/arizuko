package routd

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/retry"
	apiv1 "github.com/kronael/arizuko/routd/api/v1"
	"github.com/kronael/arizuko/routd/turn"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

func transientFact(err error) error {
	return &retry.Error{Failure: retry.Failure{Kind: "transient"}, Err: err}
}

// A failed terminal edit retries the persisted completion outcome at run return.
func TestCompletionProgressRetryPreservesOutcome(t *testing.T) {
	for _, mode := range []string{"continued silence", "timeout", "delivered", "social"} {
		t.Run(mode, func(t *testing.T) {
			db, srv, _ := newTestRoutd(t)
			dl := &recChannel{}
			srv.channels = dl
			srv.loop.channels = dl
			if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
				t.Fatal(err)
			}
			doSetRoutes(t, db, []core.Route{{Match: "platform=slack", Target: "demo"}})
			srv.loop.runner = runnerFn(func(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
				if err := srv.mcpSubmitStatus(req.TurnID, "working"); err != nil {
					return runedv1.RunOutcome{}, err
				}
				if mode == "continued silence" {
					check, err := srv.mcpCheckTurn(req.TurnID)
					if err != nil || check.Nudge == "" {
						t.Fatalf("first Stop check=%+v err=%v", check, err)
					}
				}
				if mode == "delivered" {
					srv.replyForTest(t, req.TurnID, testTurnChat(db, req.TurnID), "answer")
				}
				if mode == "social" {
					bound := turnMCP{folder: "demo", chatJID: testTurnChat(db, req.TurnID), turnID: req.TurnID, trigger: req.TriggerSender}
					if err := srv.buildRoutdFns(bound).Like(testTurnChat(db, req.TurnID), "p9", "👍"); err != nil {
						return runedv1.RunOutcome{}, err
					}
				}
				if mode == "delivered" || mode == "social" || mode == "timeout" {
					dl.deleteErr = transientFact(errors.New("transient delete failed"))
				} else {
					dl.editErr = transientFact(errors.New("transient edit failed"))
				}
				ack, err := srv.recordTurnResult(req.TurnID, apiv1.TurnResult{
					TurnID: req.TurnID, Status: "success", TimedOut: mode == "timeout",
				})
				if err != nil || ack.Nudge != "" {
					t.Fatalf("completion ack=%+v err=%v", ack, err)
				}
				rows := statusRows(t, db, testTurnChat(db, req.TurnID))
				failed := mode != "delivered" && mode != "social"
				if mode == "timeout" {
					current, _ := turns.TurnContextOf(db.Store, req.TurnID)
					if current.State != schema.TurnRunning || len(rows) != 1 ||
						rows[0].StatusPhase != "progress" || len(dl.edits) != 0 || len(dl.deletes) != 0 {
						t.Fatalf("checkpoint closed before run return: turn=%+v rows=%+v", current, rows)
					}
					return runedv1.RunOutcome{RunID: "completion-run", Outcome: runedv1.OutcomeOK}, nil
				}
				if len(rows) != 1 || (failed && (rows[0].StatusPhase != "final" || len(dl.edits) != 1)) || (!failed && (rows[0].StatusPhase != "cleared" || len(dl.deletes) != 1)) {
					t.Fatalf("completion operation lost: rows=%+v deletes=%+v edits=%+v", rows, dl.deletes, dl.edits)
				}
				dl.deleteErr = nil
				dl.editErr = nil
				return runedv1.RunOutcome{RunID: "completion-run", Outcome: runedv1.OutcomeOK}, nil
			})
			if err := db.PutMessage(core.Message{
				ID: "t1", ChatJID: progressJID, Sender: "human", Verb: "mention",
				Content: "request", Timestamp: time.Now(),
			}); err != nil {
				t.Fatal(err)
			}
			if err := srv.loop.processGroupMessages(progressJID); err != nil {
				t.Fatal(err)
			}
			dl.deleteErr = nil
			dl.editErr = nil
			srv.loop.maybeRetryOutbound(time.Now().Add(time.Hour))
			wantMark, wantStatus, wantFailure := turn.RenderStatus(turn.Status{Phase: "silent"}), "error", turn.RenderStatus(turn.Status{Phase: "silent"})
			if mode == "timeout" {
				wantMark, wantStatus, wantFailure = "✓ working", "checkpoint", ""
			}
			if mode == "delivered" || mode == "social" {
				wantMark, wantStatus, wantFailure = "✓ working", "success", ""
			}
			result, err := turns.GetTurnResult(db.Store, "demo", "t1")
			if err != nil || result.Status != wantStatus || turns.TurnFailure(db.Store, "demo", "t1") != wantFailure {
				t.Fatalf("persisted completion=%+v failure=%q err=%v", result, turns.TurnFailure(db.Store, "demo", "t1"), err)
			}
			rows := statusRows(t, db, progressJID)
			failed := mode == "continued silence"
			if len(rows) != 1 || rows[0].Content != wantMark || (failed && (len(dl.edits) != 2 || len(dl.deletes) != 0)) || (!failed && len(dl.deletes) != 2) {
				t.Fatalf("run return lost terminal outcome: want=%q rows=%+v deletes=%+v", wantMark, rows, dl.deletes)
			}
		})
	}
}

type failedCompletionRead struct {
	objstore.Store
	err error
}

func (s failedCompletionRead) Query(ctx context.Context, q objstore.Query) ([]objstore.Item, error) {
	if q.Entity == schema.TurnResults {
		return nil, s.err
	}
	return s.Store.Query(ctx, q)
}

// A failed result lookup leaves completion undecided and the inbound queued.
func TestCompletionReadFailureDoesNotFinishTurn(t *testing.T) {
	db, srv, _ := newTestRoutd(t)
	wantErr := errors.New("completion read unavailable")
	db.setRaw(failedCompletionRead{Store: db.Obj(), err: wantErr})
	dl := &recChannel{}
	srv.channels = dl
	srv.loop.channels = dl
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	doSetRoutes(t, db, []core.Route{{Match: "platform=slack", Target: "demo"}})
	srv.loop.runner = runnerFn(func(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
		if err := srv.mcpSubmitStatus(req.TurnID, "working"); err != nil {
			return runedv1.RunOutcome{}, err
		}
		return runedv1.RunOutcome{RunID: "completion-run", Outcome: runedv1.OutcomeOK}, nil
	})
	if err := db.PutMessage(core.Message{
		ID: "t1", ChatJID: progressJID, Sender: "human", Verb: "mention",
		Content: "request", Timestamp: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := srv.loop.processGroupMessages(progressJID); !errors.Is(err, wantErr) {
		t.Fatalf("completion read error=%v, want %v", err, wantErr)
	}
	turn, _ := turns.TurnContextOf(db.Store, "t1")
	rows := statusRows(t, db, progressJID)
	if turn.State != schema.TurnRunning || db.GetAgentCursor(progressJID) != "" ||
		len(dl.deletes) != 0 || len(rows) != 1 || rows[0].Content != "⏳ working" {
		t.Fatalf("failed lookup completed the turn: turn=%+v rows=%+v deletes=%+v", turn, rows, dl.deletes)
	}
}
