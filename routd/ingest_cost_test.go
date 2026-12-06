package routd

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	apiv1 "github.com/kronael/arizuko/routd/api/v1"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
)

func (c *countingStore) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	c.mu.Lock()
	c.batches++
	c.mu.Unlock()
	return c.Store.GuardedBatch(ctx, checks, writes)
}

func (c *countingStore) calls() (queries, batches int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.totalLocked(), c.batches
}

// Every POST /v1/messages logs its own duration: without the line a slow
// accept is visible only in the adapter's timeout (BUGS L970).
func TestIngestLogsItsDuration(t *testing.T) {
	_, srv, _ := newTestRoutd(t)
	logged := captureInfoLog(t)
	rec := doJSON(t, srv.Handler(), "POST", "/v1/messages", "", apiv1.Message{
		ID: "m1", ChatJID: "web:demo", Sender: "u", Content: "hi"})
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	line := ""
	for _, l := range strings.Split(logged(), "\n") {
		if strings.Contains(l, "msg=ingest ") {
			line = l
		}
	}
	for _, want := range []string{"chat_jid=web:demo", "id=m1", "status=200", "duration_ms="} {
		if !strings.Contains(line, want) {
			t.Fatalf("the ingest line %q carries no %s", line, want)
		}
	}
}

// The floor of one accept is one store call. This reports what the endpoint
// under test charges for a point read and for a batch of one write.
func TestStoreCallLatency(t *testing.T) {
	db := memDB(t)
	ctx := context.Background()
	key := func(i int) objstore.Key {
		return objstore.Key{Partition: schema.OwnerRoutd, Sort: fmt.Sprintf("probe-%03d", i)}
	}
	const n = 200
	writes := make([]time.Duration, n)
	for i := range n {
		start := time.Now()
		ok, err := db.raw().GuardedBatch(ctx, nil, []objstore.Write{{
			Op: objstore.Put, Entity: schema.Counters, Key: key(i),
			Attrs: map[string]string{"n": "0"}, Cond: objstore.Cond{Item: objstore.ItemAbsent},
		}})
		if err != nil || !ok {
			t.Fatalf("write %d: ok=%v err=%v", i, ok, err)
		}
		writes[i] = time.Since(start)
	}
	reads := make([]time.Duration, n)
	for i := range n {
		start := time.Now()
		items, err := db.raw().Query(ctx, objstore.Query{Entity: schema.Counters,
			Partition: schema.OwnerRoutd,
			Key:       objstore.KeyPredicate{Op: objstore.ExactKey, Value: key(i).Sort}})
		if err != nil || len(items) != 1 {
			t.Fatalf("read %d: items=%d err=%v", i, len(items), err)
		}
		reads[i] = time.Since(start)
	}
	slices.Sort(writes)
	slices.Sort(reads)
	t.Logf("one GuardedBatch of one write: p50=%s p99=%s", writes[n/2], writes[n*99/100])
	t.Logf("one point Query: p50=%s p99=%s", reads[n/2], reads[n*99/100])
}

func acceptFixture(t *testing.T) (*DB, *Loop, *countingStore, *Server) {
	t.Helper()
	db, l, counter := countedLoop(t)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "eng"}); err != nil {
		t.Fatal(err)
	}
	doSetRoutes(t, db, []core.Route{{Match: "platform=github", Target: "eng?observe"}})
	return db, l, counter, NewServer(db, l, nil, nil, 0, "")
}

// An accept is one store write and no read, whatever the message carries: the
// reply parent, the thread, the chat flag and a repeated id are the worker's
// to resolve. The accept answered after 8 to 13 store calls before (BUGS L970).
func TestAcceptIsOneStoreWrite(t *testing.T) {
	db, l, counter, srv := acceptFixture(t)
	h := srv.Handler()
	const jid = "github:o/r"
	group := true
	shapes := []struct {
		name string
		m    apiv1.Message
	}{
		{"new chat", apiv1.Message{ID: "a1", ChatJID: jid, Sender: "github:u", Content: "one"}},
		{"plain", apiv1.Message{ID: "a2", ChatJID: jid, Sender: "github:u", Content: "two"}},
		{"is_group", apiv1.Message{ID: "a3", ChatJID: jid, Sender: "github:u", Content: "three", IsGroup: &group}},
		{"topic", apiv1.Message{ID: "a4", ChatJID: jid, Sender: "github:u", Content: "four", Topic: "pr/1"}},
		{"reply", apiv1.Message{ID: "a5", ChatJID: jid, Sender: "github:u", Content: "five", ReplyTo: "a2"}},
		{"duplicate", apiv1.Message{ID: "a2", ChatJID: jid, Sender: "github:u", Content: "two again"}},
	}
	for _, shape := range shapes {
		q0, b0 := counter.calls()
		if rec := doJSON(t, h, "POST", "/v1/messages", "", shape.m); rec.Code != 200 {
			t.Fatalf("%s: %d %s", shape.name, rec.Code, rec.Body.String())
		}
		q1, b1 := counter.calls()
		if q1-q0 != 0 || b1-b0 != 1 {
			t.Errorf("%s: the accept made %d reads and %d batches, want 0 and 1", shape.name, q1-q0, b1-b0)
		}
	}
	if err := l.processGroupMessages(jid); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a1", "a2", "a3", "a4", "a5"} {
		if !messageExists(db, jid, id) {
			t.Errorf("the worker did not append %s", id)
		}
	}
	if m, _ := messages.MessageByID(db.Store, jid, "a2"); m.Content != "two" {
		t.Errorf("a repeated id replaced the stored row: content %q", m.Content)
	}
	rows, err := messages.InboundRows(context.Background(), db.Store, jid)
	if err != nil || len(rows) != 0 {
		t.Errorf("accepted rows left after the pass: %d, err %v", len(rows), err)
	}
	if rec := doJSON(t, h, "POST", "/v1/messages", "", shapes[1].m); rec.Code != 200 {
		t.Fatalf("redelivery: %d", rec.Code)
	}
	if err := l.processGroupMessages(jid); err != nil {
		t.Fatal(err)
	}
	if n := countUserRows(t, db, jid); n != 5 {
		t.Errorf("the chat holds %d user rows after a redelivery, want 5", n)
	}
	rows, err = messages.InboundRows(context.Background(), db.Store, jid)
	if err != nil || len(rows) != 0 {
		t.Errorf("a redelivered row stayed accepted: %d, err %v", len(rows), err)
	}
}

