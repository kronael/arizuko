package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDaemonSettingsAccess(t *testing.T) {
	t.Setenv("SECRETS_KEY", "settings-test-key")
	driver, a := auditTestAuthd(t)
	mux := (&server{a: a}).mux(nil)
	token := func(daemon, typ string, scope []string) string {
		t.Helper()
		value, err := a.MintForSubject("service:"+daemon, typ, nil, scope, "")
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	dash := token("dashd", "service", serviceGrants["service:dashd"])
	email := token("emaid", "service", serviceGrants["service:emaid"])
	slack := token("slakd", "service", serviceGrants["service:slakd"])
	onbodScopes := serviceGrants["service:onbod"]
	if len(onbodScopes) != 0 {
		t.Fatal("onbod has grants beyond settings self-read")
	}
	onbod := token("onbod", "service", onbodScopes)
	runed := token("runed", "service", nil)
	const list = "/v1/daemon_settings/emaid-second"
	const path = list + "/EMAIL_PASSWORD"
	const self = "/internal/daemon_settings/emaid-second"
	const canary = "settings-test-secret"
	const body = `{"value":"` + canary + `"}`

	for _, tc := range []struct {
		method, path, token, actor, body string
		status                           int
		secret                           bool
	}{
		{"PUT", path, dash, "", body, 400, false},
		{"PUT", path + "?value=" + canary, dash, "alice", "", 401, false},
		{"GET", self, email, "", "", 200, false},
		{"PUT", path, email, "alice", body, 403, false},
		{"PUT", path, dash, "alice", `{}`, 400, false},
		{"PUT", path, dash, "alice", `{"value":123}`, 400, false},
		{"PUT", path, dash, "alice", `{"value":` + canary + `}`, 400, false},
		{"PUT", path, dash, "alice", `{"value":"` + strings.Repeat("x", 8193) + `"}`, 422, false},
		{"PUT", path, dash, "alice", body, 204, false},
		{"GET", list, dash, "", "", 200, false},
		{"GET", list, email, "", "", 403, false},
		{"GET", self, "", "", "", 401, false},
		{"GET", self, dash, "", "", 403, false},
		{"GET", self, slack, "", "", 403, false},
		{"GET", self, email, "", "", 200, true},
		{"GET", "/internal/daemon_settings/emaid", email, "", "", 200, false},
		{"GET", "/internal/daemon_settings/onbod", onbod, "", "", 200, false},
		{"GET", "/internal/daemon_settings/runed", runed, "", "", 403, false},
		{"GET", "/openapi.json", "", "", "", 200, false},
		{"DELETE", path, dash, "alice", "", 204, false},
		{"GET", self, email, "", "", 200, false},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Authorization", "Bearer "+tc.token)
		req.Header.Set("X-Operator-Sub", tc.actor)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		output := rec.Body.String()
		if rec.Code != tc.status || strings.Contains(output, canary) != tc.secret {
			t.Fatalf("%s %s: status %d, want %d, secret present %t", tc.method,
				strings.Split(tc.path, "?")[0], rec.Code, tc.status, strings.Contains(output, canary))
		}
		if tc.path == self && rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("self-read is cacheable")
		}
		if tc.path == list && tc.status == 200 && !strings.Contains(output, `"value":"set"`) {
			t.Fatal("management read did not show a set flag")
		}
		if tc.path == "/openapi.json" && strings.Contains(output, "/internal/daemon_settings") {
			t.Fatal("OpenAPI includes the self-read")
		}
	}
	for _, action := range []string{"set", "unset"} {
		rows := auditRowsFor(t, driver, "daemon_settings:"+action)
		if len(rows) != 1 || rows[0].Actor != "user:alice" || strings.Contains(rows[0].ParamsSummary, canary) {
			t.Fatalf("%s: wrong settings audit metadata", action)
		}
	}
}
