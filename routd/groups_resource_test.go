package routd

// Parity tests for the groups resource (resreg/README.md): the agent's register_group +
// refresh_groups now ride resreg's MCP mechanism through the ServeMCP postBuild seam
// instead of two hand-rolled ipc bodies. register_group is a FORWARDER (its group
// row + route + git-init FS side-effects can't ride a resreg tx), so its auth (one
// auth.Authorize on the CHILD folder) rides Authz and its audit rides s.audit. Each
// test drives the REAL unix socket end-to-end so the seam + Authz containment + the
// visibility predicate are all exercised.
//
// 5/33-paths-roles: neither group tool is in the role:member floor — every test that expects one to
// work delegates it explicitly with grantMCPTools (scope <folder>/**, which covers the
// folder itself and every descendant it may register under).

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/ipc"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/routes"
)

func registrationCoreSource(t *testing.T, groupsDir string) {
	t.Helper()
	dataDir := filepath.Dir(groupsDir)
	t.Setenv("DATA_DIR", dataDir)
	release := t.TempDir()
	t.Setenv("APP_SRC_DIR", release)
	for name, body := range map[string]string{
		"arizuko.yml": "name: core\n", "CLAUDE.md": "core manual",
		"skills/base/SKILL.md": "core skill", "output-styles/brief.md": "core style",
	} {
		path := filepath.Join(release, "ant", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, name := range []string{"packages", "package-selections"} {
			root := filepath.Join(dataDir, name)
			_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
				if err != nil || !entry.IsDir() {
					return err
				}
				return os.Chmod(path, 0o755)
			})
		}
	})
}

// serveGroupsMCP stands up the agent socket for folder + the groups resreg seam,
// sets groupsDir so register_group can git-init the group dir, and returns the
// socket path. Authz reads the folder's acl rows (grant via grantMCPTools).
func serveGroupsMCP(t *testing.T, db *DB, folder, callerSub, groupsDir string) string {
	t.Helper()
	registrationCoreSource(t, groupsDir)
	srv := NewServer(db, nil, nil, nil, 0, "")
	srv.SetDirs(groupsDir, "")
	pb := srv.groupsPostBuild(folder, callerSub, srv.turnAuthorize(turnMCP{folder: folder}),
		srv.turnVisible(turnMCP{folder: folder}), auth.Resolve(folder))
	return serveAgentSocket(t, srv, folder, callerSub, false, pb)
}

// serveGroupsMCPElevated stands up the agent socket as an operator /root turn
// would: an allow-all row-ACL (turnAuthorize(true)), an all-visible view and a ROOT
// effective identity (turnIdentity(folder, true)) — the exact wiring ServeTurnMCP
// hands the postBuild for an elevated turn.
func serveGroupsMCPElevated(t *testing.T, db *DB, folder, groupsDir string) string {
	t.Helper()
	registrationCoreSource(t, groupsDir)
	srv := NewServer(db, nil, nil, nil, 0, "")
	srv.SetDirs(groupsDir, "")
	callerSub := "folder:" + folder
	pb := srv.groupsPostBuild(folder, callerSub, srv.turnAuthorize(turnMCP{folder: folder, elevated: true}),
		srv.turnVisible(turnMCP{folder: folder, elevated: true}), turnIdentity(folder, true))
	return serveAgentSocket(t, srv, folder, callerSub, true, pb)
}

// TestGroupsMCP_RegisterCreatesChild: a folder delegated register_group over its own
// subtree registers a direct child → the group row lands, a room-matched default
// route lands, and the group dir is git-inited (the s.registerGroup side-effects,
// preserved through the forwarder).
func TestGroupsMCP_RegisterCreatesChild(t *testing.T) {
	db := memDB(t)
	groupsDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(groupsDir, "world/team/child"), 0o755); err != nil {
		t.Fatal(err)
	}
	grantMCPTools(t, db, "world/team", "register_group")
	sock := serveGroupsMCP(t, db, "world/team", "folder:world/team", groupsDir)

	text, e := callToolText(t, sock, "register_group",
		map[string]any{"jid": "telegram:900", "folder": "world/team/child"})
	if e != "" {
		t.Fatalf("register_group errored: %s", e)
	}
	if text != `{"folder":"world/team/child","jid":"telegram:900","registered":true}` {
		t.Fatalf("register result = %q", text)
	}
	if !db.GroupExists("world/team/child") {
		t.Fatal("group row not persisted")
	}
	routes, _ := routes.RouteTable(db.Store)
	var found bool
	for _, r := range routes {
		if r.Match == "platform=telegram room=900" && r.Target == "world/team/child" {
			found = true
		}
	}
	if !found {
		t.Fatalf("room route not added; routes=%+v", routes)
	}
	if _, err := os.Stat(filepath.Join(groupsDir, "world/team/child", ".git")); err != nil {
		t.Fatalf("group dir not git-inited: %v", err)
	}
}

