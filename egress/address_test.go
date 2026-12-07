package egress

import (
	"context"
	"net"
	"strings"
	"testing"
)

var errStub = &net.DNSError{Err: "stub", IsNotFound: true}

// proxyResolving builds a proxy whose name lookups answer from answers. A real
// resolver cannot be made to return the metadata address on demand, and the
// policy worth testing is exactly what happens for a given ANSWER.
func proxyResolving(answers map[string][]net.IP) *Proxy {
	p, err := New(nil, nil, "")
	if err != nil {
		panic(err)
	}
	p.SetAllowAll(true)
	p.lookup = func(_ context.Context, host string) ([]net.IP, error) {
		if ips, ok := answers[host]; ok {
			return ips, nil
		}
		return nil, errStub
	}
	return p
}

func ips(list ...string) []net.IP {
	out := make([]net.IP, 0, len(list))
	for _, s := range list {
		out = append(out, net.ParseIP(s))
	}
	return out
}

// An allowed name must not permit access to cloud instance metadata through
// the proxy. The guest's tap rules block direct access.
func TestResolveDest_RejectsInstanceMetadata(t *testing.T) {
	for _, addr := range []string{"169.254.169.254", "fd00:ec2::254"} {
		p := proxyResolving(map[string][]net.IP{"metadata.example.com": ips(addr)})
		if _, err := p.resolveDest(context.Background(), "metadata.example.com"); err == nil {
			t.Errorf("resolved to %s and was allowed; instance metadata must never be reachable", addr)
		}
	}
}

// The rebinding window the old code left open: it matched the NAME, then dialled
// the NAME, resolving a second time. A host is refused when ANY answer is
// blocked, so the outcome cannot depend on which answer a resolver happens to
// order first.
func TestResolveDest_RejectsWhenAnyAnswerIsBlocked(t *testing.T) {
	p := proxyResolving(map[string][]net.IP{
		"split.example.com": ips("93.184.216.34", "169.254.169.254"),
	})
	_, err := p.resolveDest(context.Background(), "split.example.com")
	if err == nil {
		t.Fatal("a host answering with one public and one metadata address was allowed")
	}
	if !strings.Contains(err.Error(), "169.254.169.254") {
		t.Errorf("error names the wrong address: %v", err)
	}
}

// Loopback is refused by default — a spawn's proxy has no business dialling its
// own container — and permitted only when a local-dev deployment says so.
func TestResolveDest_LoopbackNeedsTheOption(t *testing.T) {
	answers := map[string][]net.IP{"localhost": ips("127.0.0.1")}

	p := proxyResolving(answers)
	if _, err := p.resolveDest(context.Background(), "localhost"); err == nil {
		t.Error("loopback allowed by default")
	}

	p = proxyResolving(answers)
	p.SetAllowLoopback(true)
	if _, err := p.resolveDest(context.Background(), "localhost"); err != nil {
		t.Errorf("loopback refused with the option set: %v", err)
	}
}

// Private destinations can be allowed internal services. --deny-private
// enables their refusal.
func TestResolveDest_PrivateIsOptIn(t *testing.T) {
	answers := map[string][]net.IP{"svc.internal": ips("10.99.15.177")}

	p := proxyResolving(answers)
	if _, err := p.resolveDest(context.Background(), "svc.internal"); err != nil {
		t.Errorf("private address refused by default: %v", err)
	}

	p = proxyResolving(answers)
	p.SetDenyPrivate(true)
	if _, err := p.resolveDest(context.Background(), "svc.internal"); err == nil {
		t.Error("private address allowed with --deny-private")
	}
}

func TestResolveDest_DenyPrivateRefusesCGNAT(t *testing.T) {
	for _, addr := range []string{"100.64.0.1", "100.100.100.100", "100.127.255.254"} {
		p := proxyResolving(map[string][]net.IP{"ts.example": ips(addr)})
		p.SetDenyPrivate(true)
		if _, err := p.resolveDest(context.Background(), "ts.example"); err == nil {
			t.Errorf("%s allowed with --deny-private", addr)
		}
	}
	p := proxyResolving(map[string][]net.IP{"pub.example": ips("100.128.0.1")})
	p.SetDenyPrivate(true)
	if _, err := p.resolveDest(context.Background(), "pub.example"); err != nil {
		t.Errorf("100.128.0.1 is public: %v", err)
	}
}

// The address that passed the check IS the address returned to dial. Without
// this the check and the socket are two independent resolutions.
func TestResolveDest_ReturnsTheCheckedAddress(t *testing.T) {
	p := proxyResolving(map[string][]net.IP{"ok.example.com": ips("93.184.216.34")})
	got, err := p.resolveDest(context.Background(), "ok.example.com")
	if err != nil {
		t.Fatalf("resolveDest: %v", err)
	}
	if got.String() != "93.184.216.34" {
		t.Errorf("got %s, want the address that passed the check", got)
	}
}

// hostPort supplies the implicit CONNECT port without touching a host that
// already carries one.
func TestHostPort(t *testing.T) {
	if got := hostPort("example.com:8443"); got != "example.com:8443" {
		t.Errorf("got %q, want the authority unchanged", got)
	}
	if got := hostPort("example.com"); got != "example.com:443" {
		t.Errorf("got %q, want the implicit 443", got)
	}
}

// --deny-private refuses a name admitted only by --allow-all, and keeps a name
// on the explicit allowlist (the model gateway) reachable.
func TestResolveDest_DenyPrivateSparesNamedAllowlist(t *testing.T) {
	p, err := New([]string{"litellm"}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	p.SetAllowAll(true)
	p.SetDenyPrivate(true)
	p.lookup = func(_ context.Context, host string) ([]net.IP, error) {
		return ips("10.97.0.2"), nil
	}
	if _, err := p.resolveDest(context.Background(), "litellm"); err != nil {
		t.Errorf("named allowlist host refused: %v", err)
	}
	if _, err := p.resolveDest(context.Background(), "routd"); err == nil {
		t.Error("allow-all host resolving private was allowed")
	}
}
