package main

import (
	"context"
	"errors"
	"fmt"
	"html"
	"html/template"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/kronael/arizuko/settings"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/container"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/ipc"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/objstore/dynstore"
	"github.com/kronael/arizuko/obs"
	"github.com/kronael/arizuko/resreg"
	_ "github.com/kronael/arizuko/resreg/resources"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/feeds"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/invites"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/onboarding"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/theme"
)

type gate struct {
	kind        string
	param       string
	limitPerDay int
}

type config struct {
	core         *core.Config
	listenAddr   string
	pollInterval time.Duration
	greeting     string
	authBaseURL  string
	secureCookie bool
}

func main() {
	defer obs.Setup("onbod", os.Getenv("ARIZUKO_INSTANCE"))()
	defer obs.SetupTraces("onbod", os.Getenv("ARIZUKO_INSTANCE"))()

	if os.Getenv("ONBOARDING_ENABLED") == "0" {
		slog.Info("onboarding disabled")
		os.Exit(0)
	}

	stop, stopSignals := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stopSignals()
	authdURL := strings.TrimRight(os.Getenv("AUTHD_URL"), "/")
	runtime, token, err := settings.LoadRuntime(stop, authdURL, "onbod", os.Getenv("AUTHD_SERVICE_KEY"))
	if stop.Err() != nil {
		return
	}
	if err != nil {
		slog.Error("onbod settings bootstrap failed")
		os.Exit(1)
	}
	lookup, applied := runtime.Resolve("onbod", os.LookupEnv)
	changed := runtime.Changed(stop, authdURL, "onbod", token)
	cfg, err := loadConfig(lookup)
	if err != nil {
		slog.Error("config", "err", err)
		os.Exit(1)
	}

	obdb, err := openOwned()
	if err != nil {
		slog.Error("open onbod's store", "err", err)
		os.Exit(1)
	}
	// The process is exiting.
	defer obdb.Close() //nolint:errcheck
	slog.Info("onbod owns its tables", "store", dynstore.URL())

	xdb, err := store.OpenOwner(schema.OwnerRoutd)
	if err != nil {
		slog.Error("open routd's store", "err", err)
		os.Exit(1)
	}
	// The process is exiting.
	defer xdb.Close() //nolint:errcheck
	slog.Info("onbod cross-reads routd's tables", "store", dynstore.URL())
	// Redemptions an older onbod wrote under `user:<sub>`; routd renames its own rows.
	if err := invites.MigrateBareRedemptions(context.Background(), obdb); err != nil {
		slog.Error("rename user:-prefixed subjects", "err", err)
		os.Exit(1)
	}

	audit.Init(obdb.Obj(), os.Getenv("ARIZUKO_INSTANCE"))
	audit.Emit(context.Background(), audit.Event{
		Category: audit.CategorySystem,
		Action:   "daemon.start",
		Actor:    "system",
		Surface:  audit.SurfaceREST,
		Resource: "daemons/onbod",
		Outcome:  audit.OutcomeOK,
		ParamsSummary: map[string]any{
			"addr": cfg.listenAddr,
		},
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go audit.PruneLoop(ctx, obdb.Obj())
	var ks *auth.KeySet
	if authdURL != "" {
		var kerr error
		if ks, kerr = auth.FetchKeys(ctx, authdURL); kerr != nil {
			slog.Error("fetch authd keys", "err", kerr)
			os.Exit(1)
		}
	}

	mux := newOnbodMux(xdb, obdb, cfg, ks)
	mux.HandleFunc("GET "+settings.AppliedPath, applied.Handler(ks))
	srv := &http.Server{
		Addr:    cfg.listenAddr,
		Handler: obs.HTTPMiddleware("onbod")(mux),
	}

	go func() {
		slog.Info("onbod listening", "addr", cfg.listenAddr)
		if err := srv.ListenAndServe(); err != http.ErrServerClosed {
			slog.Error("http server error", "err", err)
		}
	}()

	tick := time.NewTicker(cfg.pollInterval)
	defer tick.Stop()

	pollOnboarding(xdb, obdb, cfg)
	restart := false
poll:
	for {
		select {
		case <-tick.C:
			pollOnboarding(xdb, obdb, cfg)
		case <-stop.Done():
			break poll
		case <-changed:
			restart = true
			break poll
		}
	}
	drain, stopDrain := context.WithTimeout(context.Background(), 10*time.Second)
	defer stopDrain()
	// The listener and its active handlers can already have closed.
	_ = srv.Shutdown(drain)
	slog.Info("onbod stopped")
	if restart {
		os.Exit(1)
	}
}

func newOnbodMux(xdb, obdb *store.Store, cfg config, ks *auth.KeySet) *http.ServeMux {
	mux := http.NewServeMux()

	stripUnsigned := stripUnsignedGuard(ks)
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /openapi.json", resreg.OpenAPIHandler("onbod", mux))
	mux.HandleFunc("GET /onboard", stripUnsigned(func(w http.ResponseWriter, r *http.Request) {
		handleOnboard(w, r, xdb, obdb, cfg)
	}))
	mux.HandleFunc("POST /onboard", stripUnsigned(func(w http.ResponseWriter, r *http.Request) {
		handleOnboardPost(w, r, xdb, obdb, cfg)
	}))
	invite := stripUnsigned(func(w http.ResponseWriter, r *http.Request) {
		handleInvite(w, r, xdb, obdb, cfg)
	})
	mux.HandleFunc("GET /invite/{token}", invite)
	mux.HandleFunc("POST /invite/{token}", invite)

	adm := &admin{st: obdb, xdb: xdb, authBaseURL: cfg.authBaseURL, ks: ks}
	adm.mountOnboarding(mux)
	adm.mountInvites(mux)
	adm.mountGates(mux)
	adm.mountAudit(mux)

	mux.HandleFunc("GET /dash/onbod/", stripUnsigned(adm.handleDash))
	mux.HandleFunc("POST /dash/onbod/approve/{jid}", stripUnsigned(adm.handleDashApprove))
	mux.HandleFunc("POST /dash/onbod/deny/{jid}", stripUnsigned(adm.handleDashDeny))
	mux.HandleFunc("POST /dash/onbod/reprompt/{jid}", stripUnsigned(adm.handleDashReprompt))
	mux.HandleFunc("POST /dash/onbod/invite/{jid}", stripUnsigned(adm.handleDashInvite))
	if obs.MetricsEnabled() {
		mux.Handle("GET /metrics", obs.MetricsHandler())
	}
	return mux
}

func stripUnsignedGuard(ks *auth.KeySet) func(http.HandlerFunc) http.HandlerFunc {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			r = r.WithContext(obs.ExtractRequest(r))
			if r.Header.Get("X-User-Sub") == "" {
				next(w, r)
				return
			}
			if ks == nil {
				next(w, r)
				return
			}
			if auth.ProxydTransit(r, ks) {
				next(w, r)
				return
			}
			slog.Warn("onbod: unproven identity stripped",
				"path", obs.LogPath(r.URL.Path), "attempted_sub", r.Header.Get("X-User-Sub"))
			for _, h := range []string{"X-User-Sub", "X-User-Name", "X-User-Groups"} {
				r.Header.Del(h)
			}
			next(w, r)
		}
	}
}

