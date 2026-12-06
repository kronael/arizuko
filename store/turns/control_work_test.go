package turns

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
)

func TestControlWorkKeepsConcurrentTransitions(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	now := time.Now()
	open := TurnControlState{Phase: "open", Episode: "one", NextProbeAt: now.Add(time.Hour)}
	if ok, err := WriteTurnControl(t.Context(), s, nil, open); err != nil || !ok {
		t.Fatalf("open %v %v", ok, err)
	}
	work, err := s.DueWork(t.Context(), "control", now)
	if err != nil || len(work) != 1 {
		t.Fatalf("work %v %v", work, err)
	}
	if err := s.RescheduleWork(t.Context(), work[0], open.NextProbeAt); err != nil {
		t.Fatal(err)
	}
	c := &storetest.ReadCounter{Store: s.Obj()}
	if got, err := store.NewOver(c).DueWork(t.Context(), "control", now); err != nil || len(got) != 0 || c.Rows != 0 {
		t.Fatalf("future %v rows=%d %v", got, c.Rows, err)
	}
	if err := s.WriteEntities(t.Context(), nil, objstore.Write{Op: objstore.Put, Entity: schema.TurnContexts, Key: objstore.Key{Partition: schema.OwnerRoutd, Sort: "returned"}, Attrs: map[string]string{schema.AttrTurnState: schema.TurnRunning, schema.AttrTurnRunReturned: schema.FlagSet}}); err != nil {
		t.Fatal(err)
	}
	next := open
	next.Episode = "two"
	next.NextProbeAt = now.Add(2 * time.Hour)
	if ok, err := WriteTurnControl(t.Context(), s, &open, next); err != nil || !ok {
		t.Fatalf("update %v %v", ok, err)
	}
	if err := s.RescheduleWork(t.Context(), work[0], now.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.AcknowledgeWork(t.Context(), work[0]); err != nil {
		t.Fatal(err)
	}
	c.Rows = 0
	got, err := store.NewOver(c).DueWork(t.Context(), "control", now)
	if err != nil || len(got) != 1 || c.Rows != 2 {
		t.Fatalf("lost transition %v rows=%d err=%v", got, c.Rows, err)
	}
}
func TestControlWorkWakesOnInputAndRouting(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	for _, w := range []objstore.Write{
		{Op: objstore.Put, Entity: schema.Chats, Key: objstore.Key{Partition: schema.OwnerRoutd, Sort: "chat"}, Attrs: map[string]string{schema.AttrChatAgentCursor: schema.MsgStamp(core.TS(time.Now()), "one")}},
		{Op: objstore.Put, Entity: schema.Routes, Key: objstore.Key{Partition: schema.OwnerRoutd, Sort: "route"}, Attrs: map[string]string{"match": "platform=web", "target": "a"}},
		{Op: objstore.Put, Entity: schema.Groups, Key: objstore.Key{Partition: schema.OwnerRoutd, Sort: "a"}, Attrs: map[string]string{"name": "a"}},
	} {
		if err := s.WriteEntities(t.Context(), nil, w); err != nil {
			t.Fatal(err)
		}
		work, err := s.DueWork(t.Context(), "control", time.Now())
		if err != nil || len(work) != 1 {
			t.Fatalf("%s work=%v err=%v", w.Entity, work, err)
		}
		if err := s.AcknowledgeWork(t.Context(), work[0]); err != nil {
			t.Fatal(err)
		}
	}
}

type controlWorkHydrate struct {
	objstore.Store
	hook func()
}

func (r *controlWorkHydrate) Query(ctx context.Context, q objstore.Query) ([]objstore.Item, error) {
	if q.Entity == schema.RoutdWork && r.hook != nil {
		fn := r.hook
		r.hook = nil
		fn()
	}
	return r.Store.Query(ctx, q)
}
func TestControlWorkChecksHydratedDeadline(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	now := time.Now()
	if ok, err := WriteTurnControl(t.Context(), s, nil, TurnControlState{Phase: "closed"}); err != nil || !ok {
		t.Fatalf("seed %v %v", ok, err)
	}
	work, err := s.DueWork(t.Context(), "control", now)
	if err != nil || len(work) != 1 {
		t.Fatalf("work %v %v", work, err)
	}
	r := &controlWorkHydrate{Store: s.Obj(), hook: func() {
		if err := s.RescheduleWork(t.Context(), work[0], now.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}}
	if got, err := store.NewOver(r).DueWork(t.Context(), "control", now); err != nil || len(got) != 0 {
		t.Fatalf("future hydration %v %v", got, err)
	}
}
func TestControlWorkCoalescesBatch(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	var writes []objstore.Write
	for i := range 40 {
		writes = append(writes, objstore.Write{Op: objstore.Put, Entity: schema.Groups, Key: objstore.Key{Partition: schema.OwnerRoutd, Sort: fmt.Sprint(i)}, Attrs: map[string]string{"name": "group"}})
	}
	if err := s.WriteEntities(t.Context(), nil, writes...); err != nil {
		t.Fatal(err)
	}
	work, err := s.DueWork(t.Context(), "control", time.Now())
	if err != nil || len(work) != 1 {
		t.Fatalf("coalesce %v %v", work, err)
	}
}

func TestInterruptTurnKeepsConcurrentCompletion(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	if err := groups.PutGroupRow(s, core.Group{Folder: "a"}); err != nil {
		t.Fatal(err)
	}
	if ok, err := OpenTurnContext(s, "probe", "a", "", "web:a", "u", "", &TurnAdmission{AttemptID: "attempt"}); err != nil || !ok {
		t.Fatalf("turn %v %v", ok, err)
	}
	tc, _, err := ReadTurnContext(t.Context(), s, "probe")
	if err != nil {
		t.Fatal(err)
	}
	r := &onboardingRace{Store: s.Obj(), fire: func(context.Context) error { return SetTurnState(s, "probe", schema.TurnDone) }}
	ok, err := InterruptTurn(t.Context(), store.NewOver(r), tc, nil, TurnControlState{Phase: "probe", ProbeTurnID: tc.TurnID, ProbeAttemptID: tc.AttemptID})
	if err != nil || ok {
		t.Fatalf("stale interruption %v %v", ok, err)
	}
	if _, exists, err := ReadTurnControl(t.Context(), s); err != nil || exists {
		t.Fatalf("completion reopened %v %v", exists, err)
	}
}

type onboardingRace struct {
	objstore.Store
	fire func(context.Context) error
}

func (r *onboardingRace) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	if r.fire != nil {
		fire := r.fire
		r.fire = nil
		if err := fire(ctx); err != nil {
			return false, err
		}
	}
	return r.Store.GuardedBatch(ctx, checks, writes)
}
