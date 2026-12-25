package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/store/schema"
)

// acceptRequest is the confirm page's POST with its double-submit CSRF pair.
func acceptRequest(token string) *http.Request {
	body := url.Values{auth.CSRFField: {"c"}}.Encode()
	req := httptest.NewRequest("POST", "/invite/"+token, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: csrfCookieName, Value: "c"})
	return req
}

// A link preview fetches the URL with GET, so GET writes nothing and only a
// POST carrying the CSRF pair spends the invite.
func TestInviteGetShowsAConfirmPageAndPostAccepts(t *testing.T) {
	db := testDB(t)
	seedFolder(t, db, "alice")
	token := createInvite(t, db, "alice", "cli", 1)
	mux := newOnbodMux(db, db, config{}, nil)
	serve := func(req *http.Request) *httptest.ResponseRecorder {
		req.Header.Set("X-User-Sub", "github:bob")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}

	for range 2 {
		w := serve(httptest.NewRequest("GET", "/invite/"+token, nil))
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `action="/invite/`+token+`"`) {
			t.Fatalf("GET: %d %s", w.Code, w.Body.String())
		}
	}
	forged := acceptRequest(token)
	forged.Header.Del("Cookie")
	if w := serve(forged); w.Code != http.StatusForbidden {
		t.Errorf("POST without the CSRF cookie: %d, want 403", w.Code)
	}
	if n := inviteUsed(t, db, schema.TokenRef(token)); n != 0 {
		t.Fatalf("used_count = %d before any accept, want 0", n)
	}
	if got := aclScopes(t, db, "github:bob"); len(got) != 0 {
		t.Fatalf("grants before any accept: %v", got)
	}

	if w := serve(acceptRequest(token)); w.Code != http.StatusSeeOther {
		t.Fatalf("POST: %d %s", w.Code, w.Body.String())
	}
	if n := inviteUsed(t, db, schema.TokenRef(token)); n != 1 {
		t.Errorf("used_count = %d, want 1", n)
	}
	if got := aclScopes(t, db, "github:bob"); len(got) != 1 || got[0] != "alice" {
		t.Errorf("grants = %v, want [alice]", got)
	}
}
