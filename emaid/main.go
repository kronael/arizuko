package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/kronael/arizuko/auth/surrogate"
	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/core"
)

// caps advertises the gated verbs emaid implements. Email is immutable and
// not a feed, so delete/edit/forward/quote/dislike and file/voice
// uploads return honest Unsupported hints. The cap↔impl consistency test
// guards this.
var caps = map[string]bool{"send_text": true, "fetch_history": true}

func main() {
	chanlib.Run(chanlib.RunOpts{
		Name:       core.EnvOr("CHANNEL_NAME", "email"),
		RouterURL:  chanlib.MustEnv("ROUTER_URL"),
		ListenAddr: core.EnvOr("LISTEN_ADDR", ":8080"),
		ListenURL:  core.EnvOr("LISTEN_URL", "http://email:8080"),
		Caps:       caps,
		Configure:  configure,
	})
}

func configure(ctx context.Context, lookup func(string) string, opts *chanlib.RunOpts) string {
	cfg := loadConfig(lookup)
	if cfg.Account == "" || (cfg.Password == "" && cfg.RefreshToken == "") {
		return chanlib.NotConnected
	}
	if err := cfg.checkAuth(); err != nil {
		return err.Error()
	}
	if cfg.IMAPHost == "" || cfg.SMTPHost == "" {
		return "mail hosts are missing"
	}
	opts.Prefixes = []string{"email:"}
	opts.Start = func(ctx context.Context, rc *chanlib.RouterClient) (http.Handler, func(), error) {
		as, st, err := openStorage()
		if err != nil {
			slog.Error("store open failed", "err", err)
			return nil, nil, err
		}
		reg := newAttRegistry()
		p := newPoller(cfg, st, reg)
		done := make(chan struct{})
		go func() {
			defer close(done)
			p.run(ctx, rc)
		}()
		srv := newServer(cfg, as.Chan, st, reg, p.isConnected, p.LastInboundAt)
		srv.poller = p
		return srv.handler(), func() {
			select {
			case <-done:
			case <-time.After(5 * time.Second):
			}
			// The process is ending.
			_ = as.Close()
		}, nil
	}
	return ""
}

type config struct {
	Name         string
	IMAPHost     string
	SMTPHost     string
	Account      string
	Password     string
	RefreshToken string            // EMAIL_REFRESH_TOKEN: Gmail XOAUTH2 instead of Password
	Google       *surrogate.Engine // trades RefreshToken for an access token
	IMAPPort     string
	SMTPPort     string
	RouterURL    string
	ListenAddr   string
	ListenURL    string
	Auth         AuthConfig
}

func loadConfig(lookup func(string) string) config {
	c := config{
		Name:         core.EnvOr("CHANNEL_NAME", "email"),
		IMAPHost:     os.Getenv("EMAIL_IMAP_HOST"),
		SMTPHost:     os.Getenv("EMAIL_SMTP_HOST"),
		Account:      lookup("EMAIL_ACCOUNT"),
		Password:     lookup("EMAIL_PASSWORD"),
		RefreshToken: lookup("EMAIL_REFRESH_TOKEN"),
		IMAPPort:     core.EnvOr("EMAIL_IMAP_PORT", "993"),
		SMTPPort:     core.EnvOr("EMAIL_SMTP_PORT", "587"),
		RouterURL:    chanlib.MustEnv("ROUTER_URL"),
		ListenAddr:   core.EnvOr("LISTEN_ADDR", ":8080"),
		ListenURL:    core.EnvOr("LISTEN_URL", "http://email:8080"),
		Auth:         LoadAuthConfig(lookup),
	}
	if c.RefreshToken != "" {
		c.Google, _ = surrogate.NewEngine("")
	}
	return c
}

// checkAuth requires exactly one credential. The operator chooses the method
// by setting EMAIL_PASSWORD or EMAIL_REFRESH_TOKEN; both set is ambiguous and
// neither set is a mailbox with no way in, so each stops the boot rather than
// letting emaid pick a path the operator did not choose.
func (c config) checkAuth() error {
	switch {
	case c.Password != "" && c.RefreshToken != "":
		return errors.New("EMAIL_PASSWORD and EMAIL_REFRESH_TOKEN are both set; set exactly one")
	case c.Password == "" && c.RefreshToken == "":
		return errors.New("neither EMAIL_PASSWORD nor EMAIL_REFRESH_TOKEN is set; set exactly one")
	case c.RefreshToken != "" && (c.Google == nil || !c.Google.HasCreds("google")):
		return errors.New("EMAIL_REFRESH_TOKEN needs SURROGATE_GOOGLE_CLIENT_ID and SURROGATE_GOOGLE_CLIENT_SECRET")
	}
	return nil
}

// accessToken trades EMAIL_REFRESH_TOKEN for a fresh Google access token; each
// login asks for one, so nothing expires between logins.
func (c config) accessToken(ctx context.Context) (string, error) {
	t, err := c.Google.Refresh(ctx, "google", c.RefreshToken)
	return t.Access, err
}
