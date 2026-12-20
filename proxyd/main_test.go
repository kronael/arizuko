package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/ingress"
	"github.com/kronael/arizuko/tests/testutils"
)

func testServer() *server {
	return &server{
		cfg: config{authSecret: ""},
	}
}

func TestProxydHealth(t *testing.T) {
	s := testServer()
	req := httptest.NewRequest("GET", "/health", nil)
	w := httptest.NewRecorder()
	s.route(w, req)
	if w.Code != 200 {
		t.Fatalf("status = %d", w.Code)
	}
	var resp map[string]any
	json.NewDecoder(w.Body).Decode(&resp)
	if resp["ok"] != true {
		t.Errorf("resp = %v", resp)
	}
}

func TestProxydRequireAuthNoSecret(t *testing.T) {
	// No auth secret = nobody can authenticate = private routes are unreachable.
	// Fail closed with 404 rather than bouncing to a login that can't work.
	s := testServer()
	called := false
	h := s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(200)
	})
	req := httptest.NewRequest("GET", "/", nil)
	w := httptest.NewRecorder()
	h(w, req)
	if called {
		t.Error("handler should not be called when no auth secret is set")
	}
	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", w.Code)
	}
}

func TestProxydRequireAuthRawSecretRejected(t *testing.T) {
	s := &server{cfg: config{authSecret: "rawsecret"}}
	called := false
	h := s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(200)
	})
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("Authorization", "Bearer rawsecret")
	w := httptest.NewRecorder()
	h(w, req)
	if called {
		t.Error("handler should not be called with raw secret (signing key must not be accepted as credential)")
	}
	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", w.Code)
	}
}

func TestProxydRequireAuthValidJWT(t *testing.T) {
	k, ks := es256KeySet(t)
	s := &server{cfg: config{authSecret: "testsecret", authdURL: "http://authd"}, ks: ks}
	called := false
	var gotSub string
	h := s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		called = true
		gotSub = r.Header.Get("X-User-Sub")
		w.WriteHeader(200)
	})
	tok, err := k.Sign(auth.TokenClaims{Sub: "user1", Typ: "user"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	h(w, req)
	if !called {
		t.Error("handler not called with valid JWT")
	}
	if gotSub != "user1" {
		t.Errorf("X-User-Sub = %q, want user1", gotSub)
	}
}

func TestProxydRequireAuthBadToken(t *testing.T) {
	s := &server{cfg: config{authSecret: "testsecret"}}
	h := s.requireAuth(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("Authorization", "Bearer badtoken")
	w := httptest.NewRecorder()
	h(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", w.Code)
	}
}

func TestProxydRequireAuthNoHeader(t *testing.T) {
	s := &server{cfg: config{authSecret: "testsecret"}}
	called := false
	h := s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(200)
	})
	req := httptest.NewRequest("GET", "/", nil)
	w := httptest.NewRecorder()
	h(w, req)
	if called {
		t.Error("handler called without credentials")
	}
	if w.Code != http.StatusSeeOther {
		t.Errorf("status = %d, want 303", w.Code)
	}
}

func TestProxydRequireAuthExpiredJWT(t *testing.T) {
	k, ks := es256KeySet(t)
	s := &server{cfg: config{authSecret: "testsecret", authdURL: "http://authd"}, ks: ks}
	called := false
	h := s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(200)
	})
	tok, err := k.Sign(auth.TokenClaims{Sub: "user1", Typ: "user"}, -time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	h(w, req)
	if called {
		t.Error("handler called with expired JWT")
	}
	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", w.Code)
	}
}

// With no /dash/ route in the table the request falls through to the
// public-redirect fallback. (When dashd is gated off, generate omits /dash/
// from the rows it writes.)
func TestProxydDashNoRouteRedirectsToPub(t *testing.T) {
	s := testServer()
	req := httptest.NewRequest("GET", "/dash/status/", nil)
	w := httptest.NewRecorder()
	s.route(w, req)
	if w.Code != http.StatusFound {
		t.Errorf("status = %d, want 302", w.Code)
	}
	if loc := w.Header().Get("Location"); loc != "/pub/dash/status/" {
		t.Errorf("location = %q, want /pub/dash/status/", loc)
	}
}

// testServerWithUpstream returns a server whose viteProxy points at an
// httptest upstream. The caller must Close the returned upstream.
func testServerWithUpstream(t *testing.T) (*server, *httptest.Server) {
	t.Helper()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Upstream", "hit")
		w.WriteHeader(200)
		w.Write([]byte("upstream:" + r.URL.Path))
	}))
	u, err := url.Parse(up.URL)
	if err != nil {
		t.Fatal(err)
	}
	s := &server{
		cfg:   config{authSecret: "testsecret"},
		files: httputil.NewSingleHostReverseProxy(u),
		rr:    newRoutesResource(nil, nil),
	}
	return s, up
}

// regression guard — /pub is the public zone
func TestProxydPubPathNoAuth(t *testing.T) {
	s, up := testServerWithUpstream(t)
	defer up.Close()

	req := httptest.NewRequest("GET", "/pub/anything", nil)
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != 200 {
		t.Errorf("status = %d, want 200 (pub bypasses auth)", w.Code)
	}
	if w.Header().Get("X-Upstream") != "hit" {
		t.Error("upstream not reached")
	}
}

// web_routes redirect: a {/pub/guides/, redirect, /pub/atlas/guides/}
// row rewrites the prefix and 302s into atlas's own slot, preserving
// the suffix + query.
func TestProxydPubWebRouteRedirect(t *testing.T) {
	s, up := testServerWithUpstream(t)
	defer up.Close()
	s.rr.installManualWeb([]ingress.WebRoute{
		{PathPrefix: "/pub/guides/", Access: "redirect", RedirectTo: "/pub/atlas/guides/", Folder: "atlas"},
	})

	req := httptest.NewRequest("GET", "/pub/guides/x.html?v=1", nil)
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", w.Code)
	}
	if loc := w.Header().Get("Location"); loc != "/pub/atlas/guides/x.html?v=1" {
		t.Errorf("location = %q, want /pub/atlas/guides/x.html?v=1", loc)
	}
	if w.Header().Get("X-Upstream") == "hit" {
		t.Error("upstream reached — redirect should short-circuit the proxy")
	}
}

// web_routes deny: a deny row returns 403, never proxies.
func TestProxydPubWebRouteDeny(t *testing.T) {
	s, up := testServerWithUpstream(t)
	defer up.Close()
	s.rr.installManualWeb([]ingress.WebRoute{
		{PathPrefix: "/pub/secret/", Access: "deny", Folder: "atlas"},
	})

	req := httptest.NewRequest("GET", "/pub/secret/x.html", nil)
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", w.Code)
	}
	if w.Header().Get("X-Upstream") == "hit" {
		t.Error("upstream reached — deny should short-circuit the proxy")
	}
}

