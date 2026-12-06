package store

import (
	"context"
	"testing"

	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store/schema"
)

type stateReadCounter struct {
	objstore.Store
	rows int
}

func (c *stateReadCounter) Query(ctx context.Context, q objstore.Query) ([]objstore.Item, error) {
	measured := q
	measured.Where, measured.Project = nil, nil
	if len(q.Where) > 0 {
		measured.Limit = 0
	}
	items, err := c.Store.Query(ctx, measured)
	if err != nil {
		return nil, err
	}
	c.rows += len(items)
	return c.Store.Query(ctx, q)
}

type legacyTurnData struct{ objstore.Store }

func (l legacyTurnData) Query(ctx context.Context, q objstore.Query) ([]objstore.Item, error) {
	rows, err := l.Store.Query(ctx, q)
	if q.Entity == schema.TurnContexts {
		for i := range rows {
			rows[i].Attrs[schema.AttrTurnStartedAt] = "2020-01-01T00:00:00Z"
		}
	}
	return rows, err
}
func TestIndexUpdatePreservesUntouchedLegacyData(t *testing.T) {
	s := openEntities(t)
	if ok, err := s.obj.GuardedBatch(t.Context(), nil, []objstore.Write{{Op: objstore.Put, Entity: schema.TurnContexts,
		Key: objstore.Key{Partition: schema.OwnerRoutd, Sort: "legacy"}, Attrs: map[string]string{
			schema.AttrTurnState: schema.TurnRunning, schema.AttrTurnStartedAt: "2020-01-01T00:00:00.000000000Z",
		}}}); err != nil || !ok {
		t.Fatalf("seed: %v %v", ok, err)
	}
	legacy := NewOver(legacyTurnData{s.obj})
	if err := legacy.WriteEntities(t.Context(), nil, objstore.Write{Op: objstore.Update, Entity: schema.TurnContexts,
		Key: objstore.Key{Partition: schema.OwnerRoutd, Sort: "legacy"}, Attrs: map[string]string{schema.AttrTurnRunReturned: schema.FlagSet}}); err != nil {
		t.Fatal(err)
	}
}
