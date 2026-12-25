package routd

// Parity tests for the resreg/README.md routes migration: the agent's
// add_route/set_routes/list_routes/delete_route now ride resreg's MCP mechanism
// through the ServeMCP postBuild seam instead of four hand-rolled ipc bodies. Each
// test drives the REAL unix socket end-to-end (not the handler directly) so the
// seam + the injected contain seam (auth.Authorize on the arg/id-resolved target) +
// the handler's two security invariants + the Visible predicate are all exercised.
//
// Routing is security-critical (a route's TARGET folder decides which group a
// chat's turns fire in), so two invariants MUST hold and two tests fail if they're
// dropped:
//
//   - TARGET CONTAINMENT. TestRoutesMCP_SetRoutesCrossFolderDenied (the
//     routeTargetWithin per-route check) and TestRoutesMCP_AddCrossFolderDenied /
//     TestRoutesMCP_DeleteCrossFolderDenied (auth.Authorize on the arg target / the
//     id-resolved target) fail if the containment is removed — a folder would
//     write/delete a route pointing at another folder.
//   - SELF-DEFAULT GUARD. TestRoutesMCP_SetRoutesSelfDefaultGuard and
//     TestRoutesMCP_DeleteSelfDefaultRefused fail if the guard is removed — a folder
//     would orphan its own seq-0 default route.
//
// 5/33-paths-roles: no route tool is in the role:member floor, so every test delegates the ones
// it drives with grantMCPTools (scope <folder>/**, which covers the folder and its
// descendants — the cross-folder arms target a sibling/parent OUTSIDE that scope).

import (
	"strings"
	"testing"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/routes"
)

func TestRoutesMCPGitHubIngressDenied(t *testing.T) {
	db := memDB(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "alice"})
	grantMCPTools(t, db, "alice", routeToolNames...)
	sock := serveRoutesMCP(t, db, "alice", "folder:alice")
	_, failure := callToolOverSock(t, sock, "add_route", map[string]any{"route": `{"seq":0,"match":"platform=github","target":"alice"}`})
	if failure == "" || routeCount(t, db) != 0 {
		t.Fatalf("failure=%q routes=%v", failure, mustRoutes(t, db))
	}
}

func TestRoutesMCPGitHubOperator(t *testing.T) {
	db := memDB(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "alice"})
	sock := serveRoutesMCPElevated(t, db, "alice")
	for _, route := range []string{`{"seq":1,"match":"platform=github","target":"alice"}`, `{"seq":2,"match":"chat_jid=*:owner/repo","target":"alice"}`, `{"seq":3,"match":"verb=mention","target":"alice"}`} {
		_, failure := callToolOverSock(t, sock, "add_route", map[string]any{"route": route})
		if failure != "" {
			t.Fatalf("%s: %s", route, failure)
		}
	}
}

