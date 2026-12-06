package main

// Cross-tenant isolation tests for the folder-scoped READ mode ("each agent
// owns its dashboard"). A bug here leaks one tenant's data to another, so every
// assertion below is a hard isolation guarantee:
//
//   - operator (`**`)  → full instance view (no feature drop).
//   - alice (admin on corp/eng/**) → sees corp/eng AND its subtree corp/eng/sre,
//     never corp/sales. The `/**` is load-bearing: a bare `corp/eng` grant
//     covers that one folder, so it would NOT reach corp/eng/sre.
//   - bob (admin on corp/sales) → sees corp/sales only, never corp/eng.
//
// Identity arrives via the proxyd-signed X-User-Groups header (= the caller's
// store.UserScopes at sign time); these tests stamp it directly.

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/routd"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/tasks"
	"github.com/kronael/arizuko/tests/testutils"
)

const (
	folderEng = "corp/eng"
	folderSre = "corp/eng/sre"
	// alice manages the eng SUBTREE, so her grant says so. A bare `corp/eng`
	// scope covers `corp/eng` and nothing under it — containment is the glob,
	// never a prefix walk in the reader (5/33-paths-roles decision 8).
	folderEngTree = folderEng + "/**"
	folderSales   = "corp/sales"
)

// isoEnv builds a dash server seeded with two tenants + a subfolder, and the
// ACL rows that back the three personas. Returns the mux for direct requests.
func isoEnv(t *testing.T) (*http.ServeMux, *testutils.Inst) {
	t.Helper()
	_, inst, _ := newRWDashServer(t)
	mux := http.NewServeMux()
	// routdURL: dashd's pages read through routd's /v1 now (dashd/README.md), so the
	// isolation tests need something serving the rows they seed. Production
	// always has a routdURL; a dash without one is not a state that occurs.
	(&dash{routd: inst.Store.Obj(), groupsDir: inst.Tmp,
		routdURL: stubRoutd(t, inst.Store.Obj())}).registerRoutes(mux)

	now := time.Now()
	for _, f := range []string{"corp", folderEng, folderSre, folderSales} {
		if err := groups.PutGroupRow(inst.Store, core.Group{Folder: f, AddedAt: now}); err != nil {
			t.Fatalf("seed group %s: %v", f, err)
		}
	}
	// Persona grants. proxyd would sign these into X-User-Groups; the tests set
	// the header explicitly, but the grants also back the requireAdmin writes and
	// the UserScopes fallback.
	for _, g := range []core.ACLRow{
		{Principal: "op@x", Action: "admin", Scope: "**", Effect: "allow"},
		{Principal: "alice@x", Action: "admin", Scope: folderEngTree, Effect: "allow"},
		{Principal: "bob@x", Action: "admin", Scope: folderSales, Effect: "allow"},
	} {
		if err := acl.AddACLRow(inst.Store, g, ""); err != nil {
			t.Fatalf("seed acl %+v: %v", g, err)
		}
	}
	return mux, inst
}

// as stamps a persona's signed identity onto a request: X-User-Sub + the
// X-User-Groups the persona holds (what proxyd would sign).
func as(r *http.Request, sub string, groups ...string) *http.Request {
	r.Header.Set("X-User-Sub", sub)
	b := strings.Builder{}
	b.WriteByte('[')
	for i, g := range groups {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('"')
		b.WriteString(g)
		b.WriteByte('"')
	}
	b.WriteByte(']')
	r.Header.Set("X-User-Groups", b.String())
	return r
}

