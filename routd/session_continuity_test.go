package routd

import (
	"context"
	"errors"
	"net"
	"syscall"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

func TestKilledTurnResumesItsOwnSession(t *testing.T) {
	db := memDB(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})

	var sent []string
	runner := &recoveryRunner{run: runnerFn(func(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
		sent = append(sent, req.SessionID)
		if len(sent) == 1 {
			return runedv1.RunOutcome{}, &net.OpError{Op: "read", Err: syscall.ECONNRESET}
		}
		return runedv1.RunOutcome{Outcome: runedv1.OutcomeOK}, nil
	})}
	loop := NewLoop(db, runner, LoopConfig{})
	loop.StopQueue()
	doSetRoutes(t, db, []core.Route{{Match: "platform=slack", Target: "demo"}})
	_ = db.PutMessage(core.Message{ID: "m1", ChatJID: "slack:T/C/U", Sender: "u1",
		Content: "hi", Timestamp: time.Now().UTC(), Verb: "message"})

	if err := loop.processGroupMessages("slack:T/C/U"); err == nil {
		t.Fatal("the killed run must surface as an error so the batch re-feeds")
	}
	tc, ok := turns.TurnContextOf(db.Store, "m1")
	if !ok || tc.State != "pending_retry" || tc.RetryCount != 1 {
		t.Fatalf("interrupted turn not deferred: %+v", tc)
	}
	loop.q.SetClock(func() time.Time { return tc.NextAttemptAt })
	if err := loop.replay("m1"); err != nil {
		t.Fatalf("re-fed dispatch: %v", err)
	}
	if len(sent) != 2 {
		t.Fatalf("runs = %d, want 2", len(sent))
	}
	if sent[0] == "" {
		t.Fatal("the killed attempt ran with no session id; nothing it wrote can be resumed")
	}
	if sent[1] != sent[0] {
		t.Fatalf("re-fed turn resumes %q, the killed attempt ran %q", sent[1], sent[0])
	}
	if got := db.SessionID("demo", ""); got != sent[0] {
		t.Fatalf("persisted session = %q, want %q", got, sent[0])
	}
}

// An idle session whose reset fails is not resumed: the message waits and the
// next pass resets again before it runs.
func TestFailedIdleResetHoldsTheTurn(t *testing.T) {
	db := memDB(t)
	const jid, old = "slack:T/C/U", "expired-session"
	var sent []string
	runner := runnerFn(func(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
		sent = append(sent, req.SessionID)
		return runedv1.RunOutcome{Outcome: runedv1.OutcomeOK}, nil
	})
	loop := NewLoop(db, runner, LoopConfig{})
	loop.StopQueue()
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	doSetRoutes(t, db, []core.Route{{Match: "platform=slack", Target: "demo"}})
	if err := chats.SetSession(db.Store, "demo", "", old); err != nil {
		t.Fatal(err)
	}
	prior := core.Message{ID: "m0", ChatJID: jid, Sender: "u1", Content: "old", Timestamp: time.Now().Add(-72 * time.Hour)}
	if err := db.PutMessage(prior); err != nil {
		t.Fatal(err)
	}
	if err := chats.SetAgentCursor(db.Store, jid, messages.MessageCursor(prior)); err != nil {
		t.Fatal(err)
	}
	if err := db.PutMessage(core.Message{ID: "m1", ChatJID: jid, Sender: "u1", Content: "new",
		Timestamp: time.Now().UTC(), Verb: "message"}); err != nil {
		t.Fatal(err)
	}
	db.setRaw(&failOneSessionDelete{Store: db.raw()})

	if err := loop.processGroupMessages(jid); err == nil {
		t.Fatal("a failed reset must surface so the pass is retried")
	}
	if len(sent) != 0 {
		t.Fatalf("ran on session %q after the reset failed", sent[0])
	}
	if err := loop.processGroupMessages(jid); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || sent[0] == old {
		t.Fatalf("sessions sent = %q, want one new session", sent)
	}
}

type failOneSessionDelete struct {
	objstore.Store
	failed bool
}

func (s *failOneSessionDelete) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	for _, w := range writes {
		if !s.failed && w.Entity == schema.Sessions && w.Op == objstore.Delete {
			s.failed = true
			return false, errors.New("injected session delete failure")
		}
	}
	return s.Store.GuardedBatch(ctx, checks, writes)
}
