package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/tasks"
)

// group add makes the whole group: the row, the five default tasks and a git
// repository in its directory. Adding a second chat to the same folder is a
// route only, and leaves the row and its mounts alone.
func TestGroupAddCreatesTheWholeGroup(t *testing.T) {
	dataDir, db := seedPackageInstance(t, "gadd", map[string]string{})

	cmdGroup([]string{"gadd", "add", "local:one", "atlas"})

	s := store.NewOver(db.Obj())
	if _, ok := groups.GroupByFolder(s, "atlas"); !ok {
		t.Fatal("no group row")
	}
	if got := len(tasks.ListTasks(s, "atlas", false)); got != 5 {
		t.Errorf("%d default tasks, want 5", got)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "groups", "atlas", ".git")); err != nil {
		t.Errorf("the group dir is not a git repository: %v", err)
	}

	mounts := core.GroupConfig{Mounts: []core.Mount{{Host: "/srv/x", Container: "x"}}}
	if err := groups.PutGroupRow(s, core.Group{Folder: "atlas", Config: mounts}); err != nil {
		t.Fatal(err)
	}
	cmdGroup([]string{"gadd", "add", "local:two", "atlas"})
	if got, _ := groups.GroupByFolder(s, "atlas"); len(got.Config.Mounts) != 1 {
		t.Errorf("a second add wiped the mounts: %+v", got.Config)
	}
	if got := len(tasks.ListTasks(s, "atlas", false)); got != 5 {
		t.Errorf("%d default tasks after the second add, want 5", got)
	}
}

func TestGroupAddKeepsProductReceipt(t *testing.T) {
	_, db := seedPackageInstance(t, "gadd", map[string]string{})
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "arizuko.yml"), "name: teamkit\n")
	mustWrite(t, filepath.Join(src, "group", "facts", "team.md"), "Team notes\n")
	add := func(jid string) { cmdGroup([]string{"gadd", "add", jid, "atlas", "-p", src}) }
	add("local:one")
	packageRuns(t, "gadd", "sync")
	before := selection(t, db)["atlas/teamkit"]
	if len(before.Manifest) == 0 {
		t.Fatal("first sync did not record installed files")
	}
	add("local:two")
	after := selection(t, db)["atlas/teamkit"]
	if output, err := packageChild(t, "gadd", []string{"sync"}); err != nil {
		t.Fatalf("sync after adding second chat: %v\n%sreceipt before=%v after=%v", err, output, before.Manifest, after.Manifest)
	}
}

// A Discord guild chat answers mentions and stores the rest as context.
func TestGroupAddMakesAGuildChatMentionOnly(t *testing.T) {
	_, db := seedPackageInstance(t, "gguild", map[string]string{})
	cmdGroup([]string{"gguild", "add", "discord:g1/c1", "atlas"})
	table, err := routes.RouteTable(store.NewOver(db.Obj()))
	if err != nil || len(table) != 2 {
		t.Fatalf("routes = %+v err=%v, want two", table, err)
	}
	if table[0].Target != "atlas" || table[0].Match != "room=g1/c1 verb=mention" || table[1].Target != "atlas?observe" || table[1].Match != "room=g1/c1" {
		t.Fatalf("routes in order = %+v, want the mention row before the observe row", table)
	}
}
