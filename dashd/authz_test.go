package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/tests/testutils"
)

// requireUser returns sub when X-User-Sub is set; 401 when missing.
func TestRequireUser(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("X-User-Sub", "alice@x")
	w := httptest.NewRecorder()
	sub, ok := requireUser(w, r)
	if !ok || sub != "alice@x" {
		t.Errorf("sub=%q ok=%v, want alice@x/true", sub, ok)
	}

	r2 := httptest.NewRequest("GET", "/", nil)
	w2 := httptest.NewRecorder()
	if _, ok := requireUser(w2, r2); ok {
		t.Error("missing X-User-Sub should fail")
	}
	if w2.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", w2.Code)
	}
}

// requireSameOrigin: missing Origin passes; matching Origin passes;
// cross-origin is rejected.
func TestRequireSameOrigin(t *testing.T) {
	r := httptest.NewRequest("POST", "/", nil)
	r.Host = "example.com"
	w := httptest.NewRecorder()
	if !requireSameOrigin(w, r) {
		t.Error("missing Origin should pass")
	}

	r2 := httptest.NewRequest("POST", "/", nil)
	r2.Host = "example.com"
	r2.Header.Set("Origin", "https://example.com")
	w2 := httptest.NewRecorder()
	if !requireSameOrigin(w2, r2) {
		t.Error("matching Origin should pass")
	}

	r3 := httptest.NewRequest("POST", "/", nil)
	r3.Host = "example.com"
	r3.Header.Set("Origin", "https://attacker.com")
	w3 := httptest.NewRecorder()
	if requireSameOrigin(w3, r3) {
		t.Error("cross-origin should be rejected")
	}
	if w3.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", w3.Code)
	}

	r4 := httptest.NewRequest("POST", "/", nil)
	r4.Host = "dashd:8080"
	r4.Header.Set("X-Forwarded-Host", "example.com")
	r4.Header.Set("Origin", "https://example.com")
	if !requireSameOrigin(httptest.NewRecorder(), r4) {
		t.Error("a browser write through proxyd should pass")
	}
	r4.Header.Set("Origin", "https://attacker.com")
	if requireSameOrigin(httptest.NewRecorder(), r4) {
		t.Error("cross-origin through proxyd should be rejected")
	}
}

// requireAdmin: caller with admin on scope is admitted;
// caller without admin is denied.
func TestRequireAdmin_Admitted(t *testing.T) {
	inst := testutils.NewRoutdInstance(t)
	if err := acl.AddACLRow(inst.Store, core.ACLRow{
		Principal: "alice@x", Action: "admin", Scope: "mygroup", Effect: "allow",
	}, ""); err != nil {
		t.Fatal(err)
	}
	d := &dash{routd: inst.Store.Obj(), routdURL: stubRoutd(t, inst.Store.Obj())}

	r := httptest.NewRequest("POST", "/dash/groups/mygroup/delete", nil)
	r.Host = "example.com"
	r.Header.Set("X-User-Sub", "alice@x")
	w := httptest.NewRecorder()
	sub, ok := d.requireAdmin(w, r, "mygroup")
	if !ok {
		t.Fatalf("requireAdmin denied, want admitted; status=%d", w.Code)
	}
	if sub != "alice@x" {
		t.Errorf("sub = %q, want alice@x", sub)
	}
}

func TestRequireAdmin_Denied(t *testing.T) {
	inst := testutils.NewRoutdInstance(t)
	// stranger has no admin grant
	d := &dash{routd: inst.Store.Obj(), routdURL: stubRoutd(t, inst.Store.Obj())}

	r := httptest.NewRequest("POST", "/dash/groups/mygroup/delete", nil)
	r.Host = "example.com"
	r.Header.Set("X-User-Sub", "stranger@x")
	w := httptest.NewRecorder()
	if _, ok := d.requireAdmin(w, r, "mygroup"); ok {
		t.Error("requireAdmin should deny without grant")
	}
	if w.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", w.Code)
	}
}