func get(t *testing.T, mux *http.ServeMux, r *http.Request) (int, string) {
	t.Helper()
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

func TestGroupSettingsAgentFilesNestedFolder(t *testing.T) {
	d, db := splitAdminDash(t, "alice@x")
	seedFolder(t, db, "corp/eng/sre")
	coreDir := filepath.Join(filepath.Dir(d.groupsDir), "packages", "core")
	if err := os.MkdirAll(coreDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(coreDir, "arizuko.yml"), []byte("name: core\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := routd.OpenOver(db).PutInstalledPackage(routd.InstalledPackage{Name: "core", Manifest: map[string][]string{"skill": {}}}); err != nil {
		t.Fatal(err)
	}
	code, body := get(t, newMux(d), as(httptest.NewRequest("GET", "/dash/groups/corp/eng/sre/settings", nil), "alice@x", "**"))
	if code != http.StatusOK {
		t.Fatalf("settings status = %d: %s", code, body)
	}
	if i := strings.Index(body, `<div class="banner-err">`); i >= 0 {
		t.Fatalf("settings error: %s", body[i:])
	}
	for _, want := range []string{
		`<a href="/dav/corp%2Feng%2Fsre/SYSTEM.md" target="_blank">SYSTEM.md</a> — instructions read on every turn`,
		`<a href="/dav/corp%2Feng%2Fsre/CLAUDE.md" target="_blank">CLAUDE.md</a> — group policy and metadata`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("settings missing %q", want)
		}
	}
}

//  1. alice's /dash/groups shows corp/eng AND corp/eng/sre (subtree inclusion),
//     NOT corp/sales (cross-tenant exclusion).
func TestIso_Groups_AliceSeesSubtreeNotSales(t *testing.T) {
	mux, _ := isoEnv(t)
	code, body := get(t, mux, as(httptest.NewRequest("GET", "/dash/groups/", nil), "alice@x", folderEngTree))
	if code != 200 {
		t.Fatalf("status = %d", code)
	}
	mustContain(t, body, folderEng, "alice must see her own folder")
	mustContain(t, body, folderSre, "alice must see her subtree (corp/eng/sre)")
	mustNotContain(t, body, folderSales, "alice MUST NOT see corp/sales")
}

// 2a. Routes: alice sees a route targeting corp/eng[/sre], not corp/sales.
func TestIso_Routes_AliceScoped(t *testing.T) {
	mux, inst := isoEnv(t)
	for _, rt := range []core.Route{
		{Seq: 1, Match: "room=eng", Target: folderEng},
		{Seq: 2, Match: "room=sre", Target: folderSre},
		{Seq: 3, Match: "room=sales", Target: folderSales},
	} {
		if _, err := routes.AddRoute(inst.Store, rt); err != nil {
			t.Fatal(err)
		}
	}
	code, body := get(t, mux, as(httptest.NewRequest("GET", "/dash/routes/", nil), "alice@x", folderEngTree))
	if code != 200 {
		t.Fatalf("status = %d", code)
	}
	mustContain(t, body, "room=eng", "alice sees the corp/eng route")
	mustContain(t, body, "room=sre", "alice sees the corp/eng/sre route (subtree)")
	mustNotContain(t, body, "room=sales", "alice MUST NOT see the corp/sales route")
}

// 2b. Tasks: alice sees tasks owned by corp/eng[/sre], not corp/sales.
func TestIso_Tasks_AliceScoped(t *testing.T) {
	mux, inst := isoEnv(t)
	seedTask(t, inst, "task-eng", folderEng)
	seedTask(t, inst, "task-sre", folderSre)
	seedTask(t, inst, "task-sales", folderSales)

	code, body := get(t, mux, as(httptest.NewRequest("GET", "/dash/tasks/", nil), "alice@x", folderEngTree))
	if code != 200 {
		t.Fatalf("status = %d", code)
	}
	mustContain(t, body, "task-eng", "alice sees her own task")
	mustContain(t, body, "task-sre", "alice sees her subtree task")
	mustNotContain(t, body, "task-sales", "alice MUST NOT see corp/sales task")

	// The partial (htmx refresh) must enforce the same scope.
	code, body = get(t, mux, as(httptest.NewRequest("GET", "/dash/tasks/x/list", nil), "alice@x", folderEngTree))
	if code != 200 {
		t.Fatalf("partial status = %d", code)
	}
	mustNotContain(t, body, "task-sales", "tasks partial MUST NOT leak corp/sales task")
}

// 2c. Activity: alice sees messages in corp/eng[/sre] chats, not corp/sales.
func TestIso_Activity_AliceScoped(t *testing.T) {
	mux, inst := isoEnv(t)
	seedMsg(t, inst, "m-eng", "web:"+folderEng, "ENG-MARKER")
	seedMsg(t, inst, "m-sre", "web:"+folderSre, "SRE-MARKER")
	seedMsg(t, inst, "m-sales", "web:"+folderSales, "SALES-MARKER")

	code, body := get(t, mux, as(httptest.NewRequest("GET", "/dash/activity/", nil), "alice@x", folderEngTree))
	if code != 200 {
		t.Fatalf("status = %d", code)
	}
	mustContain(t, body, "ENG-MARKER", "alice sees corp/eng activity")
	mustContain(t, body, "SRE-MARKER", "alice sees corp/eng/sre activity (subtree)")
	mustNotContain(t, body, "SALES-MARKER", "alice MUST NOT see corp/sales activity")

	code, body = get(t, mux, as(httptest.NewRequest("GET", "/dash/activity/x/recent", nil), "alice@x", folderEngTree))
	if code != 200 {
		t.Fatalf("partial status = %d", code)
	}
	mustNotContain(t, body, "SALES-MARKER", "activity partial MUST NOT leak corp/sales")
}

// 2d. Memory picker: alice's dropdown lists corp/eng[/sre], not corp/sales.
func TestIso_Memory_AlicePickerScoped(t *testing.T) {
	mux, _ := isoEnv(t)
	code, body := get(t, mux, as(httptest.NewRequest("GET", "/dash/memory/", nil), "alice@x", folderEngTree))
	if code != 200 {
		t.Fatalf("status = %d", code)
	}
	mustContain(t, body, `value="`+folderEng+`"`, "alice's picker lists corp/eng")
	mustContain(t, body, `value="`+folderSre+`"`, "alice's picker lists corp/eng/sre")
	mustNotContain(t, body, `value="`+folderSales+`"`, "alice's picker MUST NOT list corp/sales")
}

//  3. Per-folder GETs into corp/sales are 403 for alice (settings/grants/tokens/
//     tools/task-detail).
func TestIso_PerFolderGET_AliceForbiddenOnSales(t *testing.T) {
	mux, inst := isoEnv(t)
	seedTask(t, inst, "task-sales", folderSales)

	cases := []struct{ name, path string }{
		{"settings", "/dash/groups/corp/sales/settings"},
		{"grants", "/dash/groups/corp/sales/grants"},
		{"tools", "/dash/groups/corp/sales/tools"},
		{"tokens", "/dash/tokens/corp%2Fsales/"},
		{"task-detail", "/dash/tasks/task-sales"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, _ := get(t, mux, as(httptest.NewRequest("GET", c.path, nil), "alice@x", folderEngTree))
			if code != http.StatusForbidden {
				t.Errorf("GET %s as alice = %d, want 403 (cross-tenant leak)", c.path, code)
			}
		})
	}

	// Sanity: alice's OWN subtree is reachable (not 403).
	code, _ := get(t, mux, as(httptest.NewRequest("GET", "/dash/groups/corp/eng/sre/settings", nil), "alice@x", folderEngTree))
	if code != 200 {
		t.Errorf("GET own subtree settings = %d, want 200", code)
	}
}

