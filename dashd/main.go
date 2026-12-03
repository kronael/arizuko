package main

import (
	"context"
	_ "embed"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/auth/surrogate"
	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/dashd/dashstore"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/objstore/dynstore"
	"github.com/kronael/arizuko/obs"
	"github.com/kronael/arizuko/resreg"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/theme"
)

//go:embed htmx.min.js
var htmxJS []byte

var esc = template.HTMLEscapeString

var brandName = "arizuko"

var accentOverride = ""

func shortTS(ts string) string {
	for i, r := range ts {
		if r == 'T' || r == ' ' {
			rest := ts[i+1:]
			if len(rest) >= 5 {
				return rest[:5]
			}
		}
	}
	if len(ts) > 16 {
		return ts[:16]
	}
	return ts
}

func relativeTS(ts string) string {
	t, ok := parseTS(ts)
	if !ok {
		return shortTS(ts)
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

func abbrTS(ts string) string {
	return `<abbr title="` + esc(ts) + `">` + esc(relativeTS(ts)) + `</abbr>`
}

func remainingTS(ts string) string {
	t, ok := parseTS(ts)
	if !ok {
		return shortTS(ts)
	}
	d := time.Until(t)
	switch {
	case d <= 0:
		return "expired"
	case d < time.Minute:
		return "under a minute"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

func folderPath(folder string) string {
	return url.PathEscape(folder)
}

func main() {
	defer obs.Setup("dashd", os.Getenv("ARIZUKO_INSTANCE"))()
	defer obs.SetupTraces("dashd", os.Getenv("ARIZUKO_INSTANCE"))()

	dataDir := os.Getenv("DATA_DIR")
	groupsDir := filepath.Join(dataDir, "groups")

	port := os.Getenv("DASH_PORT")
	if port == "" {
		port = ":8080"
	}
	if !strings.HasPrefix(port, ":") {
		port = ":" + port
	}

	if v := os.Getenv("ASSISTANT_NAME"); v != "" {
		brandName = v
		navLinks[0].Label = v
	}
	if v := os.Getenv("DASH_ACCENT_COLOR"); v != "" {
		accentOverride = v
	}

	routdOwn, err := store.OpenOwner(store.OwnerRoutd)
	if err != nil {
		slog.Error("open routd's store", "err", err)
		os.Exit(1)
	}
	// The process is exiting.
	defer routdOwn.Close() //nolint:errcheck

	slog.Info("dashd started", "store", dynstore.URL(), "port", port)

	appDir := os.Getenv("APP_SRC_DIR")
	if appDir == "" {
		appDir = os.Getenv("HOST_APP_DIR")
	}

	var ks *auth.KeySet

	var svcSrc func(context.Context) (string, error)
	if authdURL := strings.TrimRight(os.Getenv("AUTHD_URL"), "/"); authdURL != "" {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var kerr error
		if ks, kerr = auth.FetchKeys(ctx, authdURL); kerr != nil {
			slog.Error("fetch authd keys", "err", kerr)
			os.Exit(1)
		}
		if svcKey := os.Getenv("AUTHD_SERVICE_KEY"); svcKey != "" {
			name := core.EnvOr("AUTHD_SERVICE_NAME", "dashd")
			ts, terr := auth.ServiceToken(authdURL, name, svcKey)
			if terr != nil {
				slog.Error("build dashd service token", "err", terr)
				os.Exit(1)
			}
			svcSrc = ts.Token
		}
	}
	if ks == nil {
		slog.Warn("AUTHD_URL unset in dashd — identity verification disabled, dashd open (local dev)")
	}

	audit.Init(routdOwn.Obj(), os.Getenv("ARIZUKO_INSTANCE"))
	audit.Emit(context.Background(), audit.Event{
		Category: audit.CategorySystem,
		Action:   "daemon.start",
		Actor:    "system",
		Surface:  audit.SurfaceREST,
		Resource: "daemons/dashd",
		Outcome:  audit.OutcomeOK,
		ParamsSummary: map[string]any{
			"port": port,
		},
	})

	var onbodHandle objstore.Store
	if onbodOwn := openSiblingOwner(store.OwnerOnbod); onbodOwn != nil {
		// The process is exiting.
		defer onbodOwn.Close() //nolint:errcheck
		onbodHandle = onbodOwn.Obj()
	}

	secretKeyring := core.SecretKeyring(os.Getenv("SECRETS_KEY"))
	if len(secretKeyring) == 0 {
		slog.Warn("SECRETS_KEY unset in dashd; /dash/me/env and /dash/me/secrets writes will fail until the operator sets it")
	}

	surrogateEng, serr := surrogate.NewEngine(dataDir)
	if serr != nil {
		slog.Error("build surrogate engine", "err", serr)
		os.Exit(1)
	}
	for _, name := range surrogateEng.Names() {
		slog.Info("surrogate provider", "name", name, "connectable", surrogateEng.HasCreds(name))
	}
	connBaseURL := strings.TrimRight(os.Getenv("AUTH_BASE_URL"), "/")
	if connBaseURL == "" {
		connBaseURL = strings.TrimRight(os.Getenv("WEB_HOST"), "/")
	}

	mux := http.NewServeMux()
	d := &dash{routd: routdOwn.Obj(), onbod: onbodHandle, groupsDir: groupsDir, appDir: appDir, ks: ks, svc: svcSrc, runedURL: backendURL("RUNED_URL", "runed"), proxydURL: backendURL("PROXYD_URL", "proxyd"), routdURL: backendURL("ROUTER_URL", "routd"), authdURL: backendURL("AUTHD_URL", "authd"), onbodURL: backendURL("ONBOD_URL", "onbod"), secretKeyring: secretKeyring, surrogate: surrogateEng, stateSecret: []byte(os.Getenv("AUTH_SECRET")), connBaseURL: connBaseURL}
	d.registerRoutes(mux)
	if obs.MetricsEnabled() {
		mux.Handle("GET /metrics", obs.MetricsHandler())
	}

	srv := &http.Server{Addr: port, Handler: obs.HTTPMiddleware("dashd")(chanlib.LogMiddleware(mux))}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-stop
		slog.Info("dashd stopped")
		_ = srv.Close()
	}()

	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		slog.Error("listen", "err", err)
		os.Exit(1)
	}
}

func backendURL(envKey, service string) string {
	return strings.TrimRight(core.EnvOr(envKey, "http://"+service+":8080"), "/")
}

type dash struct {
	routd objstore.Store

	onbod     objstore.Store
	groupsDir string
	appDir    string
	ks        *auth.KeySet
	svc       func(context.Context) (string, error)
	runedURL  string

	proxydURL string

	routdURL string

	authdURL string

	onbodURL string

	secretKeyring [][]byte

	surrogate   *surrogate.Engine
	stateSecret []byte
	connBaseURL string
}

func (d *dash) routdStore() *store.Store {
	return store.NewOver(d.routd)
}

func (d *dash) onbodStore() *store.Store {
	if d.onbod == nil {
		return nil
	}
	return store.NewOver(d.onbod)
}

func (d *dash) ds() *dashstore.Store { return dashstore.New(d.routd) }

func openSiblingOwner(owner string) *store.Store {
	s, err := store.OpenOwner(owner)
	if err != nil {
		slog.Info("owner store unavailable; its dashd view will banner",
			"owner", owner, "err", err)
		return nil
	}
	return s
}

func (d *dash) secretStore() *store.Store {
	s := d.routdStore()
	if len(d.secretKeyring) > 0 {
		s.SetSecretKeys(d.secretKeyring...)
	}
	return s
}

type operatorCtxKey struct{}
type policyCtxKey struct{}

func operatorFromCtx(ctx context.Context) (bool, bool) {
	v, ok := ctx.Value(operatorCtxKey{}).(bool)
	return v, ok
}

func (d *dash) guard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(obs.ExtractRequest(r))
		if d.ks != nil && !auth.ProxydTransit(r, d.ks) {
			slog.Warn("dashd: identity proof failed",
				"path", r.URL.Path,
				"attempted_sub", r.Header.Get("X-User-Sub"),
				"remote", r.Header.Get("X-Forwarded-For"))
			http.Redirect(w, r, "/auth/login", http.StatusSeeOther)
			return
		}
		p, operator := d.callerScope(r)
		ctx := context.WithValue(r.Context(), policyCtxKey{}, p)
		next(w, r.WithContext(context.WithValue(ctx, operatorCtxKey{}, operator)))
	}
}