func TestRoutesMCPGitHubReplacementDenied(t *testing.T) {
	db := memDB(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "alice"})
	id, err := routes.PutRouteRow(db.Store, core.Route{Seq: 1, Match: "chat_jid=github:owner/repo", Target: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	grantMCPTools(t, db, "alice", routeToolNames...)
	sock := serveRoutesMCP(t, db, "alice", "folder:alice")
	for _, routes := range []string{`[]`, `[{"seq":1,"match":"chat_jid=github:owner/repo","target":"alice"}]`, `[{"seq":2,"match":"platform=git*","target":"alice"}]`} {
		_, failure := callToolOverSock(t, sock, "set_routes", map[string]any{"routes": routes})
		if failure == "" {
			t.Fatal("set allowed")
		}
		if got := mustRoutes(t, db); len(got) != 1 || got[0].ID != id {
			t.Fatalf("routes=%v", got)
		}
	}
	_, failure := callToolOverSock(t, sock, "delete_route", map[string]any{"id": float64(id)})
	if failure == "" {
		t.Fatal("delete allowed")
	}
	if got := mustRoutes(t, db); len(got) != 1 || got[0].ID != id {
		t.Fatalf("routes=%v", got)
	}
}

func TestRoutesMCPReplacementIgnoresOtherFolderGitHub(t *testing.T) {
	db := memDB(t)
	for _, folder := range []string{"alice", "bob"} {
		_ = groups.PutGroupRow(db.Store, core.Group{Folder: folder})
	}
	id, err := routes.PutRouteRow(db.Store, core.Route{Seq: 1, Match: "platform=github", Target: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	grantMCPTools(t, db, "alice", routeToolNames...)
	sock := serveRoutesMCP(t, db, "alice", "folder:alice")
	_, failure := callToolOverSock(t, sock, "set_routes", map[string]any{"routes": `[{"seq":2,"match":"chat_jid=slack:c1","target":"alice"}]`})
	if failure != "" {
		t.Fatal(failure)
	}
	if _, err := db.GetRoute(id); err != nil {
		t.Fatal(err)
	}
}

// routeToolNames is the four routing tools — the set every routes test delegates.
var routeToolNames = []string{"add_route", "set_routes", "list_routes", "delete_route"}

// serveRoutesMCP stands up the agent socket for folder + the routes resreg seam,
// and returns the socket path. Authz reads the folder's acl rows.
func serveRoutesMCP(t *testing.T, db *DB, folder, callerSub string) string {
	t.Helper()
	srv := NewServer(db, nil, nil, nil, 0, "")
	pb := srv.routesPostBuild(folder, callerSub, srv.turnAuthorize(turnMCP{folder: folder}),
		srv.turnVisible(turnMCP{folder: folder}))
	return serveAgentSocket(t, srv, folder, callerSub, false, pb)
}

// serveRoutesMCPElevated stands up the agent socket as an operator /root turn
// would: an allow-all row-ACL (turnAuthorize(true)), an all-visible view and a ROOT
// effective identity — the exact wiring ServeTurnMCP hands the postBuild for an
// elevated turn.
func serveRoutesMCPElevated(t *testing.T, db *DB, folder string) string {
	t.Helper()
	srv := NewServer(db, nil, nil, nil, 0, "")
	callerSub := "folder:" + folder
	pb := srv.routesPostBuild(folder, callerSub, srv.turnAuthorize(turnMCP{folder: folder, elevated: true}),
		srv.turnVisible(turnMCP{folder: folder, elevated: true}))
	return serveAgentSocket(t, srv, folder, callerSub, true, pb)
}

// findRouteID returns the id of the (first) route with the given target, failing
// the test if none exists.
func findRouteID(t *testing.T, db *DB, target string) int64 {
	t.Helper()
	rows, err := routes.RouteTable(db.Store)
	if err != nil {
		t.Fatalf("Routes: %v", err)
	}
	for _, r := range rows {
		if r.Target == target {
			return r.ID
		}
	}
	t.Fatalf("no route with target %q found", target)
	return 0
}

// TestRoutesMCP_AddListDeleteOwn: happy path for a delegated folder — add appends a
// rule, list returns it, delete removes it by id.
func TestRoutesMCP_AddListDeleteOwn(t *testing.T) {
	db := memDB(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "hq"})
	grantMCPTools(t, db, "hq", routeToolNames...)
	sock := serveRoutesMCP(t, db, "hq", "folder:hq")

	res, e := callToolOverSock(t, sock, "add_route", map[string]any{
		"route": `{"seq":1,"match":"chat_jid=slack:c1","target":"hq"}`,
	})
	if e != "" {
		t.Fatalf("add_route errored: %s", e)
	}
	rid, ok := res["id"].(float64)
	if !ok || int64(rid) == 0 {
		t.Fatalf("add_route returned no id: %v", res)
	}
	if got, _ := routes.RouteTable(db.Store); len(got) != 1 || got[0].Target != "hq" {
		t.Fatalf("route not persisted: %+v", got)
	}

	out, e := callToolOverSock(t, sock, "list_routes", nil)
	if e != "" {
		t.Fatalf("list_routes errored: %s", e)
	}
	if routes, _ := out["routes"].([]any); len(routes) != 1 {
		t.Fatalf("list_routes = %v, want 1 route", out["routes"])
	}

	if _, e := callToolOverSock(t, sock, "delete_route", map[string]any{"id": rid}); e != "" {
		t.Fatalf("delete_route errored: %s", e)
	}
	if got, _ := routes.RouteTable(db.Store); len(got) != 0 {
		t.Fatalf("route still present after delete: %+v", got)
	}
}

// TestRoutesMCP_SetRoutesBulkReplace: set_routes overwrites the folder's routes
// wholesale; the reply carries the new count and the table holds exactly the new
// set (all targeting the own folder).
func TestRoutesMCP_SetRoutesBulkReplace(t *testing.T) {
	db := memDB(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "hq"})
	doSetRoutes(t, db, []core.Route{
		{Seq: 0, Match: "room=old", Target: "hq"},
		{Seq: 1, Match: "chat_jid=slack:c1", Target: "hq"},
	})
	grantMCPTools(t, db, "hq", routeToolNames...)
	sock := serveRoutesMCP(t, db, "hq", "folder:hq")

	res, e := callToolOverSock(t, sock, "set_routes", map[string]any{
		"routes": `[{"seq":0,"match":"chat_jid=slack:new","target":"hq"},{"seq":2,"match":"chat_jid=slack:c2","target":"hq"}]`,
	})
	if e != "" {
		t.Fatalf("set_routes errored: %s", e)
	}
	if res["count"].(float64) != 2 {
		t.Fatalf("count = %v, want 2", res["count"])
	}
	rows, _ := routes.RouteTable(db.Store)
	if len(rows) != 2 {
		t.Fatalf("routes after set = %d, want 2: %+v", len(rows), rows)
	}
	for _, r := range rows {
		if r.Target != "hq" {
			t.Fatalf("unexpected target after set: %+v", r)
		}
	}
}

// TestRoutesMCP_SetRoutesCrossFolderDenied: THE per-route containment guard. A route
// in a set_routes batch that targets ANOTHER folder is rejected by
// routeTargetWithin, and NOTHING is written (the pre-seeded table is intact). Fails
// if the per-route containment loop is removed — a cross-folder route would land.
func TestRoutesMCP_SetRoutesCrossFolderDenied(t *testing.T) {
	db := memDB(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "hq"})
	doSetRoutes(t, db, []core.Route{{Seq: 0, Match: "room=hq", Target: "hq"}})
	grantMCPTools(t, db, "hq", routeToolNames...)
	sock := serveRoutesMCP(t, db, "hq", "folder:hq")

	if _, e := callToolOverSock(t, sock, "set_routes", map[string]any{
		"routes": `[{"seq":0,"match":"room=hq","target":"hq"},{"seq":1,"match":"chat_jid=slack:c1","target":"other"}]`,
	}); e == "" {
		t.Fatal("set_routes with a cross-folder target must be denied")
	}
	rows, _ := routes.RouteTable(db.Store)
	for _, r := range rows {
		if r.Target == "other" {
			t.Fatalf("denied set_routes still wrote a cross-folder route: %+v", r)
		}
	}
	if len(rows) != 1 || rows[0].Target != "hq" || rows[0].Match != "room=hq" {
		t.Fatalf("denied set_routes mutated the table: %+v", rows)
	}
}

