package settings

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/objstore/dynstore/dyntest"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

func TestMain(m *testing.M) { dyntest.Main(m) }

type probeTransport func(*http.Request) (*http.Response, error)

func (f probeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func probeReply(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}
}

func TestPlatformChecks(t *testing.T) {
	previous := platformClient.Transport
	t.Cleanup(func() { platformClient.Transport = previous })
	for _, tc := range []struct {
		service, key, value, method, url, authorization, body string
		status                                                int
		want                                                  error
	}{
		{"teled", "TELEGRAM_BOT_TOKEN", "123:canary", "GET",
			"https://api.telegram.org/bot123:canary/getMe", "", `{"ok":true}`, 200, nil},
		{"discd", "DISCORD_TOKEN", "Bot canary", "GET",
			"https://discord.com/api/v10/users/@me", "Bot canary", `{"id":"123"}`, 200, nil},
		{"discd", "DISCORD_TOKEN", "canary", "GET",
			"https://discord.com/api/v10/users/@me", "canary", "", 401, ErrInvalid},
		{"slakd", "SLACK_BOT_TOKEN", "canary", "POST",
			"https://slack.com/api/auth.test", "Bearer canary", `{"ok":false,"error":"invalid_auth"}`, 200, ErrInvalid},
		{"slakd", "SLACK_BOT_TOKEN", "canary", "POST",
			"https://slack.com/api/auth.test", "Bearer canary", "", 429, ErrUnavailable},
		{"teled", "TELEGRAM_BOT_TOKEN", "123:canary", "GET",
			"https://api.telegram.org/bot123:canary/getMe", "", "", 0, ErrUnavailable},
	} {
		calls := 0
		platformClient.Transport = probeTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.Method != tc.method || r.URL.String() != tc.url || r.Header.Get("Authorization") != tc.authorization {
				t.Error("wrong platform request")
			}
			if tc.status == 0 {
				return nil, errors.New("transport error with canary")
			}
			return probeReply(tc.status, tc.body), nil
		})
		def, err := Lookup(tc.service, tc.key)
		if err != nil {
			t.Fatal(err)
		}
		if err := def.check(t.Context(), tc.value); !errors.Is(err, tc.want) || calls != 1 {
			t.Errorf("%s status %d: error %v, requests %d", tc.service, tc.status, err, calls)
		}
	}
}

func TestSettingValidation(t *testing.T) {
	for _, tc := range []struct {
		service, key, value string
		valid               bool
	}{
		{"routd", "ENGAGEMENT_TTL", "0", true},
		{"routd", "ENGAGEMENT_TTL", "0s", true},
		{"routd", "ENGAGEMENT_TTL", "-1s", false},
		{"googd", "GDRIVE_POLL_INTERVAL", "1s", false},
		{"googd", "GDRIVE_POLL_INTERVAL", "10s", true},
		{"routd", "OBSERVE_WINDOW_MESSAGES", "-5", false},
		{"routd", "OBSERVE_WINDOW_CHARS", "0", true},
		{"routd", "TTS_VOICE", "", false},
		{"routd", "TTS_MODEL", "", false},
	} {
		def, err := Lookup(tc.service, tc.key)
		if err != nil {
			t.Fatal(err)
		}
		if err := def.check(t.Context(), tc.value); (err == nil) != tc.valid {
			t.Errorf("%s rejected or accepted %q incorrectly: %v", tc.key, tc.value, err)
		}
	}
}

func TestSettingsChangeBatchesSealedOverrideAndAudit(t *testing.T) {
	ctx := t.Context()
	driver := dyntest.Store(t)
	if err := Ensure(ctx, driver); err != nil {
		t.Fatal(err)
	}
	db := store.NewOver(driver).AsCLI("operator")
	db.SetSecretKeys([]byte("test key"))
	const service, key = "emaid-second", "EMAIL_PASSWORD"
	value := "settings-secret-canary"
	if err := Change(ctx, db, service, key, &value); err != nil {
		t.Fatal(err)
	}
	snapshot, err := Read(ctx, db, service)
	if err != nil || snapshot.Revision != 1 {
		t.Fatalf("read revision %d: %v", snapshot.Revision, err)
	}
	if strings.Contains(snapshot.values[key], value) || !strings.HasPrefix(snapshot.values[key], store.SecretV2Prefix) {
		t.Fatal("secret was not sealed")
	}
	values, err := snapshot.Overrides(db, service)
	if err != nil || values[key] != value {
		t.Fatal("secret did not round-trip")
	}
	if err := Change(ctx, db, service, key, nil); err != nil {
		t.Fatal(err)
	}
	snapshot, err = Read(ctx, db, service)
	if err != nil || snapshot.Revision != 2 || len(snapshot.values) != 0 {
		t.Fatalf("unset did not retain the revision: %d, %v", snapshot.Revision, err)
	}
	rows, err := audit.Query(ctx, driver, audit.Filter{})
	if err != nil || len(rows) != 2 {
		t.Fatalf("audit count %d: %v", len(rows), err)
	}
	actions := map[string]bool{"daemon_settings:set": true, "daemon_settings:unset": true}
	for _, row := range rows {
		if row.Actor != "cli:operator" || !actions[row.Action] ||
			strings.Contains(row.ParamsSummary, value) ||
			!strings.Contains(row.ParamsSummary, service) || !strings.Contains(row.ParamsSummary, key) {
			t.Fatal("unexpected settings audit metadata")
		}
		delete(actions, row.Action)
	}
}

