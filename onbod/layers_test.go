package main

import (
	"errors"
	"slices"
	"testing"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/folders"
	"github.com/kronael/arizuko/store/groups"
)

func TestWorldPolicyRows(t *testing.T) {
	db := testDB(t)
	if _, err := writeWorld(db, groupsCfg(t), "world", "alice", "user:alice", ""); err != nil {
		t.Fatal(err)
	}
	rows, err := acl.ListACL(db, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("world grants = %+v", rows)
	}
	for _, want := range []core.ACLRow{
		{Principal: "user:alice", Action: "admin", Scope: "world/**", Effect: acl.EffectAllow},
		{Principal: "folder:world", Action: "mcp:*", Scope: "world/**", Effect: acl.EffectAllow},
	} {
		if !slices.ContainsFunc(rows, func(row core.ACLRow) bool {
			return row.Principal == want.Principal && row.Action == want.Action && row.Scope == want.Scope && row.Effect == want.Effect && !row.GrantOption
		}) {
			t.Errorf("missing world grant %+v: %+v", want, rows)
		}
	}
	parents, err := acl.Ancestors(db, "folder:world")
	if err != nil || !slices.Contains(parents, acl.RoleWorld) || !slices.Contains(parents, acl.RoleMember) {
		t.Fatalf("world roles = %v, %v", parents, err)
	}
	if err := acl.AddMembership(db, "user:operator", folders.RoleOperator, "test"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(userFolders(db, "user:operator"), "**") {
		t.Fatal("operator scope missing")
	}
}

func TestWorldWriteRejectsMovedScope(t *testing.T) {
	db := testDB(t)
	if err := acl.AddMembership(db, "user:op", folders.RoleOperator, "test"); err != nil {
		t.Fatal(err)
	}
	version, err := checkIssuer(db, "user:op", acl.WorldGrantRows("user:bob", "world"))
	if err != nil {
		t.Fatal(err)
	}
	if err := acl.PutACLRow(db, core.ACLRow{Principal: "user:other", Action: "admin", Scope: "other", Effect: "allow"}); err != nil {
		t.Fatal(err)
	}
	if _, err := writeWorld(db, groupsCfg(t), "world", "bob", "user:bob", version); !errors.Is(err, objstore.ErrScopeMoved) {
		t.Fatalf("write with stale version: %v", err)
	}
	if _, ok := groups.GroupByFolder(db, "world"); ok {
		t.Fatal("world written with stale proof")
	}
}
