package routd

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/chanreg"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/retry"
)

// Channels is the egress seam: routd writes the messages row first, then asks
// Channels for the adapter that owns the JID and calls it. Tests inject a fake.
type Channels interface {
	// Channel resolves jid in the order ROUTING.md fixes: pin (only POST
	// /v1/outbound carries one), the jid's latest inbound source, the
	// registry's prefix owner. ch is nil when no adapter owns jid. muted
	// reports a jid whose platform is in SEND_DISABLED_CHANNELS: a send to it
	// is a silent success.
	Channel(pin, jid string) (ch Channel, muted bool)
}

// Channel is one adapter's egress surface; *chanreg.HTTPChannel is the
// production type.
type Channel interface {
	// SendOptionsCtx delivers text threaded under replyToID/threadID;
	// idempotencyKey is the bot row's stable message_id so the adapter dedups.
	// threadRoot, with threadID empty, roots a NEW thread on that message id.
	// chanreg folds options into the text for a channel without buttons.
	SendOptionsCtx(ctx context.Context, jid, text string, options []chanlib.Option,
		replyToID, threadID, threadRoot, idempotencyKey, title string) (platformID string, err error)
	// SendFile delivers a file at path on the shared group volume both routd
	// and the adapter mount.
	SendFile(jid, path, name, caption, replyToID, threadID, idempotencyKey, threadRoot, title string) (platformID string, err error)
	// SendVoice delivers a synthesized voice note (Opus/Ogg).
	SendVoice(jid, audioPath, caption, threadID, threadRoot, title string) (platformID string, err error)
	Like(ctx context.Context, jid, platformID, reaction string) error
	Edit(ctx context.Context, jid, platformID, content, threadID string) error
	HasCap(capability string) bool
	Delete(ctx context.Context, jid, platformID, threadID string) error
	Pin(ctx context.Context, jid, platformID string) error
	Unpin(ctx context.Context, jid, platformID string, all bool) error
	Typing(jid, topic string, on bool) error
	Post(ctx context.Context, jid, content string, mediaPaths []string) (platformID string, err error)
	Forward(ctx context.Context, sourceMsgID, targetJID, comment string) (platformID string, err error)
	Quote(ctx context.Context, jid, sourceMsgID, comment string) (platformID string, err error)
	Repost(ctx context.Context, jid, sourceMsgID string) (platformID string, err error)
	Dislike(ctx context.Context, jid, platformID string) error
	SetSuggestions(ctx context.Context, jid string, prompts []core.PanePrompt) error
	SetName(ctx context.Context, jid, title string) error
	// PostRoundDone tells the web SSE channel a turn closed. chatJID is the
	// turn's chat JID VERBATIM — webd's hub keys on it as-is (BUGS L30).
	PostRoundDone(chatJID, turnID, status, errMsg string) error
	FetchHistory(ctx context.Context, jid string, before time.Time, limit int) ([]byte, error)
}

// errNoChannel is transient: an adapter is deregistered while it restarts and
// nothing was sent, so a replay is safe (BUGS L883).
func errNoChannel(jid string) error {
	return &retry.Error{
		Failure: retry.Failure{Kind: "transient"},
		Err:     fmt.Errorf("no channel for jid %s", jid),
	}
}

// sendOn runs one send on jid's channel: a muted jid sends nothing and
// succeeds, a jid no adapter owns fails with errNoChannel.
func sendOn(chs Channels, pin, jid string, send func(Channel) (string, error)) (string, error) {
	ch, muted := chs.Channel(pin, jid)
	if muted {
		return "", nil
	}
	if ch == nil {
		return "", errNoChannel(jid)
	}
	return send(ch)
}

// sendText delivers one text message on jid's channel under sendOn's rules.
func sendText(chs Channels, jid, text, replyToID, threadID, threadRoot, idempotencyKey, title string) (string, error) {
	return sendOn(chs, "", jid, func(ch Channel) (string, error) {
		return ch.SendOptionsCtx(context.Background(), jid, text, nil, replyToID, threadID, threadRoot, idempotencyKey, title)
	})
}

// channelOf answers jid's channel for a verb SEND_DISABLED_CHANNELS does not
// mute: a reaction, an edit or a delete still reaches the adapter.
func channelOf(chs Channels, jid string) (Channel, error) {
	ch, _ := chs.Channel("", jid)
	if ch == nil {
		return nil, errNoChannel(jid)
	}
	return ch, nil
}

// hasCap reports whether jid's adapter advertises capability; a muted jid
// advertises nothing.
func hasCap(chs Channels, jid, capability string) bool {
	ch, muted := chs.Channel("", jid)
	return !muted && ch != nil && ch.HasCap(capability)
}

// typing sets jid's presence indicator. It is best-effort: a muted jid or one
// no adapter owns is a no-op, and a failure never fails the turn.
func typing(chs Channels, jid, topic string, on bool) {
	if ch, muted := chs.Channel("", jid); !muted && ch != nil {
		_ = ch.Typing(jid, topic, on)
	}
}

// chanResolver is routd's production Channels over the channel registry. It
// caches no channel: a nil Transport pools connections already, and
// Registry.Register REPLACES the Entry value, so a cached channel would keep
// the old URL.
type chanResolver struct {
	reg           *chanreg.Registry
	disabledChans []string // SEND_DISABLED_CHANNELS jid-prefixes (the part before ':')

	// Held as a func so the resolver does not import the DB type; nil in
	// tests falls through to ForJID.
	lookupSource func(jid string) string
}

// NewChannels is the cmd entry point; lookupSource is DB.LatestSource.
func NewChannels(reg *chanreg.Registry, disabled []string, lookupSource func(string) string) Channels {
	return &chanResolver{reg: reg, disabledChans: disabled, lookupSource: lookupSource}
}

func (d *chanResolver) Channel(pin, jid string) (Channel, bool) {
	muted := d.disabled(jid)
	name := pin
	if name == "" && d.lookupSource != nil {
		name = d.lookupSource(jid)
	}
	entry := d.reg.Resolve(name, jid)
	if entry == nil {
		return nil, muted
	}
	return chanreg.NewHTTPChannel(entry, d.reg.Bearer()), muted
}

func (d *chanResolver) disabled(jid string) bool {
	prefix, _, _ := strings.Cut(jid, ":")
	for _, x := range d.disabledChans {
		if strings.EqualFold(x, prefix) {
			return true
		}
	}
	return false
}
