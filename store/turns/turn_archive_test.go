package turns

import (
	"context"
	"maps"
	"sync"
	"testing"

	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
)

func liveTurn(t *testing.T, s *store.Store, turnID string) (objstore.Item, bool) {
	t.Helper()
	key, _ := schema.TurnKey(turnID)
	it, ok, err := s.ItemAt(t.Context(), schema.TurnContexts, key)
	if err != nil {
		t.Fatal(err)
	}
	return it, ok
}

func archivedTurn(t *testing.T, s *store.Store, turnID string) (objstore.Item, bool) {
	t.Helper()
	key, _ := schema.TurnKey(turnID)
	it, ok, err := s.ItemAt(t.Context(), schema.TurnArchive, key)
	if err != nil {
		t.Fatal(err)
	}
	return it, ok
}

// A turn that finishes leaves turn_context in the write that finishes it and
// lands in turn_archive with every attribute it carried, so the live reads
// never see it and a read by id still does.
func TestFinishedTurnMovesToTheArchiveWhole(t *testing.T) {
	s := openTurnEntities(t)
	if _, err := OpenTurnContext(s, "t1", "demo", "topic", "tg:1", "u1", "tg:origin", &TurnAdmission{InputLast: "cursor"}); err != nil {
		t.Fatal(err)
	}
	for _, set := range []error{
		SetTurnGatewayKey(s, "t1", "sha256:k"),
		SetTurnTriggerMsg(s, "t1", "pm-1"), SetRunReturned(s, "t1", "run-1"),
	} {
		if set != nil {
			t.Fatal(set)
		}
	}
	key, _ := schema.TurnKey("t1")
	if ok, err := s.TryWriteEntities(t.Context(), nil, objstore.Write{Op: objstore.Update, Entity: schema.TurnContexts, Key: key, Attrs: map[string]string{"provider_failure_kind": "transient", "provider_failure_attempt": "attempt"}}); err != nil || !ok {
		t.Fatalf("write provider facts: %v %v", ok, err)
	}
	before, _ := liveTurn(t, s, "t1")
	if err := SetTurnState(s, "t1", schema.TurnDone); err != nil {
		t.Fatal(err)
	}
	if _, ok := liveTurn(t, s, "t1"); ok {
		t.Fatal("the finished turn is still in turn_context")
	}
	archived, ok := archivedTurn(t, s, "t1")
	want := maps.Clone(before.Attrs)
	want[schema.AttrTurnState] = schema.TurnDone
	want["_index_revision"] = archived.Attrs["_index_revision"]
	if !ok || !maps.Equal(archived.Attrs, want) {
		t.Fatalf("archive holds %v, want %v", archived.Attrs, want)
	}
	tc, ok := TurnContextOf(s, "t1")
	if !ok || tc.State != schema.TurnDone || tc.ReturnTo != "tg:origin" || tc.ProviderFailureKind != "transient" {
		t.Fatalf("by id: %+v ok=%v", tc, ok)
	}
	if hash, err := TurnGatewayKey(s, "t1"); err != nil || hash != "sha256:k" {
		t.Fatalf("gateway key of an archived turn: %q %v", hash, err)
	}
	running, err := RunningTurns(s)
	if err != nil || len(running) != 0 {
		t.Fatalf("running turns = %v err %v", running, err)
	}
	since, err := TurnsSince(s, tc.StartedAt)
	if err != nil || len(since) != 1 || since[0].TurnID != "t1" {
		t.Fatalf("TurnsSince = %+v err %v", since, err)
	}
	if live, err := OpenTurnContext(s, "t1", "demo", "", "tg:1", "u1", "", nil); err != nil || live {
		t.Fatalf("an archived done turn opened again: live=%v err=%v", live, err)
	}
}

