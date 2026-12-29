package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/onboarding"
)

// user_profiles is routd-owned (routd/migrations 0011 + 0025); dashd reads it
// through routdStore(), so routd is the handle to wire.
func profileTestDB(t *testing.T) *dash {
	t.Helper()
	return &dash{routd: routdDB(t)}
}

func seedAuthUser(t *testing.T, d *dash, sub, name string) {
	t.Helper()
	if err := acl.CreateUserProfile(d.routdStore(), sub, sub, name); err != nil {
		t.Fatal(err)
	}
}

func TestProfile_NoIdentity(t *testing.T) {
	d := profileTestDB(t)
	mux := http.NewServeMux()
	d.registerRoutes(mux)
	req := httptest.NewRequest("GET", "/dash/profile/", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if !strings.Contains(w.Body.String(), "no identity") {
		t.Fatalf("expected no identity banner, got %s", w.Body.String())
	}
}

// The signed-in sub's own provider is the only one hidden; every other
// provider offers a link button.
func TestProfile_HidesOwnProviderOffersRest(t *testing.T) {
	d := profileTestDB(t)
	seedAuthUser(t, d, "google:alice", "Alice")

	mux := http.NewServeMux()
	d.registerRoutes(mux)
	req := httptest.NewRequest("GET", "/dash/profile/", nil)
	req.Header.Set("X-User-Sub", "google:alice")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	body := w.Body.String()

	if !strings.Contains(body, "google:alice") {
		t.Fatal("missing canonical sub")
	}
	if strings.Contains(body, `href="/auth/google?intent=link`) {
		t.Fatal("google link button should be hidden")
	}
	for _, p := range []string{"/auth/github?intent=link", "/auth/discord?intent=link"} {
		if !strings.Contains(body, p) {
			t.Fatalf("missing %s button, got: %s", p, body)
		}
	}
}

// The page lists every login and chat account that acts as the caller, offers the
// logins that are missing, and drops a chat account of the caller's own only.
func TestProfile_LinkedAccounts(t *testing.T) {
	authd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"identity":{"id":"google:alice","name":"Alice"},"subs":["google:alice","github:7"]}`))
	}))
	t.Cleanup(authd.Close)
	d := profileTestDB(t)
	d.authdURL = authd.URL
	d.svc = func(context.Context) (string, error) { return "t", nil }
	s := d.routdStore()
	for child, parent := range map[string]string{"telegram:user/42": "google:alice", "whatsapp:9": "google:bob"} {
		if err := onboarding.Pair(s, child, parent); err != nil {
			t.Fatal(err)
		}
	}
	if err := acl.AddMembership(s, "folder:demo", "google:alice", "manifest"); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	d.registerRoutes(mux)
	do := func(method, path, form string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(form))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-User-Sub", "user:google:alice")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}

	body := do("GET", "/dash/profile/", "").Body.String()
	for _, want := range []string{"github:7", "telegram:user/42", "/auth/discord?intent=link", "<code>/link</code>"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	for _, not := range []string{"whatsapp:9", "folder:demo", "/auth/github?intent=link"} {
		if strings.Contains(body, not) {
			t.Errorf("the page shows %q", not)
		}
	}
	for _, id := range []string{"whatsapp%3A9", "folder%3Ademo"} {
		if w := do("POST", "/dash/profile/unlink", "identity="+id); w.Code != http.StatusNotFound {
			t.Errorf("unlink %s = %d, want 404", id, w.Code)
		}
	}
	if err := acl.PutACLRow(s, core.ACLRow{Principal: "google:alice", Action: "admin", Scope: "alice/**", Effect: "allow"}); err != nil {
		t.Fatal(err)
	}
	limit := core.ACLRow{Principal: "google:alice", Action: "mcp:send", Scope: "hq", Effect: "deny"}
	if err := acl.PutACLRow(s, limit); err != nil {
		t.Fatal(err)
	}
	if w := do("POST", "/dash/profile/unlink", "identity=telegram%3Auser%2F42"); w.Code != http.StatusForbidden {
		t.Errorf("an unlink that sheds a deny = %d, want 403", w.Code)
	}
	if err := acl.RemoveACLRow(s, limit, ""); err != nil {
		t.Fatal(err)
	}
	if w := do("POST", "/dash/profile/unlink", "identity=telegram%3Auser%2F42"); w.Code != http.StatusSeeOther {
		t.Fatalf("unlink = %d: %s", w.Code, w.Body.String())
	}
	if got := memberNames(t, s, "google:alice"); len(got) != 1 || got[0] != "folder:demo" {
		t.Errorf("members after the unlink = %v, want the manifest edge only", got)
	}
	if got := memberNames(t, s, "google:bob"); len(got) != 1 {
		t.Errorf("another account lost its chat: %v", got)
	}
}

// memberNames are the direct children of parent.
func memberNames(t *testing.T, s *store.Store, parent string) []string {
	t.Helper()
	edges, err := acl.MemberEdges(s, parent)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, edge := range edges {
		names = append(names, edge.Child)
	}
	return names
}