func loadConfig(lookup func(string) string) (config, error) {
	coreCfg, err := core.LoadConfig()
	if err != nil {
		return config{}, err
	}
	if coreCfg.ProjectRoot == "" {
		return config{}, fmt.Errorf("DATA_DIR env required")
	}
	cfg := config{
		core:         coreCfg,
		authBaseURL:  coreCfg.AuthBaseURL,
		secureCookie: strings.HasPrefix(coreCfg.AuthBaseURL, "https://"),
		greeting:     lookup("ONBOARDING_GREETING"),
		listenAddr:   core.EnvOr("ONBOD_LISTEN_ADDR", ":8080"),
	}
	cfg.pollInterval, _ = time.ParseDuration(lookup("ONBOARD_POLL_INTERVAL"))

	if os.Getenv("AUTHD_URL") == "" {
		return config{}, fmt.Errorf("onbod: AUTHD_URL required")
	}
	return cfg, nil
}

func gateKey(g gate) string {
	if g.kind == "*" {
		return "*"
	}
	return g.kind + ":" + g.param
}

func matchGate(gates []gate, userSub string) *gate {
	for i := range gates {
		g := &gates[i]
		switch g.kind {
		case "*":
			return g
		case "github":
			if strings.HasPrefix(userSub, "github:") {
				return g
			}
		case "google":
			if strings.HasPrefix(userSub, "google:") {
				return g
			}
		}
	}
	return nil
}

func pollOnboarding(xdb, obdb *store.Store, cfg config) {
	awaiting, err := onboarding.ReadyOnboardingPrompts(context.Background(), obdb, time.Now())
	if err != nil {
		slog.Error("onboarding poll query", "err", err)
		return
	}
	promptUnprompted(xdb, obdb, cfg, awaiting)
	consumePairings(xdb, obdb, cfg)
	if n, err := onboarding.SweepExpiredPairings(context.Background(), xdb); err != nil {
		slog.Error("expired pairing links not deleted; the next poll tries again", "err", err)
	} else if n > 0 {
		slog.Info("deleted expired pairing links", "count", n)
	}
	admitFromQueue(obdb)
	queueNotices(xdb, obdb, cfg)
}

func promptUnprompted(xdb, obdb *store.Store, cfg config, awaiting []onboarding.OnboardingRow) {
	ctx := context.Background()
	for _, row := range awaiting {
		if row.Sender == "" {
			continue
		}
		if _, err := onboarding.ClaimOnboardingPrompt(obdb, row.JID); err != nil {
			slog.Error("claim onboarding greeting", "jid", row.JID, "err", err)
			continue
		}
		id, at, err := onboarding.OnboardingPrompt(ctx, obdb, row.JID)
		if err != nil || id == "" {
			if err != nil {
				slog.Error("read onboarding greeting", "jid", row.JID, "err", err)
			}
			continue
		}
		if !observePairings(xdb, obdb, cfg, []onboarding.OnboardingRow{row}) {
			if err := onboarding.CompleteOnboardingPrompt(ctx, obdb, row.JID, id, false); err != nil {
				slog.Error("defer pairing lookup", "err", err)
			}
			continue
		}
		current, _, err := onboarding.OnboardingPrompt(ctx, obdb, row.JID)
		if err != nil || current != id {
			continue
		}
		err = onboarding.QueuePairingGreeting(ctx, xdb, id, row.JID, row.Sender, at, cfg.authBaseURL, cfg.greeting)
		if err != nil {
			slog.Error("queue pairing greeting", "jid", row.JID, "err", err)
		}
		if ackErr := onboarding.CompleteOnboardingPrompt(ctx, obdb, row.JID, id, err == nil); ackErr != nil {
			slog.Error("acknowledge pairing greeting", "jid", row.JID, "err", ackErr)
		}
	}
}

func queueNotices(xdb, obdb *store.Store, cfg config) {
	ctx := context.Background()
	work, err := onboarding.ReadyOnboardingNotices(ctx, obdb, time.Now())
	if err != nil {
		slog.Error("read onboarding notices", "err", err)
		return
	}
	for _, item := range work {
		at, err := time.Parse(time.RFC3339Nano, item.Attrs["_notice_at"])
		if err != nil {
			slog.Error("onboarding notice instant", "err", err)
			continue
		}
		var text string
		switch item.Attrs["_notice_state"] {
		case "queued":
			text = "You're in the queue. Open " + strings.TrimRight(cfg.authBaseURL, "/") + "/onboard to see your position."
		case "refused":
			text = "This account can't be set up here: no onboarding gate matches it. Ask the operator for an invite."
		default:
			slog.Error("unknown onboarding notice", "state", item.Attrs["_notice_state"])
			continue
		}
		_, err = feeds.PutOutboundOnce(ctx, xdb, core.Message{ID: item.Attrs["_notice_id"], ChatJID: item.Key.Sort, Timestamp: at, Sender: messages.SystemSender, BotMsg: true, Content: text})
		if err != nil {
			slog.Error("queue onboarding notice", "jid", item.Key.Sort, "err", err)
		}
		if ackErr := onboarding.CompleteOnboardingNotice(ctx, obdb, item, err == nil); ackErr != nil {
			slog.Error("acknowledge onboarding notice", "err", ackErr)
		}
	}
}

