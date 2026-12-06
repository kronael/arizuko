package routd

// REST-face tests for the routes resource (resreg/README.md): /v1/routes add/set/list/delete now
// ride the SAME shared routesHandler the agent's add_route/set_routes/list_routes/
// delete_route MCP tools use, via resreg.RegisterREST + the injected
// restCaller/routesRESTGate; get-one stays a thin read. These assert (a)
// POST/GET/GET-one/DELETE parity with the new resreg wire shapes ({id}, bare
// []RouteView, {deleted}/404), (b) the tier-0-tenant containment the gate's
// ownsFolder adds on top of the handler's tier model (add + delete cross-folder →
// 403; fails if that ownsFolder is dropped), (c) the list-all leak guard keyed on an
// EMPTY folder claim not the tier (a top-level tenant is tier 0 yet sees only its
// own; fails if keyed on tier 0), and (d) the self-default guard through REST.

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/kronael/arizuko/core"
	apiv1 "github.com/kronael/arizuko/routd/api/v1"
	"github.com/kronael/arizuko/router"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/ingress"
	"github.com/kronael/arizuko/store/routes"
)

func TestRESTRouteGitHubIngressDenied(t *testing.T) {
	db, h := authSrv(t, fakeVerifier{sub: "user:u", scope: []string{"routes:write:own_group"}, folder: "alice"})
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "alice"})
	r := doJSON(t, h, "POST", "/v1/routes", "", map[string]any{"route": apiv1.Route{Seq: 0, Match: "platform=github", Target: "alice"}})
	if r.Code != http.StatusForbidden || routeCount(t, db) != 0 {
		t.Fatalf("status=%d routes=%v", r.Code, mustRoutes(t, db))
	}
}

func TestRESTRouteGitHubAppTenantIsolation(t *testing.T) {
	db, h := authSrv(t, fakeVerifier{sub: "user:u", scope: []string{"routes:write:own_group"}, folder: "alice"})
	db.SetSecretKeys([]byte("k1"))
	for _, folder := range []string{"alice", "bob"} {
		_ = groups.PutGroupRow(db.Store, core.Group{Folder: folder})
	}
	if _, err := ingress.AddGitHubSource(db.Store, ingress.GitHubSource{Source: "app/bot", OwnerFolder: "bob"}, "bob"); err != nil {
		t.Fatal(err)
	}
	before := mustRoutes(t, db)
	r := doJSON(t, h, "POST", "/v1/routes", "", map[string]any{"route": apiv1.Route{Seq: 0, Match: "chat_jid=github:victim/private/pr/*", Target: "alice"}})
	if r.Code != 403 || !reflect.DeepEqual(before, mustRoutes(t, db)) {
		t.Fatalf("status=%d routes=%v", r.Code, mustRoutes(t, db))
	}
	_, target, ok := router.MatchRoute(core.Message{ChatJID: "github:victim/private/pr/1", Sender: "github:user", Verb: "mention"}, mustRoutes(t, db))
	if !ok || core.ParseRouteTarget(target).Folder != "bob" {
		t.Fatalf("target=%q ok=%v", target, ok)
	}
	rows, err := ingress.ListGitHubSources(db.Store, "")
	if err != nil || len(rows) != 1 || rows[0].Source != "app/bot" || rows[0].OwnerFolder != "bob" {
		t.Fatalf("sources=%v err=%v", rows, err)
	}
}

func TestRESTRouteGitHubOperator(t *testing.T) {
	db, h := authSrv(t, fakeVerifier{sub: "user:u", scope: []string{"routes:write"}})
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "alice"})
	for i, match := range []string{"platform=github", "chat_jid=*:owner/repo", "verb=mention"} {
		r := doJSON(t, h, "POST", "/v1/routes", "", map[string]any{"route": apiv1.Route{Seq: i + 1, Match: match, Target: "alice"}})
		if r.Code != 200 {
			t.Fatalf("%s status=%d body=%s", match, r.Code, r.Body.String())
		}
	}
}

