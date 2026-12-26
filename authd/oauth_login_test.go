package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/core"
)

type providerStub struct {
	mu    sync.Mutex
	calls []string
	reply map[string][2]string
}

func (p *providerStub) seen() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.calls...)
}

// stubProviders answers the GitHub hosts from reply (keyed "host/path",
// an unlisted path answers 500). auth's http client sets no transport, so the
// swap of http.DefaultTransport is the seam; other hosts pass through.
func stubProviders(t *testing.T, reply map[string][2]string) *providerStub {
	t.Helper()
	p := &providerStub{reply: reply}
	prev := http.DefaultTransport
	hosts := map[string]bool{
		"github.com": true, "api.github.com": true,
	}
	http.DefaultTransport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if !hosts[r.URL.Host] {
			return prev.RoundTrip(r)
		}
		key := r.URL.Host + r.URL.Path
		p.mu.Lock()
		p.calls = append(p.calls, r.Method+" "+key)
		p.mu.Unlock()
		status, body := 500, "unexpected provider call"
		if v, ok := p.reply[key]; ok {
			status, _ = strconv.Atoi(v[0])
			body = v[1]
		}
		return &http.Response{
			StatusCode: status, Status: http.StatusText(status),
			Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{},
		}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = prev })
	return p
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func loginMux(t *testing.T, cfg *core.Config) (*http.ServeMux, *Authd, func(string) bool) {
	t.Helper()
	db := testDB(t)
	a := newTestAuthd(t, db)
	mux := http.NewServeMux()
	(&server{a: a}).registerOAuth(mux, cfg)
	return mux, a, func(id string) bool { return userExists(t, db, id) }
}

func loginCfg() *core.Config {
	return &core.Config{AuthSecret: "csrf-key", AuthBaseURL: "https://auth.example"}
}

func callback(mux http.Handler, provider string, cfg *core.Config) *httptest.ResponseRecorder {
	state := auth.SignState([]byte(cfg.AuthSecret), auth.StateIntent{})
	req := httptest.NewRequest("GET", "/auth/"+provider+"/callback?code=c0de&state="+url.QueryEscape(state), nil)
	req.AddCookie(&http.Cookie{Name: "oauth_state", Value: state})
	req.AddCookie(&http.Cookie{Name: "oauth_pkce", Value: "verifier"})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// newFakeGoogle serves a fakeIssuer as https://accounts.google.com through http.DefaultTransport.
func newFakeGoogle(t *testing.T) *fakeIssuer {
	t.Helper()
	f := newFakeIssuer(t)
	f.URL = googleIssuer
	prev := http.DefaultTransport
	http.DefaultTransport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if "https://"+r.URL.Host != googleIssuer {
			return prev.RoundTrip(r)
		}
		rec := httptest.NewRecorder()
		f.Config.Handler.ServeHTTP(rec, r)
		return rec.Result(), nil
	})
	t.Cleanup(func() { http.DefaultTransport = prev })
	return f
}

func googleClaims(email string, verified bool) map[string]any {
	now := time.Now()
	return map[string]any{
		"iss": googleIssuer, "sub": "g-42", "aud": "gid",
		"exp": now.Add(time.Hour).Unix(), "iat": now.Unix(),
		"name": "Gee", "email": email, "email_verified": verified,
	}
}

func googleCfg() *core.Config {
	cfg := loginCfg()
	cfg.GoogleClientID, cfg.GoogleSecret = "gid", "gsecret"
	return cfg
}

func googleLogin(t *testing.T, f *fakeIssuer, mux *http.ServeMux) *httptest.ResponseRecorder {
	t.Helper()
	return oidcLogin(t, f, "google", mux.ServeHTTP, mux.ServeHTTP)
}