// TestRoutesMCP_AddCrossFolderDenied: THE containment guard on add. A caller
// delegated the route tools over world/a/** may route to a descendant, but NOT to a
// sibling or its parent — auth.Authorize on the arg-carried target. Nothing writes
// on denial. Fails if the handler's contain seam is dropped.
func TestRoutesMCP_AddCrossFolderDenied(t *testing.T) {
	db := memDB(t)
	for _, f := range []string{"world", "world/a", "world/a/x", "world/b"} {
		_ = groups.PutGroupRow(db.Store, core.Group{Folder: f})
	}
	grantMCPTools(t, db, "world/a", routeToolNames...)
	sock := serveRoutesMCP(t, db, "world/a", "folder:world/a")

	// descendant target: allowed.
	if _, e := callToolOverSock(t, sock, "add_route", map[string]any{
		"route": `{"seq":1,"match":"chat_jid=slack:c1","target":"world/a/x"}`,
	}); e != "" {
		t.Fatalf("add_route to a descendant should be allowed: %s", e)
	}
	_ = findRouteID(t, db, "world/a/x") // must be written

	// sibling target: denied.
	if _, e := callToolOverSock(t, sock, "add_route", map[string]any{
		"route": `{"seq":2,"match":"chat_jid=slack:c1","target":"world/b"}`,
	}); e == "" {
		t.Fatal("add_route to a sibling folder must be denied")
	}
	// parent target: denied.
	if _, e := callToolOverSock(t, sock, "add_route", map[string]any{
		"route": `{"seq":3,"match":"chat_jid=slack:c1","target":"world"}`,
	}); e == "" {
		t.Fatal("add_route to the parent folder must be denied")
	}
	rows, _ := routes.RouteTable(db.Store)
	for _, r := range rows {
		if r.Target == "world/b" || r.Target == "world" {
			t.Fatalf("denied add_route still wrote a cross-folder route: %+v", r)
		}
	}
}

