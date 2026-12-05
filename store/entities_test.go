package store

import (
	"context"
	"testing"

	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/objstore/dynstore/dyntest"
)

func TestMain(m *testing.M) { dyntest.Main(m) }

// openEntities opens a store holding BOTH owners' entities and the audit
// record — what a real opener makes at boot, through the one applier
// (store.PrepareOwner, reached from routd/db.go and onbod/db.go). A real opener
// names the single owner whose tables it holds; this stand-in stands in for
// every one of them, so it asks for both.
func openEntities(t *testing.T) *Store {
	t.Helper()
	s, err := OpenMem()
	if err != nil {
		t.Fatalf("open a test namespace: %v", err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Errorf("release the test namespace: %v", err)
		}
	})
	return s
}

// seed writes one item with the attributes verbatim, for a fixture no live
// writer can make: an instant in the past, an attribute every writer stamps.
func seed(t *testing.T, s *Store, entity string, key objstore.Key, attrs map[string]string) {
	t.Helper()
	if err := s.WriteEntities(context.Background(), nil, objstore.Write{
		Op: objstore.Put, Entity: entity, Key: key, Attrs: attrs,
	}); err != nil {
		t.Fatalf("seed %s: %v", entity, err)
	}
}

func countItems(t *testing.T, s *Store, entity, partition string) int {
	t.Helper()
	items, err := s.Obj().Query(context.Background(), objstore.Query{Entity: entity, Partition: partition})
	if err != nil {
		t.Fatalf("read %s/%s: %v", entity, partition, err)
	}
	return len(items)
}
