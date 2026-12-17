package auth_test

import (
	"slices"
	"testing"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store/acl"
)

// One test for "instance operator": an admin allow row scoped exactly `**` and
// no admin deny scoped `**`. Allows("admin","**") is wrong for this: the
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
			{"admin", "**", "allow", "u"}, {"admin", "a/**", "deny", "u"}}, true},
		{"global allow, global deny", [][4]string{
			{"admin", "**", "allow", "u"}, {"admin", "**", "deny", "u"}}, false},
		{"global allow, star-action global deny", [][4]string{
			{"admin", "**", "allow", "u"}, {"*", "**", "deny", "u"}}, false},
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
func TestUserScopesOperatorNeedsNoGlobalDeny(t *testing.T) {
	for deny, wantOp := range map[string]bool{"a/**": true, "**": false} {
		s := openMem(t)
		addRow(t, s, "u", "admin", "**", "allow")
		addRow(t, s, "u", "admin", deny, "deny")
		got, err := auth.UserScopes(s, "u")
		if err != nil {
			t.Fatal(err)
		}
		has := false
		for _, g := range got {
			has = has || g == "**"
		}
		if has != wantOp {
			t.Errorf("deny on %s: UserScopes = %v, `**` listed = %v, want %v", deny, got, has, wantOp)
		}
	}
}

// A row with params or a predicate is not the unconditional operator row.
func TestIsOperatorIgnoresConditionalRows(t *testing.T) {
	s := openMem(t)
	addRowFull(t, s, core.ACLRow{Principal: "p", Action: "admin", Scope: "**", Effect: "allow", Params: "jid=x"})
	addRowFull(t, s, core.ACLRow{Principal: "q", Action: "admin", Scope: "**", Effect: "allow", Predicate: "tier=gold"})
	if auth.IsOperatorSub(s, "p") {
		t.Error("an admin row with params must not make an operator")
	}
	if auth.IsOperatorSub(s, "q") {
		t.Error("an admin row with a predicate the caller lacks must not make an operator")
	}
}

// A tenant can write a deny on its own folder against role:operator (an
// agent's add_acl, a world owner's dashd grant form). That row narrows the
// folder; it must not demote the operators. The operator holds its power only
// through membership of role:operator, as in production: the `* **` row lives
// in the default layer.
func TestTenantDenyDoesNotDemoteOperators(t *testing.T) {
	s := openMem(t)
	if err := acl.PutMembership(s, "op", "role:operator", "test"); err != nil {
		t.Fatal(err)
	}
	// owner: dashd door (admin on the folder); agent: mcp:add_acl on the folder.
	addRowFull(t, s, core.ACLRow{Principal: "owner", Action: "admin", Scope: "w/**", Effect: "allow", GrantOption: true})
	addRowFull(t, s, core.ACLRow{Principal: auth.FolderPrincipal("w/a"), Action: "mcp:add_acl", Scope: "w/a", Effect: "allow"})
	deny := core.ACLRow{Principal: "role:operator", Action: "admin", Scope: "w/a", Effect: "deny"}

	if _, err := auth.CheckGrant(s, auth.Caller{Principal: "owner"}, auth.Ask{Action: "admin", Scope: "w/a"}, auth.Mutation{Row: deny}); err != nil {
		t.Fatalf("fixture: the dashd door must accept the owner's deny: %v", err)
	}
	if _, err := auth.CheckGrant(s, auth.Caller{Route: "w/a"}, auth.Ask{Action: "mcp:add_acl", Scope: "w/a"}, auth.Mutation{Row: deny}); err != nil {
		t.Fatalf("fixture: the agent door must accept the folder's deny: %v", err)
	}
	if err := acl.AddACLRow(s, deny, ""); err != nil {
		t.Fatal(err)
	}

	if !auth.IsOperatorSub(s, "op") {
		t.Fatal("a deny on a tenant folder demoted the instance operator")
	}
	scopes, err := auth.UserScopes(s, "op")
	if err != nil || !slices.Contains(scopes, "**") {
		t.Fatalf("UserScopes(op) = %v, %v; want `**` listed", scopes, err)
	}
	if auth.Authorize(s, auth.Caller{Principal: "op"}, "admin", "w/a", nil) {
		t.Error("the deny must still narrow the folder it names")
	}
	if !auth.Authorize(s, auth.Caller{Principal: "op"}, "admin", "w/b", nil) {
		t.Error("the deny must not reach a sibling folder")
	}
}