// TestRoutesMCP_RootElevationAddsCrossFolder is the elevated counterpart to
// TestRoutesMCP_AddCrossFolderDenied: a subtree-scoped folder cannot add_route to a
// sibling over the plain agent socket, but an operator /root turn from that SAME
// folder can — elevation swaps in the allow-all authorize. Regression guard for the
// class of bug d452d6ef fixed.
func TestRoutesMCP_RootElevationAddsCrossFolder(t *testing.T) {
	db := memDB(t)
	for _, f := range []string{"world", "world/a", "world/b"} {
		_ = groups.PutGroupRow(db.Store, core.Group{Folder: f})
	}
	sock := serveRoutesMCPElevated(t, db, "world/a")

	if _, e := callToolOverSock(t, sock, "add_route", map[string]any{
		"route": `{"seq":1,"match":"chat_jid=slack:c1","target":"world/b"}`,
	}); e != "" {
		t.Fatalf("/root add_route to a sibling folder should be allowed: %s", e)
	}
	_ = findRouteID(t, db, "world/b") // must be written
}

// TestRoutesMCP_DeleteCrossFolderDenied: THE containment guard on delete — the
// id-resolution case. delete_route resolves the route's TARGET from the id
// (s.db.GetRoute) before contain rules on it, so a world/a/**-scoped caller may
// delete a route pointing at a descendant but NOT one pointing at a sibling. Fails
// if the handler's contain on the resolved target is dropped (the sibling's route
// would be deleted).
func TestRoutesMCP_DeleteCrossFolderDenied(t *testing.T) {
	db := memDB(t)
	for _, f := range []string{"world", "world/a", "world/a/x", "world/b"} {
		_ = groups.PutGroupRow(db.Store, core.Group{Folder: f})
	}
	doSetRoutes(t, db, []core.Route{
		{Seq: 1, Match: "chat_jid=slack:c1", Target: "world/a/x"},
		{Seq: 1, Match: "chat_jid=slack:c2", Target: "world/b"},
	})
	ridDesc := findRouteID(t, db, "world/a/x")
	ridSib := findRouteID(t, db, "world/b")
	grantMCPTools(t, db, "world/a", routeToolNames...)
	sock := serveRoutesMCP(t, db, "world/a", "folder:world/a")

	// sibling's route: id resolves to target world/b → denied, still present.
	if _, e := callToolOverSock(t, sock, "delete_route", map[string]any{"id": float64(ridSib)}); e == "" {
		t.Fatal("delete of a sibling folder's route must be denied")
	}
	if _, err := db.GetRoute(ridSib); err != nil {
		t.Fatal("denied cross-folder delete still removed the sibling route")
	}
	// descendant's route: allowed.
	if _, e := callToolOverSock(t, sock, "delete_route", map[string]any{"id": float64(ridDesc)}); e != "" {
		t.Fatalf("delete of a descendant route should be allowed: %s", e)
	}
	if _, err := db.GetRoute(ridDesc); err == nil {
		t.Fatal("descendant route not deleted")
	}
}

