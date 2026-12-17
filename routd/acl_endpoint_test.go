package routd

// REST-face tests for the acl resource (resreg/README.md): POST /v1/acl (add) and body-DELETE
// /v1/acl (remove) now ride the SAME shared aclHandler the agent's
// add_acl/remove_acl MCP tools use, via resreg.RegisterREST + the injected
// restCaller/aclRESTGate. The *Endpoint tests below are the operator/root
// parity cases (empty JWT folder = root, owns everything); the *Containment tests
// are the security tightening — a folder-scoped caller is now bound to its own
// authority, closing the pre-fold hole where the REST face gated on the acl:write
// bearer scope ALONE and never bound the body scope. GET /v1/acl is list_acl's
// REST twin and is operator-only.

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store/acl"
)

// aclReq is the /v1/acl POST(add)/DELETE(remove) body after the fold: the shared
// handler reads the flat MCP arg names (principal/scope[/action/effect]). Replaces
// the retired aclWriteBody — granted_by is no longer a client arg (the handler
// stamps provenance server-side from the caller's folder).
type aclReq struct {
	Principal string `json:"principal"`
	Scope     string `json:"scope"`
	Action    string `json:"action,omitempty"`
	Effect    string `json:"effect,omitempty"`
}

// TestACLAddEndpoint: POST /v1/acl (acl:write, root) writes a row into routd's OWN
// routd.db; ListACL/UserScopes read it back — proving the write lands where the
// scope snapshot looks.
func TestACLAddEndpoint(t *testing.T) {
	db, h := authSrv(t, fakeVerifier{sub: "service:dashd", scope: []string{"acl:write"}})
	if err := addMembership(db, "service:dashd", "role:operator", "test"); err != nil {
		t.Fatal(err)
	}

	rec := doJSON(t, h, "POST", "/v1/acl", "", aclReq{
		Principal: "github:7", Scope: "main/eng"})
	if rec.Code != 200 {
		t.Fatalf("POST /v1/acl = %d want 200 body=%s", rec.Code, rec.Body.String())
	}

	rows, err := acl.ListACL(db.Store, "github:7")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Scope != "main/eng" || rows[0].Action != "admin" || rows[0].Effect != "allow" {
		t.Fatalf("ListACL after POST = %+v", rows)
	}
	if got, err := db.UserScopes("github:7"); err != nil || len(got) != 1 || got[0] != "main/eng" {
		t.Errorf("UserScopes = %v, want [main/eng]", got)
	}
}

func TestOperatorDeniedScopes(t *testing.T) {
	db, _ := authSrv(t, fakeVerifier{})
	if err := acl.AddMembership(db.Store, "op", "role:operator", "test"); err != nil {
		t.Fatal(err)
	}
	if !db.IsOperator("op") {
		t.Fatal("operator membership must grant admin")
	}
	if err := acl.AddACLRow(db.Store, core.ACLRow{Principal: "op", Action: "admin", Scope: "**", Effect: "deny"}, ""); err != nil {
		t.Fatal(err)
	}
	if db.IsOperator("op") {
		t.Error("admin deny must remove operator verdict")
	}
	scopes, err := db.UserScopes("op")
	if err != nil || len(scopes) != 0 {
		t.Fatalf("UserScopes = %v, %v; want empty", scopes, err)
	}
}

// TestACLAddOperatorEndpoint: scope "**" maps to role:operator membership (the
// same semantic the CLI uses), reachable via the closure walk.
func TestACLAddOperatorEndpoint(t *testing.T) {
	db, h := authSrv(t, fakeVerifier{sub: "service:dashd", scope: []string{"acl:write"}})
	if err := addMembership(db, "service:dashd", "role:operator", "test"); err != nil {
		t.Fatal(err)
	}

	if rec := doJSON(t, h, "POST", "/v1/acl", "", aclReq{
		Principal: "github:9", Scope: "**"}); rec.Code != 200 {
		t.Fatalf("operator POST = %d body=%s", rec.Code, rec.Body.String())
	}
	st := db.Store
	found := false
	ancs9, err := acl.Ancestors(st, "github:9")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range ancs9 {
		if a == "role:operator" {
			found = true
		}
	}
	if !found {
		t.Fatalf("github:9 not a member of role:operator after POST **")
	}
}

