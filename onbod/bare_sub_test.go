package main

import (
	"slices"
	"testing"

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
	w, err := invites.RedemptionWrite(old, at, "acme/", "cli")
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
