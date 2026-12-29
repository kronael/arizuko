package routd

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/ipc"
	"github.com/kronael/arizuko/objstore"
	apiv1 "github.com/kronael/arizuko/routd/api/v1"
	"github.com/kronael/arizuko/routd/turn"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/folders"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

func TestTurnStatusLifecycle(t *testing.T) {
	for _, tc := range []struct {
		jid      string
		progress bool
	}{
		{progressJID, false},
		{progressJID, true},
		{"github:kronael/arizuko/pr/12", false},
		{"gdrive:file/c/thread", false},
	} {
		jid, progress := tc.jid, tc.progress
		t.Run(jid+"/"+map[bool]string{false: "first-failure", true: "progress-to-failure"}[progress], func(t *testing.T) {
			db := memDB(t)
			if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
				t.Fatal(err)
			}
			dl := &recChannel{}
			srv := NewServer(db, nil, dl, nil, 0, "")
			attempts := 0
			runner := runnerFn(func(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
				attempts++
				if progress && attempts == 1 {
					if err := srv.mcpSubmitStatus(req.TurnID, "working"); err != nil {
						t.Fatal(err)
					}
				}
				if attempts == 3 {
					if _, err := turns.RecordTurnResult(db.Store, "demo", req.TurnID, "", "success", "", turns.TurnUsage{}); err != nil {
						t.Fatal(err)
					}
					return runedv1.RunOutcome{Outcome: runedv1.OutcomeOK}, nil
				}
				return runedv1.RunOutcome{Outcome: runedv1.OutcomeError, Error: "stage /home/node: /private/token: no space left on device"}, nil
			})
			loop := NewLoop(db, runner, LoopConfig{Channels: dl})
			loop.StopQueue()
			now := time.Date(2026, 11, 9, 3, 0, 0, 0, time.UTC)
			loop.q.SetClock(func() time.Time { return now })
			doSetRoutes(t, db, []core.Route{{Match: "platform=" + turn.JIDScheme(jid), Target: "demo"}})
			if err := db.PutMessage(core.Message{ID: "turn", ChatJID: jid, Sender: "u", Content: "hi", Verb: "mention", Timestamp: now}); err != nil {
				t.Fatal(err)
			}
			if err := loop.processGroupMessages(jid); err != nil {
				t.Fatal(err)
			}
			row, ok := messages.LastStatusRow(db.Store, jid, "turn")
			if !ok || len(dl.sends) != 1 || row.Content != "Server storage is full. Retry scheduled. Retry 1 at 03:00:30 UTC." {
				t.Fatalf("first failure row=%+v sends=%+v", row, dl.sends)
			}
			if err := loop.processGroupMessages(jid); err != nil {
				t.Fatal(err)
			}
			parked, _ := turns.TurnContextOf(db.Store, "turn")
			if db.GetAgentCursor(jid) != parked.InputLast {
				t.Fatal("status advanced the input cursor")
			}
			pid := row.PlatformID
			beforeLate := len(dl.edits)
			if _, err := srv.submitStatus(ipc.TurnStatus{TurnID: "turn", Text: "late old attempt"}); err != nil {
				t.Fatal(err)
			}
			afterLate, _ := messages.LastStatusRow(db.Store, jid, "turn")
			if afterLate.Content != row.Content || len(dl.edits) != beforeLate {
				t.Fatal("late progress replaced waiting status")
			}
			for range 2 {
				tc, _ := turns.TurnContextOf(db.Store, "turn")
				now = tc.NextAttemptAt
				if err := loop.replay("turn"); err != nil {
					t.Fatal(err)
				}
			}
			if len(dl.sends) != 1 || len(dl.deletes) != 1 || dl.deletes[0].platformID != pid {
				t.Fatalf("lifecycle sends=%+v deletes=%+v", dl.sends, dl.deletes)
			}
			running := 0
			for _, edit := range dl.edits {
				if edit.platformID != pid || strings.Contains(edit.content, "/private") {
					t.Fatalf("edit identity or raw error: %+v", edit)
				}
				if strings.Contains(edit.content, "is running") {
					running++
				}
			}
			if running != 2 {
				t.Fatalf("retry admission edits=%+v", dl.edits)
			}
			before := len(dl.edits)
			if _, err := srv.submitStatus(ipc.TurnStatus{TurnID: "turn", Text: "late"}); err != nil {
				t.Fatal(err)
			}
			if len(dl.edits) != before {
				t.Fatal("late progress overwrote completion")
			}
		})
	}
}

