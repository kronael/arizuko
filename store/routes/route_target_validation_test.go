package routes

import (
	"context"
	"testing"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/storetest"
)

func TestRouteKeyValidatesTarget(t *testing.T) {
	for _, target := range []string{"team?bad", "team#{unknown}"} {
		if _, err := RouteKey(core.Route{Target: target, Match: "platform=slack"}); err == nil {
			t.Errorf("accepted %q", target)
		}
	}
}

func TestRouteWritersRejectInvalidTargets(t *testing.T) {
	s := storetest.OpenMem(t)
	id, err := AddRoute(s, core.Route{Seq: 1, Target: "team", Match: "platform=slack"})
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"team?unknown", "team#{unknown}"} {
		r := core.Route{Seq: 2, Target: target, Match: "platform=slack"}
		if _, err := AddRoute(s, r); err == nil {
			t.Errorf("AddRoute accepted %q", target)
		}
		if _, err := PutRouteRow(s, r); err == nil {
			t.Errorf("PutRouteRow accepted %q", target)
		}
		if _, err := UpdateRoute(s, id, r, ""); err == nil {
			t.Errorf("UpdateRoute accepted %q", target)
		}
		if _, err := PutRouteInto(context.Background(), s, &store.WriteSet{}, r, "", "", nil); err == nil {
			t.Errorf("PutRouteInto accepted %q", target)
		}
		if _, err := RouteCreateWrite(r, "", ""); err == nil {
			t.Errorf("seed accepted %q", target)
		}
	}
}