func consumePairings(xdb, obdb *store.Store, cfg config) {
	ctx := context.Background()
	work, err := onboarding.PairingWork(ctx, xdb)
	if err != nil {
		slog.Error("read pairing work", "err", err)
		return
	}
	for _, item := range work {
		sender, _, err := onboarding.PairingWorkIdentity(item)
		if err != nil {
			slog.Error("pairing work identity", "err", err)
			continue
		}
		rows, err := onboarding.AwaitingSender(ctx, obdb, sender)
		if err != nil {
			slog.Error("read paired sender", "err", err)
			continue
		}
		if !observePairings(xdb, obdb, cfg, rows) {
			continue
		}
		left, err := onboarding.AwaitingSender(ctx, obdb, sender)
		if err != nil || len(left) > 0 {
			continue
		}
		if err := onboarding.AcknowledgePairing(ctx, xdb, item); err != nil {
			slog.Error("acknowledge pairing", "err", err)
		}
	}
}

func observePairings(xdb, obdb *store.Store, cfg config, awaiting []onboarding.OnboardingRow) bool {
	for _, row := range awaiting {
		if row.Sender == "" || row.UserSub != "" {
			continue
		}
		jid := row.JID

		edges, err := acl.ParentEdges(xdb, row.Sender)
		if err != nil {
			slog.Error("observePairings read pairing edge", "jid", jid, "err", err)
			return false
		}
		for _, e := range edges {
			if e.AddedBy != schema.PairingAddedBy {
				continue
			}
			admit := func() error { return admitJID(obdb, cfg, jid, e.Parent) }
			if row.Status == schema.StatusApproved {
				admit = func() error { return onboarding.PairApprovedOnboarding(obdb, jid, e.Parent) }
			}
			if err := admit(); err != nil {
				slog.Error("admit paired sender", "jid", jid, "err", err)
				return false
			}
			break
		}
	}
	return true
}

func admitJID(obdb *store.Store, cfg config, jid, userSub string) error {
	gates, err := loadGates(obdb)
	if err != nil {
		return err
	}

	if len(gates) > 0 {
		g := matchGate(gates, userSub)
		if g == nil {
			if err := onboarding.RefuseOnboarding(obdb, jid, userSub); err != nil {
				slog.Error("refuse jid", "jid", jid, "err", err)
				return err
			}
			auditAdmission(jid, userSub, "onboarding.refuse", "none")
			slog.Warn("refused jid: no matching gate", "jid", jid, "user", userSub)

			return nil
		}
		k := gateKey(*g)
		if err := onboarding.QueueOnboarding(obdb, jid, userSub, k); err != nil {
			slog.Error("queue jid", "jid", jid, "err", err)
			return err
		}
		auditAdmission(jid, userSub, "onboarding.queue", k)
		slog.Info("queued jid", "jid", jid, "user", userSub, "gate", k)

		return nil
	}

	if err := onboarding.AdmitOnboarding(obdb, jid, userSub); err != nil {
		slog.Error("approve jid", "jid", jid, "err", err)
		return err
	}
	auditAdmission(jid, userSub, "onboarding.approve", "none")
	slog.Info("approved jid", "jid", jid, "user", userSub, "gate", "none")
	return nil
}

func auditAdmission(jid, userSub, action, gateKey string) {
	audit.Emit(context.Background(), audit.Event{
		Category: audit.CategoryMutation,
		Action:   action,
		Actor:    "user:" + userSub,
		ActorSub: userSub,
		Surface:  audit.SurfaceCron,
		Resource: "onboarding/" + jid,
		Outcome:  audit.OutcomeOK,
		ParamsSummary: map[string]any{
			"jid":  jid,
			"gate": gateKey,
		},
	})
}

func handleOnboard(w http.ResponseWriter, r *http.Request, db, obdb *store.Store, cfg config) {
	userSub := auth.BareSub(r.Header.Get("X-User-Sub"))
	if userSub == "" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	handleDashboard(w, r, db, obdb, userSub, auth.EnsureCSRF(w, r, csrfCookieName, cfg.secureCookie))
}

func handleDashboard(w http.ResponseWriter, r *http.Request, db, obdb *store.Store, userSub, csrf string) {
	username, _, err := acl.Username(db, userSub)
	if err != nil {
		slog.Error("username lookup", "user", userSub, "err", err)
		renderPage(w, "Account lookup failed", template.HTML(`<p>Your account could not be read just now.</p>`+
			`<p class="dim">Reload in a moment. Nothing was changed.</p>`))
		return
	}
	if _, invited := latestRedemption(obdb, userSub); invited {
		renderUsernamePicker(w, username, csrf)
		return
	}
	queued, isQueued, err := onboarding.QueuedAdmission(obdb, userSub)
	if err != nil {
		slog.Error("queued-admission lookup", "user", userSub, "err", err)
	}
	if isQueued {
		renderQueuePosition(w, obdb, queued.Gate, queued.QueuedAt)
		return
	}

	if mayCreateFirstWorld(db, obdb, userSub) {
		renderUsernamePicker(w, username, csrf)
		return
	}
	if len(userFolders(db, userSub)) == 0 {
		renderPage(w, "Invite Required",
			template.HTML(`<p>You need an invite link to join. Ask an admin for one.</p>`))
		return
	}

	if jid := unroutedJID(db, obdb, userSub); jid != "" {
		switch folders := adminFolders(db, userSub); len(folders) {
		case 0:
			renderNoWorld(w, jid)
			return
		case 1:

			if err := insertRoute(db, chatMatch(jid), folders[0],
				userSub, routeViaSoleWorld); err != nil {
				slog.Error("route paired jid", "jid", jid, "target", folders[0], "err", err)
				http.Error(w, "could not route "+jid+"; try again or contact the operator",
					http.StatusInternalServerError)
				return
			}
			slog.Info("route added", "match", chatMatch(jid),
				"target", folders[0], "sub", userSub, "via", routeViaSoleWorld)
		default:
			renderWorldPicker(w, jid, folders, csrf)
			return
		}
	}

	renderDashboard(w, r, db, obdb, userSub, username)
}

const csrfCookieName = "onbod_csrf"

func handleOnboardPost(w http.ResponseWriter, r *http.Request, db, obdb *store.Store, cfg config) {
	userSub := auth.BareSub(r.Header.Get("X-User-Sub"))
	if userSub == "" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if !auth.CheckCSRF(r, csrfCookieName) {
		http.Error(w, "csrf token invalid", http.StatusForbidden)
		return
	}
	switch r.FormValue("action") {
	case "create_world":
		handleCreateWorld(w, r, db, obdb, cfg, userSub)
	case "delete_route":
		handleDeleteRoute(w, r, db, userSub)
	case "add_route":
		handleAddRoute(w, r, db, obdb, userSub)
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
	}
}

var usernameRe = regexp.MustCompile(`^[a-z][a-z0-9-]{2,29}$`)