// TestACLRemoveEndpoint: DELETE /v1/acl (root) removes a previously-written row.
func TestACLRemoveEndpoint(t *testing.T) {
	db, h := authSrv(t, fakeVerifier{sub: "service:dashd", scope: []string{"acl:write"}})
	if err := addMembership(db, "service:dashd", "role:operator", "test"); err != nil {
		t.Fatal(err)
	}

	if err := addACLRow(db, core.ACLRow{
		Principal: "u1", Action: "admin", Scope: "main", Effect: "allow", GrantedBy: "seed"}); err != nil {
		t.Fatal(err)
	}
	if err := addMembership(db, "u1", "role:operator", "seed"); err != nil {
		t.Fatal(err)
	}

	if rec := doJSON(t, h, "DELETE", "/v1/acl", "", aclReq{
		Principal: "u1", Scope: "main"}); rec.Code != 200 {
		t.Fatalf("DELETE row = %d body=%s", rec.Code, rec.Body.String())
	}
	if rows, err := acl.ListACL(db.Store, "u1"); err != nil || len(rows) != 0 {
		t.Fatalf("acl rows after DELETE = %d, want 0", len(rows))
	}

	if rec := doJSON(t, h, "DELETE", "/v1/acl", "", aclReq{
		Principal: "u1", Scope: "**"}); rec.Code != 200 {
		t.Fatalf("DELETE operator = %d body=%s", rec.Code, rec.Body.String())
	}
	ancsU1, err := acl.Ancestors(db.Store, "u1")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range ancsU1 {
		if a == "role:operator" {
			t.Fatal("u1 still member of role:operator after DELETE **")
		}
	}
}

// TestACLEndpointRequiresScope: a token without acl:write is denied (403).
func TestACLEndpointRequiresScope(t *testing.T) {
	_, h := authSrv(t, fakeVerifier{sub: "user:nobody", scope: []string{"chats:read"}})
	if rec := doJSON(t, h, "POST", "/v1/acl", "", aclReq{
		Principal: "x", Scope: "y"}); rec.Code != 403 {
		t.Fatalf("POST /v1/acl without scope = %d want 403", rec.Code)
	}
}

// TestACLEndpointMissingFields: principal+scope are required (400).
func TestACLEndpointMissingFields(t *testing.T) {
	_, h := authSrv(t, fakeVerifier{sub: "service:dashd", scope: []string{"acl:write"}})
	if rec := doJSON(t, h, "POST", "/v1/acl", "", aclReq{Principal: "x"}); rec.Code != 400 {
		t.Fatalf("POST without scope = %d want 400", rec.Code)
	}
}

// TestACLRESTContainmentDenied is the security fix (resreg/README.md). The folded REST
// Gate binds the body `scope` to the caller's subtree (ownsFolder), so a
// folder-scoped caller may grant only WITHIN its own authority. A caller at
// "world/a" grants inside its subtree (allowed, row written) but is DENIED an
// out-of-subtree scope AND "**" — closing the pre-fold hole where the REST face
// gated on acl:write ALONE. FAILS (the out-of-subtree POST returns 200 + writes a
// row) if aclRESTGate's ownsFolder is dropped — the REST twin of
// TestACLMCP_ContainmentDenied.
//
// 5/33-paths-roles changed the ALLOWED arm: containment is the caller's SUBTREE, not its world.
// Pre-5/33 a tier-1 caller at world/a could grant on its sibling world/b; now it
// cannot, so the allowed arm targets world/a/team.
func TestACLRESTContainmentDenied(t *testing.T) {
	db, h := authSrv(t, fakeVerifier{sub: "user:wa", scope: []string{"acl:write"}, folder: "world/a"})

	// The caller holds the row it grants (BUGS L658: delegation is subset-of-held).
	if err := addACLRow(db, core.ACLRow{Principal: "user:wa", Action: "mcp:fetch_history",
		Scope: "world/a/**", Effect: "allow", GrantOption: true, GrantedBy: "seed"}); err != nil {
		t.Fatal(err)
	}
	// Own subtree: allowed, row written.
	if rec := doJSON(t, h, "POST", "/v1/acl", "", aclReq{
		Principal: "google:x", Scope: "world/a/team", Action: "mcp:fetch_history"}); rec.Code != 200 {
		t.Fatalf("own-subtree POST = %d want 200 body=%s", rec.Code, rec.Body.String())
	}
	if aclRowCount(t, db, "world/a/team") != 1 {
		t.Fatalf("own-subtree POST did not write a row (world/a/team rows=%d)",
			aclRowCount(t, db, "world/a/team"))
	}
	// Sibling world: DENIED (403), nothing written — proves the hole is closed.
	if rec := doJSON(t, h, "POST", "/v1/acl", "", aclReq{
		Principal: "google:x", Scope: "world/b", Action: "mcp:fetch_history"}); rec.Code != 403 {
		t.Fatalf("sibling-world POST = %d want 403 body=%s", rec.Code, rec.Body.String())
	}
	if aclRowCount(t, db, "world/b") != 0 {
		t.Fatal("denied sibling-world POST still wrote a row")
	}
	// Cross-world: DENIED (403), nothing written.
	if rec := doJSON(t, h, "POST", "/v1/acl", "", aclReq{
		Principal: "google:x", Scope: "other/x", Action: "mcp:fetch_history"}); rec.Code != 403 {
		t.Fatalf("cross-world POST = %d want 403 body=%s", rec.Code, rec.Body.String())
	}
	if aclRowCount(t, db, "other/x") != 0 {
		t.Fatal("denied cross-world POST still wrote a row")
	}
	// "**" operator role: DENIED (a folder-scoped caller does not own **).
	if rec := doJSON(t, h, "POST", "/v1/acl", "", aclReq{
		Principal: "google:x", Scope: "**"}); rec.Code != 403 {
		t.Fatalf("** POST by non-root = %d want 403 body=%s", rec.Code, rec.Body.String())
	}
	if operatorMembershipExists(t, db, "google:x") {
		t.Fatal("denied ** POST still wrote an operator membership edge")
	}
}

