package routd

// BUGS L1005: a folder-bound caller writes a route (or registers a group) only
// for a chat that does not resolve outside its subtree, and only with a match
// that pins one chat. Operators are unbound.

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kronael/arizuko/core"
	apiv1 "github.com/kronael/arizuko/routd/api/v1"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/routes"
)

// matchFixture holds folder a with its own chat and folder b, which holds the
// route tools and register_group over b/**.
func matchFixture(t *testing.T) *DB {
	t.Helper()
	db := memDB(t)
	for _, f := range []string{"a", "b"} {
		_ = groups.PutGroupRow(db.Store, core.Group{Folder: f})
	}
	if _, err := routes.PutRouteRow(db.Store, core.Route{Seq: 0, Match: "platform=slack room=achat", Target: "a"}); err != nil {
		t.Fatal(err)
	}
	if _, err := routes.PutRouteRow(db.Store, core.Route{Seq: 0, Match: "platform=slack room=bchat", Target: "b"}); err != nil {
		t.Fatal(err)
	}
	grantMCPTools(t, db, "b", append([]string{"register_group"}, routeToolNames...)...)
	return db
}

func addRoute(t *testing.T, sock, match string) string {
	t.Helper()
	b, _ := json.Marshal(core.Route{Seq: 1, Match: match, Target: "b"})
	_, failure := callToolOverSock(t, sock, "add_route", map[string]any{"route": string(b)})
	return failure
}

func TestRoutesMCPForeignMatchRefused(t *testing.T) {
	db := matchFixture(t)
	sock := serveRoutesMCP(t, db, "b", "folder:b")
	before := routeCount(t, db)
	for _, match := range []string{
		"room=achat",
		"chat_jid=slack:achat",
		"platform=slack room=achat",
		"chat_jid=slack:achat verb=mention",
		"chat_jid=slack:ach*",
		"chat_jid=hook:a/gh",
		"platform=slack",
		"verb=mention",
		"",
	} {
		if failure := addRoute(t, sock, match); failure == "" {
			t.Errorf("add_route match %q was allowed", match)
		}
	}
	if got := routeCount(t, db); got != before {
		t.Fatalf("refused adds wrote %d rows", got-before)
	}
}

func TestRoutesMCPOwnChatAllowed(t *testing.T) {
	db := matchFixture(t)
	sock := serveRoutesMCP(t, db, "b", "folder:b")
	for _, match := range []string{
		"chat_jid=slack:bchat",
		"platform=slack room=bchat verb=mention",
		"chat_jid=slack:unrouted",
	} {
		if failure := addRoute(t, sock, match); failure != "" {
			t.Errorf("add_route match %q: %s", match, failure)
		}
	}
}

func TestRoutesMCPSetForeignMatchRefused(t *testing.T) {
	db := matchFixture(t)
	sock := serveRoutesMCP(t, db, "b", "folder:b")
	keep := `{"seq":0,"match":"platform=slack room=bchat","target":"b"}`
	_, failure := callToolOverSock(t, sock, "set_routes", map[string]any{
		"routes": `[` + keep + `,{"seq":1,"match":"room=achat","target":"b"}]`})
	if failure == "" {
		t.Fatal("set_routes with a foreign match was allowed")
	}
	// Resubmitting a rule the table holds grants nothing new.
	if _, failure := callToolOverSock(t, sock, "set_routes", map[string]any{"routes": `[` + keep + `]`}); failure != "" {
		t.Fatalf("set_routes resubmitting a held rule: %s", failure)
	}
}

func TestRoutesMCPOperatorForeignMatchAllowed(t *testing.T) {
	db := matchFixture(t)
	sock := serveRoutesMCPElevated(t, db, "b")
	if failure := addRoute(t, sock, "room=achat"); failure != "" {
		t.Fatalf("operator add_route: %s", failure)
	}
}

func TestRoutesRESTForeignMatch(t *testing.T) {
	post := func(t *testing.T, folder, match string) int {
		db, h := authSrv(t, fakeVerifier{sub: "user:u", scope: []string{"routes:write"}, folder: folder})
		for _, f := range []string{"a", "b"} {
			_ = groups.PutGroupRow(db.Store, core.Group{Folder: f})
		}
		if _, err := routes.PutRouteRow(db.Store, core.Route{Match: "platform=slack room=achat", Target: "a"}); err != nil {
			t.Fatal(err)
		}
		return doJSON(t, h, "POST", "/v1/routes", "", map[string]any{
			"route": apiv1.Route{Seq: 1, Match: match, Target: "b"}}).Code
	}
	if code := post(t, "b", "room=achat"); code != 403 {
		t.Errorf("folder-bound foreign add = %d want 403", code)
	}
	if code := post(t, "b", "chat_jid=slack:bchat"); code != 200 {
		t.Errorf("folder-bound own add = %d want 200", code)
	}
	if code := post(t, "", "room=achat"); code != 200 {
		t.Errorf("operator foreign add = %d want 200", code)
	}
}

func TestGroupsMCPRegisterForeignJIDRefused(t *testing.T) {
	db := matchFixture(t)
	sock := serveGroupsMCP(t, db, "b", "folder:b", t.TempDir())
	for _, jid := range []string{"slack:achat", "slack:ach*", "*:achat"} {
		_, failure := callToolText(t, sock, "register_group", map[string]any{"jid": jid, "folder": "b/kid"})
		if !strings.Contains(failure, "outside your folder") && !strings.Contains(failure, "does not name one chat") && !strings.Contains(failure, "operator access required") {
			t.Errorf("register_group %q: failure=%q", jid, failure)
		}
		if db.GroupExists("b/kid") {
			t.Fatalf("register_group %q wrote the group", jid)
		}
	}
	if _, failure := callToolText(t, sock, "register_group", map[string]any{"jid": "slack:fresh", "folder": "b/kid"}); failure != "" {
		t.Fatalf("register_group of an unrouted chat: %s", failure)
	}
}

func TestGroupsMCPOperatorRegistersForeignJID(t *testing.T) {
	db := matchFixture(t)
	sock := serveGroupsMCPElevated(t, db, "b", t.TempDir())
	if _, failure := callToolText(t, sock, "register_group", map[string]any{"jid": "slack:achat", "folder": "b/kid"}); failure != "" {
		t.Fatalf("operator register_group: %s", failure)
	}
}

func listedTargets(t *testing.T, sock string) map[string]bool {
	t.Helper()
	out, failure := callToolOverSock(t, sock, "list_routes", nil)
	if failure != "" {
		t.Fatalf("list_routes: %s", failure)
	}
	rows, _ := out["routes"].([]any)
	got := map[string]bool{}
	for _, r := range rows {
		m, _ := r.(map[string]any)
		target, _ := m["target"].(string)
		got[target] = true
	}
	return got
}

func TestRoutesMCPListScopedToSubtree(t *testing.T) {
	db := matchFixture(t)
	if got := listedTargets(t, serveRoutesMCP(t, db, "b", "folder:b")); got["a"] || !got["b"] {
		t.Errorf("folder-bound list_routes targets = %v, want b only", got)
	}
	if got := listedTargets(t, serveRoutesMCPElevated(t, db, "b")); !got["a"] || !got["b"] {
		t.Errorf("operator list_routes targets = %v, want a and b", got)
	}
}
