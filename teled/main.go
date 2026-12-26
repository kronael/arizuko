package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"

	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/core"
)

// caps advertises the gated verbs teled implements. quote/dislike are
// absent: Telegram has no quote-feed primitive, and dislike is an
// emoji reaction routed through like(emoji='👎') per platform convention —
// all three keep honest Unsupported hints in bot.go. fetch_history is absent
// too: the Bot API can't read past messages, so the gateway serves history
// from its own messages.db cache. The cap↔impl consistency test guards this.
var caps = map[string]bool{
	"thread_id":  true,
	"send_text":  true,
	"send_file":  true,
	"send_voice": true,
	"typing":     true,
	"post":       true,
	"fwd":        true,
	"edit":       true,
	"like":       true,
	"delete":     true,
	"pin":        true,
	// buttons is a render capability on send_text, not a verb: chanreg passes
	// SendRequest.Options through instead of folding them into the text.
	"buttons": true,
}

func main() {
	chanlib.Run(chanlib.RunOpts{
		Name:       core.EnvOr("CHANNEL_NAME", "telegram"),
		RouterURL:  chanlib.MustEnv("ROUTER_URL"),
		ListenAddr: core.EnvOr("LISTEN_ADDR", ":8080"),
		ListenURL:  core.EnvOr("LISTEN_URL", "http://telegram:8080"),
		Caps:       caps,
		Configure:  configure,
	})
}

func configure(ctx context.Context, lookup func(string) string, opts *chanlib.RunOpts) string {
	cfg := loadConfig(lookup)
	if cfg.TelegramToken == "" {
		return chanlib.NotConnected
	}
	b, err := newBot(ctx, cfg)
	if err != nil {
		return chanlib.CredentialStatus(err)
	}
	if err := b.bindOffset(os.Getenv("TELEGRAM_BOT_TOKEN")); err != nil {
		slog.Error("cannot bind Telegram offset", "err", err)
		return "cursor unavailable"
	}
	prefixes := []string{fmt.Sprintf("telegram:%d/", b.api.Self.ID), "telegram:group/"}
	opts.Prefixes = prefixes
	opts.Start = func(ctx context.Context, rc *chanlib.RouterClient) (http.Handler, func(), error) {
		offset, err := b.loadOffset()
		if err != nil {
			return nil, nil, err
		}
		// Outbound dedup is a delivery guarantee, not a nicety: without the
		// DB routd's re-send of a still-pending row posts a second message.
		as, err := chanlib.OpenAdapterStore("teled")
		if err != nil {
			slog.Error("adapter store open failed", "dir", cfg.DataDir, "err", err)
			return nil, nil, err
		}
		pollCtx, cancel := context.WithCancel(ctx)
		b.cancel = cancel
		go b.poll(pollCtx, rc, offset)
		return newServer(cfg, prefixes, b, as.Chan, b.isConnected, b.LastInboundAt).handler(),
			func() { b.stop(); _ = as.Close() }, nil
	}
	return ""
}

// teledStateDir is the DATA_DIR code default. It MUST equal the path
// template/services/teled.yml mounts and exports, the same "set in both places
// so neither drifts" rule the :8080 LISTEN_ADDR convention follows (root
// CLAUDE.md). The old default was the containerDataMount ROOT, so a missing env
// line dropped teled-offset-<name> at the top of the instance tree beside every
// daemon's database.
const teledStateDir = "/srv/app/home/store/teled"

type config struct {
	Name, TelegramToken, RouterURL       string
	ListenAddr, ListenURL, AssistantName string
	StateFile                            string
	DataDir                              string
}

func loadConfig(lookup func(string) string) config {
	dataDir := core.EnvOr("DATA_DIR", teledStateDir)
	name := core.EnvOr("CHANNEL_NAME", "telegram")
	return config{
		Name:          name,
		TelegramToken: lookup("TELEGRAM_BOT_TOKEN"),
		RouterURL:     chanlib.MustEnv("ROUTER_URL"),
		ListenAddr:    core.EnvOr("LISTEN_ADDR", ":8080"),
		ListenURL:     core.EnvOr("LISTEN_URL", "http://telegram:8080"),
		AssistantName: core.EnvOr("ASSISTANT_NAME", ""),
		StateFile:     dataDir + "/teled-offset-" + name,
		DataDir:       dataDir,
	}
}
