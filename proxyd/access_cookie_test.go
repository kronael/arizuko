package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kronael/arizuko/auth"
)

// cookieAuthd answers /v1/refresh with a fresh access JWT and counts the
// redemptions.
func cookieAuthd(t *testing.T, k *auth.SigningKey, calls *atomic.Int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		tok, _ := k.Sign(auth.TokenClaims{Sub: "user:google:alice", Typ: "user"}, 15*time.Minute)
		http.SetCookie(w, &http.Cookie{Name: "refresh_token", Value: "next", Path: "/"})
		_ = json.NewEncoder(w).Encode(map[string]any{"token": tok, "expires_at": time.Now().Add(15 * time.Minute).UTC()})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func cookieNamed(w *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func gated(s *server) http.HandlerFunc {
	return s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Sub", r.Header.Get("X-User-Sub"))
	})
}

func TestAccessCookie_RefreshOncePerSession(t *testing.T) {
	k, ks := es256KeySet(t)
	var calls atomic.Int32
	s := &server{cfg: config{authdURL: cookieAuthd(t, k, &calls).URL, authSecret: "s"}, ks: ks}
	h := gated(s)

	first := httptest.NewRequest("GET", "/dash/", nil)
	first.AddCookie(&http.Cookie{Name: "refresh_token", Value: "r0"})
	w := httptest.NewRecorder()
	h(w, first)
	access := cookieNamed(w, auth.AccessCookie)
	if access == nil || !access.HttpOnly || access.SameSite != http.SameSiteLaxMode || access.Expires.IsZero() {
		t.Fatalf("access cookie = %+v, want HttpOnly Lax with expiry", access)
	}
	for range 10 {
		r := httptest.NewRequest("GET", "/dash/", nil)
		r.AddCookie(&http.Cookie{Name: "refresh_token", Value: "next"})
		r.AddCookie(access)
		w := httptest.NewRecorder()
		h(w, r)
		if got := w.Header().Get("X-Sub"); got != "user:google:alice" {
			t.Fatalf("X-Sub = %q", got)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("refresh redeemed %d times, want 1", n)
	}
}

func TestAccessCookie_ConcurrentRequestsDoNotRedeem(t *testing.T) {
	k, ks := es256KeySet(t)
	var calls atomic.Int32
	s := &server{cfg: config{authdURL: cookieAuthd(t, k, &calls).URL, authSecret: "s"}, ks: ks}
	tok, _ := k.Sign(auth.TokenClaims{Sub: "user:google:alice", Typ: "user"}, time.Minute)
	h := gated(s)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			r := httptest.NewRequest("GET", "/dash/", nil)
			r.AddCookie(&http.Cookie{Name: "refresh_token", Value: "r0"})
			r.AddCookie(&http.Cookie{Name: auth.AccessCookie, Value: tok})
			w := httptest.NewRecorder()
			h(w, r)
			if w.Header().Get("X-Sub") == "" {
				t.Error("request not authenticated")
			}
		})
	}
	wg.Wait()
	if n := calls.Load(); n != 0 {
		t.Fatalf("refresh redeemed %d times, want 0", n)
	}
}

func TestAccessCookie_ExpiredRefreshesOnce(t *testing.T) {
	k, ks := es256KeySet(t)
	var calls atomic.Int32
	s := &server{cfg: config{authdURL: cookieAuthd(t, k, &calls).URL, authSecret: "s"}, ks: ks}
	old, err := k.Sign(auth.TokenClaims{Sub: "user:google:alice", Typ: "user"}, -time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/dash/", nil)
	r.AddCookie(&http.Cookie{Name: "refresh_token", Value: "r0"})
	r.AddCookie(&http.Cookie{Name: auth.AccessCookie, Value: old})
	w := httptest.NewRecorder()
	gated(s)(w, r)
	if n := calls.Load(); n != 1 {
		t.Fatalf("refresh redeemed %d times, want 1", n)
	}
	if c := cookieNamed(w, auth.AccessCookie); c == nil || c.Value == old {
		t.Fatal("expired access cookie not replaced")
	}
}

func TestAccessCookie_IdentifiesOnOptionalRoute(t *testing.T) {
	k, ks := es256KeySet(t)
	tok, _ := k.Sign(auth.TokenClaims{Sub: "user:google:alice", Typ: "user"}, time.Minute)
	s, _ := optionalServer(t, ks, nil)
	req := httptest.NewRequest("GET", "/chat/tok/deep", nil)
	req.RemoteAddr = "3.3.3.3:3000"
	req.AddCookie(&http.Cookie{Name: auth.AccessCookie, Value: tok})
	w := httptest.NewRecorder()
	s.route(w, req)
	if got := w.Header().Get("X-Echo-Sub"); got != "user:google:alice" {
		t.Fatalf("X-User-Sub = %q, want user:google:alice", got)
	}
}
