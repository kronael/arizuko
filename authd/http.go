package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/obs"
	"github.com/kronael/arizuko/resreg"
)

// maxBodyBytes caps request bodies on the token endpoints; both carry only a
// short secret, so a larger body is malformed or hostile (authd/README.md).
const maxBodyBytes = 4 << 10

// serviceGrants maps a service principal to the scopes it may obtain at boot
// (authd/README.md). Declared here, mechanical: no
// per-deployment DB state.
var serviceGrants = map[string][]string{
	// authd self-mints service:authd for the grants backend; it needs
	// grants:read, not keys:read (/v1/keys is public).
	"service:authd": {"grants:read"},
	// service:routd dispatches runs, resolves identities at authd, and
	// federates /invite + /gate to onbod, which OWNS those tables.
	"service:routd": {"runs:run", "runs:kill", "identity:read", "invites:write", "gates:write"},
	// service:runed holds no grant: runed mints nothing and only VERIFIES its
	// callers; the turn is credentialed by routd's SO_PEERCRED socket (BUGS
	// B1/L8).
	// Channel adapters post inbound to routd's /v1/messages; a missing entry
	// means empty scope and every inbound 401/403s. Multi-account variants
	// share the base principal.
	"service:teled": {"messages:write"},
	"service:whapd": {"messages:write"},
	"service:discd": {"messages:write"},
	"service:slakd": {"messages:write"},
	"service:emaid": {"messages:write"},
	"service:gitd":  {"messages:write"},
	"service:googd": {"messages:write"},
	// webd is web ingress, not a channel adapter, but it posts the same way;
	// without this entry every form/widget submission 403s.
	"service:webd": {"messages:write"},
	// dashd is the operator UI; a missing entry means empty scope and the
	// control 403s silently (BUGS F15a). None of these is reachable by a human
	// bearer (a user token's scope list holds folder globs), and the ceiling
	// is exactly this set: dashd does not originate work (runs:run), speak as
	// a channel (messages:write) or read credentials (secrets:read,
	// grants:read); authd/service_dashd_test.go pins the set. routes:read's widest read
	// never selects the token value; tasks:read and messages:read are
	// read-only (BUGS L142).
	"service:dashd": {
		"runs:kill", "routes:read", "routes:write", "audit:read",
		"pending_actions:read", "pending_actions:write",
		"dead_letters:read", "dead_letters:write",
		"turn_control:read", "turn_control:write",
		"tasks:read", "messages:read", "acl:read", "identity:read",
		"daemon_settings:read", "daemon_settings:write",
	},
}

// GrantsFetcher resolves the scope ceiling for a login or a refresh. authd is
// not the grants authority (routd is; authd/README.md).
type GrantsFetcher interface {
	// FetchGrants returns the BARE sub's scope ceiling + folder subtree.
	// ErrNoGrants: the sub has no grant rows; any other error: backend down.
	FetchGrants(ctx context.Context, bareSub string) (GrantsSnapshot, error)
}

type GrantsSnapshot struct {
	Scope  []string
	Folder string
}

// ErrNoGrants distinguishes "sub has no grants" from "grants backend down" so
// the login and refresh paths can map each intentionally.
var ErrNoGrants = errors.New("no grants for sub")

type server struct {
	a              *Authd
	serviceSecrets map[string]string // bootstrap key -> service principal (sub)
	grants         GrantsFetcher     // nil when GRANTS_URL is unset
	secureCookies  bool              // mark refresh cookies Secure (https deployment)
	// gateDash gates GET /dash/authd/ (dashd/README.md): the dashboard trusts the
	// proxyd-verified end-user identity, not a bearer. false: local dev, gate
	// open.
	gateDash bool
}

// dashKeySet answers the keys the dashboard gate verifies with, read from the
// store, or nil when the gate is open.
func (s *server) dashKeySet() (*auth.KeySet, error) {
	if !s.gateDash {
		return nil, nil
	}
	return s.a.LocalKeySet()
}