func mayCreateFirstWorld(db, obdb *store.Store, userSub string) bool {
	gates, err := loadGates(obdb)
	if err != nil || userSub == "" || len(gates) == 0 {
		return false
	}
	n, err := onboarding.ApprovedAdmissions(obdb, userSub)
	if err != nil {
		slog.Error("approved-admission lookup", "user", userSub, "err", err)
		return false
	}
	return n > 0 && len(userFolders(db, userSub)) == 0
}

func latestRedemption(obdb *store.Store, userSub string) (invites.Redemption, bool) {
	r, held, err := invites.LatestRedemption(context.Background(), obdb, userSub)
	if err != nil {
		slog.Error("invite redemption lookup", "user", userSub, "err", err)
		return invites.Redemption{}, false
	}
	return r, held
}

const createWorldAttempts = 8

func issuerGranter(issuedBy string) (auth.Caller, bool) {
	switch issuedBy {
	case "cli", "onbod", "routd":
		return auth.Caller{}, false
	}
	if strings.HasPrefix(issuedBy, "agent:") {
		return auth.Caller{Principal: acl.FolderPrincipal(strings.TrimPrefix(issuedBy, "agent:"))}, true
	}
	return auth.Caller{Principal: issuedBy}, true
}

func checkIssuer(db *store.Store, issuer string, rows []core.ACLRow) (objstore.Version, error) {
	caller, check := issuerGranter(issuer)
	if !check {
		return "", nil
	}
	mutations := make([]auth.Mutation, len(rows))
	for i, row := range rows {
		mutations[i] = auth.Mutation{Row: row}
	}
	return auth.CheckGrant(db, caller, auth.Ask{}, mutations...)
}

func worldConfig(w http.ResponseWriter, cfg config) (*core.Config, bool) {
	if cfg.core != nil {
		return cfg.core, true
	}
	coreCfg, err := core.LoadConfig()
	if err != nil {
		slog.Error("create world: load config", "err", err)
		renderPage(w, "Error", template.HTML("<p>Internal error.</p>"))
		return nil, false
	}
	return coreCfg, true
}

// ownWorld answers the folder the person administers under the username they
// recorded when they created it, so a retry after a failed directory setup
// finds its own world instead of the "taken" and "invite required" refusals.
func ownWorld(db *store.Store, userSub, username string) (string, bool) {
	if username == "" {
		return "", false
	}
	if recorded, known, err := acl.Username(db, userSub); err != nil || !known || recorded != username {
		return "", false
	}
	for _, scope := range userFolders(db, userSub) {
		folder, isWorld := strings.CutSuffix(scope, "/**")
		if isWorld && path.Base(folder) == username && groupfolder.IsValidFolder(folder) {
			if _, exists := groups.GroupByFolder(db, folder); exists {
				return folder, true
			}
		}
	}
	return "", false
}

