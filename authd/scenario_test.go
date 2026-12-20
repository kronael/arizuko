package main

// Daemon-level + HTTP-integration security scenarios for authd, the system's
// token authority (authd/README.md). These spin a real httptest server on the authd
// mux and verify through the go-oidc RemoteKeySet network path (auth.FetchKeys)
// — the same code every backend runs — so a regression in key serving,
// rotation windows, refresh rotation, or cross-deployment isolation fails here.
//
// The in-process unit coverage lives in authd_test.go; this file owns the
// network-path and end-to-end lifecycle assertions that unit tests cannot make.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/objstore/dynstore"
	"github.com/kronael/arizuko/objstore/dynstore/dyntest"
)

// openSecondDB opens a second, independent authd deployment with its own
// keypair. Every dyntest.Store is a namespace of its own, so it shares nothing
// with testDB's.
func openSecondDB(t *testing.T) (*dynstore.Store, error) {
	t.Helper()
	db := dyntest.Store(t)
	if err := ensureStorage(db); err != nil {
		return nil, err
	}
	return db, nil
}

func newServer(t *testing.T, a *Authd) (*server, *httptest.Server) {
	t.Helper()
	srv := &server{a: a, serviceSecrets: map[string]string{"boot-routd": "service:routd"}}
	ts := httptest.NewServer(srv.mux(nil))
	t.Cleanup(ts.Close)
	return srv, ts
}

// fetchVerify is a cold verifier: a fresh RemoteKeySet over the live /v1/keys,
// exactly what a just-started backend does. Cold each call so we observe the
// CURRENT published key set, not a stale cache.
func fetchVerify(t *testing.T, baseURL, token string) error {
	t.Helper()
	ks, err := auth.FetchKeys(context.Background(), baseURL)
	if err != nil {
		t.Fatalf("fetch keys: %v", err)
	}
	_, err = auth.VerifyToken(token, ks)
	return err
}

func postJSON(t *testing.T, url string, body any) (*http.Response, map[string]any) {
	t.Helper()
	b, _ := json.Marshal(body)
	resp, err := http.Post(url, "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if resp.Body != nil {
		_ = json.NewDecoder(resp.Body).Decode(&out)
		resp.Body.Close()
	}
	return resp, out
}

// postRefresh presents raw as the refresh_token cookie, as proxyd does.
func postRefresh(t *testing.T, base, raw string) (*http.Response, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, base+"/v1/refresh", nil)
	req.AddCookie(&http.Cookie{Name: "refresh_token", Value: raw})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	resp.Body.Close()
	return resp, out
}

// postServiceToken exchanges via the authd/README.md shape: secret in the
// Authorization header, daemon name in the body.
func postServiceToken(t *testing.T, url, daemon, secret string) (*http.Response, map[string]any) {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"daemon": daemon})
	req, _ := http.NewRequest(http.MethodPost, url, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if resp.Body != nil {
		_ = json.NewDecoder(resp.Body).Decode(&out)
		resp.Body.Close()
	}
	return resp, out
}