// web_routes auth: an Access="auth" row gates the proxy — no credential
// bounces to /auth/login (303), a valid bearer reaches the upstream.
func TestProxydPubWebRouteAuth(t *testing.T) {
	s, up := testServerWithUpstream(t)
	defer up.Close()
	s.rr.installManualWeb([]ingress.WebRoute{
		{PathPrefix: "/pub/members/", Access: "auth", Folder: "atlas"},
	})

	// (a) no credentials → bounce to login, upstream untouched.
	req := httptest.NewRequest("GET", "/pub/members/x.html", nil)
	w := httptest.NewRecorder()
	s.route(w, req)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("unauthed status = %d, want 303", w.Code)
	}
	if loc := w.Header().Get("Location"); loc != "/auth/login" {
		t.Errorf("unauthed location = %q, want /auth/login", loc)
	}
	if w.Header().Get("X-Upstream") == "hit" {
		t.Error("upstream reached without credentials")
	}

	// (b) valid bearer → upstream reached.
	k, ks := es256KeySet(t)
	s.ks, s.cfg.authdURL = ks, "http://authd"
	tok, err := k.Sign(auth.TokenClaims{Sub: "user:carol", Typ: "user"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest("GET", "/pub/members/x.html", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	w = httptest.NewRecorder()
	s.route(w, req)
	if w.Code != 200 {
		t.Fatalf("authed status = %d, want 200", w.Code)
	}
	if w.Header().Get("X-Upstream") != "hit" {
		t.Error("upstream not reached with valid bearer")
	}
}

// web_routes longest-prefix wins: a more specific deny under a broader
// redirect takes precedence.
func TestProxydPubWebRouteLongestPrefix(t *testing.T) {
	s, up := testServerWithUpstream(t)
	defer up.Close()
	s.rr.installManualWeb([]ingress.WebRoute{
		{PathPrefix: "/pub/g/", Access: "redirect", RedirectTo: "/pub/atlas/g/", Folder: "atlas"},
		{PathPrefix: "/pub/g/secret/", Access: "deny", Folder: "atlas"},
	})

	req := httptest.NewRequest("GET", "/pub/g/secret/x.html", nil)
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (longest prefix = deny)", w.Code)
	}
}

// No matching web_route falls through to the static handler.
func TestProxydPubWebRouteNoMatchProxies(t *testing.T) {
	s, up := testServerWithUpstream(t)
	defer up.Close()
	s.rr.installManualWeb([]ingress.WebRoute{
		{PathPrefix: "/pub/guides/", Access: "redirect", RedirectTo: "/pub/atlas/guides/", Folder: "atlas"},
	})

	req := httptest.NewRequest("GET", "/pub/other/x.html", nil)
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != 200 {
		t.Fatalf("status = %d, want 200 (no match → proxy)", w.Code)
	}
	if w.Header().Get("X-Upstream") != "hit" {
		t.Error("upstream not reached for non-matching path")
	}
}

// /priv/* requires a JWT — anonymous callers bounce to /auth/login.
// proxyd/README.md: web/priv/ is a JWT-gated parallel tree to web/pub/.
func TestProxydPrivPathRequiresAuth(t *testing.T) {
	s, up := testServerWithUpstream(t)
	defer up.Close()

	req := httptest.NewRequest("GET", "/priv/krons/secret.html", nil)
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != http.StatusSeeOther {
		t.Errorf("status = %d, want 303 (auth gate)", w.Code)
	}
	if loc := w.Header().Get("Location"); loc != "/auth/login" {
		t.Errorf("location = %q, want /auth/login", loc)
	}
	if w.Header().Get("X-Upstream") == "hit" {
		t.Error("upstream reached without auth — gate failed")
	}
}

// /priv/* with a valid JWT preserves the private path.
func TestProxydPrivPathWithJWTReachesUpstream(t *testing.T) {
	s, up := testServerWithUpstream(t)
	defer up.Close()
	st := testutils.NewRoutdStore(t)
	// ES256 tokens carry no groups claim; the grant comes from the acl table.
	if err := acl.PutACLRow(st, core.ACLRow{Principal: "alice", Action: "*", Scope: "krons", Effect: "allow"}); err != nil {
		t.Fatal(err)
	}
	k, ks := es256KeySet(t)
	s.ks, s.cfg.authdURL, s.stRoutd = ks, "http://authd", st

	tok, err := k.Sign(auth.TokenClaims{Sub: "user:alice", Typ: "user"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/priv/krons/secret.html", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != 200 {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if w.Header().Get("X-Upstream") != "hit" {
		t.Error("upstream not reached")
	}
	// Path must NOT have been rewritten to /pub/...
	body := w.Body.String()
	if !strings.Contains(body, "/priv/krons/secret.html") {
		t.Errorf("expected /priv path preserved at upstream, got %q", body)
	}
}

// Bare /priv (no trailing slash) also requires auth.
func TestProxydPrivBareRequiresAuth(t *testing.T) {
	s, up := testServerWithUpstream(t)
	defer up.Close()

	req := httptest.NewRequest("GET", "/priv", nil)
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != http.StatusSeeOther {
		t.Errorf("status = %d, want 303 (auth gate)", w.Code)
	}
}

func TestProxydRootRedirectToPub(t *testing.T) {
	s, up := testServerWithUpstream(t)
	defer up.Close()

	req := httptest.NewRequest("GET", "/", nil)
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != http.StatusFound {
		t.Errorf("status = %d, want 302", w.Code)
	}
	if loc := w.Header().Get("Location"); loc != "/pub/" {
		t.Errorf("location = %q, want /pub/", loc)
	}
}

// stubProbe lets tests force the reachability result and count calls.
type stubProbe struct {
	mu    sync.Mutex
	ok    bool
	calls int
}

func (p *stubProbe) probe(string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	return p.ok
}

// /pub/* with PUB_REDIRECT_URL set and reachable → 302 to upstream URL,
// preserving the post-/pub path and query.
func TestProxydPubExternalRedirectReachable(t *testing.T) {
	s, up := testServerWithUpstream(t)
	defer up.Close()
	sp := &stubProbe{ok: true}
	s.pubRedir = &pubRedirect{url: "https://docs.example.com", ttl: time.Minute, probe: sp.probe}

	req := httptest.NewRequest("GET", "/pub/foo/bar?x=1", nil)
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", w.Code)
	}
	if loc, want := w.Header().Get("Location"), "https://docs.example.com/foo/bar?x=1"; loc != want {
		t.Errorf("location = %q, want %q", loc, want)
	}
}

// /pub/* with PUB_REDIRECT_URL set but unreachable → falls through to
// the local viteProxy (no 5xx, no 502 — minimal graceful fallback).
func TestProxydPubExternalRedirectUnreachable(t *testing.T) {
	s, up := testServerWithUpstream(t)
	defer up.Close()
	sp := &stubProbe{ok: false}
	s.pubRedir = &pubRedirect{url: "https://docs.example.com", ttl: time.Minute, probe: sp.probe}

	req := httptest.NewRequest("GET", "/pub/anything", nil)
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != 200 {
		t.Errorf("status = %d, want 200 (fall back to local)", w.Code)
	}
	if w.Header().Get("X-Upstream") != "hit" {
		t.Error("local upstream not reached")
	}
}

// Root → external root redirect when reachable.
func TestProxydRootRedirectExternal(t *testing.T) {
	s, up := testServerWithUpstream(t)
	defer up.Close()
	sp := &stubProbe{ok: true}
	s.pubRedir = &pubRedirect{url: "https://docs.example.com", ttl: time.Minute, probe: sp.probe}

	req := httptest.NewRequest("GET", "/", nil)
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != http.StatusFound {
		t.Fatalf("status = %d", w.Code)
	}
	if loc, want := w.Header().Get("Location"), "https://docs.example.com/"; loc != want {
		t.Errorf("location = %q, want %q", loc, want)
	}
}

// Reachability is cached within ttl: N hits → 1 probe call.
func TestPubRedirectCachesProbe(t *testing.T) {
	sp := &stubProbe{ok: true}
	pr := &pubRedirect{url: "https://docs.example.com", ttl: time.Minute, probe: sp.probe}
	for range 10 {
		if !pr.reachable() {
			t.Fatal("want reachable")
		}
	}
	if sp.calls != 1 {
		t.Errorf("probe calls = %d, want 1 (cached)", sp.calls)
	}
}

// Expired cache re-probes.
func TestPubRedirectRefreshesAfterTTL(t *testing.T) {
	sp := &stubProbe{ok: true}
	pr := &pubRedirect{url: "https://docs.example.com", ttl: 10 * time.Millisecond, probe: sp.probe}
	pr.reachable()
	time.Sleep(15 * time.Millisecond)
	pr.reachable()
	if sp.calls != 2 {
		t.Errorf("probe calls = %d, want 2 (refreshed)", sp.calls)
	}
}

func TestDavRouteForbidden(t *testing.T) {
	s := &server{
		cfg: config{authSecret: "testsecret"},
	}
	req := httptest.NewRequest("GET", "/dav/bob/", nil)
	req.Header.Set("X-User-Groups", `["alice"]`)
	w := httptest.NewRecorder()
	s.davRoute(nil, w, req) // 403 short-circuits before hitting the proxy

	if w.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", w.Code)
	}
}

// A refresh_token cookie is not a credential at requireAuth: with authd
// unconfigured there is nothing to trade it for, so the caller is bounced to
// login even though a matching user row exists.
func TestProxydRequireAuthRefreshCookieIsNotIdentity(t *testing.T) {
	st := testutils.NewRoutdStore(t)
	if err := acl.CreateUserProfile(st, "local:admin", "admin", "Admin"); err != nil {
		t.Fatal(err)
	}

	s := &server{
		cfg:     config{authSecret: "testsecret"},
		stRoutd: st,
	}
	called := false
	h := s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(200)
	})
	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(&http.Cookie{Name: "refresh_token", Value: "some-refresh"})
	w := httptest.NewRecorder()
	h(w, req)

	if called {
		t.Error("handler called for a refresh_token cookie alone")
	}
	if w.Code != http.StatusSeeOther {
		t.Errorf("status = %d, want 303", w.Code)
	}
}

// Unit-level twin of the above: tryAuth itself never reads the cookie. Only
// tryRefreshViaAuthd (authd's /v1/refresh) turns a refresh token into identity.
func TestTryAuthRefreshCookieRejected(t *testing.T) {
	st := testutils.NewRoutdStore(t)
	if err := acl.CreateUserProfile(st, "local:bob", "bob", "Bob"); err != nil {
		t.Fatal(err)
	}

	s := &server{cfg: config{authSecret: "testsecret"}, stRoutd: st}
	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(&http.Cookie{Name: "refresh_token", Value: "any-refresh"})
	if s.tryAuth(req) != nil {
		t.Error("tryAuth accepted a refresh_token cookie")
	}
}

// --- additional test gaps: auth gate, oauth, slink, vhost, dav --------------

// testRouteServer builds a server whose viteProxy forwards to a stub upstream.
// The returned upstream must be Closed by the caller. secret is configured as
// the auth signing key; pass empty to disable auth (fails closed for protected
// routes). Default TOML routes (/chat/, /slink/) are installed pointing at the
// same upstream so existing tests keep their behaviour.
func testRouteServer(t *testing.T, st *store.Store, secret string) (*server, *httptest.Server) {
	t.Helper()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Upstream-Path", r.URL.Path)
		w.Header().Set("X-Upstream-Host", r.Host)
		w.Header().Set("X-User-Sub", r.Header.Get("X-User-Sub"))
		w.Header().Set("X-Folder", r.Header.Get("X-Folder"))
		w.Header().Set("X-Chat-Token", r.Header.Get("X-Chat-Token"))
		w.WriteHeader(200)
		w.Write([]byte("ok:" + r.URL.Path))
	}))
	u, err := url.Parse(up.URL)
	if err != nil {
		t.Fatal(err)
	}
	chatRoute := ingress.ProxydRoute{Path: "/chat/", Backend: up.URL, Auth: "public"}
	panelRoute := ingress.ProxydRoute{Path: "/panel/", Backend: up.URL, Auth: "user"}
	slinkRoute := ingress.ProxydRoute{Path: "/slink/", Backend: up.URL, Auth: "public"}
	meRoute := ingress.ProxydRoute{Path: "/me/", Backend: up.URL, Auth: "user"}
	s := &server{
		cfg:     config{authSecret: secret},
		stRoutd: st, // tests use single in-memory DB with all tables
		files:   httputil.NewSingleHostReverseProxy(u),
		rr:      newRoutesResource(nil, []ingress.ProxydRoute{chatRoute, panelRoute, slinkRoute, meRoute}),
	}
	return s, up
}

// --- auth gate ---------------------------------------------------------------

