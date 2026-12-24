package turns

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/retry"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

// raceGate changes the database around one turn_context write of the binding.
type raceGate struct {
	objstore.Store
	op            objstore.WriteOp
	before, after func()
}

func (g *raceGate) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	hit := false
	for _, w := range writes {
		hit = hit || w.Entity == schema.TurnContexts && w.Op == g.op
	}
	if hit && g.before != nil {
		fire := g.before
		g.before = nil
		fire()
	}
	ok, err := g.Store.GuardedBatch(ctx, checks, writes)
	if hit && !ok && err == nil && g.after != nil {
		fire := g.after
		g.after = nil
		fire()
	}
	return ok, err
}

func putControl(t *testing.T, s *store.Store, before *TurnControlState, after TurnControlState) {
	t.Helper()
	if ok, err := WriteTurnControl(t.Context(), s, before, after); err != nil || !ok {
		t.Fatalf("write turn_control: ok=%v err=%v", ok, err)
	}
}

// A turn that finishes and moves to the archive while its rebind is in flight
// is a completed duplicate.
func TestATurnArchivedDuringRebindIsADuplicate(t *testing.T) {
	s, raw := openTurnRaw(t)
	if _, err := OpenTurnContext(s, "t1", "demo", "", "tg:1", "u1", "", nil); err != nil {
		t.Fatal(err)
	}
	gate := &raceGate{Store: raw, op: objstore.Update, before: func() {
		tc, _ := TurnContextOf(s, "t1")
		if done, err := FinishControlledTurn(t.Context(), s, tc, nil, nil); err != nil || !done {
			t.Fatalf("finish: done=%v err=%v", done, err)
		}
		if it, ok := archivedTurn(t, s, "t1"); !ok || it.Attrs[schema.AttrTurnState] != schema.TurnDone {
			t.Fatalf("the turn is not archived done: %v %v", it, ok)
		}
	}}

	live, err := OpenTurnContext(store.NewOver(gate), "t1", "demo", "", "tg:1", "u1", "", nil)

	if live || err != nil {
		t.Fatalf("live=%v err=%v, want a skipped duplicate", live, err)
	}
}

// A due time that does not parse is one no recovery pass picks up, so it is an
// error and not a deferral.
func TestAMalformedDueTimeIsAnError(t *testing.T) {
	s := openTurnEntities(t)
	key, err := schema.TurnKey("t1")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.WriteEntities(t.Context(), nil, objstore.Write{Op: objstore.Put, Entity: schema.TurnContexts, Key: key,
		Attrs: map[string]string{schema.AttrTurnState: schema.TurnRunning,
			"next_attempt_at": strings.Repeat("x", len(core.NowTS()))}}); err != nil {
		t.Fatal(err)
	}

	live, err := OpenTurnContext(s, "t1", "demo", "", "tg:1", "u1", "", nil)

	if live || err == nil || errors.Is(err, ErrTurnDeferred) || !strings.Contains(err.Error(), "next_attempt_at") {
		t.Fatalf("live=%v err=%v, want an error naming next_attempt_at", live, err)
	}
}

// A refusal is transient: one of them never stops the retries.
func TestARefusedBindingTakesTheRetryBackoff(t *testing.T) {
	s, raw := openTurnRaw(t)
	before := TurnControlState{Phase: "closed", Episode: "e"}
	putControl(t, s, nil, before)
	gate := &raceGate{Store: raw, op: objstore.Put, before: func() {
		putControl(t, s, &before, TurnControlState{Phase: "closed", Episode: "e2"})
	}}

	live, err := OpenTurnContext(store.NewOver(gate), "t1", "demo", "", "tg:1", "u1", "",
		&TurnAdmission{Controlled: true, ControlBefore: &before})

	if live || !errors.Is(err, ErrBindingRefused) {
		t.Fatalf("live=%v err=%v, want ErrBindingRefused", live, err)
	}
	now := time.Now()
	if d := retry.Next(0, retry.FromError(err, now), now, time.Time{}); d.Stop || !d.NextAt.After(now) {
		t.Fatalf("decision stop=%v next=%v, want a later retry", d.Stop, d.NextAt)
	}
}

// The guard that refused can hold again by the time it is read back. The error
// reports what the later read saw and does not say that refused the write.
func TestARefusalReportsTheLaterReadOnly(t *testing.T) {
	s, raw := openTurnRaw(t)
	const jid = "tg:1"
	before := TurnControlState{Phase: "closed", Episode: "e"}
	moved := TurnControlState{Phase: "closed", Episode: "new"}
	putControl(t, s, nil, moved)
	if _, err := OpenTurnContext(s, "t1", "demo", "", jid, "u1", "", nil); err != nil {
		t.Fatal(err)
	}
	gate := &raceGate{Store: raw, op: objstore.Update, after: func() {
		putControl(t, s, &moved, before)
		if err := s.WriteEntities(t.Context(), nil, objstore.Write{Op: objstore.Put, Entity: schema.Chats,
			Key: objstore.Key{Partition: schema.OwnerRoutd, Sort: jid}}); err != nil {
			t.Fatal(err)
		}
	}}

	_, err := OpenTurnContext(store.NewOver(gate), "t1", "demo", "", jid, "u1", "", &TurnAdmission{
		Controlled: true, ControlBefore: &before, InputKeys: []objstore.Key{{Partition: jid, Sort: "input"}},
	})

	want := "a guard changed or failed; a later read sees chats/tg:1 already exists"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want it to say %q", err, want)
	}
}