func (d *dash) registerRoutes(mux *http.ServeMux) {

	mux.HandleFunc("GET /health", d.handleHealth)
	mux.HandleFunc("GET /openapi.json", resreg.OpenAPIHandler("dashd", mux))
	mux.HandleFunc("GET /dash/assets/htmx.min.js", handleHtmxAsset)

	g := d.guard
	mux.HandleFunc("GET /dash/", g(d.handlePortal))
	mux.HandleFunc("GET /dash/services/", g(d.handleServices))
	mux.HandleFunc("GET /dash/packages/", g(d.handlePackages))
	mux.HandleFunc("GET /dash/audit/", g(d.handleAudit))
	mux.HandleFunc("GET /dash/approvals/", g(d.handleApprovals))
	mux.HandleFunc("POST /dash/approvals/{id}/resolve", g(d.handleApprovalResolve))
	mux.HandleFunc("GET /dash/usage/", g(d.handleUsage))
	mux.HandleFunc("GET /dash/engagement/", g(d.handleEngagement))
	mux.HandleFunc("GET /dash/turn-control/", g(d.handleTurnControl))
	mux.HandleFunc("POST /dash/turn-control/retry", g(d.handleTurnControlRetry))
	mux.HandleFunc("POST /dash/engagement/disengage", g(d.handleEngagementDisengage))

	mux.HandleFunc("GET /dash/status/", g(d.handleStatus))
	mux.HandleFunc("GET /dash/tasks/", g(d.handleTasks))
	mux.HandleFunc("GET /dash/activity/", g(d.handleActivity))
	mux.HandleFunc("GET /dash/groups/{folder...}", g(d.dispatchGroupsGet))
	mux.HandleFunc("GET /dash/memory/", g(d.handleMemory))
	mux.HandleFunc("GET /dash/profile/", g(d.handleProfile))
	mux.HandleFunc("PUT /dash/memory/", g(d.handleMemoryWrite))
	mux.HandleFunc("DELETE /dash/memory/", g(d.handleMemoryDelete))
	mux.HandleFunc("GET /dash/tasks/x/list", g(d.handleTasksPartial))
	mux.HandleFunc("GET /dash/activity/x/recent", g(d.handleActivityPartial))

	mux.HandleFunc("GET /dash/tasks/{id}", g(d.handleTaskDetail))
	mux.HandleFunc("POST /dash/tasks/", g(d.handleTaskCreate))
	mux.HandleFunc("POST /dash/tasks/{id}/{action}", g(d.handleTaskAction))

	mux.HandleFunc("GET /dash/me/secrets", g(d.handleMeSecrets))
	mux.HandleFunc("POST /dash/me/secrets", g(d.handleMeSecretCreate))
	mux.HandleFunc("PATCH /dash/me/secrets/{key}", g(d.handleMeSecretUpdate))
	mux.HandleFunc("DELETE /dash/me/secrets/{key}", g(d.handleMeSecretDelete))
	mux.HandleFunc("GET /dash/me/env", g(d.handleMeEnv))
	mux.HandleFunc("POST /dash/me/env", g(d.handleMeEnvCreate))
	mux.HandleFunc("PATCH /dash/me/env/{key}", g(d.handleMeEnvUpdate))
	mux.HandleFunc("DELETE /dash/me/env/{key}", g(d.handleMeEnvDelete))

	mux.HandleFunc("GET /dash/me/connections", g(d.handleMeConnections))
	mux.HandleFunc("POST /dash/me/connections/{provider}/start", g(d.handleMeConnectionStart))
	mux.HandleFunc("GET /dash/me/connections/{provider}/callback", g(d.handleMeConnectionCallback))
	mux.HandleFunc("DELETE /dash/me/connections/{provider}", g(d.handleMeConnectionDelete))

	mux.HandleFunc("GET /dash/channels/whatsapp/pair", g(d.handleWhatsappPair))
	mux.HandleFunc("GET /dash/channels/whatsapp/pair/status", g(d.handleWhatsappPairStatus))
	mux.HandleFunc("POST /dash/channels/whatsapp/pair/start", g(d.handleWhatsappPairStart))

	mux.HandleFunc("GET /dash/routes/", g(d.handleRoutes))
	mux.HandleFunc("POST /dash/routes/", g(d.handleRouteCreate))
	mux.HandleFunc("PATCH /dash/routes/{id}", g(d.handleRouteUpdate))
	mux.HandleFunc("DELETE /dash/routes/{id}", g(d.handleRouteDelete))
	mux.HandleFunc("POST /dash/routes/{id}/delete", g(d.handleRouteDelete))
	mux.HandleFunc("GET /dash/github_sources/", g(d.handleGitHubSources))
	mux.HandleFunc("POST /dash/github_sources/", g(d.handleGitHubSourceCreate))
	mux.HandleFunc("POST /dash/github_sources/delete", g(d.handleGitHubSourceDelete))

	mux.HandleFunc("GET /dash/groups/new", g(d.handleGroupNewForm))
	mux.HandleFunc("POST /dash/groups/new", g(d.handleGroupCreate))
	mux.HandleFunc("POST /dash/groups/{folder...}", g(d.dispatchGroupsPost))
	mux.HandleFunc("DELETE /dash/groups/{folder...}", g(d.handleGroupDelete))
	mux.HandleFunc("GET /dash/groups/{folder}/tools", g(d.handleGroupTools))
	mux.HandleFunc("GET /dash/groups/{folder}/grants", g(d.handleGroupGrants))
	mux.HandleFunc("POST /dash/groups/{folder}/grants", g(d.handleGroupGrantAdd))
	mux.HandleFunc("POST /dash/groups/{folder}/grants/revoke", g(d.handleGroupGrantRevoke))

	mux.HandleFunc("GET /dash/tokens/{folder}/", g(d.handleTokensFolder))
	mux.HandleFunc("POST /dash/tokens/{folder}/{jid}/revoke", g(d.handleTokensRevoke))

	mux.HandleFunc("GET /dash/invites/", g(d.handleInvites))
	mux.HandleFunc("POST /dash/invites/", g(d.handleInviteCreate))
	mux.HandleFunc("POST /dash/invites/{ref}/revoke", g(d.handleInviteRevoke))
}

