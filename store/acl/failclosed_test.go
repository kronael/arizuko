package acl

import (
	"testing"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
)

// BUGS A4: every ACL list read must return an ERROR when it cannot read, not an
// empty slice. Empty and broken used to be the same value, so a management
// surface answered 200 with `[]` for a policy it could not read at all, and a
// caller had no way to tell "this principal holds nothing" from "the read
// failed" — an operator acting on the first when the second is true re-grants
// what is already denied.
func TestACLLists_FailClosedOnStoreError(t *testing.T) {
	s, raw := storetest.OpenRaw(t)
	rows := []core.ACLRow{
		{Principal: "google:alice", Action: "admin", Scope: "atlas", Effect: "allow"},
		{Principal: "*", Action: "mcp:send", Scope: "atlas/**", Effect: "allow"},
	}
	for _, r := range rows {
		if err := AddACLRow(s, r, ""); err != nil {
			t.Fatal(err)
		}
	}
	readers := map[string]func() ([]core.ACLRow, error){
		"ACLRowsFor":      func() ([]core.ACLRow, error) { return ACLRowsFor(s, []string{"google:alice"}) },
		"ListACL":         func() ([]core.ACLRow, error) { return ListACL(s, "") },
		"ACLWildcardRows": func() ([]core.ACLRow, error) { return ACLWildcardRows(s) },
	}
	for name, read := range readers {
		got, err := read()
		if err != nil {
			t.Fatalf("precondition: %s: %v", name, err)
		}
		if len(got) == 0 {
			t.Fatalf("precondition: %s empty", name)
		}
	}

	storetest.DropEntity(t, raw, schema.ACL)

	for name, read := range readers {
		got, err := read()
		if err == nil {
			t.Errorf("%s on an unreadable store returned no error — an unreadable policy must not read as an empty one", name)
		}
		if len(got) != 0 {
			t.Errorf("%s on an unreadable store = %+v, want no rows alongside the error", name, got)
		}
	}
}