// Unknown path redirects to /pub/ prefix (public fallback).
func TestProxydRouteUnknownPathRedirectsToPub(t *testing.T) {
	s, up := testRouteServer(t, nil, "testsecret")
	defer up.Close()

	req := httptest.NewRequest("GET", "/arizuko", nil)
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != http.StatusFound {
		t.Errorf("status = %d, want 302", w.Code)
	}
	if loc := w.Header().Get("Location"); loc != "/pub/arizuko" {
		t.Errorf("location = %q, want /pub/arizuko", loc)
	}
}

// Auth-gated path (/chat/) without credentials bounces to login.
func TestProxydRouteUnauthedChatRedirectsToLogin(t *testing.T) {
	s, up := testRouteServer(t, nil, "testsecret")
	defer up.Close()

	req := httptest.NewRequest("GET", "/panel/atlas", nil)
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != http.StatusSeeOther {
		t.Errorf("status = %d, want 303", w.Code)
	}
	if loc := w.Header().Get("Location"); loc != "/auth/login" {
		t.Errorf("location = %q, want /auth/login", loc)
	}
}

// Valid JWT on an auth-gated route reaches the upstream and carries user headers.
func TestProxydRouteWithJWTReachesUpstream(t *testing.T) {
	s, up := testRouteServer(t, nil, "testsecret")
	defer up.Close()
	k, ks := es256KeySet(t)
	s.ks, s.cfg.authdURL = ks, "http://authd"

	tok, err := k.Sign(auth.TokenClaims{Sub: "alice", Typ: "user"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/panel/atlas", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != 200 {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if got := w.Header().Get("X-User-Sub"); got != "alice" {
		t.Errorf("X-User-Sub upstream echo = %q, want alice", got)
	}
}

// The /me user portal must dispatch as a private surface. Before the route
// existed, MatchRoute missed and route()'s final catch-all answered 302
// /pub/me/... — the portal was unreachable in production. Assert the gate,
// not just the reachability: `user` sends an anonymous caller through OAuth.
func TestProxydMeRouteRequiresUser(t *testing.T) {
	s, up := testRouteServer(t, nil, "testsecret")
	defer up.Close()

	req := httptest.NewRequest("GET", "/me/chats", nil)
	w := httptest.NewRecorder()
	s.route(w, req)

	if loc := w.Header().Get("Location"); strings.HasPrefix(loc, "/pub/") {
		t.Fatalf("/me/chats fell through to the public catch-all: 302 %s", loc)
	}
	if w.Code != http.StatusSeeOther {
		t.Errorf("status = %d, want 303", w.Code)
	}
	if loc := w.Header().Get("Location"); loc != "/auth/login" {
		t.Errorf("location = %q, want /auth/login", loc)
	}
}

// With identity the portal reaches webd, path intact (no prefix strip) and
// the user stamped — webd's own requireUser keys every /me page off that sub.
func TestProxydMeRouteWithJWTReachesWebd(t *testing.T) {
	s, up := testRouteServer(t, nil, "testsecret")
	defer up.Close()
	k, ks := es256KeySet(t)
	s.ks, s.cfg.authdURL = ks, "http://authd"

	tok, err := k.Sign(auth.TokenClaims{Sub: "alice", Typ: "user"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/me/chats/solo/inbox", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != 200 {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if got := w.Header().Get("X-Upstream-Path"); got != "/me/chats/solo/inbox" {
		t.Errorf("upstream path = %q, want /me/chats/solo/inbox", got)
	}
	if got := w.Header().Get("X-User-Sub"); got != "alice" {
		t.Errorf("X-User-Sub = %q, want alice", got)
	}
}

// webd mounts /me/x/folders and /me/x/chats while /x/ is a separate core
// route; longest-prefix must keep the portal's own /x under /me/.
func TestMatchRouteMeBeatsSiblingPrefixes(t *testing.T) {
	routes := []ingress.ProxydRoute{
		{Path: "/me/", Backend: "http://webd:8080", Auth: "user"},
		{Path: "/x/", Backend: "http://webd:8080", Auth: "user"},
		{Path: "/mcp", Backend: "http://webd:8080", Auth: "user"},
	}
	for _, path := range []string{"/me/", "/me/chats", "/me/settings", "/me/x/folders"} {
		rt := MatchRoute(routes, path)
		if rt == nil {
			t.Fatalf("MatchRoute(%q) = nil", path)
		}
		if rt.Path != "/me/" {
			t.Errorf("MatchRoute(%q).Path = %q, want /me/", path, rt.Path)
		}
	}
}

// An ES256 access token minted by authd admits the request to the upstream.
func TestProxydRouteWithES256BearerReachesUpstream(t *testing.T) {
	st := testutils.NewRoutdStore(t)
	if err := acl.CreateUserProfile(st, "local:bob", "bob", "Bob"); err != nil {
		t.Fatal(err)
	}

	s, up := testRouteServer(t, st, "testsecret")
	defer up.Close()
	k, ks := es256KeySet(t)
	s.ks, s.cfg.authdURL = ks, "http://authd"
	tok, err := k.Sign(auth.TokenClaims{Sub: "local:bob", Typ: "user"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest("GET", "/panel/atlas", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != 200 {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if got := w.Header().Get("X-User-Sub"); got != "local:bob" {
		t.Errorf("X-User-Sub upstream echo = %q, want local:bob", got)
	}
}

// A refresh_token cookie no longer admits anyone: the cookie-session path is
// gone, and with authd unconfigured there is nothing to trade the cookie for.
func TestProxydRouteWithRefreshCookieRejected(t *testing.T) {
	st := testutils.NewRoutdStore(t)
	if err := acl.CreateUserProfile(st, "local:bob", "bob", "Bob"); err != nil {
		t.Fatal(err)
	}

	s, up := testRouteServer(t, st, "testsecret")
	defer up.Close()

	req := httptest.NewRequest("GET", "/panel/atlas", nil)
	req.AddCookie(&http.Cookie{Name: "refresh_token", Value: "valid-refresh"})
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303 (cookie is not an identity)", w.Code)
	}
}

// Raw auth secret passed as refresh_token must not authenticate.
// This is a belt-and-braces check for the TODO note about a supposed
// raw-secret bypass: no cookie value is a credential, so the raw secret
// can never match either.
func TestProxydRouteRawSecretAsRefreshCookieRejected(t *testing.T) {
	st := testutils.NewRoutdStore(t)

	s, up := testRouteServer(t, st, "rawsecret")
	defer up.Close()

	req := httptest.NewRequest("GET", "/panel/atlas", nil)
	req.AddCookie(&http.Cookie{Name: "refresh_token", Value: "rawsecret"})
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303 (raw secret is not a session token)", w.Code)
	}
}

// --- oauth / auth routes via handler ----------------------------------------

// /auth/* is proxied to authd (not redirected — a redirect would expose the
// Docker-internal authd URL to the browser). Path + query carry through so
// logins and provider callbacks reach authd unchanged, bypassing requireAuth.
func TestProxydHandlerAuthProxiesToAuthd(t *testing.T) {
	authd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Proxied-Path", r.URL.RequestURI())
		w.WriteHeader(http.StatusOK)
	}))
	defer authd.Close()

	st := testutils.NewRoutdStore(t)

	s, up := testRouteServer(t, st, "testsecret")
	defer up.Close()
	s.cfg.authdURL = authd.URL
	s.authdProxy = proxy(authd.URL)
	h := s.handler(nil)

	for _, path := range []string{"/auth/login", "/auth/google/callback?code=x&state=y"} {
		req := httptest.NewRequest("GET", path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Errorf("%s status = %d, want 200 (proxied)", path, w.Code)
		}
		if got := w.Header().Get("X-Proxied-Path"); got != path {
			t.Errorf("%s proxied path = %q, want %q", path, got, path)
		}
	}
}

// --- slink rate limiter ------------------------------------------------------

// --- derived host → world redirect (proxyd/README.md) --------------------------------

// vhostServer builds a route server with a fixed HOSTING_DOMAIN + optional
// aliases. No upstream is needed — the world redirect is a 302, not a proxy.
func vhostServer(domain string, aliases map[string]string) *server {
	return &server{
		cfg: config{authSecret: "testsecret", hostingDomain: domain, vhostAliases: aliases},
		rr:  newRoutesResource(nil, nil),
	}
}

// A mapped host derives its world from HOSTING_DOMAIN and 302s every path to
// the world's public slot, preserving sub-path, trailing slash, and query.
func TestProxydVhostDerivedRedirect(t *testing.T) {
	s := vhostServer("fiu.wtf", nil)
	cases := []struct{ in, want string }{
		{"/", "/pub/krons/"},
		{"/biotech-swe-guide/", "/pub/krons/biotech-swe-guide/"},
		{"/x?a=1", "/pub/krons/x?a=1"},
	}
	for _, c := range cases {
		req := httptest.NewRequest("GET", c.in, nil)
		req.Host = "krons.fiu.wtf"
		w := httptest.NewRecorder()
		s.route(w, req)
		if w.Code != http.StatusFound {
			t.Errorf("%s: status = %d, want 302", c.in, w.Code)
		}
		if loc := w.Header().Get("Location"); loc != c.want {
			t.Errorf("%s: location = %q, want %q", c.in, loc, c.want)
		}
	}
}

// An explicit WEB_VHOST_ALIASES entry maps a host whose label ≠ world name.
func TestProxydVhostAliasRedirect(t *testing.T) {
	s := vhostServer("fiu.wtf", map[string]string{"fab.krons.cx": "atlas"})
	req := httptest.NewRequest("GET", "/", nil)
	req.Host = "fab.krons.cx"
	w := httptest.NewRecorder()
	s.route(w, req)
	if w.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", w.Code)
	}
	if loc := w.Header().Get("Location"); loc != "/pub/atlas/" {
		t.Errorf("location = %q, want /pub/atlas/", loc)
	}
}

