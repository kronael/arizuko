package main

// Integration tests for admin-gated CRUD shipped in TIER 1: routes
// create/delete and group delete. Seeds an acl admin row, drives a
// real HTTP request through the mux with dbRW wired so writes land.

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/routd"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/tasks"
	"github.com/kronael/arizuko/tests/testutils"
)

// newRWDashServer mirrors newDashServer but wires dbRW so admin writes
// run. Returns server + the testutils Inst (Store + DB).
func newRWDashServer(t *testing.T) (*httptest.Server, *testutils.Inst, string) {
	t.Helper()
	inst := testutils.NewRoutdInstance(t)
	seedOperators(t, inst.Store.Obj())
	groupsDir := filepath.Join(inst.Tmp, "groups")
	if err := os.MkdirAll(groupsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	d := &dash{routd: inst.Store.Obj(), onbod: inst.Store.Obj(), groupsDir: groupsDir,
		routdURL: stubRoutd(t, inst.Store.Obj())}
	mux := http.NewServeMux()
	d.registerRoutes(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, inst, groupsDir
}

func noFollow() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
}

// TestDash_RouteCreateAndDelete: admin POSTs a route, then deletes it.
func TestDash_RouteCreateAndDelete(t *testing.T) {
	srv, inst, _ := newRWDashServer(t)
	s := inst.Store
	if err := acl.AddACLRow(s, core.ACLRow{
		Principal: "alice@x", Action: "admin", Scope: "**", Effect: "allow",
	}, ""); err != nil {
		t.Fatal(err)
	}

	form := url.Values{"seq": {"10"}, "match": {"room=42"}, "target": {"world/sub"}}
	req, _ := http.NewRequest("POST", srv.URL+"/dash/routes/",
		strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-User-Sub", "alice@x")
	resp, err := noFollow().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create status = %d", resp.StatusCode)
	}

	var got core.Route
	for _, r := range routes.AllRoutes(s) {
		if r.Match == "room=42" {
			got = r
			break
		}
	}
	if got.ID == 0 || got.Target != "world/sub" {
		t.Fatalf("route not stored: %+v", routes.AllRoutes(s))
	}

	delURL := srv.URL + "/dash/routes/" + strconv.FormatInt(got.ID, 10) + "/delete"
	req, _ = http.NewRequest("POST", delURL, nil)
	req.Header.Set("X-User-Sub", "alice@x")
	resp, err = noFollow().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("delete status = %d", resp.StatusCode)
	}
	for _, r := range routes.AllRoutes(s) {
		if r.ID == got.ID {
			t.Errorf("route %d still present after delete", got.ID)
		}
	}
}

// TestDash_RouteCreate_DenyNonAdmin: requireAdmin gates the POST.
func TestDash_RouteCreate_DenyNonAdmin(t *testing.T) {
	srv, _, _ := newRWDashServer(t)
	form := url.Values{"seq": {"0"}, "match": {"room=1"}, "target": {"world/sub"}}
	req, _ := http.NewRequest("POST", srv.URL+"/dash/routes/",
		strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-User-Sub", "stranger@x")
	resp, err := noFollow().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("status = %d, want 403", resp.StatusCode)
	}
}