//  4. Instance-wide sections (invites, channels) are 403 for non-operators, and
//     the invites nav link is hidden.
func TestIso_InstanceWide_AliceForbidden(t *testing.T) {
	mux, _ := isoEnv(t)
	for _, path := range []string{"/dash/invites/", "/dash/channels/whatsapp/pair"} {
		code, _ := get(t, mux, as(httptest.NewRequest("GET", path, nil), "alice@x", folderEngTree))
		if code != http.StatusForbidden {
			t.Errorf("GET %s as alice = %d, want 403", path, code)
		}
	}
	// Nav on a scoped page omits the operator-only invites link for alice.
	_, body := get(t, mux, as(httptest.NewRequest("GET", "/dash/groups/", nil), "alice@x", folderEngTree))
	mustNotContain(t, body, `href="/dash/invites/"`, "non-operator nav MUST NOT show invites link")
	mustContain(t, body, `href="/dash/groups/"`, "scoped links stay in nav")
}

//  5. Operator keeps the full view — all folders + invites + channels (no
//     feature drop).
func TestIso_Operator_FullView(t *testing.T) {
	mux, inst := isoEnv(t)
	for _, rt := range []core.Route{
		{Seq: 1, Match: "room=eng", Target: folderEng},
		{Seq: 3, Match: "room=sales", Target: folderSales},
	} {
		if _, err := routes.AddRoute(inst.Store, rt); err != nil {
			t.Fatal(err)
		}
	}
	seedTask(t, inst, "task-eng", folderEng)
	seedTask(t, inst, "task-sales", folderSales)

	_, body := get(t, mux, as(httptest.NewRequest("GET", "/dash/groups/", nil), "op@x", "**"))
	mustContain(t, body, folderEng, "operator sees corp/eng")
	mustContain(t, body, folderSales, "operator sees corp/sales")

	_, body = get(t, mux, as(httptest.NewRequest("GET", "/dash/routes/", nil), "op@x", "**"))
	mustContain(t, body, "room=eng", "operator sees eng route")
	mustContain(t, body, "room=sales", "operator sees sales route")

	_, body = get(t, mux, as(httptest.NewRequest("GET", "/dash/tasks/", nil), "op@x", "**"))
	mustContain(t, body, "task-eng", "operator sees eng task")
	mustContain(t, body, "task-sales", "operator sees sales task")

	code, _ := get(t, mux, as(httptest.NewRequest("GET", "/dash/invites/", nil), "op@x", "**"))
	if code != 200 {
		t.Errorf("operator invites = %d, want 200", code)
	}
	code, _ = get(t, mux, as(httptest.NewRequest("GET", "/dash/channels/whatsapp/pair", nil), "op@x", "**"))
	if code != 200 {
		t.Errorf("operator channels = %d, want 200", code)
	}
	_, body = get(t, mux, as(httptest.NewRequest("GET", "/dash/groups/", nil), "op@x", "**"))
	mustContain(t, body, `href="/dash/invites/"`, "operator nav shows invites link")

	code, _ = get(t, mux, as(httptest.NewRequest("GET", "/dash/groups/corp/sales/settings", nil), "op@x", "**"))
	if code != 200 {
		t.Errorf("operator corp/sales settings = %d, want 200", code)
	}
}