// verifyHTTP verifies r's bearer against the keys the store holds now.
func (a *Authd) verifyHTTP(r *http.Request) (auth.Subject, error) {
	ks, err := a.LocalKeySet()
	if err != nil {
		slog.Error("read signing keys to verify a bearer", "err", err)
		return auth.Subject{}, err
	}
	return auth.VerifyHTTP(r, ks)
}

// mux builds authd's COMPLETE served surface, /openapi.json included: one
// mounted outside it forces every test to re-supply the resource list by hand
// (BUGS F40). cfg nil leaves /auth/* unmounted.
func (s *server) mux(cfg *core.Config) *http.ServeMux {
	m := http.NewServeMux()
	// /v1/keys is public and mounts before any auth; backends fetch it to
	// verify offline.
	m.HandleFunc("GET /v1/keys", s.handleKeys)
	m.HandleFunc("POST /v1/service-token", s.handleServiceToken)
	m.HandleFunc("POST /v1/refresh", s.handleRefresh)
	m.HandleFunc("GET /v1/identities/{sub}", s.handleIdentity)
	m.HandleFunc("GET /health", s.handleHealth)
	s.mountAudit(m)
	s.mountSigningKeys(m)
	s.mountSessions(m)
	s.mountSettings(m)
	// The operator dashboard (dashd/README.md).
	m.HandleFunc("GET /dash/authd/", s.handleDash)
	m.HandleFunc("POST /dash/authd/revoke", s.handleDashRevoke)
	// OAuth /auth/* (authd/README.md), mounted only when provider config is present.
	if cfg != nil {
		s.secureCookies = strings.HasPrefix(auth.AuthBaseURL(cfg), "https://")
		s.registerOAuth(m, cfg)
	}
	m.HandleFunc("GET /openapi.json", resreg.OpenAPIHandler("authd", m))
	if obs.MetricsEnabled() {
		m.Handle("GET /metrics", obs.MetricsHandler())
	}
	return m
}

func (s *server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	// Health is whether the STORE answers; a reachable pool is not the same
	// claim.
	if err := s.a.st.Reachable(); err != nil {
		http.Error(w, "store unreachable", http.StatusServiceUnavailable)
		return
	}
	_, _ = w.Write([]byte("ok"))
}

func (s *server) handleKeys(w http.ResponseWriter, _ *http.Request) {
	_, serving, err := s.a.readKeys()
	if err != nil {
		slog.Error("read signing keys for the JWKS", "err", err)
		http.Error(w, "store unreachable", http.StatusServiceUnavailable)
		return
	}
	keys := make([]*auth.SigningKey, 0, len(serving))
	for _, kr := range serving {
		keys = append(keys, kr.Key)
	}
	body, err := auth.PublicJWKS(keys...)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write(body)
}

