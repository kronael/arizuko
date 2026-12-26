package chanlib

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/obs"
	"github.com/kronael/arizuko/settings"
)

type RunOpts struct {
	Name       string
	RouterURL  string
	ListenAddr string
	ListenURL  string
	Prefixes   []string
	Caps       map[string]bool
	// Configure sets Prefixes and Start from the settings lookup or reports a safe status.
	Configure func(context.Context, func(string) string, *RunOpts) string
	Start     func(ctx context.Context, rc *RouterClient) (http.Handler, func(), error)
}

const (
	NotConnected        = "not connected"
	platformUnavailable = "platform unavailable"
)

func CredentialStatus(err error) string {
	if errors.Is(err, settings.ErrInvalid) {
		return "credential refused"
	}
	return platformUnavailable
}

type adapterHTTP struct {
	handler http.Handler
	status  string
	applied *settings.Applied
}

// Run binds the adapter's HTTP server before it starts a platform worker.
func Run(opts RunOpts) {
	os.Exit(runAdapter(opts))
}

func runAdapter(opts RunOpts) int {
	defer obs.Setup(opts.Name, os.Getenv("ARIZUKO_INSTANCE"))()
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer cancel()
	ln, err := net.Listen("tcp", opts.ListenAddr)
	if err != nil {
		slog.Error("adapter listen failed", "err", err)
		return 1
	}
	return serveAdapter(ctx, opts, ln)
}

func serveAdapter(parent context.Context, opts RunOpts, ln net.Listener) int {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	authdURL, svcKey := os.Getenv("AUTHD_URL"), os.Getenv("AUTHD_SERVICE_KEY")
	principal := core.EnvOr("AUTHD_SERVICE_NAME", opts.Name)
	service := settings.RuntimeService(principal, opts.ListenURL)
	dashPath := "/dash/" + service + "/"
	managed := opts.Configure != nil
	name := opts.Name
	var state atomic.Pointer[adapterHTTP]
	state.Store(&adapterHTTP{status: "waiting for authd"})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		current := state.Load()
		if managed && r.URL.Path == settings.AppliedPath && r.Method == http.MethodGet {
			current.applied.Handler(AuthdKeys())(w, r)
			return
		}
		if current.handler != nil {
			current.handler.ServeHTTP(w, r)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == dashPath:
			renderAdapterDash(w, r, name, nil, nil, current.status, 0, service, AuthdKeys())
		case r.Method == http.MethodGet && r.URL.Path == "/health":
			writeAdapterHealth(w, name, nil, current.status, 0, 0)
		default:
			WriteErr(w, http.StatusServiceUnavailable, current.status)
		}
	})}
	failed := make(chan struct{})
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("adapter HTTP server failed", "err", err)
			close(failed)
			cancel()
		}
	}()
	defer func() {
		drain, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		if err := srv.Shutdown(drain); err != nil {
			slog.Warn("adapter HTTP shutdown failed")
		}
	}()

	src, err := auth.ServiceToken(authdURL, principal, svcKey)
	if err != nil {
		slog.Error("adapter service identity is incomplete")
		return 1
	}
	rc := NewRouterClient(opts.RouterURL)
	rc.SetServiceToken(src.Token)
	changed := make(chan struct{})
	var applied *settings.Applied
	update := func(status string) {
		state.Store(&adapterHTTP{status: status, applied: applied})
	}
	status := ""
	if managed {
		runtime, ok := settings.WaitRuntime(ctx, authdURL, service, src.Token)
		if ok {
			lookup, view := runtime.Resolve(service, os.LookupEnv)
			applied = &view
			watchDone := make(chan struct{})
			go func() {
				defer close(watchDone)
				if runtime.Watch(ctx, authdURL, service, src.Token) {
					close(changed)
					cancel()
				}
			}()
			defer func() {
				cancel()
				<-watchDone
			}()
			status, _ = waitFor(ctx, func() (string, error) {
				status := opts.Configure(ctx, lookup, &opts)
				update(status)
				if status == platformUnavailable {
					return status, settings.ErrUnavailable
				}
				return status, nil
			})
		}
	}

	if ctx.Err() == nil && status == "" {
		update("waiting for routd")
		deadline := routerTimeout
		if managed {
			deadline = 5 * time.Second
		}
		register := func() (string, error) {
			attempt, stop := context.WithTimeout(ctx, deadline)
			defer stop()
			rc.registerMu.Lock()
			defer rc.registerMu.Unlock()
			return rc.register(attempt, opts.Name, opts.ListenURL, opts.Prefixes, opts.Caps)
		}
		deregister := func() {
			drain, stop := context.WithTimeout(context.Background(), 5*time.Second)
			defer stop()
			if err := rc.deregister(drain); err != nil {
				slog.Warn("adapter deregistration failed")
			}
		}
		var handler http.Handler
		var stop func()
		start := func() (bool, error) {
			if _, err := register(); err != nil {
				update("waiting for routd")
				return false, err
			}
			if ctx.Err() != nil {
				deregister()
				return false, ctx.Err()
			}
			var err error
			handler, stop, err = opts.Start(ctx, rc)
			if err == nil {
				return true, nil
			}
			deregister()
			if stop != nil {
				stop()
			}
			if errors.Is(err, settings.ErrInvalid) && managed {
				update("credential refused")
				return false, nil
			}
			if errors.Is(err, settings.ErrUnavailable) {
				update(platformUnavailable)
			} else {
				update("waiting to retry adapter startup")
			}
			return false, err
		}
		var started bool
		if managed {
			started, _ = waitFor(ctx, start)
		} else {
			started, err = start()
			if err != nil && ctx.Err() == nil {
				slog.Error("adapter start failed")
				return 1
			}
		}
		if started {
			defer deregister()
			if stop != nil {
				defer stop()
			}
			state.Store(&adapterHTTP{handler: handler, applied: applied})
			heartbeatDone := make(chan struct{})
			go func() {
				defer close(heartbeatDone)
				rc.Heartbeat(ctx)
			}()
			defer func() { <-heartbeatDone }()
		}
	}

	<-ctx.Done()
	update("shutting down")
	if parent.Err() != nil {
		return 0
	}
	select {
	case <-changed:
		slog.Info("settings revision changed", "service", service)
	case <-failed:
	}
	return 1
}

func waitFor[T any](ctx context.Context, attempt func() (T, error)) (T, bool) {
	for backoff := time.Second; ctx.Err() == nil; backoff = min(backoff*2, 15*time.Second) {
		value, err := attempt()
		if err == nil {
			return value, true
		}
		select {
		case <-ctx.Done():
		case <-time.After(backoff):
		}
	}
	var zero T
	return zero, false
}