func TestTurnStatusFinalRetained(t *testing.T) {
	dl := &recChannel{}
	db, srv := progressWithRow(t, dl)
	tc, _ := turns.TurnContextOf(db.Store, "t1")
	loop := NewLoop(db, &recRunner{}, LoopConfig{Channels: dl})
	loop.StopQueue()
	if err := loop.q.PublishStatus(tc, turn.Status{Phase: "final", Cause: "Server storage is full", Retry: 3}); err != nil {
		t.Fatal(err)
	}
	srv.turnEngine().FinishTurn(dl, "t1", turn.EndFailed)
	srv.turnEngine().FinishTurn(dl, "t1", turn.EndDone)
	if _, err := turns.OpenTurnContext(db.Store, "other", "demo", "", progressJID, "u", "", nil); err != nil {
		t.Fatal(err)
	}
	srv.turnEngine().FinishTurn(dl, "other", turn.EndDone)
	row, _ := messages.LastStatusRow(db.Store, progressJID, "t1")
	if row.StatusPhase != "final" || row.Content != "Server storage is full. Automatic retries stopped." || len(dl.deletes) != 0 {
		t.Fatalf("final deleted: %+v deletes=%+v", row, dl.deletes)
	}
}

// A model refusal fails its turn with a notice, a stored cause and a log line
// that each say refusal, and the run that ends after it leaves the instance
// breaker closed (BUGS L831).
func TestTurnStatusRefusedNamesTheRefusal(t *testing.T) {
	logs := captureWarnings(t)
	dl := &recChannel{}
	db, srv := progressWithRow(t, dl)
	if _, err := srv.recordTurnResult("t1", apiv1.TurnResult{TurnID: "t1", Status: "refused", Error: "API Error: safeguards flagged this message"}); err != nil {
		t.Fatal(err)
	}
	want := "The model refused this request (provider safety filter). Automatic retries stopped."
	row, _ := messages.LastStatusRow(db.Store, progressJID, "t1")
	if row.StatusPhase != "final" || row.Content != want {
		t.Fatalf("notice %+v, want final %q", row, want)
	}
	if got := turns.TurnFailure(db.Store, "demo", "t1"); got != want {
		t.Fatalf("stored cause %q, want %q", got, want)
	}
	if !strings.Contains(logs.String(), "agent turn refused") {
		t.Fatalf("no refusal log line; log:\n%s", logs.String())
	}
	tc, _ := turns.TurnContextOf(db.Store, "t1")
	loop := NewLoop(db, &recRunner{}, LoopConfig{Channels: dl})
	loop.StopQueue()
	if _, err := loop.q.Complete(tc, runedv1.RunOutcome{Outcome: runedv1.OutcomeOK}, nil, turn.Work{}); err != nil {
		t.Fatal(err)
	}
	control, exists, err := turns.ReadTurnControl(t.Context(), db.Store)
	if err != nil || (exists && control.Phase != "closed") || tc.State != schema.TurnDone {
		t.Fatalf("control %+v exists=%v err=%v state=%s", control, exists, err, tc.State)
	}
}

func TestTurnStatusForwardedCron(t *testing.T) {
	dl := &recChannel{}
	db, srv := newProgressTurn(t, dl, progressJID)
	if _, err := turns.OpenTurnContext(db.Store, "cron", "demo", "thread", "demo", "timed-task", progressJID, nil); err != nil {
		t.Fatal(err)
	}
	tc, _ := turns.TurnContextOf(db.Store, "cron")
	if err := srv.turnEngine().ApplyStatus(dl, tc, tc.ChatJID, turn.Status{Phase: "waiting", Cause: "Model unavailable", Retry: 1, At: time.Date(2026, 11, 9, 3, 15, 0, 0, time.UTC)}); err != nil {
		t.Fatal(err)
	}
	if len(dl.sends) != 1 || dl.sends[0].jid != progressJID || dl.sends[0].threadID != "thread" {
		t.Fatalf("cron destination=%+v", dl.sends)
	}
	if _, ok := messages.LastStatusRow(db.Store, progressJID, tc.TurnID); !ok {
		t.Fatal("cron status stored in owner partition")
	}
	if _, err := srv.submitStatus(ipc.TurnStatus{TurnID: "cron", Text: "late"}); err != nil {
		t.Fatal(err)
	}
}