func countUserRows(t *testing.T, db *DB, jid string) int {
	t.Helper()
	msgs, err := messages.NewMessagesForChat(context.Background(), db.Store, jid, "", 1000)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, m := range msgs {
		if !m.BotMsg {
			n++
		}
	}
	return n
}

// An accept answers while the chat's worker holds the chat lock. Before, the
// accept ran a command pass that took that lock, so gitd waited for a whole
// observation pass (BUGS L970).
func TestAcceptDoesNotWaitForTheChat(t *testing.T) {
	db, l, _, srv := acceptFixture(t)
	h := srv.Handler()
	const jid = "github:o/r"
	l.q.mu.Lock()
	l.q.getGroup(jid).active = true
	l.q.mu.Unlock()
	unlock := lockTurn("\x00chat:" + jid)
	answered := make(chan int, 1)
	go func() {
		answered <- doJSON(t, h, "POST", "/v1/messages", "", apiv1.Message{ID: "d1", ChatJID: jid,
			Sender: "github:u", Content: "during a pass"}).Code
	}()
	select {
	case code := <-answered:
		if code != 200 {
			t.Errorf("accept answered %d", code)
		}
	case <-time.After(2 * time.Second):
		t.Error("the accept waited for the chat lock")
	}
	unlock()
	awaitCond(t, "the command pass did not append the accepted row", func() bool {
		return messageExists(db, jid, "d1")
	})
}

// An accepted row whose chat got no wake is appended by the next tick: the
// wake is in memory, so a routd that stopped after the write, or an append
// that failed, leaves a row that only the store names.
func TestTickAppendsAnAcceptedRowNobodyWoke(t *testing.T) {
	db := memDB(t)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "eng"}); err != nil {
		t.Fatal(err)
	}
	doSetRoutes(t, db, []core.Route{{Match: "platform=github", Target: "eng?observe"}})
	l := NewLoop(db, nopRunner{}, LoopConfig{})
	defer l.StopQueue()
	const jid = "github:o/r"
	body := `{"id":"m1","chat_jid":"github:o/r","sender":"github:u","content":"left behind"}`
	accepted, err := messages.PutInbound(context.Background(), db.Store, messages.InboundRow{
		ChatJID: jid, ID: "m1", ReceivedAt: time.Now().UTC(), Body: body})
	if err != nil || !accepted {
		t.Fatalf("accept: %v, %v", accepted, err)
	}
	l.maybeRecoverTurns(time.Now().Add(time.Hour))
	awaitCond(t, "the tick did not append the accepted row", func() bool {
		return messageExists(db, jid, "m1")
	})
}

// The owner's target is an accept of 10 to 20 ms. On the test endpoint one
// batch of one write is about 2 ms, so the median of a burst into a chat with
// a running turn stays under the target. It was 37 ms with p99 594 ms.
func TestAcceptLatencyInABurst(t *testing.T) {
	db, l, counter, srv := acceptFixture(t)
	h := srv.Handler()
	const jid = "github:o/r"
	l.q.mu.Lock()
	l.q.getGroup(jid).active = true
	l.q.mu.Unlock()
	const n = 50
	took := make([]time.Duration, n)
	for i := range n {
		start := time.Now()
		rec := doJSON(t, h, "POST", "/v1/messages", "", apiv1.Message{ID: fmt.Sprintf("b%02d", i),
			ChatJID: jid, Sender: "github:u", Content: "burst", Topic: "pr/1"})
		if rec.Code != 200 {
			t.Fatalf("burst %d: %d", i, rec.Code)
		}
		took[i] = time.Since(start)
	}
	slices.Sort(took)
	t.Logf("burst of %d into a chat with a running turn: p50=%s p99=%s", n, took[n/2], took[n-1])
	if took[n/2] > 20*time.Millisecond {
		t.Errorf("median accept took %s, want 20ms or less", took[n/2])
	}
	awaitCond(t, "the command passes did not append the burst", func() bool {
		return messageExists(db, jid, fmt.Sprintf("b%02d", n-1))
	})
	queries, batches := counter.calls()
	t.Logf("the burst and its command passes: %d reads, %d batches", queries, batches)
}
