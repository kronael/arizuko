package tests

import (
	"fmt"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/tests/testutils"
)

// timedMessage is the row the scheduler's fire posts to routd's POST
// /v1/messages: a trigger from the scheduler, with the sender that names it.
func timedMessage(t *testing.T, s *store.Store, id, jid, content string, at time.Time) {
	t.Helper()
	if err := messages.PutMessage(s, core.Message{
		ID: id, ChatJID: jid, Sender: "timed", Content: content,
		Timestamp: at, Verb: "message",
	}); err != nil {
		t.Fatal("timed message:", err)
	}
}

// openSharedDB returns routd's tables twice: through the shared store library
// six daemons hold, and as the handle a caller addresses items on directly.
func openSharedDB(t *testing.T) (*store.Store, objstore.Store) {
	t.Helper()
	s := testutils.NewRoutdStore(t)
	return s, s.Obj()
}

// The scheduler sets sender='timed'. What decides whether a row is the agent's own
// output is the is_bot_message FLAG and nothing else — no name is inspected —
// so a scheduler row whose sender merely LOOKS like a bot name is still a
// trigger the dispatch batch keeps.
func TestTimedMessagesAreNotTheAgentsOwnOutput(t *testing.T) {
	s, _ := openSharedDB(t)

	now := time.Now()
	timedMessage(t, s, "sched-f1", "tg:300", "scheduled msg", now)
	if err := messages.PutMessage(s, core.Message{
		ID: "sched-f2", ChatJID: "tg:300", Sender: "timed-bot", Content: "also a trigger",
		Timestamp: now.Add(time.Second), Verb: "message",
	}); err != nil {
		t.Fatal(err)
	}

	msgs, err := messages.NewMessagesForChat(t.Context(), s, "tg:300", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 2 {
		t.Fatalf("expected 2 msgs, got %d", len(msgs))
	}
	for _, m := range msgs {
		if m.BotMsg {
			t.Errorf("%s reads as the agent's own output; only the flag decides that", m.ID)
		}
	}
}

func TestTimedMultipleMessagesOrdered(t *testing.T) {
	s, _ := openSharedDB(t)

	base := time.Now()
	for i := range 5 {
		timedMessage(t, s, fmt.Sprintf("sched-ord-%d", i), "tg:400",
			fmt.Sprintf("msg-%d", i), base.Add(time.Duration(i)*time.Second))
	}

	msgs, err := messages.NewMessagesForChat(t.Context(), s, "tg:400", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 5 {
		t.Fatalf("expected 5 messages, got %d", len(msgs))
	}
	for i, m := range msgs {
		want := fmt.Sprintf("msg-%d", i)
		if m.Content != want {
			t.Errorf("msg[%d] = %q, want %q", i, m.Content, want)
		}
	}
}