// 6. bob sees corp/sales only, never corp/eng (symmetric to alice).
func TestIso_Bob_SeesSalesNotEng(t *testing.T) {
	mux, inst := isoEnv(t)
	for _, rt := range []core.Route{
		{Seq: 1, Match: "room=eng", Target: folderEng},
		{Seq: 3, Match: "room=sales", Target: folderSales},
	} {
		if _, err := routes.AddRoute(inst.Store, rt); err != nil {
			t.Fatal(err)
		}
	}
	seedTask(t, inst, "task-eng", folderEng)
	seedTask(t, inst, "task-sales", folderSales)

	_, body := get(t, mux, as(httptest.NewRequest("GET", "/dash/groups/", nil), "bob@x", folderSales))
	mustContain(t, body, folderSales, "bob sees corp/sales")
	mustNotContain(t, body, folderEng, "bob MUST NOT see corp/eng")

	_, body = get(t, mux, as(httptest.NewRequest("GET", "/dash/routes/", nil), "bob@x", folderSales))
	mustContain(t, body, "room=sales", "bob sees sales route")
	mustNotContain(t, body, "room=eng", "bob MUST NOT see eng route")

	_, body = get(t, mux, as(httptest.NewRequest("GET", "/dash/tasks/", nil), "bob@x", folderSales))
	mustContain(t, body, "task-sales", "bob sees sales task")
	mustNotContain(t, body, "task-eng", "bob MUST NOT see eng task")

	// bob is 403 on corp/eng per-folder GET.
	code, _ := get(t, mux, as(httptest.NewRequest("GET", "/dash/groups/corp/eng/settings", nil), "bob@x", folderSales))
	if code != http.StatusForbidden {
		t.Errorf("bob GET corp/eng/settings = %d, want 403", code)
	}
}

