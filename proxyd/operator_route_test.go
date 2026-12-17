package main

import (
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"testing"
	"time"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/ingress"
	"github.com/kronael/arizuko/tests/testutils"
)

// A route with `auth: operator` admits exactly the instance operators:
// an admin allow scoped `**` with no admin deny. A `*` grant, a subtree grant,
// a global deny and a plain user are refused before the backend.
func TestOperatorRouteModeAdmitsOnlyOperators(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer up.Close()
	u, _ := url.Parse(up.URL)

	st := testutils.NewRoutdStore(t)
	rows := []core.ACLRow{
		{Principal: "op", Action: "admin", Scope: "**", Effect: "allow"},
		{Principal: "star", Action: "admin", Scope: "*", Effect: "allow"},
		{Principal: "sub", Action: "admin", Scope: "a/**", Effect: "allow"},
		{Principal: "denied", Action: "admin", Scope: "**", Effect: "allow"},
		{Principal: "denied", Action: "admin", Scope: "**", Effect: "deny"},
		{Principal: "narrow", Action: "admin", Scope: "**", Effect: "allow"},
		{Principal: "narrow", Action: "admin", Scope: "a/**", Effect: "deny"},
		{Principal: "plain", Action: "interact", Scope: "a", Effect: "allow"},
	}
	for _, r := range rows {
		if err := acl.PutACLRow(st, r); err != nil {
			t.Fatal(err)
		}
	}
	k, ks := es256KeySet(t)
	s := &server{
		cfg:     config{authSecret: "testsecret", authdURL: "http://authd"},
		ks:      ks,
		stRoutd: st,
		files:   httputil.NewSingleHostReverseProxy(u),
		rr: newRoutesResource(nil, []ingress.ProxydRoute{
			{Path: "/ops/", Backend: up.URL, Auth: "operator"},
		}),
	}
	for sub, want := range map[string]int{
		"op": 200, "narrow": 200, "star": 403, "sub": 403, "denied": 403, "plain": 403,
	} {
		tok, err := k.Sign(auth.TokenClaims{Sub: "user:" + sub, Typ: "user"}, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("GET", "/ops/x", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		s.route(w, req)
		if w.Code != want {
			t.Errorf("%s: status = %d, want %d", sub, w.Code, want)
		}
	}
}
