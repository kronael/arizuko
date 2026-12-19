package routd

import (
	"slices"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/turns"
)

// A chat that stepped aside for another chat's older row runs when that chat's direct turn ends.
func TestChatHeldBehindOlderRowWakesWhenDirectTurnEnds(t *testing.T) {
	r := newGateRunner("a1")
	db := memDB(t)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	doSetRoutes(t, db, []core.Route{{Match: "platform=telegram", Target: "demo"}})
	l := NewLoop(db, r, LoopConfig{})
	t.Cleanup(l.StopQueue)
	at := time.Now().Add(-time.Minute)

	putRowAt(t, db, &at, "telegram:1", "a1", "telegram:u1", "first question")
	l.Enqueue("telegram:1")
	r.awaitStart(t, "a1")

	putRowAt(t, db, &at, "telegram:1", "a2", "telegram:u1", "one more thing")
	l.Enqueue("telegram:1")
	putRowAt(t, db, &at, "telegram:2", "b1", "telegram:u2", "a question from someone else")
	l.Enqueue("telegram:2")
	awaitCond(t, "chat 2 never queued for the busy topic", func() bool {
		return slices.Contains(l.q.Waiting(), "telegram:2")
	})

	r.open("a1")
	r.awaitStart(t, "a2")
	select {
	case got := <-r.started:
		if got != "b1" {
			t.Fatalf("started %q, want b1", got)
		}
	case <-time.After(5 * time.Second):
		t.Errorf("b1 did not run when chat 1 went idle: chat 2 is refused=%v (cursor %q)",
			l.q.Group("telegram:2").Refused, db.GetAgentCursor("telegram:2"))
		// The 30 s recovery tick is the only wake chat 2 has.
		l.maybeRecoverTurns(time.Now().Add(turnsEvery))
		select {
		case got := <-r.started:
			t.Logf("the recovery tick started %q", got)
		case <-time.After(5 * time.Second):
			t.Fatal("the recovery tick did not start b1 either")
		}
	}
}

// The wake does not wait for a recovery tick, which stays silent while another folder is rate limited.
func TestHeldChatWakesWhileAnotherFolderIsRateLimited(t *testing.T) {
	r := newGateRunner("a1")
	db := memDB(t)
	for _, folder := range []string{"demo", "limited"} {
		if err := groups.PutGroupRow(db.Store, core.Group{Folder: folder}); err != nil {
			t.Fatal(err)
		}
	}
	doSetRoutes(t, db, []core.Route{{Match: "platform=telegram", Target: "demo"}})
	if ok, err := turns.WriteTurnControl(t.Context(), db.Store, nil, turns.TurnControlState{Phase: "open",
		Episode: "e1", Folder: "limited", Reason: "rate_limit", NextProbeAt: time.Now().Add(3 * time.Hour)}); err != nil || !ok {
		t.Fatalf("seed the breaker: %v %v", ok, err)
	}
	l := NewLoop(db, r, LoopConfig{})
	t.Cleanup(l.StopQueue)
	at := time.Now().Add(-time.Minute)

	putRowAt(t, db, &at, "telegram:1", "a1", "telegram:u1", "first question")
	l.Enqueue("telegram:1")
	r.awaitStart(t, "a1")
	putRowAt(t, db, &at, "telegram:1", "a2", "telegram:u1", "one more thing")
	l.Enqueue("telegram:1")
	putRowAt(t, db, &at, "telegram:2", "b1", "telegram:u2", "a question from someone else")
	l.Enqueue("telegram:2")
	awaitCond(t, "chat 2 never queued for the busy topic", func() bool {
		return slices.Contains(l.q.Waiting(), "telegram:2")
	})
	r.open("a1")
	r.awaitStart(t, "a2")
	for i := range 3 {
		l.maybeRecoverTurns(time.Now().Add(time.Duration(i+1) * turnsEvery))
		select {
		case got := <-r.started:
			if got != "b1" {
				t.Fatalf("started %q, want b1", got)
			}
			return
		case <-time.After(2 * time.Second):
		}
	}
	t.Fatalf("b1 never ran through three recovery ticks: demo is not held, chat 2 is refused=%v",
		l.q.Group("telegram:2").Refused)
}