//  7. Portal dot-counts (countVisible* on authz.go) MUST scope to the caller.
//     A non-operator's group/errored-chat/failed-task counts include only their
//     own subtree; a bug in the per-row visible() filter leaks other tenants'
//     totals onto the landing page (alice would see "3 errored" when 2 are
//     sales'). Operator gets the raw COUNT(*).
func TestIso_PortalCounts_Scoped(t *testing.T) {
	_, inst := isoEnv(t)
	d := &dash{routd: inst.Store.Obj(), routdURL: stubRoutd(t, inst.Store.Obj())}

	// Errored chats: one per tenant + a JID with no resolvable folder.
	for _, m := range []struct{ id, jid string }{
		{"e-eng", "web:" + folderEng},
		{"e-sre", "web:" + folderSre},
		{"e-sales", "web:" + folderSales},
		{"e-orphan", "tel:99999"}, // no route → jidFolder "" → invisible to non-op
	} {
		if err := chats.MarkChatErrored(store.NewOver(inst.Store.Obj()), m.jid); err != nil {
			t.Fatal(err)
		}
	}
	// Failed task runs in the last day: one per tenant.
	for _, ft := range []struct{ taskID, owner string }{
		{"ft-eng", folderEng}, {"ft-sre", folderSre}, {"ft-sales", folderSales},
	} {
		seedTask(t, inst, ft.taskID, ft.owner)
		if err := tasks.RecordTaskRun(store.NewOver(inst.Store.Obj()), tasks.TaskRunLog{
			TaskID: ft.taskID, Status: "error",
		}); err != nil {
			t.Fatal(err)
		}
	}

	alice := testPolicy(t, inst.Store.Obj(), "alice@x")
	op := testPolicy(t, inst.Store.Obj(), "op@x")
	// alice: corp/eng + corp/eng/sre groups (NOT corp, corp/sales).
	if n := d.countVisibleGroups(alice); n != 2 {
		t.Errorf("countVisibleGroups(alice) = %d, want 2 (eng+sre)", n)
	}
	// alice: eng + sre errored chats; sales + orphan excluded.
	if n := d.countVisibleErroredChats(alice); n != 2 {
		t.Errorf("countVisibleErroredChats(alice) = %d, want 2 (eng+sre)", n)
	}
	// alice: eng + sre failed tasks; sales excluded.
	if n := d.countVisibleFailedTasks(alice); n != 2 {
		t.Errorf("countVisibleFailedTasks(alice) = %d, want 2 (eng+sre)", n)
	}

	// Operator: raw totals across all tenants (incl. the orphan errored chat).
	if n := d.countVisibleGroups(op); n != 4 {
		t.Errorf("countVisibleGroups(op) = %d, want 4 (corp+eng+sre+sales)", n)
	}
	if n := d.countVisibleErroredChats(op); n != 3 {
		t.Errorf("countVisibleErroredChats(op) = %d, want 3", n)
	}
	if n := d.countVisibleFailedTasks(op); n != 3 {
		t.Errorf("countVisibleFailedTasks(op) = %d, want 3", n)
	}
}

func TestIso_InteractDenyHidesPageRowAndCount(t *testing.T) {
	mux, inst := isoEnv(t)
	d := &dash{routd: inst.Store.Obj()}
	if err := acl.AddACLRow(inst.Store, core.ACLRow{
		Principal: "reader@x", Action: "interact", Scope: folderEngTree, Effect: "allow",
	}, ""); err != nil {
		t.Fatal(err)
	}
	for _, sub := range []string{"reader@x", "op@x"} {
		if err := acl.AddACLRow(inst.Store, core.ACLRow{
			Principal: sub, Action: "interact", Scope: folderSre, Effect: "deny",
		}, ""); err != nil {
			t.Fatal(err)
		}
		r := as(httptest.NewRequest("GET", "/dash/", nil), sub)
		w := httptest.NewRecorder()
		if d.requireVisible(w, r, folderSre) || w.Code != http.StatusForbidden {
			t.Errorf("%s: denied page status = %d", sub, w.Code)
		}
		p := testPolicy(t, inst.Store.Obj(), sub)
		want := 1
		if sub == "op@x" {
			want = 3
		}
		if n := d.countVisibleGroups(p); n != want {
			t.Errorf("%s: group count = %d, want %d", sub, n, want)
		}
		code, body := get(t, mux, as(httptest.NewRequest("GET", "/dash/groups/", nil), sub))
		if code != http.StatusOK || strings.Contains(body, folderSre) {
			t.Errorf("%s: denied group row visible, status %d", sub, code)
		}
	}
}

