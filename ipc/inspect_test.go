package ipc

import (
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store/tasks"
)

// TestInspectToolsRegistered verifies the inspect_* family registers at
// every tier without panicking. Tier-gate semantics are exercised via
// the underlying store.ErroredChats / ListTasks (isRoot flag) in
// store/inspect_test.go; this test pins the MCP wiring.
func TestInspectToolsRegistered(t *testing.T) {
	now := time.Now()
	db := StoreFns{
		ListRoutes:          func(f string, r bool) ([]core.Route, error) { return nil, nil },
		ListTasks:           func(f string, r bool) []core.Task { return nil },
		DefaultFolderForJID: func(j string) string { return "world/a" },
		JIDRoutedToFolder:   func(j, f string) bool { return f == "world/a" },
		GetTask:             func(id string) (core.Task, bool) { return core.Task{Owner: "world/a"}, true },
		ErroredChats: func(f string, r bool) []ErroredChat {
			if r {
				return []ErroredChat{{ChatJID: "tg:1", Count: 2, LastAt: now, RoutedTo: "world/a"}}
			}
			if f == "world/a" {
				return []ErroredChat{{ChatJID: "tg:1", Count: 2, LastAt: now, RoutedTo: "world/a"}}
			}
			return nil
		},
		TaskRunLogs: func(id string, n int) []tasks.TaskRunLog {
			return []tasks.TaskRunLog{{ID: "2026-09-09T00:00:00.000000000Z-00000001", TaskID: id, RunAt: now, Status: "ok"}}
		},
		RecentSessions: func(f string, n int) []core.SessionRecord {
			return []core.SessionRecord{{ID: "sess-1", Folder: f, SessionID: "s1", StartedAt: now}}
		},
		GetSession: func(f, topic string) (string, bool) { return "s1", true },
		GetIdentityForSub: func(sub string) (Identity, []string, bool) {
			if sub == "tg:123" {
				return Identity{ID: "ident-1", Name: "alice", CreatedAt: now}, []string{"tg:123", "discord:7"}, true
			}
			return Identity{}, nil, false
		},
	}
	routd := RoutdFns{GroupsDir: "/tmp/groups"}

	// tier-0 (root) — sees all
	if srv := buildMCPServer(routd, db, "world", true, ""); srv == nil {
		t.Fatal("tier-0 server nil")
	}
	// tier-2 — scoped to own folder
	if srv := buildMCPServer(routd, db, "world/a/b", true, ""); srv == nil {
		t.Fatal("tier-2 server nil")
	}
	// inspect_identity must be a no-op when StoreFns.GetIdentityForSub is nil.
	dbNoIdent := db
	dbNoIdent.GetIdentityForSub = nil
	if srv := buildMCPServer(routd, dbNoIdent, "world", true, ""); srv == nil {
		t.Fatal("server nil with no identity hook")
	}
}
