package settings

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/kronael/arizuko/auth"
)

const AppliedPath = "/internal/daemon_settings/applied"

const RevisionHeader = "X-Settings-Revision"

type Applied struct {
	Revision uint64 `json:"revision"`
	Keys     []View `json:"keys"`
}

type Runtime struct {
	Revision  uint64            `json:"revision"`
	Overrides map[string]string `json:"overrides"`
}

// RuntimeService reads the Compose hostname from the adapter's advertised URL.
func RuntimeService(principal, listenURL string) string {
	address, err := url.Parse(listenURL)
	if err == nil && ServiceKind(address.Hostname()) == principal {
		return address.Hostname()
	}
	return principal
}

func (runtime Runtime) Resolve(service string, env func(string) (string, bool)) (func(string) string, Applied) {
	values := map[string]string{}
	applied := Applied{Revision: runtime.Revision}
	for _, def := range Definitions(service) {
		value, source := def.Default, "default"
		if v, ok := runtime.Overrides[def.Key]; ok {
			value, source = v, "stored"
		} else if v, ok := env(def.Key); ok {
			value, source = v, ".env"
		}
		if source != "default" && def.env != nil {
			if parsed, ok := def.env(value); ok {
				value = parsed
			} else if source == ".env" {
				value, source = def.Default, "default"
			}
		}
		values[def.Key] = value
		if def.Secret {
			if value == "" {
				value = "not set"
			} else {
				value = "set"
			}
		}
		applied.Keys = append(applied.Keys, View{Service: service, Key: def.Key, Value: value,
			Source: source, Secret: def.Secret, Help: def.Help})
	}
	return func(key string) string { return values[key] }, applied
}

var errRuntimeUnavailable = errors.New("authd settings unavailable")

func ReadRuntime(ctx context.Context, base, service string, token func(context.Context) (string, error)) (Runtime, error) {
	return readRuntime(ctx, http.MethodGet, base, service, token)
}

func readRuntime(ctx context.Context, method, base, service string, token func(context.Context) (string, error)) (Runtime, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	bearer, err := token(ctx)
	if err != nil || bearer == "" {
		return Runtime{}, errRuntimeUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(base, "/")+"/internal/daemon_settings/"+url.PathEscape(service), nil)
	if err != nil {
		return Runtime{}, errRuntimeUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	resp, err := platformClient.Do(req)
	if err != nil {
		return Runtime{}, errRuntimeUnavailable
	}
	defer resp.Body.Close() //nolint:errcheck // response is read-only
	if resp.StatusCode != http.StatusOK {
		return Runtime{}, errRuntimeUnavailable
	}
	var runtime Runtime
	if method == http.MethodHead {
		runtime.Revision, err = strconv.ParseUint(resp.Header.Get(RevisionHeader), 10, 64)
	} else {
		err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&runtime)
		if runtime.Overrides == nil {
			return Runtime{}, errRuntimeUnavailable
		}
	}
	if err != nil {
		return Runtime{}, errRuntimeUnavailable
	}
	return runtime, nil
}

// Watch returns true after the first changed revision.
func (runtime Runtime) Watch(ctx context.Context, base, service string, token func(context.Context) (string, error)) bool {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	outage := false
	for {
		select {
		case <-ctx.Done():
			return false
		case <-ticker.C:
		}
		current, err := readRuntime(ctx, http.MethodHead, base, service, token)
		if err != nil {
			if !outage && ctx.Err() == nil {
				slog.Warn("settings revision check failed", "service", service)
			}
			outage = true
			continue
		}
		outage = false
		if current.Revision != runtime.Revision {
			return true
		}
	}
}

// WaitRuntime waits for the service snapshot until ctx ends. An unwired local
// daemon uses its startup environment.
func WaitRuntime(ctx context.Context, base, service string, token func(context.Context) (string, error)) (Runtime, bool) {
	if base == "" && token == nil {
		return Runtime{}, true
	}
	for backoff := time.Second; ctx.Err() == nil; backoff = min(backoff*2, 15*time.Second) {
		runtime, err := ReadRuntime(ctx, base, service, token)
		if err == nil {
			return runtime, true
		}
		select {
		case <-ctx.Done():
		case <-time.After(backoff):
		}
	}
	return Runtime{}, false
}

// Changed closes when authd reports a revision change.
func (runtime Runtime) Changed(ctx context.Context, base, service string, token func(context.Context) (string, error)) <-chan struct{} {
	if token == nil {
		return nil
	}
	changed := make(chan struct{})
	go func() {
		if runtime.Watch(ctx, base, service, token) {
			close(changed)
		}
	}()
	return changed
}

func (view *Applied) Handler(keys *auth.KeySet) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if keys == nil {
			http.Error(w, "invalid service token", http.StatusUnauthorized)
			return
		}
		sub, err := auth.VerifyHTTP(r, keys)
		if err != nil || sub.Typ != "service" || sub.Sub != "service:dashd" {
			http.Error(w, "invalid service token", http.StatusUnauthorized)
			return
		}
		if view == nil {
			http.Error(w, "settings unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		// The browser can disconnect before the response is complete.
		_ = json.NewEncoder(w).Encode(view)
	}
}

func LoadRuntime(ctx context.Context, base, service, key string) (Runtime, func(context.Context) (string, error), error) {
	if base == "" && key == "" {
		return Runtime{}, nil, nil
	}
	src, err := auth.ServiceToken(base, service, key)
	if err != nil {
		return Runtime{}, nil, errRuntimeUnavailable
	}
	runtime, ok := WaitRuntime(ctx, base, service, src.Token)
	if !ok {
		return Runtime{}, nil, ctx.Err()
	}
	return runtime, src.Token, nil
}
