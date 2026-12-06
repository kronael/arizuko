package turns

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
)

func TestInputCursorsReadTheChatsPartitionOnce(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	now := time.Now()
	for i := range 40 {
		m := putInput(t, s, fmt.Sprintf("chat:%d", i), "noise", now.Add(time.Hour), false)
		if i%2 == 0 {
			if err := chats.AdvanceAgentCursor(s, m.ChatJID, messages.MessageCursor(m)); err != nil {
				t.Fatal(err)
			}
		}
	}
	m := putInput(t, s, "chat:due", "one", now, false)
	c := &storetest.ReadCounter{Store: s.Obj()}
	reader := store.NewOver(c)
	got, err := chats.InputCursorsBefore(t.Context(), reader, messages.MessageCursor(m))
	if _, ok := got[m.ChatJID]; err != nil || len(got) != 1 || !ok || c.Rows != 41 {
		t.Fatalf("candidates=%v rows=%d err=%v", got, c.Rows, err)
	}
	if err := chats.AdvanceAgentCursor(s, m.ChatJID, messages.MessageCursor(m)); err != nil {
		t.Fatal(err)
	}
	c.Rows = 0
	got, err = chats.InputCursorsBefore(t.Context(), reader, messages.MessageCursor(m))
	if err != nil || len(got) != 0 || c.Rows != 41 {
		t.Fatalf("consumed=%v rows=%d err=%v", got, c.Rows, err)
	}
}
func TestInputIndexHandlesLongCursorTies(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	now := time.Now()
	cursor := schema.MsgStamp(core.TS(now), strings.Repeat("z", 993))
	key, _ := chats.ChatKey("chat:wide")
	if err := s.WriteEntities(t.Context(), nil, objstore.Write{Op: objstore.Put, Entity: schema.Chats, Key: key, Attrs: map[string]string{schema.AttrChatInputFirst: cursor, schema.AttrChatInputLast: cursor}}); err != nil {
		t.Fatal(err)
	}
	got, err := chats.InputCursorsBefore(t.Context(), s, schema.MsgStamp(core.TS(now), "a"))
	if err != nil || len(got) != 0 {
		t.Fatalf("later tie=%v err=%v", got, err)
	}
	got, err = chats.InputCursorsBefore(t.Context(), s, cursor)
	if err != nil || len(got) != 1 {
		t.Fatalf("same tie=%v err=%v", got, err)
	}
}

func TestLiveTurnsInFolderReadTheLivePartitionOnce(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	for i := range 41 {
		folder := "other"
		if i == 0 {
			folder = "mine"
		}
		key, _ := schema.TurnKey(fmt.Sprint(i))
		if err := s.WriteEntities(t.Context(), nil, objstore.Write{Op: objstore.Put, Entity: schema.TurnContexts, Key: key, Attrs: map[string]string{schema.AttrTurnState: schema.TurnRunning, schema.AttrTurnFolder: folder}}); err != nil {
			t.Fatal(err)
		}
	}
	c := &storetest.ReadCounter{Store: s.Obj()}
	turns, err := LiveTurnsInFolder(t.Context(), store.NewOver(c), "mine")
	if err != nil || len(turns) != 1 || turns[0].Folder != "mine" || c.Rows != 41 {
		t.Fatalf("turns=%v rows=%d err=%v", turns, c.Rows, err)
	}
}
func TestInputIndexMigrationRunsOnce(t *testing.T) {
	s, raw := storetest.OpenRaw(t)
	defer s.Close()
	cursor := schema.MsgStamp(core.TS(time.Now()), "legacy")
	key, _ := chats.ChatKey("chat:legacy")
	tk, _ := schema.TurnKey("legacy")
	ok, err := raw.GuardedBatch(t.Context(), nil, []objstore.Write{
		{Op: objstore.Put, Entity: schema.Chats, Key: key, Attrs: map[string]string{schema.AttrChatInputFirst: cursor, schema.AttrChatInputLast: cursor}},
		{Op: objstore.Put, Entity: schema.TurnContexts, Key: tk, Attrs: map[string]string{schema.AttrTurnState: schema.TurnRunning, schema.AttrTurnFolder: "mine"}},
	})
	if err != nil || !ok {
		t.Fatalf("legacy %v %v", ok, err)
	}
	if err := s.MigrateStateIndexes(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, err := chats.InputCursorsBefore(t.Context(), s, cursor); err != nil || len(got) != 1 {
		t.Fatalf("migrated chat %v %v", got, err)
	}
	if got, err := LiveTurnsInFolder(t.Context(), s, "mine"); err != nil || len(got) != 1 {
		t.Fatalf("migrated turn %v %v", got, err)
	}
	c := &storetest.ReadCounter{Store: s.Obj()}
	if err := store.NewOver(c).MigrateStateIndexes(t.Context()); err != nil || c.Rows != 7 {
		t.Fatalf("repeat reads=%d err=%v", c.Rows, err)
	}
}

type inputAppendRace struct {
	objstore.Store
	hook func()
}

func (r *inputAppendRace) Query(ctx context.Context, q objstore.Query) ([]objstore.Item, error) {
	rows, err := r.Store.Query(ctx, q)
	if q.Entity == schema.Chats && q.Key.Op == objstore.ExactKey && r.hook != nil {
		hook := r.hook
		r.hook = nil
		hook()
	}
	return rows, err
}
func TestInputSpanKeepsConcurrentAppend(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	now := time.Now()
	old := putInput(t, s, "chat:one", "old", now, false)
	if err := chats.AdvanceAgentCursor(s, old.ChatJID, messages.MessageCursor(old)); err != nil {
		t.Fatal(err)
	}
	var earlier core.Message
	race := &inputAppendRace{Store: s.Obj(), hook: func() {
		var err error
		earlier, err = messages.AppendMessage(s, core.Message{ID: "earlier", ChatJID: old.ChatJID, Sender: "u", Content: "earlier", Timestamp: now.Add(time.Second)})
		if err != nil {
			t.Fatal(err)
		}
	}}
	later, err := messages.AppendMessage(store.NewOver(race), core.Message{ID: "later", ChatJID: old.ChatJID, Sender: "u", Content: "later", Timestamp: now.Add(time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	got, err := chats.InputCursorsBefore(t.Context(), s, messages.MessageCursor(earlier))
	if err != nil || len(got) != 1 {
		t.Fatalf("lost earlier input: %v %v", got, err)
	}
	if err := chats.AdvanceAgentCursor(s, old.ChatJID, messages.MessageCursor(earlier)); err != nil {
		t.Fatal(err)
	}
	got, err = chats.InputCursorsBefore(t.Context(), s, messages.MessageCursor(later))
	if err != nil || len(got) != 1 {
		t.Fatalf("lost later input: %v %v", got, err)
	}
}
