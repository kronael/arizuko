// Command runed runs each turn on the instance's selected substrate. It verifies
// callers against authd's JWKs and relays the guest MCP socket to routd.
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/obs"
	"github.com/kronael/arizuko/resreg"
	"github.com/kronael/arizuko/runed"
)

// spawnRetention is how long a finished run stays queryable. It is the bound
// that keeps runed's one spawns partition a window rather than an archive
// (runed/runstore/spawns.go), so it is stated where the sweep that applies it
// lives.
const spawnRetention = 7 * 24 * time.Hour

// turnDirGrace is how long a turn dir nobody has written to is left alone: far
// longer than the gap between its creation and the claim of its run.
const turnDirGrace = time.Hour

// newRunedMux includes discovery and optional metrics in runed's HTTP surface.
func newRunedMux(srv *runed.Server) *http.ServeMux {
	mux := srv.Handler()
	mux.HandleFunc("GET /openapi.json", resreg.OpenAPIHandler("runed", mux))
	if obs.MetricsEnabled() {
		mux.Handle("GET /metrics", obs.MetricsHandler())
	}
	return mux
}

func main() {
	// runed re-execs itself as one turn's relay: it must answer before any
	// daemon setup runs.
	if code, relay := runed.GVisorRelayMain(); relay {
		os.Exit(code)
	}
	defer obs.Setup("runed", os.Getenv("ARIZUKO_INSTANCE"))()
	defer obs.SetupTraces("runed", os.Getenv("ARIZUKO_INSTANCE"))()

	cfg, err := core.LoadConfig()
	if err != nil {
		slog.Error("load config", "err", err)
		os.Exit(1)
	}
	folders := &groupfolder.Resolver{GroupsDir: cfg.GroupsDir, IpcDir: cfg.IpcDir}
	runtime, sub, err := runed.NewRuntime(cfg, folders)
	if err != nil {
		slog.Error("substrate", "err", err)
		os.Exit(1)
	}
	slog.Info("substrate", "backend", sub.Backend, "egress", sub.Egress)
	go runed.HealWebSlots(cfg.WebDir)
	// Without a model gateway, the operator's model credentials enter each
	// guest. Guest processes can read those credentials from the shell and /proc.
	if runed.SpawnHoldsModelCredential(cfg) {
		slog.Warn("no model gateway: the operator model credential enters every agent container " +
			"and is readable from the agent's shell and /proc; set MODEL_GATEWAY_URL " +
			"(the litellm package, SECURITY.md) to withhold it")
	}
	listenAddr := core.EnvOr("LISTEN_ADDR", ":8080")
	authdURL := os.Getenv("AUTHD_URL")
	runTTL := core.RunTimeout()

	// runed.Open is the door: it dials the instance's store server and makes
	// runed's entities there.
	db, err := runed.Open()
	if err != nil {
		slog.Error("open runed's store", "err", err)
		os.Exit(1)
	}
	// runed's audit sink is its OWN record — each daemon owns its own audit_log;
	// correlation across them is turn_id, not a shared table (audit/README.md). Init
	// takes whichever handle runed was opened over, so the sink follows.
	audit.Init(db.Obj(), os.Getenv("ARIZUKO_INSTANCE"))
	if n, err := db.ExpireOrphans(context.Background()); err != nil {
		slog.Error("expire orphan spawns", "err", err)
	} else if n > 0 {
		slog.Warn("runed: expired orphan spawns from prior run", "count", n)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go audit.PruneLoop(ctx, db.Obj())

	// Verifier: offline-verify callers (routd / operator / agent) against
	// authd's JWKs. runed holds no signing key (runed/README.md § Dependencies).
	var verify runed.Verifier
	// dashKeys arms the /dash/runed/ operator gate from the SAME keyset the /v1
	// verifier uses; nil (no AUTHD_URL) leaves the dashboard open in local dev.
	var dashKeys *auth.KeySet
	if authdURL != "" {
		ks, kerr := auth.FetchKeys(ctx, authdURL)
		if kerr != nil {
			slog.Error("fetch authd keys", "err", kerr)
			os.Exit(1)
		}
		verify = keysetVerifier{ks: ks}
		dashKeys = ks
	}

	mgr := runed.NewManager(db, runtime, runed.ManagerConfig{
		RunTTL:  runTTL,
		Cfg:     cfg,
		Folders: folders,
	})

	// Hourly GC of aged spawns and ownerless turn dirs. The RETENTION is this policy's, not the
	// store's: spawns lives in one partition and this sweep is what keeps it a
	// window rather than an archive (runed/runstore/spawns.go).
	go func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				n, err := db.DropSpawnsBefore(ctx, time.Now().Add(-spawnRetention))
				if err != nil {
					slog.Error("runed: sweep aged spawns", "err", err)
				} else if n > 0 {
					slog.Info("runed: swept aged spawns", "count", n)
				}
				n, err = mgr.SweepTurnDirs(ctx, time.Now().Add(-turnDirGrace))
				if err != nil {
					slog.Error("runed: sweep orphan turn dirs", "err", err)
				} else if n > 0 {
					slog.Info("runed: swept orphan turn dirs", "count", n)
				}
			}
		}
	}()

	srv := runed.NewServer(mgr, verify)
	srv.SetDashKeySet(dashKeys)
	srv.SetSubstrate(sub)
	mux := newRunedMux(srv)

	httpd := &http.Server{Addr: listenAddr, Handler: obs.HTTPMiddleware("runed")(mux)}
	// Register the signal handler BEFORE the listener accepts: a SIGTERM in
	// between takes Go's default disposition and kills the process, so the
	// Shutdown below never runs (BUGS L127).
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	go func() {
		slog.Info("runed started", "addr", listenAddr)
		if err := httpd.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("http server", "err", err)
			os.Exit(1)
		}
	}()

	<-stop
	// Shutdown stops new requests and waits for active handlers up to the grace
	// period. Agent runs retain the request context through Manager.spawn.
	// If that context ends, the runtime stops the sandbox and Run reaps it.
	grace := core.DurOr("RUNED_SHUTDOWN_GRACE", runTTL)
	active, countErr := db.LiveSpawnCount(context.Background())
	if countErr != nil {
		slog.Error("runed: count in-flight runs", "err", countErr)
	}
	slog.Info("runed stopping (detaching in-flight runs)", "grace", grace, "in_flight", active)
	sctx, scancel := context.WithTimeout(context.Background(), grace)
	defer scancel()
	_ = httpd.Shutdown(sctx)
	cancel() // stop the GC goroutine only — after handlers have drained.
}

// keysetVerifier adapts auth.FetchKeys → runed.Verifier (offline verify).
type keysetVerifier struct{ ks *auth.KeySet }

func (v keysetVerifier) Verify(r *http.Request) (sub string, scope []string, folder string, err error) {
	s, verr := auth.VerifyHTTP(r, v.ks)
	if verr != nil {
		return "", nil, "", verr
	}
	return s.Sub, s.Scope, s.Extra["arz/folder"], nil
}
