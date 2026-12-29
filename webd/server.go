package main

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/obs"
	"github.com/kronael/arizuko/resreg"
	_ "github.com/kronael/arizuko/resreg/resources"
	"github.com/kronael/arizuko/store"
)

const (
	maxJSONBody = 1 << 20  // 1 MiB — generous for MCP/channel callbacks
	maxFormBody = 64 << 10 // 64 KiB — route-token form posts
	maxTopicLen = 128      // prevents hub map growth from attacker-chosen keys
)

type server struct {
	cfg         config
	stRoutd     *store.Store // routd.db: groups, messages, turn_results, route_tokens, audit_log
	hub         *hub
	rc          *chanlib.RouterClient
	proxyd      *proxydClient
	ks          *auth.KeySet // ES256 JWKs; nil → HMAC-only (local dev)
	requireUser func(http.HandlerFunc) http.HandlerFunc
	limiter     *rateLimiter
	anonDOS     *anonShield // anon DoS shield for /chat/ + /hook/, client-IP keyed
	uploads     *uploads
	keepalive   time.Duration // between SSE pings, and between access rechecks
}

const (
	hookRequestsPerMinute      = 60
	webRequestsPerMinute       = 20
	anonymousRequestsPerMinute = 120
)

func newServer(cfg config, stRoutd *store.Store, h *hub, rc *chanlib.RouterClient, ks *auth.KeySet, svc *auth.TokenSource) *server {
	s := &server{
		cfg: cfg, stRoutd: stRoutd, hub: h, rc: rc,
		proxyd:    newProxydClient(cfg.proxydURL, svc),
		ks:        ks,
		limiter:   newRateLimiter(hookRequestsPerMinute, webRequestsPerMinute),
		anonDOS:   newAnonShield(anonymousRequestsPerMinute, time.Minute),
		uploads:   newUploads(),
		keepalive: sseKeepalive,
	}
	s.requireUser = s.requireIdentified
	return s
}

// requireIdentified gates a handler on a trustworthy proxyd-stamped identity. proxyd
// proves the channel with its own service:proxyd ES256 bearer and stamps the verified
// user into X-User-*, so identity is the STAMPED header authenticated by the bearer —
// NOT the bearer's own sub. auth.RequireSignedOrBearer cannot be used here: it treats
// the bearer AS the identity and would clobber X-User-Sub with service:proxyd.
func (s *server) requireIdentified(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.identified(r) {
			slog.Warn("webd: identity verify failed",
				"path", obs.LogPath(r.URL.Path), "attempted_sub", r.Header.Get("X-User-Sub"))
			if isAPI(r) {
				apiErr(w, http.StatusUnauthorized, "unauthorized", "You are signed out. Sign in again.")
				return
			}
			http.Redirect(w, r, "/auth/login", http.StatusSeeOther)
			return
		}
		next(w, r)
	}
}

