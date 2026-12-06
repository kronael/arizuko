package feeds

import (
	"context"
	"fmt"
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

func pendingForTest(t *testing.T, s *store.Store, m core.Message) PendingMessage {
	t.Helper()
	pending, ok, err := PendingDelivery(t.Context(), s, m)
	if err != nil || !ok {
		t.Fatalf("pending delivery: %v %v", ok, err)
	}
	return pending
}

func TestOutboundDueRowsCannotHideBehindBackoff(t *testing.T) {
	s, raw := storetest.OpenRaw(t)
	defer s.Close()
	now := time.Now()
	for i := range 201 {
		m := core.Message{ID: fmt.Sprint(i), ChatJID: "chat", Sender: "bot", Content: "owed", BotMsg: true, Timestamp: now.Add(-2*time.Hour + time.Duration(i)*time.Nanosecond)}
		if i == 200 {
			m.Timestamp = now.Add(-time.Minute)
		}
		if err := PutOutbound(t.Context(), s, m, core.MessageStatusPending); err != nil {
			t.Fatal(err)
		}
		if i < 200 {
			if _, _, err := RecordDeliveryFailure(t.Context(), s, pendingForTest(t, s, m), retry.Failure{Kind: "transient"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	c := &storetest.ReadCounter{Store: raw}
	reader := store.NewOver(c)
	due, err := PendingOutbound(t.Context(), reader, now, 200)
	if err != nil || len(due) != 1 || due[0].ID != "200" || c.Rows != 3 {
		t.Fatalf("due count=%d err=%v rows=%d", len(due), err, c.Rows)
	}
	if err := MarkDelivered(t.Context(), s, due[0].Message, "pid"); err != nil {
		t.Fatal(err)
	}
	c.Rows = 0
	if due, err := PendingOutbound(t.Context(), reader, now, 200); err != nil || len(due) != 0 || c.Rows != 0 {
		t.Fatalf("acknowledged work: %v %v rows=%d", due, err, c.Rows)
	}
}
func TestOutboundFailureSchedulesFromAttempt(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	now := time.Now()
	m := core.Message{ID: "old", ChatJID: "chat", Sender: "bot", Content: "owed", BotMsg: true, Timestamp: now.Add(-24 * time.Hour)}
	if err := PutOutbound(t.Context(), s, m, core.MessageStatusPending); err != nil {
		t.Fatal(err)
	}
	if n, dead, err := RecordDeliveryFailure(t.Context(), s, pendingForTest(t, s, m), retry.Failure{Kind: "transient"}); err != nil || n != 1 || dead {
		t.Fatalf("failure=%d %v %v", n, dead, err)
	}
	if due, err := PendingOutbound(t.Context(), s, now.Add(29*time.Second), 10); err != nil || len(due) != 0 {
		t.Fatalf("early retry: %v %v", due, err)
	}
	due, err := PendingOutbound(t.Context(), s, now.Add(31*time.Second), 10)
	if err != nil || len(due) != 1 || due[0].NextAttemptAt.Before(now.Add(30*time.Second)) {
		t.Fatalf("deadline lost: %v %v", due, err)
	}
}

func TestOutboundTenthFailureStops(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	m := core.Message{ID: "ten", ChatJID: "chat", Sender: "bot", BotMsg: true, Timestamp: time.Now()}
	if err := PutOutbound(t.Context(), s, m, core.MessageStatusPending); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 10; i++ {
		n, dead, err := RecordDeliveryFailure(t.Context(), s, pendingForTest(t, s, m), retry.Failure{Kind: "transient"})
		if err != nil || n != i || dead != (i == 10) {
			t.Fatalf("failure %d: n=%d dead=%v err=%v", i, n, dead, err)
		}
	}
	failed, err := DeadLetters(t.Context(), s, "", 10)
	if err != nil || len(failed) != 1 || failed[0].Attempts != 10 || !failed[0].NextAttemptAt.IsZero() {
		t.Fatalf("terminal delivery: %+v %v", failed, err)
	}
	if rows, err := PendingOutbound(t.Context(), s, time.Now().Add(24*time.Hour), 10); err != nil || len(rows) != 0 {
		t.Fatalf("terminal delivery remains due: %+v %v", rows, err)
	}
}

func TestOutboundFailureRespectsRetryAtAndExpiry(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	now := time.Now().UTC()
	retryAt := now.Add(2 * time.Hour).Truncate(time.Millisecond)
	for _, expiry := range []time.Time{retryAt.Add(time.Hour), retryAt} {
		m := core.Message{ID: expiry.String(), ChatJID: "chat", Sender: "bot", BotMsg: true, Timestamp: now}
		if _, err := messages.AppendMessageWith(t.Context(), s, m, core.MessageStatusPending, messages.MessageOptions{Exact: true, Delivery: map[string]string{"expires_at": core.TS(expiry)}}); err != nil {
			t.Fatal(err)
		}
		n, dead, err := RecordDeliveryFailure(t.Context(), s, pendingForTest(t, s, m), retry.Failure{Kind: "transient", RetryAt: retryAt})
		if err != nil || n != 1 || dead != expiry.Equal(retryAt) {
			t.Fatalf("expiry %v: n=%d dead=%v err=%v", expiry, n, dead, err)
		}
		if !dead {
			row, ok, err := PendingDelivery(t.Context(), s, m)
			if err != nil || !ok || !row.NextAttemptAt.Equal(retryAt) {
				t.Fatalf("persisted deadline: %+v %v %v", row, ok, err)
			}
		}
	}
}

type deliveryRace struct {
	objstore.Store
	other      *store.Store
	m          core.Message
	ack, fired bool
}

func (r *deliveryRace) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	if !r.fired {
		r.fired = true
		if r.ack {
			if err := MarkDelivered(ctx, r.other, r.m, "accepted"); err != nil {
				return false, err
			}
		} else {
			pending, ok, err := PendingDelivery(ctx, r.other, r.m)
			if err != nil || !ok {
				return false, fmt.Errorf("pending: %v %v", ok, err)
			}
			if _, _, err := RecordDeliveryFailure(ctx, r.other, pending, retry.Failure{Kind: "transient"}); err != nil {
				return false, err
			}
		}
	}
	return r.Store.GuardedBatch(ctx, checks, writes)
}
func TestOutboundFailureKeepsConcurrentTransitions(t *testing.T) {
	for _, ack := range []bool{false, true} {
		t.Run(fmt.Sprint(ack), func(t *testing.T) {
			s, raw := storetest.OpenRaw(t)
			defer s.Close()
			m := core.Message{ID: "race", ChatJID: "chat", Sender: "bot", Content: "owed", BotMsg: true, Timestamp: time.Now().Add(-time.Hour)}
			if err := PutOutbound(t.Context(), s, m, core.MessageStatusPending); err != nil {
				t.Fatal(err)
			}
			pending := pendingForTest(t, s, m)
			race := store.NewOver(&deliveryRace{Store: raw, other: s, m: m, ack: ack})
			n, dead, err := RecordDeliveryFailure(t.Context(), race, pending, retry.Failure{Kind: "transient"})
			if err != nil || dead {
				t.Fatalf("concurrent transition lost: n=%d dead=%v err=%v", n, dead, err)
			}
			if n != 0 {
				t.Fatalf("stale failure count=%d, want 0", n)
			}
			if !ack {
				if got := pendingForTest(t, s, m); got.Attempts != 1 {
					t.Fatalf("concurrent failure count=%d", got.Attempts)
				}
			}
			if ack {
				if due, err := PendingOutbound(t.Context(), s, time.Now().Add(time.Hour), 10); err != nil || len(due) != 0 {
					t.Fatalf("delivery resurrected: %v %v", due, err)
				}
				if failed, err := DeadLetters(t.Context(), s, "", 10); err != nil || len(failed) != 0 {
					t.Fatalf("acknowledged delivery failed: %v %v", failed, err)
				}
			}
		})
	}
}

func TestOutboundStaleSnapshotDoesNotReplaceDelivery(t *testing.T) {
	s := storetest.OpenMem(t)
	m := core.Message{ID: "stale", ChatJID: "chat", Sender: "bot", BotMsg: true, Timestamp: time.Now().Add(-time.Hour)}
	if err := PutOutbound(t.Context(), s, m, core.MessageStatusPending); err != nil {
		t.Fatal(err)
	}
	stale := pendingForTest(t, s, m)
	due := time.Now().Add(3 * time.Hour).UTC().Truncate(time.Millisecond)
	if err := s.WriteEntities(t.Context(), nil, objstore.Write{Op: objstore.Update, Entity: schema.MessageDelivery, Key: stale.observed.Key, Attrs: map[string]string{"next_attempt_at": core.TS(due)}}); err != nil {
		t.Fatal(err)
	}
	if n, dead, err := RecordDeliveryFailure(t.Context(), s, stale, retry.Failure{Kind: "permanent"}); err != nil || n != 0 || dead {
		t.Fatalf("stale failure: %d %v %v", n, dead, err)
	}
	if err := DeadLetter(t.Context(), s, stale, stale.Attempts); err != nil {
		t.Fatal(err)
	}
	got := pendingForTest(t, s, m)
	if got.Attempts != 0 || !got.NextAttemptAt.Equal(due) {
		t.Fatalf("newer delivery replaced: %+v", got)
	}
	failed, err := DeadLetters(t.Context(), s, "", 10)
	if err != nil || len(failed) != 0 {
		t.Fatalf("stale dead letter: %+v %v", failed, err)
	}
}

func TestStatusAcknowledgementClearsConcurrentFailure(t *testing.T) {
	s := openTurnEntities(t)
	m := core.Message{ID: "status", ChatJID: "chat", Verb: "status", BotMsg: true, Timestamp: time.Now()}
	if err := QueueStatus(t.Context(), s, m, "waiting", "waiting"); err != nil {
		t.Fatal(err)
	}
	m, _ = messages.MessageByID(s, m.ChatJID, m.ID)
	p, ok, err := PendingDelivery(t.Context(), s, m)
	if err != nil || !ok {
		t.Fatalf("pending: %v %v", ok, err)
	}
	if err := FailStatus(t.Context(), s, p, retry.Failure{Kind: "permanent"}); err != nil {
		t.Fatal(err)
	}
	if err := MarkDelivered(t.Context(), s, m, "accepted"); err != nil {
		t.Fatal(err)
	}
	if failed, err := DeadLetters(t.Context(), s, "", 10); err != nil || len(failed) != 0 {
		t.Fatalf("acknowledged status failed: %v %v", failed, err)
	}
}

func TestFirstOutboundFailure(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	now := time.Now().UTC()
	due := now.Add(time.Hour).Truncate(time.Millisecond)
	m := core.Message{ID: "first", ChatJID: "chat", Content: "original", BotMsg: true, Timestamp: now}
	d, err := PutOutboundFailure(t.Context(), s, m, retry.Failure{Kind: "transient", RetryAt: due})
	if err != nil || d.Failures != 1 || d.Stop || !d.NextAt.Equal(due) {
		t.Fatalf("decision=%+v err=%v", d, err)
	}
	pending := pendingForTest(t, s, m)
	if pending.Attempts != 1 || !pending.NextAttemptAt.Equal(due) {
		t.Fatalf("pending=%+v", pending)
	}
	m.Content = "replacement"
	again, err := PutOutboundFailure(t.Context(), s, m, retry.Failure{Kind: "permanent"})
	if err != nil || again != d {
		t.Fatalf("duplicate=%+v err=%v", again, err)
	}
	pending = pendingForTest(t, s, m)
	if pending.Content != "original" || pending.Attempts != 1 || !pending.NextAttemptAt.Equal(due) {
		t.Fatalf("duplicate pending=%+v", pending)
	}
	if err := MarkDelivered(t.Context(), s, pending.Message, "pid"); err != nil {
		t.Fatal(err)
	}
	again, err = PutOutboundFailure(t.Context(), s, m, retry.Failure{Kind: "transient"})
	if err != nil || again != (retry.Decision{}) {
		t.Fatalf("sent duplicate=%+v err=%v", again, err)
	}
	terminal := core.Message{ID: "terminal", ChatJID: "chat", BotMsg: true, Timestamp: now}
	d, err = PutOutboundFailure(t.Context(), s, terminal, retry.Failure{Kind: "permanent"})
	if err != nil || !d.Stop || d.Failures != 1 || !d.NextAt.IsZero() {
		t.Fatalf("terminal=%+v err=%v", d, err)
	}
	key, err := DeliveryMessageKey(t.Context(), s, terminal)
	if err != nil {
		t.Fatal(err)
	}
	item, ok, err := s.ItemAt(t.Context(), schema.MessageDelivery, messages.DeliveryKey(core.MessageStatusFailed, key))
	if err != nil || !ok || item.Attrs["next_attempt_at"] != "" {
		t.Fatalf("terminal item=%+v ok=%v err=%v", item, ok, err)
	}
	dueRows, err := PendingOutbound(t.Context(), s, time.Now().Add(24*time.Hour), 10)
	if err != nil || len(dueRows) != 0 {
		t.Fatalf("terminal due=%+v err=%v", dueRows, err)
	}
	dead, err := DeadLetters(t.Context(), s, "", 10)
	if err != nil || len(dead) != 1 || dead[0].Attempts != 1 || !dead[0].NextAttemptAt.IsZero() {
		t.Fatalf("dead=%+v err=%v", dead, err)
	}
}

// `sent` is the ABSENCE of a delivery item, so a plain append owes nothing and
// a row that still owes one is what the retry sweep reads.
func TestPutMessage_OwesNoDelivery(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	ctx := context.Background()
	now := time.Now()
	if err := messages.PutMessage(s, core.Message{
		ID: "m1", ChatJID: "tg:1", Sender: "user",
		Content: "hi", Timestamp: now,
	}); err != nil {
		t.Fatal(err)
	}
	if n := storetest.CountItems(t, s, schema.MessageDelivery, core.MessageStatusPending); n != 0 {
		t.Errorf("pending after a plain append = %d, want 0 (sent is the absence)", n)
	}
	dead, err := DeadLetters(ctx, s, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(dead) != 0 {
		t.Errorf("dead letters after a plain append = %d, want 0", len(dead))
	}

	owed := core.Message{ID: "m2", ChatJID: "tg:1", Sender: "bot", Content: "reply",
		Timestamp: now.Add(time.Second), BotMsg: true}
	if err := PutOutbound(ctx, s, owed, core.MessageStatusPending); err != nil {
		t.Fatal(err)
	}
	pending, err := PendingOutbound(ctx, s, now.Add(time.Minute), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].ID != "m2" {
		t.Fatalf("pending outbound = %+v, want only m2", pending)
	}
	if pending[0].Attempts != 0 {
		t.Errorf("attempts on a row that has not been retried = %d, want 0", pending[0].Attempts)
	}
}