// A door on a scope that reaches every folder (`**`, `*`, `*/**`, `**/**`,
// `?*`) takes the operator test, and a grant of `**` needs a held `**`: an
// admin row scoped `*`, `*/**`, `**/**` or `?*` matches those strings and
// opens none of them.
func TestInstanceScopeGrantNeedsOperator(t *testing.T) {
	s := openMem(t)
	if err := acl.PutMembership(s, "op", "role:operator", "test"); err != nil {
		t.Fatal(err)
	}
	holders := map[string]string{"h1": "*", "h2": "*/**", "h3": "**/**", "h4": "?*"}
	for who, scope := range holders {
		addRowFull(t, s, core.ACLRow{Principal: who, Action: "admin", Scope: scope, Effect: "allow", GrantOption: true})
	}
	allow := core.ACLRow{Principal: "bob", Action: "admin", Scope: "**", Effect: "allow"}
	for who, held := range holders {
		caller := auth.Caller{Principal: who}
		for _, scope := range []string{"**", "*", "*/**", "**/**", "?*"} {
			deny := core.ACLRow{Principal: "role:operator", Action: "admin", Scope: scope, Effect: "deny"}
			if _, err := auth.CheckGrant(s, caller, auth.Ask{Action: "admin", Scope: scope}, auth.Mutation{Row: deny}); err == nil {
				t.Errorf("holder of %s wrote a deny at %s through the door", held, scope)
			}
		}
		if _, err := auth.CheckGrant(s, caller, auth.Ask{}, auth.Mutation{Row: allow}); err == nil {
			t.Errorf("holder of %s granted admin at ** without a door", held)
		}
	}
	if _, err := auth.CheckGrant(s, auth.Caller{Principal: "op"}, auth.Ask{Action: "admin", Scope: "**"}, auth.Mutation{Row: allow}); err != nil {
		t.Errorf("the operator must still grant at **: %v", err)
	}
	// A folder-scoped glob is not the instance: a world owner's door still works.
	addRowFull(t, s, core.ACLRow{Principal: "owner", Action: "admin", Scope: "w/**", Effect: "allow", GrantOption: true})
	deny := core.ACLRow{Principal: "x", Action: "mcp:send", Scope: "w/**", Effect: "deny"}
	if _, err := auth.CheckGrant(s, auth.Caller{Principal: "owner"}, auth.Ask{Action: "admin", Scope: "w/**"}, auth.Mutation{Row: deny}); err != nil {
		t.Errorf("a door on w/** must stay open to its admin: %v", err)
	}
}

// A glob in the first segment reaches folders the probe names miss, so it takes
// the operator test too: `[a-z]*/**`, `?` and `??*` each lock operators out of
// the folders they match. A glob inside one folder stays open to its admin.
func TestFirstSegmentGlobNeedsOperator(t *testing.T) {
	s := openMem(t)
	addRowFull(t, s, core.ACLRow{Principal: "h", Action: "admin", Scope: "*/**", Effect: "allow", GrantOption: true})
	addRowFull(t, s, core.ACLRow{Principal: "owner", Action: "admin", Scope: "w/**", Effect: "allow", GrantOption: true})
	for _, scope := range []string{"[a-z]*/**", "?", "??*", "[a-z0-9]*", "*x"} {
		deny := core.ACLRow{Principal: "role:operator", Action: "admin", Scope: scope, Effect: "deny"}
		if _, err := auth.CheckGrant(s, auth.Caller{Principal: "h"}, auth.Ask{Action: "admin", Scope: scope}, auth.Mutation{Row: deny}); err == nil {
			t.Errorf("a non-operator wrote a deny at %s through the door", scope)
		}
	}
	for _, scope := range []string{"w/**", "w/*", "w/?", "w/[a-z]*"} {
		deny := core.ACLRow{Principal: "x", Action: "mcp:send", Scope: scope, Effect: "deny"}
		if _, err := auth.CheckGrant(s, auth.Caller{Principal: "owner"}, auth.Ask{Action: "admin", Scope: scope}, auth.Mutation{Row: deny}); err != nil {
			t.Errorf("the admin of w refused at %s: %v", scope, err)
		}
	}
}