// TestDash_NestedFolderRouting: multi-segment folders (corp/eng/sre)
// address the settings + delete handlers via literal nested paths.
// Pre-fix, Go's single-segment {folder} let them fall through to the
// list handler and silently 200 the wrong page.
func TestDash_NestedFolderRouting(t *testing.T) {
	srv, inst, groupsDir := newRWDashServer(t)
	s := inst.Store
	coreDir := filepath.Join(inst.Tmp, "packages", "core")
	if err := os.MkdirAll(coreDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(coreDir, "arizuko.yml"), []byte("name: core\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := routd.OpenOver(s.Obj()).PutInstalledPackage(routd.InstalledPackage{Name: "core", Manifest: map[string][]string{"skill": {}}}); err != nil {
		t.Fatal(err)
	}
	if err := acl.AddACLRow(s, core.ACLRow{
		Principal: "alice@x", Action: "admin", Scope: "**", Effect: "allow",
	}, ""); err != nil {
		t.Fatal(err)
	}
	folder := "corp/eng/sre"
	if err := groups.PutGroupRow(s, core.Group{Folder: folder, AddedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(groupsDir, folder), 0o755); err != nil {
		t.Fatal(err)
	}

	// Settings GET must render the settings page, not the groups list.
	req, _ := http.NewRequest("GET", srv.URL+"/dash/groups/"+folder+"/settings", nil)
	req.Header.Set("X-User-Sub", "alice@x")
	resp, err := noFollow().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("settings GET status = %d", resp.StatusCode)
	}
	if !strings.Contains(string(body), "observe_window_messages") {
		t.Errorf("settings page not rendered for nested folder; got list/other page")
	}

	// The delete alias must reach the handler for a nested folder: it answers
	// 409 with the host command and removes nothing.
	req, _ = http.NewRequest("POST", srv.URL+"/dash/groups/"+folder+"/delete", nil)
	req.Header.Set("X-User-Sub", "alice@x")
	resp, err = noFollow().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("nested delete status = %d, want 409", resp.StatusCode)
	}
	if _, ok := groups.AllGroups(s)[folder]; !ok {
		t.Errorf("nested group row was removed")
	}
}

// TestDash_GrantsView: admin GETs the grants page, sees the row.
func TestDash_GrantsView(t *testing.T) {
	srv, inst, _ := newRWDashServer(t)
	s := inst.Store
	if err := acl.AddACLRow(s, core.ACLRow{
		Principal: "alice@x", Action: "admin", Scope: "**", Effect: "allow",
	}, ""); err != nil {
		t.Fatal(err)
	}
	folder := "world"
	// Seed a grant row for this folder.
	if err := acl.AddACLRow(s, core.ACLRow{
		Principal: "bob@x", Action: "mcp:send", Scope: folder, Effect: "allow",
	}, ""); err != nil {
		t.Fatal(err)
	}

	req, _ := http.NewRequest("GET", srv.URL+"/dash/groups/"+folder+"/grants", nil)
	req.Header.Set("X-User-Sub", "alice@x")
	resp, err := noFollow().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET grants status = %d", resp.StatusCode)
	}
}

// TestDash_GrantAdd: admin adds a grant, it appears at the folder's scope.
func TestDash_GrantAdd(t *testing.T) {
	srv, inst, _ := newRWDashServer(t)
	s := inst.Store
	if err := acl.AddACLRow(s, core.ACLRow{
		Principal: "alice@x", Action: "admin", Scope: "**", Effect: "allow", GrantOption: true,
	}, ""); err != nil {
		t.Fatal(err)
	}
	folder := "world"

	form := url.Values{
		"principal": {"carol@x"},
		"action":    {"mcp:reply"},
		"effect":    {"allow"},
		"params":    {""},
		"scope":     {folder},
	}
	req, _ := http.NewRequest("POST", srv.URL+"/dash/groups/"+folder+"/grants",
		strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-User-Sub", "alice@x")
	resp, err := noFollow().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("add grant status = %d", resp.StatusCode)
	}

	rows, err := aclAtScope(s, folder)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range rows {
		if r.Principal == "carol@x" && r.Action == "mcp:reply" {
			found = true
		}
	}
	if !found {
		t.Errorf("grant row not found after add; rows: %+v", rows)
	}
}

