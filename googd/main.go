package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/googd/googstore"
	"github.com/kronael/arizuko/retry"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

func capsFor(credentialed bool) map[string]bool {
	return map[string]bool{"send_text": credentialed, "edit": credentialed, "delete": credentialed}
}

func main() {
	cfg := loadConfig()
	chanlib.Run(chanlib.RunOpts{
		Name:       cfg.Name,
		RouterURL:  cfg.RouterURL,
		ListenAddr: cfg.ListenAddr,
		ListenURL:  cfg.ListenURL,
		Prefixes:   []string{"gdrive:"},
		Configure: func(ctx context.Context, lookup func(string) string, opts *chanlib.RunOpts) string {
			b, err := prepareBot(ctx, cfg)
			opts.Caps = capsFor(err == nil)
			interval, _ := time.ParseDuration(lookup("GDRIVE_POLL_INTERVAL"))
			opts.Start = func(ctx context.Context, rc *chanlib.RouterClient) (http.Handler, func(), error) {
				as, openErr := chanlib.OpenAdapterStore("googd")
				if openErr != nil {
					return nil, nil, openErr
				}
				st, openErr := store.OpenOwner(schema.OwnerRoutd)
				if openErr != nil {
					_ = as.Close()
					return nil, nil, openErr
				}
				if openErr = as.Driver.CreateEntity(ctx, googstore.PollEntity); openErr != nil {
					_ = st.Close()
					_ = as.Close()
					return nil, nil, openErr
				}
				pollDB, openErr := googstore.Open(ctx, as.Driver, cfg.Name)
				if openErr != nil {
					_ = st.Close()
					_ = as.Close()
					return nil, nil, openErr
				}
				pollCtx, cancel := context.WithCancel(ctx)
				done := make(chan struct{})
				p := &poller{b: b, bindings: st, db: pollDB, router: rc, name: cfg.Name, interval: interval}
				b.poll = p
				if err != nil {
					slog.Error("service account credential unusable", "err", err)
				}
				if b.cred.src != nil {
					go reacquire(pollCtx, b, rc, credentialRetryEvery)
				}
				go func() { defer close(done); p.pollLoop(pollCtx) }()
				mux := chanlib.NewAdapterMux(cfg.Name, []string{"gdrive:"}, b, b.isConnected, b.LastInboundAt, as.Chan)
				mux.Handle("/google/", b.passthrough(cfg.ConnectorToken))
				return mux, func() { cancel(); <-done; b.stop(); _ = st.Close(); _ = as.Close() }, nil
			}
			return ""
		},
	})
}

func prepareBot(ctx context.Context, cfg config) (*bot, error) {
	b := newBot(ctx, cfg)
	return b, b.start(ctx)
}

// credentialRetryEvery paces the re-ask of a key Google refused or never
// answered; it is the spec's default poll interval, the tick this retry
// belongs to once the poll loop exists.
const credentialRetryEvery = 30 * time.Second

type capSetter interface {
	SetCaps(map[string]bool) error
}

func reacquire(ctx context.Context, b *bot, rc capSetter, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	registered := b.cred.usable()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := b.cred.verify(ctx); err != nil {
				if registered {
					if setCaps(rc, capsFor(false)) == nil {
						registered = false
					}
				}
				slog.Warn("service account still unusable; send_text stays withdrawn", "err", err)
				continue
			}
			if !registered {
				if setCaps(rc, capsFor(true)) == nil {
					slog.Info("service account verified; send_text is back on the registration",
						"account", b.cred.account())
					registered = true
				}
			}
		}
	}
}

func setCaps(rc capSetter, caps map[string]bool) error {
	if err := rc.SetCaps(caps); err != nil {
		slog.Error("revising the registration failed; routd's view of googd's verbs is stale",
			"caps", caps, "err", err)
		return err
	}
	return nil
}

type bot struct {
	chanlib.NoSocial
	chanlib.NoFileSender
	chanlib.NoVoiceSender

	cred          *credential
	poll          *poller
	connected     atomic.Bool
	lastInboundAt atomic.Int64
}

func newBot(ctx context.Context, cfg config) *bot {
	return &bot{cred: newCredential(ctx, cfg)}
}

func (b *bot) isConnected() bool    { return b.connected.Load() }
func (b *bot) LastInboundAt() int64 { return b.lastInboundAt.Load() }

func (b *bot) start(ctx context.Context) error {
	defer b.connected.Store(true)
	return b.cred.verify(ctx)
}

func (b *bot) stop() { b.connected.Store(false) }

// Send posts a reply to the thread named by the JID.
func (b *bot) Send(msg chanlib.SendRequest) (string, error) {
	jid, ok := chanlib.ParseGDriveJID(msg.ChatJID)
	if !ok || jid.CommentID == "" {
		return "", fmt.Errorf("%w: thread JID required", chanlib.ErrInvalidRequest)
	}
	body, err := json.Marshal(struct {
		Content string `json:"content"`
	}{msg.Content})
	if err != nil {
		return "", err
	}
	url := b.cred.apiBase + "/drive/v3/files/" + jid.FileID + "/comments/" + jid.CommentID + "/replies?fields=id"
	raw, err := b.call(http.MethodPost, url, body)
	if err != nil {
		return "", err
	}
	var reply struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return "", fmt.Errorf("drive reply response: %w", err)
	}
	if reply.ID == "" {
		return "", fmt.Errorf("drive reply response has no id")
	}
	return "gd-r" + jid.FileID + "." + jid.CommentID + "." + reply.ID, nil
}

