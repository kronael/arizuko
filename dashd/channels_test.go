package main

// Spec 8/15 — dashd /dash/channels/whatsapp/pair surface. Operator-only
// (** super-grant). Non-admin gets 403; admin POST proxies to whapd and
// emits an audit_log event.

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store/acl"
)

func TestDash_WhatsappPair_NonAdminDenied(t *testing.T) {
	srv, _, _ := newRWDashServer(t)

	for _, p := range []string{
		"/dash/channels/whatsapp/pair",
		"/dash/channels/whatsapp/pair/status",
	} {
		req, _ := http.NewRequest("GET", srv.URL+p, nil)
		req.Header.Set("X-User-Sub", "bob@nogrant")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode == 200 {
			t.Errorf("%s: got 200, want 403 for non-admin", p)
		}
	}

	form := url.Values{"phone": {"+420735544891"}}
	req, _ := http.NewRequest("POST", srv.URL+"/dash/channels/whatsapp/pair/start",
		strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-User-Sub", "bob@nogrant")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode == 200 {
		t.Errorf("pair-start: got 200, want 403 for non-admin")
	}
}

func TestDash_WhatsappPairStart_AdminProxiesAndAudits(t *testing.T) {
	mockWhapd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/pair/start" {
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"code":"ABC12345","expires_at":"2026-05-17T15:00:00Z"}`))
			return
		}
		w.WriteHeader(404)
	}))
	t.Cleanup(mockWhapd.Close)
	t.Setenv("WHAPD_URL", mockWhapd.URL)

	srv, inst, _ := newRWDashServer(t)
	// audit.Emit writes through the process-global sink main() wires to routd.db.
	audit.Init(inst.Store.Obj(), "test")
	t.Cleanup(func() { audit.Init(nil, "") })
	s := inst.Store
	if err := acl.AddACLRow(s, core.ACLRow{
		Principal: "alice@x", Action: "admin", Scope: "**", Effect: "allow",
	}, ""); err != nil {
		t.Fatal(err)
	}

	form := url.Values{"phone": {"+420735544891"}}
	req, _ := http.NewRequest("POST", srv.URL+"/dash/channels/whatsapp/pair/start",
		strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-User-Sub", "alice@x")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	body := readBody(t, resp)
	if !strings.Contains(body, "ABC12345") {
		t.Errorf("body missing code: %q", body)
	}

	// The event landed in audit_log (routd.db's sink) with the operator sub +
	// phone — not as a synthetic `messages` row in the retired monolith.
	auditCount := 0
	for _, r := range auditRowsFor(t, inst.Store.Obj(), "channel.pair.start") {
		if r.Category == "channel" && r.ActorSub == "alice@x" &&
			strings.Contains(r.ParamsSummary, "+420735544891") {
			auditCount++
		}
	}
	if auditCount != 1 {
		t.Errorf("recorded rows = %d, want 1", auditCount)
	}
}

// The page's poll gets the block the server renders, so the page holds no
// second copy of the state labels; every other caller gets whapd's JSON.
func TestDash_WhatsappPairStatus_FragmentForThePagePoll(t *testing.T) {
	mockWhapd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"state":"pair_code","since":"<b>now</b>"}`))
	}))
	t.Cleanup(mockWhapd.Close)
	t.Setenv("WHAPD_URL", mockWhapd.URL)

	d := &dash{routd: routdDB(t)}
	get := func(htmx bool) string {
		r := asOperator(httptest.NewRequest("GET", "/dash/channels/whatsapp/pair/status", nil))
		if htmx {
			r.Header.Set("HX-Request", "true")
		}
		w := httptest.NewRecorder()
		newMux(d).ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("status (htmx=%v) = %d: %s", htmx, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	if got, want := get(true), `<p>session: <strong>awaiting pairing code</strong> since &lt;b&gt;now&lt;/b&gt;</p>`; got != want {
		t.Errorf("poll fragment = %q, want %q", got, want)
	}
	if got := get(false); !strings.Contains(got, `"state":"pair_code"`) {
		t.Errorf("plain request = %q, want whapd's JSON", got)
	}

	page := httptest.NewRecorder()
	newMux(d).ServeHTTP(page, asOperator(httptest.NewRequest("GET", "/dash/channels/whatsapp/pair", nil)))
	if body := page.Body.String(); !strings.Contains(body, `hx-get="/dash/channels/whatsapp/pair/status"`) ||
		strings.Contains(body, "stateLabel") {
		t.Errorf("pair page does not poll the server-rendered block: %s", body)
	}
}

func readBody(t *testing.T, resp *http.Response) string {
	t.Helper()
	buf := make([]byte, 4096)
	n, _ := resp.Body.Read(buf)
	return string(buf[:n])
}