// TestACLRESTOperatorRootOnly: scope "**" is granted by root (the empty JWT folder,
// which owns everything) — a role:operator membership edge, not an acl row — and
// revoked the same way. Mirrors the MCP "**" overload over REST; the non-root denial
// is covered by TestACLRESTContainmentDenied.
func TestACLRESTOperatorRootOnly(t *testing.T) {
	db, h := authSrv(t, fakeVerifier{sub: "service:dashd", scope: []string{"acl:write"}, folder: ""})
	if err := addMembership(db, "service:dashd", "role:operator", "test"); err != nil {
		t.Fatal(err)
	}

	if rec := doJSON(t, h, "POST", "/v1/acl", "", aclReq{
		Principal: "google:op", Scope: "**"}); rec.Code != 200 {
		t.Fatalf("root ** POST = %d want 200 body=%s", rec.Code, rec.Body.String())
	}
	if !operatorMembershipExists(t, db, "google:op") {
		t.Fatal("root ** POST did not write an operator membership edge")
	}
	rows, err := acl.ListACL(db.Store, "google:op")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("root ** POST wrote acl rows for google:op: %+v", rows)
	}
	if rec := doJSON(t, h, "DELETE", "/v1/acl", "", aclReq{
		Principal: "google:op", Scope: "**"}); rec.Code != 200 {
		t.Fatalf("root ** DELETE = %d want 200 body=%s", rec.Code, rec.Body.String())
	}
	if operatorMembershipExists(t, db, "google:op") {
		t.Fatal("root ** DELETE did not drop the membership edge")
	}
}

// TestACLRESTDeleteContainmentDenied: DELETE mirrors POST — a folder-scoped caller
// is denied an out-of-subtree revoke, so the pre-seeded cross-world row survives.
func TestACLRESTDeleteContainmentDenied(t *testing.T) {
	db, h := authSrv(t, fakeVerifier{sub: "user:wa", scope: []string{"acl:write"}, folder: "world/a"})
	if err := addACLRow(db, core.ACLRow{
		Principal: "google:x", Action: "admin", Scope: "other/x", Effect: "allow", GrantedBy: "seed"}); err != nil {
		t.Fatal(err)
	}
	if rec := doJSON(t, h, "DELETE", "/v1/acl", "", aclReq{
		Principal: "google:x", Scope: "other/x"}); rec.Code != 403 {
		t.Fatalf("cross-world DELETE = %d want 403 body=%s", rec.Code, rec.Body.String())
	}
	if aclRowCount(t, db, "other/x") != 1 {
		t.Fatal("denied cross-world DELETE still dropped the row")
	}
}