func (s *server) handler() http.Handler {
	mux := http.NewServeMux()

	// /assets/* — static files baked into the webd binary: the chat page's
	// script and style, and the browser SDK. CORS permissive.
	mux.HandleFunc("GET /assets/{path...}", s.handleAssets)
	mux.HandleFunc("OPTIONS /assets/{path...}", s.handleAssets)

	mux.HandleFunc("POST /send", chanlib.Auth(s.handleSend))
	mux.HandleFunc("POST /edit", chanlib.Auth(s.handleEdit))
	mux.HandleFunc("GET /files/{id}", chanlib.AuthWith(s.ks, s.handleFile))
	mux.HandleFunc("POST /delete", chanlib.Auth(s.handleDelete))
	mux.HandleFunc("POST /v1/round_done", chanlib.Auth(s.handleRoundDone))
	mux.HandleFunc("GET /health", s.handleHealth)
	// webd hosts the chat widget + MCP forwarder; routes resource is
	// forwarded to proxyd, no owned cold-tier resources. Doc lists the
	// public surface only.
	mux.HandleFunc("GET /openapi.json", resreg.OpenAPIHandler("webd", mux))

	// Route tokens (webd/README.md). Two URL prefixes share one set of handlers; kind
	// metadata is for the agent, not a URL gate. Both prefixes get permissive CORS
	// — the route token IS the public credential — and CORS wraps the anon DoS
	// shield so a 429 still carries the headers the widget needs to read it.
	tokenSurface := func(pattern string, h http.HandlerFunc) {
		mux.Handle(pattern, chatCORS(s.shieldAnon(h)))
	}
	// /chat/<token>/ — human chat widget + SSE.
	tokenSurface("GET /chat/{token}/{$}", s.handleChatTokenRoot)
	tokenSurface("GET /chat/{token}/config", s.handleChatTokenConfig)
	tokenSurface("POST /chat/{token}", s.handleChatTokenPost)
	tokenSurface("POST /chat/{token}/", s.handleChatTokenPost)
	tokenSurface("POST /chat/{token}/mcp", s.handleChatTokenMCP)
	tokenSurface("GET /chat/{token}/topics", s.handleChatTokenTopics)
	tokenSurface("GET /chat/{token}/{topic}/messages", s.handleChatTokenHistory)
	tokenSurface("GET /chat/stream", s.handleRouteTokenStream)
	tokenSurface("GET /chat/{token}/{id}", s.handleTurnSnapshot)
	tokenSurface("GET /chat/{token}/{id}/status", s.handleTurnStatus)
	tokenSurface("GET /chat/{token}/{id}/sse", s.handleTurnSSE)
	// /hook/<token> — fire-and-forget webhook ingest.
	tokenSurface("POST /hook/{token}", s.handleHookTokenPost)
	// Preflight covers both prefixes.
	tokenSurface("OPTIONS /chat/", func(http.ResponseWriter, *http.Request) {})
	tokenSurface("OPTIONS /hook/", func(http.ResponseWriter, *http.Request) {})
	// /slink/<token>/... redirects to /chat/<token>/... . It goes through
	// tokenSurface for the same reason the target does: a browser SDK reaches it
	// cross-origin, and a redirect a client cannot read is a redirect it cannot
	// follow (BUGS L117).
	tokenSurface("GET /slink/{token}/{rest...}", s.handleSlinkRedirect)
	tokenSurface("POST /slink/{token}/{rest...}", s.handleSlinkRedirect)
	tokenSurface("GET /slink/{token}", s.handleSlinkRedirect)
	tokenSurface("POST /slink/{token}", s.handleSlinkRedirect)
	tokenSurface("OPTIONS /slink/", func(http.ResponseWriter, *http.Request) {})

	// MCP: single per-instance, user-grant-gated
	// The operator dashboard (dashd/README.md): webd's own /dash/ namespace, gated by
	// the proxyd-stamped operator identity rather than the session gate.
	mux.HandleFunc("GET /dash/webd/", s.handleDash)
	mux.HandleFunc("POST /mcp", s.requireUser(s.handleMCP))
	mux.HandleFunc("GET /mcp", s.requireUser(s.handleMCP))
	mux.HandleFunc("DELETE /mcp", s.requireUser(s.handleMCP))

	// The chat page, and the stream `arizuko talk` and the page both read.
	mux.HandleFunc("GET /me/{$}", s.requireUser(s.handleChatPage))
	mux.HandleFunc("GET /me/chats/{folder...}", s.requireUser(s.handleMeSSE))

	// Identity pairing (SECURITY.md). GET is side-effect-free; the POST writes the
	// membership edge. Both require a signed-in human — proxyd's `user` gate
	// bounces an anonymous visitor through OAuth and back here.
	mux.HandleFunc("GET /pair/{token}", s.requireUser(s.handlePairGet))
	mux.HandleFunc("POST /pair/{token}", s.requireUser(s.handlePairPost))

	mux.HandleFunc("GET /api/groups", s.requireUser(s.handleAPIGroups))
	mux.HandleFunc("GET /api/groups/{rest...}", s.requireUser(s.routeAPIGroups))
	mux.HandleFunc("POST /api/groups/{rest...}", s.requireUser(s.routeAPIGroups))

	if obs.MetricsEnabled() {
		mux.Handle("GET /metrics", obs.MetricsHandler())
	}
	return obs.PublicHTTPMiddleware("webd")(chanlib.LogMiddleware(mux))
}

// validTopic is the one allowlist of conversation names for every door: short,
// no control characters, no "/" (the stream path ends with the topic) and no
// dot segment (a URL normalizes it away).
func validTopic(topic string) bool {
	if len(topic) > maxTopicLen || topic == "." || topic == ".." {
		return false
	}
	return !strings.ContainsFunc(topic, func(r rune) bool { return r == '/' || unicode.IsControl(r) })
}

func userGroups(r *http.Request) []string {
	var out []string
	if hdr := r.Header.Get("X-User-Groups"); hdr != "" {
		_ = json.Unmarshal([]byte(hdr), &out)
	}
	return out
}

// mayFolder reports whether the signed-in person may interact with folder,
// decided by auth.Authorize on that folder (deny rows included).
func (s *server) mayFolder(r *http.Request, folder string) bool {
	return folder != "" && auth.Authorize(s.stRoutd,
		auth.Caller{Principal: auth.BareSub(userSub(r))}, "interact", folder, nil)
}