func TestGoogleLoginRedeemsAndMintsTheSubPrincipal(t *testing.T) {
	f := newFakeGoogle(t)
	f.claims = googleClaims("ann@acme.io", true)
	mux, a, exists := loginMux(t, googleCfg())

	start := httptest.NewRecorder()
	mux.ServeHTTP(start, httptest.NewRequest("GET", "/auth/google", nil))
	loc, err := url.Parse(start.Header().Get("Location"))
	if err != nil || !strings.HasPrefix(loc.String(), googleIssuer+"/auth?") {
		t.Fatalf("redirect must land on the discovered authorization endpoint: %s", loc)
	}
	q := loc.Query()
	want := map[string]string{
		"client_id": "gid", "redirect_uri": "https://auth.example/auth/google/callback",
		"response_type": "code", "scope": "openid email profile", "code_challenge_method": "S256",
	}
	for k, v := range want {
		if q.Get(k) != v {
			t.Errorf("%s = %q want %q", k, q.Get(k), v)
		}
	}
	if q.Get("nonce") == "" || q.Get("state") == "" || q.Get("code_challenge") == "" {
		t.Errorf("redirect must carry nonce, state and PKCE challenge: %s", loc)
	}

	rec := googleLogin(t, f, mux)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status %d want 303: %s", rec.Code, rec.Body.String())
	}
	sub, err := auth.VerifyToken(accessOf(t, a, rec), keySet(t, a))
	if err != nil || sub.Sub != "user:google:g-42" {
		t.Fatalf("token sub %v err %v want user:google:g-42", sub, err)
	}
	if !exists("google:g-42") {
		t.Fatal("user not created")
	}
	if got := f.tokenReq; got.Get("code") != "abc" || got.Get("code_verifier") == "" ||
		got.Get("client_secret") != "gsecret" ||
		got.Get("redirect_uri") != "https://auth.example/auth/google/callback" {
		t.Fatalf("token request must carry code, PKCE verifier, secret and redirect: %v", got)
	}
}

func TestGoogleCallbackRejectsWhatIsNotOurs(t *testing.T) {
	foreign, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(*fakeIssuer){
		"another client's token": func(f *fakeIssuer) { f.claims["aud"] = "someone-else" },
		"another issuer":         func(f *fakeIssuer) { f.claims["iss"] = "https://evil.example" },
		"wrong nonce":            func(f *fakeIssuer) { f.claims["nonce"] = "another-sign-in" },
		"expired":                func(f *fakeIssuer) { f.claims["exp"] = time.Now().Add(-time.Hour).Unix() },
		// The key set still publishes the fake's own key under the same kid.
		"foreign signing key": func(f *fakeIssuer) { f.key = foreign },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFakeGoogle(t)
			f.claims = googleClaims("ann@acme.io", true)
			mutate(f)
			mux, _, exists := loginMux(t, googleCfg())

			rec := googleLogin(t, f, mux)
			if rec.Code != http.StatusBadGateway {
				t.Fatalf("status %d want 502: %s", rec.Code, rec.Body.String())
			}
			if exists("google:g-42") {
				t.Fatal("a rejected token must not create a user")
			}
		})
	}
}

// Dex discovery hangs, then fails: Google sign-in completes during both.
func TestDeadDexLeavesGoogleWorking(t *testing.T) {
	asked, released := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(released) })
	dex := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked <- struct{}{}
		<-released
		http.Error(w, "down", http.StatusInternalServerError)
	}))
	t.Cleanup(dex.Close)
	t.Cleanup(release)
	f := newFakeGoogle(t)
	cfg := googleCfg()
	cfg.DexIssuer, cfg.DexClientID = dex.URL, "arizuko"
	mux, _, _ := loginMux(t, cfg)

	hung := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		mux.ServeHTTP(hung, httptest.NewRequest("GET", "/auth/dex", nil))
	}()
	<-asked
	for _, when := range []string{"hung", "failed"} {
		f.claims = googleClaims("ann@acme.io", true)
		if rec := googleLogin(t, f, mux); rec.Code != http.StatusSeeOther {
			t.Fatalf("Dex %s: Google login = %d: %s", when, rec.Code, rec.Body.String())
		}
		if when == "hung" {
			select {
			case <-done:
				t.Fatal("Google waited until the hung Dex request ended")
			default:
			}
			release()
			<-done
		}
	}
	if hung.Code != http.StatusBadGateway {
		t.Fatalf("/auth/dex with Dex down = %d want 502", hung.Code)
	}
}

// GoogleAllowedEmails set: a verified address matching a pattern -> 200 and the
// user is created; an address outside the list, and a matching but unverified
// one -> 307 to /auth/login?error=unauthorized with no user. Unset -> any
// verified Google account signs in.
func TestGoogleCallbackAppliesAllowedEmails(t *testing.T) {
	cases := []struct {
		name     string
		allowed  string
		email    string
		verified bool
		admit    bool
	}{
		{"verified match on a glob", "ops@x.org, *@acme.io", "ann@acme.io", true, true},
		{"verified exact match", "ann@acme.io", "ann@acme.io", true, true},
		{"address outside the list", "*@acme.io", "ann@evil.io", true, false},
		{"match but unverified", "*@acme.io", "ann@acme.io", false, false},
		{"no allowlist admits any verified account", "", "ann@evil.io", true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := googleCfg()
			cfg.GoogleAllowedEmails = tc.allowed
			mux, a, exists := loginMux(t, cfg)
			f := newFakeGoogle(t)
			f.claims = googleClaims(tc.email, tc.verified)

			rec := googleLogin(t, f, mux)

			if tc.admit {
				if rec.Code != http.StatusSeeOther {
					t.Fatalf("status %d want 303: %s", rec.Code, rec.Body.String())
				}
				sub, err := auth.VerifyToken(accessOf(t, a, rec), keySet(t, a))
				if err != nil || sub.Sub != "user:google:g-42" {
					t.Fatalf("token sub %v err %v want user:google:g-42", sub, err)
				}
				if !exists("google:g-42") {
					t.Fatal("admitted user not created")
				}
				return
			}
			if rec.Code != http.StatusTemporaryRedirect || rec.Header().Get("Location") != "/auth/login?error=unauthorized" {
				t.Fatalf("status %d Location %q want 307 /auth/login?error=unauthorized",
					rec.Code, rec.Header().Get("Location"))
			}
			if strings.Contains(rec.Body.String(), "token") || exists("google:g-42") {
				t.Fatalf("refused user got a session: %s", rec.Body.String())
			}
		})
	}
}

