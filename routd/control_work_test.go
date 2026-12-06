package routd

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

func TestControlWorkReadsOnlyDueState(t *testing.T) {
	db, l, c := countedLoop(t)
	now := time.Now()
	l.q.now = func() time.Time { return now }
	open := turns.TurnControlState{Phase: "open", Episode: "test", NextProbeAt: now.Add(time.Hour)}
	if ok, err := turns.WriteTurnControl(t.Context(), db.Store, nil, open); err != nil || !ok {
		t.Fatalf("seed %v %v", ok, err)
	}
	l.q.tick(l)
	clear(c.reads)
	l.q.tick(l)
	if n := c.count(schema.TurnControl); n != 0 {
		t.Fatalf("future breaker reads=%d", n)
	}
}

type controlReadRace struct {
	objstore.Store
	hook func()
}

func (r *controlReadRace) Query(ctx context.Context, q objstore.Query) ([]objstore.Item, error) {
	items, err := r.Store.Query(ctx, q)
	if q.Entity == schema.TurnControl && r.hook != nil {
		hook := r.hook
		r.hook = nil
		hook()
	}
	return items, err
}
func archivedProbe(t *testing.T, db *DB) turns.TurnControlState {
	t.Helper()
	if err := db.WriteEntities(t.Context(), nil, objstore.Write{Op: objstore.Put, Entity: schema.TurnArchive, Key: objstore.Key{Partition: schema.OwnerRoutd, Sort: "probe"}, Attrs: map[string]string{"state": schema.TurnDone, "folder": "a", "chat_jid": "web:a", "attempt_id": "attempt", "run_returned": "1", "started_at": core.TS(time.Now())}}); err != nil {
		t.Fatal(err)
	}
	state := turns.TurnControlState{Phase: "probe", Episode: "one", ProbeTurnID: "probe", ProbeAttemptID: "attempt", NextProbeAt: time.Now().Add(time.Hour)}
	if ok, err := turns.WriteTurnControl(t.Context(), db.Store, nil, state); err != nil || !ok {
		t.Fatalf("probe %v %v", ok, err)
	}
	return state
}
func TestControlWorkDoesNotReopenCompletedProbe(t *testing.T) {
	db, l, p, _ := pauseFixture(t)
	probe := archivedProbe(t, db)
	db.setRaw(&controlReadRace{Store: db.raw(), hook: func() {
		if ok, err := turns.WriteTurnControl(t.Context(), db.Store, &probe, turns.TurnControlState{Phase: "closed", Episode: probe.Episode}); err != nil || !ok {
			t.Fatalf("close %v %v", ok, err)
		}
	}})
	_ = l.q.recover(l, false)
	state, _, err := turns.ReadTurnControl(t.Context(), db.Store)
	if err != nil || state.Phase != "closed" || p.stops != 0 {
		t.Fatalf("completed probe reopened: %+v stops=%d err=%v", state, p.stops, err)
	}
}

type failControlRearm struct {
	objstore.Store
	fail bool
}

func (r *failControlRearm) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	for _, w := range writes {
		if r.fail && w.Entity == schema.TurnControl && w.Attrs["phase"] == "open" {
			r.fail = false
			return false, errors.New("rearm unavailable")
		}
	}
	return r.Store.GuardedBatch(ctx, checks, writes)
}
func TestControlWorkRetriesArchivedProbe(t *testing.T) {
	db, l, p, _ := pauseFixture(t)
	archivedProbe(t, db)
	db.setRaw(&failControlRearm{Store: db.raw(), fail: true})
	if err := l.q.recover(l, false); err == nil {
		t.Fatal("expected rearm failure")
	}
	state, _, _ := turns.ReadTurnControl(t.Context(), db.Store)
	if state.Phase != "probe" {
		t.Fatalf("lost failed recovery %+v", state)
	}
	if err := l.q.recover(l, false); err != nil {
		t.Fatal(err)
	}
	state, _, _ = turns.ReadTurnControl(t.Context(), db.Store)
	if state.Phase != "open" || p.stops != 2 {
		t.Fatalf("archived retry %+v stops=%d", state, p.stops)
	}
}
func TestControlWorkRetriesBusyProbeAtDeadline(t *testing.T) {
	db, l, p, _ := pauseFixture(t)
	archivedProbe(t, db)
	now := time.Now()
	l.q.now = func() time.Time { return now }
	l.q.activeTopics[topicKey{folder: "a"}] = "busy"
	if err := l.q.recover(l, false); err != nil {
		t.Fatal(err)
	}
	if work, err := db.DueWork(t.Context(), "control", now); err != nil || len(work) != 0 {
		t.Fatalf("busy not deferred %v %v", work, err)
	}
	delete(l.q.activeTopics, topicKey{folder: "a"})
	if err := l.q.recover(l, false); err != nil {
		t.Fatal(err)
	}
	if p.stops != 0 {
		t.Fatal("probe retried before deadline")
	}
	now = now.Add(30 * time.Second)
	if err := l.q.recover(l, false); err != nil {
		t.Fatal(err)
	}
	if p.stops != 1 {
		t.Fatalf("busy probe stranded stops=%d", p.stops)
	}
}
func TestControlWakeRetainsInFlightCandidate(t *testing.T) {
	db, l, _, _ := pauseFixture(t)
	l.q.shuttingDown = false
	defer l.StopQueue()
	closed := turns.TurnControlState{Phase: "closed", Episode: "closed"}
	if ok, err := turns.WriteTurnControl(t.Context(), db.Store, nil, closed); err != nil || !ok {
		t.Fatalf("close %v %v", ok, err)
	}
	l.q.getGroup("web:a").active = true
	db.setRaw(&candidateReadHook{Store: db.raw(), hook: func() {
		done := make(chan struct{})
		go func() { l.q.wakeRefused(); close(done) }()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("control wake blocked on candidate")
			return
		}
		l.q.mu.Lock()
		again := l.q.getGroup("web:a").again
		l.q.mu.Unlock()
		if !again {
			t.Error("wake was lost before admission finished")
		}
	}})
	if err := l.processGroupMessages("web:a"); err != nil {
		t.Fatal(err)
	}
	l.q.mu.Lock()
	s := l.q.getGroup("web:a")
	s.active = false
	candidate := s.candidate
	l.q.mu.Unlock()
	if candidate {
		t.Fatal("completed candidate stayed registered")
	}
}