// TestGroupsMCP_RegisterOutsideSubtreeDenied is the crux: a folder delegated
// register_group over world/team/** may only register inside that subtree.
// "world/team" registering "world/other/child" (a sibling subtree) is denied by the
// Authz containment (auth.Authorize on the CHILD folder), and no group row is
// written. Dropping the authorize call from groupsPostBuild's Authz flips this to a
// success — so this test fails-on-broken, guarding the containment.
func TestGroupsMCP_RegisterOutsideSubtreeDenied(t *testing.T) {
	db := memDB(t)
	grantMCPTools(t, db, "world/team", "register_group")
	sock := serveGroupsMCP(t, db, "world/team", "folder:world/team", t.TempDir())

	if _, e := callToolText(t, sock, "register_group",
		map[string]any{"jid": "telegram:901", "folder": "world/other/child"}); e == "" {
		t.Fatal("registering outside the caller's subtree should be denied")
	}
	if db.GroupExists("world/other/child") {
		t.Fatal("denied register still wrote a group row")
	}
	// Sanity: the SAME caller CAN register a direct child, so the denial is the
	// containment, not a blanket failure.
	if _, e := callToolText(t, sock, "register_group",
		map[string]any{"jid": "telegram:902", "folder": "world/team/ok"}); e != "" {
		t.Fatalf("direct-child register should succeed: %s", e)
	}
}

// TestGroupsMCP_RootElevationRegistersUngranted is the elevated counterpart to
// TestGroupsMCP_RegisterOutsideSubtreeDenied: a folder holding NO register_group
// grant cannot register anything over the plain agent socket, but an operator /root
// turn from that SAME folder can — elevation swaps in the allow-all authorize.
// Regression guard for the class of bug d452d6ef fixed.
func TestGroupsMCP_RootElevationRegistersUngranted(t *testing.T) {
	db := memDB(t)
	// world/a/b is deliberately NOT a registered group and holds no grants, so this
	// test isolates the elevation containment cleanly.
	groupsDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(groupsDir, "world/a/b/child"), 0o755); err != nil {
		t.Fatal(err)
	}
	sock := serveGroupsMCPElevated(t, db, "world/a/b", groupsDir)

	if _, e := callToolText(t, sock, "register_group",
		map[string]any{"jid": "telegram:905", "folder": "world/a/b/child"}); e != "" {
		t.Fatalf("/root register_group without a grant should be allowed: %s", e)
	}
	if !db.GroupExists("world/a/b/child") {
		t.Fatal("/root register_group did not write the group row")
	}
}

// Only a /root turn creates a world, whatever scope a folder's grant covers. The
// answer says when the world's own host does not open.
func TestGroupsMCP_OnlyRootCreatesAWorld(t *testing.T) {
	db := memDB(t)
	groupsDir := t.TempDir()
	grantMCPTools(t, db, "world", "register_group")
	addACL(t, db, "folder:world", "mcp:register_group", "*", "allow")
	args := map[string]any{"jid": "telegram:907", "folder": "acme"}
	if _, e := callToolText(t, serveGroupsMCP(t, db, "world", "folder:world", groupsDir), "register_group", args); !strings.Contains(e, "/root") {
		t.Fatalf("a folder turn created a world: %q", e)
	}
	if db.GroupExists("acme") {
		t.Fatal("the refused call wrote the world")
	}
	registrationCoreSource(t, groupsDir)
	srv := NewServer(db, nil, nil, nil, 0, "")
	srv.SetDirs(groupsDir, "")
	srv.SetVhosts("invalid", nil)
	root := turnMCP{folder: "world", elevated: true}
	pb := srv.groupsPostBuild("world", "folder:world", srv.turnAuthorize(root), srv.turnVisible(root), turnIdentity("world", true))
	out, e := callToolText(t, serveAgentSocket(t, srv, "world", "folder:world", true, pb), "register_group", args)
	if e != "" || !strings.Contains(out, `"host_problem":"acme.invalid `) {
		t.Fatalf("/root register_group of a world: %s err=%q, want the host named", out, e)
	}
	if !db.GroupExists("acme") {
		t.Fatal("/root register_group wrote no world")
	}
}

