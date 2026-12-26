package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/kronael/arizuko/resreg/resources"
	"github.com/kronael/arizuko/settings"
)

type settingsTransport func(*http.Request) (*http.Response, error)

func (f settingsTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSettingsPage(t *testing.T) {
	const canary = "settings-test-secret"
	const path = "/dash/settings/emaid-second/"
	d := &dash{routd: routdDB(t), authdURL: "http://authd", routdURL: "http://router.test", settingsVariants: []string{"emaid-second"},
		svc: func(context.Context) (string, error) { return "test-service-bearer", nil }}
	mux := http.NewServeMux()
	d.registerRoutes(mux)
	var unavailable, reject, envSecret, savedUnavailable bool
	var mutations int
	defaultClient := http.DefaultClient
	t.Cleanup(func() { http.DefaultClient = defaultClient })
	http.DefaultClient = &http.Client{Transport: settingsTransport(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer test-service-bearer" {
			t.Error("missing service bearer")
		}
		rec := httptest.NewRecorder()
		switch {
		case r.URL.Host == "authd" && r.URL.Path == "/v1/daemon_settings/routd":
			_, _ = fmt.Fprint(rec, "[]")
		case r.URL.Host == "router.test" && r.URL.Path == settings.AppliedPath:
			_, applied := (settings.Runtime{}).Resolve("routd", func(string) (string, bool) { return "", false })
			_ = json.NewEncoder(rec).Encode(applied)
		case r.URL.Host == "authd" && r.URL.Path == "/v1/daemon_settings/emaid-second":
			if savedUnavailable {
				rec.WriteHeader(http.StatusServiceUnavailable)
				break
			}
			_ = json.NewEncoder(rec).Encode([]settings.View{
				{Key: "EMAIL_PASSWORD", Value: canary, Source: "stored", Revision: 5},
				{Key: "EMAIL_ACCOUNT", Value: "saved@example.org", Source: "stored", Revision: 5},
				{Key: "EMAIL_STRICT_AUTH", Value: "false", Source: "not stored", Revision: 5},
			})
		case r.URL.Host == "authd" && strings.HasPrefix(r.URL.Path, "/v1/daemon_settings/emaid-second/EMAIL_"):
			mutations++
			if r.Header.Get("X-Operator-Sub") != "op@x" {
				t.Error("write did not attest the operator")
			}
			if envSecret {
				var input resources.DaemonSettingInput
				if r.Method != http.MethodPut || json.NewDecoder(r.Body).Decode(&input) != nil ||
					input.Value == nil || *input.Value != "" {
					t.Error("Disable must put an empty override")
				}
			}
			if reject {
				rec.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = fmt.Fprint(rec, canary)
			} else {
				rec.WriteHeader(http.StatusNoContent)
			}
		case r.URL.Host == "emaid-second:8080" && r.URL.Path == settings.AppliedPath:
			if unavailable {
				rec.WriteHeader(http.StatusServiceUnavailable)
				break
			}
			var views []settings.View
			for _, def := range settings.Definitions("emaid-second") {
				view := settings.View{Key: def.Key, Source: "default"}
				switch def.Key {
				case "EMAIL_PASSWORD":
					view.Value, view.Source = "set", "stored"
					if envSecret {
						view.Source = ".env"
					}
				case "EMAIL_ACCOUNT":
					view.Value, view.Source = "<script>alert(1)</script>", ".env"
				}
				views = append(views, view)
			}
			_ = json.NewEncoder(rec).Encode(settings.Applied{Revision: 4, Keys: views})
		default:
			t.Error("unexpected settings request")
			rec.WriteHeader(http.StatusNotFound)
		}
		return rec.Result(), nil
	})}

	for _, tc := range []struct {
		name, method, url, sub, origin, text                    string
		action, key, value, absent                              string
		code, writes                                            int
		unavailable, reject, empty, envSecret, savedUnavailable bool
	}{
		{name: "login", method: "GET", url: path, code: 401},
		{name: "operator only", method: "GET", url: path, sub: "member@x", code: 403},
		{name: "variant on index", method: "GET", url: settingsRoot, sub: "op@x", code: 200, text: path},
		{name: "runed has no settings", method: "GET", url: settingsRoot + "runed/", sub: "op@x", code: 404},
		{name: "routd waits for idle", method: "GET", url: settingsRoot + "routd/", sub: "op@x", code: 200, text: "Revision 0 is in force.", absent: "Showing saved settings."},
		{name: "pending", method: "GET", url: path + "?saved=1", sub: "op@x", code: 200, text: "Saved revision 5 is pending. Revision 4 is in force.", absent: "Status of emaid-second"},
		{name: "unavailable", method: "GET", url: path, sub: "op@x", code: 200, text: `value="false"`, unavailable: true},
		{name: "cross-origin", method: "POST", url: path, sub: "op@x", origin: "http://other.example", code: 403},
		{name: "missing origin", method: "POST", url: path, sub: "op@x", code: 403},
		{name: "empty secret", method: "POST", url: path, sub: "op@x", origin: "http://dashboard.example", code: 400, empty: true, text: "Use Clear"},
		{name: "save", method: "POST", url: path, sub: "op@x", origin: "http://dashboard.example", code: 303, writes: 1},
		{name: "safe error", method: "POST", url: path, sub: "op@x", origin: "http://dashboard.example", code: 422, writes: 1, reject: true, text: `id="EMAIL_PASSWORD-error"`},
		{name: "rejected text", method: "POST", url: path, sub: "op@x", origin: "http://dashboard.example", code: 422, writes: 1, reject: true, key: "EMAIL_ACCOUNT", value: "invalid & typed", text: `value="invalid &amp; typed"`},
		{name: "rejected text without saved settings", method: "POST", url: path, sub: "op@x", origin: "http://dashboard.example", code: 422, writes: 1, reject: true, savedUnavailable: true, key: "EMAIL_ACCOUNT", value: "invalid & typed", text: `value="invalid &amp; typed"`, absent: ">Saved: "},
		{name: "offer mask", method: "GET", url: path, sub: "op@x", code: 200, envSecret: true, text: "The daemon then runs without it."},
		{name: "mask env secret", method: "POST", url: path, sub: "op@x", origin: "http://dashboard.example", code: 303, writes: 1, envSecret: true, action: "mask"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			unavailable, reject, envSecret, savedUnavailable = tc.unavailable, tc.reject, tc.envSecret, tc.savedUnavailable
			before := mutations
			value := canary
			if tc.empty {
				value = ""
			}
			action, key := "save", "EMAIL_PASSWORD"
			if tc.key != "" {
				key, value = tc.key, tc.value
			}
			if tc.action != "" {
				action = tc.action
			}
			form := url.Values{"action": {action}, "key": {key}, "value": {value}}
			r := httptest.NewRequest(tc.method, "http://dashboard.example"+tc.url, strings.NewReader(form.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("X-User-Sub", tc.sub)
			r.Header.Set("Origin", tc.origin)
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			body := w.Body.String()
			if w.Code != tc.code || !strings.Contains(body, tc.text) || mutations-before != tc.writes || (tc.absent != "" && strings.Contains(body, tc.absent)) {
				t.Fatalf("status %d, want %d, or wrong page or write count", w.Code, tc.code)
			}
			if strings.Contains(body, canary) || strings.Contains(body, "<script>alert(1)</script>") {
				t.Fatal("page contains unescaped input or the canary")
			}
			if tc.name == "pending" && (!strings.Contains(body, `type="password" required autocomplete="new-password"`) ||
				!strings.Contains(body, "&lt;script&gt;alert(1)&lt;/script&gt;") ||
				!strings.Contains(body, "The service restarts") || strings.Count(body, ">Saved: ") != 1) {
				t.Fatal("wrong pending fields or missing password field, escaped value, or restart notice")
			}
		})
	}
}