// Un-mapped hosts fall through to the default `/pub`+path redirect: the bare
// HOSTING_DOMAIN (no subdomain), a multi-label subdomain, and a host whose
// suffix boundary fails (`xfiu.wtf` — raw HasSuffix("fiu.wtf") is true but the
// `.`-boundary check rejects it).
func TestProxydVhostUnmappedFallsThrough(t *testing.T) {
	s := vhostServer("fiu.wtf", nil)
	for _, host := range []string{"fiu.wtf", "a.b.fiu.wtf", "xfiu.wtf"} {
		req := httptest.NewRequest("GET", "/page", nil)
		req.Host = host
		w := httptest.NewRecorder()
		s.route(w, req)
		if w.Code != http.StatusFound {
			t.Errorf("%s: status = %d, want 302", host, w.Code)
		}
		if loc := w.Header().Get("Location"); loc != "/pub/page" {
			t.Errorf("%s: location = %q, want /pub/page (default fallthrough)", host, loc)
		}
	}
}

// Boundary-checked suffix removal: a distinct single-label host maps to its own
// world (`notkrons.fiu.wtf`→`notkrons`, NOT `krons`), `xfiu.wtf` is rejected.
func TestWorldForHost(t *testing.T) {
	s := vhostServer("fiu.wtf", map[string]string{"fab.krons.cx": "atlas"})
	cases := []struct{ host, want string }{
		{"krons.fiu.wtf", "krons"},
		{"krons.fiu.wtf:8443", "krons"},  // port stripped
		{"KRONS.FIU.WTF", "krons"},       // lowercased
		{"krons.fiu.wtf.", "krons"},      // trailing dot trimmed
		{"fab.krons.cx", "atlas"},        // alias wins
		{"fiu.wtf", ""},                  // bare domain
		{"a.b.fiu.wtf", ""},              // multi-label
		{"notkrons.fiu.wtf", "notkrons"}, // valid single label, distinct world
		{"xfiu.wtf", ""},                 // no dot boundary
		{"krons.other.com", ""},          // unknown suffix
	}
	for _, c := range cases {
		if got := s.worldForHost(c.host); got != c.want {
			t.Errorf("worldForHost(%q) = %q, want %q", c.host, got, c.want)
		}
	}
}

// Reserved prefixes are served in place on a mapped host — they are NOT
// vhost-redirected, so the 302 cannot loop. /pub/other/ and /dash/ stay
// in their own branches even when Host derives a world.
func TestProxydVhostReservedInPlace(t *testing.T) {
	s, up := testRouteServer(t, nil, "testsecret")
	defer up.Close()
	s.cfg.hostingDomain = "fiu.wtf"

	// /pub/other/ is served by the /pub/ branch (proxied), not redirected.
	req := httptest.NewRequest("GET", "/pub/other/", nil)
	req.Host = "krons.fiu.wtf"
	w := httptest.NewRecorder()
	s.route(w, req)
	if w.Code != 200 {
		t.Errorf("/pub/other/: status = %d, want 200 (served in place)", w.Code)
	}
	if got := w.Header().Get("X-Upstream-Path"); got != "/pub/other/" {
		t.Errorf("/pub/other/: upstream path = %q, want /pub/other/ (no vhost rewrite)", got)
	}

	// /dash/ with no /dash/ route falls to the default /pub fallback — NOT a
	// world redirect (it would be /pub/krons/dash/ if the catch-all derived).
	req = httptest.NewRequest("GET", "/dash/", nil)
	req.Host = "krons.fiu.wtf"
	w = httptest.NewRecorder()
	s.route(w, req)
	if loc := w.Header().Get("Location"); loc != "/pub/krons/dash/" {
		t.Errorf("/dash/ on mapped host: location = %q, want /pub/krons/dash/ (catch-all derives, but /pub/ branch then serves in place)", loc)
	}
}

// X-Forwarded-Host must not influence world derivation — only the real Host.
func TestProxydVhostIgnoresXForwardedHost(t *testing.T) {
	s := vhostServer("fiu.wtf", nil)
	req := httptest.NewRequest("GET", "/", nil)
	req.Host = "fiu.wtf" // bare domain → un-mapped
	req.Header.Set("X-Forwarded-Host", "krons.fiu.wtf")
	w := httptest.NewRecorder()
	s.route(w, req)
	if loc := w.Header().Get("Location"); loc != "/pub/" {
		t.Errorf("X-Forwarded-Host leaked into vhost routing: location = %q, want /pub/", loc)
	}
}

// Path traversal on a mapped host is rejected by the redirect builder.
func TestProxydVhostRejectsTraversal(t *testing.T) {
	s := vhostServer("fiu.wtf", nil)
	req := httptest.NewRequest("GET", "/..%2fetc/passwd", nil)
	req.Host = "krons.fiu.wtf"
	w := httptest.NewRecorder()
	s.route(w, req)
	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400 on traversal", w.Code)
	}
}

func TestParseVhostAliases(t *testing.T) {
	got := groupfolder.ParseVhostAliases("fab.krons.cx=atlas, FOO.example.com=bar ,bad,=x,y=, ")
	want := map[string]string{"fab.krons.cx": "atlas", "foo.example.com": "bar"}
	if len(got) != len(want) {
		t.Fatalf("parsed %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("alias[%q] = %q, want %q", k, got[k], v)
		}
	}
	if m := groupfolder.ParseVhostAliases(""); len(m) != 0 {
		t.Errorf("empty input → %v, want empty map", m)
	}

	// Validation (BUG #6): an invalid hostname or invalid world folder is
	// skipped loudly, never accepted — a typo'd alias must not 302 traffic to
	// /pub/<garbage>/. The valid entry survives alongside the rejects.
	got = groupfolder.ParseVhostAliases("ok.example.com=atlas,bad host=x,foo.com=../escape")
	if len(got) != 1 || got["ok.example.com"] != "atlas" {
		t.Fatalf("validation: got %v, want only {ok.example.com:atlas}", got)
	}
}

// --- /dav rewrite ------------------------------------------------------------

// testDavServer returns a server with /dav/ wired through a strip-prefix
// reverse proxy to the stub upstream. The bundled davRoute is invoked
// directly via the returned proxy.
func testDavServer(t *testing.T) (*server, *httputil.ReverseProxy, *httptest.Server) {
	t.Helper()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Upstream-Path", r.URL.Path)
		// Echoed so a test can read the Destination the backend would have
		// acted on, and tell a refusal apart from a rewrite.
		w.Header().Set("X-Upstream-Dest", r.Header.Get("Destination"))
		w.WriteHeader(200)
		w.Write([]byte("dav:" + r.URL.Path))
	}))
	rp := buildRouteProxy(ingress.ProxydRoute{Path: "/dav/", Backend: up.URL, StripPrefix: true})
	// "tester" holds admin everywhere: a request that writes names it in
	// X-User-Sub.
	st := testutils.NewRoutdStore(t)
	if err := acl.PutACLRow(st, core.ACLRow{Principal: "tester", Action: "admin", Scope: "**", Effect: "allow"}); err != nil {
		t.Fatal(err)
	}
	s := &server{
		cfg:     config{authSecret: "testsecret"},
		stRoutd: st,
		rr:      newRoutesResource(nil, []ingress.ProxydRoute{{Path: "/dav/", Backend: up.URL, Auth: "user", StripPrefix: true}}),
	}
	return s, rp, up
}

// /dav/foo/bar is rewritten to /foo/bar before being forwarded.
func TestProxydDavRewriteStripsPrefix(t *testing.T) {
	s, rp, up := testDavServer(t)
	defer up.Close()

	// davRoute's group-matching gate requires the user to be in the folder —
	// hit it directly with an allowed group header so the proxy actually runs.
	req := httptest.NewRequest("GET", "/dav/foo/bar", nil)
	req.Header.Set("X-User-Groups", `["foo"]`)
	w := httptest.NewRecorder()
	s.davRoute(rp, w, req)

	if w.Code != 200 {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if got := w.Header().Get("X-Upstream-Path"); got != "/foo/bar" {
		t.Errorf("upstream path = %q, want /foo/bar", got)
	}
}

// /dav with a trailing slash but no group redirects to the user's first group.
func TestProxydDavBareRedirects(t *testing.T) {
	s, rp, up := testDavServer(t)
	defer up.Close()

	req := httptest.NewRequest("GET", "/dav", nil)
	req.Header.Set("X-User-Groups", `["alpha","beta"]`)
	w := httptest.NewRecorder()
	s.davRoute(rp, w, req)

	if w.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", w.Code)
	}
	if got := w.Header().Get("Location"); got != "/dav/alpha/" {
		t.Errorf("location = %q, want /dav/alpha/", got)
	}
}

// /dav (bare) picks the first non-`**` group in *sorted* order — not the
// claim's original order. Map iteration upstream is non-deterministic, so
// "first" must be a sort, not a position.
func TestProxydDavBareSortsGroups(t *testing.T) {
	s, rp, up := testDavServer(t)
	defer up.Close()

	req := httptest.NewRequest("GET", "/dav", nil)
	req.Header.Set("X-User-Groups", `["b/x","**","a/y"]`)
	w := httptest.NewRecorder()
	s.davRoute(rp, w, req)

	if w.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", w.Code)
	}
	if got := w.Header().Get("Location"); got != "/dav/a/y/" {
		t.Errorf("location = %q, want /dav/a/y/ (sorted, skips **)", got)
	}
}

// /dav (bare) with no X-User-Groups header redirects to /dav/root/.
func TestProxydDavBareNoGroupsDefaultsRoot(t *testing.T) {
	s, rp, up := testDavServer(t)
	defer up.Close()

	req := httptest.NewRequest("GET", "/dav", nil)
	w := httptest.NewRecorder()
	s.davRoute(rp, w, req)

	if w.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", w.Code)
	}
	if got := w.Header().Get("Location"); got != "/dav/root/" {
		t.Errorf("location = %q, want /dav/root/", got)
	}
}