// TestRoutesMCP_SetRoutesSelfDefaultGuard: THE self-default guard on set. A
// replacement that drops the folder's seq-0 default route is refused (the default
// stays); one that keeps a seq-0 self-default is allowed. Fails if the guard is
// removed (the first set would wipe the default).
func TestRoutesMCP_SetRoutesSelfDefaultGuard(t *testing.T) {
	db := memDB(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "hq"})
	doSetRoutes(t, db, []core.Route{{Seq: 0, Match: "room=hq", Target: "hq"}})
	grantMCPTools(t, db, "hq", routeToolNames...)
	sock := serveRoutesMCP(t, db, "hq", "folder:hq")

	// Replacement WITHOUT a seq-0 self-default → refused; the default stays.
	if _, e := callToolOverSock(t, sock, "set_routes", map[string]any{
		"routes": `[{"seq":5,"match":"chat_jid=slack:c1","target":"hq"}]`,
	}); e == "" {
		t.Fatal("set_routes that drops the seq-0 default must be refused")
	}
	rows, _ := routes.RouteTable(db.Store)
	if len(rows) != 1 || rows[0].Seq != 0 || rows[0].Match != "room=hq" {
		t.Fatalf("refused set_routes still mutated the default route: %+v", rows)
	}

	// Replacement that KEEPS a seq-0 self-default → allowed.
	if _, e := callToolOverSock(t, sock, "set_routes", map[string]any{
		"routes": `[{"seq":0,"match":"chat_jid=slack:new","target":"hq"},{"seq":5,"match":"chat_jid=slack:c1","target":"hq"}]`,
	}); e != "" {
		t.Fatalf("set_routes keeping the default should be allowed: %s", e)
	}
	if rows, _ := routes.RouteTable(db.Store); len(rows) != 2 {
		t.Fatalf("routes after keep-default set = %d, want 2", len(rows))
	}
}

// A folder sets the mode of its own default route, a platform-wide one included:
// a mention row over an observe row answers mentions only. A row that takes more
// than the folder's held rows give it is refused.
func TestRoutesMCP_FolderSetsItsDefaultMode(t *testing.T) {
	db := memDB(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "hq"})
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "ops"})
	doSetRoutes(t, db, []core.Route{
		{Seq: 0, Match: "platform=slack", Target: "hq"},
		{Seq: 3, Match: "platform=discord", Target: "ops"},
	})
	grantMCPTools(t, db, "hq", routeToolNames...)
	sock := serveRoutesMCP(t, db, "hq", "folder:hq")
	set := func(routes string) string {
		t.Helper()
		_, e := callToolOverSock(t, sock, "set_routes", map[string]any{"routes": routes})
		return e
	}

	if e := set(`[{"seq":0,"match":"platform=slack","target":"hq?observe"}]`); e != "" {
		t.Fatalf("observe default refused: %s", e)
	}
	if e := set(`[{"seq":0,"match":"platform=slack","target":"ops?observe"}]`); e == "" {
		t.Fatal("a target outside the folder was accepted")
	}
	if e := set(`[{"seq":0,"match":"platform=slack verb=mention","target":"hq"},{"seq":1,"match":"platform=slack","target":"hq?observe"}]`); e != "" {
		t.Fatalf("mention-only default refused: %s", e)
	}
	for name, routes := range map[string]string{
		"a wider match":           `[{"seq":0,"match":"platform=slack verb=mention","target":"hq"},{"seq":1,"match":"platform=*","target":"hq"}]`,
		"another folder's chats":  `[{"seq":0,"match":"platform=slack verb=mention","target":"hq"},{"seq":1,"match":"platform=discord","target":"hq"}]`,
		"an earlier, wider row":   `[{"seq":0,"match":"platform=slack","target":"hq"}]`,
		"no seq-0 row for itself": `[{"seq":1,"match":"platform=slack","target":"hq?observe"}]`,
	} {
		if e := set(routes); e == "" {
			t.Errorf("%s was accepted", name)
		}
	}
	doSetRoutes(t, db, []core.Route{
		{Seq: 0, Match: "platform=slack", Target: "hq?observe"},
		{Seq: 3, Match: "platform=discord", Target: "ops"},
	})
	if e := set(`[{"seq":0,"match":"platform=slack verb=mention","target":"hq"},{"seq":1,"match":"platform=slack","target":"hq?observe"}]`); e != "" {
		t.Fatalf("mention-only over an observed default refused: %s", e)
	}
	table, err := routes.RouteTable(db.Store)
	if err != nil || len(table) != 3 {
		t.Fatalf("table=%+v err=%v, want the mention row, the observe row and ops", table, err)
	}
}