func (b *bot) Edit(req chanlib.EditRequest) error {
	body, _ := json.Marshal(map[string]string{"content": req.Content})
	return b.changeReply(http.MethodPatch, req.ChatJID, req.TargetID, body)
}

func (b *bot) Delete(req chanlib.DeleteRequest) error {
	return b.changeReply(http.MethodDelete, req.ChatJID, req.TargetID, nil)
}

func (b *bot) changeReply(method, jid, targetID string, body []byte) error {
	thread, ok := chanlib.ParseGDriveJID(jid)
	if !ok || thread.CommentID == "" {
		return fmt.Errorf("%w: thread JID required", chanlib.ErrInvalidRequest)
	}
	replyID, ok := strings.CutPrefix(targetID, "gd-r"+thread.FileID+"."+thread.CommentID+".")
	_, valid := chanlib.ParseGDriveJID("gdrive:" + thread.FileID + "/c/" + replyID)
	if !ok || !valid {
		return fmt.Errorf("%w: reply id does not belong to thread", chanlib.ErrInvalidRequest)
	}
	endpoint := b.cred.apiBase + "/drive/v3/files/" + thread.FileID + "/comments/" + thread.CommentID + "/replies/" + replyID
	if method == http.MethodPatch {
		endpoint += "?fields=id"
	}
	_, err := b.call(method, endpoint, body)
	return err
}

func (b *bot) call(method, url string, body []byte) ([]byte, error) {
	if b.cred.http == nil {
		return nil, fmt.Errorf("%w: credential unavailable", chanlib.ErrNotDelivered)
	}
	req, err := http.NewRequest(method, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := b.cred.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("drive reply: %w", err)
	}

	defer resp.Body.Close() //nolint:errcheck
	if method == http.MethodDelete && resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode >= 400 {
		err := chanlib.ResponseError(resp, "drive reply")
		if retry.FromError(err, time.Now()).Kind == "permanent" {
			err = fmt.Errorf("%w: %w", chanlib.ErrPermanent, err)
		}
		if (resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != http.StatusRequestTimeout) || method == http.MethodGet {
			err = fmt.Errorf("%w: %w", chanlib.ErrNotDelivered, err)
		}
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("drive reply: %s", resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 1<<20))
}

func (b *bot) Typing(string, string, bool) {}

// DashSections shows the credential first: the account's address is what an
// operator shares a document with, and a refusal is why nothing arrives.
func (b *bot) DashSections() []chanlib.DashSection {
	account := b.cred.account()
	if account == "" {
		account = "unknown until the key is accepted"
	}
	b.cred.mu.Lock()
	drive, sheets := b.cred.driveAPI, b.cred.sheetsAPI
	b.cred.mu.Unlock()
	sections := []chanlib.DashSection{{
		Title: "Service account",
		Rows: [][2]string{
			{"credential", b.cred.status()},
			{"share documents with", account},
		},
	}}
	sections = append(sections, chanlib.DashSection{Title: "APIs", Rows: [][2]string{
		{"Drive", apiLine(drive, "drive.googleapis.com")},
		{"Sheets", apiLine(sheets, "sheets.googleapis.com")},
	}})
	if b.poll != nil {
		sections = append(sections, b.poll.dashSection())
	}
	return sections
}

func apiLine(state apiState, service string) string {
	if state.state == "" {
		state.state = "unknown"
	}
	return state.state + "; " + state.reason + "; https://console.cloud.google.com/apis/library/" + service
}

type config struct {
	Name           string
	KeyJSON        string
	Subject        string
	APIBase        string
	SheetsAPIBase  string
	ConnectorToken string
	RouterURL      string
	ListenAddr     string
	ListenURL      string
}

func loadConfig() config {
	return config{
		Name:           core.EnvOr("CHANNEL_NAME", "gdrive"),
		KeyJSON:        core.EnvOr("GDRIVE_SA_KEY_JSON", ""),
		Subject:        core.EnvOr("GDRIVE_IMPERSONATE", ""),
		APIBase:        core.EnvOr("GDRIVE_API_URL", "https://www.googleapis.com"),
		SheetsAPIBase:  core.EnvOr("SHEETS_API_URL", "https://sheets.googleapis.com"),
		ConnectorToken: core.EnvOr("GOOGD_CONNECTOR_TOKEN", ""),
		RouterURL:      chanlib.MustEnv("ROUTER_URL"),
		ListenAddr:     core.EnvOr("LISTEN_ADDR", ":8080"),
		ListenURL:      core.EnvOr("LISTEN_URL", "http://googd:8080"),
	}
}