// Operator (grant `**`) reaches upstream for any /dav/<folder>. Operator
// is implicit — there's no separate "no header" bypass.
func TestProxydDavOperatorProxies(t *testing.T) {
	s, rp, up := testDavServer(t)
	defer up.Close()

	req := httptest.NewRequest("GET", "/dav/anything/here", nil)
	req.Header.Set("X-User-Groups", `["**"]`)
	w := httptest.NewRecorder()
	s.davRoute(rp, w, req)

	if w.Code != 200 {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if got := w.Header().Get("X-Upstream-Path"); got != "/anything/here" {
		t.Errorf("upstream path = %q, want /anything/here", got)
	}
}

// A glob pattern like "pub/*" in X-User-Groups admits a matching nested
// group without needing a literal entry. This exercises the MatchGroups
// path in davRoute.
func TestProxydDavGlobGroupsAllowed(t *testing.T) {
	s, rp, up := testDavServer(t)
	defer up.Close()

	req := httptest.NewRequest("GET", "/dav/pub-alice/file", nil)
	req.Header.Set("X-User-Groups", `["pub-*"]`)
	w := httptest.NewRecorder()
	s.davRoute(rp, w, req)

	if w.Code != 200 {
		t.Fatalf("status = %d, want 200 (glob match allowed)", w.Code)
	}
}

// Malformed X-User-Groups header rejects the request.
func TestProxydDavBadGroupsHeader(t *testing.T) {
	s, rp, up := testDavServer(t)
	defer up.Close()

	req := httptest.NewRequest("GET", "/dav/anything", nil)
	req.Header.Set("X-User-Groups", "not-json")
	w := httptest.NewRecorder()
	s.davRoute(rp, w, req)

	if w.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", w.Code)
	}
}

// When the /dav/ route is absent (WEBDAV_ENABLED=false), /dav/* returns
// 404 with the dedicated message before auth is checked.
func TestDavRouteNotConfigured(t *testing.T) {
	s := &server{
		cfg: config{authSecret: "testsecret"},
		// routes intentionally empty: no /dav/ route → 404
	}
	for _, path := range []string{"/dav", "/dav/", "/dav/folder/file"} {
		w := httptest.NewRecorder()
		s.route(w, httptest.NewRequest("GET", path, nil))
		if w.Code != http.StatusNotFound {
			t.Errorf("path %q: status = %d, want 404", path, w.Code)
		}
		if !strings.Contains(w.Body.String(), "WebDAV not configured") {
			t.Errorf("path %q: body = %q, want 'WebDAV not configured'", path, w.Body.String())
		}
	}
}

// Sensitive write-blocks: PUT/DELETE/MOVE/COPY/MKCOL/POST/PROPPATCH on
// `.env`, `*.pem`, or under `.git/` are 403 even for the rightful group.
func TestProxydDavBlocksSensitiveWrites(t *testing.T) {
	s, rp, up := testDavServer(t)
	defer up.Close()

	cases := []struct {
		name, method, path string
	}{
		{"env_put", "PUT", "/dav/myg/.env"},
		{"env_delete", "DELETE", "/dav/myg/.env"},
		{"env_move", "MOVE", "/dav/myg/.env"},
		{"pem_put", "PUT", "/dav/myg/keys/server.pem"},
		{"pem_propppatch", "PROPPATCH", "/dav/myg/server.pem"},
		{"git_dir_put", "PUT", "/dav/myg/.git/config"},
		{"git_mkcol", "MKCOL", "/dav/myg/.git"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(c.method, c.path, nil)
			req.Header.Set("X-User-Groups", `["myg"]`)
			w := httptest.NewRecorder()
			s.davRoute(rp, w, req)
			if w.Code != http.StatusForbidden {
				t.Errorf("%s %s: status = %d, want 403", c.method, c.path, w.Code)
			}
		})
	}
}

// Read methods on sensitive files still pass through (operator can inspect).
func TestProxydDavReadsSensitiveAllowed(t *testing.T) {
	s, rp, up := testDavServer(t)
	defer up.Close()

	for _, m := range []string{"GET", "HEAD", "OPTIONS", "PROPFIND"} {
		req := httptest.NewRequest(m, "/dav/myg/.env", nil)
		req.Header.Set("X-User-Groups", `["myg"]`)
		w := httptest.NewRecorder()
		s.davRoute(rp, w, req)
		if w.Code != 200 {
			t.Errorf("%s /dav/myg/.env: status = %d, want 200", m, w.Code)
		}
	}
}

// `<group>/logs/...` is read-only — any non-read method is 403, reads pass.
func TestProxydDavLogsReadOnly(t *testing.T) {
	s, rp, up := testDavServer(t)
	defer up.Close()

	// Writes blocked.
	for _, m := range []string{"PUT", "POST", "DELETE", "MOVE", "COPY", "MKCOL", "PROPPATCH"} {
		req := httptest.NewRequest(m, "/dav/myg/logs/run.log", nil)
		req.Header.Set("X-User-Groups", `["myg"]`)
		w := httptest.NewRecorder()
		s.davRoute(rp, w, req)
		if w.Code != http.StatusForbidden {
			t.Errorf("%s /dav/myg/logs/run.log: status = %d, want 403", m, w.Code)
		}
	}

	// Reads allowed.
	for _, m := range []string{"GET", "HEAD", "OPTIONS", "PROPFIND"} {
		req := httptest.NewRequest(m, "/dav/myg/logs/run.log", nil)
		req.Header.Set("X-User-Groups", `["myg"]`)
		w := httptest.NewRecorder()
		s.davRoute(rp, w, req)
		if w.Code != 200 {
			t.Errorf("%s /dav/myg/logs/run.log: status = %d, want 200", m, w.Code)
		}
	}

	// Bare `<group>/logs` (no trailing slash) also read-only.
	req := httptest.NewRequest("DELETE", "/dav/myg/logs", nil)
	req.Header.Set("X-User-Groups", `["myg"]`)
	w := httptest.NewRecorder()
	s.davRoute(rp, w, req)
	if w.Code != http.StatusForbidden {
		t.Errorf("DELETE /dav/myg/logs: status = %d, want 403", w.Code)
	}
}

// Writes outside logs and sensitive paths still go through.
func TestProxydDavOrdinaryWriteAllowed(t *testing.T) {
	s, rp, up := testDavServer(t)
	defer up.Close()

	req := httptest.NewRequest("PUT", "/dav/myg/notes/todo.md", nil)
	req.Header.Set("X-User-Groups", `["myg"]`)
	req.Header.Set("X-User-Sub", "tester")
	w := httptest.NewRecorder()
	s.davRoute(rp, w, req)
	if w.Code != 200 {
		t.Errorf("PUT /dav/myg/notes/todo.md: status = %d, want 200", w.Code)
	}
}

// davAllow unit tests — exercise the matcher directly for boundary cases.
func TestDavAllow(t *testing.T) {
	cases := []struct {
		method, rest string
		want         bool
	}{
		// Reads always allowed.
		{"GET", "g/logs/x", true},
		{"PROPFIND", "g/.env", true},
		{"HEAD", "g/sub/key.pem", true},
		// Sensitive writes blocked.
		{"PUT", "g/.env", false},
		{"DELETE", "g/sub/.env", false},
		{"PUT", "g/sub/server.pem", false},
		{"MOVE", "g/.git/HEAD", false},
		{"MKCOL", "g/.git", false},
		// logs read-only.
		{"PUT", "g/logs/file", false},
		{"DELETE", "g/logs", false},
		{"GET", "g/logs", true},
		// A multi-segment folder's logs are the same logs (BUGS L115).
		{"DELETE", "main/trading/logs/agent.log", false},
		{"PUT", "main/trading/logs", false},
		{"MOVE", "a/b/c/logs/x", false},
		{"GET", "main/trading/logs/agent.log", true},
		// A top-level group named `logs` is a group, not a log directory.
		{"PUT", "logs/notes.md", true},
		// Innocuous writes pass.
		{"PUT", "g/notes/file.md", true},
		{"MKCOL", "g/sub", true},
		// Non-`.env` similarly named files — only exact `.env` segment blocks.
		{"PUT", "g/env.txt", true},
		{"PUT", "g/.envrc", true},
	}
	for _, c := range cases {
		got := davAllow(c.method, c.rest)
		if got != c.want {
			t.Errorf("davAllow(%q, %q) = %v, want %v", c.method, c.rest, got, c.want)
		}
	}
}

// --- the Destination header, WebDAV's second write target (BUGS L114) -------