// TestDash_GrantRevoke: admin adds then revokes a grant.
func TestDash_GrantRevoke(t *testing.T) {
	srv, inst, _ := newRWDashServer(t)
	s := inst.Store
	if err := acl.AddACLRow(s, core.ACLRow{
		Principal: "alice@x", Action: "admin", Scope: "**", Effect: "allow", GrantOption: true,
	}, ""); err != nil {
		t.Fatal(err)
	}
	folder := "world"
	if err := acl.AddACLRow(s, core.ACLRow{
		Principal: "dave@x", Action: "mcp:send", Scope: folder, Effect: "allow",
	}, ""); err != nil {
		t.Fatal(err)
	}

	form := url.Values{
		"principal": {"dave@x"},
		"action":    {"mcp:send"},
		"scope":     {folder},
		"effect":    {"allow"},
		"params":    {""},
		"predicate": {""},
	}
	req, _ := http.NewRequest("POST", srv.URL+"/dash/groups/"+folder+"/grants/revoke",
		strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-User-Sub", "alice@x")
	resp, err := noFollow().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("revoke status = %d", resp.StatusCode)
	}

	rows, err := aclAtScope(s, folder)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Principal == "dave@x" && r.Action == "mcp:send" {
			t.Errorf("grant still present after revoke")
		}
	}
}

