package feeds

import (
	"context"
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

func TestStatusDeliveryRevision(t *testing.T) {
	s := openTurnEntities(t)
	ctx := t.Context()
	msg := core.Message{ID: "status", ChatJID: "web:demo", TurnID: "turn", Verb: "status", BotMsg: true, Timestamp: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	queue := func(content, phase string) {
		t.Helper()
		if current, ok := messages.MessageByID(s, msg.ChatJID, msg.ID); ok {
			msg = current
		}
		if err := QueueStatus(ctx, s, msg, content, phase); err != nil {
			t.Fatal(err)
		}
		msg, _ = messages.MessageByID(s, msg.ChatJID, msg.ID)
	}
	pending := func() PendingMessage {
		t.Helper()
		rows, err := PendingOutbound(ctx, s, time.Now().Add(time.Hour), 10)
		if err != nil || len(rows) != 1 {
			t.Fatalf("pending=%+v err=%v", rows, err)
		}
		return rows[0]
	}
	queue("first failure", "waiting")
	first := pending()
	queue("second failure", "waiting")
	if got := pending(); got.ID != first.ID || got.Operation != "send" || got.Content != "second failure" {
		t.Fatalf("unsent revision did not coalesce: %+v", got)
	}
	if err := MarkDelivered(ctx, s, first.Message, "platform"); err != nil {
		t.Fatal(err)
	}
	edit := pending()
	if err := FailStatus(ctx, s, edit, retry.Failure{Kind: "transient"}); err != nil {
		t.Fatal(err)
	}
	if got := pending(); got.Attempts != 1 || got.Operation != "edit" {
		t.Fatalf("transient edit lost: %+v", got)
	}
	if err := FailStatus(ctx, s, pending(), retry.Failure{Kind: "transient"}); err != nil {
		t.Fatal(err)
	}
	if err := FailStatus(ctx, s, edit, retry.Failure{Kind: "transient"}); err != nil {
		t.Fatal(err)
	}
	if got := pending(); got.Attempts != 2 {
		t.Fatalf("stale failure reset attempts: %+v", got)
	}
	if edit.Operation != "edit" || edit.PlatformID != "platform" {
		t.Fatalf("stale send cleared newer revision: %+v", edit)
	}
	queue("finished", "cleared")
	if err := MarkDelivered(ctx, s, edit.Message, ""); err != nil {
		t.Fatal(err)
	}
	deletion := pending()
	if deletion.Operation != "delete" || deletion.PlatformID != "platform" {
		t.Fatalf("stale edit cleared delete: %+v", deletion)
	}
	if err := FailStatus(ctx, s, edit, retry.Failure{Kind: "permanent"}); err != nil {
		t.Fatal(err)
	}
	if got := pending(); got.Operation != "delete" {
		t.Fatalf("stale failure replaced delete: %+v", got)
	}
	if err := FailStatus(ctx, s, deletion, retry.Failure{Kind: "permanent"}); err != nil {
		t.Fatal(err)
	}
	dead, err := DeadLetters(ctx, s, "", 10)
	if err != nil || len(dead) != 1 || dead[0].Operation != "delete" || dead[0].Notice != retry.Notice("Delivery failed", retry.Decision{Stop: true}) {
		t.Fatalf("dead letters=%+v err=%v", dead, err)
	}
	if ok, err := ReplayDeadLetter(ctx, s, deletion.Message); err != nil || !ok {
		t.Fatalf("replay=%v %v", ok, err)
	}
	if got := pending(); got.Operation != "delete" || got.Notice != "" || got.Attempts != 0 {
		t.Fatalf("replay retained failure state or lost operation: %+v", got)
	}
	if err := MarkDelivered(ctx, s, deletion.Message, ""); err != nil {
		t.Fatal(err)
	}
	rows, err := PendingOutbound(ctx, s, time.Now().Add(time.Hour), 10)
	if err != nil || len(rows) != 0 {
		t.Fatalf("ack pending=%+v err=%v", rows, err)
	}
}

func TestStatusFailureDoesNotReplaceNewRevision(t *testing.T) {
	s := openTurnEntities(t)
	ctx := t.Context()
	m := core.Message{ID: "stale-status", ChatJID: "chat", Verb: "status", BotMsg: true, Timestamp: time.Now()}
	if err := QueueStatus(ctx, s, m, "old", "waiting"); err != nil {
		t.Fatal(err)
	}
	m, _ = messages.MessageByID(s, m.ChatJID, m.ID)
	stale := pendingForTest(t, s, m)
	if err := QueueStatus(ctx, s, m, "new", "waiting"); err != nil {
		t.Fatal(err)
	}
	if err := FailStatus(ctx, s, stale, retry.Failure{Kind: "permanent"}); err != nil {
		t.Fatal(err)
	}
	current := pendingForTest(t, s, m)
	if current.Content != "new" || current.Attempts != 0 || current.StatusRevision == stale.StatusRevision {
		t.Fatalf("new status replaced: %+v", current)
	}
	failed, err := DeadLetters(ctx, s, "", 10)
	if err != nil || len(failed) != 0 {
		t.Fatalf("stale status failed: %+v %v", failed, err)
	}
}

func TestStatusDeliveryReadRevision(t *testing.T) {
	s := openTurnEntities(t)
	msg := core.Message{ID: "status-read", ChatJID: "web:demo", Verb: "status", BotMsg: true, Timestamp: time.Now()}
	if err := QueueStatus(t.Context(), s, msg, "old", "waiting"); err != nil {
		t.Fatal(err)
	}
	msg, _ = messages.MessageByID(s, msg.ChatJID, msg.ID)
	key, err := messages.MessageKeyOf(msg)
	if err != nil {
		t.Fatal(err)
	}
	old, ok, err := s.ItemAt(t.Context(), schema.MessageDelivery, messages.DeliveryKey(core.MessageStatusPending, key))
	if err != nil || !ok {
		t.Fatalf("pointer %v %v", ok, err)
	}
	if err := QueueStatus(t.Context(), s, msg, "new", "waiting"); err != nil {
		t.Fatal(err)
	}
	rows, err := pendingFrom(t.Context(), s, []objstore.Item{old})
	if err != nil || len(rows) != 0 {
		t.Fatalf("mixed delivery revisions: %+v %v", rows, err)
	}
}

type statusAckInterleave struct {
	objstore.Store
	msg   core.Message
	armed bool
}

func (s *statusAckInterleave) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	for _, write := range writes {
		if s.armed && write.Entity == schema.MessageDelivery && write.Op == objstore.Delete {
			s.armed = false
			if err := QueueStatus(ctx, store.NewOver(s.Store), s.msg, "new", "waiting"); err != nil {
				return false, err
			}
			break
		}
	}
	return s.Store.GuardedBatch(ctx, checks, writes)
}

func TestStatusDeliveryAckCAS(t *testing.T) {
	s := openTurnEntities(t)
	msg := core.Message{ID: "ack-cas", ChatJID: "web:demo", Verb: "status", BotMsg: true, Timestamp: time.Now()}
	if err := QueueStatus(t.Context(), s, msg, "old", "waiting"); err != nil {
		t.Fatal(err)
	}
	msg, _ = messages.MessageByID(s, msg.ChatJID, msg.ID)
	injected := store.NewOver(&statusAckInterleave{Store: s.Obj(), msg: msg, armed: true})
	if err := MarkDelivered(t.Context(), injected, msg, "platform"); err != nil {
		t.Fatal(err)
	}
	pending, err := PendingOutbound(t.Context(), s, time.Now().Add(time.Hour), 10)
	if err != nil || len(pending) != 1 || pending[0].Content != "new" || pending[0].Operation != "edit" {
		t.Fatalf("ack raced past revision: %+v %v", pending, err)
	}
}

type statusQueueInterleave struct {
	objstore.Store
	msg   core.Message
	armed bool
}

func (s *statusQueueInterleave) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	if s.armed {
		for _, w := range writes {
			if w.Entity == schema.Messages && w.Attrs["status_revision"] != "" {
				s.armed = false
				if err := MarkDelivered(ctx, store.NewOver(s.Store), s.msg, "platform"); err != nil {
					return false, err
				}
				break
			}
		}
	}
	return s.Store.GuardedBatch(ctx, checks, writes)
}
func TestStatusDeliveryQueueTracksAcknowledgedID(t *testing.T) {
	s := openTurnEntities(t)
	msg := core.Message{ID: "queue-cas", ChatJID: "web:demo", Verb: "status", BotMsg: true, Timestamp: time.Now()}
	if err := QueueStatus(t.Context(), s, msg, "old", "waiting"); err != nil {
		t.Fatal(err)
	}
	msg, _ = messages.MessageByID(s, msg.ChatJID, msg.ID)
	injected := store.NewOver(&statusQueueInterleave{Store: s.Obj(), msg: msg, armed: true})
	if err := QueueStatus(t.Context(), injected, msg, "new", "waiting"); err == nil {
		t.Fatal("queued send after its platform acknowledgement")
	}
	msg, _ = messages.MessageByID(s, msg.ChatJID, msg.ID)
	if err := QueueStatus(t.Context(), s, msg, "new", "waiting"); err != nil {
		t.Fatal(err)
	}
	rows, err := PendingOutbound(t.Context(), s, time.Now().Add(time.Hour), 10)
	if err != nil || len(rows) != 1 || rows[0].Operation != "edit" || rows[0].PlatformID != "platform" {
		t.Fatalf("acknowledged send did not become edit: %+v %v", rows, err)
	}
}

