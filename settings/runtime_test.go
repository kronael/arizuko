package settings

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRuntimePrecedence(t *testing.T) {
	const canary = "settings-test-secret"
	lookup, applied := (Runtime{Revision: 3, Overrides: map[string]string{
		"EMAIL_PASSWORD": canary, "EMAIL_TRUSTED_AUTHSERV": "",
	}}).Resolve("emaid-second", func(key string) (string, bool) {
		values := map[string]string{"EMAIL_PASSWORD": "env-password", "EMAIL_TRUSTED_AUTHSERV": "env-authserv", "EMAIL_ACCOUNT": "env@example.org"}
		value, ok := values[key]
		return value, ok
	})
	want := map[string][3]string{
		"EMAIL_PASSWORD":         {canary, "stored", "set"},
		"EMAIL_TRUSTED_AUTHSERV": {"", "stored", ""},
		"EMAIL_ACCOUNT":          {"env@example.org", ".env", "env@example.org"},
		"EMAIL_STRICT_AUTH":      {"false", "default", "false"},
	}
	for _, view := range applied.Keys {
		expected, ok := want[view.Key]
		if ok && [3]string{lookup(view.Key), view.Source, view.Value} != expected {
			t.Errorf("unexpected resolution for %s", view.Key)
		}
		delete(want, view.Key)
	}
	data, err := json.Marshal(applied)
	if err != nil || len(want) != 0 || applied.Revision != 3 || strings.Contains(string(data), canary) {
		t.Fatal("incomplete resolution or unsafe applied response")
	}
}

func TestRuntimeDistinguishesUnavailableFromAbsent(t *testing.T) {
	service := RuntimeService("teled", "http://teled-atlas:8080")
	if service != "teled-atlas" {
		t.Fatal("variant hostname was lost")
	}
	for _, tc := range []struct {
		name      string
		code      int
		available bool
	}{
		{"absent", 200, true},
		{"unavailable", 503, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/internal/daemon_settings/teled-atlas" || r.Header.Get("Authorization") != "Bearer service-bearer" {
					t.Error("wrong self-read target or bearer")
				}
				w.WriteHeader(tc.code)
				_, _ = w.Write([]byte(`{"revision":0,"overrides":{}}`))
			}))
			defer server.Close()
			runtime, err := ReadRuntime(context.Background(), server.URL, service, func(context.Context) (string, error) {
				return "service-bearer", nil
			})
			if (err == nil) != tc.available || runtime.Revision != 0 || len(runtime.Overrides) != 0 {
				t.Fatal("unexpected startup result")
			}
		})
	}
}

func TestRuntimeNormalizesEnv(t *testing.T) {
	for _, tc := range []struct {
		service, key, input, value, source string
	}{
		{"slakd", "SLAKD_USERS_CACHE_TTL", "bad", "900", "default"},
		{"onbod", "ONBOARD_POLL_INTERVAL", "bad", "10s", "default"},
		{"routd", "ENGAGEMENT_TTL", "0", "0s", ".env"},
		{"routd", "ENGAGEMENT_TTL", "-1s", "30m", "default"},
		{"routd", "OBSERVE_WINDOW_CHARS", "bad", "4000", "default"},
		{"googd", "GDRIVE_POLL_INTERVAL", "", "30s", "default"},
		{"googd", "GDRIVE_POLL_INTERVAL", "1s", "30s", "default"},
		{"googd", "GDRIVE_POLL_INTERVAL", " 45s ", "45s", ".env"},
	} {
		t.Run(tc.key+"/"+tc.input, func(t *testing.T) {
			lookup, applied := (Runtime{}).Resolve(tc.service, func(key string) (string, bool) {
				return tc.input, key == tc.key
			})
			if lookup(tc.key) != tc.value {
				t.Fatal("wrong resolved value")
			}
			for _, view := range applied.Keys {
				if view.Key == tc.key && (view.Source != tc.source || view.Value != tc.value) {
					t.Fatal("wrong applied value or source")
				}
			}
		})
	}
}
