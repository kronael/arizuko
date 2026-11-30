package store

import (
	"testing"

	"github.com/kronael/arizuko/core"
)

// ListRoutes scopes on `target`, which carries a `#topic` fragment as well as
// a `/` subtree, so both separators go through the same predicate.
func TestListRoutesIsNotWidenedByLikeMetacharacters(t *testing.T) {
	s := openMem(t)
	defer s.Close()
	for _, target := range []string{"a_b", "a_b/one", "a_b#t", "aXb", "aXb/two", "aXb#t"} {
		if _, err := s.PutRouteRow(core.Route{Seq: 1, Match: "platform=slack", Target: target}); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range s.ListRoutes("a_b", false) {
		if r.Target == "aXb" || r.Target == "aXb/two" || r.Target == "aXb#t" {
			t.Errorf("ListRoutes(a_b) returned %q", r.Target)
		}
	}
	if n := len(s.ListRoutes("a_b", false)); n != 3 {
		t.Errorf("ListRoutes(a_b) returned %d rows, want its own 3", n)
	}
}