// A scheduled turn with no return chat has only its folder as JID: no adapter
// owns it, so the turn keeps no status row and queues no delivery.
func TestTurnStatusFolderJIDHasNoStatus(t *testing.T) {
	dl := &recChannel{}
	db, srv := newProgressTurn(t, dl, progressJID)
	if _, err := turns.OpenTurnContext(db.Store, "cron", "demo", "", "demo", "timed-task", "", nil); err != nil {
		t.Fatal(err)
	}
	tc, _ := turns.TurnContextOf(db.Store, "cron")
	if err := srv.turnEngine().ApplyStatus(dl, tc, tc.ChatJID, turn.Status{Phase: "final", Cause: "Model unavailable"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := messages.LastStatusRow(db.Store, "demo", tc.TurnID); ok || len(dl.sends) != 0 {
		t.Fatalf("folder JID got a status: sends=%+v", dl.sends)
	}
}

func TestTurnStatusRestartOperations(t *testing.T) {
	dl := &recChannel{}
	db, srv := progressWithRow(t, dl)
	tc, _ := turns.TurnContextOf(db.Store, "t1")
	dl.editErr = errSend
	if err := srv.turnEngine().ApplyStatus(dl, tc, progressJID, turn.Status{Phase: "waiting", Cause: "Model unavailable", Retry: 1, At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	dl.editErr = nil
	restarted := NewLoop(db, &recRunner{}, LoopConfig{Channels: dl})
	restarted.StopQueue()
	restarted.maybeRetryOutbound(time.Now().Add(time.Hour))
	row, _ := messages.LastStatusRow(db.Store, progressJID, "t1")
	if len(dl.edits) != 2 || dl.edits[1].platformID != row.PlatformID {
		t.Fatalf("restart lost edit: %+v", dl.edits)
	}
	dl.deleteErr = errSend
	srv.turnEngine().FinishTurn(dl, "t1", turn.EndDone)
	dl.deleteErr = nil
	restarted = NewLoop(db, &recRunner{}, LoopConfig{Channels: dl})
	restarted.StopQueue()
	restarted.maybeRetryOutbound(time.Now().Add(2 * time.Hour))
	if len(dl.sends) != 1 || len(dl.deletes) != 2 {
		t.Fatalf("restart operations sends=%+v deletes=%+v", dl.sends, dl.deletes)
	}
}

func TestTurnStatusCompletionBeforeSend(t *testing.T) {
	dl := &recChannel{failSend: true}
	db, srv := newProgressTurn(t, dl, "")
	if err := srv.mcpSubmitStatus("t1", "working"); err != nil {
		t.Fatal(err)
	}
	srv.turnEngine().FinishTurn(dl, "t1", turn.EndDone)
	dl.failSend = false
	loop := NewLoop(db, &recRunner{}, LoopConfig{Channels: dl})
	loop.StopQueue()
	loop.maybeRetryOutbound(time.Now().Add(time.Hour))
	if len(dl.sends) != 1 {
		t.Fatalf("completed status sent: %+v", dl.sends)
	}
}

func TestTurnStatusEmail(t *testing.T) {
	dl := &recChannel{noEdit: true, noDelete: true}
	db, srv := newProgressTurn(t, dl, "")
	if _, err := turns.OpenTurnContext(db.Store, "email-turn", "demo", "thread", "email:thread/1", "u", "", nil); err != nil {
		t.Fatal(err)
	}
	tc, _ := turns.TurnContextOf(db.Store, "email-turn")
	for _, status := range []turn.Status{{Phase: "waiting", Cause: "Model unavailable", Retry: 1, At: time.Now()}, {Phase: "running", Retry: 1}, {Phase: "waiting", Cause: "Model unavailable", Retry: 2, At: time.Now()}, {Phase: "cleared"}, {Phase: "cleared"}} {
		if err := srv.turnEngine().ApplyStatus(dl, tc, tc.ChatJID, status); err != nil {
			t.Fatal(err)
		}
	}
	if len(dl.sends) != 2 || dl.sends[1].text != "The request completed." || len(dl.edits) != 0 || len(dl.deletes) != 0 {
		t.Fatalf("email sends=%+v edits=%+v deletes=%+v", dl.sends, dl.edits, dl.deletes)
	}
}

func TestTurnStatusRecoversFinalIntent(t *testing.T) {
	db, _ := newProgressTurn(t, &recChannel{}, "")
	tc, _ := turns.TurnContextOf(db.Store, "t1")
	tc.FailureCause = "Server storage is full"
	if ok, err := turns.FinishControlledTurn(t.Context(), db.Store, tc, nil, nil); err != nil || !ok {
		t.Fatalf("finish %v %v", ok, err)
	}
	dl := &recChannel{}
	loop := NewLoop(db, &recRunner{}, LoopConfig{Channels: dl})
	loop.StopQueue()
	loop.q.RecoverStatuses()
	loop.q.RecoverStatuses()
	if len(dl.sends) != 1 || dl.sends[0].text != "Server storage is full. Automatic retries stopped." {
		t.Fatalf("recovery sends=%+v", dl.sends)
	}
}

type refuseStatusClear struct{ objstore.Store }

func (s refuseStatusClear) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	for _, w := range writes {
		if w.Entity == schema.Messages && w.Attrs["status_phase"] == "cleared" {
			return false, errors.New("clear persistence unavailable")
		}
	}
	return s.Store.GuardedBatch(ctx, checks, writes)
}

func TestTurnStatusClearIntentSurvivesFailure(t *testing.T) {
	dl := &recChannel{}
	db, srv := progressWithRow(t, dl)
	base := db.Obj()
	db.setRaw(refuseStatusClear{base})
	srv.turnEngine().FinishTurn(dl, "t1", turn.EndDone)
	db.setRaw(base)
	loop := NewLoop(db, &recRunner{}, LoopConfig{Channels: dl})
	loop.StopQueue()
	loop.q.RecoverStatuses()
	if len(dl.deletes) != 1 {
		t.Fatalf("cleanup intent lost after persistence failure: %+v", dl.deletes)
	}
}

func TestTurnStatusFailureAfterEarlySuccess(t *testing.T) {
	dl := &recChannel{}
	db, srv := progressWithRow(t, dl)
	first := dl.sends[0]
	srv.turnEngine().FinishTurn(dl, "t1", turn.EndDone)
	tc, _ := turns.TurnContextOf(db.Store, "t1")
	loop := NewLoop(db, &recRunner{}, LoopConfig{Channels: dl})
	loop.StopQueue()
	if err := loop.q.PublishStatus(tc, turn.Status{Phase: "final", Cause: "Agent stopped unexpectedly"}); err != nil {
		t.Fatal(err)
	}
	if len(dl.sends) != 2 || dl.sends[1].idem == first.idem || len(dl.edits) != 0 {
		t.Fatalf("edited deleted status: sends=%+v edits=%+v", dl.sends, dl.edits)
	}
}

func TestTurnStatusEmailCancelsUnsentWaiting(t *testing.T) {
	dl := &recChannel{failSend: true}
	db, srv := newProgressTurn(t, dl, "")
	if _, err := turns.OpenTurnContext(db.Store, "mail", "demo", "", "email:thread/1", "u", "", nil); err != nil {
		t.Fatal(err)
	}
	tc, _ := turns.TurnContextOf(db.Store, "mail")
	if err := srv.turnEngine().ApplyStatus(dl, tc, tc.ChatJID, turn.Status{Phase: "waiting", Cause: "Model unavailable", Retry: 1, At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	dl.failSend = false
	if err := srv.turnEngine().ApplyStatus(dl, tc, tc.ChatJID, turn.Status{Phase: "cleared"}); err != nil {
		t.Fatal(err)
	}
	loop := NewLoop(db, &recRunner{}, LoopConfig{Channels: dl})
	loop.StopQueue()
	loop.maybeRetryOutbound(time.Now().Add(time.Hour))
	if len(dl.sends) != 2 || dl.sends[1].text != "The request completed." {
		t.Fatalf("email sent stale waiting after recovery: %+v", dl.sends)
	}
}

func TestTurnStatusFinalIntentWinsCompletion(t *testing.T) {
	dl := &recChannel{}
	db, srv := progressWithRow(t, dl)
	tc, _ := turns.TurnContextOf(db.Store, "t1")
	tc.FailureCause = "Agent stopped unexpectedly"
	if ok, err := turns.FinishControlledTurn(t.Context(), db.Store, tc, nil, nil); err != nil || !ok {
		t.Fatalf("final intent %v %v", ok, err)
	}
	srv.turnEngine().FinishTurn(dl, "t1", turn.EndDone)
	loop := NewLoop(db, &recRunner{}, LoopConfig{Channels: dl})
	loop.StopQueue()
	loop.q.RecoverStatuses()
	row, _ := messages.LastStatusRow(db.Store, progressJID, "t1")
	if row.StatusPhase != "final" || row.Content != "Agent stopped unexpectedly. Automatic retries stopped." || len(dl.deletes) != 0 {
		t.Fatalf("completion lost final: row=%+v deletes=%+v", row, dl.deletes)
	}
}

func TestTurnStatusDuplicateResultKeepsSuccess(t *testing.T) {
	dl := &recChannel{}
	db, srv := progressWithRow(t, dl)
	srv.replyForTest(t, "t1", progressJID, "answer")
	if _, err := srv.recordTurnResult("t1", apiv1.TurnResult{TurnID: "t1", Status: "success"}); err != nil {
		t.Fatal(err)
	}
	before := len(dl.sends)
	if _, err := srv.recordTurnResult("t1", apiv1.TurnResult{TurnID: "t1", Status: "error", Error: "private diagnostic"}); err != nil {
		t.Fatal(err)
	}
	row, _ := messages.LastStatusRow(db.Store, progressJID, "t1")
	if row.StatusPhase != "cleared" || len(dl.sends) != before || len(dl.edits) != 0 {
		t.Fatalf("duplicate result changed success: %+v sends=%+v edits=%+v", row, dl.sends, dl.edits)
	}
}

// A notice written at 02:05 names a retry 30 seconds later by its time. A retry
// three days later carries its date, because a time alone reads as today.
func TestWaitingNoticeCarriesTheDateOnAnotherDay(t *testing.T) {
	now := time.Date(2026, 11, 29, 2, 5, 0, 0, time.UTC)
	for _, sample := range []struct {
		at   time.Time
		want string
	}{
		{now.Add(30 * time.Second), "Model unavailable. Retry scheduled. Retry 1 at 02:05:30 UTC."},
		{time.Date(2026, 12, 2, 13, 0, 0, 0, time.UTC), "Model unavailable. Retry scheduled. Retry 1 at 2026-12-02 13:00:00 UTC."},
	} {
		got := turn.RenderStatus(turn.Status{Phase: "waiting", Cause: "Model unavailable", Retry: 1, At: sample.at, Now: now})
		if got != sample.want {
			t.Fatalf("notice = %q, want %q", got, sample.want)
		}
	}
}

func TestTurnStatusProviderMetadata(t *testing.T) {
	for _, sample := range []struct {
		name, kind string
		legacy     bool
	}{
		{name: "legacy", legacy: true},
		{name: "empty kind", kind: ""},
		{name: "invalid kind", kind: "invalid"},
	} {
		t.Run(sample.name, func(t *testing.T) {
			dl := &recChannel{}
			db, _ := progressWithRow(t, dl)
			loop := NewLoop(db, &recRunner{}, LoopConfig{Channels: dl})
			loop.StopQueue()
			tc, ok := turns.TurnContextOf(db.Store, "t1")
			if !ok {
				t.Fatal("missing turn")
			}
			tc.StatusOwed = "waiting"
			due := time.Date(2026, 11, 14, 12, 30, 0, 0, time.UTC)
			loop.q.SetClock(func() time.Time { return due.Add(-time.Hour) })
			attrs := map[string]string{"status_owed": "waiting", "failure_cause": "Agent unavailable", "next_attempt_at": core.TS(due), "retry_count": "2"}
			var remove []string
			if sample.legacy {
				remove = []string{"attempt_id", "provider_failure_attempt", "provider_failure_kind"}
				tc.AttemptID = ""
			} else {
				attrs["provider_failure_kind"] = sample.kind
			}
			if err := db.WriteEntities(t.Context(), nil, objstore.Write{Op: objstore.Update, Entity: schema.TurnContexts, Key: objstore.Key{Partition: schema.OwnerRoutd, Sort: "t1"}, Attrs: attrs, Remove: remove}); err != nil {
				t.Fatal(err)
			}
			if !sample.legacy {
				if _, err := loop.q.Refuse(tc, "outage", time.Time{}); err == nil || !strings.Contains(err.Error(), "invalid provider failure kind") {
					t.Fatalf("refusal error = %v", err)
				}
			}
			err := loop.q.PublishOwedStatus(tc)
			if !sample.legacy {
				if err == nil || !strings.Contains(err.Error(), "invalid provider failure kind") {
					t.Fatalf("status error = %v", err)
				}
				if len(dl.edits) != 0 {
					t.Fatalf("malformed turn published: %+v", dl.edits)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			row, ok := messages.LastStatusRow(db.Store, progressJID, "t1")
			want := "Agent unavailable. Retry scheduled. Retry 2 at 12:30:00 UTC."
			if !ok || row.StatusPhase != "waiting" || row.Content != want {
				t.Fatalf("legacy status: %+v", row)
			}
		})
	}
}

func TestTurnStatusRetiredIntentDoesNotRetry(t *testing.T) {
	dl := &recChannel{}
	db, _ := progressWithRow(t, dl)
	if err := db.WriteEntities(t.Context(), nil, objstore.Write{Op: objstore.Update, Entity: schema.TurnContexts, Key: objstore.Key{Partition: schema.OwnerRoutd, Sort: "t1"}, Attrs: map[string]string{"status_owed": "waiting", "failure_cause": "Model unavailable"}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := folders.DeleteGroup(db.Store, "demo"); err != nil {
		t.Fatal(err)
	}
	loop := NewLoop(db, &recRunner{}, LoopConfig{Channels: dl})
	loop.StopQueue()
	loop.q.RecoverStatuses()
	row, _ := messages.LastStatusRow(db.Store, progressJID, "t1")
	if row.StatusPhase != "cleared" || len(dl.edits) != 0 || len(dl.deletes) != 1 {
		t.Fatalf("retired turn advertised retry: %+v edits=%+v", row, dl.edits)
	}
}

func TestTurnStatusStopPostsOnce(t *testing.T) {
	for _, sample := range []struct {
		name, returnTo string
		killed         bool
	}{{"active", "", true}, {"pending", "", false}, {"forwarded", "telegram:2", true}} {
		t.Run(sample.name, func(t *testing.T) {
			dl := &recChannel{}
			db, _ := newProgressTurn(t, dl, sample.returnTo)
			runner := &stopRunner{resp: runedv1.StopRunResponse{Killed: sample.killed}}
			loop := NewLoop(db, runner, LoopConfig{Channels: dl})
			loop.StopQueue()
			commandChat := cmp.Or(sample.returnTo, progressJID)
			loop.cmdStop(commandChat, "demo", core.Message{})
			var messages []sentMsg
			for _, sent := range dl.sends {
				if sent.jid == commandChat {
					messages = append(messages, sent)
				}
			}
			if len(messages) != 1 || messages[0].text != turn.RenderStatus(turn.Status{Phase: "stopped"}) {
				t.Fatalf("stop did not post once to command chat: %+v", dl.sends)
			}
		})
	}
}

// A migrated turn has no attempt id. Its owed "cleared" is acknowledged on the
// first recovery pass; on krons 32 such turns were published again every 30 s
// because the acknowledgement asked for attempt_id = "" (BUGS L825).
func TestTurnStatusLegacyClearedIsAcknowledged(t *testing.T) {
	db, _ := newProgressTurn(t, &recChannel{}, "")
	key := objstore.Key{Partition: schema.OwnerRoutd, Sort: "t1"}
	if err := db.WriteEntities(t.Context(), nil, objstore.Write{Op: objstore.Update,
		Entity: schema.TurnContexts, Key: key, Remove: []string{"attempt_id"},
		Attrs: map[string]string{"state": schema.TurnDone, "status_owed": "cleared"}}); err != nil {
		t.Fatal(err)
	}
	loop := NewLoop(db, &recRunner{}, LoopConfig{Channels: &recChannel{}})
	loop.StopQueue()
	loop.q.RecoverStatuses()
	owed, err := turns.OwedTurnStatuses(t.Context(), db.Store)
	if err != nil || len(owed) != 0 {
		t.Fatalf("owed after recovery = %+v, err %v; want none", owed, err)
	}
}
