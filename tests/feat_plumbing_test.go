// Integration plumbing tests: the web_routes URL table and its inventory.
package tests

import (
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/ingress"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/tests/testutils"
)

func TestFeature_IntegrationPlumbing(t *testing.T) {
	// routd's web_routes reader over rows that exist. The items are addressed
	// at the coordinate store declares, because routd's own writers are
	// tx-scoped behind resreg; the subject here is the reader.
	t.Run("web-routes-table", func(t *testing.T) {
		db := mustRoutdDB(t)
		putWebRouteItem(t, db.Obj(), "/pub/demo", "public", "demo")
		rows, err := db.WebRoutes("demo")
		if err != nil || len(rows) != 1 || rows[0].Access != "public" {
			t.Fatalf("web routes = %+v err=%v", rows, err)
		}
		deleteWebRouteItem(t, db.Obj(), "/pub/demo")
		rows, _ = db.WebRoutes("demo")
		if len(rows) != 0 {
			t.Fatalf("after delete = %d rows, want 0", len(rows))
		}
	})
}

// TestStore_WebRouteInventory covers ingress.AllWebRoutes — the whole-table
// snapshot proxyd reads before matching a request. proxyd does the
// longest-prefix match itself, in Go, over that snapshot (proxyd/main.go:159),
// so the ordering this asserts is the contract and there is no SQL matcher.
func TestStore_WebRouteInventory(t *testing.T) {
	s := testutils.NewRoutdStore(t)

	now := time.Now()
	for _, f := range []string{"a", "b"} {
		if err := groups.PutGroupRow(s, core.Group{Folder: f, AddedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range [][2]string{
		{"/pub/a", "a"}, {"/pub/a/docs", "a"}, {"/pub/b", "b"},
	} {
		putWebRouteItem(t, s.Obj(), r[0], "public", r[1])
	}

	all, err := ingress.AllWebRoutes(s)
	if err != nil || len(all) != 3 {
		t.Fatalf("AllWebRoutes = %d err=%v, want 3", len(all), err)
	}
	// Ordered by path_prefix, so proxyd's snapshot is stable across reads.
	for i, want := range []string{"/pub/a", "/pub/a/docs", "/pub/b"} {
		if all[i].PathPrefix != want {
			t.Errorf("AllWebRoutes[%d] = %q, want %q", i, all[i].PathPrefix, want)
		}
	}
}

// putWebRouteItem lands one web access rule at the coordinate store declares
// for it, with the attribute names store exports. routd owns every write of
// these items and does it on resreg's transaction (store/ingress/web_routes.go), so a
// fixture that needs one outside a request addresses the item itself rather
// than growing a second writer.
func putWebRouteItem(t *testing.T, d objstore.Store, pathPrefix, access, folder string) {
	t.Helper()
	key, err := ingress.WebRouteKey(pathPrefix)
	if err != nil {
		t.Fatalf("coordinate of %s: %v", pathPrefix, err)
	}
	if _, err := d.GuardedBatch(t.Context(), nil, []objstore.Write{{
		Op: objstore.Put, Entity: schema.WebRoutes, Key: key,
		Attrs: map[string]string{
			ingress.AttrWebAccess:    access,
			schema.AttrWebFolder:     folder,
			ingress.AttrWebCreatedAt: core.NowTS(),
		},
	}}); err != nil {
		t.Fatalf("seed web route %s: %v", pathPrefix, err)
	}
}

// deleteWebRouteItem removes one rule by its coordinate.
func deleteWebRouteItem(t *testing.T, d objstore.Store, pathPrefix string) {
	t.Helper()
	key, err := ingress.WebRouteKey(pathPrefix)
	if err != nil {
		t.Fatalf("coordinate of %s: %v", pathPrefix, err)
	}
	if _, err := d.GuardedBatch(t.Context(), nil, []objstore.Write{{
		Op: objstore.Delete, Entity: schema.WebRoutes, Key: key,
	}}); err != nil {
		t.Fatalf("remove web route %s: %v", pathPrefix, err)
	}
}
