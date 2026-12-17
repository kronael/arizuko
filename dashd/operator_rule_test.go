package main

import (
	"net/http/httptest"
	"testing"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/tests/testutils"
)

// A `**`-scoped dashd gate is the instance-operator test: a `*` grant, a
// subtree grant and a global allow beside a global deny each fail it, and a
// global admin passes. callerScope and requireAdmin(…, "**") agree.
func TestOperatorRule_AtEveryDashdSite(t *testing.T) {
	cases := []struct {
		name string
		rows []core.ACLRow
		want bool
	}{
		{"global operator", []core.ACLRow{{Principal: "u", Action: "admin", Scope: "**", Effect: "allow"}}, true},
		{"star grant", []core.ACLRow{{Principal: "u", Action: "admin", Scope: "*", Effect: "allow"}}, false},
		{"subtree grant", []core.ACLRow{{Principal: "u", Action: "admin", Scope: "a/**", Effect: "allow"}}, false},
		{"global allow, narrower deny", []core.ACLRow{
			{Principal: "u", Action: "admin", Scope: "**", Effect: "allow"},
			{Principal: "u", Action: "admin", Scope: "a/**", Effect: "deny"}}, true},
		{"global allow, global deny", []core.ACLRow{
			{Principal: "u", Action: "admin", Scope: "**", Effect: "allow"},
			{Principal: "u", Action: "admin", Scope: "**", Effect: "deny"}}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			inst := testutils.NewRoutdInstance(t)
			for _, r := range c.rows {
				if err := acl.AddACLRow(inst.Store, r, ""); err != nil {
					t.Fatal(err)
				}
			}
			d := &dash{routd: inst.Store.Obj(), routdURL: stubRoutd(t, inst.Store.Obj())}

			r := httptest.NewRequest("POST", "/", nil)
			r.Host = "example.com"
			r.Header.Set("X-User-Sub", "u")
			if _, got := d.callerScope(r); got != c.want {
				t.Errorf("callerScope operator = %v, want %v", got, c.want)
			}
			w := httptest.NewRecorder()
			if _, got := d.requireAdmin(w, r, "**"); got != c.want {
				t.Errorf("requireAdmin(**) = %v, want %v", got, c.want)
			}
		})
	}
}