// A done turn whose run is still out stays live: a stop and the run's own
// return still write it.
func TestDoneTurnStaysLiveUntilItsRunReturns(t *testing.T) {
	s := openTurnEntities(t)
	if _, err := OpenTurnContext(s, "t1", "demo", "", "tg:1", "u1", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := SetTurnState(s, "t1", schema.TurnDone); err != nil {
		t.Fatal(err)
	}
	if _, ok := liveTurn(t, s, "t1"); !ok {
		t.Fatal("a done turn left turn_context before its run returned")
	}
	if err := SetRunReturned(s, "t1", ""); err != nil {
		t.Fatal(err)
	}
	if err := SetTurnState(s, "t1", schema.TurnDone); err != nil {
		t.Fatal(err)
	}
	if _, ok := liveTurn(t, s, "t1"); ok {
		t.Fatal("a done turn whose run returned is still in turn_context")
	}
}

// A turn whose status is still owed stays live until the acknowledgement that
// clears it, which moves it.
func TestOwedStatusKeepsTheTurnLiveUntilAcknowledged(t *testing.T) {
	s := openTurnEntities(t)
	if _, err := OpenTurnContext(s, "t1", "demo", "", "tg:1", "u1", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := SetRunReturned(s, "t1", ""); err != nil {
		t.Fatal(err)
	}
	tc, _ := TurnContextOf(s, "t1")
	if ok, err := FinishTurnStatus(t.Context(), s, tc); err != nil || !ok {
		t.Fatalf("finish status: %v %v", ok, err)
	}
	if _, ok := liveTurn(t, s, "t1"); !ok {
		t.Fatal("a turn that owes its status left turn_context")
	}
	owed, err := OwedTurnStatuses(t.Context(), s)
	if err != nil || len(owed) != 1 {
		t.Fatalf("owed = %v err %v", owed, err)
	}
	if err := AcknowledgeTurnStatus(t.Context(), s, owed[0]); err != nil {
		t.Fatal(err)
	}
	if _, ok := liveTurn(t, s, "t1"); ok {
		t.Fatal("the acknowledged turn is still in turn_context")
	}
	if it, ok := archivedTurn(t, s, "t1"); !ok || it.Attrs[schema.AttrTurnState] != schema.TurnDone {
		t.Fatalf("archive: %v ok=%v", it.Attrs, ok)
	}
}

// The expiry sweep finishes a turn too.
func TestExpiredTurnMovesToTheArchive(t *testing.T) {
	s := openTurnEntities(t)
	storetest.Seed(t, s, schema.TurnContexts, objstore.Key{Partition: schema.OwnerRoutd, Sort: "stale"}, map[string]string{
		schema.AttrTurnFolder: "demo", schema.AttrTurnState: schema.TurnRunning, "attempt_id": "a",
		schema.AttrTurnStartedAt: "2026-01-01T00:00:00.000000000Z",
	})
	if n, err := SweepExpiredRunning(s, 0); err != nil || n != 1 {
		t.Fatalf("swept %d err %v", n, err)
	}
	if _, ok := liveTurn(t, s, "stale"); ok {
		t.Fatal("the expired turn is still in turn_context")
	}
	if it, ok := archivedTurn(t, s, "stale"); !ok || it.Attrs[schema.AttrTurnState] != schema.TurnExpired {
		t.Fatalf("archive: %v ok=%v", it.Attrs, ok)
	}
}

// An expired turn may be bound again, afresh; a done one may not.
func TestAnArchivedExpiredTurnBindsAgain(t *testing.T) {
	s := openTurnEntities(t)
	storetest.Seed(t, s, schema.TurnArchive, objstore.Key{Partition: schema.OwnerRoutd, Sort: "stale"}, map[string]string{
		schema.AttrTurnFolder: "demo", schema.AttrTurnState: schema.TurnExpired,
	})
	live, err := OpenTurnContext(s, "stale", "demo", "", "tg:1", "u1", "", nil)
	if err != nil || !live {
		t.Fatalf("rebind of an expired turn: live=%v err=%v", live, err)
	}
	if tc, ok := TurnContextOf(s, "stale"); !ok || tc.State != schema.TurnRunning {
		t.Fatalf("by id: %+v", tc)
	}
}

type turnWriteRace struct {
	objstore.Store
	once sync.Once
	s    *store.Store
}

func (r *turnWriteRace) GuardedBatch(ctx context.Context, checks []objstore.Check,
	writes []objstore.Write) (bool, error) {
	for _, w := range writes {
		if w.Entity == schema.TurnArchive {
			r.once.Do(func() {
				_ = SetTurnGatewayKey(r.s, w.Key.Sort, "sha256:late")
			})
		}
	}
	return r.Store.GuardedBatch(ctx, checks, writes)
}

// An attribute written between the read and the move is carried, not lost: the
// move requires the item unchanged and reads it again.
func TestArchiveMoveKeepsAConcurrentWrite(t *testing.T) {
	s := openTurnEntities(t)
	if _, err := OpenTurnContext(s, "t1", "demo", "", "tg:1", "u1", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := SetRunReturned(s, "t1", ""); err != nil {
		t.Fatal(err)
	}
	racy := store.NewOver(&turnWriteRace{Store: s.Obj(), s: s})
	if err := SetTurnState(racy, "t1", schema.TurnDone); err != nil {
		t.Fatal(err)
	}
	it, ok := archivedTurn(t, s, "t1")
	if !ok || it.Attrs[attrTurnGatewayKey] != "sha256:late" {
		t.Fatalf("archive: %v ok=%v", it.Attrs, ok)
	}
}