func handleCreateWorld(w http.ResponseWriter, r *http.Request, db, obdb *store.Store, cfg config, userSub string) {
	if folder, ok := ownWorld(db, userSub, strings.TrimSpace(r.FormValue("username"))); ok {
		coreCfg, ok := worldConfig(w, cfg)
		if !ok {
			return
		}
		if _, err := container.CreateGroup(r.Context(), db, coreCfg, core.Group{Folder: folder}, ""); err != nil {
			slog.Error("create world: finish setup", "folder", folder, "err", err)
			http.Error(w, "create world failed", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, "/onboard", http.StatusSeeOther)
		return
	}

	redemption, invited := latestRedemption(obdb, userSub)
	if !invited && !mayCreateFirstWorld(db, obdb, userSub) {
		renderPage(w, "Invite Required",
			template.HTML(`<p>You need an invite link to create a workspace.</p>`))
		return
	}

	var parent string
	if invited {
		parent = strings.TrimSuffix(redemption.TargetGlob, "/")
	}

	if parent != "" {
		if _, ok := groups.GroupByFolder(db, parent); !ok {
			slog.Warn("invite names a folder that no longer exists; refusing",
				"parent", parent, "user_sub", userSub)
			renderPage(w, "Invitation Expired",
				template.HTML("<p>The folder this invitation was for no longer exists.</p>"+
					"<p>Ask whoever invited you for a new invitation.</p>"))
			return
		}
	}

	username := strings.TrimSpace(r.FormValue("username"))
	if !usernameRe.MatchString(username) || !groupfolder.IsValidFolder(username) {
		renderPage(w, "Invalid Username",
			template.HTML("<p>Username must be 3-30 chars, lowercase letters/numbers/hyphens, start with a letter. The names root and share are reserved.</p>"+
				`<p><a href="/onboard">Try again</a></p>`))
		return
	}

	folder := username
	if parent != "" {
		folder = parent + "/" + username
	}

	if _, taken := groups.GroupByFolder(db, folder); taken {
		renderPage(w, "Username Taken",
			template.HTML("<p>That username is already in use.</p>"+
				`<p><a href="/onboard">Try again</a></p>`))
		return
	}

	var version objstore.Version
	if invited {
		var err error
		version, err = checkIssuer(db, redemption.IssuedBy, acl.WorldGrantRows(userSub, folder))
		if err != nil {
			if !errors.Is(err, auth.ErrGrantRefused) {
				http.Error(w, "grant check failed", http.StatusInternalServerError)
				return
			}
			renderPage(w, "Invitation Expired", template.HTML("<p>The invitation no longer grants access.</p>"))
			return
		}
	}

	coreCfg, ok := worldConfig(w, cfg)
	if !ok {
		return
	}

	if invited {
		spent, err := invites.SpendRedemption(context.Background(), obdb, userSub, redemption)
		if err != nil {
			slog.Error("create world: spend invite redemption", "user", userSub, "err", err)
			http.Error(w, "create world failed", http.StatusInternalServerError)
			return
		}
		if !spent {
			renderPage(w, "Invite Used",
				template.HTML("<p>That invite has already been used to create a workspace.</p>"))
			return
		}
	}

	var created bool
	var writeErr error
	for attempt := 0; attempt < createWorldAttempts; attempt++ {
		created, writeErr = writeWorld(db, coreCfg, folder, username, userSub, version)
		if !invited || !errors.Is(writeErr, objstore.ErrScopeMoved) || attempt == createWorldAttempts-1 {
			break
		}
		version, writeErr = checkIssuer(db, redemption.IssuedBy, acl.WorldGrantRows(userSub, folder))
		if writeErr != nil {
			break
		}
	}
	if created && redemption.ChatJID != "" {
		routed := routeInvited(db, redemption.ChatJID, folder, userSub)
		if routed && writeErr == nil {
			announceReady(db, redemption.ChatJID, folder)
		}
	}
	if err := writeErr; err != nil {
		slog.Error("create world: db tx", "folder", folder, "err", err)
		if invited && !created {
			if rerr := invites.RestoreRedemption(context.Background(), obdb, userSub, redemption); rerr != nil {
				slog.Error("restore redemption FAILED — invite spent without a world",
					"user", userSub, "folder", folder, "err", rerr)
			}
		}
		http.Error(w, "create world failed", http.StatusInternalServerError)
		return
	}

	slog.Info("world created", "folder", folder, "parent", parent, "user", userSub)
	if problem := container.WorldHostProblem(r.Context(), folder, ipc.WebPresenceFor(folder, "",
		strings.TrimSuffix(os.Getenv("HOSTING_DOMAIN"), "."), groupfolder.ParseVhostAliases(os.Getenv("WEB_VHOST_ALIASES"))).CanonicalHost); problem != "" {
		slog.Warn("the new world's own web host does not open; /pub/<world>/ does", "folder", folder, "problem", problem)
	}

	http.Redirect(w, r, "/onboard", http.StatusSeeOther)
}

func membershipJIDs(db, obdb *store.Store, userSub string) []string {
	rows, err := onboarding.ListOnboarding(obdb, "")
	if err != nil {
		slog.Error("read paired sender chats", "err", err)
		return nil
	}
	edges, err := acl.MemberEdges(db, userSub)
	if err != nil {
		slog.Error("read paired senders", "sub", userSub, "err", err)
		return nil
	}
	var senders []string
	for _, edge := range edges {
		senders = append(senders, edge.Child)
	}
	var chats []string
	for _, row := range rows {
		if row.Sender != "" && slices.Contains(senders, row.Sender) {
			chats = append(chats, row.JID)
		}
	}
	slices.Sort(chats)
	return slices.Compact(chats)
}

func writeWorld(db *store.Store, cfg *core.Config, folder, username, userSub string, version objstore.Version) (created bool, err error) {
	ctx := context.Background()
	rows := acl.WorldGrantRows(userSub, folder)
	grant, err := acl.ACLGrantWrite(rows[0])
	if err != nil {
		return false, err
	}
	reach, err := acl.ACLGrantWrite(rows[1])
	if err != nil {
		return false, err
	}
	world, err := acl.WorldEdgeWrite(folder)
	if err != nil {
		return false, err
	}
	created, err = container.CreateGroup(ctx, db, cfg, core.Group{
		Folder: folder, AddedAt: time.Now(), Product: core.DefaultProduct,
	}, version, grant, reach, world)
	if err != nil && !created {
		return false, err
	}
	if !created {
		return false, fmt.Errorf("folder %q already exists", folder)
	}
	return true, errors.Join(err, acl.RecordPerson(ctx, db, userSub, username, username))
}

func loadGates(db *store.Store) ([]gate, error) {
	rows, err := onboarding.EnabledGates(db)
	if err != nil {
		slog.Error("loadGates query", "err", err)
		return nil, err
	}
	var out []gate
	for _, g := range rows {
		out = append(out, gateFromKey(g.Gate, g.LimitPerDay))
	}
	return out, nil
}

func gateFromKey(key string, limit int) gate {
	kind, param, _ := strings.Cut(key, ":")
	return gate{kind: kind, param: param, limitPerDay: limit}
}

func adminFolders(db *store.Store, userSub string) []string {
	folders, err := groups.GroupFolders(db, 0)
	if err != nil {
		slog.Error("adminFolders groups", "err", err)
		return nil
	}

	var out []string
	for _, f := range folders {
		if auth.Authorize(db, auth.Caller{Principal: userSub}, "admin", f, nil) {
			out = append(out, f)
		}
	}
	return out
}

// chatMatch is the route match of one chat. It names the platform, because two
// adapters can use one room id.
func chatMatch(jid string) string {
	return "platform=" + core.JidPlatform(jid) + " room=" + core.JidRoom(jid)
}

// jidRoutes also takes a match that names the room alone, as older rows do.
func jidRoutes(routes []core.Route, jid string) []core.Route {
	room := "room=" + core.JidRoom(jid)
	platform := "platform=" + core.JidPlatform(jid) + " "
	var out []core.Route
	for _, r := range routes {
		match := strings.TrimPrefix(r.Match, platform)
		if match == room || strings.HasPrefix(match, room+" ") {
			out = append(out, r)
		}
	}
	return out
}

func unroutedJID(db, obdb *store.Store, sub string) string {
	routes, err := routes.RouteTable(db)
	if err != nil {

		slog.Error("unroutedJID route lookup", "sub", sub, "err", err)
		return ""
	}
	for _, jid := range membershipJIDs(db, obdb, sub) {
		if len(jidRoutes(routes, jid)) == 0 {
			return jid
		}
	}
	return ""
}

func renderQueuePosition(w http.ResponseWriter, db *store.Store, gateStr, queuedAt string) {
	pos, err := onboarding.QueuePosition(db, gateStr, queuedAt)
	if err != nil {
		slog.Error("queue-position count", "gate", gateStr, "err", err)
	}
	pos++

	var etaMsg string
	g, found, err := onboarding.Gate(db, gateStr)
	if err != nil {
		slog.Error("queue-position gate lookup", "gate", gateStr, "err", err)
	}
	if limit := g.LimitPerDay; found && g.Enabled && limit > 0 {
		mins := pos * 1440 / limit
		if mins < 60 {
			etaMsg = fmt.Sprintf("~%d minutes", mins)
		} else {
			etaMsg = fmt.Sprintf("~%d hours", mins/60)
		}
	}

	body := fmt.Sprintf(
		`<p>You're in the queue.</p>`+
			`<p>Position <strong>#%d</strong></p>`+
			`<p class="dim">Estimated wait: %s</p>`+
			`<p class="dim">This page will update automatically.</p>`,
		pos, html.EscapeString(etaMsg))
	w.Header().Set("Refresh", "30")
	renderPage(w, "Queued", template.HTML(body))
}

func admitFromQueue(db *store.Store) {
	ctx := context.Background()
	now := time.Now()
	work, err := onboarding.DueAdmissionGates(ctx, db, now)
	if err != nil {
		slog.Error("read due admissions", "err", err)
		return
	}
	for _, item := range work {
		for {
			ids, err := onboarding.AdmitGate(ctx, db, item, now)
			if err != nil {
				slog.Error("admit gate", "gate", item.Key.Sort, "err", err)
				break
			}
			for _, jid := range ids {
				auditAdmission(jid, "", "onboarding.approve", item.Key.Sort)
			}
			if len(ids) == 0 {
				break
			}
		}
	}
}

// handleInvite serves GET as a confirm page that writes nothing, because chat
// clients fetch links for previews, and accepts the invite on POST.
func handleInvite(w http.ResponseWriter, r *http.Request, db, obdb *store.Store, cfg config) {
	token := r.PathValue("token")
	if token == "" {
		renderPage(w, "Invalid Invite", template.HTML("<p>No invite token provided.</p>"))
		return
	}

	userSub := auth.BareSub(r.Header.Get("X-User-Sub"))
	if userSub == "" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if r.Method == http.MethodPost && !auth.CheckCSRF(r, csrfCookieName) {
		renderStatus(w, http.StatusForbidden, "That request could not be confirmed",
			template.HTML("<p>Open the invite link again and accept from that page.</p>"))
		return
	}

	inv, err := invites.GetInvite(obdb, token)
	if err != nil {
		slog.Warn("invite invalid", "reason", "not_found",
			"token_hash", chanlib.ShortHash(token), "user", userSub)
		renderPage(w, "Invalid Invite",
			template.HTML("<p>This invite link is invalid or does not exist.</p>"))
		return
	}
	if inv.ExpiresAt != nil && time.Now().After(*inv.ExpiresAt) {
		slog.Warn("invite invalid", "reason", "expired",
			"token_hash", chanlib.ShortHash(token), "user", userSub)
		renderPage(w, "Invite Expired",
			template.HTML("<p>This invite link has expired.</p>"))
		return
	}

	if r.Method == http.MethodPost && inv.ChatJID != "" {
		if err := onboarding.CheckPairing(db, inv.Sender, userSub); err != nil {
			renderPairingFailure(w, userSub, err)
			return
		}
	}

	row := acl.InviteGrantRow(inv.TargetGlob)
	row.Principal = userSub
	version, err := checkIssuer(db, inv.IssuedBySub, []core.ACLRow{row})
	if err != nil {
		if !errors.Is(err, auth.ErrGrantRefused) {
			http.Error(w, "grant check failed", http.StatusInternalServerError)
			return
		}
		renderPage(w, "Invitation Expired", template.HTML("<p>The invitation no longer grants access.</p>"))
		return
	}
	if inv.ChatJID == "" && !strings.HasSuffix(inv.TargetGlob, "/") && auth.Authorize(db, auth.Caller{Principal: userSub}, "admin", inv.TargetGlob, nil) {
		http.Redirect(w, r, "/onboard", http.StatusSeeOther)
		return
	}
	if r.Method == http.MethodGet {
		if inv.UsedCount >= inv.MaxUses {
			renderInviteUsed(w)
			return
		}
		renderInviteConfirm(w, r, inv, token, userSub, auth.EnsureCSRF(w, r, csrfCookieName, cfg.secureCookie))
		return
	}
	consumed, err := invites.ConsumeInviteNoGrant(obdb, token, userSub)
	if err != nil {
		slog.Warn("invite invalid", "reason", "exhausted",
			"token_hash", chanlib.ShortHash(token), "user", userSub, "err", err)
		renderInviteUsed(w)
		return
	}

	target := consumed.TargetGlob

	if consumed.ChatJID != "" {
		if err := pairInvited(db, obdb, consumed, userSub); err != nil {
			slog.Error("pair invited chat; rolling back consume", "user", userSub, "jid", consumed.ChatJID, "err", err)
			restoreInvite(r.Context(), obdb, token, userSub, target)
			renderPairingFailure(w, userSub, err)
			return
		}
	}

	if !strings.HasSuffix(target, "/") {
		if perr := acl.AddACLRow(db, row, version); perr != nil {

			slog.Error("invite acl grant failed; rolling back consume",
				"user", userSub, "scope", target, "err", perr)
			if rerr := invites.RestoreInvite(obdb, token); rerr != nil {
				slog.Error("invite rollback FAILED — invite burned without grant",
					"token_hash", chanlib.ShortHash(token), "err", rerr)
			}
			renderPage(w, "Setup Failed", template.HTML(
				"<p>We couldn't finish setting up your access. Please try the invite link again.</p>"))
			return
		}
	}

	if consumed.ChatJID != "" && !strings.HasSuffix(target, "/") && routeInvited(db, consumed.ChatJID, target, userSub) {
		announceReady(db, consumed.ChatJID, target)
	}

	slog.Info("invite accepted", "token_hash", chanlib.ShortHash(token),
		"target_glob", target, "user", userSub)

	http.Redirect(w, r, "/onboard", http.StatusSeeOther)
}

// pairInvited binds the invited chat's sender to userSub. The admission row
// is approved first, so the pairing tick finds nothing to queue or refuse, and
// takes userSub last, so a failed pairing leaves userSub unadmitted.
func pairInvited(db, obdb *store.Store, inv *invites.Invite, userSub string) error {
	if err := onboarding.ApproveOnboarding(obdb, inv.ChatJID); err != nil {
		return err
	}
	if err := onboarding.Pair(db, inv.Sender, userSub); err != nil {
		return err
	}
	return onboarding.PairApprovedOnboarding(obdb, inv.ChatJID, userSub)
}

// restoreInvite returns a consumed use, with the redemption a subgroup invite
// recorded under it.
func restoreInvite(ctx context.Context, obdb *store.Store, token, userSub, target string) {
	err := invites.RestoreInvite(obdb, token)
	if r, held := latestRedemption(obdb, userSub); held && strings.HasSuffix(target, "/") {
		_, serr := invites.SpendRedemption(ctx, obdb, userSub, r)
		err = errors.Join(err, serr)
	}
	if err != nil {
		slog.Error("invite rollback FAILED", "token_hash", chanlib.ShortHash(token), "err", err)
	}
}

// routeInvited gives an unrouted invited chat its default route, and reports
// whether this call wrote it. A failure leaves the chat to /onboard, which
// routes a paired chat that has none.
func routeInvited(db *store.Store, jid, folder, userSub string) bool {
	match := chatMatch(jid)
	table, err := routes.RouteTable(db)
	if err == nil {
		if len(jidRoutes(table, jid)) > 0 {
			return false
		}
		err = insertRoute(db, match, folder, userSub, routeViaInvite)
	}
	if err != nil {
		slog.Error("route invited chat", "jid", jid, "target", folder, "err", err)
		return false
	}
	slog.Info("route added", "match", match,
		"target", folder, "sub", userSub, "via", routeViaInvite)
	return true
}

func announceReady(db *store.Store, jid, folder string) {
	if err := queueToChat(context.Background(), db, jid, "onboarding-ready",
		"Workspace "+folder+" is ready — reply here to start."); err != nil {
		slog.Error("queue ready notice", "jid", jid, "err", err)
	}
}

// queueToChat queues one platform message, which opens no engagement window.
func queueToChat(ctx context.Context, db *store.Store, jid, kind, text string) error {
	_, err := feeds.PutOutboundOnce(ctx, db, core.Message{ID: core.MsgID(kind), ChatJID: jid,
		Timestamp: time.Now().UTC(), Sender: messages.SystemSender, BotMsg: true, Content: text})
	return err
}

func renderPairingFailure(w http.ResponseWriter, userSub string, err error) {
	if errors.Is(err, onboarding.ErrPairingConflict) {
		slog.Warn("invite: identity already linked elsewhere", "sub", userSub)
		renderStatus(w, http.StatusConflict, "That chat account is already linked",
			template.HTML("<p>It belongs to a different account. Unlink it there first, then open this invite link again.</p>"))
		return
	}
	slog.Error("invite pairing", "sub", userSub, "err", err)
	renderStatus(w, http.StatusInternalServerError, "Setup Failed",
		template.HTML("<p>We couldn't finish setting up your access. Please try the invite link again.</p>"))
}

func renderInviteUsed(w http.ResponseWriter) {
	renderPage(w, "Invite Used",
		template.HTML("<p>This invite link has already been used the maximum number of times.</p>"))
}

func renderInviteConfirm(w http.ResponseWriter, r *http.Request, inv *invites.Invite, token, userSub, csrf string) {
	who := r.Header.Get("X-User-Name")
	if who == "" {
		who = userSub
	}
	var gives string
	switch parent, create := strings.CutSuffix(inv.TargetGlob, "/"); {
	case !create:
		gives = fmt.Sprintf(`gives you admin access to <code>%s</code>`, esc(inv.TargetGlob))
	case parent == "":
		gives = "lets you create a new world"
	default:
		gives = fmt.Sprintf(`lets you create a workspace under <code>%s</code>`, esc(parent))
	}
	if inv.ChatJID != "" {
		gives += fmt.Sprintf(`, and links the channel identity <code>%s</code> to your account: `+
			`<strong>anyone who controls that account will be able to act as you</strong>`, esc(inv.Sender))
	}
	renderPage(w, "Accept this invitation?", template.HTML(fmt.Sprintf(`<p>You are signed in as <strong>%s</strong>.</p>
<p>Accepting %s.</p>
<form method="POST" action="/invite/%s">
<input type="hidden" name="%s" value="%s">
<button type="submit">Accept</button>
</form>
<p class="dim">If you did not expect this invitation, close this page.</p>`,
		esc(who), gives, esc(token), auth.CSRFField, esc(csrf))))
}

func renderPage(w http.ResponseWriter, title string, body template.HTML) {
	renderStatus(w, http.StatusOK, title, body)
}

func renderStatus(w http.ResponseWriter, status int, title string, body template.HTML) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = fmt.Fprint(w, theme.Page(title, body))
}

