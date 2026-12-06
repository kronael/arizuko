package groups

import (
	"github.com/kronael/arizuko/store"
	"reflect"
	"testing"
)

func TestNetworkRulesAddRemoveList(t *testing.T) {
	s, err := store.OpenMem()
	if err != nil {
		t.Fatalf("OpenMem: %v", err)
	}
	defer s.Close()

	if err := AddNetworkRule(s, "acme/eng", "github.com", "alice"); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := AddNetworkRule(s, "acme/eng", "npmjs.org", "alice"); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := AddNetworkRule(s, "acme/eng", "github.com", "bob"); err != nil {
		t.Fatalf("Add (dup): %v", err)
	}

	rules, err := ListNetworkRules(s, "acme/eng")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(rules) != 2 {
		t.Fatalf("want 2 rules (dup ignored), got %d: %+v", len(rules), rules)
	}

	if err := RemoveNetworkRule(s, "acme/eng", "github.com"); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	rules, _ = ListNetworkRules(s, "acme/eng")
	if len(rules) != 1 || rules[0].Target != "npmjs.org" {
		t.Fatalf("after remove: %+v", rules)
	}
}

// TestAddNetworkRuleValidates: the CLI write path had NO validation — a URL,
// a host:port or an IP was stored and silently never matched (egress/README.md § Validation).
// Now the rule is refused where the operator writes it, with the reason; `*`
// stays writable as the folder's allow-all row (live rows exist on krons and
// marinade), and a *.glob lands normalized so deny-by-same-syntax works.
func TestAddNetworkRuleValidates(t *testing.T) {
	s, err := store.OpenMem()
	if err != nil {
		t.Fatalf("OpenMem: %v", err)
	}
	defer s.Close()

	for _, target := range []string{
		"https://example.com", "example.com:443", "example.com/path",
		"user@example.com", "10.0.0.8", "10.0.0.0/8", "api.*.example.com", "",
	} {
		if err := AddNetworkRule(s, "acme", target, "cli"); err == nil {
			t.Errorf("AddNetworkRule(%q) accepted a rule that can never match", target)
		}
	}
	if rules, _ := ListNetworkRules(s, "acme"); len(rules) != 0 {
		t.Fatalf("rejected targets must not persist: %+v", rules)
	}

	if err := AddNetworkRule(s, "acme", "*", "cli"); err != nil {
		t.Fatalf("the * allow-all row must stay writable by the operator: %v", err)
	}
	if err := AddNetworkRule(s, "acme", "*.Api.Example.com.", "cli"); err != nil {
		t.Fatalf("a *.glob is a valid rule: %v", err)
	}
	rules, _ := ListNetworkRules(s, "acme")
	if len(rules) != 2 || rules[0].Target != "*" || rules[1].Target != "api.example.com" {
		t.Fatalf("want [* api.example.com] stored normalized, got %+v", rules)
	}

	// Remove by the glob syntax the operator used to add it.
	if err := RemoveNetworkRule(s, "acme", "*.api.example.com"); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if rules, _ := ListNetworkRules(s, "acme"); len(rules) != 1 || rules[0].Target != "*" {
		t.Fatalf("glob-syntax remove must hit the normalized row: %+v", rules)
	}
}

func TestResolveAllowlistDedup(t *testing.T) {
	s, err := store.OpenMem()
	if err != nil {
		t.Fatalf("OpenMem: %v", err)
	}
	defer s.Close()

	// same target at multiple levels — must dedupe
	if err := AddNetworkRule(s, "acme", "github.com", "x"); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := AddNetworkRule(s, "acme/eng", "github.com", "x"); err != nil {
		t.Fatalf("Add: %v", err)
	}

	got, err := ResolveAllowlist(s, "acme/eng")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	count := 0
	for _, t := range got {
		if t == "github.com" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("github.com appears %d times, want 1: %v", count, got)
	}
}

func TestFolderAncestry(t *testing.T) {
	tests := []struct {
		in   string
		want []string
	}{
		{"", []string{""}},
		{"a", []string{"", "a"}},
		{"a/b", []string{"", "a", "a/b"}},
		{"a/b/c/d", []string{"", "a", "a/b", "a/b/c", "a/b/c/d"}},
	}
	for _, tc := range tests {
		got := folderAncestry(tc.in)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("folderAncestry(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}
