package routd

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
)

// A conversation with a session is not told new_session because the root topic has none.
func TestNewSessionEventReadsTheTurnTopic(t *testing.T) {
	db := memDB(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	var prompts []string
	l := NewLoop(db, runnerFn(func(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
		prompts = append(prompts, req.MessageBatch)
		return runedv1.RunOutcome{Outcome: runedv1.OutcomeOK}, nil
	}), LoopConfig{})
	l.StopQueue()
	at := time.Now().Add(-time.Minute)
	for _, id := range []string{"m1", "m2", "m3"} {
		at = at.Add(time.Second)
		_ = db.PutMessage(core.Message{ID: id, ChatJID: "web:demo", Sender: "u", Topic: "a",
			Content: "question " + id, Timestamp: at})
		if err := l.processAndReplay("web:demo"); err != nil {
			t.Fatal(err)
		}
	}
	if len(prompts) != 3 {
		t.Fatalf("ran %d turns, want 3", len(prompts))
	}
	if sid, _ := chats.GetSession(db.Store, "demo", "a"); sid == "" {
		t.Fatal("conversation a holds no session after its first turn")
	}
	for i, prompt := range prompts[1:] {
		if strings.Contains(prompt, `event="new_session"`) {
			t.Errorf("turn %d of an existing conversation session is told new_session", i+2)
		}
	}
}

// The idle reset runs before the event, so the session it starts is told new_session.
func TestIdleResetSessionCarriesNewSessionEvent(t *testing.T) {
	db := memDB(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	doSetRoutes(t, db, []core.Route{{Match: "platform=telegram", Target: "demo"}})
	var got runedv1.RunRequest
	l := NewLoop(db, runnerFn(func(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
		got = req
		return runedv1.RunOutcome{Outcome: runedv1.OutcomeOK}, nil
	}), LoopConfig{})
	l.StopQueue()
	old := core.Message{ID: "m0", ChatJID: "telegram:1", Sender: "telegram:u1", Content: "hello",
		Timestamp: time.Now().Add(-72 * time.Hour), Verb: "message"}
	_ = db.PutMessage(old)
	_ = chats.SetAgentCursor(db.Store, "telegram:1", messages.MessageCursor(old))
	_ = chats.SetSession(db.Store, "demo", "", "sess-root")
	_ = db.PutMessage(core.Message{ID: "m1", ChatJID: "telegram:1", Sender: "telegram:u1",
		Content: "hello again", Timestamp: time.Now(), Verb: "message"})
	if err := l.processGroupMessages("telegram:1"); err != nil {
		t.Fatal(err)
	}
	if got.SessionID == "" || got.SessionID == "sess-root" {
		t.Fatalf("session = %q, want a fresh one", got.SessionID)
	}
	if !strings.Contains(got.MessageBatch, `event="new_session"`) {
		t.Errorf("the idle reset started session %q with no new_session event in its prompt", got.SessionID)
	}
}
