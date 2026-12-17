package routd

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/tasks"
	"github.com/kronael/arizuko/store/turns"
)

// TestBuildRoutdFnsSendReply: SendReply is deliver-only — it fans the text out
// to the turn.Channels and returns the platform id, matching gated's SendReply. It
// does NOT persist the bot row; that is the ipc tool layer's recordOutbound (not
// invoked when the closure is called directly). The full socket path including
// the persist is covered by TestServeTurnMCP_ReplyOverSocket.
func TestBuildRoutdFnsSendReply(t *testing.T) {
	db := memDB(t)

	deliver := &recChannel{pid: "pid-9"}
	srv := NewServer(db, nil, deliver, nil, 0, "")
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	if _, err := turns.OpenTurnContext(db.Store, "t1", "demo", "", "tg:42", "u1", "", nil); err != nil {
		t.Fatal(err)
	}

	fns := srv.buildRoutdFns(turnMCP{folder: "demo", topic: "", chatJID: "tg:42", turnID: "t1", trigger: "u1"})
	pid, _, err := fns.SendReply("tg:42", "answer", "", "mcp-1", "")
	if err != nil {
		t.Fatalf("SendReply: %v", err)
	}
	if pid != "pid-9" {
		t.Fatalf("platform id=%q want pid-9", pid)
	}
	if len(deliver.sends) != 1 || deliver.sends[0].text != "answer" {
		t.Fatalf("deliver.sends=%+v want one 'answer'", deliver.sends)
	}
}

// TestRegisterGroupAddsRoute: the manual register_group path persists the group
// AND adds a room-matched default route + git-inits the group dir (ported from
// gateway.registerGroupIPC). Without the route the group is an unreachable
// orphan — the bug this closes.
func TestRegisterGroupAddsRoute(t *testing.T) {
	db := memDB(t)
	groupsDir := t.TempDir()
	srv := NewServer(db, nil, nil, nil, 0, "")
	srv.SetDirs(groupsDir, "")
	if err := os.MkdirAll(filepath.Join(groupsDir, "ops"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := srv.registerGroup("telegram:777", core.Group{Folder: "ops"}); err != nil {
		t.Fatalf("registerGroup: %v", err)
	}

	if !db.GroupExists("ops") {
		t.Fatal("group not persisted")
	}
	routes, _ := routes.RouteTable(db.Store)
	var found bool
	for _, r := range routes {
		if r.Match == "platform=telegram room=777" && r.Target == "ops" {
			found = true
		}
	}
	if !found {
		t.Fatalf("room route not added; routes=%+v", routes)
	}
	if _, err := os.Stat(filepath.Join(groupsDir, "ops", ".git")); err != nil {
		t.Fatalf("group dir not git-inited: %v", err)
	}
	if got := len(tasks.ListTasks(db.Store, "ops", false)); got != 5 {
		t.Fatalf("%d default tasks seeded, want 5", got)
	}
	if _, err := os.Stat(filepath.Join(groupsDir, "ops", ".claude")); err != nil {
		t.Fatalf("group dir not set up: %v", err)
	}
}

// TestRegisterGroupKeepsContainerConfig: registering a folder that exists adds
// the route and leaves the operator's container_config alone (BUGS L656).
func TestRegisterGroupKeepsContainerConfig(t *testing.T) {
	db := memDB(t)
	srv := NewServer(db, nil, nil, nil, 0, "")
	srv.SetDirs(t.TempDir(), "")
	cfg := core.GroupConfig{Mounts: []core.Mount{{Host: "/srv/x", Container: "x"}}}
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "ops", Config: cfg}); err != nil {
		t.Fatal(err)
	}
	if err := srv.registerGroup("telegram:777", core.Group{Folder: "ops"}); err != nil {
		t.Fatalf("registerGroup: %v", err)
	}
	got, ok := groups.GroupByFolder(db.Store, "ops")
	if !ok || len(got.Config.Mounts) != 1 {
		t.Fatalf("container_config wiped: ok=%v config=%+v", ok, got.Config)
	}
	if n := len(tasks.ListTasks(db.Store, "ops", false)); n != 0 {
		t.Fatalf("%d default tasks seeded for a folder that already existed", n)
	}
}

