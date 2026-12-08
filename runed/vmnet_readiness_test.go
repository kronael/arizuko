package runed

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/egress"
)

func TestQemuProxyRejectsOccupiedAddress(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "egress")
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skipf("go toolchain not on PATH: %v", err)
	}
	build := exec.CommandContext(t.Context(), goBin, "build", "-o", bin, "../egress/cmd/egress")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build egress: %v\n%s", err, output)
	}
	qemu := &qemuRuntime{cfg: &core.Config{}, paths: qemuPaths{Egress: bin}}
	healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"status":"ok"}`)
	}))
	defer healthy.Close()
	addr := healthy.Listener.Addr().(*net.TCPAddr)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmd, url, err := qemu.startEgress(ctx,
		&vmRecord{HostIP: addr.IP.String(), GuestIP: addr.IP.String(), ProxyPort: addr.Port}, nil)
	if cmd != nil {
		_ = cmd.Process.Kill()
	}
	if err == nil || !strings.Contains(err.Error(), "child exited: exit status 1") || cmd != nil || url != "" {
		t.Fatalf("startEgress = (%v, %q, %v), want immediate child exit with no ready proxy", cmd, url, err)
	}
}

func TestQemuProxyExitInterruptsProbe(t *testing.T) {
	probing := make(chan struct{}, 1)
	health := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case probing <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	}))
	defer health.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	wait := make(chan error, 1)
	go func() {
		select {
		case <-probing:
			wait <- errors.New("test child exit")
		case <-ctx.Done():
		}
	}()
	err := waitEgress(ctx, health.URL+egress.HealthPath, "expected-token", wait)
	if err == nil || !strings.Contains(err.Error(), "child exited: test child exit") {
		t.Fatalf("readiness error = %v, want child exit", err)
	}
}

func TestQemuProxyRequiresExactHealthTokenUntilDeadline(t *testing.T) {
	const token = "expected-token"
	for _, body := range []string{token, token + "\n", `{"status":"ok"}`} {
		t.Run(body, func(t *testing.T) {
			health := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, body)
			}))
			defer health.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
			defer cancel()
			wait := make(chan error)
			err := waitEgress(ctx, health.URL+egress.HealthPath, token, wait)
			if body == token && err != nil {
				t.Fatalf("matching health token refused: %v", err)
			}
			if body != token && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("readiness error = %v, want turn deadline", err)
			}
		})
	}
}
