package messages

import (
	"context"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/storetest"
)

func putInput(t *testing.T, s *store.Store, jid, id string, at time.Time, bot bool) core.Message {
	t.Helper()
	m := core.Message{ID: id, ChatJID: jid, Sender: "u", Content: "q", Timestamp: at, BotMsg: bot}
	if err := PutMessage(s, m); err != nil {
		t.Fatal(err)
	}
	return m
}

func hasInputBefore(t *testing.T, s *store.Store, jid string, before core.Message) bool {
	t.Helper()
	cursors, err := chats.InputCursorsBefore(context.Background(), s, MessageCursor(before))
	if err != nil {
		t.Fatal(err)
	}
	_, ok := cursors[jid]
	return ok
}

// A chat answers for its oldest waiting row, whatever arrived after it, and a
// row appended once the cursor has passed every waiting one starts the span
// again.
func TestInputSpanTracksTheOldestWaitingRow(t *testing.T) {
	s := storetest.OpenMem(t)
	now := time.Now().UTC()
	const jid = "web:a"
	putInput(t, s, jid, "first", now, false)
	putInput(t, s, jid, "reply", now.Add(time.Second), true)
	later := putInput(t, s, jid, "later", now.Add(3*time.Second), false)
	mid := core.Message{ID: "mid", ChatJID: "web:b", Timestamp: now.Add(2 * time.Second)}
	if !hasInputBefore(t, s, jid, mid) {
		t.Fatal("the waiting row before the bound was not answered")
	}
	if hasInputBefore(t, s, jid, core.Message{ID: "early", Timestamp: now.Add(-time.Second)}) {
		t.Fatal("a chat whose waiting rows all follow the bound was answered")
	}
	if err := chats.SetAgentCursor(s, jid, MessageCursor(later)); err != nil {
		t.Fatal(err)
	}
	if hasInputBefore(t, s, jid, mid) {
		t.Fatal("a chat with every row consumed was answered")
	}
	putInput(t, s, jid, "next", now.Add(5*time.Second), false)
	if hasInputBefore(t, s, jid, core.Message{ID: "x", Timestamp: now.Add(4 * time.Second)}) {
		t.Fatal("the span did not restart past the cursor")
	}
}