// TestRoutesMCP_DeleteSelfDefaultRefused: the delete side of the self-default guard
// — a folder can't delete its own seq-0 default route.
func TestRoutesMCP_DeleteSelfDefaultRefused(t *testing.T) {
	db := memDB(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "hq"})
	doSetRoutes(t, db, []core.Route{{Seq: 0, Match: "room=hq", Target: "hq"}})
	rid := findRouteID(t, db, "hq")
	grantMCPTools(t, db, "hq", routeToolNames...)
	sock := serveRoutesMCP(t, db, "hq", "folder:hq")

	if _, e := callToolOverSock(t, sock, "delete_route", map[string]any{"id": float64(rid)}); e == "" {
		t.Fatal("delete of the own seq-0 default route must be refused")
	}
	if _, err := db.GetRoute(rid); err != nil {
		t.Fatal("refused delete still removed the default route")
	}
}

// TestRoutesMCP_GateDenies: a tool that is VISIBLE (an allow row grants it) but
// overridden by a DENY row is rejected at call time by the contain seam
// (auth.Authorize is deny-wins), before the mutation runs.
func TestRoutesMCP_GateDenies(t *testing.T) {
	db := memDB(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "hq"})
	grantMCPTools(t, db, "hq", "add_route")
	// A deny row on the same (tool, scope) wins over the allow — visible, uncallable.
	if err := addACLRow(db, core.ACLRow{
		Principal: "folder:hq", Action: "mcp:add_route", Scope: "hq/**", Effect: "deny",
	}); err != nil {
		t.Fatalf("AddACLRow: %v", err)
	}
	sock := serveRoutesMCP(t, db, "hq", "folder:hq")

	if !listToolNames(t, sock)["add_route"] {
		t.Fatal("add_route should be visible (an allow row grants it)")
	}
	if _, e := callToolOverSock(t, sock, "add_route", map[string]any{
		"route": `{"seq":1,"match":"chat_jid=slack:c1","target":"hq"}`,
	}); e == "" {
		t.Fatal("add_route should be denied by the deny row")
	}
	if rows, _ := routes.RouteTable(db.Store); len(rows) != 0 {
		t.Fatalf("denied add_route still wrote a route: %+v", rows)
	}
}

// TestRoutesMCP_Visibility: the Visible predicate (auth.EffectiveActions) preserves
// tools/list gating — a delegated folder sees the four tools; an ungranted folder
// sees none (no route tool is in the role:member floor).
func TestRoutesMCP_Visibility(t *testing.T) {
	db := memDB(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "hq"})
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "world/a/b"})
	grantMCPTools(t, db, "hq", routeToolNames...)

	granted := listToolNames(t, serveRoutesMCP(t, db, "hq", "folder:hq"))
	for _, name := range routeToolNames {
		if !granted[name] {
			t.Fatalf("%s not visible to a folder granted it", name)
		}
	}
	ungranted := listToolNames(t, serveRoutesMCP(t, db, "world/a/b", "folder:world/a/b"))
	for _, name := range routeToolNames {
		if ungranted[name] {
			t.Fatalf("%s visible to a folder that isn't granted it", name)
		}
	}
}

