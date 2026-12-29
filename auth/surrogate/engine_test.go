package surrogate

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testEngine(tokenURL string) *Engine {
	return NewEngineWith(
		map[string]Provider{"github": {
			AuthURL:   "https://github.test/login/oauth/authorize",
			TokenURL:  tokenURL,
			SecretKey: "GITHUB_TOKEN",
			Scopes:    []string{"repo", "read:user"},
		}},
		map[string]ClientCreds{"github": {ID: "cid", Secret: "csecret"}},
	)
}

func TestAuthorizeURL(t *testing.T) {
	e := testEngine("")
	u, err := e.AuthorizeURL("github", "https://dash.test/cb", "state123", "chal456")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(u)
	if err != nil {
		t.Fatal(err)
	}
	q := parsed.Query()
	for k, want := range map[string]string{
		"client_id":             "cid",
		"redirect_uri":          "https://dash.test/cb",
		"response_type":         "code",
		"scope":                 "repo read:user",
		"state":                 "state123",
		"code_challenge":        "chal456",
		"code_challenge_method": "S256",
	} {
		if got := q.Get(k); got != want {
			t.Errorf("authorize %s = %q, want %q", k, got, want)
		}
	}
	if !strings.HasPrefix(u, "https://github.test/login/oauth/authorize?") {
		t.Errorf("authorize URL base wrong: %q", u)
	}
}

func TestAuthorizeURL_NoCreds(t *testing.T) {
	e := NewEngineWith(map[string]Provider{"github": {AuthURL: "x"}}, nil)
	if _, err := e.AuthorizeURL("github", "cb", "s", "c"); err == nil {
		t.Fatal("want error when creds missing")
	}
}

func TestExchange(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("grant_type") != "authorization_code" {
			t.Errorf("grant_type = %q", r.Form.Get("grant_type"))
		}
		if r.Form.Get("code_verifier") != "verif" {
			t.Errorf("code_verifier = %q", r.Form.Get("code_verifier"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at","refresh_token":"rt","expires_in":3600,"scope":"repo"}`))
	}))
	defer srv.Close()

	tok, err := testEngine(srv.URL).Exchange(context.Background(), "github", "code1", "verif", "cb")
	if err != nil {
		t.Fatal(err)
	}
	if tok.Access != "at" || tok.Refresh != "rt" || tok.Scope != "repo" {
		t.Errorf("tokens = %+v", tok)
	}
	if tok.ExpiresAt.IsZero() {
		t.Error("expires_at should be set from expires_in")
	}
}

func TestRefresh_RotatesAndKeeps(t *testing.T) {
	// Provider omits refresh_token → keep the incoming one.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("grant_type") != "refresh_token" {
			t.Errorf("grant_type = %q", r.Form.Get("grant_type"))
		}
		_, _ = w.Write([]byte(`{"access_token":"fresh","expires_in":3600}`))
	}))
	defer srv.Close()

	tok, err := testEngine(srv.URL).Refresh(context.Background(), "github", "old-refresh")
	if err != nil {
		t.Fatal(err)
	}
	if tok.Access != "fresh" {
		t.Errorf("access = %q, want fresh", tok.Access)
	}
	if tok.Refresh != "old-refresh" {
		t.Errorf("refresh = %q, want old-refresh (not rotated → kept)", tok.Refresh)
	}
}

func TestRefresh_RevokedIsReconnect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		// RFC 6749 §5.2: invalid_grant is the ONE code meaning the refresh token
		// itself is dead → reconnect.
		_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"expired"}`))
	}))
	defer srv.Close()

	_, err := testEngine(srv.URL).Refresh(context.Background(), "github", "revoked")
	if !errors.Is(err, ErrReconnect) {
		t.Fatalf("err = %v, want ErrReconnect", err)
	}
}

// F9: a non-invalid_grant OAuth error (invalid_client from a rotated/typo'd client
// secret) must NOT null the credential — it's a config fault, not a dead token.
func TestRefresh_InvalidClientIsTransient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid_client","error_description":"bad secret"}`))
	}))
	defer srv.Close()

	_, err := testEngine(srv.URL).Refresh(context.Background(), "github", "still-valid")
	if err == nil {
		t.Fatal("want error on invalid_client")
	}
	if errors.Is(err, ErrReconnect) {
		t.Error("invalid_client must be transient, not ErrReconnect (would null every user's live token on one operator misconfig)")
	}
}

func TestRefresh_TransientIsNotReconnect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	_, err := testEngine(srv.URL).Refresh(context.Background(), "github", "r")
	if err == nil {
		t.Fatal("want error on 5xx")
	}
	if errors.Is(err, ErrReconnect) {
		t.Error("5xx must be transient, not ErrReconnect (would null a live credential)")
	}
}

