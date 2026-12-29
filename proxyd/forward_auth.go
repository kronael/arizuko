package main

import (
	"log/slog"
	"net/http"
	"path"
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

	routeAuth := s.forwardRouteAuth(orig)
	if s.forwardRouteAuth(r.URL.Query().Get("route")) == "operator" {
		routeAuth = "operator"
	}
	authed := s.decideForwardAuth(r)
	if authed != nil && routeAuth == "operator" && !auth.IsOperator(authed) {
		slog.Warn("forward auth denied", "reason", "not_an_operator", "route", orig, "remote", clientIP(r))
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if authed == nil && routeAuth == "optional" {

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

// forwardRouteAuth is the auth class of the route uri belongs to. Empty means no
// route claims it, and the caller then needs a sign-in. A failed read is the
// strictest class, so an outage opens no operator page.
func (s *server) forwardRouteAuth(uri string) string {
	if !strings.HasPrefix(uri, "/") {
		return ""
	}
	if i := strings.IndexAny(uri, "?#"); i >= 0 {
		uri = uri[:i]
	}
	// a proxy may route on the cleaned path and pass the raw one
	clean := path.Clean(uri)
	if strings.HasSuffix(uri, "/") && clean != "/" {
		clean += "/"
	}
	routes, err := s.routes()
	if err != nil {
		slog.Error("forward auth: route read failed; requiring an operator", "err", err)
		return "operator"
	}
	if rt := MatchRoute(routes, clean); rt != nil {
		return rt.Auth
	}
	return ""
}