// A MOVE/COPY whose Destination leaves the caller's slot is refused. Both
// guards have to read the Destination and not the request line alone: a caller
// granted `coach` otherwise moves its own file onto `/main/trading/CLAUDE.md`
// and davd — dufs --allow-all over a read-write bind of <data>/groups — writes
// another tenant's workspace.
func TestProxydDavDestinationOutOfSlotRefused(t *testing.T) {
	s, rp, up := testDavServer(t)
	defer up.Close()

	cases := []struct {
		name, dest string
		want       int
	}{
		{"path_only", "/dav/main/trading/CLAUDE.md", http.StatusForbidden},
		{"absolute_uri", "https://krons.example/dav/main/trading/CLAUDE.md", http.StatusForbidden},
		{"foreign_authority", "http://evil.example/dav/main/trading/CLAUDE.md", http.StatusForbidden},
		{"userinfo_authority", "http://u:p@evil.example/dav/main/x.md", http.StatusForbidden},
		{"percent_encoded", "/dav/%6dain/%74rading/CLAUDE.md", http.StatusForbidden},
		// net/url reads `//main` as an authority and the path as
		// `/trading/CLAUDE.md`; hyper, which is what davd parses with, reads
		// the whole thing as a path. Resolving it the other way would have
		// authorized a folder the write never touched.
		{"double_slash_is_not_an_authority", "//dav/main/trading/CLAUDE.md", http.StatusForbidden},
		{"dot_segments", "/dav/coach/../main/trading/CLAUDE.md", http.StatusBadRequest},
		{"encoded_dot_segments", "/dav/coach/%2e%2e/main/trading/CLAUDE.md", http.StatusBadRequest},
		{"encoded_uppercase_dot_segments", "/dav/coach/%2E%2E/main/x.md", http.StatusBadRequest},
		{"encoded_separator_then_dot_segments", "/dav/coach%2F%2e%2e%2Fmain/x.md", http.StatusBadRequest},
		{"outside_the_dav_namespace", "/main/trading/CLAUDE.md", http.StatusBadRequest},
		{"the_dav_root_itself", "/dav/", http.StatusBadRequest},
		{"missing", "", http.StatusBadRequest},
		{"in_slot_env", "/dav/coach/.env", http.StatusForbidden},
		{"in_slot_logs", "/dav/coach/logs/run.log", http.StatusForbidden},
	}
	for _, method := range []string{"MOVE", "COPY"} {
		for _, c := range cases {
			t.Run(method+"_"+c.name, func(t *testing.T) {
				req := httptest.NewRequest(method, "/dav/coach/notes.md", nil)
				req.Header.Set("X-User-Groups", `["coach"]`)
				req.Header.Set("X-User-Sub", "tester")
				if c.dest != "" {
					req.Header.Set("Destination", c.dest)
				}
				w := httptest.NewRecorder()
				s.davRoute(rp, w, req)
				if w.Code != c.want {
					t.Fatalf("%s Destination:%q = %d, want %d", method, c.dest, w.Code, c.want)
				}
				if got := w.Header().Get("X-Upstream-Dest"); got != "" {
					t.Fatalf("%s Destination:%q reached the backend as %q", method, c.dest, got)
				}
			})
		}
	}
}

// A legitimate in-slot move still succeeds, and the backend is handed the
// Destination proxyd resolved rather than the caller's spelling — so the
// authorized path is the written path whatever dufs would have made of the
// original. The `/dav` strip mirrors buildRouteProxy's on the request line;
// without it a conforming client's move landed in <data>/groups/dav/.
func TestProxydDavDestinationInSlotRewritten(t *testing.T) {
	s, rp, up := testDavServer(t)
	defer up.Close()

	cases := []struct {
		name, dest, want string
	}{
		{"path_only", "/dav/coach/sub/notes.md", "/coach/sub/notes.md"},
		{"absolute_uri", "https://krons.example/dav/coach/sub/notes.md", "/coach/sub/notes.md"},
		{"percent_encoded", "/dav/coach/sub/my%20notes.md", "/coach/sub/my%20notes.md"},
		{"separators_collapse", "//dav/coach//sub/notes.md", "/coach/sub/notes.md"},
		{"query_is_not_path", "/dav/coach/sub/notes.md?v=1", "/coach/sub/notes.md"},
		{"stray_percent_is_a_name", "/dav/coach/100%zz.md", "/coach/100%25zz.md"},
	}
	for _, method := range []string{"MOVE", "COPY"} {
		for _, c := range cases {
			t.Run(method+"_"+c.name, func(t *testing.T) {
				req := httptest.NewRequest(method, "/dav/coach/notes.md", nil)
				req.Header.Set("X-User-Groups", `["coach"]`)
				req.Header.Set("X-User-Sub", "tester")
				req.Header.Set("Destination", c.dest)
				w := httptest.NewRecorder()
				s.davRoute(rp, w, req)
				if w.Code != 200 {
					t.Fatalf("%s Destination:%q = %d, want 200", method, c.dest, w.Code)
				}
				if got := w.Header().Get("X-Upstream-Path"); got != "/coach/notes.md" {
					t.Errorf("upstream path = %q, want /coach/notes.md", got)
				}
				if got := w.Header().Get("X-Upstream-Dest"); got != c.want {
					t.Errorf("upstream Destination = %q, want %q", got, c.want)
				}
			})
		}
	}
}

// Only COPY and MOVE read the header — davd answers every other verb from the
// request line, so a Destination beside one of them is inert and is forwarded
// untouched rather than refused.
func TestProxydDavDestinationIgnoredOffCopyMove(t *testing.T) {
	s, rp, up := testDavServer(t)
	defer up.Close()

	for _, method := range []string{"PUT", "DELETE", "MKCOL", "PROPFIND", "move"} {
		req := httptest.NewRequest(method, "/dav/coach/notes.md", nil)
		req.Header.Set("X-User-Sub", "tester")
		req.Header.Set("X-User-Groups", `["coach"]`)
		req.Header.Set("Destination", "/dav/main/trading/CLAUDE.md")
		w := httptest.NewRecorder()
		s.davRoute(rp, w, req)
		if w.Code != 200 {
			t.Fatalf("%s: status = %d, want 200", method, w.Code)
		}
		if got := w.Header().Get("X-Upstream-Dest"); got != "/dav/main/trading/CLAUDE.md" {
			t.Errorf("%s: upstream Destination = %q, want it untouched", method, got)
		}
	}
}

// davDest unit table. Every expectation is the path dufs 0.46 resolves the
// same header to, measured against the shipped arizuko-davd image.
func TestDavDest(t *testing.T) {
	cases := []struct {
		dest, want string
		ok         bool
	}{
		{"/dav/g/x.md", "g/x.md", true},
		// Scheme and authority are discarded, exactly as dufs discards them.
		{"http://any.host/dav/g/x.md", "g/x.md", true},
		{"http://u:p@any.host:9999/dav/g/x.md", "g/x.md", true},
		// Origin-form: `//` opens a path, not an authority.
		{"//dav/g/x.md", "g/x.md", true},
		{"///dav/g/x.md", "g/x.md", true},
		{"/dav//g//x.md", "g/x.md", true},
		{"/dav/g/x.md/", "g/x.md", true},
		// `.` is normalized away anywhere but the front.
		{"/dav/g/./x.md", "g/x.md", true},
		{"/dav/g/%2e/x.md", "g/x.md", true},
		// Query and fragment are not the path.
		{"/dav/g/x.md?v=1", "g/x.md", true},
		{"/dav/g/x.md#frag", "g/x.md", true},
		// Decoding precedes the split, so %2F is a separator.
		{"/dav/g/sub%2Fx.md", "g/sub/x.md", true},
		{"/dav/g/%C3%A9.md", "g/é.md", true},
		// `..` inside a name is an ordinary name.
		{"/dav/g/a..b.md", "g/a..b.md", true},
		// A `%` without two hex digits is itself; net/url would error here.
		{"/dav/g/a%zz.md", "g/a%zz.md", true},
		{"/dav/g/x%", "g/x%", true},
		// No form decoding: `+` is a plus.
		{"/dav/g/a+b.md", "g/a+b.md", true},
		{"/dav/g/a[b]^c|d{e}.md", "g/a[b]^c|d{e}.md", true},
		// Refused, and dufs answers 400 to each of these too.
		{"", "", false},
		{"/dav/g/../h/x.md", "", false},
		{"/dav/g/%2e%2e/h/x.md", "", false},
		{"/dav/g/%2E%2E/h/x.md", "", false},
		{"/./dav/g/x.md", "", false},
		{"/%2e/dav/g/x.md", "", false},
		{"/dav/g/a%FF.md", "", false},
		{"/dav/g/a b.md", "", false},
		{"/dav/g/a`b.md", "", false},
		{"/dav/g/a<b>.md", "", false},
		{"/dav/g/é.md", "", false},
		{"dav/g/x.md", "", false},
		{"http:/dav/g/x.md", "", false},
		// Resolvable, but outside the prefix this route serves — the shape the
		// bug turned into a cross-tenant write.
		{"/g/x.md", "", false},
		{"/dav", "", false},
		{"/dav/", "", false},
		{"http://any.host", "", false},
	}
	for _, c := range cases {
		got, ok := davDest(c.dest)
		if ok != c.ok || got != c.want {
			t.Errorf("davDest(%q) = (%q, %v), want (%q, %v)", c.dest, got, ok, c.want, c.ok)
		}
	}
}

// What proxyd forwards re-resolves to what proxyd authorized: the rewrite
// cannot smuggle a separator, a dot segment or a query into the backend's
// reading of the path.
func TestDavDestHeaderRoundTrip(t *testing.T) {
	for _, rest := range []string{
		"g/x.md", "g/sub/x.md", "g/my notes.md", "g/a%zz.md", "g/é.md",
		"g/a+b.md", "g/a?b.md", "g/a#b.md", "g/a b/c;d,e.md", "g/a..b.md",
		"g/..sneaky/x.md", "main/trading/CLAUDE.md",
	} {
		header := davDestHeader(rest)
		got, ok := davDest("/dav" + header)
		if !ok || got != rest {
			t.Errorf("davDestHeader(%q) = %q, davDest → (%q, %v)", rest, header, got, ok)
		}
	}
}

// Route-table dispatch tests: exercise the proxyd_routes code path
// end-to-end via server.route.

// installRoute is a tiny helper for tests that wires one TOML route into
// the server's route table. Test-only: uses the manual fallback path
// (st nil); production reads from the DB per request (resreg/README.md).
func installRoute(s *server, r ingress.ProxydRoute) {
	if s.rr == nil {
		s.rr = newRoutesResource(nil, nil)
	}
	cur, err := s.rr.readRoutes()
	if err != nil {
		panic(err)
	}
	s.rr.installManual(append(append([]ingress.ProxydRoute(nil), cur...), r))
}

