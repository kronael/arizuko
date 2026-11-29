package routd

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	apiv1 "github.com/kronael/arizuko/routd/api/v1"
	"github.com/kronael/arizuko/store"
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
	db := memDBOrSkip(t)
	ctx := context.Background()
	key := func(i int) objstore.Key {
		return objstore.Key{Partition: store.OwnerRoutd, Sort: fmt.Sprintf("probe-%03d", i)}
	}
	const n = 200
	writes := make([]time.Duration, n)
	for i := range n {
		start := time.Now()
		ok, err := db.obj.GuardedBatch(ctx, nil, []objstore.Write{{
			Op: objstore.Put, Entity: store.Counters, Key: key(i),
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
		items, err := db.obj.Query(ctx, objstore.Query{Entity: store.Counters,
			Partition: store.OwnerRoutd,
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

func TestIngestCostMeasure(t *testing.T) {
	db, l, counter := countedLoop(t)
	_ = db.PutGroup(core.Group{Folder: "eng"})
	doSetRoutes(t, db, []core.Route{{Match: "platform=github", Target: "eng?observe"}})
	srv := NewServer(db, l, nil, nil, 0, "")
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
		{"duplicate", apiv1.Message{ID: "a2", ChatJID: jid, Sender: "github:u", Content: "two"}},
	}
	for _, shape := range shapes {
		q0, b0 := counter.calls()
		start := time.Now()
		if rec := doJSON(t, h, "POST", "/v1/messages", "", shape.m); rec.Code != 200 {
			t.Fatalf("%s: %d %s", shape.name, rec.Code, rec.Body.String())
		}
		took := time.Since(start)
		q1, b1 := counter.calls()
		t.Logf("%-10s queries=%d batches=%d took=%s", shape.name, q1-q0, b1-b0, took)
	}
	var took []time.Duration
	q0, b0 := counter.calls()
	for i := range 50 {
		start := time.Now()
		rec := doJSON(t, h, "POST", "/v1/messages", "", apiv1.Message{ID: fmt.Sprintf("b%02d", i),
			ChatJID: jid, Sender: "github:u", Content: "burst", Topic: "pr/1"})
		if rec.Code != 200 {
			t.Fatalf("burst %d: %d", i, rec.Code)
		}
		took = append(took, time.Since(start))
	}
	q1, b1 := counter.calls()
	sort.Slice(took, func(i, j int) bool { return took[i] < took[j] })
	t.Logf("burst of 50: queries=%d batches=%d p50=%s p99=%s", q1-q0, b1-b0, took[25], took[49])

	l.q.mu.Lock()
	l.q.getGroup(jid).active = true
	l.q.mu.Unlock()
	took = took[:0]
	q0, b0 = counter.calls()
	for i := range 50 {
		start := time.Now()
		rec := doJSON(t, h, "POST", "/v1/messages", "", apiv1.Message{ID: fmt.Sprintf("c%02d", i),
			ChatJID: jid, Sender: "github:u", Content: "burst", Topic: "pr/1"})
		if rec.Code != 200 {
			t.Fatalf("busy burst %d: %d", i, rec.Code)
		}
		took = append(took, time.Since(start))
	}
	q1, b1 = counter.calls()
	sort.Slice(took, func(i, j int) bool { return took[i] < took[j] })
	t.Logf("burst of 50 into a chat with a running turn: queries=%d batches=%d p50=%s p99=%s",
		q1-q0, b1-b0, took[25], took[49])

	unlock := lockTurn("\x00chat:" + jid)
	answered := make(chan time.Duration, 1)
	start := time.Now()
	go func() {
		doJSON(t, h, "POST", "/v1/messages", "", apiv1.Message{ID: "d1", ChatJID: jid,
			Sender: "github:u", Content: "during a pass"})
		answered <- time.Since(start)
	}()
	select {
	case d := <-answered:
		t.Logf("ingest while the chat's pass holds its lock: answered after %s", d)
	case <-time.After(2 * time.Second):
		unlock()
		t.Logf("ingest while the chat's pass holds its lock: no answer in 2s; answered %s after the pass ended",
			<-answered-2*time.Second)
		return
	}
	unlock()
}
