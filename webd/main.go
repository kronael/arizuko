package main

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/obs"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

type config struct {
	listenAddr     string
	listenURL      string
	routerURL      string
	proxydURL      string
	authdURL       string // soak: dual-accept ES256 bearers alongside HMAC; unset → HMAC-only
	rateHookPerMin int    // per-token req/min ceiling for hook: JIDs
	rateWebPerMin  int    // per-token req/min ceiling for web: JIDs
	anonDosRPM     int    // per-client-IP req/min ceiling for anonymous route-token callers
	assistant      string // the instance's name, on the rail and as the page title
	accent         string // DASH_ACCENT_COLOR, the dash's accent override
	mediaEnabled   bool   // MEDIA_ENABLED: the chat page takes attachments
	mediaMaxBytes  int64  // MEDIA_MAX_FILE_BYTES: the largest attachment
}

func loadConfig() config {
	_, err := core.LoadConfig()
	if err != nil {
		slog.Error("load config", "err", err)
		os.Exit(1)
	}
	return config{
		listenAddr:     core.EnvOr("WEBD_LISTEN", ":8080"),
		listenURL:      core.EnvOr("WEBD_URL", "http://webd:8080"),
		routerURL:      core.EnvOr("ROUTER_URL", "http://routd:8080"),
		proxydURL:      core.EnvOr("PROXYD_URL", "http://proxyd:8080"),
		authdURL:       strings.TrimRight(os.Getenv("AUTHD_URL"), "/"),
		rateHookPerMin: core.EnvInt("WEBHOOK_RATE_HOOK", 60),
		rateWebPerMin:  core.EnvInt("WEBHOOK_RATE_WEB", 20),
		anonDosRPM:     core.EnvInt("CHAT_ANON_DOS_RPM", 120),
		assistant:      core.EnvOr("ASSISTANT_NAME", core.DefaultAssistantName),
		accent:         os.Getenv("DASH_ACCENT_COLOR"),
		mediaEnabled:   core.EnvOr("MEDIA_ENABLED", "false") == "true",
		mediaMaxBytes:  int64(core.EnvInt("MEDIA_MAX_FILE_BYTES", core.DefaultMediaMaxBytes)),
	}
}

func main() {
	defer obs.Setup("webd", os.Getenv("ARIZUKO_INSTANCE"))()
	defer obs.SetupTraces("webd", os.Getenv("ARIZUKO_INSTANCE"))()

	cfg := loadConfig()

	// routd.db owns groups/messages/turn_results/route_tokens in the split topology,
	// plus audit_log (routd migration 0016). webd reads those for route-token
	// resolution + history and writes its audit rows there — one store, no
	// messages.db straddle (webd owns no DB; split write-discipline).
	//
	// store.OpenOwner is the door: it dials routd's tables on the instance's
	// store server.
	stRoutd, err := store.OpenOwner(schema.OwnerRoutd)
	if err != nil {
		slog.Error("open routd's store", "err", err)
		os.Exit(1)
	}
	defer func() { _ = stRoutd.Close() }()

	// audit_log lives in routd.db (its owner, routd migration 0016) — not the
	// frozen messages.db.
	audit.Init(stRoutd.Obj(), os.Getenv("ARIZUKO_INSTANCE"))
	audit.Emit(context.Background(), audit.Event{
		Category: audit.CategorySystem,
		Action:   "daemon.start",
		Actor:    "system",
		Surface:  audit.SurfaceREST,
		Resource: "daemons/webd",
		Outcome:  audit.OutcomeOK,
		ParamsSummary: map[string]any{
			"addr": cfg.listenAddr,
		},
	})

	ctx, cancel := signal.NotifyContext(context.Background(),
		syscall.SIGTERM, syscall.SIGINT)
	defer cancel()

	// Soak (authd/README.md): when AUTHD_URL is set, build a JWKs KeySet so
	// requireUser/-Folder additionally accept an authd-minted ES256 bearer
	// alongside the live HMAC X-User-Sig. Unset → nil KeySet → HMAC-only,
	// exactly as before.
	var ks *auth.KeySet
	if cfg.authdURL != "" {
		var kerr error
		if ks, kerr = auth.FetchKeys(ctx, cfg.authdURL); kerr != nil {
			slog.Error("fetch authd keys", "err", kerr)
			os.Exit(1)
		}
	}

	// webd presents a service:webd ES256 bearer for both faces: to proxyd's
	// /v1/proxyd_routes resource (channel proof for the X-User-* it forwards) AND to
	// routd's register + side calls (the service token IS the register credential
	// — HMAC retire step 5). Exchanged from AUTHD_SERVICE_KEY at AUTHD_URL (same
	// pattern as the channel adapters). Unset (local dev) → svc nil → no bearer;
	// proxyd/routd's no-JWKS gates are open.
	var svc *auth.TokenSource
	if serviceKey := os.Getenv("AUTHD_SERVICE_KEY"); cfg.authdURL != "" && serviceKey != "" {
		name := core.EnvOr("AUTHD_SERVICE_NAME", "webd")
		var serr error
		if svc, serr = auth.ServiceToken(cfg.authdURL, name, serviceKey); serr != nil {
			slog.Error("build webd service token", "err", serr)
			os.Exit(1)
		}
	}

	senderSecret = []byte(os.Getenv("AUTHD_SERVICE_KEY"))

	hub := newHub()

	rc := chanlib.NewRouterClient(cfg.routerURL)
	if svc != nil {
		rc.SetServiceToken(svc.Token)
	}
	_, err = rc.Register("web", cfg.listenURL,
		[]string{"web:"}, webCaps,
	)
	if err != nil {
		slog.Error("router registration failed", "err", err)
		os.Exit(1)
	}
	slog.Info("registered with router", "url", cfg.routerURL)
	// routd auto-deregisters a channel after 3 failed health probes, and inbound
	// keeps working while outbound silently fails — so `web` must heartbeat like
	// every other adapter, not register once and hope.
	go rc.Heartbeat(ctx)

	ln, err := net.Listen("tcp", cfg.listenAddr)
	if err != nil {
		slog.Error("listen failed", "addr", cfg.listenAddr, "err", err)
		os.Exit(1)
	}
	slog.Info("webd starting", "addr", cfg.listenAddr)

	srv := &http.Server{Handler: newServer(cfg, stRoutd, hub, rc, ks, svc).handler()}
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			slog.Error("serve failed", "addr", cfg.listenAddr, "err", err)
		}
	}()

	<-ctx.Done()
	slog.Info("shutting down")
	if err := rc.Deregister(); err != nil {
		slog.Warn("deregister failed; routd holds the channel until it expires", "err", err)
	}
	_ = srv.Close()
}
