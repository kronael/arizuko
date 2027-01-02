package turn

import (
	"context"
	"fmt"
	"time"

	"github.com/kronael/arizuko/chanlib"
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
	// SendAlbum delivers the items as one message group and returns one
	// platform id per item.
	SendAlbum(jid string, items []chanlib.AlbumItem, replyToID, threadID, idempotencyKey, threadRoot, title string) (platformIDs []string, err error)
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

// SendOn runs one send on jid's channel: a muted jid sends nothing and
// succeeds, a jid no adapter owns fails with errNoChannel.
func SendOn(chs Channels, pin, jid string, send func(Channel) (string, error)) (string, error) {
	ch, muted := chs.Channel(pin, jid)
	if muted {
		return "", nil
	}
	if ch == nil {
		return "", errNoChannel(jid)
	}
	return send(ch)
}

// SendText delivers one text message on jid's channel under SendOn's rules.
func SendText(chs Channels, jid, text, replyToID, threadID, threadRoot, idempotencyKey, title string) (string, error) {
	return SendOn(chs, "", jid, func(ch Channel) (string, error) {
		return ch.SendOptionsCtx(context.Background(), jid, text, nil, replyToID, threadID, threadRoot, idempotencyKey, title)
	})
}

// ChannelOf answers jid's channel for a verb SEND_DISABLED_CHANNELS does not
// mute: a reaction, an edit or a delete still reaches the adapter.
func ChannelOf(chs Channels, jid string) (Channel, error) {
	ch, _ := chs.Channel("", jid)
	if ch == nil {
		return nil, errNoChannel(jid)
	}
	return ch, nil
}

// HasCap reports whether jid's adapter advertises capability; a muted jid
// advertises nothing.
func HasCap(chs Channels, jid, capability string) bool {
	ch, muted := chs.Channel("", jid)
	return !muted && ch != nil && ch.HasCap(capability)
}

// Typing sets jid's presence indicator. It is best-effort: a muted jid or one
// no adapter owns is a no-op, and a failure never fails the turn.
func Typing(chs Channels, jid, topic string, on bool) {
	if ch, muted := chs.Channel("", jid); !muted && ch != nil {
		_ = ch.Typing(jid, topic, on)
	}
}
