package acl

import (
	"strings"
	"testing"

	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
)

// An old row moves whatever it says: a deny behind a row the writers refuse
// today still reaches its person. A pattern over every person has no bare form,
// because `**` would also mean every agent, so it stays and matches nobody.
func TestMigrateBareSubsMovesRowsAsStored(t *testing.T) {
	s := storetest.OpenMem(t)
	for _, coordinate := range [][]string{
		{"user:google:a", "hold:send", "a", "", "", "allow"},
		{"user:google:b", "admin", "a", "", "", "deny"},
		{"user:**", "interact", "a", "", "", "allow"},
	} {
		if err := s.WriteEntities(t.Context(), nil, objstore.Write{Op: objstore.Put, Entity: schema.ACL,
			Key:   objstore.Key{Partition: schema.OwnerRoutd, Sort: strings.Join(coordinate, schema.KeySep)},
			Attrs: map[string]string{attrACLGrantOption: "0"}}); err != nil {
			t.Fatal(err)
		}
	}
	self, err := MembershipPut("user:google:a", "google:a", "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.WriteEntities(t.Context(), nil, self); err != nil {
		t.Fatal(err)
	}
	if err := MigrateBareSubs(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	for principal, want := range map[string]int{"google:a": 1, "google:b": 1, "user:google:b": 0, "**": 0, "user:**": 1} {
		if rows := mustACL(ListACL(s, principal)); len(rows) != want {
			t.Errorf("%s holds %d rows, want %d", principal, len(rows), want)
		}
	}
	if edges, err := ParentEdges(s, "google:a"); err != nil || len(edges) != 0 {
		t.Errorf("the rename made google:a its own parent: %+v, %v", edges, err)
	}
}
