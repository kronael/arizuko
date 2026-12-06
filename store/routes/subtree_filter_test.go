package routes

import (
	"testing"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store/storetest"
)

// ListRoutes scopes on `target`, which carries a `#topic` fragment as well as
// a `/` subtree, so both separators go through the same predicate; a root
// caller sees the whole table (BUGS A3).
func TestListRoutesIsNotWidenedByLikeMetacharacters(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	targets := []string{"a_b", "a_b/one", "a_b#t", "aXb", "aXb/two", "aXb#t"}
	for _, target := range targets {
		if _, err := PutRouteRow(s, core.Route{Seq: 1, Match: "platform=slack", Target: target}); err != nil {
			t.Fatal(err)
		}
	}
	scoped, err := ListRoutes(s, "a_b", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range scoped {
		if r.Target == "aXb" || r.Target == "aXb/two" || r.Target == "aXb#t" {
			t.Errorf("ListRoutes(a_b) returned %q", r.Target)
		}
	}
	if len(scoped) != 3 {
		t.Errorf("ListRoutes(a_b) returned %d rows, want its own 3", len(scoped))
	}
	root, err := ListRoutes(s, "a_b", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(root) != len(targets) {
		t.Errorf("root ListRoutes returned %d rows, want the whole table %d", len(root), len(targets))
	}
}