func (d *dash) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprintln(w, `{"ok":true}`)
}

func handleHtmxAsset(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/javascript")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(htmxJS)
}

var navLinks = []struct {
	Href, Label, Icon string
	operator          bool
}{
	{"/dash/", "arizuko", `<path d="M3 11l9-7 9 7"/><path d="M5 10v10h14V10"/>`, false},
	{"/dash/status/", "status", `<path d="M3 12h4l3-8 4 16 3-8h4"/>`, false},
	{"/dash/tasks/", "tasks", `<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>`, false},
	{"/dash/activity/", "activity", `<path d="M4 5h16v11H9l-5 4z"/>`, false},
	{"/dash/groups/", "groups", `<circle cx="9" cy="8" r="3.5"/><path d="M3 20c0-3.5 2.7-6 6-6s6 2.5 6 6"/><path d="M16 4.5a3.5 3.5 0 0 1 0 7"/><path d="M18 14c2 .7 3 2.8 3 6"/>`, false},
	{"/dash/routes/", "routes", `<path d="M4 7h5l6 10h5"/><path d="M4 17h5l2-3.3"/><path d="M15 7h5"/><path d="M17 4l3 3-3 3"/><path d="M17 14l3 3-3 3"/>`, false},
	{"/dash/github_sources/", "GitHub sources", `<path d="M8 6l-6 6 6 6"/><path d="M16 6l6 6-6 6"/>`, false},
	{"/dash/services/", "services", `<rect x="3" y="4" width="18" height="7" rx="1"/><rect x="3" y="13" width="18" height="7" rx="1"/><path d="M7 7.5h.01"/><path d="M7 16.5h.01"/>`, true},
	{"/dash/packages/", "packages", `<path d="M3 7l9-4 9 4v10l-9 4-9-4z"/><path d="M3 7l9 4 9-4"/><path d="M12 11v10"/>`, true},
	{"/dash/invites/", "invites", `<rect x="3" y="5" width="18" height="14" rx="1"/><path d="M3 7l9 6 9-6"/>`, true},
	{"/dash/approvals/", "approvals", `<circle cx="12" cy="12" r="9"/><path d="M8 12l3 3 5-6"/>`, false},
	{"/dash/audit/", "audit", `<path d="M6 3h9l4 4v14H6z"/><path d="M14 3v5h5"/><path d="M9 12h7"/><path d="M9 16h7"/>`, true},
	{"/dash/usage/", "usage", `<path d="M4 20V11"/><path d="M10 20V4"/><path d="M16 20v-7"/><path d="M3 20h18"/>`, true},
	{"/dash/engagement/", "engagement", `<path d="M10 14a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0-5.7-5.7l-1 1"/><path d="M14 10a4 4 0 0 0-5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1-1"/>`, true},
	{"/dash/turn-control/", "waiting turns", `<path d="M6 3h12"/><path d="M6 21h12"/><path d="M7 3v3l5 6 5-6V3"/><path d="M7 21v-3l5-6 5 6v3"/>`, true},
	{"/dash/memory/", "memory", `<path d="M4 4h6a2 2 0 0 1 2 2v14a2 2 0 0 0-2-2H4z"/><path d="M20 4h-6a2 2 0 0 0-2 2v14a2 2 0 0 1 2-2h6z"/>`, false},
}