// HTTP-integration: a freshly minted token verifies end-to-end through
// FetchKeys (RemoteKeySet hits /v1/keys over the wire). Verification is offline
// (ARCHITECTURE.md § Decided, and why).
func TestHTTPFetchKeysVerifiesMintedToken(t *testing.T) {
	db := testDB(t)
	a := newTestAuthd(t, db)
	_, ts := newServer(t, a)

	tok, err := a.MintForSubject("user:9", "user", nil, []string{"tasks:read"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := fetchVerify(t, ts.URL, tok); err != nil {
		t.Fatalf("freshly minted token must verify over the network path: %v", err)
	}
}

// HTTP-integration: a token minted by server A must be REJECTED by a verifier
// pointed at server B (a different deployment with different keys). Guards the
// blast-radius boundary — one mint authority does not authorize against
// another. authd/README.md single-issuer model.
func TestHTTPTokenRejectedByWrongServersKeys(t *testing.T) {
	dbA := testDB(t)
	aA := newTestAuthd(t, dbA)
	_, tsA := newServer(t, aA)

	// Second, independent authd with its own keypair (distinct DB).
	dbB, err := openSecondDB(t)
	if err != nil {
		t.Fatal(err)
	}
	aB := newTestAuthd(t, dbB)
	_, tsB := newServer(t, aB)

	tok, _ := aA.MintForSubject("user:1", "user", nil, []string{"tasks:read"}, "")
	// Sanity: A's token verifies against A.
	if err := fetchVerify(t, tsA.URL, tok); err != nil {
		t.Fatalf("control: A-token must verify against A: %v", err)
	}
	// The property: A's token must NOT verify against B's keys.
	if err := fetchVerify(t, tsB.URL, tok); err == nil {
		t.Fatal("a token from server A must be rejected by server B's key set")
	}
}

// Key lifecycle (network path): rotate, then a token signed by the now-retired
// key still verifies while that key remains in /v1/keys (within the serving
// window). A retired kid verifies until
// its tokens would have expired anyway (authd/README.md).
func TestHTTPRetiredKeyVerifiesWithinWindow(t *testing.T) {
	db := testDB(t)
	a := newTestAuthd(t, db) // maxAccessTTL = 1h, so a just-retired key stays serving
	_, ts := newServer(t, a)

	oldTok, _ := a.MintForSubject("user:1", "user", nil, []string{"a:read"}, "")
	if err := a.Rotate(); err != nil {
		t.Fatal(err)
	}
	// Both kids are published; the old token must still verify over the wire.
	if err := fetchVerify(t, ts.URL, oldTok); err != nil {
		t.Fatalf("token from a recently-retired key must verify within the window: %v", err)
	}
}

// Key lifecycle (network path): once the retired key falls out of its serving
// window it is no longer published, so a cold verifier rejects an old-key
// token. Models the "≤ JWKS cache TTL" purge after which old-kid tokens fail
// (authd/README.md).
func TestHTTPRetiredKeyFallsOutOfWindow(t *testing.T) {
	db := testDB(t)
	// maxAccessTTL tiny: the key retired by Rotate is instantly past its window.
	a, err := newAuthd(db, time.Minute, time.Hour, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	_, ts := newServer(t, a)

	oldTok, _ := a.MintForSubject("user:1", "user", nil, []string{"a:read"}, "")
	if err := a.Rotate(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	if err := fetchVerify(t, ts.URL, oldTok); err == nil {
		t.Fatal("a token whose key fell out of the serving window must not verify on a cold verifier")
	}
}

// Refresh (HTTP end-to-end): a successful /v1/refresh returns a rotated refresh
// token AND a fresh, verifiable access token; replaying the SPENT refresh
// token over HTTP triggers family revocation, and the live successor is killed
// too. Refresh reuse revokes the
// whole family (authd/README.md § Entities owned).
func TestHTTPRefreshReuseKillsLiveSuccessor(t *testing.T) {
	db := testDB(t)
	a := newTestAuthd(t, db)
	_, ts := newServer(t, a)

	r0, err := a.IssueRefresh("user:1", []string{"tasks:read"}, "")
	if err != nil {
		t.Fatal(err)
	}

	// First rotation succeeds and yields a verifiable access + successor refresh.
	resp, out := postRefresh(t, ts.URL, r0)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("first refresh status %d", resp.StatusCode)
	}
	var r1 string
	for _, c := range resp.Cookies() {
		if c.Name == "refresh_token" {
			r1 = c.Value
		}
	}
	access, _ := out["token"].(string)
	if r1 == "" || r1 == r0 {
		t.Fatalf("refresh must rotate; got r1=%q", r1)
	}
	if err := fetchVerify(t, ts.URL, access); err != nil {
		t.Fatalf("access from refresh must verify: %v", err)
	}

	// Replaying the spent r0 is reuse → 401, and the family is now revoked.
	resp2, _ := postRefresh(t, ts.URL, r0)
	if resp2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("replay of spent refresh must be 401, got %d", resp2.StatusCode)
	}
	// The live successor r1 must now be dead — family invalidation killed it.
	resp3, _ := postRefresh(t, ts.URL, r1)
	if resp3.StatusCode != http.StatusUnauthorized {
		t.Fatalf("live successor must be revoked after family kill, got %d", resp3.StatusCode)
	}
}

// Refresh (HTTP): an unknown / never-issued refresh token is rejected with 401,
// never minting an access token. A missing or expired refresh
// token returns 401 (authd/README.md).
func TestHTTPRefreshUnknownTokenRejected(t *testing.T) {
	db := testDB(t)
	a := newTestAuthd(t, db)
	_, ts := newServer(t, a)

	resp, out := postRefresh(t, ts.URL, "never-issued")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unknown refresh token must be 401, got %d", resp.StatusCode)
	}
	if _, ok := out["token"]; ok {
		t.Fatal("a rejected refresh must not return an access token")
	}
}

// Refresh (HTTP): an EXPIRED refresh token is rejected — an expired session
// cannot silently mint new access. authd/README.md TTL table "Refresh token 30 days".
func TestHTTPRefreshExpiredRejected(t *testing.T) {
	db := testDB(t)
	// refreshTTL negative → the issued refresh token is already expired.
	a, err := newAuthd(db, 15*time.Minute, -time.Hour, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	_, ts := newServer(t, a)

	r0, _ := a.IssueRefresh("user:1", []string{"a:read"}, "")
	resp, _ := postRefresh(t, ts.URL, r0)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expired refresh token must be 401, got %d", resp.StatusCode)
	}
}

// Refresh narrows on shrunk grants: a refresh row was issued with a BROAD scope,
// but the user's grants have since been revoked down. On refresh authd
// re-snapshots grants, so the new access token carries the NARROWED current
// grants — a revoked grant must NOT survive via the stored refresh-row scope
// (authd/README.md). The standalone fakeGrants tests
// cover the fetcher; this drives the full Refresh narrowing path.
func TestRefreshNarrowsOnShrunkGrants(t *testing.T) {
	db := testDB(t)
	a := newTestAuthd(t, db)
	// The refresh family was minted when the user held two scopes. r.sub is the
	// BARE canonical sub (issueSession stores it bare; "user:" is added at mint).
	r0, err := a.IssueRefresh("1", []string{"tasks:read", "tasks:write"}, "")
	if err != nil {
		t.Fatal(err)
	}
	// Grants have since shrunk to a single scope (one was revoked). Keyed by the
	// bare sub, matching the login-snapshot fetch authd does on refresh.
	a.grants = fakeGrants{"1": {Scope: []string{"tasks:read"}}}

	access, _, err := a.Refresh(context.Background(), r0)
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	sub, err := auth.VerifyToken(access, keySet(t, a))
	if err != nil {
		t.Fatalf("refreshed access invalid: %v", err)
	}
	if !auth.HasScope(sub.Scope, "tasks", "read") {
		t.Fatalf("refreshed scope must keep the still-granted tasks:read, got %v", sub.Scope)
	}
	if auth.HasScope(sub.Scope, "tasks", "write") {
		t.Fatalf("refreshed scope kept the REVOKED tasks:write (grant survived via refresh), got %v", sub.Scope)
	}
}

// Service-token (HTTP, scope bounding): the minted service token carries
// EXACTLY the principal's declared serviceGrants — not the full vocabulary, not
// the union of all daemons. A leaked boot secret buys only that one daemon's
// scope. authd/README.md.
func TestHTTPServiceTokenBoundToDeclaredGrants(t *testing.T) {
	db := testDB(t)
	a := newTestAuthd(t, db)
	_, ts := newServer(t, a)

	resp, out := postServiceToken(t, ts.URL+"/v1/service-token", "routd", "boot-routd")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("service-token status %d", resp.StatusCode)
	}
	access, _ := out["token"].(string)
	ks := auth.NewKeySet(publicKeys(t, a))
	sub, err := auth.VerifyToken(access, ks)
	if err != nil {
		t.Fatalf("service token invalid: %v", err)
	}
	// routd receives its declared run and identity grants.
	if !auth.HasScope(sub.Scope, "runs", "run") || !auth.HasScope(sub.Scope, "identity", "read") {
		t.Fatalf("service:routd must hold its declared grants, got %v", sub.Scope)
	}
	// It must NOT hold another principal's scope (e.g. onbod's groups:write).
	if auth.HasScope(sub.Scope, "groups", "write") {
		t.Fatalf("service:routd must not gain onbod's groups:write, got %v", sub.Scope)
	}
	if sub.Sub != "service:routd" {
		t.Fatalf("service token sub = %q", sub.Sub)
	}
}

// Scope bounding (issuer mint): MintForSubject is bounded by the TARGET's
// grants, not the request — asking for more than the target is granted silently
// drops the extra (delegation, never escalation). Issuer mint is bounded by the
// target's grants (authd/README.md, POST /v1/tokens).
func TestMintForSubjectDropsScopeBeyondGrants(t *testing.T) {
	db := testDB(t)
	a := newTestAuthd(t, db)

	// Target granted only tasks:read; request tasks:read + secrets:read + admin:*.
	tok, err := a.MintForSubject("user:1", "user",
		[]string{"tasks:read", "secrets:read", "admin:write"},
		[]string{"tasks:read"}, "")
	if err != nil {
		t.Fatal(err)
	}
	ks := auth.NewKeySet(publicKeys(t, a))
	sub, _ := auth.VerifyToken(tok, ks)
	if !auth.HasScope(sub.Scope, "tasks", "read") {
		t.Fatalf("granted tasks:read must survive, got %v", sub.Scope)
	}
	if auth.HasScope(sub.Scope, "secrets", "read") || auth.HasScope(sub.Scope, "admin", "write") {
		t.Fatalf("scope beyond the target's grants must be dropped, got %v", sub.Scope)
	}
}
