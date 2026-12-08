package runed

import (
	"github.com/kronael/arizuko/runed/runstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
	"testing"
)

func openTestDB(t testing.TB) *DB {
	t.Helper()
	h, release, err := store.TestOwner(schema.OwnerRuned, runstore.Entities...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := release(); err != nil {
			t.Error(err)
		}
	})
	return OpenOver(h)
}

func testActiveCount(t testing.TB, db *DB) int {
	t.Helper()
	n, err := db.LiveSpawnCount(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return n
}