func TestRESTRouteGitHubReplacementDenied(t *testing.T) {
	db, h := authSrv(t, fakeVerifier{sub: "user:u", scope: []string{"routes:write:own_group"}, folder: "alice"})
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "alice"})
	id, err := routes.PutRouteRow(db.Store, core.Route{Seq: 1, Match: "chat_jid=github:owner/repo", Target: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	before := mustRoutes(t, db)
	for _, routes := range [][]apiv1.Route{
		{}, {{Seq: 1, Match: "chat_jid=github:owner/repo", Target: "alice"}},
		{{Seq: 2, Match: "platform=git*", Target: "alice"}},
	} {
		r := doJSON(t, h, "PUT", "/v1/routes", "", map[string]any{"routes": routes})
		if r.Code != 403 || !reflect.DeepEqual(before, mustRoutes(t, db)) {
			t.Fatalf("set status=%d routes=%v", r.Code, mustRoutes(t, db))
		}
	}
	r := doJSON(t, h, "DELETE", "/v1/routes/"+strconv.FormatInt(id, 10), "", nil)
	if r.Code != 403 || !reflect.DeepEqual(before, mustRoutes(t, db)) {
		t.Fatalf("delete status=%d routes=%v", r.Code, mustRoutes(t, db))
	}
}

func TestRESTRouteReplacementIgnoresOtherFolderGitHub(t *testing.T) {
	db, h := authSrv(t, fakeVerifier{sub: "user:u", scope: []string{"routes:write:own_group"}, folder: "alice"})
	for _, folder := range []string{"alice", "bob"} {
		_ = groups.PutGroupRow(db.Store, core.Group{Folder: folder})
	}
	id, err := routes.PutRouteRow(db.Store, core.Route{Seq: 1, Match: "platform=github", Target: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	r := doJSON(t, h, "PUT", "/v1/routes", "", map[string]any{"routes": []apiv1.Route{{Seq: 2, Match: "platform=slack room=alicechat", Target: "alice"}}})
	if r.Code != 200 {
		t.Fatalf("status=%d body=%s", r.Code, r.Body.String())
	}
	if _, err := db.GetRoute(id); err != nil {
		t.Fatal(err)
	}
}

// TestRESTRouteParity: POST add → GET list → GET-one → DELETE all run the shared
// handler and land the rows an add_route/delete_route MCP call would, with the
// resreg wire shapes ({id}, a bare []RouteView annotated list, {deleted}, 404 on a
// missing delete). id addressing (the autoincrement path {id}) is preserved.
func TestRESTRouteParity(t *testing.T) {
	db, h := authSrv(t, fakeVerifier{sub: "user:u",
		scope: []string{"routes:write:own_group", "routes:read:own_group"}, folder: "hq"})
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "hq"})

	// POST add (own subtree, seq 1 so it isn't a self-default) → 200 {id}.
	r := doJSON(t, h, "POST", "/v1/routes", "", map[string]any{"route": apiv1.Route{Seq: 1, Match: "chat_jid=slack:hqchat", Target: "hq"}})
	if r.Code != 200 {
		t.Fatalf("POST add = %d want 200 body=%s", r.Code, r.Body.String())
	}
	var added struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &added); err != nil || added.ID == 0 {
		t.Fatalf("POST add body = %s want {id:N}", r.Body.String())
	}
	if rows, _ := routes.RouteTable(db.Store); len(rows) != 1 || rows[0].Target != "hq" {
		t.Fatalf("REST add row = %+v want one hq route", rows)
	}

	// GET list → a bare []RouteView, annotated, scoped to hq.
	g := doJSON(t, h, "GET", "/v1/routes", "", nil)
	if g.Code != 200 {
		t.Fatalf("GET list = %d want 200 body=%s", g.Code, g.Body.String())
	}
	var listed []router.RouteView
	if err := json.Unmarshal(g.Body.Bytes(), &listed); err != nil {
		t.Fatalf("GET list body %s: %v", g.Body.String(), err)
	}
	if len(listed) != 1 || listed[0].Target != "hq" || listed[0].Mode != "trigger" {
		t.Fatalf("GET list = %+v want one annotated hq route", listed)
	}

	// GET one by id → the wire route.
	one := doJSON(t, h, "GET", "/v1/routes/"+strconv.FormatInt(added.ID, 10), "", nil)
	if one.Code != 200 {
		t.Fatalf("GET one = %d want 200 body=%s", one.Code, one.Body.String())
	}
	var got apiv1.Route
	if err := json.Unmarshal(one.Body.Bytes(), &got); err != nil || got.Target != "hq" {
		t.Fatalf("GET one = %s want an hq route", one.Body.String())
	}

	// DELETE by id (path) → {deleted:true}; row gone; a second delete misses → 404.
	d := doJSON(t, h, "DELETE", "/v1/routes/"+strconv.FormatInt(added.ID, 10), "", nil)
	if d.Code != 200 {
		t.Fatalf("DELETE = %d want 200 body=%s", d.Code, d.Body.String())
	}
	if rows, _ := routes.RouteTable(db.Store); len(rows) != 0 {
		t.Fatalf("DELETE left rows: %+v", rows)
	}
	if d2 := doJSON(t, h, "DELETE", "/v1/routes/"+strconv.FormatInt(added.ID, 10), "", nil); d2.Code != 404 {
		t.Fatalf("DELETE missing = %d want 404 body=%s", d2.Code, d2.Body.String())
	}
}

