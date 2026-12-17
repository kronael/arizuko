package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/kronael/arizuko/auth"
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

// POST /dash/groups/**/grants by an admin whose row is scoped `*` or `*/**`
// (both match the string `**`) must not write a deny or a grant at `**`; the
// operator can. Without the instance-scope rule the deny demotes every operator.
func TestGrantFormAtInstanceScopeNeedsOperator(t *testing.T) {
	srv, inst, _ := newRWDashServer(t)
	s := inst.Store
	for _, p := range []struct{ who, scope string }{{"star@x", "*"}, {"glob@x", "*/**"}} {
		if err := acl.AddACLRow(s, core.ACLRow{
			Principal: p.who, Action: "admin", Scope: p.scope, Effect: "allow", GrantOption: true,
		}, ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := acl.PutMembership(s, "op@x", "role:operator", "test"); err != nil {
		t.Fatal(err)
	}
	post := func(who string) int {
		form := url.Values{
			"principal": {"role:operator"}, "action": {"admin"},
			"effect": {"deny"}, "scope": {"**"},
		}
		req, _ := http.NewRequest("POST", srv.URL+"/dash/groups/**/grants", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-User-Sub", who)
		resp, err := noFollow().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	for _, who := range []string{"star@x", "glob@x"} {
		if code := post(who); code != http.StatusForbidden {
			t.Errorf("%s wrote a ** deny: status %d, want 403", who, code)
		}
	}
	if !auth.IsOperatorSub(s, "op@x") {
		t.Fatal("the operator was demoted")
	}
}
