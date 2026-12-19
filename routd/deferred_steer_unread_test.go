package routd

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
)

// A row steer declines after a deferred save is read by a later pass.
func TestDeferredSteerDeclinedRowIsReRead(t *testing.T) {
	db := memDB(t)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	doSetRoutes(t, db, []core.Route{{Match: "platform=telegram", Target: "demo"}})
	var mu sync.Mutex
	var ran []string
	l := NewLoop(db, runnerFn(func(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
		mu.Lock()
		ran = append(ran, req.TurnID)
		mu.Unlock()
		return runedv1.RunOutcome{Outcome: runedv1.OutcomeOK}, nil
	}), LoopConfig{})
	t.Cleanup(l.StopQueue)
	at := time.Now().Add(-time.Minute)
	putRowAt(t, db, &at, "telegram:1", "q1", "telegram:u1", "can you check the deploy?")
	putRowAt(t, db, &at, "telegram:1", "q2", "telegram:u1", "@arizuko_bot")
	l.Enqueue("telegram:1")
	started := func(id string) func() bool {
		return func() bool {
			mu.Lock()
			defer mu.Unlock()
			return slices.Contains(ran, id)
		}
	}
	awaitCond(t, "q1 never ran", started("q1"))
	awaitCond(t, "the queue never went idle", func() bool { return !l.q.Busy() && l.q.ActiveCount() == 0 })
	for i := range 3 {
		l.maybeRecoverTurns(time.Now().Add(time.Duration(i+1) * turnsEvery))
		time.Sleep(300 * time.Millisecond)
		awaitCond(t, "the queue never went idle", func() bool { return !l.q.Busy() && l.q.ActiveCount() == 0 })
	}
	if !started("q2")() {
		q2, _ := messages.MessageByID(db.Store, "telegram:1", "q2")
		t.Fatalf("q2 never ran after three recovery ticks: cursor %q is below the row %q, flags %+v",
			db.GetAgentCursor("telegram:1"), messages.MessageCursor(q2), l.q.Group("telegram:1"))
	}
}