func renderUsernamePicker(w http.ResponseWriter, currentUsername, csrf string) {
	body := fmt.Sprintf(`<p class="dim" style="margin-bottom:.8em">Pick a username for your workspace. Lowercase letters, numbers, and hyphens only.</p>
<form method="POST" action="/onboard">
<input type="hidden" name="action" value="create_world">
<input type="hidden" name="%s" value="%s">
<input name="username" placeholder="username" value="%s" required autofocus
 pattern="[a-z][a-z0-9-]{2,29}" title="3-30 chars, lowercase, starts with letter"
 style="margin-bottom:1rem">
<button type="submit" style="width:100%%">Create workspace</button>
</form>`, auth.CSRFField, html.EscapeString(csrf), html.EscapeString(currentUsername))
	renderPage(w, "Create Workspace", template.HTML(body))
}

func renderWorldPicker(w http.ResponseWriter, jid string, folders []string, csrf string) {
	var opts strings.Builder
	for i, f := range folders {
		checked := ""
		if i == 0 {
			checked = " checked"
		}
		fmt.Fprintf(&opts,
			`<label style="display:block;padding:.3rem 0">`+
				`<input type="radio" name="target" value="%s" style="width:auto;margin-right:.5rem"%s>%s</label>`,
			esc(f), checked, esc(f))
	}
	body := fmt.Sprintf(`<p class="dim" style="margin-bottom:.8em">Pick the world that should handle <span class="id">%s</span>. Messages from that chat go to the world you choose; earlier messages stay where they are.</p>
<form method="POST" action="/onboard">
<input type="hidden" name="action" value="add_route">
<input type="hidden" name="%s" value="%s">
<input type="hidden" name="match" value="%s">
%s
<button type="submit" style="width:100%%;margin-top:1rem">Route this chat</button>
</form>`, esc(jid), auth.CSRFField, esc(csrf), esc(chatMatch(jid)), opts.String())
	renderPage(w, "Choose a world", template.HTML(body))
}