// visible() unit coverage: containment comes from the grant's glob, never from
// a prefix walk in dashd. Independent of HTTP wiring.
func TestIso_VisiblePredicate(t *testing.T) {
	db := routdDB(t)
	cases := []struct {
		name    string
		allowed []string
		folder  string
		want    bool
	}{
		{"subtree grant, own folder", []string{folderEngTree}, folderEng, true},
		{"subtree grant, child", []string{folderEngTree}, folderSre, true},
		{"subtree grant, sibling tenant", []string{folderEngTree}, folderSales, false},
		{"subtree grant, parent", []string{folderEngTree}, "corp", false},
		{"subtree grant, prefix-but-not-subtree", []string{folderEngTree}, "corp/england", false},
		{"subtree grant, empty folder", []string{folderEngTree}, "", false},

		// The rule dashd's deleted prefix loop broke: a bare folder scope is
		// ONE folder. Grant `corp/eng/**` if you mean the subtree.
		{"exact grant, own folder", []string{folderEng}, folderEng, true},
		{"exact grant does NOT reach child", []string{folderEng}, folderSre, false},
		{"child grant does NOT reach parent", []string{folderSre}, folderEng, false},

		{"direct-children glob, child", []string{"corp/*"}, folderEng, true},
		{"direct-children glob, grandchild", []string{"corp/*"}, folderSre, false},

		{"operator glob covers everything", []string{"**"}, folderSre, true},
		{"no grants", nil, folderEng, false},
	}
	for _, c := range cases {
		for _, scope := range c.allowed {
			seedGrant(t, db, core.ACLRow{Principal: c.name, Action: "interact", Scope: scope, Effect: "allow"})
		}
		if got := visible(testPolicy(t, db, c.name), c.folder); got != c.want {
			t.Errorf("%s: visible(%v, false, %q) = %v, want %v",
				c.name, c.allowed, c.folder, got, c.want)
		}
	}
	// Operator sees everything regardless of allowed set.
	if !visible(testPolicy(t, db, "op@x"), folderSales) {
		t.Error("operator must see any folder")
	}
}

// --- seed + assert helpers ---

func seedTask(t *testing.T, inst *testutils.Inst, id, owner string) {
	t.Helper()
	seedScheduledTask(t, inst.Store.Obj(), core.Task{
		ID: id, Owner: owner, ChatJID: "web:" + owner, Prompt: "p",
		Cron: "0 9 * * *", Status: "active",
	})
}

func seedMsg(t *testing.T, inst *testutils.Inst, id, jid, content string) {
	t.Helper()
	seedRoutdMessage(t, inst.Store.Obj(), core.Message{
		ID: id, ChatJID: jid, Sender: "s", Content: content,
		Timestamp: time.Now().UTC(), Source: "web",
	})
}

func mustContain(t *testing.T, body, want, why string) {
	t.Helper()
	if !strings.Contains(body, want) {
		t.Errorf("%s: body missing %q", why, want)
	}
}

func mustNotContain(t *testing.T, body, bad, why string) {
	t.Helper()
	if strings.Contains(body, bad) {
		t.Errorf("%s: body leaked %q", why, bad)
	}
}

//  8. A suffixed route token's message belongs to the folder its mint RECORDED.
//     `web:corp/eng/sre` reads as folder `corp/eng/sre` under the JID grammar,
//     and that folder is a DIFFERENT tenant here, so the grammar's answer shows
//     corp/eng's message to corp/eng/sre (BUGS L4). jidFolder is the visibility
//     gate, so this is a cross-tenant read, not a cosmetic mislabel.
func TestIso_JidFolder_ReadsTheMintedTarget(t *testing.T) {
	_, inst := isoEnv(t)
	d := &dash{routd: inst.Store.Obj(), routdURL: stubRoutd(t, inst.Store.Obj())}

	seedRouteToken(t, inst.Store.Obj(), routes.RouteToken{
		JID: "web:" + folderSre, OwnerFolder: folderEng, TargetFolder: folderEng,
	})
	if got := d.jidFolder("web:" + folderSre); got != folderEng {
		t.Errorf("jidFolder(web:%s) = %q, want %q (the grammar answers %s)",
			folderSre, got, folderEng, folderSre)
	}

	// A token minted before the column records nothing, so the grammar stays
	// the answer — that is the rule the row was minted under.
	if got := d.jidFolder("web:" + folderSales); got != folderSales {
		t.Errorf("jidFolder(web:%s) = %q, want %q", folderSales, got, folderSales)
	}
}