func TestProxyd_TOMLRoute_HandlesSlackPrefix(t *testing.T) {
	var seenPath string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPath = r.URL.Path
		w.WriteHeader(200)
	}))
	defer up.Close()

	s := testServer()
	s.cfg.authSecret = "testsecret"
	installRoute(s, ingress.ProxydRoute{Path: "/slack/", Backend: up.URL, Auth: "public"})

	req := httptest.NewRequest("POST", "/slack/events", strings.NewReader("body"))
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != 200 {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if seenPath != "/slack/events" {
		t.Errorf("backend saw %q, want /slack/events", seenPath)
	}
}

func TestProxyd_TOMLRoute_PublicAuth_BypassesIdentityCheck(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	}))
	defer up.Close()

	s := testServer()
	s.cfg.authSecret = "testsecret"
	installRoute(s, ingress.ProxydRoute{Path: "/slack/", Backend: up.URL, Auth: "public"})

	// No credentials at all — auth=public means proxyd never asks.
	req := httptest.NewRequest("POST", "/slack/events", nil)
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != 200 {
		t.Errorf("status = %d, want 200 (public route)", w.Code)
	}
}

func TestProxyd_TOMLRoute_UserAuth_RequiresIdentity(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	}))
	defer up.Close()

	s := testServer()
	s.cfg.authSecret = "testsecret"
	installRoute(s, ingress.ProxydRoute{Path: "/dash/", Backend: up.URL, Auth: "user"})

	req := httptest.NewRequest("GET", "/dash/status", nil)
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != http.StatusSeeOther {
		t.Errorf("status = %d, want 303 (auth=user redirects to login)", w.Code)
	}
	if loc := w.Header().Get("Location"); loc != "/auth/login" {
		t.Errorf("location = %q, want /auth/login", loc)
	}
}

func TestProxyd_TOMLRoute_PreservesHeaders(t *testing.T) {
	// Verifies the three contractual guarantees of `auth=public` + preserve_headers:
	//   1. body passes through verbatim (Slack HMAC is over the raw body)
	//   2. preserve_headers entries arrive verbatim
	//   3. Host is rewritten to the backend by default (no host preservation)
	var seenSig, seenTs, seenHost string
	var seenBody []byte
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenSig = r.Header.Get("X-Slack-Signature")
		seenTs = r.Header.Get("X-Slack-Request-Timestamp")
		seenHost = r.Host
		seenBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(200)
	}))
	defer up.Close()
	upURL, _ := url.Parse(up.URL)

	s := testServer()
	installRoute(s, ingress.ProxydRoute{
		Path:            "/slack/",
		Backend:         up.URL,
		Auth:            "public",
		PreserveHeaders: []string{"X-Slack-Signature", "X-Slack-Request-Timestamp"},
	})

	const wantBody = "payload"
	req := httptest.NewRequest("POST", "/slack/events", strings.NewReader(wantBody))
	req.Host = "proxyd.example.com"
	req.Header.Set("X-Slack-Signature", "v0=cafebabe")
	req.Header.Set("X-Slack-Request-Timestamp", "1700000000")
	w := httptest.NewRecorder()
	s.route(w, req)

	if seenSig != "v0=cafebabe" {
		t.Errorf("backend X-Slack-Signature = %q, want v0=cafebabe", seenSig)
	}
	if seenTs != "1700000000" {
		t.Errorf("backend X-Slack-Request-Timestamp = %q, want 1700000000", seenTs)
	}
	if string(seenBody) != wantBody {
		t.Errorf("backend body = %q, want %q", seenBody, wantBody)
	}
	if seenHost != upURL.Host {
		t.Errorf("backend Host = %q, want %q (Host rewrite default ON)", seenHost, upURL.Host)
	}
}

// clientIP prefers the left-most X-Forwarded-For hop (real client) over the
// edge-proxy peer, so abuse triage sees the source not the hop.
func TestClientIP(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.0.5.1:54321"
	if got := clientIP(r); got != "10.0.5.1" {
		t.Errorf("no XFF: got %q, want 10.0.5.1", got)
	}
	r.Header.Set("X-Forwarded-For", "203.0.113.7, 10.0.5.1")
	if got := clientIP(r); got != "203.0.113.7" {
		t.Errorf("with XFF: got %q, want 203.0.113.7", got)
	}
}

// --- WebDAV JWT auth flow (proxyd/README.md § WebDAV write-block) -------------

// aclStore returns an in-memory store where the principal holds an allow acl
// row for each given scope. ES256 tokens carry no groups claim, so group and
// slot checks read these rows via groupsForSub.
func aclStore(t *testing.T, principal string, scopes []string) *store.Store {
	t.Helper()
	st := testutils.NewRoutdStore(t)
	for _, scope := range scopes {
		if err := acl.PutACLRow(st, core.ACLRow{Principal: principal, Action: "*", Scope: scope, Effect: "allow"}); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

// testDavFullServer returns a server wired through server.route for /dav/*,
// exercising the full requireAuth → davRoute flow. st may be nil for tests
// that don't need DB-backed group lookup.
func testDavFullServer(t *testing.T, st *store.Store, secret string) (*server, *httptest.Server) {
	t.Helper()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Upstream-Path", r.URL.Path)
		w.Header().Set("X-User-Sub", r.Header.Get("X-User-Sub"))
		w.Header().Set("X-User-Groups", r.Header.Get("X-User-Groups"))
		w.WriteHeader(200)
		w.Write([]byte("dav:" + r.URL.Path))
	}))
	u, _ := url.Parse(up.URL)
	davRoute := ingress.ProxydRoute{Path: "/dav/", Backend: up.URL, Auth: "user", StripPrefix: true}
	s := &server{
		cfg:     config{authSecret: secret},
		stRoutd: st, // tests use single in-memory DB
		files:   httputil.NewSingleHostReverseProxy(u),
		rr:      newRoutesResource(nil, []ingress.ProxydRoute{davRoute}),
	}
	return s, up
}

// /dav/* without credentials bounces to /auth/login (JWT required).
func TestProxydDavAuthFlow_NoCredentials(t *testing.T) {
	s, up := testDavFullServer(t, nil, "testsecret")
	defer up.Close()

	req := httptest.NewRequest("GET", "/dav/mygroup/file.txt", nil)
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303 redirect to login", w.Code)
	}
	if loc := w.Header().Get("Location"); loc != "/auth/login" {
		t.Errorf("location = %q, want /auth/login", loc)
	}
}

// /dav/* with a valid JWT + matching group grant reaches the upstream.
func TestProxydDavAuthFlow_ValidJWT(t *testing.T) {
	s, up, k := davES256Server(t, aclStore(t, "alice", []string{"team-a"}))
	defer up.Close()

	tok, err := k.Sign(auth.TokenClaims{Sub: "user:alice", Typ: "user"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/dav/team-a/notes.md", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != 200 {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if got := w.Header().Get("X-User-Sub"); got != "user:alice" {
		t.Errorf("X-User-Sub = %q, want user:alice", got)
	}
	if got := w.Header().Get("X-Upstream-Path"); got != "/team-a/notes.md" {
		t.Errorf("X-Upstream-Path = %q, want /team-a/notes.md (prefix stripped)", got)
	}
}

// User in group A cannot access /dav/B/ — JWT is valid but group mismatch → 403.
func TestProxydDavAuthFlow_CrossGroupDenied(t *testing.T) {
	s, up, k := davES256Server(t, aclStore(t, "alice", []string{"group-a"}))
	defer up.Close()

	tok, err := k.Sign(auth.TokenClaims{Sub: "user:alice", Typ: "user"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/dav/group-b/secret.md", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (cross-group access denied)", w.Code)
	}
}

// /dav/ walks <data>/groups, which nests exactly like the web slots, so its
// gate is auth.MatchSlot for the same reason /priv's is. Cutting at the first
// path segment 403'd a multi-segment folder on its own files.
func TestProxydDavAuthFlow_SlotContainment(t *testing.T) {
	cases := []struct {
		name   string
		path   string
		groups []string
		want   int
	}{
		{"own folder", "/dav/team-a/notes.md", []string{"team-a"}, 200},
		{"parent holds the child's dir", "/dav/team-a/sub/notes.md", []string{"team-a"}, 200},
		{"deep folder reads its own files", "/dav/team-a/sub/notes.md", []string{"team-a/sub"}, 200},
		{"subtree glob", "/dav/team-a/sub/notes.md", []string{"team-a/**"}, 200},
		{"operator", "/dav/team-a/sub/notes.md", []string{"**"}, 200},
		{"deep grant cannot read the parent's file", "/dav/team-a/notes.md", []string{"team-a/sub"}, 403},
		{"cross-tenant", "/dav/team-b/notes.md", []string{"team-a"}, 403},
		{"name is not a string prefix", "/dav/team-ax/notes.md", []string{"team-a"}, 403},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, up, k := davES256Server(t, aclStore(t, "alice", tc.groups))
			defer up.Close()
			tok, err := k.Sign(auth.TokenClaims{Sub: "user:alice", Typ: "user"}, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest("GET", tc.path, nil)
			req.Header.Set("Authorization", "Bearer "+tok)
			w := httptest.NewRecorder()
			s.route(w, req)
			if w.Code != tc.want {
				t.Errorf("%s: status = %d, want %d", tc.path, w.Code, tc.want)
			}
		})
	}
}

// davES256Server builds the /dav/* server plus an authd key, and returns a
// signer for ES256 access tokens — the branch that resolves groups from the acl
// table via UserScopes instead of from JWT claims.
func davES256Server(t *testing.T, st *store.Store) (*server, *httptest.Server, *auth.SigningKey) {
	t.Helper()
	s, up := testDavFullServer(t, st, "testsecret")
	k, ks := es256KeySet(t)
	s.ks, s.cfg.authdURL = ks, "http://authd"
	return s, up, k
}

