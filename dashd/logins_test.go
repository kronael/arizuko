package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/secrets"
)

// loginRuned is runed's login face: it sends the challenge, waits for a code
// when the challenge carries none, and ends with a credential.
func loginRuned(t *testing.T, challenge runedv1.LoginEvent) *httptest.Server {
	t.Helper()
	codes := make(chan string, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/logins", func(w http.ResponseWriter, r *http.Request) {
		send := func(event runedv1.LoginEvent) {
			_ = json.NewEncoder(w).Encode(event)
			w.(http.Flusher).Flush()
		}
		send(runedv1.LoginEvent{Kind: runedv1.LoginStarted, ID: "login-1"})
		send(challenge)
		select {
		case code := <-codes:
			if code == "bad" {
				send(runedv1.LoginEvent{Kind: runedv1.LoginFailed, Error: "<b>refused</b>"})
				return
			}
			send(runedv1.LoginEvent{Kind: runedv1.LoginDone, Credential: "cred:" + code})
		case <-r.Context().Done():
		}
	})
	mux.HandleFunc("POST /v1/logins/login-1/code", func(w http.ResponseWriter, r *http.Request) {
		var req runedv1.LoginCodeRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		codes <- req.Code
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func loginCall(mux http.Handler, method, path, sub string, form url.Values) (int, string) {
	req := httptest.NewRequest(method, "/dash/login/"+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-User-Sub", "user:"+sub)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

func waitForLogin(t *testing.T, mux http.Handler, service, want string) string {
	t.Helper()
	var body string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if _, body = loginCall(mux, "GET", service+"/status", "github:operator", nil); strings.Contains(body, want) {
			return body
		}
	}
	t.Fatalf("the page never showed %q: %s", want, body)
	return ""
}

// The operator opens the link, pastes the code, and the login is stored under
// their account without ever reaching the page.
func TestLoginWithAPastedCode(t *testing.T) {
	d, db := meSecretsTestDB(t)
	d.runedURL = loginRuned(t, runedv1.LoginEvent{Kind: runedv1.LoginChallenge, URL: "https://x.test/?a=1&b=2"}).URL
	mux := newMux(d)

	if _, body := loginCall(mux, "GET", "agy", "github:operator", nil); !strings.Contains(body, "Sign in") {
		t.Fatalf("first page = %s", body)
	}
	loginCall(mux, "POST", "agy/start", "github:operator", nil)
	body := waitForLogin(t, mux, "agy", "https://x.test/?a=1&amp;b=2")
	if strings.Contains(body, "every 2s") {
		t.Error("the page polls while the person has a code to paste, which clears the field")
	}
	if code, body := loginCall(mux, "POST", "agy/code", "github:operator", url.Values{"code": {" 4/xyz "}}); code != 200 || strings.Contains(body, "<form") {
		t.Fatalf("code = %d %s", code, body)
	}
	if body := waitForLogin(t, mux, "agy", "Signed in"); strings.Contains(body, "cred:") {
		t.Error("the page shows the credential")
	}
	if state, _ := d.signIns.snapshot(loginKey("github:operator", "agy")); state.event.Credential != "" {
		t.Error("the page's state keeps the credential")
	}
	if raw := rawSecretValue(t, db, secrets.ScopeUser, "github:operator", "AGY_AUTH_JSON"); raw == "" || strings.Contains(raw, "cred:") {
		t.Errorf("stored value %q is missing or not sealed", raw)
	}
	if row, err := secrets.GetSecret(d.secretStore(), secrets.ScopeUser, "github:operator", "AGY_AUTH_JSON"); err != nil || row.Value != "cred:4/xyz" {
		t.Errorf("stored login = %q, %v", row.Value, err)
	}

	if _, body := loginCall(mux, "DELETE", "agy", "github:operator", nil); strings.Contains(body, "Signed in") {
		t.Errorf("still signed in after sign-out: %s", body)
	}
	if _, err := secrets.GetSecret(d.secretStore(), secrets.ScopeUser, "github:operator", "AGY_AUTH_JSON"); err == nil {
		t.Error("sign-out kept the login")
	}
}

func TestLoginShowsACodeToEnterAndKeepsPolling(t *testing.T) {
	d, _ := meSecretsTestDB(t)
	d.runedURL = loginRuned(t, runedv1.LoginEvent{Kind: runedv1.LoginChallenge, URL: "https://x.test/device", Code: "ABCD-12345"}).URL
	mux := newMux(d)
	loginCall(mux, "POST", "codex/start", "github:operator", nil)
	if body := waitForLogin(t, mux, "codex", "ABCD-12345"); !strings.Contains(body, "every 2s") || strings.Contains(body, "<form") {
		t.Errorf("page = %s", body)
	}
	loginCall(mux, "DELETE", "codex", "github:operator", nil)
}

func TestLoginShowsWhyTheVendorRefused(t *testing.T) {
	d, _ := meSecretsTestDB(t)
	d.runedURL = loginRuned(t, runedv1.LoginEvent{Kind: runedv1.LoginChallenge, URL: "https://x.test/"}).URL
	mux := newMux(d)
	loginCall(mux, "POST", "claude/start", "github:operator", nil)
	waitForLogin(t, mux, "claude", "<form")
	loginCall(mux, "POST", "claude/code", "github:operator", url.Values{"code": {"bad"}})
	if body := waitForLogin(t, mux, "claude", "&lt;b&gt;refused"); !strings.Contains(body, "Try again") {
		t.Errorf("page = %s", body)
	}
}

func TestLoginIsOperatorOnly(t *testing.T) {
	d, _ := meSecretsTestDB(t)
	mux := newMux(d)
	for method, path := range map[string]string{"GET": "codex", "POST": "codex/start", "DELETE": "codex"} {
		if code, _ := loginCall(mux, method, path, "github:alice", nil); code != http.StatusForbidden {
			t.Errorf("%s %s as a normal user = %d, want 403", method, path, code)
		}
	}
	if code, _ := loginCall(mux, "POST", "gemini/start", "github:operator", nil); code != http.StatusNotFound {
		t.Errorf("unknown service = %d, want 404", code)
	}
}

// Every word `/login` can carry leads to a page.
func TestLoginWordLeadsToAPage(t *testing.T) {
	d, _ := meSecretsTestDB(t)
	mux := newMux(d)
	for word, want := range map[string]string{
		"": "/dash/me/connections", "gemini": "/dash/me/connections", "a%2F..%2Fb": "/dash/me/connections",
		"whatsapp": whatsappPairPath,
	} {
		req := httptest.NewRequest("GET", "/dash/login/"+word, nil)
		req.Header.Set("X-User-Sub", "github:operator")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if got := w.Header().Get("Location"); w.Code != http.StatusSeeOther || got != want {
			t.Errorf("%q leads to %d %q, want %s", word, w.Code, got, want)
		}
	}
}

// A sign-out while the vendor's CLI finishes is final.
func TestSignOutBeatsALoginThatCompletes(t *testing.T) {
	d, _ := meSecretsTestDB(t)
	login, _ := secrets.LoginOf("agy")
	key := loginKey("github:operator", "agy")
	state := d.signIns.start(key, func() {})
	d.signIns.remove(key)
	err := d.signIns.finish(key, state, func() error {
		return secrets.PutSecretRow(d.secretStore(), secrets.ScopeUser, "github:operator", login.Key, "late")
	})
	if err == nil {
		t.Error("a removed sign-in still stored its login")
	}
	if _, err := secrets.GetSecret(d.secretStore(), secrets.ScopeUser, "github:operator", login.Key); err == nil {
		t.Error("the login came back after the sign-out")
	}
}

// A code sent before the CLI asks for one has no sign-in to reach.
func TestCodeWithoutAChallengeIsRefused(t *testing.T) {
	d, _ := meSecretsTestDB(t)
	d.signIns.start(loginKey("github:operator", "agy"), func() {})
	if code, _ := loginCall(newMux(d), "POST", "agy/code", "github:operator", url.Values{"code": {"x"}}); code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", code)
	}
}

// Only an operator sees the model accounts, and nobody pastes a login file.
func TestLoginFilesAreOnlyForTheSignInPage(t *testing.T) {
	d, _ := connectionsDash(t, func(http.ResponseWriter, *http.Request) {})
	mux := newMux(d)
	page := func(sub string) string {
		req := httptest.NewRequest("GET", "/dash/me/connections", nil)
		req.Header.Set("X-User-Sub", sub)
		req.Header.Set("Accept", "text/html")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w.Body.String()
	}
	if strings.Contains(page("github:alice"), "/dash/login/") {
		t.Error("a normal user sees the sign-in links")
	}
	for _, link := range []string{"/dash/login/codex", "/dash/login/whatsapp"} {
		if !strings.Contains(page("github:operator"), link) {
			t.Errorf("the operator does not see %s", link)
		}
	}
	for _, path := range []string{"/dash/me/env", "/dash/me/secrets"} {
		if w := envReq(t, mux, "POST", path, "github:alice", `{"key":"CODEX_AUTH_JSON","value":"{}"}`); w.Code != http.StatusBadRequest {
			t.Errorf("POST %s CODEX_AUTH_JSON = %d, want 400", path, w.Code)
		}
	}
}

// A second click on Finish after the sign-in worked does not turn it into a failure.
func TestLateFailureKeepsTheResult(t *testing.T) {
	var states loginStates
	key := loginKey("github:operator", "agy")
	state := states.start(key, func() {})
	states.set(state, runedv1.LoginEvent{Kind: runedv1.LoginDone})
	states.set(state, runedv1.LoginEvent{Kind: runedv1.LoginFailed, Error: "late"})
	if got, _ := states.snapshot(key); got.event.Kind != runedv1.LoginDone {
		t.Errorf("state = %+v, want done", got.event)
	}
}
