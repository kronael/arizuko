package turns

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
)

func TestTurnWorkReadsTheLivePartitionOnce(t *testing.T) {
	s, raw := openTurnRaw(t)
	now := time.Now()
	for i := range 40 {
		if _, err := OpenTurnContext(s, fmt.Sprint(i), "demo", "", "chat", "u", "", nil); err != nil {
			t.Fatal(err)
		}
	}
	write := func(id string, attrs map[string]string) {
		t.Helper()
		if err := s.WriteEntities(t.Context(), nil, objstore.Write{Op: objstore.Update, Entity: schema.TurnContexts,
			Key: objstore.Key{Partition: schema.OwnerRoutd, Sort: id}, Attrs: attrs}); err != nil {
			t.Fatal(err)
		}
	}
	write("0", map[string]string{schema.AttrTurnState: schema.TurnPendingRetry, "next_attempt_at": core.TS(now.Add(-time.Second))})
	write("1", map[string]string{schema.AttrTurnState: schema.TurnPendingRetry, "next_attempt_at": core.TS(now.Add(time.Hour))})
	write("2", map[string]string{"status_owed": "running"})
	if err := SetRunReturned(s, "3", ""); err != nil {
		t.Fatal(err)
	}
	write("4", map[string]string{schema.AttrTurnStartedAt: core.TS(now.Add(-2 * time.Hour))})
	c := &storetest.ReadCounter{Store: raw}
	reader := store.NewOver(c)
	for _, read := range []struct {
		name, id string
		fn       func() ([]TurnContext, error)
	}{
		{"retry", "0", func() ([]TurnContext, error) { return DeferredTurns(t.Context(), reader, now) }},
		{"status", "2", func() ([]TurnContext, error) { return OwedTurnStatuses(t.Context(), reader) }},
		{"recovery", "3", func() ([]TurnContext, error) { return RecoverableTurns(t.Context(), reader) }},
	} {
		t.Run(read.name, func(t *testing.T) {
			c.Rows = 0
			turns, err := read.fn()
			if err != nil || len(turns) != 1 || turns[0].TurnID != read.id || c.Rows != 40 {
				t.Fatalf("turns=%v err=%v rows=%d", turns, err, c.Rows)
			}
		})
	}
	c.Rows = 0
	if n, err := SweepExpiredRunning(reader, time.Hour); err != nil || n != 1 || c.Rows > 44 {
		t.Fatalf("expiry=%d err=%v rows=%d", n, err, c.Rows)
	}
	if err := SetTurnState(s, "0", schema.TurnDone); err != nil {
		t.Fatal(err)
	}
	if err := SetTurnState(s, "3", schema.TurnDone); err != nil {
		t.Fatal(err)
	}
	tc, _ := TurnContextOf(s, "2")
	if err := AcknowledgeTurnStatus(t.Context(), s, tc); err != nil {
		t.Fatal(err)
	}
	c.Rows = 0
	a, e1 := DeferredTurns(t.Context(), reader, now)
	b, e2 := OwedTurnStatuses(t.Context(), reader)
	d, e3 := RecoverableTurns(t.Context(), reader)
	n, e4 := SweepExpiredRunning(reader, time.Hour)
	if len(a)+len(b)+len(d) != 0 || n != 0 || e1 != nil || e2 != nil || e3 != nil || e4 != nil {
		t.Fatalf("acknowledged work remains: %v %v %v %v rows=%d", e1, e2, e3, e4, c.Rows)
	}
}

func TestTurnHistoryReadsOnlyWindow(t *testing.T) {
	s, raw := openTurnRaw(t)
	now := time.Now()
	for i := range 40 {
		at := now.Add(-time.Hour)
		if i == 0 {
			at = now
		}
		if err := s.WriteEntities(context.Background(), nil, objstore.Write{Op: objstore.Put, Entity: schema.TurnArchive,
			Key: objstore.Key{Partition: schema.OwnerRoutd, Sort: fmt.Sprint(i)}, Attrs: map[string]string{
				schema.AttrTurnStartedAt: core.TS(at), schema.AttrTurnState: schema.TurnDone,
			}}); err != nil {
			t.Fatal(err)
		}
	}
	c := &storetest.ReadCounter{Store: raw}
	turns, err := TurnsSince(store.NewOver(c), now)
	if err != nil || len(turns) != 1 || turns[0].TurnID != "0" || c.Rows != 2 {
		t.Fatalf("history=%v err=%v rows=%d", turns, err, c.Rows)
	}
}

type expiryRace struct {
	objstore.Store
	other *store.Store
	fired bool
}

func (r *expiryRace) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	if !r.fired {
		r.fired = true
		if err := r.other.WriteEntities(ctx, nil, objstore.Write{Op: objstore.Update, Entity: schema.TurnContexts,
			Key: objstore.Key{Partition: schema.OwnerRoutd, Sort: "race"}, Attrs: map[string]string{schema.AttrTurnStartedAt: core.NowTS()}}); err != nil {
			return false, err
		}
	}
	return r.Store.GuardedBatch(ctx, checks, writes)
}
func TestExpiryKeepsConcurrentRestart(t *testing.T) {
	s, raw := openTurnRaw(t)
	if err := s.WriteEntities(t.Context(), nil, objstore.Write{Op: objstore.Put, Entity: schema.TurnContexts,
		Key: objstore.Key{Partition: schema.OwnerRoutd, Sort: "race"}, Attrs: map[string]string{
			schema.AttrTurnState: schema.TurnRunning, schema.AttrTurnStartedAt: core.TS(time.Now().Add(-2 * time.Hour)),
		}}); err != nil {
		t.Fatal(err)
	}
	reader := store.NewOver(&expiryRace{Store: raw, other: s})
	n, err := SweepExpiredRunning(reader, time.Hour)
	tc, _ := TurnContextOf(s, "race")
	if err != nil || n != 0 || tc.State != schema.TurnRunning {
		t.Fatalf("fresh turn expired: n=%d err=%v turn=%+v", n, err, tc)
	}
}

func TestTurnIndexMigrationPreservesLegacyWork(t *testing.T) {
	s, raw := openTurnRaw(t)
	now := time.Now()
	for _, entity := range []string{schema.TurnContexts, schema.TurnArchive} {
		ok, err := raw.GuardedBatch(t.Context(), nil, []objstore.Write{{Op: objstore.Put, Entity: entity,
			Key: objstore.Key{Partition: schema.OwnerRoutd, Sort: entity}, Attrs: map[string]string{
				schema.AttrTurnState: schema.TurnPendingRetry, "next_attempt_at": core.TS(now), schema.AttrTurnStartedAt: core.TS(now),
			}}})
		if err != nil || !ok {
			t.Fatalf("seed legacy: %v %v", ok, err)
		}
	}
	if err := s.MigrateStateIndexes(t.Context()); err != nil {
		t.Fatal(err)
	}
	turns, err := DeferredTurns(t.Context(), s, now)
	history, historyErr := TurnsSince(s, now)
	if err != nil || historyErr != nil || len(turns) != 1 || len(history) != 2 {
		t.Fatalf("lost legacy work: %v %v %v %v", turns, history, err, historyErr)
	}
}
