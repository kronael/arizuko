package routd

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/routd/turn"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

func deferredFixture(t *testing.T) (*DB, *Loop, *recRunner, turns.TurnContext, time.Time) {
	t.Helper()
	db, loop, runner := recLoop(t)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 9, 10, 0, 0, 0, time.UTC)
	loop.q.SetClock(func() time.Time { return now })
	input := core.Message{ID: "saved", ChatJID: "web:demo", Sender: "user",
		Content: "saved question", Timestamp: now}
	ambient := core.Message{ID: "ambient", ChatJID: input.ChatJID, Sender: "other",
		Content: "saved context", Timestamp: now.Add(-time.Second)}
	for _, msg := range []core.Message{ambient, input} {
		if err := db.PutMessage(msg); err != nil {
			t.Fatal(err)
		}
	}
	keys, _ := turn.MessageKeys([]core.Message{input})
	contextKeys, _ := turn.MessageKeys([]core.Message{ambient})
	tc := turns.TurnContext{TurnID: input.ID, ChatJID: input.ChatJID, Folder: "demo",
		Topic: "bound-topic", Trigger: "bound-sender", ReturnTo: "web:return",
		InputLast: messages.MessageCursor(input), InputKeys: keys, AmbientKeys: contextKeys,
		NextAttemptAt: now.Add(time.Minute)}
	if ok, err := turns.SavePendingTurn(context.Background(), db.Store, tc, ""); err != nil || !ok {
		t.Fatalf("save: %v %v", ok, err)
	}
	tc, _ = turns.TurnContextOf(db.Store, tc.TurnID)
	return db, loop, runner, tc, now
}

func TestTurnControlSavedReplay(t *testing.T) {
	db, loop, runner, tc, now := deferredFixture(t)
	if ok, err := turns.ClaimDeferredTurn(t.Context(), db.Store, tc, "failed", tc.NextAttemptAt); err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}
	tc, _ = turns.TurnContextOf(db.Store, tc.TurnID)
	tc.NextAttemptAt = now.Add(2 * time.Minute)
	if ok, err := turns.DeferTurn(t.Context(), db.Store, turns.DeferredTurn{Turn: tc, PriorCursor: tc.InputLast}); err != nil || !ok {
		t.Fatalf("defer: %v %v", ok, err)
	}
	tc, _ = turns.TurnContextOf(db.Store, tc.TurnID)
	if err := loop.replay(tc.TurnID); err != nil || len(runner.runs) != 0 {
		t.Fatalf("early replay: runs=%d err=%v", len(runner.runs), err)
	}
	doSetRoutes(t, db, []core.Route{{Match: "platform=web", Target: "other"}})
	loop.pendingElevation.Store(tc.TurnID, struct{}{})
	now = tc.NextAttemptAt
	loop.q.SetClock(func() time.Time { return now })
	done := make(chan error, 1)
	loop.q.Resume()
	setProcess(loop, func(key string) error {
		err := loop.processGroupMessages(key)
		done <- err
		return err
	})
	loop.q.Tick()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if len(runner.runs) != 1 {
		t.Fatalf("saved replay launches=%d", len(runner.runs))
	}
	run := runner.runs[0]
	if run.folder != tc.Folder || run.topic != tc.Topic || run.trigger != tc.Trigger || run.elevated ||
		!strings.Contains(run.batch, "saved question") || !strings.Contains(run.batch, "saved context") {
		t.Fatalf("saved binding changed: %+v", run)
	}
	if err := loop.replay(tc.TurnID); err != nil || len(runner.runs) != 1 {
		t.Fatalf("duplicate replay: runs=%d err=%v", len(runner.runs), err)
	}
	if cursor := db.GetAgentCursor(tc.ChatJID); cursor != tc.InputLast {
		t.Fatalf("replay changed cursor: %s", cursor)
	}
	t.Run("missing keys", func(t *testing.T) {
		db, loop, runner, tc, _ := deferredFixture(t)
		loop.q.SetClock(func() time.Time { return tc.NextAttemptAt })
		if err := db.WriteEntities(context.Background(), nil,
			objstore.Write{Op: objstore.Delete, Entity: schema.Messages, Key: tc.InputKeys[0]}); err != nil {
			t.Fatal(err)
		}
		if err := loop.replay(tc.TurnID); err == nil || !strings.Contains(err.Error(), "missing") || len(runner.runs) != 0 {
			t.Fatalf("missing input: launches=%d err=%v", len(runner.runs), err)
		}
	})
}

type recoveryRunner struct {
	recRunner
	run     Runner
	stopErr error
	killed  string
}

func (r *recoveryRunner) Run(ctx context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
	if r.run != nil {
		return r.run.Run(ctx, req)
	}
	return r.recRunner.Run(ctx, req)
}