// A status no sweep reads is refused rather than stored: a typo would park the
// row in a partition nothing drains.
func TestPutOutbound_RefusesAnUnknownStatus(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	err := PutOutbound(context.Background(), s, core.Message{ID: "m1", ChatJID: "tg:1", Sender: "bot", Content: "x", Timestamp: time.Now()}, "queued")
	if err == nil {
		t.Fatal("an unrecognised delivery status was accepted")
	}
}

func TestStatusRow_FoundBeforeDeliveryAndRewritten(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	owed := core.Message{
		ID: "st1", ChatJID: "tg:1", Sender: "demo", Content: "⏳ one", Verb: "status",
		TurnID: "t1", BotMsg: true, FromMe: true, Timestamp: time.Now(),
	}
	if err := PutOutbound(context.Background(), s, owed, core.MessageStatusPending); err != nil {
		t.Fatal(err)
	}
	if _, ok := messages.LastStatusRow(s, "tg:1", "t2"); ok {
		t.Fatal("another turn's status row was found")
	}
	row, ok := messages.LastStatusRow(s, "tg:1", "t1")
	if !ok || row.ID != "st1" || row.PlatformID != "" {
		t.Fatalf("an undelivered status row must be found: ok=%v row=%+v", ok, row)
	}
	if err := QueueStatus(context.Background(), s, row, "⏳ two", row.StatusPhase); err != nil {
		t.Fatal(err)
	}
	got, _ := messages.LastStatusRow(s, "tg:1", "t1")
	if got.Content != "⏳ two" {
		t.Fatalf("content = %q, want %q", got.Content, "⏳ two")
	}
	feed, err := RecentActivity(context.Background(), s, "", 10)
	if err != nil || len(feed) != 1 || feed[0].Preview != "⏳ two" {
		t.Fatalf("feed preview not rewritten with the content: %+v err=%v", feed, err)
	}
}
