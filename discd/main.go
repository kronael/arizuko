package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/discd/discstore"
	"github.com/kronael/arizuko/settings"
)

// caps advertises the gated verbs discd actually implements. Forward/Quote*/
// Dislike/Post return honest Unsupported hints (see bot.go) and are
// intentionally absent. (*Quote IS implemented via reply, so it stays.)
// The cap↔impl consistency test in main_test.go guards this from drifting.
var caps = map[string]bool{
	"send_text": true, "send_file": true, "send_voice": true, "typing": true, "fetch_history": true,
	"edit": true, "quote": true, "delete": true, "pin": true, "like": true,
	// buttons is a render capability on send_text, not a verb: chanreg passes
	// SendRequest.Options through instead of folding them into the text.
	"buttons": true, "thread_root": true, "thread_id": true, "thread_title": true,
}

func main() {
	chanlib.Run(chanlib.RunOpts{
		Name:       core.EnvOr("CHANNEL_NAME", "discord"),
		RouterURL:  chanlib.MustEnv("ROUTER_URL"),
		ListenAddr: core.EnvOr("LISTEN_ADDR", ":8080"),
		ListenURL:  core.EnvOr("LISTEN_URL", "http://discord:8080"),
		Caps:       caps,
		Configure:  configure,
	})
}

func configure(ctx context.Context, lookup func(string) string, opts *chanlib.RunOpts) string {
	cfg := loadConfig(lookup)
	if lookup("DISCORD_TOKEN") == "" {
		return chanlib.NotConnected
	}
	opts.Prefixes = []string{"discord:"}
	credential := cfg.DiscordToken
	if !cfg.UserMode && credential != "" {
		credential = "Bot " + credential
	}
	if credential == "" {
		return "credential refused"
	}
	if err := settings.CheckCredential(ctx, "discd", "DISCORD_TOKEN", credential); err != nil {
		return chanlib.CredentialStatus(err)
	}
	opts.Start = func(ctx context.Context, rc *chanlib.RouterClient) (http.Handler, func(), error) {
		b, err := newBot(cfg)
		if err != nil {
			return nil, nil, settings.ErrInvalid
		}
		as, err := chanlib.OpenAdapterStore("discd")
		if err != nil {
			slog.Error("adapter store open failed", "err", err)
			return nil, nil, err
		}
		for _, entity := range discstore.Entities {
			if err := as.Driver.CreateEntity(ctx, entity); err != nil {
				slog.Error("adapter store open failed", "err", err)
				as.Close() //nolint:errcheck // the open already failed
				return nil, nil, err
			}
		}
		b.cursors = discstore.New(as.Driver)
		srv := newServer(cfg, b, as.Chan, b.isConnected, b.LastInboundAt)
		// Gateway events can arrive as soon as the session opens.
		b.files = as.Chan
		retention, cancel := context.WithCancel(ctx)
		rc.RetainInbound(retention, as.Chan)
		stop := func() {
			cancel()
			b.stop()
			// The adapter no longer uses the store.
			_ = as.Close()
		}
		if err := b.start(rc); err != nil {
			return nil, stop, err
		}
		return srv.handler(), stop, nil
	}
	return ""
}

type config struct {
	Name, DiscordToken, RouterURL        string
	ListenAddr, ListenURL, AssistantName string

	UserMode bool // true when authenticating as a user account, not a bot
}

// parseToken reads DISCORD_TOKEN the way Discord's Authorization header is
// written: "Bot <token>" is a bot account, a bare token is a user account.
func parseToken(v string) (token string, userMode bool, err error) {
	t, isBot := strings.CutPrefix(v, "Bot ")
	if !isBot {
		t = v
	}
	if t = strings.TrimSpace(t); t == "" {
		return "", false, errors.New("DISCORD_TOKEN missing: set `Bot <token>` for a bot, a bare token for a user account")
	}
	return t, !isBot, nil
}

func loadConfig(lookup func(string) string) config {
	token, userMode, _ := parseToken(lookup("DISCORD_TOKEN"))
	return config{
		Name:          core.EnvOr("CHANNEL_NAME", "discord"),
		DiscordToken:  token,
		RouterURL:     chanlib.MustEnv("ROUTER_URL"),
		ListenAddr:    core.EnvOr("LISTEN_ADDR", ":8080"),
		ListenURL:     core.EnvOr("LISTEN_URL", "http://discord:8080"),
		AssistantName: core.EnvOr("ASSISTANT_NAME", ""),

		UserMode: userMode,
	}
}
