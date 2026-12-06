package feeds

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/retry"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
)

func TestMessageWorkReadsOnlyItsKeys(t *testing.T) {
	s, raw := storetest.OpenRaw(t)
	defer s.Close()
	now := time.Now()
	for i := range 40 {
		m := core.Message{ID: fmt.Sprint(i), ChatJID: "chat", Timestamp: now.Add(time.Duration(i) * time.Second), Sender: "user"}
		if i == 0 {
			m.Source = "adapter"
		}
		if i == 1 {
			m.BotMsg, m.Verb, m.TurnID, m.StatusPhase = true, "status", "turn", "final"
		}
		if i == 2 {
			m.BotMsg, m.TurnID = true, "turn"
		}
		if err := messages.PutMessage(s, m); err != nil {
			t.Fatal(err)
		}
	}
	c := &storetest.ReadCounter{Store: raw}
	r := store.NewOver(c)
	checks := map[string]func() bool{
		"identity": func() bool { m, ok := messages.MessageByID(r, "chat", "1"); return ok && m.ID == "1" },
		"status":   func() bool { m, ok := messages.LastStatusRow(r, "chat", "turn"); return ok && m.ID == "1" },
		"progress": func() bool {
			ms, err := messages.ActiveProgress(r, "chat", "", "turn")
			return err == nil && len(ms) == 1
		},
		"source": func() bool { return messages.LatestSource(t.Context(), r, "chat") == "adapter" },
		"reply":  func() bool { return messages.TurnHasBotReply(r, "chat", "turn") },
		"frames": func() bool {
			ms, err := messages.TurnFrames(r, "chat", "turn", "", 10)
			return err == nil && len(ms) == 1
		},
		"poll": func() bool {
			ms, err := messages.BotRepliesSince(r, "chat", now.Add(time.Second), 10)
			return err == nil && len(ms) == 1
		},
	}
	for name, check := range checks {
		t.Run(name, func(t *testing.T) {
			c.Rows = 0
			if !check() || c.Rows > 2 {
				t.Fatalf("%s read %d rows or returned wrong work", name, c.Rows)
			}
		})
	}
}

func TestDeliveryUsesClampedMessageCoordinate(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	m := core.Message{ID: "z", ChatJID: "chat", Timestamp: time.Now().Add(-time.Hour), BotMsg: true}
	if err := messages.PutMessage(s, m); err != nil {
		t.Fatal(err)
	}
	m.ID = "a"
	if err := PutOutbound(t.Context(), s, m, core.MessageStatusPending); err != nil {
		t.Fatal(err)
	}
	if n, dead, err := RecordDeliveryFailure(t.Context(), s, pendingForTest(t, s, m), retry.Failure{Kind: "transient"}); err != nil || dead || n != 1 {
		t.Fatalf("clamped delivery lost: %d %v %v", n, dead, err)
	}
	if err := MarkDelivered(t.Context(), s, m, "accepted"); err != nil {
		t.Fatal(err)
	}
	if due, err := PendingOutbound(t.Context(), s, time.Now().Add(time.Hour), 10); err != nil || len(due) != 0 {
		t.Fatalf("clamped delivery not acknowledged: %v %v", due, err)
	}
	got, ok := messages.MessageByID(s, "chat", "accepted")
	if !ok || got.ID != m.ID {
		t.Fatalf("platform identity lost: %v", got)
	}
}

func TestMessageIndexMigrationPreservesLegacyRows(t *testing.T) {
	s, raw := storetest.OpenRaw(t)
	defer s.Close()
	m := core.Message{ID: "legacy", ChatJID: "chat", Timestamp: time.Now(), BotMsg: true, PlatformID: "platform"}
	key, err := messages.MessageKeyOf(m)
	if err != nil {
		t.Fatal(err)
	}
	ok, err := raw.GuardedBatch(t.Context(), nil, []objstore.Write{
		{Op: objstore.Put, Entity: schema.Chats, Key: objstore.Key{Partition: schema.OwnerRoutd, Sort: m.ChatJID}},
		{Op: objstore.Put, Entity: schema.Messages, Key: key, Attrs: messages.MessageAttrs(m)},
	})
	if err != nil || !ok {
		t.Fatalf("seed legacy: %v %v", ok, err)
	}
	if err := s.MigrateStateIndexes(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{m.ID, m.PlatformID} {
		if got, ok := messages.MessageByID(s, m.ChatJID, id); !ok || got.ID != m.ID {
			t.Fatalf("legacy identity %s lost: %v", id, got)
		}
	}
	c := &storetest.ReadCounter{Store: raw}
	if err := store.NewOver(c).MigrateStateIndexes(t.Context()); err != nil || c.Rows != 7 {
		t.Fatalf("repeat migration: %v rows=%d", err, c.Rows)
	}
}

func TestMessageIndexKeepsKeyBudgetAndCursor(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	now := time.Now()
	for _, id := range []string{"a", "a1", strings.Repeat("x", 512)} {
		m := core.Message{ID: id, ChatJID: "chat", Timestamp: now, BotMsg: true, TurnID: "turn"}
		if ok, err := PutOutboundOnce(t.Context(), s, m); err != nil || !ok {
			t.Fatalf("append id length %d: %v %v", len(id), ok, err)
		}
	}
	rows, err := messages.TurnFrames(s, "chat", "turn", "a", 10)
	if err != nil || len(rows) != 2 || rows[0].ID != "a1" {
		t.Fatalf("frames after prefix ID: %v %v", rows, err)
	}
}

func TestMessageObservationRespectsIndexedBatchLimit(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	var msgs []core.Message
	for i := range 49 {
		m, err := messages.AppendMessage(s, core.Message{ID: fmt.Sprint(i), ChatJID: "chat", Timestamp: time.Now(), Sender: "user"})
		if err != nil {
			t.Fatal(err)
		}
		msgs = append(msgs, m)
	}
	if err := MarkMessagesObserved(t.Context(), s, "folder", msgs); err != nil {
		t.Fatal(err)
	}
}

func TestMessageIndexKeepsPrefixCursor(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	now := time.Now()
	for _, id := range []string{"a", "a1"} {
		if _, err := PutOutboundOnce(t.Context(), s, core.Message{ID: id, ChatJID: "chat", Timestamp: now, BotMsg: true, TurnID: "turn"}); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := messages.TurnFrames(s, "chat", "turn", "a", 10)
	if err != nil || len(rows) != 1 || rows[0].ID != "a1" {
		t.Fatalf("frames after prefix ID: %v %v", rows, err)
	}
}

func TestMessageIndexAcceptsFullWidthKeys(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	m := core.Message{ID: strings.Repeat("x", 993), ChatJID: strings.Repeat("c", 1000), Timestamp: time.Now(), BotMsg: true}
	if ok, err := PutOutboundOnce(t.Context(), s, m); err != nil || !ok {
		t.Fatalf("full-width message: %v %v", ok, err)
	}
	if got, ok := messages.MessageByID(s, m.ChatJID, m.ID); !ok || got.ID != m.ID {
		t.Fatal("full-width identity missing")
	}
	if err := s.MigrateStateIndexes(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := MarkDelivered(t.Context(), s, m, "delivered"); err != nil {
		t.Fatal(err)
	}
}
