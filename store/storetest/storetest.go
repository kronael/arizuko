// Package storetest holds the helpers the store sub-packages' tests share.
package storetest

import (
	"context"
	"testing"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/objstore/dynstore"
	"github.com/kronael/arizuko/store"
)

// OpenMem opens a store holding BOTH owners' entities and the audit record
// in a private test namespace, dropped when the test ends.
func OpenMem(t *testing.T) *store.Store {
	t.Helper()
	s, _ := OpenRaw(t)
	return s
}

// OpenRaw is OpenMem that also answers the handle beneath the state indexes,
// for a test that wraps it to inject a fault below them.
func OpenRaw(t *testing.T) (*store.Store, objstore.Store) {
	t.Helper()
	s, raw, err := store.OpenMemRaw()
	if err != nil {
		t.Fatalf("open a test namespace: %v", err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Errorf("release the test namespace: %v", err)
		}
	})
	return s, raw
}

// ReadCounter counts the items every Query reads, for a test that bounds how
// much a read touches. A filtered query counts what it read before the filter.
type ReadCounter struct {
	objstore.Store
	Rows int
}

func (c *ReadCounter) Query(ctx context.Context, q objstore.Query) ([]objstore.Item, error) {
	measured := q
	measured.Where, measured.Project = nil, nil
	if len(q.Where) > 0 {
		measured.Limit = 0
	}
	items, err := c.Store.Query(ctx, measured)
	if err != nil {
		return nil, err
	}
	c.Rows += len(items)
	return c.Store.Query(ctx, q)
}

// Seed writes one item with the attributes verbatim, for a fixture no live
// writer can make: an instant in the past, an attribute every writer stamps.
func Seed(t *testing.T, s *store.Store, entity string, key objstore.Key, attrs map[string]string) {
	t.Helper()
	if err := s.WriteEntities(context.Background(), nil, objstore.Write{
		Op: objstore.Put, Entity: entity, Key: key, Attrs: attrs,
	}); err != nil {
		t.Fatalf("seed %s: %v", entity, err)
	}
}

// CountItems is the number of items in one partition of an entity.
func CountItems(t *testing.T, s *store.Store, entity, partition string) int {
	t.Helper()
	items, err := s.Obj().Query(context.Background(), objstore.Query{Entity: entity, Partition: partition})
	if err != nil {
		t.Fatalf("read %s/%s: %v", entity, partition, err)
	}
	return len(items)
}

// AuditRows reads back every recorded row, newest first, through audit's own
// Query: the read an operator makes with GET /v1/audit.
func AuditRows(t *testing.T, s *store.Store) []audit.Row {
	t.Helper()
	rows, err := audit.Query(t.Context(), s.Obj(), audit.Filter{Limit: audit.MaxLimit})
	if err != nil {
		t.Fatalf("read the audit trail: %v", err)
	}
	return rows
}

// DropEntity takes one entity away from the raw handle under test, so a read
// fails on purpose: the driver answers a missing entity the way it answers a
// store that cannot be reached.
func DropEntity(t *testing.T, raw objstore.Store, entity string) {
	t.Helper()
	d, ok := raw.(*dynstore.Store)
	if !ok {
		t.Fatalf("this fixture is not served: %T", raw)
	}
	if err := d.DropEntity(context.Background(), entity); err != nil {
		t.Fatalf("drop %s: %v", entity, err)
	}
}

// AuditRowsFor reads back every recorded row carrying one action.
func AuditRowsFor(t *testing.T, s *store.Store, action string) []audit.Row {
	t.Helper()
	var out []audit.Row
	for _, r := range AuditRows(t, s) {
		if r.Action == action {
			out = append(out, r)
		}
	}
	return out
}