// TestGroupsMCP_NoSpawnCap: holding the grant IS the authority to create. The old
// max_children cap denied this exact call (the default 0 meant "spawning disabled",
// so register_group 403'd for almost every group); with the cap gone, a grant-holder
// with an existing child registers a second. Replaces TestGroupsMCP_SpawnCapFires.
func TestGroupsMCP_NoSpawnCap(t *testing.T) {
	db := memDB(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "world/team"})
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "world/team/existing"})
	grantMCPTools(t, db, "world/team", "register_group")
	sock := serveGroupsMCP(t, db, "world/team", "folder:world/team", t.TempDir())

	if _, e := callToolText(t, sock, "register_group",
		map[string]any{"jid": "telegram:903", "folder": "world/team/second"}); e != "" {
		t.Fatalf("register_group with the grant held must succeed: %s", e)
	}
	if !db.GroupExists("world/team/second") {
		t.Fatal("register_group did not write the group row")
	}
}

// TestGroupsMCP_RegisterThenDelegate: the replacement for the deleted auto-spawn,
// end to end. Delegating to a folder that does not exist fails; register_group
// creates it; the same delegation then lands. This is the proof the capability
// survived the removal — only the implicitness went away.
func TestGroupsMCP_RegisterThenDelegate(t *testing.T) {
	db, loop, _ := recLoop(t)
	dl := &recChannel{}
	loop.channels = dl
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "world/team"})
	grantMCPTools(t, db, "world/team", "register_group")
	sock := serveGroupsMCP(t, db, "world/team", "folder:world/team", t.TempDir())

	loop.delegate("world/team/support", "handle this", "tg:9")
	if msgs, _ := messages.MessagesSince(db.Store, "world/team/support", time.Time{}); len(msgs) != 0 {
		t.Fatalf("delegation landed before the group existed: %+v", msgs)
	}
	if got := lastAck(t, dl); !strings.Contains(got, "register_group") {
		t.Fatalf("failure ack = %q, must point at register_group", got)
	}

	if _, e := callToolText(t, sock, "register_group",
		map[string]any{"jid": "tg:9", "folder": "world/team/support"}); e != "" {
		t.Fatalf("register_group: %s", e)
	}

	loop.delegate("world/team/support", "handle this", "tg:9")
	msgs, _ := messages.MessagesSince(db.Store, "world/team/support", time.Time{})
	if len(msgs) != 1 || msgs[0].Content != "handle this" || msgs[0].ForwardedFrom != "tg:9" {
		t.Fatalf("delegation after register_group=%+v want content=handle this from tg:9", msgs)
	}
}

// TestGroupsMCP_RefreshGroupsLists: refresh_groups returns a folder row for every
// registered group (unscoped, matching the deleted body). Driven over the socket so
// the list handler + forwarder read path are exercised.
func TestGroupsMCP_RefreshGroupsLists(t *testing.T) {
	db := memDB(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "world"})
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "world/a"})
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "solo/inbox"})
	grantMCPTools(t, db, "world", "refresh_groups")
	sock := serveGroupsMCP(t, db, "world", "folder:world", t.TempDir())

	text, e := callToolText(t, sock, "refresh_groups", nil)
	if e != "" {
		t.Fatalf("refresh_groups errored: %s", e)
	}
	var out []struct {
		Folder string `json:"folder"`
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("refresh payload %q not JSON: %v", text, err)
	}
	seen := map[string]bool{}
	for _, g := range out {
		seen[g.Folder] = true
	}
	for _, f := range []string{"world", "world/a", "solo/inbox"} {
		if !seen[f] {
			t.Fatalf("refresh_groups missing %q; got %s", f, text)
		}
	}
}

// TestGroupsMCP_Visibility: the visibility predicate (auth.EffectiveActions over the
// caller's acl rows) gates tools/list. Neither group tool is in the role:member
// floor, so a folder sees each one only when it was delegated it — and a folder with
// no delegation (any depth) sees neither.
func TestGroupsMCP_Visibility(t *testing.T) {
	db := memDB(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "hq"})
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "world/a"})
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "world/a/b"})
	grantMCPTools(t, db, "hq", "register_group", "refresh_groups")
	grantMCPTools(t, db, "world/a", "refresh_groups")

	// Both delegated → both visible.
	both := listToolNames(t, serveGroupsMCP(t, db, "hq", "folder:hq", t.TempDir()))
	if !both["register_group"] || !both["refresh_groups"] {
		t.Fatalf("a folder granted both should see both; got register=%v refresh=%v",
			both["register_group"], both["refresh_groups"])
	}

	// Only refresh_groups delegated → register_group stays hidden.
	partial := listToolNames(t, serveGroupsMCP(t, db, "world/a", "folder:world/a", t.TempDir()))
	if partial["register_group"] {
		t.Fatal("register_group visible to a folder granted only refresh_groups")
	}
	if !partial["refresh_groups"] {
		t.Fatal("refresh_groups not visible to a folder granted it")
	}

	// No delegation → neither (the role:member floor carries no group tool).
	none := listToolNames(t, serveGroupsMCP(t, db, "world/a/b", "folder:world/a/b", t.TempDir()))
	if none["register_group"] || none["refresh_groups"] {
		t.Fatalf("an ungranted folder must see no group tools; got register=%v refresh=%v",
			none["register_group"], none["refresh_groups"])
	}
}