// GitHubAllowedOrg set: the callback asks GitHub whether the login belongs to
// that org (GET api.github.com/orgs/<org>/members/<login>); 204 -> 200 and the
// user is created, 404 -> 307 to /auth/login?error=unauthorized with no user.
// Unset -> no membership call and any GitHub account signs in.
func TestGitHubCallbackAppliesAllowedOrg(t *testing.T) {
	replies := func(member string) map[string][2]string {
		return map[string][2]string{
			"github.com/login/oauth/access_token":   {"200", `{"access_token":"gh-tok"}`},
			"api.github.com/user":                   {"200", `{"login":"octo","name":"Octo Cat"}`},
			"api.github.com/orgs/acme/members/octo": {member, ""},
		}
	}
	const orgCall = "GET api.github.com/orgs/acme/members/octo"
	cases := []struct {
		name     string
		org      string
		member   string
		admit    bool
		wantOrgQ bool
	}{
		{"org member", "acme", "204", true, true},
		{"not an org member", "acme", "404", false, true},
		{"no org configured", "", "404", true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := loginCfg()
			cfg.GitHubClientID, cfg.GitHubSecret = "ghid", "ghsecret"
			cfg.GitHubAllowedOrg = tc.org
			mux, a, exists := loginMux(t, cfg)
			stub := stubProviders(t, replies(tc.member))

			rec := callback(mux, "github", cfg)

			asked := false
			for _, c := range stub.seen() {
				if c == orgCall {
					asked = true
				}
			}
			if asked != tc.wantOrgQ {
				t.Fatalf("org membership asked = %v want %v (calls %v)", asked, tc.wantOrgQ, stub.seen())
			}
			if tc.admit {
				if rec.Code != http.StatusSeeOther {
					t.Fatalf("status %d want 303: %s", rec.Code, rec.Body.String())
				}
				sub, err := auth.VerifyToken(accessOf(t, a, rec), keySet(t, a))
				if err != nil || sub.Sub != "user:github:octo" {
					t.Fatalf("token sub %v err %v want user:github:octo", sub, err)
				}
				if !exists("github:octo") {
					t.Fatal("admitted user not created")
				}
				return
			}
			if rec.Code != http.StatusTemporaryRedirect || rec.Header().Get("Location") != "/auth/login?error=unauthorized" {
				t.Fatalf("status %d Location %q want 307 /auth/login?error=unauthorized",
					rec.Code, rec.Header().Get("Location"))
			}
			if strings.Contains(rec.Body.String(), "token") || exists("github:octo") {
				t.Fatalf("refused user got a session: %s", rec.Body.String())
			}
		})
	}
}

// A sign-in page with no provider says what is missing; with one it shows the
// button and no warning.
func TestLoginPageNamesWhatIsMissing(t *testing.T) {
	get := func(cfg *core.Config) string {
		o := &oauth{cfg: cfg}
		rec := httptest.NewRecorder()
		o.loginPage(rec, httptest.NewRequest("GET", "/auth/login", nil))
		return rec.Body.String()
	}
	none := get(&core.Config{})
	if !strings.Contains(none, "No sign-in method is set up") {
		t.Error("no provider: page does not say so")
	}
	for _, operatorCopy := range []string{"GITHUB_CLIENT_ID", "GOOGLE_CLIENT_ID", ".env"} {
		if strings.Contains(none, operatorCopy) {
			t.Errorf("an anonymous visitor is shown operator copy %q", operatorCopy)
		}
	}
	one := get(&core.Config{GitHubClientID: "x"})
	if strings.Contains(one, "No sign-in method") {
		t.Error("a configured provider still shows the warning")
	}
	if !strings.Contains(one, `href="/auth/github"`) {
		t.Error("configured provider has no button")
	}
}