// TestRESTRouteTier0TenantContainment: a top-level tenant "alice" is tier 0, so the
// shared handler's tier model (AuthorizeStructural) is a no-op for it — the gate's
// ownsFolder is the ONLY thing confining it to its own subtree. add + delete of a
// sibling folder's route are 403'd, and nothing is written / removed. This FAILS if
// routesRESTGate's ownsFolder check is dropped (the tier-0 leak class).
func TestRESTRouteTier0TenantContainment(t *testing.T) {
	db, h := authSrv(t, fakeVerifier{sub: "user:u", scope: []string{"routes:write:own_group"}, folder: "alice"})
	for _, f := range []string{"alice", "alice/sub", "bob"} {
		_ = groups.PutGroupRow(db.Store, core.Group{Folder: f})
	}
	// own subtree: allowed.
	if r := doJSON(t, h, "POST", "/v1/routes", "", map[string]any{"route": apiv1.Route{Seq: 1, Match: "chat_jid=slack:alicechat", Target: "alice/sub"}}); r.Code != 200 {
		t.Fatalf("own-subtree add = %d want 200 body=%s", r.Code, r.Body.String())
	}
	// sibling folder: 403, no row.
	if r := doJSON(t, h, "POST", "/v1/routes", "", map[string]any{"route": apiv1.Route{Seq: 2, Match: "chat_jid=slack:bobchat", Target: "bob"}}); r.Code != 403 {
		t.Fatalf("sibling add = %d want 403 body=%s", r.Code, r.Body.String())
	}
	for _, rt := range mustRoutes(t, db) {
		if rt.Target == "bob" {
			t.Fatalf("denied sibling add still wrote a row: %+v", rt)
		}
	}
	// delete of a sibling's route (id resolves to target bob) → 403, still present.
	sibID, err := routes.PutRouteRow(db.Store, core.Route{Seq: 1, Match: "m", Target: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if r := doJSON(t, h, "DELETE", "/v1/routes/"+strconv.FormatInt(sibID, 10), "", nil); r.Code != 403 {
		t.Fatalf("cross-folder delete = %d want 403 body=%s", r.Code, r.Body.String())
	}
	if _, err := db.GetRoute(sibID); err != nil {
		t.Fatal("cross-folder delete removed the sibling's route")
	}
}

// TestRESTRouteListScoping: the list-all leak guard. An EMPTY folder claim (root /
// service token) lists every folder's routes; a folder-scoped token — even a
// top-level tenant, which is tier 0 — lists ONLY its own subtree. This FAILS if the
// list is keyed on tier 0 instead of the empty folder claim (the tenant would then
// read every sibling's routes).
func TestRESTRouteListScoping(t *testing.T) {
	seed := func(db *DB) {
		for _, f := range []string{"alice", "alice/sub", "bob"} {
			_ = groups.PutGroupRow(db.Store, core.Group{Folder: f})
		}
		_, _ = routes.PutRouteRow(db.Store, core.Route{Seq: 1, Match: "m", Target: "alice"})
		_, _ = routes.PutRouteRow(db.Store, core.Route{Seq: 2, Match: "m", Target: "alice/sub"})
		_, _ = routes.PutRouteRow(db.Store, core.Route{Seq: 3, Match: "m", Target: "bob"})
	}

	// tier-0 tenant "alice": only its own subtree, never bob's.
	db, h := authSrv(t, fakeVerifier{sub: "user:u", scope: []string{"routes:read:own_group"}, folder: "alice"})
	seed(db)
	scoped := listTargets(t, h)
	if len(scoped) != 2 || scoped["bob"] {
		t.Fatalf("tier-0 tenant list = %v want only alice + alice/sub", scoped)
	}

	// empty folder (root / service token): the whole table.
	db2, h2 := authSrv(t, fakeVerifier{sub: "svc", scope: []string{"routes:read"}, folder: ""})
	seed(db2)
	all := listTargets(t, h2)
	if len(all) != 3 || !all["bob"] {
		t.Fatalf("root list = %v want all three folders", all)
	}
}

// TestRESTRouteSelfDefaultGuard: a folder cannot drop its own seq-0 default route
// through the REST face — DELETE of it is refused, and a set that omits it is
// refused. Same guard the MCP twin enforces.
func TestRESTRouteSelfDefaultGuard(t *testing.T) {
	db, h := authSrv(t, fakeVerifier{sub: "user:u",
		scope: []string{"routes:write:own_group", "routes:read:own_group"}, folder: "hq"})
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "hq"})
	defID, err := routes.PutRouteRow(db.Store, core.Route{Seq: 0, Match: "room=hq", Target: "hq"})
	if err != nil {
		t.Fatal(err)
	}

	// DELETE the seq-0 default → 403, still present.
	if r := doJSON(t, h, "DELETE", "/v1/routes/"+strconv.FormatInt(defID, 10), "", nil); r.Code != 403 {
		t.Fatalf("delete own default = %d want 403 body=%s", r.Code, r.Body.String())
	}
	if _, err := db.GetRoute(defID); err != nil {
		t.Fatal("refused delete still removed the default route")
	}
	// set that drops the seq-0 default → 403, table unchanged.
	if r := doJSON(t, h, "PUT", "/v1/routes", "", map[string]any{"routes": []apiv1.Route{{Seq: 5, Match: "platform=slack", Target: "hq"}}}); r.Code != 403 {
		t.Fatalf("set dropping default = %d want 403 body=%s", r.Code, r.Body.String())
	}
	if rows := mustRoutes(t, db); len(rows) != 1 || rows[0].Seq != 0 {
		t.Fatalf("refused set mutated the table: %+v", rows)
	}
}

