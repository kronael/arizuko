package routes

import (
	"fmt"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
	"testing"
)

func TestRouteTokenTargetReadsOnlyMatchingKeys(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	for i := range 40 {
		if err := InsertRouteToken(s, fmt.Sprint(i), RouteToken{JID: fmt.Sprintf("web:noise%d", i), OwnerFolder: "world", TargetFolder: "world"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := InsertRouteToken(s, "wanted", RouteToken{JID: "web:world/chat", OwnerFolder: "world", TargetFolder: "world"}); err != nil {
		t.Fatal(err)
	}
	c := &storetest.ReadCounter{Store: s.Obj()}
	got, err := RouteTokenTargetByJID(t.Context(), c, "web:world/chat")
	if err != nil || got != "world" || c.Rows != 2 {
		t.Fatalf("target=%s rows=%d err=%v", got, c.Rows, err)
	}
	if ok, err := RevokeRouteToken(s, "web:world/chat", "world"); err != nil || !ok {
		t.Fatalf("revoke: %v %v", ok, err)
	}
	c.Rows = 0
	if got, err = RouteTokenTargetByJID(t.Context(), c, "web:world/chat"); err != nil || got != "" || c.Rows != 0 {
		t.Fatalf("revoked=%s rows=%d err=%v", got, c.Rows, err)
	}
}
func TestRouteTokenStateMigrationRunsOnce(t *testing.T) {
	s, raw := storetest.OpenRaw(t)
	defer s.Close()
	w, err := RouteTokenPut("legacy", RouteToken{JID: "web:world/chat", OwnerFolder: "world", TargetFolder: "world"}, schema.RouteTokenKindRoute)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := raw.GuardedBatch(t.Context(), nil, []objstore.Write{w}); err != nil || !ok {
		t.Fatalf("seed %v %v", ok, err)
	}
	if err := s.MigrateStateIndexes(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, err := RouteTokenTargetByJID(t.Context(), s.Obj(), "web:world/chat"); err != nil || got != "world" {
		t.Fatalf("target %s %v", got, err)
	}
	c := &storetest.ReadCounter{Store: s.Obj()}
	if err := store.NewOver(c).MigrateStateIndexes(t.Context()); err != nil || c.Rows != 7 {
		t.Fatalf("repeat rows=%d err=%v", c.Rows, err)
	}
}
