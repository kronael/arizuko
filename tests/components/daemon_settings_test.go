package components

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/objstore/dynstore/dyntest"
	"github.com/kronael/arizuko/settings"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

func TestDaemonSettingsFlow(t *testing.T) {
	const base = "101:settings_base_canary"
	const variant = "202:settings_variant_canary"
	const refused = "303:settings_refused_canary"
	const host = "api.telegram.org"

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	t.Cleanup(cancel)
	if err := dyntest.Setup(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(dyntest.Shutdown)
	dir := t.TempDir()
	build := exec.CommandContext(ctx, "go", "build", "-o", dir+"/", "./authd", "./teled", "./cmd/arizuko")
	build.Dir = root
	build.Env = append(os.Environ(), "GOWORK=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build settings fixtures: %v\n%s", err, out)
	}
	instance := filepath.Join(dir, "arizuko_test")
	if err := os.MkdirAll(filepath.Join(instance, "services"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".env", "services/teled-second.yml"} {
		if err := os.WriteFile(filepath.Join(instance, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	checkOutput := func(output string) {
		t.Helper()
		for _, secret := range []string{base, variant, refused} {
			if strings.Contains(output, secret) {
				t.Error("settings credential was exposed")
			}
		}
	}
	var polled atomic.Int64
	platform := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		account, method, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/bot"), "/")
		var id int64
		switch account {
		case base:
			id = 101
		case variant:
			id = 202
		default:
			http.Error(w, `{"ok":false}`, http.StatusUnauthorized)
			return
		}
		switch method {
		case "getMe":
			_, _ = fmt.Fprintf(w, `{"ok":true,"result":{"id":%d,"is_bot":true,"username":"fixture"}}`, id)
		case "getUpdates":
			polled.Store(id)
			select {
			case <-r.Context().Done():
			case <-time.After(100 * time.Millisecond):
				_, _ = io.WriteString(w, `{"ok":true,"result":[]}`)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	ca, cert := settingsPlatformCert(t, host)
	platform.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	platform.StartTLS()
	t.Cleanup(platform.Close)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != host+":443" {
			http.Error(w, "unexpected proxy destination", http.StatusBadGateway)
			return
		}
		upstream, err := net.DialTimeout("tcp", platform.Listener.Addr().String(), time.Second)
		if err != nil {
			http.Error(w, "platform unavailable", http.StatusBadGateway)
			return
		}
		defer upstream.Close() //nolint:errcheck // The tunnel is closing.
		downstream, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error("cannot open fake platform tunnel")
			return
		}
		defer downstream.Close() //nolint:errcheck // The tunnel is closing.
		if _, err := io.WriteString(downstream, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
			return
		}
		go func() {
			_, _ = io.Copy(upstream, downstream)
			_ = upstream.Close()
		}()
		_, _ = io.Copy(downstream, upstream)
	}))
	t.Cleanup(proxy.Close)

	env := append(os.Environ(), "ARIZUKO_DATA_DIR="+dir, "SECRETS_KEY=settings-fixture-ring",
		"HTTPS_PROXY="+proxy.URL, "NO_PROXY=127.0.0.1", "SSL_CERT_FILE="+ca,
		"OTEL_EXPORTER_OTLP_ENDPOINT=", "TELEGRAM_BOT_TOKEN=", "GRANTS_URL=")
	offline := exec.CommandContext(ctx, filepath.Join(dir, "arizuko"), "config", "-i", "test",
		"set", "teled-second", "TELEGRAM_BOT_TOKEN")
	offline.Env = env
	offline.Stdin = strings.NewReader(variant + "\n")
	out, err := offline.CombinedOutput()
	checkOutput(string(out))
	if err != nil {
		t.Fatal("offline config set failed", err)
	}

	start := func(name string, vars ...string) <-chan error {
		t.Helper()
		cmd := exec.CommandContext(ctx, filepath.Join(dir, name))
		cmd.Env = append(slices.Clone(env), vars...)
		var output bytes.Buffer
		cmd.Stdout, cmd.Stderr = &output, &output
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		result := make(chan error, 1)
		go func() {
			result <- cmd.Wait()
			close(done)
		}()
		t.Cleanup(func() {
			if err := cmd.Process.Signal(syscall.SIGTERM); err == nil {
				select {
				case <-done:
				case <-time.After(3 * time.Second):
					_ = cmd.Process.Kill()
				}
			}
			<-done
			checkOutput(output.String())
		})
		return result
	}
	// A save asks the platform first, which may take five seconds.
	client := &http.Client{Timeout: 10 * time.Second}
	call := func(method, url, token, body string) (int, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, url, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-Operator-Sub", "fixture-operator")
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			return 0, ""
		}
		defer resp.Body.Close() //nolint:errcheck // The response is read-only.
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal("cannot read settings fixture response")
		}
		checkOutput(string(data))
		return resp.StatusCode, string(data)
	}
	wait := func(label string, ready func() bool) {
		t.Helper()
		deadline := time.Now().Add(25 * time.Second)
		for time.Now().Before(deadline) && ctx.Err() == nil {
			if ready() {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal(label, "did not become ready")
	}
	authAddr := settingsFixtureAddress(t)
	authURL := "http://" + authAddr
	start("authd", "LISTEN_ADDR="+authAddr, "AUTHD_SERVICE_KEYS=service:teled=fixture-teled,service:dashd=fixture-dashd")
	wait("authd without other daemons", func() bool {
		status, _ := call("GET", authURL+"/v1/keys", "", "")
		return status == http.StatusOK
	})
	src, err := auth.ServiceToken(authURL, "dashd", "fixture-dashd")
	if err != nil {
		t.Fatal(err)
	}
	bearer, err := src.Token(ctx)
	if err != nil {
		t.Fatal("dashboard exchange failed")
	}

	registered := make(chan string, 8)
	router := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/channels/register" {
			var in struct {
				Prefixes []string `json:"jid_prefixes"`
			}
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil || len(in.Prefixes) == 0 {
				http.Error(w, "missing prefixes", http.StatusBadRequest)
				return
			}
			registered <- in.Prefixes[0]
		}
		_, _ = io.WriteString(w, `{"ok":true,"token":"fixture-registration"}`)
	}))
	t.Cleanup(router.Close)
	adapterAddr := settingsFixtureAddress(t)
	adapterURL := "http://" + adapterAddr
	startAdapter := func(service string) <-chan error {
		return start("teled", "DATA_DIR="+instance, "AUTHD_URL="+authURL, "AUTHD_SERVICE_NAME=teled",
			"AUTHD_SERVICE_KEY=fixture-teled", "ROUTER_URL="+router.URL, "LISTEN_ADDR="+adapterAddr,
			"LISTEN_URL=http://"+service+":8080", "CHANNEL_NAME="+service)
	}
	exited := startAdapter("teled")
	wait("idle adapter", func() bool {
		status, body := call("GET", adapterURL+"/health", "", "")
		return status == http.StatusOK && strings.Contains(body, "not connected")
	})
	if len(registered) != 0 {
		t.Fatal("idle adapter registered")
	}
	path := authURL + "/v1/daemon_settings/teled/TELEGRAM_BOT_TOKEN"
	save := func(value string, want int) {
		t.Helper()
		if status, _ := call("PUT", path, bearer, fmt.Sprintf(`{"value":%q}`, value)); status != want {
			t.Fatalf("settings write status %d, want %d", status, want)
		}
	}
	save(base, http.StatusNoContent)
	select {
	case err := <-exited:
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 {
			t.Fatal("settings change did not request restart", err)
		}
	case <-time.After(25 * time.Second):
		t.Fatal("adapter did not exit after the revision changed")
	}

	registeredAs := func(want string) {
		t.Helper()
		select {
		case got := <-registered:
			if got != want {
				t.Fatal("adapter registered the wrong Telegram account")
			}
		case <-time.After(10 * time.Second):
			t.Fatal("adapter did not register")
		}
	}
	active := startAdapter("teled")
	registeredAs("telegram:101/")
	save(refused, http.StatusUnprocessableEntity)
	driver, err := store.Handle(schema.OwnerAuthd)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := settings.Read(ctx, store.NewOver(driver), "teled")
	if err != nil || snapshot.Revision != 1 {
		t.Fatal("refusal changed the saved revision")
	}
	polled.Store(0)
	wait("original bot polling after refusal", func() bool { return polled.Load() == 101 })
	select {
	case <-active:
		t.Fatal("adapter stopped after refusal")
	default:
	}
	start("teled", "DATA_DIR="+instance, "AUTHD_URL="+authURL, "AUTHD_SERVICE_NAME=teled",
		"AUTHD_SERVICE_KEY=fixture-teled", "ROUTER_URL="+router.URL,
		"LISTEN_ADDR="+settingsFixtureAddress(t), "LISTEN_URL=http://teled-second:8080", "CHANNEL_NAME=teled-second")
	registeredAs("telegram:202/")
	for _, endpoint := range []string{authURL + "/openapi.json", adapterURL + settings.AppliedPath, authURL + "/v1/daemon_settings/teled"} {
		if status, _ := call("GET", endpoint, bearer, ""); status != http.StatusOK {
			t.Fatalf("settings read returned %d", status)
		}
	}
	rows, err := audit.Query(ctx, driver, audit.Filter{Limit: audit.MaxLimit})
	if err != nil {
		t.Fatal("cannot read settings audit")
	}
	var writes int
	for _, row := range rows {
		checkOutput(row.ParamsSummary)
		if row.Action == "daemon_settings:set" {
			writes++
		}
	}
	if writes != 2 {
		t.Fatalf("audit recorded %d successful settings writes, want 2", writes)
	}
}

func settingsFixtureAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	return addr
}

func settingsPlatformCert(t *testing.T, host string) (string, tls.Certificate) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), DNSNames: []string{host},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	cert, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "telegram-ca.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert}), 0o600); err != nil {
		t.Fatal(err)
	}
	return path, tls.Certificate{Certificate: [][]byte{cert}, PrivateKey: key}
}