// handleServiceToken exchanges a daemon's bootstrap secret for a short service
// JWT whose scope is the principal's declared grants; a leaked secret buys
// only that daemon's scoped token. The secret rides the Authorization header,
// kept out of body-logging, and is matched in constant time.
func (s *server) handleServiceToken(w http.ResponseWriter, r *http.Request) {
	secret := bearer(r)
	var req struct {
		Daemon string `json:"daemon"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Daemon == "" || secret == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	principal, ok := s.matchServiceSecret(req.Daemon, secret)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "bad_service_key", "unknown daemon or hash mismatch")
		return
	}
	token, err := s.a.MintForSubject(principal, "service", nil, serviceGrants[principal], "")
	if err != nil {
		slog.Error("mint service token", "principal", principal, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{
		"token":      token,
		"token_type": "Bearer",
		"scope":      serviceGrants[principal],
	})
}

// matchServiceSecret resolves (daemon, presented secret) to a service principal
// in constant time.
func (s *server) matchServiceSecret(daemon, secret string) (string, bool) {
	want := "service:" + daemon
	presented := sha256.Sum256([]byte(secret))
	matched := false
	principal := ""
	// Walk every configured secret so timing does not reveal which daemon
	// names are known.
	for key, prin := range s.serviceSecrets {
		stored := sha256.Sum256([]byte(key))
		hashEq := subtle.ConstantTimeCompare(presented[:], stored[:]) == 1
		nameEq := subtle.ConstantTimeCompare([]byte(prin), []byte(want)) == 1
		if hashEq && nameEq {
			matched = true
			principal = prin
		}
	}
	return principal, matched
}

var errGrantsUnavailable = errors.New("grants backend unavailable")

// bareSub strips the "user:"/"service:" prefix for the grants lookup (authd/README.md
// "sub prefix rule" — bare sub everywhere except the JWT sub claim).
func bareSub(sub string) string {
	if _, after, ok := strings.Cut(sub, ":"); ok {
		return after
	}
	return sub
}

// bearer extracts the token from an Authorization: Bearer header ("" if absent).
func bearer(r *http.Request) string {
	hdr := r.Header.Get("Authorization")
	if !strings.HasPrefix(hdr, "Bearer ") {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(hdr, "Bearer "))
}

// writeErr emits the authd/README.md JSON error shape with the matching HTTP status.
func writeErr(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code, "message": msg})
}

// handleRefresh rotates the refresh_token cookie, returning a new access JWT
// and the successor in Set-Cookie (HttpOnly, never in the body)
// (authd/README.md § POST /v1/refresh). Reuse of a spent token revokes the
// family and returns 401.
func (s *server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie("refresh_token")
	if err != nil || c.Value == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	raw := c.Value
	access, newRefresh, err := s.a.Refresh(r.Context(), raw)
	obs.RecordTokenRefresh(refreshOutcome(err))
	if err != nil {
		if err == errReuse {
			slog.Warn("refresh token reuse — family revoked")
		}
		if errors.Is(err, errGrantsUnavailable) {
			writeErr(w, http.StatusServiceUnavailable, "grants_unavailable", "grants backend unavailable")
			return
		}
		writeErr(w, http.StatusUnauthorized, "invalid_refresh", "missing, expired, or reused refresh token")
		return
	}
	exp := time.Now().Add(s.a.accessTTL).UTC().Format(time.RFC3339)
	http.SetCookie(w, &http.Cookie{
		Name: "refresh_token", Value: newRefresh, Path: "/",
		Expires: time.Now().Add(s.a.refreshTTL), HttpOnly: true,
		Secure: s.secureCookies, SameSite: http.SameSiteLaxMode,
	})
	writeJSON(w, map[string]any{"token": access, "expires_at": exp})
}

// refreshOutcome maps a Refresh error to a bounded metric outcome label
// (obs/README.md arizuko_token_refreshes_total).
func refreshOutcome(err error) string {
	switch {
	case err == nil:
		return "success"
	case err == errReuse:
		return "revoked"
	case errors.Is(err, auth.ErrExpiredToken):
		return "expired"
	default:
		return "invalid"
	}
}

// handleIdentity resolves a sub to its canonical user and every sub that user
// has linked. An unclaimed sub returns {"identity":null,"subs":[]} with 200,
// not 404, so the tool renders that shape.
func (s *server) handleIdentity(w http.ResponseWriter, r *http.Request) {
	caller, err := s.a.verifyHTTP(r)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "unauthorized", "valid bearer required")
		return
	}
	if !auth.HasScope(caller.Scope, "identity", "read") {
		writeErr(w, http.StatusForbidden, "forbidden", "missing scope identity:read")
		return
	}
	sub := r.PathValue("sub")
	if sub == "" {
		writeErr(w, http.StatusBadRequest, "bad_request", "sub required")
		return
	}
	userID, name, createdAt, subs, ok := s.a.st.OAuthIdentityForSub(sub)
	if !ok {
		writeJSON(w, map[string]any{"identity": nil, "subs": []string{}})
		return
	}
	writeJSON(w, map[string]any{
		"identity": map[string]any{
			"id":         userID,
			"name":       name,
			"created_at": createdAt,
		},
		"subs": subs,
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