func TestACLRootTokenNeedsGrant(t *testing.T) {
	db, h := authSrv(t, fakeVerifier{sub: "service:writer", scope: []string{"acl:write"}})
	request := aclReq{Principal: "google:target", Scope: "**"}
	if rec := doJSON(t, h, "POST", "/v1/acl", "", request); rec.Code != 403 {
		t.Fatalf("ungranted root: %d %s", rec.Code, rec.Body.String())
	}
	if err := addMembership(db, "service:writer", "role:operator", "test"); err != nil {
		t.Fatal(err)
	}
	if rec := doJSON(t, h, "POST", "/v1/acl", "", request); rec.Code != 200 {
		t.Fatalf("granted root: %d %s", rec.Code, rec.Body.String())
	}
}

// TestACLListEndpointIsOperatorOnly: GET /v1/acl?folder= is list_acl's REST
// twin and the read of dashd's grants page. A root service:dashd token holding
// acl:read and a root operator read the folder's rows; a folder-scoped caller
// and a dashd token without acl:read are refused (BUGS L964).
func TestACLListEndpointIsOperatorOnly(t *testing.T) {
	db := memDB(t)
	if err := acl.PutACLRow(db.Store, core.ACLRow{Principal: "bob@x", Action: "mcp:send", Scope: "team", Effect: "allow"}); err != nil {
		t.Fatal(err)
	}
	if err := addMembership(db, "op@x", "role:operator", "test"); err != nil {
		t.Fatal(err)
	}
	list := func(v Verifier) *httptest.ResponseRecorder {
		h := NewServer(db, nil, &recChannel{}, v, 0, "").Handler()
		return doJSON(t, h, "GET", "/v1/acl?folder=team", "", nil)
	}
	for _, v := range []fakeVerifier{
		{sub: "service:dashd", scope: []string{"acl:read"}},
		{sub: "op@x"},
	} {
		rec := list(v)
		if rec.Code != 200 {
			t.Fatalf("GET /v1/acl as %s = %d want 200 body=%s", v.sub, rec.Code, rec.Body.String())
		}
		var out struct {
			ACL []core.ACLRow `json:"acl"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.ACL) != 1 || out.ACL[0].Principal != "bob@x" {
			t.Fatalf("GET /v1/acl as %s = %+v, %v; want bob@x's row", v.sub, out.ACL, err)
		}
	}
	for _, v := range []fakeVerifier{
		{sub: "service:dashd", scope: []string{"routes:read"}},
		{sub: "service:dashd", scope: []string{"acl:read"}, folder: "team"},
		{sub: "user:bob", scope: []string{"acl:read", "acl:write"}, folder: "team"},
	} {
		if rec := list(v); rec.Code != 403 {
			t.Fatalf("GET /v1/acl as %+v = %d want 403", v, rec.Code)
		}
	}
}

// IsOperator is the one instance-operator test: a `*` or subtree admin grant and
// a global grant beside a global deny are not operators, and the agent-turn gate
// (AuthorizeTurn admin on `**`) agrees; on a turn only the route's rows count.
func TestIsOperatorIsExactGlobalAdmin(t *testing.T) {
	db, _ := authSrv(t, fakeVerifier{})
	row := func(p, scope, effect string) {
		t.Helper()
		if err := acl.AddACLRow(db.Store, core.ACLRow{Principal: p, Action: "admin", Scope: scope, Effect: effect}, ""); err != nil {
			t.Fatal(err)
		}
	}
	row("op", "**", "allow")
	row("star", "*", "allow")
	row("sub", "a/**", "allow")
	row("denied", "**", "allow")
	row("denied", "**", "deny")
	row("narrow", "**", "allow")
	row("narrow", "a/**", "deny")
	for sub, want := range map[string]bool{"op": true, "star": false, "sub": false, "denied": false, "narrow": true} {
		if got := db.IsOperator(sub); got != want {
			t.Errorf("IsOperator(%s) = %v, want %v", sub, got, want)
		}
		if got := db.AuthorizeTurn(sub, "", "**", "admin", nil); got != want {
			t.Errorf("AuthorizeTurn(%s, admin on **) = %v, want %v", sub, got, want)
		}
	}
	if db.AuthorizeTurn("op", "atlas", "**", "admin", nil) {
		t.Error("a sender's operator row must not make a folder's turn an operator turn")
	}
}