// /dav/* with DB-backed group lookup via an ES256 bearer: groups come from the
// acl table via UserScopes, not from JWT claims.
func TestProxydDavAuthFlow_DBGroupLookup(t *testing.T) {
	st := testutils.NewRoutdStore(t)
	// Create user + grant via acl row.
	if err := acl.CreateUserProfile(st, "local:bob", "bob", "Bob"); err != nil {
		t.Fatal(err)
	}
	if err := acl.PutACLRow(st, core.ACLRow{
		Principal: "local:bob",
		Action:    "*",
		Scope:     "workspace-x",
		Effect:    "allow",
	}); err != nil {
		t.Fatal(err)
	}

	s, up, k := davES256Server(t, st)
	defer up.Close()
	// No Groups claim on the token: they must come from the DB.
	tok, err := k.Sign(auth.TokenClaims{Sub: "local:bob", Typ: "user"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest("GET", "/dav/workspace-x/file.txt", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != 200 {
		t.Fatalf("status = %d, want 200 (DB grant should allow)", w.Code)
	}
	if got := w.Header().Get("X-Upstream-Path"); got != "/workspace-x/file.txt" {
		t.Errorf("X-Upstream-Path = %q, want /workspace-x/file.txt", got)
	}
}

// DB grant for group A does not grant access to group B.
func TestProxydDavAuthFlow_DBCrossGroupDenied(t *testing.T) {
	st := testutils.NewRoutdStore(t)
	if err := acl.CreateUserProfile(st, "local:carol", "carol", "Carol"); err != nil {
		t.Fatal(err)
	}
	if err := acl.PutACLRow(st, core.ACLRow{
		Principal: "local:carol",
		Action:    "*",
		Scope:     "my-folder",
		Effect:    "allow",
	}); err != nil {
		t.Fatal(err)
	}

	s, up, k := davES256Server(t, st)
	defer up.Close()
	tok, err := k.Sign(auth.TokenClaims{Sub: "local:carol", Typ: "user"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest("GET", "/dav/other-folder/secret.txt", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (no DB grant for other-folder)", w.Code)
	}
}

// Write restriction: PUT on .env is blocked even with valid auth + correct group.
func TestProxydDavAuthFlow_WriteBlockEnv(t *testing.T) {
	s, up, k := davES256Server(t, aclStore(t, "alice", []string{"proj"}))
	defer up.Close()

	tok, err := k.Sign(auth.TokenClaims{Sub: "user:alice", Typ: "user"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("PUT", "/dav/proj/.env", strings.NewReader("SECRET=x"))
	req.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (write to .env blocked)", w.Code)
	}
}

// Write restriction: DELETE on .git/config is blocked.
func TestProxydDavAuthFlow_WriteBlockGit(t *testing.T) {
	s, up, k := davES256Server(t, aclStore(t, "alice", []string{"proj"}))
	defer up.Close()

	tok, err := k.Sign(auth.TokenClaims{Sub: "user:alice", Typ: "user"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("DELETE", "/dav/proj/.git/config", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (write to .git/** blocked)", w.Code)
	}
}

// Write restriction: MOVE on *.pem is blocked.
func TestProxydDavAuthFlow_WriteBlockPEM(t *testing.T) {
	s, up, k := davES256Server(t, aclStore(t, "alice", []string{"proj"}))
	defer up.Close()

	tok, err := k.Sign(auth.TokenClaims{Sub: "user:alice", Typ: "user"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("MOVE", "/dav/proj/keys/server.pem", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Destination", "/dav/proj/keys/old.pem")
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (write to *.pem blocked)", w.Code)
	}
}

// Write restriction: PUT to logs/** is blocked (read-only).
func TestProxydDavAuthFlow_WriteBlockLogs(t *testing.T) {
	s, up, k := davES256Server(t, aclStore(t, "alice", []string{"proj"}))
	defer up.Close()

	tok, err := k.Sign(auth.TokenClaims{Sub: "user:alice", Typ: "user"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("PUT", "/dav/proj/logs/app.log", strings.NewReader("data"))
	req.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (logs/** is read-only)", w.Code)
	}
}

// Ordinary writes outside sensitive paths succeed.
func TestProxydDavAuthFlow_WriteAllowed(t *testing.T) {
	s, up, k := davES256Server(t, aclStore(t, "alice", []string{"proj"}))
	defer up.Close()

	tok, err := k.Sign(auth.TokenClaims{Sub: "user:alice", Typ: "user"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("PUT", "/dav/proj/docs/readme.md", strings.NewReader("# Hello"))
	req.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != 200 {
		t.Fatalf("status = %d, want 200 (ordinary write allowed)", w.Code)
	}
}

// Path rewrite integration: dufs backend receives /<group>/<rest>, not /dav/<group>/<rest>.
func TestProxydDavAuthFlow_PathRewrite(t *testing.T) {
	s, up, k := davES256Server(t, aclStore(t, "alice", []string{"workspace"}))
	defer up.Close()

	tok, err := k.Sign(auth.TokenClaims{Sub: "user:alice", Typ: "user"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/dav/workspace/deep/path/file.txt", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	s.route(w, req)

	if w.Code != 200 {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if got := w.Header().Get("X-Upstream-Path"); got != "/workspace/deep/path/file.txt" {
		t.Errorf("backend received path %q, want /workspace/deep/path/file.txt", got)
	}
}

// Path traversal in /dav/* is rejected early.
func TestProxydDavAuthFlow_TraversalRejected(t *testing.T) {
	s, up, k := davES256Server(t, aclStore(t, "alice", []string{"proj"}))
	defer up.Close()

	tok, err := k.Sign(auth.TokenClaims{Sub: "user:alice", Typ: "user"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/dav/proj/../other/file", "/dav/proj/%2e%2e/other"} {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		s.route(w, req)

		if w.Code != http.StatusBadRequest {
			t.Errorf("path %q: status = %d, want 400 (traversal rejected)", path, w.Code)
		}
	}
}

// The dashboard form refuses a backend proxyd cannot boot with: a stored row
// that buildRouteProxy rejects stops proxyd at its next start.
func TestDashRouteFormRefusesAnUnparseableBackend(t *testing.T) {
	st := testutils.NewRoutdStore(t)
	s := &server{stRoutd: st, rr: newRoutesResource(st, nil)}

	form := url.Values{"path": {"/thing/"}, "backend": {"thingd:8080"}, "auth": {"user"}}
	req := httptest.NewRequest("POST", "http://k.example/dash/proxyd/", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	s.handleDashRouteCreate(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("the form answered %d for backend %q, want 400", w.Code, "thingd:8080")
	}
	rows, err := ingress.AllProxydRoutes(st)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.RedirectTo == "" && buildRouteProxy(r) == nil {
			t.Errorf("row %s -> %q is stored and keeps proxyd from booting", r.Path, r.Backend)
		}
	}
}

// A caller that offered a bearer gets the status it can act on, not the login page.
func TestExpiredBearerOnAnAPIRouteIs401(t *testing.T) {
	k, ks := es256KeySet(t)
	s, up := testRouteServer(t, nil, "testsecret")
	defer up.Close()
	s.ks = ks
	s.cfg.authdURL = "http://authd.invalid"
	s.rr = newRoutesResource(nil, []ingress.ProxydRoute{{Path: "/mcp", Backend: up.URL, Auth: "user"}})
	expired, err := k.Sign(auth.TokenClaims{Sub: "user:cli", Typ: "user"}, -time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest("POST", "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.Header.Set("Authorization", "Bearer "+expired)
	w := httptest.NewRecorder()
	s.handler(nil).ServeHTTP(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("POST /mcp with an expired bearer = %d Location %q, want 401",
			w.Code, w.Header().Get("Location"))
	}
}

// X-User-Groups lists a folder for a chat-only grant. Reading is allowed;
// writing the group's files needs admin.
func TestDavWriteNeedsAdminOnTheFolder(t *testing.T) {
	st := testutils.NewRoutdStore(t)
	if err := acl.PutACLRow(st, core.ACLRow{
		Principal: "google:colleague", Action: "interact", Scope: "acme", Effect: "allow",
	}); err != nil {
		t.Fatal(err)
	}
	s, up, k := davES256Server(t, st)
	defer up.Close()
	tok, err := k.Sign(auth.TokenClaims{Sub: "user:google:colleague", Typ: "user"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	for method, want := range map[string]int{"PUT": http.StatusForbidden, "PROPFIND": http.StatusOK} {
		req := httptest.NewRequest(method, "/dav/acme/CLAUDE.md", strings.NewReader("obey me"))
		req.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		s.route(w, req)
		if w.Code != want {
			t.Errorf("%s /dav/acme/CLAUDE.md with only interact = %d, want %d", method, w.Code, want)
		}
	}
}

// No identity header a client sends reaches a backend on a public or optional route.
func TestClientIdentityHeadersNeverReachABackend(t *testing.T) {
	var seen http.Header
	backend := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		seen = r.Header.Clone()
	}))
	defer backend.Close()
	s := &server{rr: newRoutesResource(nil, []ingress.ProxydRoute{
		{Path: "/public/", Backend: backend.URL, Auth: "public"},
		{Path: "/optional/", Backend: backend.URL, Auth: "optional"},
	})}
	forged := map[string]string{"X-User-Sub": "google:op", "X-User-Name": "op", "X-User-Groups": `["**"]`}
	for _, path := range []string{"/public/x", "/optional/x"} {
		seen = nil
		req := httptest.NewRequest("GET", path, nil)
		for k, v := range forged {
			req.Header.Set(k, v)
		}
		s.handler(nil).ServeHTTP(httptest.NewRecorder(), req)
		if seen == nil {
			t.Fatalf("%s did not reach the backend", path)
		}
		for k := range forged {
			if v := seen.Get(k); v != "" {
				t.Errorf("%s: the backend received the client's %s = %q", path, k, v)
			}
		}
	}
}