const profileIcon = `<circle cx="12" cy="8" r="4"/><path d="M4 21c0-4 3.6-7 8-7s8 3 8 7"/>`

func railLink(b *strings.Builder, href, label, icon string, active bool) {
	current := ""
	if active {
		current = ` aria-current="page"`
	}
	fmt.Fprintf(b, `<a href=%q title="%s" aria-label="%s"%s><svg viewBox="0 0 24 24" aria-hidden="true">%s</svg></a>`,
		href, esc(label), esc(label), current, icon)
}

func dashNavFor(r *http.Request) string {
	urlPath := r.URL.Path
	operator, _ := operatorFromCtx(r.Context())
	name := r.Header.Get("X-User-Name")
	if name == "" {
		sub := r.Header.Get("X-User-Sub")
		if _, after, ok := strings.Cut(sub, ":"); ok {
			name = after
		} else {
			name = sub
		}
	}

	var b strings.Builder
	b.WriteString(`<nav class="rail" hx-boost="true" hx-target="#content" hx-swap="innerHTML" hx-indicator="#global-spinner">`)
	for _, l := range navLinks {
		if l.operator && !operator {
			continue
		}
		active := false
		if l.Href == "/dash/" {
			active = urlPath == "" || urlPath == "/dash/" || urlPath == "/dash"
		} else {
			active = strings.HasPrefix(urlPath, l.Href)
		}
		railLink(&b, l.Href, l.Label, l.Icon, active)
	}
	b.WriteString(`<span class="rail-gap"></span>`)
	if name != "" {
		label := name
		if operator {
			label += " (operator)"
		}
		railLink(&b, "/dash/profile/", label, profileIcon, strings.HasPrefix(urlPath, "/dash/profile/"))
	}
	b.WriteString(`<button class="theme-toggle" title="theme" aria-label="theme"></button></nav>`)
	b.WriteString(`<div id="global-spinner" class="htmx-indicator dim">loading…</div>`)
	return b.String()
}

const navActiveScript = `<script>document.addEventListener('htmx:afterSettle',function(){var p=location.pathname;document.querySelectorAll('nav a').forEach(function(a){var h=a.getAttribute('href');var active=h==='/dash/'?(p==='/dash/'||p==='/dash'):p.startsWith(h);active?a.setAttribute('aria-current','page'):a.removeAttribute('aria-current')})});</script>`

// dashCSS follows theme.CSS and restyles only dashd's shell: a fixed icon rail
// on the left, flat surfaces, a system font. Phone width turns the rail into a
// scrolling top row.
const dashCSS = `
:root { --rail: 52px; --muted: rgba(127,127,127,.14); }
body { font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, "Helvetica Neue", Arial, sans-serif; font-size: 14px; line-height: 1.5; }
code, pre, .mono, .id { font-family: "SF Mono", "JetBrains Mono", Consolas, "Liberation Mono", monospace; }
.page-wide { max-width: 1100px; margin: 0 0 0 var(--rail); padding: 1.75rem 2.5rem 3rem; }
h1 { font-size: 1.4em; margin-bottom: .5em; }
h2 { color: var(--fg); font-size: 1em; margin: 2em 0 .6em; }
.brand { color: var(--fg); }
input, select, textarea { border-radius: 4px; box-shadow: none; }
input:focus, select:focus, textarea:focus { box-shadow: none; border-color: var(--accent); }
textarea { padding: .5rem .7rem; border: 1px solid var(--border); background: var(--bg); color: var(--fg); font: inherit; }
button, .btn { border-radius: 4px; font-weight: 500; }
th { font-weight: 500; }
tbody tr:nth-child(even) td { background: transparent; }
tbody tr:hover td { background: var(--muted); }
.card, .section, .tile, .service-tile { box-shadow: none; border-radius: 4px; }
.tiles { gap: 0; border-top: 1px solid var(--border); }
.tile { border: 0; border-bottom: 1px solid var(--border); border-radius: 0; background: transparent; padding: .8em .2em; }
.tile:hover { border-color: var(--border); box-shadow: none; background: var(--muted); }
.banner-ok, .banner-warn, .banner-err { border-radius: 4px; border-width: 0 0 0 3px; }
.form-row { max-width: 640px; }
.form-row label { flex-direction: column; align-items: stretch; gap: .2em; }

nav.rail {
  position: fixed; top: 0; left: 0; bottom: 0; width: var(--rail);
  display: flex; flex-direction: column; align-items: center; gap: 2px;
  margin: 0; padding: .5rem 0; overflow-y: auto;
  background: var(--bg); border: 0; border-right: 1px solid var(--border);
}
nav.rail a, nav.rail .theme-toggle {
  display: flex; align-items: center; justify-content: center; flex: none;
  width: 36px; height: 36px; padding: 0; border-radius: 4px;
  color: var(--dim); background: transparent; font-size: 1em; font-weight: normal;
  border-left: 2px solid transparent;
}
nav.rail a:hover, nav.rail .theme-toggle:hover { color: var(--fg); background: var(--muted); text-decoration: none; transform: none; opacity: 1; }
nav.rail a[aria-current="page"] { color: var(--fg); background: var(--muted); border-left-color: var(--accent); }
nav.rail svg { width: 18px; height: 18px; fill: none; stroke: currentColor; stroke-width: 1.8; stroke-linecap: round; stroke-linejoin: round; }
nav.rail .rail-gap { flex: 1 0 .5rem; }
nav.rail .theme-toggle { position: static; border-top: 0; border-right: 0; border-bottom: 0; font-size: 0; cursor: pointer; }
nav.rail .theme-toggle::before {
  content: ""; width: 18px; height: 18px; background: currentColor;
  -webkit-mask: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='black' stroke-width='1.8'%3E%3Ccircle cx='12' cy='12' r='8.5'/%3E%3Cpath d='M12 3.5v17a8.5 8.5 0 0 0 0-17z' fill='black'/%3E%3C/svg%3E") center / contain no-repeat;
  mask: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='black' stroke-width='1.8'%3E%3Ccircle cx='12' cy='12' r='8.5'/%3E%3Cpath d='M12 3.5v17a8.5 8.5 0 0 0 0-17z' fill='black'/%3E%3C/svg%3E") center / contain no-repeat;
}
#global-spinner { position: fixed; top: 8px; right: 12px; }

@media (max-width: 640px) {
  nav.rail {
    position: sticky; bottom: auto; width: auto; height: 48px;
    flex-direction: row; padding: 0 .5rem; overflow-x: auto; overflow-y: hidden;
    border-right: 0; border-bottom: 1px solid var(--border); z-index: 1;
  }
  nav.rail a, nav.rail .theme-toggle { border-left: 0; border-bottom: 2px solid transparent; }
  nav.rail a[aria-current="page"] { border-bottom-color: var(--accent); }
  .page-wide { margin: 0; padding: 1.25rem 1rem 2rem; }
}
`

