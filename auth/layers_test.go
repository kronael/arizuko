package auth_test

import (
	"context"
	"testing"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/folders"
	"github.com/kronael/arizuko/store/schema"
)

func TestPolicyLayers(t *testing.T) {
	s := openMem(t)
	c := auth.Caller{Principal: "folder:w"}
	for _, role := range []string{acl.RoleWorld, acl.RoleMember} {
		if err := acl.AddMembership(s, c.Principal, role, "test"); err != nil {
			t.Fatal(err)
		}
	}
	check := func(tool string, params map[string]string, want bool) {
		t.Helper()
		if got := mustHold(t, s, c, tool, "w", params); got != want {
			t.Fatalf("%s %v held = %v, want %v", tool, params, got, want)
		}
	}
	check("reply", nil, false)
	check("schedule_task", nil, true)
	if err := acl.RemoveMembership(s, c.Principal, acl.RoleMember); err != nil {
		t.Fatal(err)
	}
	check("reply", nil, true)
	if err := acl.AddMembership(s, c.Principal, acl.RoleMember, "test"); err != nil {
		t.Fatal(err)
	}
	addRow(t, s, c.Principal, auth.HoldPrefix+"reply", "w", acl.EffectAllow)
	check("reply", nil, true)
	check("like", nil, false)
	addRowFull(t, s, core.ACLRow{Principal: c.Principal, Action: auth.HoldPrefix + "like", Scope: "w", Effect: acl.EffectDeny, Params: "reaction=👀"})
	check("like", map[string]string{"reaction": "👀"}, false)
	check("like", map[string]string{"reaction": "❤️"}, false)
}

func TestPolicyDefaultsAndIsolation(t *testing.T) {
	s := openMem(t)
	if !auth.Authorize(s, auth.Caller{Principal: "service:dashd"}, "chats:update", "any/folder", nil) {
		t.Fatal("dashd default missing")
	}
	if err := acl.AddMembership(s, "user:operator", folders.RoleOperator, "test"); err != nil {
		t.Fatal(err)
	}
	c := auth.Caller{Principal: "user:operator"}
	if !auth.Authorize(s, c, "admin", "**", nil) {
		t.Fatal("operator default missing")
	}
	if mustHold(t, s, c, "reply", "w", nil) {
		t.Fatal("operator wildcard holds reply")
	}
	if keys := shellEnvKeys(t, s, c, "w", []string{"SECRET"}); len(keys) != 0 {
		t.Fatalf("operator wildcard grants secrets: %v", keys)
	}
	if err := authDelegateForTest(s, c.Principal, []core.ACLRow{{Principal: "user:other", Action: "mcp:send", Scope: "w", Effect: acl.EffectAllow}}); err != nil {
		t.Fatalf("operator cannot delegate: %v", err)
	}
}

// An operator who also holds a narrower local row without the grant option
// still delegates inside that row's scope.
func TestOperatorDelegatesInsideOwnLocalScope(t *testing.T) {
	t.Skip("L937: checkAuthority reads only the local layer once a local row meets the grant")
	s := openMem(t)
	if err := acl.AddMembership(s, "user:operator", folders.RoleOperator, "test"); err != nil {
		t.Fatal(err)
	}
	addRow(t, s, "user:operator", "admin", "rhias/**", acl.EffectAllow)
	row := core.ACLRow{Principal: "user:other", Action: "mcp:send", Scope: "rhias/nemo", Effect: acl.EffectAllow}
	if err := authDelegateForTest(s, "user:operator", []core.ACLRow{row}); err != nil {
		t.Fatalf("operator with a local admin row cannot delegate inside it: %v", err)
	}
}

func TestLocalHoldOverridesDefaultSkips(t *testing.T) {
	s := openMem(t)
	c := auth.Caller{Principal: "folder:w"}
	for _, role := range []string{acl.RoleWorld, acl.RoleMember} {
		if err := acl.AddMembership(s, c.Principal, role, "test"); err != nil {
			t.Fatal(err)
		}
	}
	addRow(t, s, c.Principal, auth.HoldPrefix+"*", "w", acl.EffectAllow)
	for _, tool := range auth.SkipApprovalTools() {
		if tool != "delete" {
			addRow(t, s, c.Principal, auth.HoldPrefix+tool, "w", acl.EffectDeny)
		}
	}
	if !mustHold(t, s, c, "delete", "w", nil) || mustHold(t, s, c, "reply", "w", nil) {
		t.Fatal("local hold and skips did not decide")
	}
}

func TestPolicyRefusesHeldScope(t *testing.T) {
	s := openMem(t)
	c := auth.Caller{Principal: "service:dashd"}
	if !auth.Authorize(s, c, "chats:update", "w", nil) {
		t.Fatal("default grant missing")
	}
	_, err := objstore.Replace(context.Background(), s.Obj(), schema.OwnerScope(schema.OwnerRoutd), "", objstore.Claim{Intent: "test"}, func(context.Context, *objstore.Replacer) error {
		if auth.Authorize(s, c, "chats:update", "w", nil) {
			t.Error("held scope authorized")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func authDelegateForTest(s *store.Store, granter string, rows []core.ACLRow) error {
	mutations := make([]auth.Mutation, len(rows))
	for i, row := range rows {
		mutations[i] = auth.Mutation{Row: row}
	}
	_, err := auth.CheckGrant(s, auth.Caller{Principal: granter}, auth.Ask{}, mutations...)
	return err
}
