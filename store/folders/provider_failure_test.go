package folders

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
	"github.com/kronael/arizuko/store/turns"
)

func recordRefusal(s *store.Store, tc turns.TurnContext, now time.Time) (bool, error) {
	before, exists, err := turns.ReadTurnControl(context.Background(), s)
	if err != nil {
		return false, err
	}
	var prior *turns.TurnControlState
	if exists {
		prior = &before
	}
	tc.ProviderFailureKind = "transient"
	return turns.RecordControlledProviderFailure(context.Background(), s, tc, prior, &turns.TurnControlState{Phase: "open", Episode: tc.AttemptID, Reason: "rate_limit", NextProbeAt: now.Add(time.Minute)})
}

type failingWrites struct{ objstore.Store }

func (s failingWrites) GuardedBatch(context.Context, []objstore.Check, []objstore.Write) (bool, error) {
	return false, errors.New("claim unavailable")
}

func TestProviderRefusalWriteErrorChangesNothing(t *testing.T) {
	s := storetest.OpenMem(t)
	if err := groups.PutGroupRow(s, core.Group{Folder: "g"}); err != nil {
		t.Fatal(err)
	}
	broken := store.NewOver(failingWrites{s.Obj()})
	if _, err := turns.OpenTurnContext(broken, "blocked", "g", "", "web:g", "u", "", nil); err == nil {
		t.Fatal("write error admitted turn")
	}
	_, _ = turns.OpenTurnContext(s, "t", "g", "", "web:g", "u", "", nil)
	tc, _ := turns.TurnContextOf(s, "t")
	if _, err := recordRefusal(broken, tc, time.Now()); err == nil {
		t.Fatal("refusal write error swallowed")
	}
	if _, exists, _ := turns.ReadTurnControl(t.Context(), s); exists {
		t.Fatal("breaker opened without the attempt")
	}
	if tc, _ := turns.TurnContextOf(s, "t"); tc.State != schema.TurnRunning || tc.ProviderFailureAttempt != "" {
		t.Fatalf("attempt changed without the breaker: %+v", tc)
	}
}

type refusalBeforeRetire struct {
	objstore.Store
	fired bool
}

func (s *refusalBeforeRetire) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	if !s.fired {
		for _, write := range writes {
			retiring := write.Entity == schema.TurnContexts || write.Entity == schema.TurnArchive
			if retiring && write.Attrs[schema.AttrTurnState] == schema.TurnDone {
				s.fired = true
				tc, _ := turns.TurnContextOf(store.NewOver(s.Store), "running")
				if _, err := recordRefusal(store.NewOver(s.Store), tc, time.Now()); err != nil {
					return false, err
				}
				break
			}
		}
	}
	return s.Store.GuardedBatch(ctx, checks, writes)
}

func TestDeleteFolderRetriesRefusalAndKeepsCompletedTurn(t *testing.T) {
	s := storetest.OpenMem(t)
	if err := groups.PutGroupRow(s, core.Group{Folder: "g"}); err != nil {
		t.Fatal(err)
	}
	admission := &turns.TurnAdmission{AttemptID: "attempt", InputLast: schema.MsgStamp(core.NowTS(), "saved-span")}
	if _, err := turns.OpenTurnContext(s, "running", "g", "", "web:g", "u", "", admission); err != nil {
		t.Fatal(err)
	}
	if _, err := turns.OpenTurnContext(s, "completed", "g", "", "web:g", "u", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := turns.SetTurnState(s, "completed", schema.TurnDone); err != nil {
		t.Fatal(err)
	}
	before, _ := turns.TurnContextOf(s, "completed")
	gate := &refusalBeforeRetire{Store: s.Obj()}
	if _, _, err := DeleteGroup(store.NewOver(gate), "g"); err != nil {
		t.Fatal(err)
	}
	turn, ok := turns.TurnContextOf(s, "running")
	cursor, cursorErr := chats.AgentCursor(s, "web:g")
	if !gate.fired || !ok || turn.State != schema.TurnDone || !turn.RunReturned || cursorErr != nil || cursor != admission.InputLast {
		t.Fatalf("refusal survived retirement: fired=%v turn=%+v cursor=%q", gate.fired, turn, cursor)
	}
	after, ok := turns.TurnContextOf(s, "completed")
	if !ok || !reflect.DeepEqual(after, before) {
		t.Fatalf("completed history changed: before=%+v after=%+v", before, after)
	}
}

type deleteBeforeRefusal struct {
	objstore.Store
	fired bool
}

func (s *deleteBeforeRefusal) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	for _, write := range writes {
		if !s.fired && write.Attrs["provider_failure_attempt"] != "" {
			s.fired = true
			if _, _, err := DeleteGroup(store.NewOver(s.Store), "g"); err != nil {
				return false, err
			}
			break
		}
	}
	return s.Store.GuardedBatch(ctx, checks, writes)
}