func dashHead(title string) string {
	css := theme.CSS + dashCSS

	if accentOverride != "" {
		css += `:root{--accent:` + accentOverride + `}`
	}
	return `<head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">` +
		`<title>` + esc(title) + ` — ` + esc(brandName) + `</title>` +
		`<script src="/dash/assets/htmx.min.js"></script>` +
		`<style>` + css + `</style>` + theme.ThemeScript + theme.ToggleScript + navActiveScript + `</head>`
}

var portalTmpl = template.Must(template.New("portal").Parse(`<h1 class="brand">{{.Brand}}</h1>
<p class="dim">{{.Subtitle}}</p>
{{if eq .GroupCount 0}}<div class="banner-warn">No groups configured. <a href="/dash/groups/new">Create your first group</a> to get started.</div>{{end}}
{{if gt .ErroredCount 0}}<div class="banner-warn"><a href="/dash/status/">{{.ErroredCount}} errored chat{{if gt .ErroredCount 1}}s{{end}}{{if gt .FailedTasks 0}} · {{.FailedTasks}} failed task{{if gt .FailedTasks 1}}s{{end}}{{end}}</a></div>{{end}}
{{if gt .HeldApprovals 0}}<div class="banner-warn"><a href="/dash/approvals/">{{.HeldApprovals}} tool call{{if gt .HeldApprovals 1}}s{{end}} held for your approval</a></div>{{end}}
<div class="tiles">
<a class="tile" href="/dash/status/"><h2>status<span class="dot {{.StatusDot}}"></span></h2><p>service health</p></a>
<a class="tile" href="/dash/tasks/"><h2>tasks<span class="dot {{.TasksDot}}"></span></h2><p>scheduled jobs</p></a>
<a class="tile" href="/dash/activity/"><h2>activity</h2><p>message flow</p></a>
<a class="tile" href="/me/chats"><h2>chat</h2><p>web chat sessions</p></a>
<a class="tile" href="/dash/packages/"><h2>packages</h2><p>installed packages</p></a>
<a class="tile" href="/dash/groups/"><h2>groups</h2><p>group hierarchy</p></a>
<a class="tile" href="/dash/routes/"><h2>routes</h2><p>message routing table</p></a>
<a class="tile" href="/dash/github_sources/"><h2>GitHub sources</h2><p>connect repositories and GitHub Apps</p></a>
<a class="tile" href="/dash/memory/"><h2>memory</h2><p>knowledge browser</p></a>
<a class="tile" href="/dash/profile/"><h2>profile</h2><p>account and API keys</p></a>
{{if .Operator}}<a class="tile" href="/dash/services/"><h2>services</h2><p>daemon health</p></a>{{end}}
{{if .Operator}}<a class="tile" href="/dash/invites/"><h2>invites</h2><p>onboarding invites</p></a>{{end}}
</div>`))

func (d *dash) handlePortal(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/dash/" {
		http.NotFound(w, r)
		return
	}
	allowed, operator := d.callerScope(r)

	groupCount := d.countVisibleGroups(allowed)
	erroredCount := d.countVisibleErroredChats(allowed)
	failedTasks := d.countVisibleFailedTasks(allowed)

	heldApprovals := d.countHeldApprovals(r)

	statusDot := "dot-ok"
	if erroredCount > 0 {
		statusDot = "dot-warn"
	}

	tasksDot := "dot-ok"
	if failedTasks >= 3 {
		tasksDot = "dot-err"
	} else if failedTasks > 0 {
		tasksDot = "dot-warn"
	}

	subtitle := "operator dashboard"
	if inst := os.Getenv("ARIZUKO_INSTANCE"); inst != "" {
		subtitle = inst + " operator dashboard"
	}

	pageShell(w, r, brandName)
	if err := portalTmpl.Execute(w, struct {
		Brand         string
		Subtitle      string
		Operator      bool
		StatusDot     string
		TasksDot      string
		GroupCount    int
		ErroredCount  int
		FailedTasks   int
		HeldApprovals int
	}{brandName, subtitle, operator, statusDot, tasksDot, groupCount, erroredCount, failedTasks, heldApprovals}); err != nil {
		slog.Warn("portal: template execute", "err", err)
	}
	pageClose(w, r)
}

