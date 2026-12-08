package container

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/kronael/arizuko/egress/match"
)

// EgressPort is the proxy port on the host side of each guest's tap.
var EgressPort = 3128

// gatewayHost is the one place that turns the configured gateway URL into an
// allowlist entry. A bare host:port or a full URL both resolve; anything
// unparseable yields "" and is skipped rather than injected raw.
func gatewayHost(raw string) string {
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "//") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// EgressRules is the ONE translation from a resolved allowlist to the proxy's
// rules, read by every substrate that starts a proxy.
//
// Both producers of "allow everything" — a folder's `*` network_rules row and
// the renderer's egress-grant append — spell it as a `*` list entry, and the
// egress binary takes an explicit --allow-all mode instead of a magic string in
// a list (egress/README.md § Validation), so this is where that becomes a flag.
//
// The gateway is the model endpoint for this deployment, so it is allowed by
// construction. Without it the proxy denies the gateway and EVERY turn fails
// with no model call — the feature would look configured and be dead.
func EgressRules(allowlist []string, gatewayURL string) (names []string, allowAll bool) {
	names = make([]string, 0, len(allowlist))
	for _, e := range allowlist {
		if e == "*" {
			allowAll = true
			continue
		}
		names = append(names, e)
	}
	if h := gatewayHost(gatewayURL); h != "" && !match.Host(names, h) {
		names = append(names, h)
	}
	return names, allowAll
}

// WaitHealthy waits for the expected proxy to answer with its exact token.
func WaitHealthy(ctx context.Context, url, token string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	c := &http.Client{
		Timeout:   2 * time.Second,
		Transport: &http.Transport{},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	defer c.CloseIdleConnections()
	poll := time.NewTicker(20 * time.Millisecond)
	defer poll.Stop()
	for {
		resp, err := c.Do(req)
		if err == nil {
			body, readErr := io.ReadAll(io.LimitReader(resp.Body, int64(len(token)+1)))
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK && readErr == nil && string(body) == token {
				return ctx.Err()
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-poll.C:
		}
	}
}

// ProxyEnv sets the variables the guest needs to use its proxy: the proxy
// address and bypass list in upper and lower case, because curl reads only
// lower-case http_proxy for an http:// URL, and the Node shim. A substrate adds
// them because their value is its own address (spec 8/41 §"The seam").
func ProxyEnv(env map[string]string, proxyURL string) {
	const noProxy = "localhost,127.0.0.1"
	env["HTTP_PROXY"] = proxyURL
	env["http_proxy"] = proxyURL
	env["HTTPS_PROXY"] = proxyURL
	env["https_proxy"] = proxyURL
	env["NO_PROXY"] = noProxy
	env["no_proxy"] = noProxy
	env["NODE_OPTIONS"] = "--require=/app/proxy-shim.js"
}