func (r *recoveryRunner) StopFolder(_ context.Context, folder, _ string) (runedv1.StopRunResponse, error) {
	r.killed = folder
	return runedv1.StopRunResponse{}, r.stopErr
}

func (r *recoveryRunner) Kill(_ context.Context, runID string) error {
	r.killed = runID
	return r.stopErr
}

func TestTurnControlExecutionRestart(t *testing.T) {
	t.Run("probe", testTurnControlProbeRestart)
	t.Run("early submission", testTurnControlProbeRestart)
	t.Run("missing run id", testTurnControlProbeRestart)
	t.Run("hourly successor", testTurnControlProbeRestart)
	db, loop, _, tc, _ := deferredFixture(t)
	restarted := NewLoop(db, &recRunner{}, LoopConfig{})
	restarted.StopQueue()
	now := tc.NextAttemptAt
	restarted.q.SetClock(func() time.Time { return now })
	if err := restarted.q.Recover(true); err != nil {
		t.Fatal(err)
	}
	if ok, err := turns.ClaimDeferredTurn(context.Background(), db.Store, tc, "interrupted", now); err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}
	if err := setRunID(db, tc.TurnID, "captured"); err != nil {
		t.Fatal(err)
	}
	runner := &recoveryRunner{stopErr: errors.New("cannot confirm stop")}
	restarted.runner = runner
	if err := restarted.q.Recover(true); err == nil || runner.killed != "captured" {
		t.Fatalf("uncertain execution: killed=%q err=%v", runner.killed, err)
	}
	if err := restarted.replay(tc.TurnID); err != nil || len(runner.runs) != 0 {
		t.Fatalf("uncertain execution replayed: %v", err)
	}
	runner.stopErr = nil
	if err := restarted.q.Recover(true); err != nil {
		t.Fatal(err)
	}
	bound, _ := turns.TurnContextOf(db.Store, tc.TurnID)
	if bound.State != schema.TurnPendingRetry || bound.RetryCount != 1 || !bound.NextAttemptAt.Equal(now.Add(30*time.Second)) {
		t.Fatalf("recovery binding: %+v", bound)
	}
	loop.q.SetClock(func() time.Time { return bound.NextAttemptAt })
	loop.runner = runner
	if err := loop.replay(tc.TurnID); err != nil || len(runner.runs) != 1 {
		t.Fatalf("reconciled replay: launches=%d err=%v", len(runner.runs), err)
	}
}

func testTurnControlProbeRestart(t *testing.T) {
	db, _, _, tc, _ := deferredFixture(t)
	now := tc.NextAttemptAt
	ctx := context.Background()
	before := turns.TurnControlState{Phase: "open", Episode: "outage", NextProbeAt: now, ProbeTurnID: tc.TurnID}
	before.Successor = strings.HasSuffix(t.Name(), "hourly_successor")
	if ok, err := turns.WriteTurnControl(ctx, db.Store, nil, before); err != nil || !ok {
		t.Fatalf("open control: %v %v", ok, err)
	}
	probe := before
	probe.Phase, probe.ProbeAttemptID = "probe", "interrupted"
	if ok, err := turns.ClaimControlledTurn(ctx, db.Store, tc, &turns.TurnAdmission{AttemptID: probe.ProbeAttemptID, ControlBefore: &before, ControlAfter: &probe}, now); err != nil || !ok {
		t.Fatalf("claim probe: %v %v", ok, err)
	}
	early := strings.HasSuffix(t.Name(), "early_submission")
	runID := "captured"
	if strings.HasSuffix(t.Name(), "missing_run_id") {
		runID = tc.Folder
	} else if err := setRunID(db, tc.TurnID, runID); err != nil {
		t.Fatal(err)
	}
	if early {
		if _, err := turns.RecordTurnResult(db.Store, tc.Folder, tc.TurnID, "", "success", "", turns.TurnUsage{}); err != nil {
			t.Fatal(err)
		}
		turn.New(turn.Config{}, db.Store, nil).FinishTurn(nil, tc.TurnID, turn.EndDone)
	}
	runner := &recoveryRunner{stopErr: errors.New("stop unconfirmed")}
	loop := NewLoop(db, runner, LoopConfig{})
	loop.StopQueue()
	loop.q.SetClock(func() time.Time { return now })
	if err := loop.q.Recover(true); err == nil || runner.killed != runID {
		t.Fatalf("probe reconciliation: killed=%q err=%v", runner.killed, err)
	}
	fresh := core.Message{ID: "fresh", ChatJID: tc.ChatJID, Sender: "user", Timestamp: now, Content: "next"}
	if err := db.PutMessage(fresh); err != nil {
		t.Fatal(err)
	}
	if _, err := loop.runTurn(tc.Folder, "", tc.ChatJID, fresh.ID, false, []core.Message{fresh}, nil); !errors.Is(err, turn.ErrBlocked) || len(runner.runs) != 0 {
		t.Fatalf("unresolved probe admitted replacement: launches=%d err=%v", len(runner.runs), err)
	}
	runner.stopErr = nil
	if err := loop.q.Recover(true); err != nil {
		t.Fatal(err)
	}
	current, _, _ := turns.ReadTurnControl(ctx, db.Store)
	bound, _ := turns.TurnContextOf(db.Store, tc.TurnID)
	if early && (current.Phase != "open" || bound.State != schema.TurnDone || bound.RetryCount != 0) ||
		!early && current.Phase != "closed" {
		t.Fatalf("reconciled early submission: turn=%+v control=%+v", bound, current)
	}
	if !early {
		if bound.State != schema.TurnPendingRetry || bound.RetryCount != 1 {
			t.Fatalf("reconciled probe: turn=%+v control=%+v", bound, current)
		}
		if before.Successor && bound.NextAttemptAt.Before(now.Add(time.Hour)) {
			t.Fatalf("restart shortened successor cooldown: %+v", bound)
		}
		now = bound.NextAttemptAt
		if err := loop.replay(tc.TurnID); err != nil || len(runner.runs) != 1 {
			t.Fatalf("reconciled replay: launches=%d err=%v", len(runner.runs), err)
		}
	}
}