// refreshOf is the session a login set: the refresh cookie.
func refreshOf(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	v := cookieValue(rec.Result().Cookies(), "refresh_token")
	if v == "" {
		t.Fatalf("login set no refresh cookie: %d %s", rec.Code, rec.Body.String())
	}
	return v
}

// accessOf trades a login's refresh cookie for the access token proxyd would
// present for it. It spends the cookie.
func accessOf(t *testing.T, a *Authd, rec *httptest.ResponseRecorder) string {
	t.Helper()
	access, _, err := a.Refresh(context.Background(), refreshOf(t, rec))
	if err != nil {
		t.Fatalf("refresh after login: %v", err)
	}
	return access
}

// The profile page's "Link GitHub" is a plain browser navigation: cookies, no
// Authorization header. The refresh cookie names the account to link to.
func TestOAuthLinkClickFromABrowserLinksTheSessionAccount(t *testing.T) {
	cfg := loginCfg()
	cfg.GoogleClientID, cfg.GoogleSecret = "gid", "gsecret"
	cfg.GitHubClientID, cfg.GitHubSecret = "ghid", "ghsecret"
	mux, a, _ := loginMux(t, cfg)
	stubProviders(t, map[string][2]string{
		"github.com/login/oauth/access_token": {"200", `{"access_token":"gh-tok"}`},
		"api.github.com/user":                 {"200", `{"login":"octo","name":"Octo Cat"}`},
	})
	f := newFakeGoogle(t)
	f.claims = googleClaims("ann@acme.io", true)

	// Ann signs in with Google, as a browser: the session is the refresh cookie.
	loginRec := googleLogin(t, f, mux)
	session := cookieValue(loginRec.Result().Cookies(), "refresh_token")
	if session == "" {
		t.Fatalf("fixture: the Google login set no refresh cookie: %d %s", loginRec.Code, loginRec.Body.String())
	}

	// She clicks "Link GitHub" on /dash/profile/.
	click := httptest.NewRequest("GET", "/auth/github?intent=link&return=/dash/profile/", nil)
	click.AddCookie(&http.Cookie{Name: "refresh_token", Value: session})
	clickRec := httptest.NewRecorder()
	mux.ServeHTTP(clickRec, click)
	if clickRec.Code != http.StatusTemporaryRedirect {
		t.Fatalf("fixture: link click = %d, want the redirect to GitHub", clickRec.Code)
	}

	// GitHub sends her back.
	st := cookieValue(clickRec.Result().Cookies(), "oauth_state")
	back := httptest.NewRequest("GET", "/auth/github/callback?code=c0de&state="+url.QueryEscape(st), nil)
	for _, c := range clickRec.Result().Cookies() {
		back.AddCookie(c)
	}
	back.AddCookie(&http.Cookie{Name: "refresh_token", Value: session})
	backRec := httptest.NewRecorder()
	mux.ServeHTTP(backRec, back)

	owner, _, _, _, linked := a.st.OAuthIdentityForSub("github:octo")
	if !linked || owner != "google:g-42" {
		t.Errorf("after Link GitHub, github:octo belongs to account %q (linked=%v), want google:g-42", owner, linked)
	}
	if now := cookieValue(backRec.Result().Cookies(), "refresh_token"); now != "" {
		if row, ok := a.st.RefreshTokenBySecret(now); ok && row.Sub != "google:g-42" {
			t.Errorf("the browser is now signed in as %q, want the account that clicked Link: google:g-42", row.Sub)
		}
	}
}

// proxyd stamps X-User-Name from the token's `name` claim, so every token a
// session trades for carries the name authd stored at login.
func TestSessionTokenCarriesThePersonsName(t *testing.T) {
	cfg := loginCfg()
	cfg.GoogleClientID, cfg.GoogleSecret = "gid", "gsecret"
	mux, a, _ := loginMux(t, cfg)
	f := newFakeGoogle(t)
	f.claims = googleClaims("ann@acme.io", true)

	rec := googleLogin(t, f, mux)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("fixture: login = %d: %s", rec.Code, rec.Body.String())
	}
	access, _, err := a.Refresh(context.Background(), refreshOf(t, rec))
	if err != nil {
		t.Fatal(err)
	}
	sub, err := auth.VerifyToken(access, keySet(t, a))
	if err != nil {
		t.Fatal(err)
	}
	if got := sub.Extra["name"]; got != "Gee" {
		t.Errorf("refreshed token: name claim = %q, want the provider's name \"Gee\"", got)
	}
}
