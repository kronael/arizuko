package store

import (
	"context"
	"slices"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store/schema"
)

func (s *Store) DueWork(ctx context.Context, kind string, now time.Time) ([]objstore.Item, error) {
	items, err := objstore.IndexItems(ctx, s.Obj(), "routd_work/"+kind, objstore.KeyPredicate{Op: objstore.LtKey, Value: core.TS(now) + "\x7f"}, 200)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(items, func(it objstore.Item) bool { return it.Attrs["due"] > core.TS(now) }), nil
}

func (s *Store) AcknowledgeWork(ctx context.Context, work objstore.Item) error {
	return s.finishWork(ctx, work, objstore.Delete, nil)
}

func (s *Store) RescheduleWork(ctx context.Context, work objstore.Item, due time.Time) error {
	return s.finishWork(ctx, work, objstore.Update, map[string]string{"due": core.TS(due)})
}

func (s *Store) finishWork(ctx context.Context, work objstore.Item, op objstore.WriteOp, attrs map[string]string) error {
	// A refused acknowledgment belongs to a newer generation, which stays pending.
	_, err := s.TryWriteEntities(ctx, nil, objstore.Write{Op: op, Entity: schema.RoutdWork, Key: work.Key, Attrs: attrs, Cond: objstore.Cond{Item: objstore.ItemPresent, Where: []objstore.Cmp{{Attr: "generation", Op: objstore.Eq, Value: work.Attrs["generation"]}}}})
	return err
}