func TestSettingsChangeRequiresKeyBeforeProbing(t *testing.T) {
	ctx := t.Context()
	driver := dyntest.Store(t)
	if err := Ensure(ctx, driver); err != nil {
		t.Fatal(err)
	}
	db := store.NewOver(driver)
	previous := platformClient.Transport
	t.Cleanup(func() { platformClient.Transport = previous })
	platformClient.Transport = probeTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("platform check ran without a keyring")
		return nil, ErrUnavailable
	})
	value := "123:canary"
	if err := Change(ctx, db, "teled", "TELEGRAM_BOT_TOKEN", &value); !errors.Is(err, store.ErrNoSecretsKey) {
		t.Fatalf("write without keyring: %v", err)
	}
	snapshot, err := Read(ctx, db, "teled")
	if err != nil || snapshot.Revision != 0 {
		t.Fatalf("write without keyring left revision %d: %v", snapshot.Revision, err)
	}
}

func TestSettingsChangeFencesPlatformCheck(t *testing.T) {
	ctx := t.Context()
	driver := dyntest.Store(t)
	if err := Ensure(ctx, driver); err != nil {
		t.Fatal(err)
	}
	db := store.NewOver(driver)
	db.SetSecretKeys([]byte("test key"))
	previous := platformClient.Transport
	t.Cleanup(func() { platformClient.Transport = previous })
	initial := "123:canary"
	platformClient.Transport = probeTransport(func(*http.Request) (*http.Response, error) {
		return probeReply(http.StatusOK, `{"ok":true}`), nil
	})
	if err := Change(ctx, db, "teled", "TELEGRAM_BOT_TOKEN", &initial); err != nil {
		t.Fatal(err)
	}
	candidate := "456:replacement"
	platformClient.Transport = probeTransport(func(*http.Request) (*http.Response, error) {
		return probeReply(http.StatusUnauthorized, `{"description":"456:replacement"}`), nil
	})
	if err := Change(ctx, db, "teled", "TELEGRAM_BOT_TOKEN", &candidate); !errors.Is(err, ErrInvalid) {
		t.Fatalf("rejected save: %v", err)
	}
	platformClient.Transport = probeTransport(func(*http.Request) (*http.Response, error) {
		if err := Change(ctx, db, "teled", "TELEGRAM_BOT_TOKEN", nil); err != nil {
			t.Fatal(err)
		}
		return probeReply(http.StatusOK, `{"ok":true}`), nil
	})
	if err := Change(ctx, db, "teled", "TELEGRAM_BOT_TOKEN", &candidate); !errors.Is(err, ErrConflict) {
		t.Fatalf("concurrent save: %v", err)
	}
	snapshot, err := Read(ctx, db, "teled")
	if err != nil || snapshot.Revision != 2 {
		t.Fatalf("revision after conflict %d: %v", snapshot.Revision, err)
	}
	values, err := snapshot.Overrides(db, "teled")
	if err != nil || len(values) != 0 {
		t.Fatal("failed writes changed the saved settings")
	}
	rows, err := audit.Query(ctx, driver, audit.Filter{})
	if err != nil || len(rows) != 2 {
		t.Fatalf("failed writes changed the audit: count %d, %v", len(rows), err)
	}
	items, err := driver.Query(ctx, objstore.Query{Entity: schema.DaemonSettings, Partition: schema.OwnerAuthd})
	if err != nil || len(items) != 1 {
		t.Fatalf("want one row for teled: count %d, %v", len(items), err)
	}
}
