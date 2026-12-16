package auth_test

import (
	"testing"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/store/acl"
)

// One test for "instance operator": an admin allow row scoped exactly `**` and
// no admin deny of any scope. Allows("admin","**") is wrong for this: the
// matcher lets a row scoped `*` span `**`, and a deny on `a/**` never meets it.
func TestIsOperator(t *testing.T) {
	cases := []struct {
		name string
		rows [][4]string // action, scope, effect, principal
		want bool
	}{
		{"global admin", [][4]string{{"admin", "**", "allow", "u"}}, true},
		{"global star action", [][4]string{{"*", "**", "allow", "u"}}, true},
		{"star scope", [][4]string{{"admin", "*", "allow", "u"}}, false},
		{"subtree scope", [][4]string{{"admin", "a/**", "allow", "u"}}, false},
		{"global allow, narrower deny", [][4]string{
			{"admin", "**", "allow", "u"}, {"admin", "a/**", "deny", "u"}}, false},
		{"global allow, deny of another action", [][4]string{
			{"admin", "**", "allow", "u"}, {"mcp:send", "a", "deny", "u"}}, true},
		{"interact only", [][4]string{{"interact", "**", "allow", "u"}}, false},
		{"no rows", nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := openMem(t)
			for _, r := range c.rows {
				addRow(t, s, r[3], r[0], r[1], r[2])
			}
			if got := auth.IsOperatorSub(s, "u"); got != c.want {
				t.Fatalf("IsOperatorSub = %v, want %v", got, c.want)
			}
		})
	}
}

func TestIsOperatorViaRole(t *testing.T) {
	s := openMem(t)
	if err := acl.PutMembership(s, "u", "role:operator", "test"); err != nil {
		t.Fatal(err)
	}
	if !auth.IsOperatorSub(s, "u") {
		t.Fatal("role:operator member must be operator")
	}
}

// On a turn the sender's own rows never confer the operator test; the route's do.
func TestIsOperatorTurnAxis(t *testing.T) {
	s := openMem(t)
	addRow(t, s, "sender", "admin", "**", "allow")
	p, _, err := auth.ReadPolicy(s, auth.Caller{Principal: "sender", Route: "atlas"})
	if err != nil {
		t.Fatal(err)
	}
	if p.IsOperator() {
		t.Fatal("a sender's operator row must not confer operator on a route's turn")
	}
	addRow(t, s, auth.FolderPrincipal("atlas"), "admin", "**", "allow")
	p, _, _ = auth.ReadPolicy(s, auth.Caller{Principal: "sender", Route: "atlas"})
	if !p.IsOperator() {
		t.Fatal("the route's own operator row must confer it")
	}
}

// UserScopes feeds the X-User-Groups stamp, so `**` appears only for an operator.
func TestUserScopesOperatorNeedsNoDeny(t *testing.T) {
	s := openMem(t)
	addRow(t, s, "u", "admin", "**", "allow")
	addRow(t, s, "u", "admin", "a/**", "deny")
	got, err := auth.UserScopes(s, "u")
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range got {
		if g == "**" {
			t.Fatalf("UserScopes = %v: global allow with a narrower deny is not an operator", got)
		}
	}
}
