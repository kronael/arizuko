package chats

import (
	"context"
	"testing"

	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/objstore/dynstore"
	"github.com/kronael/arizuko/objstore/dynstore/dyntest"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

func TestChatThreadRepliesPreservesRowAcrossReopen(t *testing.T) {
	ctx := context.Background()
	cfg := dyntest.Config(t)
	cfg.Prefix = dynstore.TestPrefix()
	h, err := dynstore.Dial(cfg)
	if err != nil {
		t.Fatal(err)
	}
	entities := []string{schema.Chats, objstore.IndexEntity, schema.RoutdWork}
	for _, entity := range entities {
		if err := h.CreateEntity(ctx, entity); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, entity := range entities {
			if err := h.DropEntity(ctx, entity); err != nil {
				t.Error(err)
			}
		}
	})
	s := store.NewOver(h)
	const jid = "discord:g/channel"
	cursor := schema.MsgStamp(at(12), "message")
	if err := SetAgentCursor(s, jid, cursor); err != nil {
		t.Fatal(err)
	}
	if err := SetStickyGroup(s, jid, "team"); err != nil {
		t.Fatal(err)
	}
	if err := SetStickyTopic(s, jid, "topic"); err != nil {
		t.Fatal(err)
	}
	if err := SetChatIsGroup(s, jid, true); err != nil {
		t.Fatal(err)
	}
	if got, err := ChatThreadReplies(s, "unseen"); err != nil || got {
		t.Fatalf("unseen = %v, %v", got, err)
	}
	for _, step := range []struct {
		value *bool
		want  bool
	}{
		{new(false), false}, {new(true), true}, {nil, true},
	} {
		var ws store.WriteSet
		if err := SetChatThreadRepliesInto(s, &ws, jid, step.value); err != nil {
			t.Fatal(err)
		}
		if ws.Len() != 1 {
			t.Fatalf("writes = %d", ws.Len())
		}
		if err := s.Apply(ctx, &ws); err != nil {
			t.Fatal(err)
		}
		reopened, err := dynstore.Dial(cfg)
		if err != nil {
			t.Fatal(err)
		}
		s = store.NewOver(reopened)
		got, err := ChatThreadReplies(s, jid)
		if err != nil || got != step.want {
			t.Fatalf("preference = %v, %v; want %v", got, err, step.want)
		}
		cur, err := AgentCursor(s, jid)
		if err != nil || cur != cursor {
			t.Fatalf("cursor = %q, %v", cur, err)
		}
		group, topic, err := StickyPins(s, jid)
		if err != nil || group != "team" || topic != "topic" {
			t.Fatalf("pins = %q, %q, %v", group, topic, err)
		}
		isGroup, err := ChatIsGroup(s, jid)
		if err != nil || !isGroup {
			t.Fatalf("group = %v, %v", isGroup, err)
		}
	}
	var bad store.WriteSet
	if err := SetChatThreadRepliesInto(s, &bad, "", nil); err == nil || bad.Len() != 0 {
		t.Fatal("empty jid accepted")
	}
	if err := s.WriteEntities(ctx, nil, objstore.Write{Op: objstore.Merge, Entity: schema.Chats, Key: objstore.Key{Partition: schema.OwnerRoutd, Sort: jid}, Attrs: map[string]string{attrChatThreadReplies: "invalid"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := ChatThreadReplies(s, jid); err == nil {
		t.Fatal("invalid preference accepted")
	}
}
