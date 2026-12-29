package routd

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/retry"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

// breakerGate opens a breaker just before the turn's binding is written.
type breakerGate struct {
	objstore.Store
	open func()
}

func (g *breakerGate) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	for _, w := range writes {
		if g.open != nil && w.Entity == schema.TurnContexts && w.Op == objstore.Put {
			open := g.open
			g.open = nil
			open()
			break
		}
	}
	return g.Store.GuardedBatch(ctx, checks, writes)
}

func refusedBindingFixture(t *testing.T) *DB {
	t.Helper()
	db := memDB(t)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	doSetRoutes(t, db, []core.Route{{Match: "platform=telegram", Target: "demo"}})
	at := time.Now().Add(-time.Minute)
	putRowAt(t, db, &at, "telegram:1", "m1", "telegram:u1", "a question")
	return db
}

func awaitLog(t *testing.T, logs *syncBuf, want string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !strings.Contains(logs.String(), want); {
		if time.Now().After(deadline) {
			t.Fatalf("no %q in the log: %s", want, logs.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A turn_control row whose stored next_probe_at is not the layout routd writes
// refuses every turn binding. Nothing deferred the turn, so the queue logs the
// error and keeps retrying.
func TestARefusedBindingThatIsNotADueTimeFailsTheChat(t *testing.T) {
	db := refusedBindingFixture(t)
	if err := db.WriteEntities(t.Context(), nil, objstore.Write{Op: objstore.Put, Entity: schema.TurnControl,
		Key:   objstore.Key{Partition: schema.OwnerRoutd, Sort: "singleton"},
		Attrs: map[string]string{"phase": "closed", "episode": "e", "next_probe_at": "2026-12-01T00:00:00Z"}}); err != nil {
		t.Fatal(err)
	}
	logs := captureLogs(t)
	l := NewLoop(db, newGateRunner(), LoopConfig{})
	defer l.StopQueue()

	l.Enqueue("telegram:1")

	awaitLog(t, logs, `msg="error processing messages for group"`)
	got := logs.String()
	for _, want := range []string{"bind turn m1", "turn_control/singleton next_probe_at"} {
		if !strings.Contains(got, want) {
			t.Errorf("log lacks %q: %s", want, got)
		}
	}
	if strings.Contains(got, "Automatic retries stopped") {
		t.Errorf("one refusal stopped the retries: %s", got)
	}
}

// A breaker that opens between admission's read and the binding holds the chat
// as any breaker does: on the wake list, with no failure.
func TestABreakerOpeningDuringBindingHoldsTheChat(t *testing.T) {
	db := refusedBindingFixture(t)
	base := db.Store
	before := turns.TurnControlState{Phase: "closed", Episode: "e"}
	if ok, err := turns.WriteTurnControl(t.Context(), base, nil, before); err != nil || !ok {
		t.Fatalf("seed the breaker: ok=%v err=%v", ok, err)
	}
	db.Store = store.NewOver(&breakerGate{Store: base.Obj(), open: func() {
		after := turns.TurnControlState{Phase: "open", Episode: "e2", Folder: "demo",
			NextProbeAt: time.Now().Add(time.Hour)}
		if ok, err := turns.WriteTurnControl(context.Background(), base, &before, after); err != nil || !ok {
			t.Errorf("open the breaker: ok=%v err=%v", ok, err)
		}
	}})
	logs := captureLogs(t)
	l := NewLoop(db, newGateRunner(), LoopConfig{})
	defer l.StopQueue()

	l.Enqueue("telegram:1")

	awaitLog(t, logs, `msg="turn finished"`)
	for deadline := time.Now().Add(10 * time.Second); l.q.GroupActive("telegram:1"); {
		if time.Now().After(deadline) {
			t.Fatal("the pass did not end")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !l.q.Group("telegram:1").Refused {
		t.Errorf("the chat is not on the wake list: %s", logs.String())
	}
	if got := logs.String(); strings.Contains(got, "error processing messages") {
		t.Errorf("a breaker hold failed the chat: %s", got)
	}
}

// A saved turn's claim carries the same turn_control condition, and its refusal
// fails the replay with an error that names the claim.
func TestARefusedClaimOfASavedTurnFails(t *testing.T) {
	db := memDB(t)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	l := NewLoop(db, newGateRunner(), LoopConfig{})
	l.StopQueue()
	at := time.Now().Add(-time.Minute)
	putRowAt(t, db, &at, "telegram:1", "m1", "telegram:u1", "a question")
	msgs, _, err := l.pendingBatch("telegram:1", "", pollBatch)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.savePendingBatches("telegram:1", "demo", "", [][]core.Message{msgs}, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := db.WriteEntities(t.Context(), nil, objstore.Write{Op: objstore.Put, Entity: schema.TurnControl,
		Key:   objstore.Key{Partition: schema.OwnerRoutd, Sort: "singleton"},
		Attrs: map[string]string{"phase": "closed", "episode": "e", "next_probe_at": "2026-12-01T00:00:00Z"}}); err != nil {
		t.Fatal(err)
	}

	err = l.replay("m1")
	if !errors.Is(err, turns.ErrBindingRefused) || !strings.Contains(err.Error(), "claim saved turn m1") {
		t.Fatalf("the replay ran nothing and did not name the refused claim: %v", err)
	}
	if failure := retry.FromError(err, time.Now()); failure.Kind != "transient" {
		t.Errorf("a refused claim is %q, so nothing retries it", failure.Kind)
	}
}

// A refused save of a pending turn names the guard that refused it.
func TestARefusedSaveOfAPendingTurnNamesItsGuard(t *testing.T) {
	db := memDB(t)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	l := NewLoop(db, newGateRunner(), LoopConfig{})
	l.StopQueue()
	at := time.Now().Add(-time.Minute)
	putRowAt(t, db, &at, "telegram:1", "m1", "telegram:u1", "a question")
	msgs, _, err := l.pendingBatch("telegram:1", "", pollBatch)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.savePendingBatches("telegram:1", "demo", "", [][]core.Message{msgs}, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ folder, want string }{
		{"demo", `a turn with this id is stored in state "pending_retry"`},
		{"gone", `group "gone" is not registered`},
	} {
		_, err := l.savePendingBatches("telegram:1", tc.folder, "", [][]core.Message{msgs}, nil, nil, nil)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("folder %s: error = %v, want it to say %s", tc.folder, err, tc.want)
		}
	}
}

// stoppedHost fails every pass for good, and counts them.
type stoppedHost struct {
	loopHost
	passes *atomic.Int32
}

func (h stoppedHost) ProcessMessages(string) error {
	h.passes.Add(1)
	return errors.New("permanent")
}

// A saved turn whose replay stopped retrying waits through the recovery tick,
// and the operator's retry runs it again.
func TestTheOperatorsRetryRunsAStoppedReplay(t *testing.T) {
	db := memDB(t)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	l := NewLoop(db, newGateRunner(), LoopConfig{})
	defer l.StopQueue()
	srv := NewServer(db, l, &recChannel{}, nil, 0, "")
	var passes atomic.Int32
	l.q.SetHost(stoppedHost{loopHost{l}, &passes})
	at := time.Now().Add(-time.Minute)
	putRowAt(t, db, &at, "telegram:1", "m1", "telegram:u1", "a question")
	msgs, _, err := l.pendingBatch("telegram:1", "", pollBatch)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := l.savePendingBatches("telegram:1", "demo", "", [][]core.Message{msgs}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	tick := func() {
		l.q.Tick()
		for l.q.Busy() {
			runtime.Gosched()
		}
	}
	l.q.EnqueueMessageCheck(keys[0])
	for l.q.Busy() {
		runtime.Gosched()
	}
	tick()
	if got := passes.Load(); got != 1 {
		t.Fatalf("passes after a tick = %d, want the stopped replay left alone", got)
	}
	if w := doJSON(t, srv.Handler(), "POST", "/v1/turn_control/retry", "", map[string]string{"turn_id": "m1"}); w.Code != 200 {
		t.Fatalf("retry=%d %s", w.Code, w.Body.String())
	}
	tick()
	if got := passes.Load(); got != 2 {
		t.Errorf("passes after the operator's retry = %d, want 2", got)
	}
}
