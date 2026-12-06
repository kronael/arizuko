package routd

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/routd/turn"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

func TestBusyDefersAndReplaysSavedTurn(t *testing.T) {
	db, srv, runner := newTestRoutd(t)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	jid := "web:demo"
	now := time.Now().UTC()
	srv.loop.q.SetClock(func() time.Time { return now })
	input := core.Message{ID: "first", ChatJID: jid, Sender: "user", Content: "first question", Timestamp: now}
	if err := db.PutMessage(input); err != nil {
		t.Fatal(err)
	}
	runner.busy = true
	if err := srv.loop.processGroupMessages(jid); err != nil {
		t.Fatalf("busy: %v", err)
	}
	saved, ok := turns.TurnContextOf(db.Store, input.ID)
	if !ok || saved.State != schema.TurnPendingRetry || saved.RetryCount != 1 ||
		saved.NextAttemptAt != now.Add(30*time.Second) || len(saved.InputKeys) != 1 ||
		db.GetAgentCursor(jid) != saved.InputLast || saved.InputLast != messages.MessageCursor(input) {
		t.Fatalf("busy did not defer input: %+v cursor=%q", saved, db.GetAgentCursor(jid))
	}
	if err := db.PutMessage(core.Message{ID: "later", ChatJID: jid, Sender: "user", Content: "next question", Timestamp: now.Add(time.Second)}); err != nil {
		t.Fatal(err)
	}
	runner.busy, runner.gotTurn = false, ""
	if err := srv.loop.processGroupMessages(jid); err != nil {
		t.Fatal(err)
	}
	if err := srv.loop.replay(input.ID); err != nil || runner.gotTurn != "" {
		t.Fatalf("early replay: turn=%q err=%v", runner.gotTurn, err)
	}
	current, _ := turns.TurnContextOf(db.Store, input.ID)
	if !current.NextAttemptAt.Equal(saved.NextAttemptAt) || len(current.InputKeys) != 1 {
		t.Fatalf("new input changed deferred turn: %+v", current)
	}
	srv.loop.q = turn.New(turn.Config{MaxConcurrent: 1}, db.Store,
		processHost{loopHost{srv.loop}, func(string) error { return nil }})
	srv.loop.q.SetClock(func() time.Time { return saved.NextAttemptAt })
	if err := srv.loop.replay(input.ID); err != nil {
		t.Fatalf("due replay: %v", err)
	}
	completed, _ := turns.TurnContextOf(db.Store, input.ID)
	if runner.gotTurn != input.ID || completed.State != schema.TurnDone || completed.RetryCount != 1 ||
		!strings.Contains(runner.gotBatch, "first question") || strings.Contains(runner.gotBatch, `<message id="later"`) {
		t.Fatalf("saved replay: turn=%+v dispatched=%q batch=%s", completed, runner.gotTurn, runner.gotBatch)
	}
	if err := srv.loop.processGroupMessages(jid); err != nil || runner.gotTurn != "later" {
		t.Fatalf("next turn: dispatched=%q err=%v", runner.gotTurn, err)
	}
}

func TestBusySharesExecutionRetryBudget(t *testing.T) {
	db, loop, _ := recLoop(t)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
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
	if err := loop.processGroupMessages("web:demo"); err != nil {
		t.Fatal(err)
	}
	for count := 1; count < 10; count++ {
		tc, _ := turns.TurnContextOf(db.Store, "retry")
		if tc.State != schema.TurnPendingRetry || tc.RetryCount != count || launches != count {
			t.Fatalf("failure %d: turn=%+v launches=%d", count, tc, launches)
		}
		providerDue(t, loop, tc.TurnID)
	}
	tc, _ := turns.TurnContextOf(db.Store, "retry")
	if tc.State != schema.TurnDone || tc.RetryCount != 9 || launches != 10 {
		t.Fatalf("exhaustion: turn=%+v launches=%d", tc, launches)
	}
}

type busyChannel struct {
	typingChannel
	mu   sync.Mutex
	sent []string
}

func (d *busyChannel) Channel(_, _ string) (turn.Channel, bool) { return d, false }

func (d *busyChannel) SendOptionsCtx(_ context.Context, _, text string, _ []chanlib.Option, _, _, _, _, _ string) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.sent = append(d.sent, text)
	return "pid-1", nil
}

func (d *busyChannel) messages() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.sent...)
}

func TestBusyKeepsTypingAndDefersSilently(t *testing.T) {
	dl := &busyChannel{}
	runner := &stubRunner{t: t, busy: true}
	db, srv := newTypingRoutd(t, runner, dl)
	runner.srv = srv
	const jid = "slack:T/C/U1"
	seedTypingMsg(t, db, srv, jid)
	if err := srv.loop.processGroupMessages(jid); err != nil {
		t.Fatal(err)
	}
	tc, ok := turns.TurnContextOf(db.Store, "tm1")
	if !ok || tc.State != schema.TurnPendingRetry || tc.RetryCount != 1 || tc.StatusOwed != "" {
		t.Fatalf("deferred turn: %+v, found=%v", tc, ok)
	}
	if sent := dl.messages(); len(sent) != 0 {
		t.Errorf("busy sent notices: %q", sent)
	}
	events := dl.snapshot()
	if len(events) == 0 || !events[0].on || dl.offs() != 0 {
		t.Errorf("typing while deferred: %+v", events)
	}
	control, exists, err := turns.ReadTurnControl(t.Context(), db.Store)
	if err != nil || exists {
		t.Errorf("busy changed turn control: %+v exists=%v err=%v", control, exists, err)
	}
	runner.busy = false
	providerDue(t, srv.loop, tc.TurnID)
	tc, _ = turns.TurnContextOf(db.Store, tc.TurnID)
	if tc.State != schema.TurnDone || tc.RetryCount != 1 {
		t.Errorf("replayed turn: %+v", tc)
	}
	assertTypingCleared(t, &dl.typingChannel)
	if sent := dl.messages(); len(sent) != 1 || sent[0] != "hello back" {
		t.Errorf("busy replay sent unexpected messages: %q", sent)
	}
}

func TestBusyExhaustionDoesNotTripControl(t *testing.T) {
	dl := &busyChannel{}
	runner := &stubRunner{t: t, busy: true}
	db, srv := newTypingRoutd(t, runner, dl)
	runner.srv = srv
	const jid = "slack:T/C/U1"
	seedTypingMsg(t, db, srv, jid)
	if err := srv.loop.processGroupMessages(jid); err != nil {
		t.Fatal(err)
	}
	for count := 1; count < 10; count++ {
		tc, ok := turns.TurnContextOf(db.Store, "tm1")
		if !ok || tc.State != schema.TurnPendingRetry || tc.RetryCount != count {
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
	tc, _ := turns.TurnContextOf(db.Store, "tm1")
	control, exists, err := turns.ReadTurnControl(t.Context(), db.Store)
	sent := dl.messages()
	if tc.State != schema.TurnDone || tc.RetryCount != 9 || len(sent) != 1 ||
		sent[0] != "Execution capacity unavailable. Automatic retries stopped." || exists || err != nil {
		t.Errorf("exhaustion: turn=%+v sent=%q control=%+v exists=%v err=%v", tc, sent, control, exists, err)
	}
	assertTypingCleared(t, &dl.typingChannel)
}