// TestRESTRouteTier1OwnSubtree: a tier-1 folder "alice/team" manages routes in its
// OWN subtree over REST. The baked route tier cap allowed only STRICT descendants
// (HasPrefix target, folder+"/"), so an add pointing at the folder's OWN name was
// wrongly 403. Post-decouple the REST face uses ownsFolder (own-or-descendant): own
// + descendant are 200 while a sibling or the parent is 403.
func TestRESTRouteTier1OwnSubtree(t *testing.T) {
	db, h := authSrv(t, fakeVerifier{sub: "user:u",
		scope: []string{"routes:write:own_group", "routes:read:own_group"}, folder: "alice/team"})
	for _, f := range []string{"alice", "alice/team", "alice/team/sub", "alice/other"} {
		_ = groups.PutGroupRow(db.Store, core.Group{Folder: f})
	}
	add := func(seq int, target string) int {
		return doJSON(t, h, "POST", "/v1/routes", "",
			map[string]any{"route": apiv1.Route{Seq: seq, Match: "chat_jid=slack:" + strconv.Itoa(seq), Target: target}}).Code
	}
	if c := add(1, "alice/team"); c != 200 { // own folder
		t.Fatalf("own-folder add = %d want 200", c)
	}
	if c := add(2, "alice/team/sub"); c != 200 {
		t.Fatalf("descendant add = %d want 200", c)
	}
	if c := add(3, "alice/other"); c != 403 { // same-world sibling
		t.Fatalf("sibling add = %d want 403", c)
	}
	if c := add(4, "alice"); c != 403 { // parent
		t.Fatalf("parent add = %d want 403", c)
	}
	for _, rt := range mustRoutes(t, db) {
		if rt.Target == "alice/other" || rt.Target == "alice" {
			t.Fatalf("denied add wrote a cross-subtree route: %+v", rt)
		}
	}
}

// TestRESTRouteTier2OperatorOwnSubtree: an operator at a tier-2 folder manages
// routes in its own subtree over REST. The baked route cap denied tier 2+ ALL route
// management (403), so even an own-folder add failed. Post-decouple the REST face
// uses ownsFolder: own + descendant are 200 while a sibling is 403.
func TestRESTRouteTier2OperatorOwnSubtree(t *testing.T) {
	db, h := authSrv(t, fakeVerifier{sub: "user:u",
		scope: []string{"routes:write:own_group"}, folder: "alice/team/sub"})
	for _, f := range []string{"alice/team/sub", "alice/team/sub/deep", "alice/team/other"} {
		_ = groups.PutGroupRow(db.Store, core.Group{Folder: f})
	}
	add := func(seq int, target string) int {
		return doJSON(t, h, "POST", "/v1/routes", "",
			map[string]any{"route": apiv1.Route{Seq: seq, Match: "chat_jid=slack:" + strconv.Itoa(seq), Target: target}}).Code
	}
	if c := add(1, "alice/team/sub"); c != 200 { // own
		t.Fatalf("own add = %d want 200", c)
	}
	if c := add(2, "alice/team/sub/deep"); c != 200 {
		t.Fatalf("descendant add = %d want 200", c)
	}
	if c := add(3, "alice/team/other"); c != 403 { // sibling
		t.Fatalf("sibling add = %d want 403", c)
	}
}

