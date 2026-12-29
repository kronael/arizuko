package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store/routes"
)

func auditActor(t *testing.T, d *dash, action string) string {
	t.Helper()
	rows := auditRowsFor(t, d.routd, action)
	if len(rows) == 0 {
		return ""
	}
	return rows[0].ActorSub
}

func auditRowsFor(t *testing.T, h objstore.Store, action string) []audit.Row {
	t.Helper()
	rows, err := audit.Query(t.Context(), h, audit.Filter{Limit: audit.MaxLimit})
	if err != nil {
		t.Fatalf("read the audit trail: %v", err)
	}
	var out []audit.Row
	for _, r := range rows {
		if r.Action == action {
			out = append(out, r)
		}
	}
	return out
}

func TestGrantAdd_Audited(t *testing.T) {
	d, routd := splitAdminDash(t, "alice@x")
	mux := newMux(d)
	form := url.Values{
		"principal": {"bob@x"}, "action": {"mcp:send"}, "effect": {"allow"}, "scope": {"team"},
	}.Encode()
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, adminReq("POST", "/dash/groups/team/grants", form, "alice@x"))
	if w.Code != http.StatusSeeOther {
		t.Fatalf("POST grants = %d body=%q", w.Code, w.Body.String())
	}
	if n := countGrants(t, routd, "bob@x", "mcp:send"); n != 1 {
		t.Fatalf("grant add = %d rows, want 1", n)
	}
	if got := auditActor(t, d, "acl.add"); got != "alice@x" {
		t.Errorf("acl.add actor_sub = %q, want alice@x", got)
	}
	form = url.Values{"principal": {"bob@x"}, "action": {"mcp:send"}, "scope": {"team"}, "effect": {"allow"}}.Encode()
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, adminReq("POST", "/dash/groups/team/grants/revoke", form, "alice@x"))
	if w.Code != http.StatusSeeOther {
		t.Fatalf("POST grants/revoke = %d body=%q", w.Code, w.Body.String())
	}
	if n := countGrants(t, routd, "bob@x", "mcp:send"); n != 0 {
		t.Fatalf("grant revoke = %d rows, want 0", n)
	}
	if got := auditActor(t, d, "acl.remove"); got != "alice@x" {
		t.Errorf("acl.remove actor_sub = %q, want alice@x", got)
	}
}

func TestGrantRevoke_Audited(t *testing.T) {
	d, routd := splitAdminDash(t, "alice@x")
	seedGrant(t, routd, core.ACLRow{
		Principal: "bob@x", Action: "mcp:send", Scope: "team", Effect: "allow",
	})
	mux := newMux(d)
	form := url.Values{"principal": {"bob@x"}, "action": {"mcp:send"}, "scope": {"team"}, "effect": {"allow"}}.Encode()
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, adminReq("POST", "/dash/groups/team/grants/revoke", form, "alice@x"))
	if w.Code != http.StatusSeeOther {
		t.Fatalf("POST grants/revoke = %d body=%q", w.Code, w.Body.String())
	}
	if n := countGrants(t, routd, "bob@x", "mcp:send"); n != 0 {
		t.Fatalf("grant not revoked (%d rows)", n)
	}
	if got := auditActor(t, d, "acl.remove"); got != "alice@x" {
		t.Errorf("acl.remove actor_sub = %q, want alice@x", got)
	}
}

func TestRouteCreate_Audited(t *testing.T) {
	d, _ := splitAdminDash(t, "alice@x")
	mux := newMux(d)
	form := url.Values{"seq": {"5"}, "match": {"room=42"}, "target": {"team"}}.Encode()
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, adminReq("POST", "/dash/routes/", form, "alice@x"))
	if w.Code != http.StatusSeeOther {
		t.Fatalf("POST routes = %d body=%q", w.Code, w.Body.String())
	}
	if got := auditActor(t, d, "route.create"); got != "alice@x" {
		t.Errorf("route.create actor_sub = %q, want alice@x", got)
	}
}

// The cockpit MINTS NOTHING (BUGS V2, dashd/README.md).
// A mint form here was a
// second writer over route_tokens beside routd's resource, with its own label
// validation — the shape that drifts. Issuance is routd's
// POST /v1/route_tokens/{chat,hook}, the agent's issue_* tools, and
// `arizuko token`. Guard both halves: no route, and no form to post to.
func TestRouteTokenMint_NotInCockpit(t *testing.T) {
	d, _ := splitAdminDash(t, "alice@x")
	mux := newMux(d)

	form := url.Values{"kind": {"chat"}}.Encode()
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, adminReq("POST", "/dash/tokens/team/", form, "alice@x"))
	if w.Code == http.StatusOK {
		t.Fatalf("POST /dash/tokens/{folder}/ returned 200 — the mint route is back")
	}
	n, err := routes.CountRouteTokens(t.Context(), d.routdStore())
	if err != nil {
		t.Fatalf("count the route tokens: %v", err)
	}
	if n != 0 {
		t.Fatalf("route_tokens = %d rows, want 0 — the cockpit minted a token", n)
	}

	w = httptest.NewRecorder()
	mux.ServeHTTP(w, adminReq("GET", "/dash/tokens/team/", "", "alice@x"))
	if w.Code != http.StatusOK {
		t.Fatalf("GET tokens = %d body=%q", w.Code, w.Body.String())
	}
	if body := w.Body.String(); strings.Contains(body, `action="/dash/tokens/team/"`) {
		t.Error("tokens page still renders a mint form posting to itself")
	}
}

