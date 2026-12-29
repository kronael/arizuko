package acl

import (
	"context"
	"errors"
	"testing"

	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/storetest"
)

func TestMembership_AddAndIndex(t *testing.T) {
	s := storetest.OpenMem(t)
	if err := AddMembership(s, "alice", "role:operator", "admin"); err != nil {
		t.Fatalf("AddMembership: %v", err)
	}
	if got := memberNames(t, s, "role:operator"); len(got) != 1 || got[0] != "alice" {
		t.Fatalf("Members: %v", got)
	}
	if got, err := Ancestors(s, "alice"); err != nil || len(got) != 1 || got[0] != "role:operator" {
		t.Fatalf("Ancestors: %v", got)
	}
	if err := RemoveMembership(s, "alice", "role:operator"); err != nil {
		t.Fatal(err)
	}
	if got := memberNames(t, s, "role:operator"); len(got) != 0 {
		t.Fatalf("after remove: %v", got)
	}
}

func TestMembership_Idempotent(t *testing.T) {
	s := storetest.OpenMem(t)
	if err := AddMembership(s, "a", "b", ""); err != nil {
		t.Fatal(err)
	}
	if err := AddMembership(s, "a", "b", ""); err != nil {
		t.Fatalf("second AddMembership: %v", err)
	}
	if got := memberNames(t, s, "b"); len(got) != 1 {
		t.Fatalf("idempotency: %v", got)
	}
}

func TestMembership_SelfRejected(t *testing.T) {
	s := storetest.OpenMem(t)
	err := AddMembership(s, "alice", "alice", "")
	if !errors.Is(err, ErrSelfMembership) {
		t.Fatalf("expected ErrSelfMembership, got %v", err)
	}
}

func TestMembership_CycleDirect(t *testing.T) {
	s := storetest.OpenMem(t)
	if err := AddMembership(s, "a", "b", ""); err != nil {
		t.Fatal(err)
	}
	// b→a would close cycle.
	err := AddMembership(s, "b", "a", "")
	if !errors.Is(err, ErrCycle) {
		t.Fatalf("expected ErrCycle, got %v", err)
	}
}

func TestMembership_CycleTransitive(t *testing.T) {
	s := storetest.OpenMem(t)
	// a→b→c
	if err := AddMembership(s, "a", "b", ""); err != nil {
		t.Fatal(err)
	}
	if err := AddMembership(s, "b", "c", ""); err != nil {
		t.Fatal(err)
	}
	// c→a would close 3-step cycle.
	if err := AddMembership(s, "c", "a", ""); !errors.Is(err, ErrCycle) {
		t.Fatalf("expected ErrCycle, got %v", err)
	}
}

func TestMembership_AncestorsTransitive(t *testing.T) {
	s := storetest.OpenMem(t)
	if err := AddMembership(s, "a", "b", ""); err != nil {
		t.Fatal(err)
	}
	if err := AddMembership(s, "b", "c", ""); err != nil {
		t.Fatal(err)
	}
	if err := AddMembership(s, "c", "d", ""); err != nil {
		t.Fatal(err)
	}
	got, err := Ancestors(s, "a")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"b": true, "c": true, "d": true}
	if len(got) != 3 {
		t.Fatalf("Ancestors len: %v", got)
	}
	for _, g := range got {
		if !want[g] {
			t.Fatalf("unexpected ancestor %q in %v", g, got)
		}
	}
}

// TestACreateOnlyMergeIsIdempotentOnTheEdgeItDraws is membershipPut's shape:
// the write lands an edge and leaves an existing one exactly as it was, without
// making its row count an answer — which is what lets it ride in a batch some
// other write's condition decides.
func TestACreateOnlyMergeIsIdempotentOnTheEdgeItDraws(t *testing.T) {
	s := storetest.OpenMem(t)
	first, err := MembershipPut("folder:atlas", RoleMember, "system:first")
	if err != nil {
		t.Fatalf("render the edge: %v", err)
	}
	if err := s.WriteEntities(context.Background(), nil, first); err != nil {
		t.Fatalf("draw the edge: %v", err)
	}
	second, err := MembershipPut("folder:atlas", RoleMember, "system:second")
	if err != nil {
		t.Fatalf("render the edge again: %v", err)
	}
	if second.Op != objstore.Merge {
		t.Fatalf("the edge write is a %s; a create-if-absent Put REFUSES the batch it rides "+
			"in, which is why the four edge writers each held a transaction", second.Op)
	}
	if err := s.WriteEntities(context.Background(), nil, second); err != nil {
		t.Fatalf("re-draw the edge: %v", err)
	}
	edges, err := MemberEdges(s, RoleMember)
	if err != nil {
		t.Fatalf("read the edges: %v", err)
	}
	if len(edges) != 1 {
		t.Fatalf("the graph holds %d edges, want 1", len(edges))
	}
	if edges[0].AddedBy != "system:first" {
		t.Errorf("added_by is %q, want system:first: re-adding an edge that is there must not "+
			"restamp who drew it", edges[0].AddedBy)
	}
}

// memberNames are the direct children of parent.
func memberNames(t *testing.T, s *store.Store, parent string) []string {
	t.Helper()
	edges, err := MemberEdges(s, parent)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, edge := range edges {
		names = append(names, edge.Child)
	}
	return names
}