func renderNoWorld(w http.ResponseWriter, jid string) {
	renderPage(w, "Nowhere to route", template.HTML(fmt.Sprintf(
		`<p><span class="id">%s</span> is linked to your account, but you don't administer any world it could go to, so it stays silent.</p>`+
			`<p class="dim">Ask an admin for an invite to a world, then open this page again.</p>`,
		html.EscapeString(jid))))
}

func renderDashboard(w http.ResponseWriter, r *http.Request, db, obdb *store.Store, userSub, username string) {

	var jidsHTML string
	if edges, err := acl.MemberEdges(db, userSub); err == nil {

		slices.SortStableFunc(edges, func(a, b acl.MembershipEdge) int {
			return strings.Compare(a.AddedAt, b.AddedAt)
		})
		for _, e := range edges {
			platform := e.Child
			if i := strings.Index(e.Child, ":"); i > 0 {
				platform = e.Child[:i]
			}

			claimed := e.AddedAt
			if len(claimed) >= 10 {
				claimed = claimed[:10]
			} else {
				claimed = ""
			}
			jidsHTML += fmt.Sprintf(
				`<tr><td><span class="dot dot-ok"></span> %s</td><td>%s</td><td class="dim">%s</td></tr>`,
				esc(platform), esc(e.Child), esc(claimed))
		}
	}
	if jidsHTML == "" {
		jidsHTML = `<tr><td colspan="3" class="empty">No linked accounts. Message the bot from any platform to link it.</td></tr>`
	}

	var groupsHTML strings.Builder
	for _, folder := range userFolders(db, userSub) {
		fmt.Fprintf(&groupsHTML,
			`<tr><td><span class="dot dot-ok"></span> %s</td></tr>`, esc(folder))
	}

	var routesHTML string
	if routes, err := routes.RouteTable(db); err == nil {

		for _, jid := range membershipJIDs(db, obdb, userSub) {
			matched := jidRoutes(routes, jid)
			targets := make([]string, 0, len(matched))
			for _, r := range matched {
				targets = append(targets, r.Target)
			}
			slices.Sort(targets)
			for _, target := range targets {
				routesHTML += fmt.Sprintf(
					`<tr><td>%s</td><td>%s</td></tr>`, esc(jid), esc(target))
			}
		}
	}
	if routesHTML == "" {
		routesHTML = `<tr><td colspan="2" class="empty">No routes configured.</td></tr>`
	}

	initial := "?"
	if len(username) > 0 {
		initial = strings.ToUpper(username[:1])
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = fmt.Fprint(w, theme.Shell(r, "Dashboard", "/dash/profile/", false, template.HTML(fmt.Sprintf(`<div class="user-header">
  <div class="user-avatar">%s</div>
  <div class="user-meta">
    <h1 class="brand">%s</h1>
    <div class="dim">%s</div>
  </div>
</div>

<div class="cols">
  <div class="section">
    <h3>Accounts</h3>
    <table><thead><tr><th>Platform</th><th>JID</th><th>Linked</th></tr></thead><tbody>%s</tbody></table>
  </div>
  <div class="section">
    <h3>Groups</h3>
    <table><thead><tr><th>Folder</th></tr></thead><tbody>%s</tbody></table>
  </div>
  <div class="section card-full">
    <h3>Routing</h3>
    <table><thead><tr><th>From</th><th>To</th></tr></thead><tbody>%s</tbody></table>
  </div>
</div>`,
		esc(initial), esc(username), esc(userSub),
		jidsHTML, groupsHTML.String(), routesHTML))))
}

func userFolders(db *store.Store, sub string) []string {
	folders, err := auth.UserScopes(db, sub)
	if err != nil {
		slog.Error("userFolders read policy", "sub", sub, "err", err)
		return nil
	}
	return folders
}

// mayAdminRoute reports whether sub holds `admin` on the folder a route target
// names, deny rows included.
func mayAdminRoute(db *store.Store, sub, target string) bool {
	return auth.Authorize(db, auth.Caller{Principal: sub}, "admin",
		core.ParseRouteTarget(target).Folder, nil)
}

func handleDeleteRoute(w http.ResponseWriter, r *http.Request,
	db *store.Store, sub string) {
	id, err := strconv.ParseInt(r.FormValue("route_id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid route_id", http.StatusBadRequest)
		return
	}

	route, ok, err := routes.RouteByID(db, id)
	if errors.Is(err, routes.ErrRouteIDAmbiguous) {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if err != nil {
		slog.Error("route lookup", "id", id, "sub", sub, "err", err)
		http.Error(w, "lookup failed", http.StatusInternalServerError)
		return
	}
	if !ok {
		http.Error(w, "route not found", http.StatusNotFound)
		return
	}
	if !mayAdminRoute(db, sub, route.Target) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	if err := deleteRoute(r.Context(), db, id); err != nil {
		slog.Error("route delete", "id", id, "sub", sub, "err", err)
		http.Error(w, "delete failed", http.StatusInternalServerError)
		return
	}
	slog.Info("route deleted", "id", id, "sub", sub)
	http.Redirect(w, r, "/onboard", http.StatusSeeOther)
}

var matchRe = regexp.MustCompile(`\A(platform=[a-z0-9_-]+ )?[A-Za-z0-9_.:=@/-]+\z`)

func userOwnsMatch(db, obdb *store.Store, sub, match string) bool {
	return slices.ContainsFunc(membershipJIDs(db, obdb, sub), func(jid string) bool { return match == chatMatch(jid) })
}

const (
	routeViaPicker    = "picker"
	routeViaSoleWorld = "sole_world"
	routeViaInvite    = "invite"
)

func insertRoute(db *store.Store, match, target, sub, via string) error {
	ctx := context.Background()
	ws := &store.WriteSet{}
	_, err := routes.PutRouteInto(ctx, db, ws, core.Route{Seq: 0, Match: match, Target: target}, sub, via, fmt.Errorf("route %s → %s was created under this call", match, target))
	if err != nil {
		return err
	}
	return db.Apply(ctx, ws)
}

func deleteRoute(ctx context.Context, st *store.Store, id int64) error {
	ws := &store.WriteSet{}
	found, err := routes.DeleteRouteInto(ctx, st, ws, id, fmt.Errorf("route %d was removed under this call", id))
	if err != nil || !found {
		return err
	}
	return st.Apply(ctx, ws)
}

func handleAddRoute(w http.ResponseWriter, r *http.Request,
	db, obdb *store.Store, sub string) {
	match := strings.TrimSpace(r.FormValue("match"))
	target := strings.TrimSpace(r.FormValue("target"))
	if match == "" || target == "" {
		http.Error(w, "match and target required", http.StatusBadRequest)
		return
	}
	if len(match) > 256 || len(target) > 256 {
		http.Error(w, "match or target too long", http.StatusBadRequest)
		return
	}
	if !matchRe.MatchString(match) {
		http.Error(w, "invalid match characters", http.StatusBadRequest)
		return
	}
	if !mayAdminRoute(db, sub, target) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if !auth.IsOperatorSub(db, sub) && !userOwnsMatch(db, obdb, sub, match) {
		http.Error(w, "forbidden: match does not reference a linked account",
			http.StatusForbidden)
		return
	}

	if err := insertRoute(db, match, target, sub, routeViaPicker); err != nil {
		slog.Error("add route", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	slog.Info("route added", "match", match, "target", target, "sub", sub,
		"via", routeViaPicker)
	http.Redirect(w, r, "/onboard", http.StatusSeeOther)
}