type crumb struct{ Href, Label string }

func pageShell(w http.ResponseWriter, r *http.Request, title string) {
	if isHtmx(r) {
		return
	}
	_, _ = fmt.Fprintf(w, `<!DOCTYPE html><html>%s<body>%s<div class="page-wide"><div id="content">`,
		dashHead(title), dashNavFor(r))
}

func pageTopFor(w http.ResponseWriter, r *http.Request, title string, crumbs ...crumb) {
	pageShell(w, r, title)
	if len(crumbs) > 0 {
		var b strings.Builder
		b.WriteString(`<p class="crumbs">`)
		for i, c := range crumbs {
			if i > 0 {
				b.WriteString(` &rsaquo; `)
			}
			if c.Href != "" {
				fmt.Fprintf(&b, `<a href=%q>%s</a>`, c.Href, esc(c.Label))
			} else {
				b.WriteString(esc(c.Label))
			}
		}
		b.WriteString(`</p>`)
		_, _ = w.Write([]byte(b.String()))
	}
	_, _ = fmt.Fprintf(w, `<h1>%s</h1>`, esc(title))
}

func pageClose(w http.ResponseWriter, r *http.Request) {
	if isHtmx(r) {
		return
	}
	_, _ = fmt.Fprint(w, `</div></div></body></html>`)
}

func pageError(w http.ResponseWriter, r *http.Request, status int, msg, title string, crumbs ...crumb) {
	w.WriteHeader(status)
	pageTopFor(w, r, title, crumbs...)
	_, _ = fmt.Fprint(w, htmlBanner("err", msg))
	pageClose(w, r)
}

func (d *dash) handleStatus(w http.ResponseWriter, r *http.Request) {
	allowed, operator := d.callerScope(r)
	pageTopFor(w, r, "Status")

	groupCount := d.countVisibleGroups(allowed)
	erroredCount := d.countVisibleErroredChats(allowed)

	bannerClass := "ok"
	if erroredCount > 0 {
		bannerClass = "warn"
	}
	errLink := fmt.Sprintf(`%d groups`, groupCount)
	if erroredCount > 0 {
		errLink += fmt.Sprintf(` &middot; <a href="/dash/activity/">%d errored chat%s</a>`,
			erroredCount, pluralS(erroredCount))
	}
	_, _ = fmt.Fprint(w, `<p class="dim">Service health</p>`)
	_, _ = fmt.Fprint(w, htmlBannerRaw(bannerClass, errLink))
	if groupCount == 0 {
		_, _ = fmt.Fprint(w, htmlBannerRaw("warn", `No groups configured. <a href="/dash/groups/new">Create your first group.</a>`))
	}

	if operator {
		_, _ = fmt.Fprint(w, d.answeringSection(r.Context()))

		counts, err := d.sessionCountsViaRoutd(r.Context())
		if err != nil {

			slog.Warn("status: session counts via routd", "err", err)
			_, _ = fmt.Fprint(w, htmlBanner("err", "could not reach routd for session counts"))
		} else {
			var sessionRows [][]string
			var total int
			for _, c := range counts {
				sessionRows = append(sessionRows, []string{groupLink(c.Folder), fmt.Sprintf("%d", c.Count)})
				total += c.Count
			}
			if len(sessionRows) > 0 {
				_, _ = fmt.Fprintf(w, `<h2>Active sessions <span class="dim" style="font-weight:normal">%d total</span></h2>`, total)
				_, _ = fmt.Fprint(w, htmlTable([]string{"group", "sessions"}, sessionRows))
			}
		}
	}

	pageClose(w, r)
}

// SessionCount is one folder's live session tally, as routd's
// GET /v1/sessions/counts serves it.
type SessionCount struct {
	Folder string `json:"folder"`
	Count  int    `json:"count"`
}

func (d *dash) sessionCountsViaRoutd(ctx context.Context) ([]SessionCount, error) {
	var rows []SessionCount
	err := d.readRoutd(ctx, "/v1/sessions/counts", &rows)
	return rows, err
}