type candidateReadHook struct {
	objstore.Store
	hook func()
}

func (r *candidateReadHook) Query(ctx context.Context, q objstore.Query) ([]objstore.Item, error) {
	if q.Entity == schema.Chats && r.hook != nil {
		fn := r.hook
		r.hook = nil
		fn()
	}
	return r.Store.Query(ctx, q)
}

type recoveryReadRace struct {
	objstore.Store
	hook func()
}

func (r *recoveryReadRace) Query(ctx context.Context, q objstore.Query) ([]objstore.Item, error) {
	items, err := r.Store.Query(ctx, q)
	if q.Entity == schema.TurnContexts && len(items) > 0 && r.hook != nil {
		fn := r.hook
		r.hook = nil
		fn()
	}
	return items, err
}
func TestControlWorkRechecksHydratedTurn(t *testing.T) {
	db, l, p, _ := pauseFixture(t)
	if ok, err := turns.OpenTurnContext(db.Store, "probe", "a", "", "web:a", "u", "", &turns.TurnAdmission{AttemptID: "attempt"}); err != nil || !ok {
		t.Fatalf("turn %v %v", ok, err)
	}
	if err := turns.SetRunReturned(db.Store, "probe", ""); err != nil {
		t.Fatal(err)
	}
	probe := turns.TurnControlState{Phase: "probe", Episode: "one", ProbeTurnID: "probe", ProbeAttemptID: "attempt"}
	if ok, err := turns.WriteTurnControl(t.Context(), db.Store, nil, probe); err != nil || !ok {
		t.Fatalf("probe %v %v", ok, err)
	}
	db.setRaw(&recoveryReadRace{Store: db.raw(), hook: func() {
		if err := turns.SetTurnState(db.Store, "probe", schema.TurnDone); err != nil {
			t.Fatal(err)
		}
		if ok, err := turns.WriteTurnControl(t.Context(), db.Store, &probe, turns.TurnControlState{Phase: "closed", Episode: "one"}); err != nil || !ok {
			t.Fatalf("close %v %v", ok, err)
		}
	}})
	_ = l.q.recover(l, false)
	state, _, err := turns.ReadTurnControl(t.Context(), db.Store)
	if err != nil || state.Phase != "closed" || p.stops != 0 {
		t.Fatalf("stale turn reopened %+v stops=%d err=%v", state, p.stops, err)
	}
}

func TestControlWorkRearmsUnownedProbe(t *testing.T) {
	db, l, p, _ := pauseFixture(t)
	tc := providerRefusal(t, db, p)
	before, _, err := turns.ReadTurnControl(t.Context(), db.Store)
	if err != nil {
		t.Fatal(err)
	}
	unowned := before
	unowned.ProbeTurnID = ""
	unowned.ProbeAttemptID = ""
	if ok, err := turns.WriteTurnControl(t.Context(), db.Store, &before, unowned); err != nil || !ok {
		t.Fatalf("unowned %v %v", ok, err)
	}
	if err := turns.SetRunReturned(db.Store, tc.TurnID, ""); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := l.q.recover(l, false); err != nil {
			t.Fatal(err)
		}
	}
	after, _, err := turns.ReadTurnControl(t.Context(), db.Store)
	if err != nil || after.Phase != "open" {
		t.Fatalf("unowned probe stranded %+v %v", after, err)
	}
}