// The page offers the row that is stored: a world owner's grant is scoped
// `<folder>/**`, and a row the caller holds no authority over is refused.
func TestDash_GrantRevokeNamesTheRowsOwnScope(t *testing.T) {
	srv, inst, _ := newRWDashServer(t)
	s := inst.Store
	for _, row := range []core.ACLRow{
		{Principal: "alice@x", Action: "admin", Scope: "world/**", Effect: "allow", GrantOption: true},
		{Principal: "alice@x", Action: "admin", Scope: "world", Effect: "allow", GrantOption: true},
		{Principal: "dave@x", Action: "mcp:send", Scope: "world/**", Effect: "allow"},
		{Principal: "dave@x", Action: "mcp:send", Scope: "other", Effect: "allow"},
	} {
		if err := acl.AddACLRow(s, row, ""); err != nil {
			t.Fatal(err)
		}
	}
	revoke := func(scope string) int {
		t.Helper()
		form := url.Values{"principal": {"dave@x"}, "action": {"mcp:send"}, "effect": {"allow"}, "scope": {scope}}
		req, _ := http.NewRequest("POST", srv.URL+"/dash/groups/world/grants/revoke", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-User-Sub", "alice@x")
		resp, err := noFollow().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if got := revoke("world/**"); got != http.StatusSeeOther {
		t.Errorf("revoke of the world row = %d, want 303", got)
	}
	if got := revoke("other"); got != http.StatusForbidden {
		t.Errorf("revoke outside the caller's folders = %d, want 403", got)
	}
	rows, err := acl.ListACL(s, "dave@x")
	if err != nil || len(rows) != 1 || rows[0].Scope != "other" {
		t.Errorf("rows left = %+v, %v; want only the one on other", rows, err)
	}
}

// TestDash_GrantAdd_DenyNonAdmin: non-admin cannot add grants.
func TestDash_GrantAdd_DenyNonAdmin(t *testing.T) {
	srv, _, _ := newRWDashServer(t)
	form := url.Values{"principal": {"x"}, "action": {"mcp:send"}}
	req, _ := http.NewRequest("POST", srv.URL+"/dash/groups/world/grants",
		strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-User-Sub", "stranger@x")
	resp, err := noFollow().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("status = %d, want 403", resp.StatusCode)
	}
}

// TestDash_TaskCreate: admin creates a task, then views the detail page.
func TestDash_TaskCreate(t *testing.T) {
	srv, inst, _ := newRWDashServer(t)
	s := inst.Store
	if err := acl.AddACLRow(s, core.ACLRow{
		Principal: "alice@x", Action: "admin", Scope: "**", Effect: "allow",
	}, ""); err != nil {
		t.Fatal(err)
	}

	form := url.Values{
		"owner":    {"alice"},
		"chat_jid": {"alice@s.whatsapp.net"},
		"prompt":   {"say hello"},
		"cron":     {"0 9 * * *"},
	}
	req, _ := http.NewRequest("POST", srv.URL+"/dash/tasks/",
		strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-User-Sub", "alice@x")
	resp, err := noFollow().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create status = %d, want 303", resp.StatusCode)
	}
	loc := resp.Header.Get("Location")
	if !strings.HasPrefix(loc, "/dash/tasks/t-") {
		t.Fatalf("redirect to %q; expected /dash/tasks/t-<id>", loc)
	}

	// Fetch the detail page (direct httptest call to avoid redirect loop).
	d := &dash{routd: inst.Store.Obj(), routdURL: stubRoutd(t, inst.Store.Obj()),
		groupsDir: filepath.Join(inst.Tmp, "groups")}
	mux := http.NewServeMux()
	d.registerRoutes(mux)
	taskID := strings.TrimPrefix(loc, "/dash/tasks/")
	detailReq := asOperator(httptest.NewRequest("GET", "/dash/tasks/"+taskID, nil))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, detailReq)
	if w.Code != http.StatusOK {
		t.Fatalf("detail status = %d", w.Code)
	}
	bs := w.Body.String()
	for _, want := range []string{"say hello", "0 9 * * *", "alice", "active"} {
		if !strings.Contains(bs, want) {
			t.Errorf("detail missing %q", want)
		}
	}
}

// TestDash_TaskPauseResume: admin pauses then resumes a task.
func TestDash_TaskPauseResume(t *testing.T) {
	srv, inst, _ := newRWDashServer(t)
	s := inst.Store
	if err := acl.AddACLRow(s, core.ACLRow{
		Principal: "alice@x", Action: "admin", Scope: "**", Effect: "allow",
	}, ""); err != nil {
		t.Fatal(err)
	}
	seedScheduledTask(t, inst.Store.Obj(), core.Task{
		ID: "t1", Owner: "alice", ChatJID: "alice@s.whatsapp.net", Prompt: "ping",
		Cron: "* * * * *", Status: "active",
	})

	post := func(path string) int {
		req, _ := http.NewRequest("POST", srv.URL+path, nil)
		req.Header.Set("X-User-Sub", "alice@x")
		resp, err := noFollow().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}

	if code := post("/dash/tasks/t1/pause"); code != http.StatusSeeOther {
		t.Errorf("pause: status = %d, want 303", code)
	}
	if status := statusOf(t, inst.Store.Obj(), "t1"); status != "paused" {
		t.Errorf("after pause: status = %q, want paused", status)
	}

	if code := post("/dash/tasks/t1/resume"); code != http.StatusSeeOther {
		t.Errorf("resume: status = %d, want 303", code)
	}
	if status := statusOf(t, inst.Store.Obj(), "t1"); status != "active" {
		t.Errorf("after resume: status = %q, want active", status)
	}
}

// TestDash_TaskCancel: admin cancels a task.
func TestDash_TaskCancel(t *testing.T) {
	srv, inst, _ := newRWDashServer(t)
	s := inst.Store
	if err := acl.AddACLRow(s, core.ACLRow{
		Principal: "alice@x", Action: "admin", Scope: "**", Effect: "allow",
	}, ""); err != nil {
		t.Fatal(err)
	}
	seedScheduledTask(t, inst.Store.Obj(), core.Task{
		ID: "t2", Owner: "alice", ChatJID: "alice@s.whatsapp.net", Prompt: "ping",
		Cron: "* * * * *", Status: "active",
	})

	req, _ := http.NewRequest("POST", srv.URL+"/dash/tasks/t2/cancel", nil)
	req.Header.Set("X-User-Sub", "alice@x")
	resp, err := noFollow().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Errorf("cancel: status = %d, want 303", resp.StatusCode)
	}
	if status := statusOf(t, inst.Store.Obj(), "t2"); status != "cancelled" {
		t.Errorf("after cancel: status = %q, want cancelled", status)
	}
}