func mustRoutes(t *testing.T, db *DB) []core.Route {
	t.Helper()
	rows, err := routes.RouteTable(db.Store)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// listTargets GETs /v1/routes and returns the set of route targets in the response.
func listTargets(t *testing.T, h http.Handler) map[string]bool {
	t.Helper()
	rec := doJSON(t, h, "GET", "/v1/routes", "", nil)
	if rec.Code != 200 {
		t.Fatalf("GET list = %d body=%s", rec.Code, rec.Body.String())
	}
	var views []router.RouteView
	if err := json.Unmarshal(rec.Body.Bytes(), &views); err != nil {
		t.Fatalf("list body %s: %v", rec.Body.String(), err)
	}
	out := map[string]bool{}
	for _, v := range views {
		out[v.Target] = true
	}
	return out
}

// TestRouteByIDAmbiguity_IsAConflictAndNotAnArbitraryRow pins BUGS L366. routd
// used to answer "which rule does this id name" with its own scan over
// RouteTable() and return the first match — the loop L364 removed from the store,
// re-implemented one package up, and the row it returned is what the agent's
// delete_route bound the caller's folder to.
//
// The seed is two rules carrying one id, which is what the marinade merge left on
// sloth. AddRoute writes a stated id, so the collision goes in directly.
func TestRouteByIDAmbiguity_IsAConflictAndNotAnArbitraryRow(t *testing.T) {
	db, h := authSrv(t, fakeVerifier{sub: "user:u",
		scope: []string{"routes:write:own_group", "routes:read:own_group"}, folder: "hq"})
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "hq"})
	for _, r := range []core.Route{
		{ID: 37, Seq: 1, Target: "hq", Match: "room=group/1"},
		{ID: 37, Seq: 31, Target: "hq?observe", Match: "room=group/2"},
	} {
		if _, err := routes.PutRouteRow(db.Store, r); err != nil {
			t.Fatalf("seed %q: %v", r.Target, err)
		}
	}

	if _, err := db.GetRoute(37); !errors.Is(err, routes.ErrRouteIDAmbiguous) {
		t.Fatalf("GetRoute(37) err = %v, want store.ErrRouteIDAmbiguous: a first match "+
			"hands the authz check an arbitrary rule", err)
	}

	// The surface says so: 409, and the body carries both coordinates.
	r := doJSON(t, h, "GET", "/v1/routes/37", "", nil)
	if r.Code != 409 {
		t.Fatalf("GET /v1/routes/37 = %d want 409, body=%s", r.Code, r.Body.String())
	}
	for _, want := range []string{"room=group/1", "room=group/2"} {
		if !strings.Contains(r.Body.String(), want) {
			t.Errorf("409 body = %s, want the coordinate %q", r.Body.String(), want)
		}
	}
}

func TestRESTRoutesRejectInvalidTargets(t *testing.T) {
	db, h := authSrv(t, fakeVerifier{sub: "user:u", scope: []string{"routes:write:own_group"}, folder: "hq"})
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "hq"}); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"hq?unknown", "hq#{unknown}"} {
		r := doJSON(t, h, "POST", "/v1/routes", "", map[string]any{"route": apiv1.Route{Seq: 1, Match: "platform=slack", Target: target}})
		if r.Code < 400 {
			t.Errorf("accepted %q: %d", target, r.Code)
		}
	}
	if rows, err := routes.RouteTable(db.Store); err != nil || len(rows) != 0 {
		t.Fatalf("routes = %+v, %v", rows, err)
	}
}

func TestRESTRouteGetDecoratedTarget(t *testing.T) {
	db, h := authSrv(t, fakeVerifier{sub: "user:u", scope: []string{"routes:read:own_group"}, folder: "alice"})
	for i, target := range []string{"alice", "alice?observe", "alice#topic", "bob?observe"} {
		id, err := routes.PutRouteRow(db.Store, core.Route{Seq: i + 1, Match: "room=" + strconv.Itoa(i), Target: target})
		if err != nil {
			t.Fatal(err)
		}
		r := doJSON(t, h, "GET", "/v1/routes/"+strconv.FormatInt(id, 10), "", nil)
		want := http.StatusOK
		if i == 3 {
			want = http.StatusNotFound
		}
		if r.Code != want {
			t.Errorf("target %q: status %d, want %d", target, r.Code, want)
		}
	}
}
