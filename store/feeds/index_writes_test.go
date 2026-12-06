package feeds

import (
	"context"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
)

// indexTrace records, for one operation, the point reads of each entity and
// the pointer writes of each batch.
type indexTrace struct {
	objstore.Store
	pointReads map[string]int
	pointers   []objstore.Write
}

func (c *indexTrace) Query(ctx context.Context, q objstore.Query) ([]objstore.Item, error) {
	if q.Key.Op == objstore.ExactKey {
		c.pointReads[q.Entity]++
	}
	return c.Store.Query(ctx, q)
}

func (c *indexTrace) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	for _, w := range writes {
		if w.Entity == objstore.IndexEntity {
			c.pointers = append(c.pointers, w)
		}
	}
	return c.Store.GuardedBatch(ctx, checks, writes)
}

func tracedStore(raw objstore.Store) (*store.Store, *indexTrace) {
	trace := &indexTrace{Store: raw, pointReads: map[string]int{}}
	return store.NewOver(trace), trace
}

// An append requires the message to be absent, and the batch's own condition
// checks that. The index wrapper read the item first, one call for each
// append.
func TestAppendReadsNoMessageBeforeItsPut(t *testing.T) {
	s, raw := storetest.OpenRaw(t)
	traced, trace := tracedStore(raw)
	m := core.Message{ID: "m1", ChatJID: "web:a", Sender: "u", Content: "q", Timestamp: time.Now().UTC()}
	if err := messages.PutMessage(traced, m); err != nil {
		t.Fatal(err)
	}
	if n := trace.pointReads[schema.Messages]; n != 0 {
		t.Fatalf("the append made %d point reads of messages, want 0", n)
	}
	if _, ok := messages.MessageByID(s, "web:a", "m1"); !ok {
		t.Fatal("the message is not reachable by its id pointer")
	}
	if err := messages.PutMessage(traced, m); err != nil {
		t.Fatal(err)
	}
	if n := countMessagesIn(t, raw, "web:a"); n != 1 {
		t.Fatalf("a repeated id stored %d messages, want 1", n)
	}
}

func countMessagesIn(t *testing.T, raw objstore.Store, jid string) int {
	t.Helper()
	items, err := raw.Query(context.Background(), objstore.Query{Entity: schema.Messages, Partition: jid})
	if err != nil {
		t.Fatal(err)
	}
	return len(items)
}

// A write puts a pointer only for a key the item did not have. A message that
// gains a platform id gets that one pointer; its id pointer is not written
// again.
func TestIndexWritePutsOnlyNewPointers(t *testing.T) {
	s, raw := storetest.OpenRaw(t)
	ctx := context.Background()
	m := core.Message{ID: "out-1", ChatJID: "web:a", Sender: "bot", Content: "a", BotMsg: true,
		TurnID: "t1", Timestamp: time.Now().UTC()}
	if err := PutOutbound(ctx, s, m, core.MessageStatusPending); err != nil {
		t.Fatal(err)
	}
	traced, trace := tracedStore(raw)
	if err := MarkDelivered(ctx, traced, m, "platform-9"); err != nil {
		t.Fatal(err)
	}
	var puts, deletes []string
	for _, w := range trace.pointers {
		if w.Op == objstore.Put {
			puts = append(puts, w.Key.Partition)
		} else {
			deletes = append(deletes, w.Key.Partition)
		}
	}
	platform := schema.IndexPartition("message/platform", "web:a", "platform-9")
	if len(puts) != 1 || puts[0] != platform {
		t.Fatalf("pointer puts = %v, want only the new platform pointer %s", puts, platform)
	}
	if got, ok := messages.MessageByID(s, "web:a", "platform-9"); !ok || got.ID != "out-1" {
		t.Fatalf("the platform pointer does not reach the message: %+v, %v", got, ok)
	}
	if got, ok := messages.MessageByID(s, "web:a", "out-1"); !ok || got.PlatformID != "platform-9" {
		t.Fatalf("the id pointer no longer reaches the message: %+v, %v", got, ok)
	}
	for _, partition := range deletes {
		if partition != "outbound/due" {
			t.Fatalf("the write deleted pointer %s", partition)
		}
	}
}

// Reindex puts every pointer of a row, so a row whose pointer is missing gets
// it back.
func TestReindexRestoresAMissingPointer(t *testing.T) {
	s, raw := storetest.OpenRaw(t)
	ctx := context.Background()
	m := core.Message{ID: "m1", ChatJID: "web:a", Sender: "u", Content: "q", Timestamp: time.Now().UTC()}
	if err := messages.PutMessage(s, m); err != nil {
		t.Fatal(err)
	}
	stored, _ := messages.MessageByID(s, "web:a", "m1")
	key, err := messages.MessageKeyOf(stored)
	if err != nil {
		t.Fatal(err)
	}
	pointer := objstore.Key{Partition: schema.IndexPartition("message/id", "web:a", "m1"), Sort: key.Sort}
	if _, err := raw.GuardedBatch(ctx, nil, []objstore.Write{{Op: objstore.Delete, Entity: objstore.IndexEntity, Key: pointer}}); err != nil {
		t.Fatal(err)
	}
	if _, ok := messages.MessageByID(s, "web:a", "m1"); ok {
		t.Fatal("the message is still reachable with its pointer deleted")
	}
	if err := objstore.Reindex(ctx, s.Obj(), "test-restore", []objstore.Query{{Entity: schema.Messages, Partition: "web:a"}}); err != nil {
		t.Fatal(err)
	}
	if _, ok := messages.MessageByID(s, "web:a", "m1"); !ok {
		t.Fatal("Reindex did not put the missing pointer")
	}
}