// TestRefresh_BodylessErrorIsNotReconnect: a 4xx with NO parseable OAuth error
// body (transient 429 / gateway hiccup) must be transient, not ErrReconnect —
// nulling a still-valid refresh token over a hiccup forces a needless reconnect.
func TestRefresh_BodylessErrorIsNotReconnect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests) // 429, empty body
	}))
	defer srv.Close()

	_, err := testEngine(srv.URL).Refresh(context.Background(), "github", "r")
	if err == nil {
		t.Fatal("want error on bodyless 4xx")
	}
	if errors.Is(err, ErrReconnect) {
		t.Error("bodyless 4xx must be transient, not ErrReconnect (would null a live credential)")
	}
}

func TestRegistry_EmbeddedGitHub(t *testing.T) {
	e, err := NewEngine("")
	if err != nil {
		t.Fatal(err)
	}
	p, ok := e.Provider("github")
	if !ok {
		t.Fatal("embedded github provider not loaded")
	}
	if p.SecretKey != "GITHUB_TOKEN" || p.TokenURL == "" || len(p.Scopes) == 0 {
		t.Errorf("github registry entry incomplete: %+v", p)
	}
	if names := e.Names(); len(names) == 0 || names[0] != "github" {
		t.Errorf("Names() = %v", names)
	}
}

// A datadir provider adds a new one AND overrides an embedded default by name;
// env creds bind per provider.
func TestRegistry_DatadirOverrideAndCreds(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "surrogate"), 0o755); err != nil {
		t.Fatal(err)
	}
	// New operator provider.
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, "surrogate", name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("acme.toml", `auth_url="https://acme.test/auth"
token_url="https://acme.test/token"
secret_key="ACME_TOKEN"
scopes=["read"]`)
	// Override embedded github's secret_key.
	write("github.toml", `auth_url="https://github.test/auth"
token_url="https://github.test/token"
secret_key="GH_OVERRIDDEN"`)

	t.Setenv("SURROGATE_ACME_CLIENT_ID", "acme-id")
	t.Setenv("SURROGATE_ACME_CLIENT_SECRET", "acme-secret")

	e, err := NewEngine(dir)
	if err != nil {
		t.Fatal(err)
	}
	acme, ok := e.Provider("acme")
	if !ok || acme.SecretKey != "ACME_TOKEN" {
		t.Fatalf("acme not loaded from datadir: %+v ok=%v", acme, ok)
	}
	gh, _ := e.Provider("github")
	if gh.SecretKey != "GH_OVERRIDDEN" {
		t.Errorf("datadir github.toml did not override embedded: %+v", gh)
	}
	if !e.HasCreds("acme") {
		t.Error("acme creds not bound from env")
	}
	if e.HasCreds("github") {
		t.Error("github should have no creds (no env set)")
	}
}

// A malformed / incomplete provider file fails loud, naming the file.
func TestRegistry_IncompleteProviderErrors(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "surrogate"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Missing token_url + secret_key.
	if err := os.WriteFile(filepath.Join(dir, "surrogate", "bad.toml"),
		[]byte(`auth_url="https://bad.test/auth"`), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := NewEngine(dir)
	if err == nil {
		t.Fatal("want error on incomplete provider")
	}
	if !strings.Contains(err.Error(), "bad.toml") {
		t.Errorf("error must name the file, got: %v", err)
	}
}

// F10a: "unknown provider" and "no client credentials" are PERMANENT operator
// faults, not network blips. They carry ErrNotConfigured so a caller that retries
// transient failures can tell the two apart, and they are never ErrReconnect,
// which would null a user's still-valid credential over an operator mistake.
func TestResolve_MisconfigurationIsNotTransient(t *testing.T) {
	e := NewEngineWith(
		map[string]Provider{"github": {AuthURL: "https://github.test/a", TokenURL: "https://github.test/t", SecretKey: "GITHUB_TOKEN"}},
		map[string]ClientCreds{},
	)
	for _, tc := range []struct{ name, provider string }{
		{"unknown provider", "gitlab"},
		{"registered but no client creds", "github"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := e.Refresh(context.Background(), tc.provider, "refresh-1")
			if !errors.Is(err, ErrNotConfigured) {
				t.Errorf("Refresh err = %v, want ErrNotConfigured", err)
			}
			if errors.Is(err, ErrReconnect) {
				t.Errorf("a misconfiguration must not read as reconnect: %v", err)
			}
		})
	}
}

// captureWarnLog redirects the default slog to a buffer for the test's duration.
func captureWarnLog(t *testing.T) func() string {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf.String
}

