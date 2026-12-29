// Package check implements anteval's public-surface checkers. Every checker
// asserts an externally observable effect — an HTTP status, a callback the
// agent's artifact made, or a message visible via REST/MCP — never the agent's
// prose and never the instance's internal state.
package check

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/kronael/arizuko/anteval/pkg/spec"
)

// Hit is one callback the agent's artifact made to the harness sink.
type Hit struct {
	Query map[string]string
	Body  string
}

// Msg is one chat message seen through a public surface. FromBot separates the
// agent's own output from the harness-injected prompt, so rest_reply cannot
// pass on the marker the harness itself sent.
type Msg struct {
	FromBot bool
	Text    string
}

// Sink queries the harness callback sink for hits carrying a nonce.
type Sink interface {
	Hits(nonce string) []Hit
}

// Reader reads a target chat through the public REST and MCP surfaces (the two
// faces of the uniform surface, resreg/README.md).
type Reader interface {
	RestMessages(chat string) ([]Msg, error)
	// McpMessages takes the TOPIC as well, because the MCP face reads by
	// (folder, topic) and a chat jid carries no topic. Ctx.Topic supplies it.
	McpMessages(chat, topic string) ([]Msg, error)
}

// Ctx is what a checker needs: HTTP for URL probes, the sink, a chat reader,
// and the per-run template expander.
type Ctx struct {
	HTTP   *http.Client
	Sink   Sink
	Reader Reader
	// Topic is the per-case topic — the nonce the runner injected under. The
	// MCP read needs it; the REST read does not.
	Topic string
	// Seen counts the matching replies the chat held before the case.
	Seen   int
	Expand func(string) (string, error)
}

// Run evaluates one check and returns pass plus a human-readable reason.
func Run(ctx Ctx, c spec.Check) (bool, string) {
	switch c.Kind {
	case "callback":
		n, err := ctx.Expand("{nonce}")
		if err != nil {
			return false, err.Error()
		}
		if len(ctx.Sink.Hits(n)) > 0 {
			return true, "callback received for " + n
		}
		return false, "no callback for " + n
	case "http_status":
		url, err := ctx.Expand(c.URL)
		if err != nil {
			return false, err.Error()
		}
		resp, err := ctx.HTTP.Get(url)
		if err != nil {
			return false, "GET " + url + ": " + err.Error()
		}
		_ = resp.Body.Close()
		if resp.StatusCode == c.Want {
			return true, fmt.Sprintf("GET %s == %d", url, c.Want)
		}
		return false, fmt.Sprintf("GET %s == %d, want %d", url, resp.StatusCode, c.Want)
	case "rest_reply":
		return findText(ctx, c, false, true) // bot-authored only
	case "rest_observe":
		return findText(ctx, c, false, false)
	case "mcp_roundtrip":
		return findText(ctx, c, true, false)
	case "parity_sentinel":
		return parity(ctx, c)
	}
	return false, "unknown check kind " + c.Kind
}

func wantText(ctx Ctx, c spec.Check) (string, error) {
	t := c.Text
	if t == "" {
		t = "{nonce}"
	}
	return ctx.Expand(t)
}

func wantChat(ctx Ctx, c spec.Check) (string, error) {
	t := c.Chat
	if t == "" {
		t = "{chat}"
	}
	return ctx.Expand(t)
}

func findText(ctx Ctx, c spec.Check, mcp, botOnly bool) (bool, string) {
	chat, err := wantChat(ctx, c)
	if err != nil {
		return false, err.Error()
	}
	want, err := wantText(ctx, c)
	if err != nil {
		return false, err.Error()
	}
	var msgs []Msg
	if mcp {
		msgs, err = ctx.Reader.McpMessages(chat, ctx.Topic)
	} else {
		msgs, err = ctx.Reader.RestMessages(chat)
	}
	if err != nil {
		return false, "read " + chat + ": " + err.Error()
	}
	if count(msgs, want, botOnly) > ctx.Seen {
		return true, "found " + want + " in " + chat
	}
	return false, want + " not yet in " + chat
}

func parity(ctx Ctx, c spec.Check) (bool, string) {
	chat, err := wantChat(ctx, c)
	if err != nil {
		return false, err.Error()
	}
	want, err := wantText(ctx, c)
	if err != nil {
		return false, err.Error()
	}
	rest, err := ctx.Reader.RestMessages(chat)
	if err != nil {
		return false, "rest read: " + err.Error()
	}
	mcp, err := ctx.Reader.McpMessages(chat, ctx.Topic)
	if err != nil {
		return false, "mcp read: " + err.Error()
	}
	if has(rest, want, false) && has(mcp, want, false) {
		return true, "sentinel " + want + " visible via REST and MCP"
	}
	return false, fmt.Sprintf("parity miss: rest=%t mcp=%t", has(rest, want, false), has(mcp, want, false))
}

func has(msgs []Msg, want string, botOnly bool) bool { return count(msgs, want, botOnly) > 0 }

func count(msgs []Msg, want string, botOnly bool) (n int) {
	for _, m := range msgs {
		if (m.FromBot || !botOnly) && strings.Contains(m.Text, want) {
			n++
		}
	}
	return n
}

// Seen counts the replies that would already pass a rest_reply check, so that
// an answer to an earlier case does not pass this one.
func Seen(ctx Ctx, c spec.Check) (int, error) {
	if c.Kind != "rest_reply" {
		return 0, nil
	}
	chat, err := wantChat(ctx, c)
	if err != nil {
		return 0, err
	}
	want, err := wantText(ctx, c)
	if err != nil {
		return 0, err
	}
	msgs, err := ctx.Reader.RestMessages(chat)
	if err != nil {
		return 0, fmt.Errorf("read %s: %w", chat, err)
	}
	return count(msgs, want, true), nil
}