// folderFilter reads the signed-in person's policy once and answers per folder
// with the same verdict as mayFolder. An unreadable policy admits nothing.
func (s *server) folderFilter(r *http.Request) func(folder string) bool {
	p, _, err := auth.ReadPolicy(s.stRoutd, auth.Caller{Principal: auth.BareSub(userSub(r))})
	if err != nil {
		slog.Error("webd: policy read failed; denying", "err", err)
		return func(string) bool { return false }
	}
	return func(folder string) bool { return folder != "" && p.Allows("interact", folder, nil) }
}

// isAPI reports whether the caller is the chat page's script, which reads
// JSON errors, not a browser that follows a redirect.
func isAPI(r *http.Request) bool { return strings.HasPrefix(r.URL.Path, "/api/") }

func (s *server) requireFolder(next http.HandlerFunc) http.HandlerFunc {
	return s.requireUser(func(w http.ResponseWriter, r *http.Request) {
		folder := folderParam(r)
		if !s.mayFolder(r, folder) {
			slog.Warn("folder access denied",
				"sub", userSub(r), "folder", folder, "path", obs.LogPath(r.URL.Path))
			if isAPI(r) {
				apiErr(w, http.StatusForbidden, "forbidden", "You do not have access to "+folder+".")
				return
			}
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		next(w, r)
	})
}

// splitFolderSuffix splits "atlas/content/topics" → ("atlas/content", "topics").
// Bare "/topics" is rejected — prevents folder="" from bypassing ACL.
func splitFolderSuffix(rest string) (string, string) {
	for _, suffix := range []string{"/topics", "/messages"} {
		if !strings.HasSuffix(rest, suffix) {
			continue
		}
		folder := rest[:len(rest)-len(suffix)]
		if folder == "" {
			continue
		}
		return folder, suffix[1:]
	}
	return rest, ""
}

func (s *server) routeAPIGroups(w http.ResponseWriter, r *http.Request) {
	rest := r.PathValue("rest")
	folder, suffix := splitFolderSuffix(rest)
	r.SetPathValue("folder", folder)
	switch {
	case suffix == "topics":
		s.requireFolder(s.handleAPITopics)(w, r)
	case suffix == "messages" && r.Method == http.MethodPost:
		s.requireFolder(s.handleAPIMessagesPost)(w, r)
	case suffix == "messages":
		s.requireFolder(s.handleAPIMessages)(w, r)
	default:
		http.NotFound(w, r)
	}
}

func userSub(r *http.Request) string  { return r.Header.Get("X-User-Sub") }
func userName(r *http.Request) string { return r.Header.Get("X-User-Name") }

// identified reports whether the stamped X-User-Sub on r is trustworthy. proxyd is
// the sole ingress: it strips client identity headers, authenticates the user,
// re-stamps X-User-* and proves the channel with its own service:proxyd bearer. The
// stamp is trusted ONLY on that transit proof, which pins sub==service:proxyd so a
// caller reaching webd directly with a different valid token cannot forge X-User-*.
func (s *server) identified(r *http.Request) bool {
	if r.Header.Get("X-User-Sub") == "" {
		return false
	}
	if s.ks == nil {
		return true // local dev
	}
	return auth.ProxydTransit(r, s.ks)
}

// transited reports whether the request came through proxyd's front door, regardless
// of who (if anyone) it belongs to. proxyd attaches its service:proxyd bearer to every
// request on an `optional` route, so this is true for anonymous visitors too.
//
// It replaces chatTransit, which asked the same question by a longer route: "did
// proxyd resolve a route token to this same folder?". proxyd no longer resolves route
// tokens — webd does, in lookupRouteToken — so the proof underneath is the whole
// answer (webd/README.md).
func (s *server) transited(r *http.Request) bool {
	if s.ks == nil {
		return true // local dev
	}
	return auth.ProxydTransit(r, s.ks)
}

func folderParam(r *http.Request) string {
	return strings.TrimPrefix(r.PathValue("folder"), "/")
}

// handleSlinkRedirect 301s legacy /slink/<token>/... → /chat/<token>/...
// One-pass back-compat for already-pasted slink URLs (webd/README.md cutover).
func (s *server) handleSlinkRedirect(w http.ResponseWriter, r *http.Request) {
	tail := strings.TrimPrefix(r.URL.Path, "/slink/")
	target := "/chat/" + tail
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	// 308, not 301: RFC 9110 lets a client re-issue a 301 POST as GET, and the
	// Fetch spec requires it, so a 301 silently turned every SDK send into a
	// GET that never reached the handler (BUGS L117).
	http.Redirect(w, r, target, http.StatusPermanentRedirect)
}

func (s *server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	chanlib.WriteJSON(w, map[string]any{
		"status": "ok", "name": "web", "jid_prefixes": []string{"web:"},
	})
}

func messageRole(m core.Message) string {
	if m.BotMsg {
		return "assistant"
	}
	return "user"
}