func TestTurnControlExecutionTransport(t *testing.T) {
	db, loop, _ := recLoop(t)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 9, 10, 0, 0, 0, time.UTC)
	loop.q.SetClock(func() time.Time { return now })
	launches := 0
	runner := &recoveryRunner{stopErr: errors.New("stop unconfirmed"), run: runnerFn(func(context.Context, runedv1.RunRequest) (runedv1.RunOutcome, error) {
		launches++
		return runedv1.RunOutcome{RunID: "uncertain"}, errors.New("lost response")
	})}
	loop.runner = runner
	if err := db.PutMessage(core.Message{ID: "uncertain", ChatJID: "web:demo", Sender: "user", Timestamp: now, Content: "question"}); err != nil {
		t.Fatal(err)
	}
	if err := loop.processGroupMessages("web:demo"); err == nil || runner.killed != "uncertain" {
		t.Fatalf("uncertain transport: killed=%q err=%v", runner.killed, err)
	}
	if err := loop.processGroupMessages("web:demo"); err != nil || launches != 1 {
		t.Fatalf("uncertain execution replayed: launches=%d err=%v", launches, err)
	}
	runner.stopErr = nil
	if err := loop.q.Recover(false); err != nil {
		t.Fatal(err)
	}
	tc, _ := turns.TurnContextOf(db.Store, "uncertain")
	if tc.State != schema.TurnPendingRetry || tc.RetryCount != 1 {
		t.Fatalf("transport recovery: %+v", tc)
	}
}

var _ Runner = (*recoveryRunner)(nil)
var _ RunKiller = (*recoveryRunner)(nil)

type failProbeOwnerRead struct {
	objstore.Store
	err error
}

func (s failProbeOwnerRead) Query(ctx context.Context, q objstore.Query) ([]objstore.Item, error) {
	if q.Entity == schema.TurnContexts && q.Key.Value == "owner" {
		return nil, s.err
	}
	return s.Store.Query(ctx, q)
}

func TestTurnControlEmptyOwnerAdmission(t *testing.T) {
	db, loop, _, tc, now := deferredFixture(t)
	state := turns.TurnControlState{Phase: "open", Episode: "outage", NextProbeAt: now.Add(time.Minute)}
	if ok, err := turns.WriteTurnControl(t.Context(), db.Store, nil, state); err != nil || !ok {
		t.Fatalf("open control: %v %v", ok, err)
	}
	if _, ok, err := loop.q.Admit(tc, &turns.TurnAdmission{AttemptID: "early"}, &tc); ok || !errors.Is(err, turn.ErrBlocked) {
		t.Fatalf("early admission: ok=%v err=%v", ok, err)
	}
	withOwner := state
	withOwner.ProbeTurnID = "owner"
	if ok, err := turns.WriteTurnControl(t.Context(), db.Store, &state, withOwner); err != nil || !ok {
		t.Fatalf("set owner: %v %v", ok, err)
	}
	wantErr := errors.New("owner read failed")
	db.setRaw(failProbeOwnerRead{Store: db.raw(), err: wantErr})
	loop.q.SetClock(func() time.Time { return state.NextProbeAt })
	if _, ok, err := loop.q.Admit(tc, &turns.TurnAdmission{AttemptID: "due"}, &tc); ok || !errors.Is(err, wantErr) {
		t.Fatalf("owner read: ok=%v err=%v", ok, err)
	}
}