func pluralS(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func (d *dash) handleTasks(w http.ResponseWriter, r *http.Request) {
	allowed, _ := d.callerScope(r)
	pageTopFor(w, r, "Tasks")
	_, _ = fmt.Fprint(w, `<p class="dim">Scheduled jobs. Auto-refreshes every 10s.</p>`)
	_, _ = fmt.Fprint(w, `<table hx-get="/dash/tasks/x/list" hx-trigger="every 10s" hx-target="tbody" hx-swap="innerHTML">`+
		`<thead><tr><th>ID</th><th>Group</th><th>Prompt</th><th>Cron</th><th>Status</th><th>Created</th><th>Next Run</th></tr></thead>`+
		`<tbody>`)
	d.writeTaskRows(r.Context(), w, allowed)
	_, _ = fmt.Fprint(w, `</tbody></table>`)

	_, _ = fmt.Fprint(w, htmlSection("Create task",
		`<form method="post" action="/dash/tasks/">`+
			htmlFormRow("Group (owner)", `<input type="text" name="owner" placeholder="alice" required size="40">`)+
			htmlFormRow("Chat JID", `<input type="text" name="chat_jid" placeholder="alice@s.whatsapp.net" required size="50">`)+
			htmlFormRow("Prompt", `<textarea name="prompt" rows="3" cols="60" required></textarea>`)+
			htmlFormRow("Cron", `<input type="text" name="cron" placeholder="0 9 * * *" required size="20">`)+
			`<p><button type="submit">create</button></p>`+
			`</form>`+
			`<p class="dim">Cron in UTC. Owner = group folder. Chat JID = the chat this task posts to.</p>`,
	))
	pageClose(w, r)
}

func (d *dash) handleTasksPartial(w http.ResponseWriter, r *http.Request) {
	allowed, _ := d.callerScope(r)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	d.writeTaskRows(r.Context(), w, allowed)
}

func (d *dash) writeTaskRows(ctx context.Context, w http.ResponseWriter, allowed auth.Policy) {

	tasks, err := d.tasksViaRoutd(ctx)
	if err != nil {
		slog.Warn("tasks: read via routd", "err", err)
		_, _ = fmt.Fprint(w, `<tr><td colspan=7 class="empty">could not reach routd for the task list</td></tr>`)
		return
	}
	var n int
	for _, t := range tasks {
		if !visible(allowed, t.Owner) {
			continue
		}
		if n >= taskPageSize {
			break
		}
		dot := "dot-ok"
		if t.Status != "active" {
			dot = "dot-warn"
		}
		_, _ = fmt.Fprintf(w,
			`<tr>`+
				`<td><a href="/dash/tasks/%s"><code>%s</code></a></td>`+
				`<td>%s</td>`+
				`<td title="%s">%s</td>`+
				`<td><code>%s</code></td>`+
				`<td><span class="dot %s"></span>%s</td>`+
				`<td>%s</td>`+
				`<td>%s</td>`+
				`</tr>`,
			esc(t.ID), esc(t.ID),
			esc(t.Owner),
			esc(t.Prompt), esc(truncate64(t.Prompt)),
			esc(t.Cron),
			dot, esc(t.Status),
			abbrTS(t.Created),
			abbrTS(t.NextRun),
		)
		n++
	}
	if n == 0 {
		_, _ = fmt.Fprint(w, `<tr><td colspan=7 class="empty">No scheduled tasks. `+
			`Ask the agent to schedule one (e.g. "remind me every morning at 8am").</td></tr>`)
	}
}

const taskPageSize = 500

const activityPageSize = 50

func (d *dash) handleActivity(w http.ResponseWriter, r *http.Request) {
	allowed, operator := d.callerScope(r)
	before := strings.TrimSpace(r.URL.Query().Get("before"))
	pageTopFor(w, r, "Activity")
	_, _ = fmt.Fprint(w, `<p class="dim">Last 50 messages across all channels.</p>`)

	tableAttrs := ""
	if before == "" {
		tableAttrs = ` hx-get="/dash/activity/x/recent" hx-trigger="every 10s" hx-target="tbody" hx-swap="innerHTML"`
	}
	_, _ = fmt.Fprintf(w, `<table%s>`+
		`<thead><tr><th>Time</th><th>Source</th><th>Chat</th><th>Sender</th><th>Verb</th><th>Content</th></tr></thead>`+
		`<tbody>`, tableAttrs)
	older := d.writeActivityRows(r.Context(), w, allowed, operator, before)
	_, _ = fmt.Fprint(w, `</tbody></table>`)
	if older != "" {
		_, _ = fmt.Fprintf(w, `<p><a class="btn" href="/dash/activity/?before=%s">older &rarr;</a></p>`, url.QueryEscape(older))
	}
	pageClose(w, r)
}

func (d *dash) handleActivityPartial(w http.ResponseWriter, r *http.Request) {
	allowed, operator := d.callerScope(r)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	d.writeActivityRows(r.Context(), w, allowed, operator, "")
}

func (d *dash) writeActivityRows(ctx context.Context, w http.ResponseWriter, allowed auth.Policy, operator bool, before string) string {
	limit := activityPageSize + 1
	if !operator {
		limit = 1000
	}

	feed, err := d.activityViaRoutd(ctx, before, limit)
	if err != nil {
		slog.Warn("activity: read via routd", "err", err)
		_, _ = fmt.Fprint(w, `<tr><td colspan=6 class="empty">could not reach routd for activity</td></tr>`)
		return ""
	}
	var n int
	var lastTS string
	var more bool
	folderOf := map[string]string{}
	for _, m := range feed {
		if n >= activityPageSize {
			more = true
			break
		}
		ts, source, chatJID, sender, content := m.Timestamp, m.Source, m.ChatJID, m.Sender, m.Preview
		verb := m.Verb
		folder, seen := folderOf[chatJID]
		if !seen {
			folder = d.jidFolder(chatJID)
			folderOf[chatJID] = folder
		}
		if !visible(allowed, folder) {
			continue
		}
		chatCell := `<code>` + esc(chatJID) + `</code>`
		if folder != "" {
			chatCell = `<a href="/dash/groups/` + esc(folderPath(folder)) + `/settings">` + chatCell + `</a>`
		}
		_, _ = fmt.Fprintf(w, `<tr><td><abbr title="%s">%s</abbr></td><td>%s</td><td>%s</td><td><code>%s</code></td><td>%s</td><td>%s</td></tr>`,
			esc(ts), esc(relativeTS(ts)),
			esc(source),
			chatCell,
			esc(sender),
			esc(verb),
			esc(content),
		)
		lastTS = ts
		n++
	}
	if n == 0 {
		_, _ = fmt.Fprint(w, `<tr><td colspan=6 class="empty">No messages yet.</td></tr>`)
		return ""
	}
	if !more {
		return ""
	}
	return lastTS
}

// ActivityRow is one line of the cross-folder activity feed, as routd's
// GET /v1/messages/activity serves it. Preview is truncated by the owner.
type ActivityRow struct {
	Timestamp string `json:"timestamp"`
	Source    string `json:"source"`
	ChatJID   string `json:"chat_jid"`
	Sender    string `json:"sender"`
	Verb      string `json:"verb"`
	Preview   string `json:"preview"`
}

func (d *dash) activityViaRoutd(ctx context.Context, before string, limit int) ([]ActivityRow, error) {
	path := fmt.Sprintf("/v1/messages/activity?limit=%d", limit)
	if before != "" {
		path += "&before=" + url.QueryEscape(before)
	}
	var rows []ActivityRow
	err := d.readRoutd(ctx, path, &rows)
	return rows, err
}

func (d *dash) dispatchGroupsGet(w http.ResponseWriter, r *http.Request) {
	rest := r.PathValue("folder")
	switch {
	case rest == "":
		d.handleGroups(w, r)
	case strings.HasSuffix(rest, "/settings"):
		d.handleGroupSettings(w, r)
	case strings.HasSuffix(rest, "/tools"):
		d.handleGroupTools(w, r)
	case strings.HasSuffix(rest, "/grants"):
		d.handleGroupGrants(w, r)
	default:
		d.handleGroups(w, r)
	}
}

func (d *dash) dispatchGroupsPost(w http.ResponseWriter, r *http.Request) {
	rest := r.PathValue("folder")
	switch {
	case strings.HasSuffix(rest, "/settings/chat"):
		d.handleChatSettingsSave(w, r)
	case strings.HasSuffix(rest, "/settings"):
		d.handleGroupSettingsSave(w, r)
	case strings.HasSuffix(rest, "/delete"):
		d.handleGroupDelete(w, r)
	case strings.HasSuffix(rest, "/grants/revoke"):
		d.handleGroupGrantRevoke(w, r)
	case strings.HasSuffix(rest, "/grants"):
		d.handleGroupGrantAdd(w, r)
	default:
		http.NotFound(w, r)
	}
}

func groupFromPath(r *http.Request, suffix string) string {
	rest := r.PathValue("folder")
	return strings.TrimSuffix(rest, suffix)
}

func (d *dash) handleGroups(w http.ResponseWriter, r *http.Request) {
	allowed, _ := d.callerScope(r)
	pageTopFor(w, r, "Groups")
	_, _ = fmt.Fprint(w, `<p class="dim">Group hierarchy. Expand a row to see routing rules and links.</p>`+
		`<p><a href="/dash/groups/new">+ New group</a></p>`)

	all, err := d.foldersViaRoutd(r.Context())
	if err != nil {
		slog.Warn("groups: read via routd", "err", err)
		_, _ = fmt.Fprint(w, htmlBanner("err", "could not reach routd for the group list"))
		pageClose(w, r)
		return
	}
	var folders []string
	for _, folder := range all {
		if !visible(allowed, folder) {
			continue
		}
		folders = append(folders, folder)
	}

	type usageKey struct {
		tokens7d, cents7d, msgCount int
		lastActive                  string
	}
	usageMap := map[string]usageKey{}
	if len(folders) > 0 {

		if summaries, _, err := d.groupUsageBulk(r.Context(), folders); err != nil {
			slog.Warn("groups: usage query", "err", err)
		} else {
			for _, u := range summaries {
				usageMap[u.Folder] = usageKey{u.Tokens7d, u.Cents7d, u.MsgCount, u.LastActive}
			}
		}
	}

	for _, folder := range folders {
		parent := groupfolder.ParentOf(folder)
		label := ""
		if parent == "" {
			label = ` <span class="dim">(root)</span>`
		}
		u := usageMap[folder]
		usageParts := fmt.Sprintf(`%d msgs`, u.msgCount)
		if u.tokens7d > 0 {
			usageParts += fmt.Sprintf(` &middot; %dk tok / 7d`, u.tokens7d/1000)
		}
		if u.cents7d > 0 {
			usageParts += fmt.Sprintf(` &middot; $%.2f / 7d`, float64(u.cents7d)/100)
		}
		if u.lastActive != "" {
			usageParts += ` &middot; last <abbr title="` + esc(u.lastActive) + `">` + relativeTS(u.lastActive) + `</abbr>`
		}
		_, _ = fmt.Fprintf(w,
			`<details><summary><code>%s</code>%s <span class="dim">(%s)</span></summary>`+
				`<div class="group-detail">`,
			esc(folder), label, usageParts,
		)
		parentDisp := parent
		if parentDisp == "" {
			parentDisp = "—"
		}
		fp := folderPath(folder)
		links := fmt.Sprintf(`<a href="/dash/groups/%s/settings">settings</a> &middot; `+
			`<a href="/dash/groups/%s/grants">grants</a> &middot; `+
			`<a href="/dash/tokens/%s/">tokens</a>`, fp, fp, fp)
		_, _ = fmt.Fprint(w, `<table>`+
			htmlDetail("folder", `<code>`+esc(folder)+`</code>`)+
			htmlDetail("parent", `<code>`+esc(parentDisp)+`</code>`)+
			htmlDetail("links", links)+
			`</table>`)
		d.writeGroupRoutes(w, folder)
		_, _ = fmt.Fprint(w, `</div></details>`)
	}
	if len(folders) == 0 {
		_, _ = fmt.Fprint(w, `<p class="empty">No groups configured. `+
			`Run <code>arizuko invite</code> to onboard a user.</p>`)
	}
	pageClose(w, r)
}

func (d *dash) writeGroupRoutes(w http.ResponseWriter, folder string) {
	routes, err := d.ds().RoutesIntoFolder(folder)
	if err != nil {
		slog.Warn("groups: routes query", "err", err, "folder", folder)
		_, _ = fmt.Fprint(w, htmlBanner("err", "routes error: "+err.Error()))
		return
	}
	if len(routes) == 0 {
		_, _ = fmt.Fprint(w, `<p class="empty">no routes targeting this group</p>`)
		return
	}
	_, _ = fmt.Fprint(w, `<table><thead><tr><th>Seq</th><th>Match</th><th>Target</th></tr></thead><tbody>`)
	for _, rt := range routes {
		_, _ = fmt.Fprintf(w, `<tr><td>%d</td><td><code>%s</code></td><td><code>%s</code></td></tr>`,
			rt.Seq,
			esc(rt.Match),
			esc(rt.Target),
		)
	}
	_, _ = fmt.Fprint(w, `</tbody></table>`)
}
