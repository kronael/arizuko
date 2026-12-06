package routd

import (
	"slices"
	"testing"

	"github.com/kronael/arizuko/store/groups"
)

// TestResolveAllowlist: a folder inherits the instance base (folder=”) seeded by
// the migration plus every ancestor's network_rules, de-duped + sorted.
func TestResolveAllowlist(t *testing.T) {
	db := memDB(t)

	// base seed (anthropic.com, api.anthropic.com at folder='') comes from the
	// migration. Add a world rule + a leaf rule.
	for _, r := range []struct{ folder, target string }{
		{"acme", "acme.com"},
		{"acme/eng", "github.com"},
	} {
		if err := groups.AddNetworkRule(db.Store, r.folder, r.target, "test"); err != nil {
			t.Fatal(err)
		}
	}

	got, err := groups.ResolveAllowlist(db.Store, "acme/eng")
	if err != nil {
		t.Fatalf("ResolveAllowlist: %v", err)
	}
	// base ('') + acme + acme/eng, all inherited.
	for _, want := range []string{"anthropic.com", "api.anthropic.com", "acme.com", "github.com"} {
		if !slices.Contains(got, want) {
			t.Errorf("allowlist %v missing %q (ancestry inheritance broken)", got, want)
		}
	}

	// a sibling folder must NOT see acme/eng's leaf rule.
	other, _ := groups.ResolveAllowlist(db.Store, "acme/ops")
	if slices.Contains(other, "github.com") {
		t.Errorf("acme/ops leaked acme/eng rule: %v", other)
	}
}
