package main

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

// caps advertises the gated verbs slakd implements. Forward/Quote
// return honest Unsupported hints (Slack has no such primitive). pin covers
// Pin AND Unpin. dislike is a thin like(👎) delegation (true downvote absent,
// but the verb works). fetch_history is explicitly false — no history API
// wired. The cap↔impl consistency test guards this.
var caps = map[string]bool{
	"send_text": true, "send_file": true, "fetch_history": false,
	"typing": true, "edit": true, "like": true, "delete": true, "dislike": true, "post": true,
	"pin": true,
	// buttons is a render capability on send_text, not a verb: chanreg passes
	// SendRequest.Options through instead of folding them into the text.
	"buttons": true, "thread_root": true, "thread_id": true,
}

func main() {
	chanlib.Run(chanlib.RunOpts{
		Name:       core.EnvOr("CHANNEL_NAME", "slack"),
		RouterURL:  chanlib.MustEnv("ROUTER_URL"),
		ListenAddr: core.EnvOr("LISTEN_ADDR", ":8080"),
		ListenURL:  core.EnvOr("LISTEN_URL", "http://slakd:8080"),
		Caps:       caps,
		Configure:  configure,
	})
}

func configure(ctx context.Context, lookup func(string) string, opts *chanlib.RunOpts) string {
	cfg := loadConfig(lookup)
	if cfg.BotToken == "" || cfg.SigningSecret == "" {
		return chanlib.NotConnected
	}
	b := newBot(cfg)
	user, team, err := b.authTest(ctx)
	if err != nil {
		return chanlib.CredentialStatus(err)
	}
	opts.Prefixes = []string{"slack:"}
	opts.Start = func(ctx context.Context, rc *chanlib.RouterClient) (http.Handler, func(), error) {
		// Pane reads hit routd's tables — routd OWNS pane_sessions in the
		// split topology (ARCHITECTURE.md), and slakd writes panes there via routd
		// HTTP (paneWrite). Reading from the same store keeps read-after-write
		// coherent. store.OpenOwner is the door.
		st, err := store.OpenOwner(schema.OwnerRoutd)
		if err != nil {
			slog.Error("slack store open failed", "err", err)
			return nil, nil, err
		}
		b.store = storePanes{st}
		// Outbound dedup is a delivery guarantee, not a nicety: without the
		// DB routd's re-send of a still-pending row posts a second message.
		as, err := chanlib.OpenAdapterStore("slakd")
		if err != nil {
			_ = st.Close()
			slog.Error("adapter store open failed", "err", err)
			return nil, nil, err
		}
		// Inbound durability. handleEvent answers Slack 200 BEFORE routd is
		// called (Slack wants the ack inside 3s and redelivers on non-2xx),
		// so Slack will never hand the message over again and a routd that
		// is restarting used to drop it (BUGS L25).
		b.useMark(rc, as.Chan)
		srv := newServer(cfg, b, as.Chan, b.isConnected, b.LastInboundAt)
		b.files = as.Chan
		b.start(ctx, rc, user, team)
		rc.RetainInbound(ctx, as.Chan)
		go b.mark.Sweep(ctx)
		return srv.handler(), func() { b.stop(); _ = as.Close(); _ = st.Close() }, nil
	}
	return ""
}

type config struct {
	Name          string
	BotToken      string
	SigningSecret string
	RouterURL     string
	ListenAddr    string
	ListenURL     string
	AssistantName string
	CacheTTL      time.Duration
}

func loadConfig(lookup func(string) string) config {
	ttl, _ := strconv.Atoi(lookup("SLAKD_USERS_CACHE_TTL"))
	return config{
		Name:          core.EnvOr("CHANNEL_NAME", "slack"),
		BotToken:      lookup("SLACK_BOT_TOKEN"),
		SigningSecret: lookup("SLACK_SIGNING_SECRET"),
		RouterURL:     chanlib.MustEnv("ROUTER_URL"),
		ListenAddr:    core.EnvOr("LISTEN_ADDR", ":8080"),
		ListenURL:     core.EnvOr("LISTEN_URL", "http://slakd:8080"),
		AssistantName: core.EnvOr("ASSISTANT_NAME", ""),
		CacheTTL:      time.Duration(ttl) * time.Second,
	}
}