// TestRoutesMCP_AuditRowLands: an agent mutation writes one audit_log row in
// routd.db via resreg's tx-bound EmitInTx (was emitSys). The action is routes:add,
// resource routes, surface mcp.
func TestRoutesMCP_AuditRowLands(t *testing.T) {
	db := memDB(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "hq"})
	grantMCPTools(t, db, "hq", routeToolNames...)
	sock := serveRoutesMCP(t, db, "hq", "folder:hq")

	if _, e := callToolOverSock(t, sock, "add_route", map[string]any{
		"route": `{"seq":1,"match":"chat_jid=slack:c1","target":"hq"}`,
	}); e != "" {
		t.Fatalf("add_route errored: %s", e)
	}
	n := 0
	for _, r := range auditRowsFor(t, db, "routes:add") {
		if r.Outcome == "ok" && r.Folder == "hq" && r.Surface == "mcp" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("the audit trail holds %d routes:add rows, want 1", n)
	}
}

// TestIsSelfDefault + TestRouteTargetWithin: unit tests for the two containment
// helpers, moved here from ipc when the route tools migrated to resreg (their only
// callers moved with them).
//
// A route target is a BARE folder path. ROUTING.md gives targets no prefix
// vocabulary and no writer emits one, so `folder:`/`daemon:`/`builtin:` are not
// folders — the prefixed cases below pin that they are within nothing and are
// nobody's self-default, rather than being silently stripped back into a folder
// (BUGS L28). Deleting the strip and re-running these is what proves the arms
// were dead: nothing else in the tree changed shape.
func TestIsSelfDefault(t *testing.T) {
	cases := []struct {
		seq    int
		target string
		owner  string
		want   bool
	}{
		{0, "world/a", "world/a", true},
		{0, "folder:world/a", "world/a", false},
		{1, "world/a", "world/a", false},
		{0, "world/a/child", "world/a", false},
		{0, "world/b", "world/a", false},
	}
	for _, c := range cases {
		got := isSelfDefault(core.Route{Seq: c.seq, Target: c.target}, c.owner)
		if got != c.want {
			t.Errorf("isSelfDefault({Seq:%d,Target:%q},%q) = %v, want %v",
				c.seq, c.target, c.owner, got, c.want)
		}
	}
}

func TestRouteTargetWithin(t *testing.T) {
	cases := []struct {
		target, owner string
		want          bool
	}{
		{"world/a", "world/a", true},
		{"world/a/child", "world/a", true},
		{"world/a/deep/nested", "world/a", true},
		{"folder:world/a", "world/a", false},
		{"folder:world/a/child", "world/a", false},
		{"folder:world/b", "world/a", false},
		{"world/b", "world/a", false},
		{"world/ab", "world/a", false}, // must not prefix-match world/a in world/ab
		{"daemon:routd", "world/a", false},
		{"builtin:stop", "world/a", false},
	}
	for _, c := range cases {
		if got := routeTargetWithin(c.target, c.owner); got != c.want {
			t.Errorf("routeTargetWithin(%q, %q) = %v, want %v", c.target, c.owner, got, c.want)
		}
	}
}

// routeTargetOwned is the REST twin of routeTargetWithin and carried the same
// dead `folder:` strip (BUGS L28). Empty jwtFolder is root and owns every
// target; a scoped folder owns itself and its descendants, and a prefixed
// target is not a folder it can own.
func TestRouteTargetOwned(t *testing.T) {
	cases := []struct {
		jwtFolder, target string
		want              bool
	}{
		{"", "world/a", true}, // root / service token owns everything
		{"", "daemon:routd", true},
		{"world/a", "world/a", true},
		{"world/a", "world/a/child", true},
		{"world/a", "world/b", false},
		{"world/a", "world/ab", false},
		{"world/a", "folder:world/a", false},
		{"world/a", "daemon:routd", false},
	}
	for _, c := range cases {
		if got := routeTargetOwned(c.jwtFolder, c.target); got != c.want {
			t.Errorf("routeTargetOwned(%q, %q) = %v, want %v", c.jwtFolder, c.target, got, c.want)
		}
	}
}