func TestRouteTokenRevoke_Audited(t *testing.T) {
	d, routd := splitAdminDash(t, "alice@x")
	seedRouteToken(t, routd, routes.RouteToken{
		JID: "web:team", OwnerFolder: "team", TargetFolder: "team",
	})
	mux := newMux(d)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, adminReq("POST", "/dash/tokens/team/"+url.PathEscape("web:team")+"/revoke", "", "alice@x"))
	if w.Code != http.StatusSeeOther {
		t.Fatalf("POST revoke = %d body=%q", w.Code, w.Body.String())
	}
	if got := auditActor(t, d, "route_token.revoke"); got != "alice@x" {
		t.Errorf("route_token.revoke actor_sub = %q, want alice@x", got)
	}
}

// Route update and delete record the operator, like every other mutation here;
// a handler that emits its own row as the daemon ("rest:dashd") fails these.
func TestRouteDelete_Audited(t *testing.T) {
	d, routd := splitAdminDash(t, "alice@x")
	id := seedRoute(t, routd, core.Route{Seq: 1, Match: "m=1", Target: "team"})
	mux := newMux(d)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, adminReq("POST", "/dash/routes/"+strconv.FormatInt(id, 10)+"/delete", "", "alice@x"))
	if w.Code != http.StatusSeeOther {
		t.Fatalf("POST route delete = %d body=%q", w.Code, w.Body.String())
	}
	if n := len(auditRowsFor(t, routd, "route.delete")); n != 1 {
		t.Errorf("route.delete audit rows = %d, want 1", n)
	}
	if got := auditActor(t, d, "route.delete"); got != "alice@x" {
		t.Errorf("route.delete actor_sub = %q, want alice@x", got)
	}
}

func TestRouteUpdate_Audited(t *testing.T) {
	d, routd := splitAdminDash(t, "alice@x")
	id := seedRoute(t, routd, core.Route{Seq: 1, Match: "m=1", Target: "team"})
	form := url.Values{"seq": {"7"}, "match": {"m=updated"}, "target": {"team"}}.Encode()
	w := httptest.NewRecorder()
	newMux(d).ServeHTTP(w, adminReq("PATCH", "/dash/routes/"+strconv.FormatInt(id, 10), form, "alice@x"))
	if w.Code != http.StatusNoContent {
		t.Fatalf("PATCH route = %d body=%q", w.Code, w.Body.String())
	}
	if got := auditActor(t, d, "route.update"); got != "alice@x" {
		t.Errorf("route.update actor_sub = %q, want alice@x", got)
	}
}

func TestTaskMutations_Audited(t *testing.T) {
	d, routd := splitAdminDash(t, "alice@x")
	mux := newMux(d)
	form := url.Values{
		"owner": {"team"}, "chat_jid": {"web:team"}, "prompt": {"p"}, "cron": {"0 9 * * *"},
	}.Encode()
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, adminReq("POST", "/dash/tasks/", form, "alice@x"))
	if w.Code != http.StatusSeeOther {
		t.Fatalf("POST tasks = %d body=%q", w.Code, w.Body.String())
	}
	created := auditRowsFor(t, routd, "task.create")
	if len(created) != 1 || created[0].Actor != "user:alice@x" || created[0].ActorSub != "alice@x" {
		t.Fatalf("task.create audit = %+v, want one row by user:alice@x", created)
	}
	task := w.Header().Get("Location")
	for _, action := range []string{"pause", "resume", "cancel"} {
		w = httptest.NewRecorder()
		mux.ServeHTTP(w, adminReq("POST", task+"/"+action, "", "alice@x"))
		if w.Code != http.StatusSeeOther {
			t.Fatalf("POST %s = %d body=%q", action, w.Code, w.Body.String())
		}
	}
	updated := auditRowsFor(t, routd, "task.update")
	if len(updated) != 3 {
		t.Fatalf("task.update audit rows = %d, want 3", len(updated))
	}
	for _, row := range updated {
		if row.Actor != "user:alice@x" || row.ActorSub != "alice@x" {
			t.Errorf("task.update audit = %+v, want actor user:alice@x", row)
		}
	}
}