// Operator with ** grant is admitted for any scope.
func TestRequireAdmin_OperatorGrant(t *testing.T) {
	inst := testutils.NewRoutdInstance(t)
	if err := acl.AddACLRow(inst.Store, core.ACLRow{
		Principal: "op@x", Action: "admin", Scope: "**", Effect: "allow",
	}, ""); err != nil {
		t.Fatal(err)
	}
	d := &dash{routd: inst.Store.Obj(), routdURL: stubRoutd(t, inst.Store.Obj())}

	r := httptest.NewRequest("POST", "/", nil)
	r.Host = "example.com"
	r.Header.Set("X-User-Sub", "op@x")
	w := httptest.NewRecorder()
	if _, ok := d.requireAdmin(w, r, "any/nested/folder"); !ok {
		t.Errorf("operator should be admitted for any scope, got %d", w.Code)
	}
}

// X-User-Groups header (JSON array) folds extra principals in.
func TestRequireAdmin_GroupHeader(t *testing.T) {
	inst := testutils.NewRoutdInstance(t)
	// Grant is on "ops" principal; user's groups claim includes "ops".
	if err := acl.AddACLRow(inst.Store, core.ACLRow{
		Principal: "ops", Action: "admin", Scope: "grp", Effect: "allow",
	}, ""); err != nil {
		t.Fatal(err)
	}
	d := &dash{routd: inst.Store.Obj(), routdURL: stubRoutd(t, inst.Store.Obj())}

	r := httptest.NewRequest("POST", "/", nil)
	r.Host = "example.com"
	r.Header.Set("X-User-Sub", "user@x")
	r.Header.Set("X-User-Groups", `["ops","other"]`)
	w := httptest.NewRecorder()
	if _, ok := d.requireAdmin(w, r, "grp"); ok {
		t.Error("scope header must not supply a principal")
	}
}

// X-User-Sub missing → 401 before any ACL check.
func TestRequireAdmin_NoSub(t *testing.T) {
	d := &dash{}
	r := httptest.NewRequest("POST", "/", nil)
	w := httptest.NewRecorder()
	if _, ok := d.requireAdmin(w, r, "scope"); ok {
		t.Error("should deny with missing X-User-Sub")
	}
	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", w.Code)
	}
}

// Cross-origin POST is rejected by requireSameOrigin inside requireAdmin.
func TestRequireAdmin_CrossOriginRejected(t *testing.T) {
	inst := testutils.NewRoutdInstance(t)
	if err := acl.AddACLRow(inst.Store, core.ACLRow{
		Principal: "alice@x", Action: "admin", Scope: "**", Effect: "allow",
	}, ""); err != nil {
		t.Fatal(err)
	}
	d := &dash{routd: inst.Store.Obj(), routdURL: stubRoutd(t, inst.Store.Obj())}

	r := httptest.NewRequest("POST", "/", nil)
	r.Host = "dash.example.com"
	r.Header.Set("X-User-Sub", "alice@x")
	r.Header.Set("Origin", "https://evil.example.com")
	w := httptest.NewRecorder()
	if _, ok := d.requireAdmin(w, r, "**"); ok {
		t.Error("cross-origin request should be rejected by requireSameOrigin")
	}
	if w.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", w.Code)
	}
}

// BUGS L659: the operator verdict is the evaluator's, not the `**` in the signed
// scope listing. A deny the evaluator honours must hold even when the header,
// stamped at sign time, still lists `**`.
func TestRequireOperator_DenyBeatsStampedProjection(t *testing.T) {
	d, db := splitAdminDash(t, "op@x")
	r := adminReq("GET", "/dash/invites", "", "op@x")
	r.Header.Set("X-User-Groups", `["**"]`)
	if _, operator := d.callerScope(r); !operator {
		t.Fatal("control: an operator holding admin on ** must be admitted")
	}
	seedGrant(t, db, core.ACLRow{Principal: "op@x", Action: "admin", Scope: "**", Effect: "deny"})
	if _, operator := d.callerScope(r); operator {
		t.Fatal("a deny on admin/** must beat the `**` in X-User-Groups")
	}
	w := httptest.NewRecorder()
	if d.requireOperator(w, r) {
		t.Fatal("requireOperator admitted a caller the evaluator denies")
	}
}
