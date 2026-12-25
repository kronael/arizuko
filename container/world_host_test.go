package container

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWorldHostProblemNamesTheMissingHost(t *testing.T) {
	for name, c := range map[string]struct{ folder, host, want string }{
		"no host for worlds":    {"acme", "", ""},
		"a folder in the world": {"acme/desk", "acme.invalid", ""},
		"a host with no record": {"acme", "acme.invalid", "acme.invalid "},
	} {
		if got := WorldHostProblem(context.Background(), c.folder, c.host); (got == "") != (c.want == "") || !strings.HasPrefix(got, c.want) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestTLSProblemTellsACertificateFromADeadHost(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	addr := srv.Listener.Addr().String()
	if got := tlsProblem(context.Background(), "acme.example", addr); !strings.Contains(got, "no valid certificate") {
		t.Errorf("an untrusted certificate reads %q", got)
	}
	srv.Close()
	if got := tlsProblem(context.Background(), "acme.example", addr); !strings.Contains(got, "could not be checked") {
		t.Errorf("a closed port reads %q", got)
	}
}
