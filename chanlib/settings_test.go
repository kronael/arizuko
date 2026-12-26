package chanlib

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/settings"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

func TestManagedAdapterLifecycle(t *testing.T) {
	const canary = "settings-test-secret"
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	var revision atomic.Int64
	var authdReady, routerReady, storeReady atomic.Bool
	var registered, deregistered, started, drained atomic.Int64
	authd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/service-token":
			_, _ = fmt.Fprint(w, `{"token":"test-service-bearer"}`)
		case "/internal/daemon_settings/slakd-second":
			if !authdReady.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			current := revision.Load()
			w.Header().Set(settings.RevisionHeader, fmt.Sprint(current))
			if r.Method == http.MethodHead {
				return
			}
			overrides := map[string]string{}
			if current == 1 {
				overrides["SLACK_BOT_TOKEN"] = "refused"
			}
			if current >= 2 {
				overrides["SLACK_BOT_TOKEN"] = canary
			}
			_ = json.NewEncoder(w).Encode(settings.Runtime{Revision: uint64(current), Overrides: overrides})
		default:
			t.Error("unexpected authd request")
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer authd.Close()
	router := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !routerReady.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		switch r.URL.Path {
		case "/v1/channels/register":
			registered.Add(1)
		case "/v1/channels/deregister":
			deregistered.Add(1)
		default:
			t.Error("unexpected routd request")
		}
		_, _ = fmt.Fprint(w, `{"ok":true,"token":"channel-bearer"}`)
	}))
	defer router.Close()
	storeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/x-amz-json-1.0")
		if !storeReady.Load() {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprint(w, `{"__type":"ResourceNotFoundException"}`)
			return
		}
		_, _ = fmt.Fprint(w, `{"Items":[]}`)
	}))
	defer storeServer.Close()
	t.Setenv("DYNAMODB_URL", storeServer.URL)
	t.Setenv("AWS_REGION", "us-east-1")
	t.Setenv("AWS_ACCESS_KEY_ID", "test-store-id")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test-store-key")
	t.Setenv("AUTHD_URL", authd.URL)
	t.Setenv("AUTHD_SERVICE_NAME", "slakd")
	t.Setenv("AUTHD_SERVICE_KEY", "test-service-key")
	t.Setenv("SLACK_BOT_TOKEN", "")
	opts := RunOpts{Name: "second", RouterURL: router.URL, ListenURL: "http://slakd-second:8080",
		Configure: func(_ context.Context, lookup func(string) string, opts *RunOpts) string {
			switch lookup("SLACK_BOT_TOKEN") {
			case "":
				return NotConnected
			case canary:
				opts.Start = func(context.Context, *RouterClient) (http.Handler, func(), error) {
					started.Add(1)
					stop := func() { drained.Add(1) }
					if _, err := store.OpenOwner(schema.OwnerRoutd); err != nil {
						return nil, stop, err
					}
					return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
						WriteJSON(w, map[string]string{"status": "ok"})
					}), stop, nil
				}
				return ""
			default:
				return "credential refused"
			}
		}}
	client := &http.Client{Timeout: time.Second}
	boot := func() (string, context.CancelFunc, <-chan int) {
		t.Helper()
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		exit := make(chan int, 1)
		go func() { exit <- serveAdapter(ctx, opts, listener) }()
		t.Cleanup(cancel)
		return "http://" + listener.Addr().String(), cancel, exit
	}
	wait := func(base string, code int, status string) {
		t.Helper()
		// One stalled store request takes 30 seconds before the client tries again.
		deadline := time.Now().Add(75 * time.Second)
		last := ""
		for time.Now().Before(deadline) {
			resp, err := client.Get(base + "/health")
			if err == nil {
				var health struct{ Status string }
				err := json.NewDecoder(resp.Body).Decode(&health)
				_ = resp.Body.Close()
				last = fmt.Sprint(resp.StatusCode, " ", health.Status)
				if err == nil && resp.StatusCode == code && health.Status == status {
					return
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("health is %q, want %q\n%s", last, status, logs.String())
	}
	expectExit := func(exit <-chan int, want int) {
		t.Helper()
		select {
		case got := <-exit:
			if got != want {
				t.Fatalf("exit %d, want %d", got, want)
			}
		case <-time.After(45 * time.Second):
			t.Fatal("adapter did not exit")
		}
	}
	base, _, exit := boot()
	wait(base, 503, "waiting for authd")
	authdReady.Store(true)
	wait(base, 200, NotConnected)
	resp, err := client.Post(base+"/slack/events", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 503 || registered.Load() != 0 || started.Load() != 0 {
		t.Fatal("idle adapter accepted a webhook, registered, or started")
	}
	revision.Store(1)
	expectExit(exit, 1)

	base, cancel, exit := boot()
	wait(base, 503, "credential refused")
	revision.Store(2)
	expectExit(exit, 1)
	cancel()
	if registered.Load() != 0 || started.Load() != 0 {
		t.Fatal("refused adapter registered or started")
	}

	base, _, exit = boot()
	wait(base, 503, "waiting for routd")
	routerReady.Store(true)
	wait(base, 503, "waiting to retry adapter startup")
	if deregistered.Load() != 1 || drained.Load() != 1 {
		t.Fatal("failed start did not deregister and stop")
	}
	storeReady.Store(true)
	wait(base, 200, "ok")
	revision.Store(3)
	expectExit(exit, 1)
	if registered.Load() != 2 || deregistered.Load() != 2 || started.Load() != 2 || drained.Load() != 2 {
		t.Fatal("adapter did not retry and drain")
	}
	base, cancel, exit = boot()
	wait(base, 200, "ok")
	cancel()
	expectExit(exit, 0)
	if strings.Contains(logs.String(), canary) || os.Getenv("SLACK_BOT_TOKEN") != "" {
		t.Fatal("stored credential reached the logs or process environment")
	}
}

func TestAppliedSettingsRequiresDashd(t *testing.T) {
	key, err := auth.NewSigningKey("settings")
	if err != nil {
		t.Fatal(err)
	}
	keys := auth.NewKeySet(map[string]*ecdsa.PublicKey{key.Kid: &key.Priv.PublicKey})
	const canary = "settings-test-secret"
	_, view := (settings.Runtime{Revision: 7, Overrides: map[string]string{
		"EMAIL_PASSWORD": canary,
	}}).Resolve("emaid", os.LookupEnv)
	for _, tc := range []struct {
		caller string
		code   int
	}{
		{"", 401},
		{"service:routd", 401},
		{"service:dashd", 200},
	} {
		r := httptest.NewRequest(http.MethodGet, settings.AppliedPath, nil)
		if tc.caller != "" {
			bearer, err := key.Sign(auth.TokenClaims{Sub: tc.caller, Typ: "service"}, time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		w := httptest.NewRecorder()
		view.Handler(keys)(w, r)
		if w.Code != tc.code || strings.Contains(w.Body.String(), canary) || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("unsafe or unexpected applied response for %q", tc.caller)
		}
		if tc.code == 200 && !strings.Contains(w.Body.String(), `"revision":7`) {
			t.Fatal("applied revision was not reported")
		}
	}
}

func TestManagedAdapterSIGTERMExitsCleanly(t *testing.T) {
	authd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/service-token" {
			_, _ = fmt.Fprint(w, `{"token":"test-service-bearer"}`)
			return
		}
		_, _ = fmt.Fprint(w, `{"revision":0,"overrides":{}}`)
	}))
	defer authd.Close()
	t.Setenv("AUTHD_URL", authd.URL)
	t.Setenv("AUTHD_SERVICE_NAME", "teled")
	t.Setenv("AUTHD_SERVICE_KEY", "test-service-key")
	ready := make(chan struct{})
	exit := make(chan int, 1)
	go func() {
		exit <- runAdapter(RunOpts{Name: "telegram", ListenAddr: "127.0.0.1:0",
			Configure: func(context.Context, func(string) string, *RunOpts) string {
				close(ready)
				return NotConnected
			}})
	}()
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("adapter did not reach idle")
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-exit:
		if code != 0 {
			t.Fatalf("SIGTERM exited with %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("adapter did not exit on SIGTERM")
	}
}
