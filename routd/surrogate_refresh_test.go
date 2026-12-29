package routd

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/auth/surrogate"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/secrets"
)

// brokerDB opens a routd.db (with the 0017 oauth columns), sets the keyring, and
// seeds one user-scoped surrogate-OAuth row. The engine's token endpoint is the
// httptest handler; hits counts refresh calls.
func brokerDB(t *testing.T, handler http.HandlerFunc) (*DB, *int32) {
	t.Helper()
	db, err := OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetSecretKeys([]byte("k"))

	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	db.SetSurrogate(surrogate.NewEngineWith(
		map[string]surrogate.Provider{"github": {TokenURL: srv.URL, SecretKey: "GITHUB_TOKEN", Scopes: []string{"repo"}}},
		map[string]surrogate.ClientCreds{"github": {ID: "id", Secret: "sec"}},
	))
	return db, &hits
}

func seedOAuthRow(t *testing.T, db *DB, value, refresh string, expiresAt time.Time) {
	t.Helper()
	seed := store.NewOver(db.Obj())
	seed.SetSecretKeys([]byte("k"))
	if err := secrets.PutOAuthSecret(seed, "github:alice", "GITHUB_TOKEN", value, "github", refresh, expiresAt, "repo"); err != nil {
		t.Fatal(err)
	}
}

// Acceptance (b): a token still in its validity window is returned verbatim; the
// broker does not hit the refresh endpoint.
func TestBroker_FreshTokenNoRefresh(t *testing.T) {
	db, hits := brokerDB(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("refresh endpoint must not be hit for a fresh token")
	})
	seedOAuthRow(t, db, "old-access", "refresh-1", time.Now().Add(time.Hour))

	got, _, err := db.ConnectorSecrets("main", "github:alice", []string{"GITHUB_TOKEN"})
	if err != nil {
		t.Fatal(err)
	}
	if got["GITHUB_TOKEN"] != "old-access" {
		t.Errorf("GITHUB_TOKEN = %q, want old-access", got["GITHUB_TOKEN"])
	}
	if n := atomic.LoadInt32(hits); n != 0 {
		t.Errorf("refresh hits = %d, want 0", n)
	}
}

// Acceptance (c): a token within 60s of expiry is refreshed at call time; the
// row is updated and the fresh token is returned.
func TestBroker_RefreshNearExpiry(t *testing.T) {
	db, hits := brokerDB(t, func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "refresh-1" {
			t.Errorf("refresh request form = %v", r.Form)
		}
		_, _ = w.Write([]byte(`{"access_token":"new-access","refresh_token":"refresh-2","expires_in":3600,"scope":"repo"}`))
	})
	seedOAuthRow(t, db, "old-access", "refresh-1", time.Now().Add(30*time.Second))

	got, _, err := db.ConnectorSecrets("main", "github:alice", []string{"GITHUB_TOKEN"})
	if err != nil {
		t.Fatal(err)
	}
	if got["GITHUB_TOKEN"] != "new-access" {
		t.Errorf("GITHUB_TOKEN = %q, want new-access", got["GITHUB_TOKEN"])
	}
	if n := atomic.LoadInt32(hits); n != 1 {
		t.Errorf("refresh hits = %d, want 1", n)
	}
	// Row updated in place (value + refresh + expiry).
	reader := store.NewOver(db.Obj())
	reader.SetSecretKeys([]byte("k"))
	rows, _ := secrets.UserOAuthSecrets(reader, "github:alice", []string{"GITHUB_TOKEN"})
	if len(rows) != 1 || rows[0].Value != "new-access" || rows[0].Refresh != "refresh-2" {
		t.Fatalf("row after refresh = %+v", rows)
	}
	if time.Until(rows[0].ExpiresAt) < 30*time.Minute {
		t.Errorf("expires_at not pushed out: %v", rows[0].ExpiresAt)
	}
}

// Acceptance (d): a rejected refresh_token nulls the row's oauth columns, drops
// the key, and surfaces a reconnect error.
func TestBroker_RefreshRejectedSignalsReconnect(t *testing.T) {
	db, _ := brokerDB(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		// invalid_grant is the RFC 6749 §5.2 dead-refresh-token signal (F9): only it
		// reconnects; other OAuth errors are transient and keep the credential.
		_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
	})
	seedOAuthRow(t, db, "old-access", "revoked", time.Now().Add(30*time.Second))

	got, _, err := db.ConnectorSecrets("main", "github:alice", []string{"GITHUB_TOKEN"})
	if err == nil || !strings.Contains(err.Error(), "reconnect") {
		t.Fatalf("err = %v, want a reconnect error", err)
	}
	if _, ok := got["GITHUB_TOKEN"]; ok {
		t.Error("revoked key must be dropped from the resolved set")
	}
	// expires_at + refresh_val taken away; value + provider survive. Absent is
	// the only null this model has, so "gone" is the attribute not being there.
	attrs := rawSecret(t, db, secrets.ScopeUser, "github:alice", "GITHUB_TOKEN").Attrs
	_, exp := attrs["expires_at"]
	_, ref := attrs["refresh_val"]
	if exp || ref {
		t.Errorf("oauth attributes still present after revoke: expires_at=%v refresh_val=%v", exp, ref)
	}
}