func TestDeleteFolderDefeatsInFlightRefusal(t *testing.T) {
	s := storetest.OpenMem(t)
	if err := groups.PutGroupRow(s, core.Group{Folder: "g"}); err != nil {
		t.Fatal(err)
	}
	admission := &turns.TurnAdmission{AttemptID: "attempt", InputLast: schema.MsgStamp(core.NowTS(), "saved-span")}
	if _, err := turns.OpenTurnContext(s, "running", "g", "", "web:g", "u", "", admission); err != nil {
		t.Fatal(err)
	}
	gate := &deleteBeforeRefusal{Store: s.Obj()}
	tc, _ := turns.TurnContextOf(s, "running")
	if ok, err := recordRefusal(store.NewOver(gate), tc, time.Now()); err != nil || ok {
		t.Fatalf("refusal of a deleted folder: %v %v", ok, err)
	}
	turn, ok := turns.TurnContextOf(s, "running")
	cursor, err := chats.AgentCursor(s, "web:g")
	if !gate.fired || !ok || turn.State != schema.TurnDone || !turn.RunReturned || err != nil || cursor != admission.InputLast {
		t.Fatalf("stale refusal changed retired turn: fired=%v turn=%+v cursor=%q err=%v", gate.fired, turn, cursor, err)
	}
	if control, exists, err := turns.ReadTurnControl(t.Context(), s); err != nil || exists {
		t.Fatalf("stale refusal opened the breaker: %+v %v", control, err)
	}
}

type deleteGroupOnAdmission struct {
	objstore.Store
	op    objstore.WriteOp
	fired bool
}

func (s *deleteGroupOnAdmission) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	for _, w := range writes {
		if !s.fired && w.Entity == schema.TurnContexts && w.Op == s.op {
			s.fired = true
			_, err := s.Store.GuardedBatch(ctx, nil, []objstore.Write{{Op: objstore.Delete, Entity: schema.Groups, Key: objstore.Key{Partition: schema.OwnerRoutd, Sort: "g"}}})
			if err != nil {
				return false, err
			}
			break
		}
	}
	return s.Store.GuardedBatch(ctx, checks, writes)
}

// Deleting the group before a bind or a rebind must refuse the whole batch.
func TestAdmissionRequiresGroupDuringRebindAndProbe(t *testing.T) {
	for _, tc := range []struct {
		name   string
		rebind bool
	}{
		{name: "rebind", rebind: true},
		{name: "fresh"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := storetest.OpenMem(t)
			if err := groups.PutGroupRow(s, core.Group{Folder: "g"}); err != nil {
				t.Fatal(err)
			}
			if tc.rebind {
				if live, err := turns.OpenTurnContext(s, "target", "g", "old", "web:g", "u", "", nil); err != nil || !live {
					t.Fatalf("initial turn: %v %v", live, err)
				}
			}
			op := objstore.Put
			if tc.rebind {
				op = objstore.Update
			}
			gate := &deleteGroupOnAdmission{Store: s.Obj(), op: op}
			guarded := store.NewOver(gate)
			live, err := turns.OpenTurnContext(guarded, "target", "g", "new", "web:g", "u", "", nil)
			if !gate.fired || live || !errors.Is(err, turns.ErrGroupMissing) {
				t.Fatalf("admission: fired=%v live=%v err=%v", gate.fired, live, err)
			}
			turn, exists := turns.TurnContextOf(s, "target")
			if exists != tc.rebind || (exists && turn.Topic != "old") {
				t.Fatalf("turn changed: %+v exists=%v", turn, exists)
			}
		})
	}
}

func TestAdmissionMissingGroup(t *testing.T) {
	s := storetest.OpenMem(t)
	for _, admission := range []*turns.TurnAdmission{nil, {InputLast: "missing"}} {
		live, err := turns.OpenTurnContext(s, "target", "g", "", "web:g", "u", "", admission)
		if live || !errors.Is(err, turns.ErrGroupMissing) {
			t.Fatalf("admission: live=%v err=%v", live, err)
		}
	}
	if _, exists := turns.TurnContextOf(s, "target"); exists {
		t.Fatal("turn created for missing group")
	}
}
