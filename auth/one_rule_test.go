package auth_test

import (
	"slices"
	"testing"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store/acl"
)

// A target that is a pattern needs a row that covers all of it, whatever the
// action: `*` names every top-level folder and is not the instance.
func TestPatternTargetNeedsARowThatCoversIt(t *testing.T) {
	for _, tc := range []struct {
		scope, target string
		want          bool
	}{
		{"**", "**", true},
		{"*", "**", false},
		{"*/**", "**", false},
		{"a/**", "a/**", true},
		{"a/**", "a/b/**", true},
		{"a/*", "a/**", false},
		{"*", "a", true},
		{"a/*", "a/b", true},
	} {
		s := openMem(t)
		addRow(t, s, "google:1", "*", tc.scope, "allow")
		for _, action := range []string{"admin", "installed_packages:list", "mcp:list_packages"} {
			if got := auth.Authorize(s, auth.Caller{Principal: "google:1"}, action, tc.target, nil); got != tc.want {
				t.Errorf("%s on %q with a row on %q = %v, want %v", action, tc.target, tc.scope, got, tc.want)
			}
		}
	}
}

// A deny inside the instance narrows its own folder; only one on `**` takes the
// operator's reach over the instance.
func TestDenyOnThePatternTarget(t *testing.T) {
	for deny, want := range map[string]bool{"a": true, "*": true, "a/**": true, "**": false} {
		s := openMem(t)
		addRow(t, s, "google:1", "admin", "**", "allow")
		addRow(t, s, "google:1", "admin", deny, "deny")
		if got := auth.Authorize(s, auth.Caller{Principal: "google:1"}, "admin", "**", nil); got != want {
			t.Errorf("admin on ** with a deny on %q = %v, want %v", deny, got, want)
		}
		if got := auth.IsOperatorSub(s, "google:1"); got != want {
			t.Errorf("operator with a deny on %q = %v, want %v", deny, got, want)
		}
	}
	s := openMem(t)
	addRow(t, s, "google:1", "admin", "a/**", "allow")
	addRow(t, s, "google:1", "admin", "a/*", "deny")
	if auth.Authorize(s, auth.Caller{Principal: "google:1"}, "admin", "a/**", nil) {
		t.Error("a deny below a subtree no longer refuses the subtree")
	}
}

// A capability takes a row that names it; `*` lends it to nobody and may still
// hand it out.
func TestCapabilityTakesARowThatNamesIt(t *testing.T) {
	for _, capability := range acl.Capabilities {
		s := openMem(t)
		if err := acl.AddMembership(s, "google:op", "role:operator", "test"); err != nil {
			t.Fatal(err)
		}
		addRow(t, s, "folder:a", "*", "a", "allow")
		if auth.Authorize(s, auth.Caller{Principal: "google:op"}, capability, "a", nil) ||
			auth.Authorize(s, auth.Caller{Principal: "folder:a"}, capability, "a", nil) {
			t.Errorf("`*` confers %s", capability)
		}
		addRow(t, s, "folder:b", capability, "b", "allow")
		if !auth.Authorize(s, auth.Caller{Principal: "folder:b"}, capability, "b", nil) {
			t.Errorf("a row naming %s does not confer it", capability)
		}
		grant := auth.Mutation{Row: core.ACLRow{Principal: "folder:a", Action: capability, Scope: "a", Effect: "allow"}}
		if _, err := auth.CheckGrant(s, auth.Caller{Principal: "google:op"}, auth.Ask{}, grant); err != nil {
			t.Errorf("an operator cannot grant %s: %v", capability, err)
		}
		addRow(t, s, "google:admin", "admin", "a", "allow")
		if _, err := auth.CheckGrant(s, auth.Caller{Principal: "google:admin"}, auth.Ask{}, grant); err == nil {
			t.Errorf("a folder admin granted %s", capability)
		}
	}
}

// The listing proxyd stamps as groups holds access, not rules about calls,
// shell keys, capabilities or grants that depend on a claim.
func TestUserScopesListsAccessOnly(t *testing.T) {
	s := openMem(t)
	for action, scope := range map[string]string{
		"hold:mcp:delete": "held", "shell:env:KEY": "shell", "egress": "egress",
		"interact": "chat", "mcp:reply": "tool", "admin": "own/**",
	} {
		addRow(t, s, "google:1", action, scope, "allow")
	}
	if err := acl.PutACLRow(s, core.ACLRow{Principal: "google:1", Action: "admin", Scope: "claimed",
		Effect: "allow", Predicate: "tier=gold"}); err != nil {
		t.Fatal(err)
	}
	got, err := auth.UserScopes(s, "google:1")
	if want := []string{"chat", "own/**", "tool"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("scopes = %v, %v; want %v", got, err, want)
	}
}

// A turn's sender confers a capability no more than its folder's `*` does.
func TestCapabilityIsNotLentByANamespaceOnATurn(t *testing.T) {
	s := openMem(t)
	addRow(t, s, "google:1", "web:*", "a", "allow")
	if auth.Authorize(s, auth.Caller{Principal: "google:1", Route: "a"}, "web:publish", "a", nil) {
		t.Error("`web:*` of the sender confers web:publish on the turn")
	}
}

// A clause with a value reads an empty claim; a bare key does not count it.
func TestPredicateReadsAnEmptyClaim(t *testing.T) {
	for predicate, denied := range map[string]bool{"folder=*": true, "folder=": true, "folder": false, "other=*": false} {
		s := openMem(t)
		addRow(t, s, "google:1", "admin", "a", "allow")
		if err := acl.PutACLRow(s, core.ACLRow{Principal: "google:1", Action: "admin", Scope: "a",
			Effect: "deny", Predicate: predicate}); err != nil {
			t.Fatal(err)
		}
		caller := auth.Caller{Principal: "google:1", Claims: map[string]string{"folder": ""}}
		if got := auth.Authorize(s, caller, "admin", "a", nil); got == denied {
			t.Errorf("deny under %q: allowed = %v, want %v", predicate, got, !denied)
		}
	}
}

// A person drops their own chat link whatever ordinary access they hold; a
// limit on the account stays with the link.
func TestOwnerDropsTheirOwnLink(t *testing.T) {
	drop := auth.Mutation{Remove: true, Row: core.ACLRow{Principal: "telegram:user/1", Scope: "google:1"}, Parent: "google:1"}
	s := openMem(t)
	addRow(t, s, "google:1", "admin", "a/**", "allow")
	if _, err := auth.CheckGrant(s, auth.Caller{Principal: "google:1"}, auth.Ask{}, drop); err != nil {
		t.Errorf("the owner of an ordinary account: %v", err)
	}
	if _, err := auth.CheckGrant(s, auth.Caller{Principal: "google:2"}, auth.Ask{}, drop); err == nil {
		t.Error("another person dropped the link")
	}
	addRow(t, s, "google:1", "mcp:send", "b", "deny")
	if _, err := auth.CheckGrant(s, auth.Caller{Principal: "google:1"}, auth.Ask{}, drop); err == nil {
		t.Error("the owner shed a deny with the link")
	}
}
