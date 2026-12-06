package main

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/kronael/arizuko/auth"
)

// handleForwardAuth answers only a TRUSTED_PROXIES peer: the response carries
// proxyd's transit bearer, which any other caller could otherwise collect. The
// client's own identity headers are dropped first, as route() does, so a forged
// X-User-Sub never reaches the answer.
func (s *server) handleForwardAuth(w http.ResponseWriter, r *http.Request) {
	if !s.trustedPeer(r) {
		slog.Warn("forward auth refused: peer not in TRUSTED_PROXIES", "remote", clientIP(r))
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	stripClientHeaders(r)
	orig := r.Header.Get("X-Forwarded-Uri")
	if orig == "" {
		orig = r.URL.Query().Get("route")
	}

	authed := s.decideForwardAuth(r)
	if authed == nil && s.forwardRouteIsOptional(orig) {

		// An `optional` route admits an anonymous caller and still carries proxyd's
		// transit proof — the route-token surface, where the token IS the credential
		// and a stamped sub only decides attribution (proxyd/README.md § Route rows).
		//
		// Without this the hop 303s every anonymous /chat/ and /hook/ visitor to
		// /auth/login, because the decision above knows nothing about the route class
		// while the in-proxyd path switches on it (main.go `case
		// "optional"`). The Caddy renderer sends `optional` through the hop
		// (proxycfg/caddy.go `authenticated`), so the two paths disagreed about the
		// one class that exists to be anonymous (BUGS `L405`).
		authed = s.attachTransit(r)
	}
	if authed == nil {
		slog.Warn("forward auth denied", "reason", "no_valid_credential",
			"route", orig, "remote", clientIP(r))
		redirectToLogin(w, r, orig)
		return
	}
	for _, h := range auth.TransitHeaders {
		if v := authed.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.WriteHeader(http.StatusOK)
}

// decideForwardAuth is requireAuth's decision without its response: the
// identified request on success, nil on refusal. Both callers run the same two
// attempts in the same order, so the endpoint cannot answer differently from
// the in-process gate.
func (s *server) decideForwardAuth(r *http.Request) *http.Request {
	if s.cfg.authSecret == "" {
		return nil
	}
	return s.tryAuth(r)
}

func (s *server) forwardRouteIsOptional(uri string) bool {
	if uri == "" || !strings.HasPrefix(uri, "/") {
		return false
	}
	if i := strings.IndexAny(uri, "?#"); i >= 0 {
		uri = uri[:i]
	}
	routes, err := s.routes()
	if err != nil {
		return false
	}
	rt := MatchRoute(routes, uri)
	return rt != nil && rt.Auth == "optional"
}