// TestServeTurnMCPSocketLifecycle: ServeTurnMCP binds the group MCP socket in a
// temp ipc dir; the returned stop removes it.
func TestServeTurnMCPSocketLifecycle(t *testing.T) {
	db := memDB(t)
	srv := NewServer(db, nil, &recChannel{}, nil, 0, "")

	// Non-existent nested dir: routd serves before runed mkdirs, so ServeTurnMCP
	// must create the parent itself (else net.Listen fails on a fresh folder).
	ipcDir := filepath.Join(t.TempDir(), "ipc", "demo")
	stop, err := srv.ServeTurnMCP(turnMCP{folder: "demo", turnID: "t1"}, ipcDir)
	if err != nil {
		t.Fatalf("ServeTurnMCP: %v", err)
	}
	sock := groupfolder.IpcSocket(ipcDir)
	if _, err := os.Stat(sock); err != nil {
		t.Fatalf("socket not bound at %s: %v", sock, err)
	}
	stop()
	if _, err := os.Stat(sock); !os.IsNotExist(err) {
		t.Fatalf("socket %s still present after stop (err=%v)", filepath.Base(sock), err)
	}
}

// PutGroup upserts, so a failed route insert on a folder that ALREADY existed
// used to roll back rows this call never created — and the purge is a subtree
// delete, so it took the folder's children with it (BUGS L245).
func TestRegisterGroup_RollsBackOnlyWhatItCreated(t *testing.T) {
	d := memDB(t)
	srv := &Server{db: d, groupsDir: t.TempDir()}

	// A folder that is already there, with a child of its own.
	if err := groups.PutGroupRow(d.Store, core.Group{Folder: "acme"}); err != nil {
		t.Fatal(err)
	}
	if err := groups.PutGroupRow(d.Store, core.Group{Folder: "acme/eng"}); err != nil {
		t.Fatal(err)
	}
	// Make the route insert fail the way it fails in production: the store
	// cannot answer for that entity.
	dropEntity(t, d, schema.Routes)

	const jid = "telegram:group/77"
	if err := srv.registerGroup(jid, core.Group{Folder: "acme"}); err == nil {
		t.Fatal("the duplicate route insert reported success")
	}

	for _, folder := range []string{"acme", "acme/eng"} {
		if !d.GroupExists(folder) {
			t.Errorf("the rollback deleted %s, which this call did not create", folder)
		}
	}
}

// The rollback deletes the one groups row this call wrote and nothing under
// it: a deny an operator placed under the folder before it existed stays
// (BUGS L669).
func TestRegisterGroup_RollbackLeavesAnOperatorDeny(t *testing.T) {
	d := memDB(t)
	srv := &Server{db: d, groupsDir: t.TempDir()}
	deny := core.ACLRow{Principal: "google:bob", Action: "mcp:send", Scope: "acme/**", Effect: "deny"}
	if err := acl.PutACLRow(d.Store, deny); err != nil {
		t.Fatal(err)
	}
	dropEntity(t, d, schema.Routes)

	if err := srv.registerGroup("telegram:group/77", core.Group{Folder: "acme"}); err == nil {
		t.Fatal("the route insert reported success")
	}

	if d.GroupExists("acme") {
		t.Error("the rollback left the groups row it wrote")
	}
	if n := len(tasks.ListTasks(d.Store, "acme", false)); n != 0 {
		t.Errorf("the rollback left %d default tasks of a group that is not there", n)
	}
	if up, err := acl.Ancestors(d.Store, "folder:acme"); err != nil || slices.Contains(up, acl.RoleMember) {
		t.Errorf("the rollback left the member edge: %v %v", up, err)
	}
	rows, err := acl.ListACL(d.Store, "")
	rows = slices.DeleteFunc(rows, func(r core.ACLRow) bool { return r.Scope != "acme/**" })
	if err != nil || len(rows) != 1 {
		t.Errorf("the rollback removed the operator's deny: %v %v", rows, err)
	}
}
