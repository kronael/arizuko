package routd

import (
	"context"
	"strings"
	"sync"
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

type busyDeliverer struct {
	typingDeliverer
	mu   sync.Mutex
	sent []string
}

func (d *busyDeliverer) Send(_, text, _, _, _, _ string, _ string) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.sent = append(d.sent, text)
	return "pid-1", nil
}

func (d *busyDeliverer) messages() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.sent...)
}

func TestBusyKeepsTypingAndDefersSilently(t *testing.T) {
	dl := &busyDeliverer{}
	runner := &stubRunner{t: t, busy: true}
	db, srv := newTypingRoutd(t, runner, dl)
	runner.srv = srv
	const jid = "slack:T/C/U1"
	seedTypingMsg(t, db, srv, jid)
	if _, err := srv.loop.processGroupMessages(jid); err != nil {
		t.Fatal(err)
	}
	tc, ok := db.GetTurnContext("tm1")
	if !ok || tc.State != store.TurnPendingRetry || tc.RetryCount != 1 || tc.StatusOwed != "" {
		t.Fatalf("deferred turn: %+v, found=%v", tc, ok)
	}
	if sent := dl.messages(); len(sent) != 0 {
		t.Errorf("busy sent notices: %q", sent)
	}
	events := dl.snapshot()
	if len(events) == 0 || !events[0].on || dl.offs() != 0 {
		t.Errorf("typing while deferred: %+v", events)
	}
	control, exists, err := db.store().ReadTurnControl(t.Context())
	if err != nil || exists {
		t.Errorf("busy changed turn control: %+v exists=%v err=%v", control, exists, err)
	}
	runner.busy = false
	providerDue(t, srv.loop, tc.TurnID)
	tc, _ = db.GetTurnContext(tc.TurnID)
	if tc.State != store.TurnDone || tc.RetryCount != 1 {
		t.Errorf("replayed turn: %+v", tc)
	}
	assertTypingCleared(t, &dl.typingDeliverer)
	if sent := dl.messages(); len(sent) != 1 || sent[0] != "hello back" {
		t.Errorf("busy replay sent unexpected messages: %q", sent)
	}
}

func TestBusyProbeDoesNotTripControl(t *testing.T) {
	db, loop, _, tc, _ := deferredFixture(t)
	loop.q.now = func() time.Time { return tc.NextAttemptAt }
	loop.runner = runnerFn(func(context.Context, runedv1.RunRequest) (runedv1.RunOutcome, error) {
		return runedv1.RunOutcome{Outcome: runedv1.OutcomeError}, nil
	})
	if _, err := loop.replay(tc.TurnID); err != nil {
		t.Fatal(err)
	}
	before, _, err := db.store().ReadTurnControl(t.Context())
	if err != nil || before.Phase != "open" {
		t.Fatalf("initial failure: %+v err=%v", before, err)
	}
	loop.runner = runnerFn(func(context.Context, runedv1.RunRequest) (runedv1.RunOutcome, error) {
		if err := db.store().WriteEntities(t.Context(), nil, objstore.Write{
			Op: objstore.Update, Entity: store.TurnContexts,
			Key:   objstore.Key{Partition: store.OwnerRoutd, Sort: tc.TurnID},
			Attrs: map[string]string{"status_owed": "running"},
		}); err != nil {
			t.Fatal(err)
		}
		return runedv1.RunOutcome{Busy: true}, nil
	})
	providerDue(t, loop, tc.TurnID)
	after, _, err := db.store().ReadTurnControl(t.Context())
	tc, _ = db.GetTurnContext(tc.TurnID)
	if err != nil || after.Phase != "open" || after.Episode != before.Episode || after.ProbeTurnID != before.ProbeTurnID || after.ProbeAttemptID != "" {
		t.Errorf("busy probe changed control: before=%+v after=%+v err=%v", before, after, err)
	}
	if tc.State != store.TurnPendingRetry || tc.RetryCount != 2 || tc.StatusOwed != "" {
		t.Errorf("busy probe turn: %+v", tc)
	}
}

func TestBusyExhaustionDoesNotTripControl(t *testing.T) {
	dl := &busyDeliverer{}
	runner := &stubRunner{t: t, busy: true}
	db, srv := newTypingRoutd(t, runner, dl)
	runner.srv = srv
	const jid = "slack:T/C/U1"
	seedTypingMsg(t, db, srv, jid)
	if _, err := srv.loop.processGroupMessages(jid); err != nil {
		t.Fatal(err)
	}
	for count := 1; count < 10; count++ {
		tc, ok := db.GetTurnContext("tm1")
		if !ok || tc.State != store.TurnPendingRetry || tc.RetryCount != count {
			t.Fatalf("deferral %d: %+v", count, tc)
		}
		if sent := dl.messages(); len(sent) != 0 {
			t.Fatalf("deferral %d sent notices: %q", count, sent)
		}
		if dl.offs() != 0 {
			t.Fatalf("deferral %d stopped typing: %+v", count, dl.snapshot())
		}
		providerDue(t, srv.loop, tc.TurnID)
	}
	tc, _ := db.GetTurnContext("tm1")
	control, exists, err := db.store().ReadTurnControl(t.Context())
	sent := dl.messages()
	if tc.State != store.TurnDone || tc.RetryCount != 9 || len(sent) != 1 ||
		sent[0] != "Execution capacity unavailable. Automatic retries stopped." || exists || err != nil {
		t.Errorf("exhaustion: turn=%+v sent=%q control=%+v exists=%v err=%v", tc, sent, control, exists, err)
	}
	assertTypingCleared(t, &dl.typingDeliverer)
}