// TestDash_TaskAction_DenyNonAdmin: non-admin cannot pause a task.
func TestDash_TaskAction_DenyNonAdmin(t *testing.T) {
	srv, inst, _ := newRWDashServer(t)
	seedScheduledTask(t, inst.Store.Obj(), core.Task{
		ID: "t3", Owner: "alice", ChatJID: "alice@s.whatsapp.net", Prompt: "ping",
		Cron: "* * * * *", Status: "active",
	})

	req, _ := http.NewRequest("POST", srv.URL+"/dash/tasks/t3/pause", nil)
	req.Header.Set("X-User-Sub", "stranger@x")
	resp, err := noFollow().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("status = %d, want 403", resp.StatusCode)
	}
}

// TestDash_TaskDetail_RunLogs: seed task + run logs, verify they appear.
func TestDash_TaskDetail_RunLogs(t *testing.T) {
	_, inst, _ := newRWDashServer(t)
	seedScheduledTask(t, inst.Store.Obj(), core.Task{
		ID: "t4", Owner: "bob", ChatJID: "bob@s.whatsapp.net", Prompt: "daily report",
		Cron: "0 8 * * *", Status: "active",
	})
	for i := range 3 {
		if err := tasks.RecordTaskRun(store.NewOver(inst.Store.Obj()), tasks.TaskRunLog{
			TaskID: "t4", DurationMS: int64((i + 1) * 100), Status: "ok",
		}); err != nil {
			t.Fatal(err)
		}
	}

	d := &dash{routd: inst.Store.Obj(), routdURL: stubRoutd(t, inst.Store.Obj()),
		groupsDir: filepath.Join(inst.Tmp, "groups")}
	mux := http.NewServeMux()
	d.registerRoutes(mux)
	req := asOperator(httptest.NewRequest("GET", "/dash/tasks/t4", nil))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	bs := w.Body.String()
	for _, want := range []string{"daily report", "0 8 * * *", "bob", "100 ms", "Run history"} {
		if !strings.Contains(bs, want) {
			t.Errorf("detail page missing %q", want)
		}
	}
}

// TestDash_TasksPage_PromptColumn: tasks list page includes Prompt column.
func TestDash_TasksPage_PromptColumn(t *testing.T) {
	_, inst, _ := newRWDashServer(t)
	seedScheduledTask(t, inst.Store.Obj(), core.Task{
		ID: "t5", Owner: "carol", ChatJID: "carol@s.whatsapp.net", Prompt: "send summary",
		Cron: "0 7 * * *", Status: "active",
	})

	d := &dash{routd: inst.Store.Obj(), routdURL: stubRoutd(t, inst.Store.Obj()),
		groupsDir: filepath.Join(inst.Tmp, "groups")}
	mux := http.NewServeMux()
	d.registerRoutes(mux)
	req := asOperator(httptest.NewRequest("GET", "/dash/tasks/", nil))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	bs := w.Body.String()
	if !strings.Contains(bs, "Prompt") {
		t.Errorf("tasks page missing Prompt column header")
	}
	if !strings.Contains(bs, "send summary") {
		t.Errorf("tasks page missing prompt text")
	}
}

// TestDash_GrantAdd_DelegatesSubsetOfHeld (BUGS L658): an admin of a folder who
// holds no grant option on the row may not hand it on; the write passes
// auth.Delegate like the MCP and REST faces.
func TestDash_GrantAdd_DelegatesSubsetOfHeld(t *testing.T) {
	srv, inst, _ := newRWDashServer(t)
	s := inst.Store
	if err := acl.AddACLRow(s, core.ACLRow{
		Principal: "alice@x", Action: "admin", Scope: "world", Effect: "allow",
	}, ""); err != nil {
		t.Fatal(err)
	}
	form := url.Values{"principal": {"carol@x"}, "action": {"mcp:reply"}, "scope": {"world"}}
	req, _ := http.NewRequest("POST", srv.URL+"/dash/groups/world/grants",
		strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-User-Sub", "alice@x")
	resp, err := noFollow().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("grant of an unheld row = %d, want 403", resp.StatusCode)
	}
	rows, err := aclAtScope(s, "world")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Principal == "carol@x" {
			t.Fatalf("refused grant still wrote %+v", r)
		}
	}
}
