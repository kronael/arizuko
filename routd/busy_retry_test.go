package routd

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store"
)

func TestBusyDefersAndReplaysSavedTurn(t *testing.T) {
	db, srv, runner := newTestRoutd(t)
	if err := db.PutGroup(core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	jid := "web:demo"
	now := time.Now().UTC()
	srv.loop.q.now = func() time.Time { return now }
	input := core.Message{ID: "first", ChatJID: jid, Sender: "user", Content: "first question", Timestamp: now}
	if err := db.PutMessage(input); err != nil {
		t.Fatal(err)
	}
	runner.busy = true
	if had, err := srv.loop.processGroupMessages(jid); err != nil || had {
		t.Fatalf("busy: output=%v err=%v", had, err)
	}
	saved, ok := db.GetTurnContext(input.ID)
	if !ok || saved.State != store.TurnPendingRetry || saved.RetryCount != 1 ||
		saved.NextAttemptAt != now.Add(30*time.Second) || len(saved.InputKeys) != 1 ||
		db.GetAgentCursor(jid) != saved.InputLast || saved.InputLast != store.MessageCursor(input) {
		t.Fatalf("busy did not defer input: %+v cursor=%q", saved, db.GetAgentCursor(jid))
	}
	if err := db.PutMessage(core.Message{ID: "later", ChatJID: jid, Sender: "user", Content: "next question", Timestamp: now.Add(time.Second)}); err != nil {
		t.Fatal(err)
	}
	runner.busy, runner.gotTurn = false, ""
	if _, err := srv.loop.processGroupMessages(jid); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.loop.replay(input.ID); err != nil || runner.gotTurn != "" {
		t.Fatalf("early replay: turn=%q err=%v", runner.gotTurn, err)
	}
	current, _ := db.GetTurnContext(input.ID)
	if !current.NextAttemptAt.Equal(saved.NextAttemptAt) || len(current.InputKeys) != 1 {
		t.Fatalf("new input changed deferred turn: %+v", current)
	}
	srv.loop.q = newTurnControl(1)
	srv.loop.q.now = func() time.Time { return saved.NextAttemptAt }
	if had, err := srv.loop.replay(input.ID); err != nil || !had {
		t.Fatalf("due replay: output=%v err=%v", had, err)
	}
	completed, _ := db.GetTurnContext(input.ID)
	if runner.gotTurn != input.ID || completed.State != store.TurnDone || completed.RetryCount != 1 ||
		!strings.Contains(runner.gotBatch, "first question") || strings.Contains(runner.gotBatch, `<message id="later"`) {
		t.Fatalf("saved replay: turn=%+v dispatched=%q batch=%s", completed, runner.gotTurn, runner.gotBatch)
	}
	if _, err := srv.loop.processGroupMessages(jid); err != nil || runner.gotTurn != "later" {
		t.Fatalf("next turn: dispatched=%q err=%v", runner.gotTurn, err)
	}
}

func TestBusySharesExecutionRetryBudget(t *testing.T) {
	db, loop, _ := recLoop(t)
	if err := db.PutGroup(core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	launches := 0
	loop.runner = runnerFn(func(context.Context, runedv1.RunRequest) (runedv1.RunOutcome, error) {
		launches++
		if launches%2 == 0 {
			return runedv1.RunOutcome{Busy: true}, nil
		}
		return runedv1.RunOutcome{Outcome: runedv1.OutcomeError}, nil
	})
	if err := db.PutMessage(core.Message{ID: "retry", ChatJID: "web:demo", Sender: "user", Content: "question", Timestamp: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, err := loop.processGroupMessages("web:demo"); err != nil {
		t.Fatal(err)
	}
	for count := 1; count < 10; count++ {
		tc, _ := db.GetTurnContext("retry")
		if tc.State != store.TurnPendingRetry || tc.RetryCount != count || launches != count {
			t.Fatalf("failure %d: turn=%+v launches=%d", count, tc, launches)
		}
		providerDue(t, loop, tc.TurnID)
	}
	tc, _ := db.GetTurnContext("retry")
	if tc.State != store.TurnDone || tc.RetryCount != 9 || launches != 10 {
		t.Fatalf("exhaustion: turn=%+v launches=%d", tc, launches)
	}
}

func TestLegacyCapacityReplaysSavedInput(t *testing.T) {
	db, srv, runner := newTestRoutd(t)
	loop := srv.loop
	if err := db.PutGroup(core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	loop.q.now = func() time.Time { return now }
	input := core.Message{ID: "legacy", ChatJID: "web:demo", Sender: "user", Content: "saved question", Timestamp: now}
	if err := db.PutMessage(input); err != nil {
		t.Fatal(err)
	}
	keys, err := turnMessageKeys([]core.Message{input})
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := db.store().OpenTurnContext(input.ID, "demo", "", input.ChatJID, input.Sender, "", &store.TurnAdmission{
		AttemptID: "old", InputLast: store.MessageCursor(input), InputKeys: keys,
	}); err != nil || !ok {
		t.Fatalf("open: %v %v", ok, err)
	}
	due := now.Add(time.Minute)
	if err := db.store().WriteEntities(t.Context(), nil, objstore.Write{Op: objstore.Update, Entity: store.TurnContexts,
		Key:   objstore.Key{Partition: store.OwnerRoutd, Sort: input.ID},
		Attrs: map[string]string{"state": "waiting_capacity", "capacity_failures": "1", "next_attempt_at": core.TS(due)},
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.PutMessage(core.Message{ID: "later", ChatJID: input.ChatJID, Sender: input.Sender,
		Content: "next question", Timestamp: now.Add(time.Second)}); err != nil {
		t.Fatal(err)
	}
	if _, err := loop.processGroupMessages(input.ChatJID); err != nil || runner.gotTurn != "" {
		t.Fatalf("unread saved input dispatched early: turn=%q err=%v", runner.gotTurn, err)
	}
	loop.q.now = func() time.Time { return due }
	if _, err := loop.replay(input.ID); err != nil || runner.gotTurn != input.ID || strings.Contains(runner.gotBatch, `<message id="later"`) {
		t.Fatalf("legacy replay: turn=%q batch=%s err=%v", runner.gotTurn, runner.gotBatch, err)
	}
	if db.GetAgentCursor(input.ChatJID) != store.MessageCursor(input) {
		t.Fatalf("legacy claim did not consume saved input: %q", db.GetAgentCursor(input.ChatJID))
	}
	if _, err := loop.processGroupMessages(input.ChatJID); err != nil || runner.gotTurn != "later" || strings.Contains(runner.gotBatch, `<message id="legacy"`) {
		t.Fatalf("next turn includes saved input: turn=%q batch=%s err=%v", runner.gotTurn, runner.gotBatch, err)
	}
}