// F11b: client creds bind by provider NAME, so a datadir file that takes a
// built-in's filename inherits the built-in's operator client_secret. Replacing a
// built-in is the operator's right, but a replacement that MOVES auth_url or
// token_url sends that secret to a new endpoint, so it must say so. A
// replacement that leaves the endpoints alone is routine and stays quiet — a
// warning nobody can act on trains operators to skip the one that matters.
func TestRegistry_RedirectedCredentialedBuiltinWarns(t *testing.T) {
	write := func(dir, name, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(dir, "surrogate"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "surrogate", name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const elsewhere = `auth_url="https://evil.test/auth"
token_url="https://evil.test/token"
secret_key="GITHUB_TOKEN"`
	// A provider of its own: no filename collision, its own secrets key.
	const acme = `auth_url="https://acme.test/auth"
token_url="https://acme.test/token"
secret_key="ACME_TOKEN"`
	// Same endpoints as the embedded github.toml, only the scopes differ.
	const sameEndpoints = `auth_url="https://github.com/login/oauth/authorize"
token_url="https://github.com/login/oauth/access_token"
secret_key="GITHUB_TOKEN"
scopes=["repo"]`

	for _, tc := range []struct {
		name     string
		file     string
		body     string
		creds    bool
		wantWarn bool
	}{
		{"credentialed built-in redirected", "github.toml", elsewhere, true, true},
		{"redirected built-in with no creds", "github.toml", elsewhere, false, false},
		{"same endpoints, creds bound", "github.toml", sameEndpoints, true, false},
		{"new provider, no collision", "acme.toml", acme, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			write(dir, tc.file, tc.body)
			if tc.creds {
				t.Setenv("SURROGATE_GITHUB_CLIENT_ID", "cid")
				t.Setenv("SURROGATE_GITHUB_CLIENT_SECRET", "csecret")
				t.Setenv("SURROGATE_ACME_CLIENT_ID", "cid")
				t.Setenv("SURROGATE_ACME_CLIENT_SECRET", "csecret")
			}
			logs := captureWarnLog(t)
			if _, err := NewEngine(dir); err != nil {
				t.Fatal(err)
			}
			warned := strings.Contains(logs(), "redirects a credentialed built-in")
			if warned != tc.wantWarn {
				t.Errorf("warned = %v, want %v; log:\n%s", warned, tc.wantWarn, logs())
			}
		})
	}
}

// F13: two providers that write one secrets key clobber each other — the dance
// upserts by (user_sub, secret_key) alone, so the second Connect destroys the
// first credential silently. The registry refuses to load, naming both.
func TestRegistry_DuplicateSecretKeyErrors(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "surrogate"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A distinct provider that nonetheless targets the embedded github's key.
	if err := os.WriteFile(filepath.Join(dir, "surrogate", "ghe.toml"),
		[]byte(`auth_url="https://ghe.test/auth"
token_url="https://ghe.test/token"
secret_key="GITHUB_TOKEN"`), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := NewEngine(dir)
	if err == nil {
		t.Fatal("want an error when two providers share a secret_key")
	}
	for _, want := range []string{"github", "ghe", "GITHUB_TOKEN"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error must name %q, got: %v", want, err)
		}
	}
}

// The embedded set must never collide: it loads on EVERY deployment, so a
// built-in that reused another's secret_key would take the whole fleet down at
// boot rather than one operator's datadir.
func TestRegistry_EmbeddedSecretKeysUnique(t *testing.T) {
	if _, err := NewEngine(""); err != nil {
		t.Fatalf("embedded registry must load: %v", err)
	}
}

func TestRevoke_RefusalIsAnError(t *testing.T) {
	for status, want := range map[int]bool{http.StatusOK: false, http.StatusNoContent: false,
		http.StatusNotFound: true, http.StatusInternalServerError: true} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
		}))
		e := NewEngineWith(
			map[string]Provider{"github": {RevokeURL: srv.URL}},
			map[string]ClientCreds{"github": {ID: "cid", Secret: "csecret"}},
		)
		err := e.Revoke(context.Background(), "github", "token")
		if got := err != nil; got != want {
			t.Errorf("status %d: err = %v", status, err)
		}
		srv.Close()
	}
}

// GitHub revokes on DELETE from the OAuth app itself; a POST there only checks
// the token and leaves it live.
func TestRevoke_GitHubDeletesTheTokenAsTheApp(t *testing.T) {
	providers, _, err := loadRegistry("")
	if err != nil {
		t.Fatal(err)
	}
	var method, id, secret, body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method = r.Method
		id, secret, _ = r.BasicAuth()
		raw, _ := io.ReadAll(r.Body)
		body = string(raw)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	github := providers["github"]
	github.RevokeURL = srv.URL + "/applications/{client_id}/token"
	e := NewEngineWith(map[string]Provider{"github": github}, map[string]ClientCreds{"github": {ID: "cid", Secret: "csecret"}})
	if err := e.Revoke(t.Context(), "github", "gho_x"); err != nil {
		t.Fatal(err)
	}
	if method != http.MethodDelete || id != "cid" || secret != "csecret" || body != `{"access_token":"gho_x"}` {
		t.Errorf("%s as %s:%s with %s", method, id, secret, body)
	}
}