// TestGroupsMCP_AuditRowLands: an agent register_group emits one register_group
// system-audit event through routd's Audit sink (the forwarder equivalent of the
// deleted emitSys — resreg writes no audit_log row for a forwarder). The event
// targets the CHILD folder and carries outcome ok.
func TestGroupsMCP_AuditRowLands(t *testing.T) {
	db := memDB(t)
	auditDir := t.TempDir()
	grantMCPTools(t, db, "world/team", "register_group")
	srv := NewServer(db, nil, nil, nil, 0, "")
	groupsDir := t.TempDir()
	registrationCoreSource(t, groupsDir)
	srv.SetDirs(groupsDir, "")
	srv.SetAudit(audit.New(audit.Config{Enabled: true, DataDir: auditDir, Instance: "test"}))

	ipcDir := t.TempDir()
	sock := groupfolder.IpcSocket(ipcDir)
	pb := srv.groupsPostBuild("world/team", "folder:world/team", srv.turnAuthorize(turnMCP{folder: "world/team"}),
		srv.turnVisible(turnMCP{folder: "world/team"}), auth.Resolve("world/team"))
	stop, err := ipc.ServeMCP(sock, srv.buildRoutdFns(turnMCP{folder: "world/team"}),
		srv.buildStoreFns(turnMCP{folder: "world/team"}), "world/team", false, 0, "folder:world/team", pb)
	if err != nil {
		t.Fatalf("ServeMCP: %v", err)
	}
	t.Cleanup(stop)
	for deadline := time.Now().Add(2 * time.Second); !fileExists(sock) && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}

	if _, e := callToolText(t, sock, "register_group",
		map[string]any{"jid": "telegram:904", "folder": "world/team/child"}); e != "" {
		t.Fatalf("register_group errored: %s", e)
	}

	raw, err := os.ReadFile(filepath.Join(auditDir, "audit-system.jl"))
	if err != nil {
		t.Fatalf("read audit-system.jl: %v", err)
	}
	var ev audit.SystemEvent
	if err := json.Unmarshal(trimLastLine(raw), &ev); err != nil {
		t.Fatalf("audit line %q not a SystemEvent: %v", raw, err)
	}
	if ev.Tool != "register_group" || ev.Folder != "world/team/child" || ev.Outcome.Status != "ok" {
		t.Fatalf("audit event = %+v, want tool=register_group folder=world/team/child ok", ev)
	}
}

// trimLastLine returns the last non-empty JSONL line of b (EmitSystem appends one
// line per event synchronously; register_group emits exactly one).
func trimLastLine(b []byte) []byte {
	s := b
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == '\r') {
		s = s[:len(s)-1]
	}
	for i, v := range slices.Backward(s) {
		if v == '\n' {
			return s[i+1:]
		}
	}
	return s
}

// TestRegisterGroup_RejectsInvalidFolder: register_group was the only create
// path that skipped IsValidFolder, and registerGroup git-inits
// filepath.Join(groupsDir, folder) — Join resolves `..`, so an unvalidated
// folder seeds a group dir outside the base (BUGS L78).

// TestGroupsMCP_RegisterRejectsInvalidFolder: register_group was the only create
// path that skipped IsValidFolder (the CLI, dashd, invites and archive import all
// call it). registerGroup then git-inits filepath.Join(groupsDir, folder), and
// Join resolves `..`, so an unvalidated folder seeds a group dir outside the base
// (BUGS L78). The grant is deliberately wide here — this must be refused by
// validation, not by containment.
func TestGroupsMCP_RegisterRejectsInvalidFolder(t *testing.T) {
	db := memDB(t)
	groupsDir := t.TempDir()
	grantMCPTools(t, db, "world", "register_group")
	sock := serveGroupsMCP(t, db, "world", "folder:world", groupsDir)

	for _, bad := range []string{"world/../../etc", "world/../peer", "world/"} {
		_, e := callToolText(t, sock, "register_group",
			map[string]any{"jid": "telegram:901", "folder": bad})
		if e == "" {
			t.Errorf("register_group(%q) was accepted", bad)
		}
		if db.GroupExists(bad) {
			t.Errorf("register_group(%q) left a group row", bad)
		}
	}
	if _, err := os.Stat(filepath.Join(groupsDir, "etc")); err == nil {
		t.Error("a group dir was git-inited outside the groups base")
	}
}