// Route containment uses the folder path for targets with a mode query.
func TestRouteContainment_OwnObserveFragment(t *testing.T) {
	for _, c := range []struct {
		owner, target string
		want          bool
	}{
		{"main/trading", "main/trading?observe", true},
		{"main/trading", "main/trading?announce", true},
		{"main/trading", "main/trading", true},
		{"main/trading", "main/trading/sub?observe", true},
		{"main/trading", "main/other?observe", false},
		{"main/trading", "main?observe", false},
		// A folder prefix is invalid, even with query parsing.
		{"main/trading", "folder:main/trading", false},
	} {
		if got := routeTargetWithin(c.target, c.owner); got != c.want {
			t.Errorf("routeTargetWithin(%q, %q) = %v, want %v", c.target, c.owner, got, c.want)
		}
		if got := routeTargetOwned(c.owner, c.target); got != c.want {
			t.Errorf("routeTargetOwned(%q, %q) = %v, want %v", c.owner, c.target, got, c.want)
		}
	}
}

// A chat_jid=web:* rule can never fire — the gateway addresses a web JID
// directly, so resolve() never consults the table for one. routes.AddRoute has
// refused it since the rule existed, but the resreg face wrote `routes` on its
// own tx and carried no guard, so the agent's add_route and set_routes accepted
// a rule that did nothing while inspect_routing annotated it as governing
// (BUGS L57).
func TestRoutesMCP_WebJIDRuleIsRefusedOnBothWriters(t *testing.T) {
	db := memDB(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "hq"})
	grantMCPTools(t, db, "hq", routeToolNames...)
	sock := serveRoutesMCP(t, db, "hq", "folder:hq")

	if _, e := callToolOverSock(t, sock, "add_route", map[string]any{
		"route": `{"seq":1,"match":"chat_jid=web:hq","target":"hq"}`,
	}); e == "" {
		t.Error("add_route accepted a chat_jid=web: rule that can never fire")
	}
	if _, e := callToolOverSock(t, sock, "set_routes", map[string]any{
		"routes": `[{"seq":0,"match":"chat_jid=web:hq/*","target":"hq"}]`,
	}); e == "" {
		t.Error("set_routes accepted a chat_jid=web: rule that can never fire")
	}
	if got, _ := routes.RouteTable(db.Store); len(got) != 0 {
		t.Fatalf("a refused web-JID rule was still written: %+v", got)
	}
}

func TestRoutesMCPRejectInvalidTargets(t *testing.T) {
	db := memDB(t)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "hq"}); err != nil {
		t.Fatal(err)
	}
	grantMCPTools(t, db, "hq", routeToolNames...)
	sock := serveRoutesMCP(t, db, "hq", "folder:hq")
	for _, route := range []string{`{"seq":1,"match":"chat_jid=slack:c1","target":"hq?unknown"}`, `{"seq":1,"match":"chat_jid=slack:c1","target":"hq#{unknown}"}`} {
		if _, msg := callToolOverSock(t, sock, "add_route", map[string]any{"route": route}); msg == "" || !strings.Contains(msg, "invalid route mode") && !strings.Contains(msg, "unknown placeholder") {
			t.Errorf("route %s: %s", route, msg)
		}
	}
	if rows, err := routes.RouteTable(db.Store); err != nil || len(rows) != 0 {
		t.Fatalf("routes = %+v, %v", rows, err)
	}
}

func TestRoutesMCPAuthorizesTargetFolder(t *testing.T) {
	db := memDB(t)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "hq"}); err != nil {
		t.Fatal(err)
	}
	grantMCPTools(t, db, "hq", routeToolNames...)
	sock := serveRoutesMCP(t, db, "hq", "folder:hq")
	_, msg := callToolOverSock(t, sock, "add_route", map[string]any{"route": `{"seq":1,"match":"chat_jid=slack:c1","target":"hq?observe#{jid}"}`})
	if msg != "" {
		t.Fatal(msg)
	}
}