// F69: the reactive half. RefreshConnectorSecrets forces the refresh regardless
// of expires_at — a token with an hour of stated life left is exactly the case
// the 401 retry exists for (a provider whose expires_in is optimistic), and the
// proactive near-expiry check would refresh nothing.
func TestBroker_ForcedRefreshIgnoresExpiry(t *testing.T) {
	db, hits := brokerDB(t, func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("refresh_token") != "refresh-1" {
			t.Errorf("refresh request form = %v", r.Form)
		}
		_, _ = w.Write([]byte(`{"access_token":"new-access","refresh_token":"refresh-2","expires_in":3600,"scope":"repo"}`))
	})
	seedOAuthRow(t, db, "old-access", "refresh-1", time.Now().Add(time.Hour))

	// The proactive path leaves it alone — that is the gap.
	if got, _, err := db.ConnectorSecrets("main", "github:alice", []string{"GITHUB_TOKEN"}); err != nil {
		t.Fatal(err)
	} else if got["GITHUB_TOKEN"] != "old-access" || atomic.LoadInt32(hits) != 0 {
		t.Fatalf("proactive path refreshed a healthy-looking token: %q hits=%d",
			got["GITHUB_TOKEN"], atomic.LoadInt32(hits))
	}

	got, err := db.RefreshConnectorSecrets("main", "github:alice", []string{"GITHUB_TOKEN"})
	if err != nil {
		t.Fatal(err)
	}
	if got["GITHUB_TOKEN"] != "new-access" {
		t.Errorf("GITHUB_TOKEN = %q, want new-access", got["GITHUB_TOKEN"])
	}
	if n := atomic.LoadInt32(hits); n != 1 {
		t.Errorf("refresh hits = %d, want 1", n)
	}
}

// A forced refresh writes NO secret.read audit row: it is a retry of a call the
// ConnectorSecrets that opened it already audited, and a second row would read
// as a second use of the credential.
func TestBroker_ForcedRefreshWritesNoAuditRow(t *testing.T) {
	db, _ := brokerDB(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"new-access","refresh_token":"refresh-2","expires_in":3600,"scope":"repo"}`))
	})
	seedOAuthRow(t, db, "old-access", "refresh-1", time.Now().Add(time.Hour))

	if _, err := db.RefreshConnectorSecrets("main", "github:alice", []string{"GITHUB_TOKEN"}); err != nil {
		t.Fatal(err)
	}
	uses, err := audit.Query(t.Context(), db.Obj(), audit.Filter{Category: audit.CategorySecret, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(uses); n != 0 {
		t.Fatalf("secret.read rows = %d, want 0 (the retry must not double-count the use)", n)
	}
}

// F10a: a provider that left the registry (or lost its operator client creds) is
// a PERMANENT fault. It must log at ERROR — the transient WARN reads as a network
// blip and hides the misconfiguration forever — and it must keep the stale token,
// because nulling the row would force every user of that provider to reconnect
// over one operator mistake.
func TestBroker_MisconfiguredProviderIsErrorNotTransient(t *testing.T) {
	logs := captureInfoLog(t)
	db, hits := brokerDB(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("a misconfigured provider must not reach the network")
	})
	// The row names a provider the registry does not carry.
	seed := store.NewOver(db.Obj())
	seed.SetSecretKeys([]byte("k"))
	if err := secrets.PutOAuthSecret(seed, "github:alice", "GITLAB_TOKEN", "old-access", "gitlab", "refresh-1", time.Now().Add(30*time.Second), "api"); err != nil {
		t.Fatal(err)
	}

	got, _, err := db.ConnectorSecrets("main", "github:alice", []string{"GITLAB_TOKEN"})
	if err != nil {
		t.Fatal(err)
	}
	if got["GITLAB_TOKEN"] != "old-access" {
		t.Errorf("GITLAB_TOKEN = %q, want the stale token kept", got["GITLAB_TOKEN"])
	}
	if n := atomic.LoadInt32(hits); n != 0 {
		t.Errorf("refresh hits = %d, want 0", n)
	}
	out := logs()
	if !strings.Contains(out, "level=ERROR") || !strings.Contains(out, "provider misconfigured") {
		t.Errorf("want an ERROR-level misconfiguration log, got:\n%s", out)
	}
	if strings.Contains(out, "transient refresh failure") {
		t.Errorf("misconfiguration laundered as transient:\n%s", out)
	}
}

// A person can connect again while a refresh is in flight. Neither the refreshed
// token nor the rejection of the old one may overwrite what they connected.
func TestBroker_ReconnectDuringRefreshKeepsTheNewCredential(t *testing.T) {
	for name, answer := range map[string]string{
		"refreshed": `{"access_token":"stale-access","refresh_token":"stale-refresh","expires_in":3600}`,
		"rejected":  `{"error":"invalid_grant"}`,
	} {
		t.Run(name, func(t *testing.T) {
			var db *DB
			db, _ = brokerDB(t, func(w http.ResponseWriter, _ *http.Request) {
				seedOAuthRow(t, db, "reconnected", "refresh-new", time.Now().Add(time.Hour))
				_, _ = w.Write([]byte(answer))
			})
			seedOAuthRow(t, db, "old-access", "refresh-1", time.Now().Add(30*time.Second))

			got, _, err := db.ConnectorSecrets("main", "github:alice", []string{"GITHUB_TOKEN"})
			if err != nil || got["GITHUB_TOKEN"] != "reconnected" {
				t.Fatalf("the call got %q, %v; want the new credential", got["GITHUB_TOKEN"], err)
			}
			reader := store.NewOver(db.Obj())
			reader.SetSecretKeys([]byte("k"))
			rows, err := secrets.UserOAuthSecrets(reader, "github:alice", []string{"GITHUB_TOKEN"})
			if err != nil || len(rows) != 1 || rows[0].Value != "reconnected" || rows[0].Refresh != "refresh-new" {
				t.Fatalf("row = %+v %v", rows, err)
			}
		})
	}
}
