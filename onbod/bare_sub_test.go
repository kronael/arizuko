package main

import (
	"slices"
	"testing"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/invites"
)

// An older onbod wrote a world owner's rows, profile and invite redemption
// under the JWT subject `user:<sub>`. The upgrade renames them to the bare sub
// the rest of the stack reads, and a second run changes nothing.
func TestMigrateBareSubsRenamesWhatOldOnbodWrote(t *testing.T) {
	db := testDB(t)
	ctx := t.Context()
	const old, bare = "user:github:ann", "github:ann"

	for _, row := range acl.WorldGrantRows(old, "ann") {
		if row.Principal == old {
			if err := acl.PutACLRow(db, row); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := acl.CreateUserProfile(db, old, "ann", "Ann"); err != nil {
		t.Fatal(err)
	}
	at := invites.RedemptionStamp("2026-12-01T00:00:00.000000000Z", "00000000")
	w, err := invites.RedemptionWrite(old, at, "acme/", "cli", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.WriteEntities(ctx, nil, w); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		if err := migrateBareSubs(ctx, db, db); err != nil {
			t.Fatal(err)
		}
		if rows, _ := acl.ListACL(db, old); len(rows) != 0 {
			t.Errorf("rows still under %s: %+v", old, rows)
		}
		if got := userFolders(db, bare); !slices.Contains(got, "ann/**") {
			t.Errorf("userFolders(%s) = %v, want ann/**", bare, got)
		}
		if name, ok, _ := acl.Username(db, bare); !ok || name != "ann" {
			t.Errorf("profile of %s = %q, %v", bare, name, ok)
		}
		if _, ok, _ := acl.Username(db, old); ok {
			t.Errorf("profile still under %s", old)
		}
		if r, ok := latestRedemption(db, bare); !ok || r.TargetGlob != "acme/" {
			t.Errorf("redemption of %s = %+v, %v", bare, r, ok)
		}
		if _, ok := latestRedemption(db, old); ok {
			t.Errorf("redemption still under %s", old)
		}
	}
}

// Only the rows old onbod wrote are renamed. A `user:` row another writer
// made is a live principal for routd's REST, which authorizes with the
// prefixed subject, and stays.
func TestMigrateBareSubsLeavesOtherWritersRows(t *testing.T) {
	db := testDB(t)
	for _, r := range []core.ACLRow{
		{Principal: "user:cli", Action: "*", Scope: "**", Effect: "allow", GrantOption: true, GrantedBy: "op"},
		{Principal: "user:alice", Action: "admin", Scope: "x/**", Effect: "deny", GrantedBy: "op"},
	} {
		if err := acl.PutACLRow(db, r); err != nil {
			t.Fatal(err)
		}
	}
	if err := migrateBareSubs(t.Context(), db, db); err != nil {
		t.Fatal(err)
	}
	for _, who := range []string{"user:cli", "user:alice"} {
		if rows, _ := acl.ListACL(db, who); len(rows) != 1 {
			t.Errorf("%s rows after the rename = %+v, want the one other writers made", who, rows)
		}
	}
	for _, who := range []string{"cli", "alice"} {
		if rows, _ := acl.ListACL(db, who); len(rows) != 0 {
			t.Errorf("%s gained rows: %+v", who, rows)
		}
	}
}

// A restore that brings back a prefixed onbod row after the first start is
// renamed at the next one, for both writers: a world owner's row and an
// invitee's. Dropping either name from the rename's writer list leaves a row.
func TestMigrateBareSubsHealsLaterRestore(t *testing.T) {
	db := testDB(t)
	if err := migrateBareSubs(t.Context(), db, db); err != nil {
		t.Fatal(err)
	}
	invitee := acl.InviteGrantRow("acme/")
	invitee.Principal = "user:github:inv"
	for _, row := range []core.ACLRow{acl.WorldGrantRows("user:github:late", "late")[0], invitee} {
		if err := acl.PutACLRow(db, row); err != nil {
			t.Fatal(err)
		}
	}
	if err := migrateBareSubs(t.Context(), db, db); err != nil {
		t.Fatal(err)
	}
	for _, sub := range []string{"github:late", "github:inv"} {
		if rows, _ := acl.ListACL(db, sub); len(rows) != 1 {
			t.Errorf("%s rows after the second start = %+v, want the renamed one", sub, rows)
		}
		if rows, _ := acl.ListACL(db, "user:"+sub); len(rows) != 0 {
			t.Errorf("user:%s kept rows: %+v", sub, rows)
		}
	}
}

// A bare twin keeps its fields and gains a grant option the prefixed row held;
// a bare profile wins over its prefixed twin.
func TestMigrateBareSubsMergesTwins(t *testing.T) {
	db := testDB(t)
	old, bare := acl.WorldGrantRows("user:github:dee", "dee")[0], acl.WorldGrantRows("github:dee", "dee")[0]
	old.GrantOption = true
	for _, r := range []core.ACLRow{old, bare} {
		if err := acl.PutACLRow(db, r); err != nil {
			t.Fatal(err)
		}
	}
	if err := acl.CreateUserProfile(db, "user:github:dee", "oldname", "Old"); err != nil {
		t.Fatal(err)
	}
	if err := acl.CreateUserProfile(db, "github:dee", "dee", "Dee"); err != nil {
		t.Fatal(err)
	}
	if err := migrateBareSubs(t.Context(), db, db); err != nil {
		t.Fatal(err)
	}
	rows, _ := acl.ListACL(db, "github:dee")
	if len(rows) != 1 || !rows[0].GrantOption {
		t.Errorf("merged row = %+v, want one row holding the grant option", rows)
	}
	if rows, _ := acl.ListACL(db, "user:github:dee"); len(rows) != 0 {
		t.Errorf("prefixed row survived: %+v", rows)
	}
	if name, ok, _ := acl.Username(db, "github:dee"); !ok || name != "dee" {
		t.Errorf("bare profile = %q, %v; want it to win", name, ok)
	}
	if _, ok, _ := acl.Username(db, "user:github:dee"); ok {
		t.Error("prefixed profile survived")
	}
}
