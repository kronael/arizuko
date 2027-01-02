package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/chanlib/chanstore"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/discd/discstore"
	"github.com/kronael/arizuko/retry"
)

type bot struct {
	session       *discordgo.Session
	cfg           config
	rc            *chanlib.RouterClient
	typing        *chanlib.TypingRefresher
	files         *chanstore.Store
	cursors       *discstore.Store
	lastInboundAt atomic.Int64

	cursorMu     sync.Mutex
	bootCursors  map[string]uint64
	servedGuilds map[string]bool
	readySession string
}

func (b *bot) LastInboundAt() int64 { return b.lastInboundAt.Load() }

var _ chanlib.BotHandler = (*bot)(nil)

func newBot(cfg config) (*bot, error) {
	token := cfg.DiscordToken
	if !cfg.UserMode {
		token = "Bot " + token
	}
	s, err := discordgo.New(token)
	if err != nil {
		return nil, fmt.Errorf("discord session: %w", err)
	}
	s.MaxRestRetries = 0
	s.ShouldRetryOnRateLimit = false
	if cfg.UserMode {
		// User-account IDENTIFY. The default discordgo Identify struct encodes
		// Intents=0 with no omitempty — the user gateway reads that as "intent
		// filtering with no intents", which collapses MESSAGE_CREATE delivery to
		// mentions + author-self only. Send a verbatim user-shaped payload via
		// RawIdentifyData so Discord pushes every channel message.
		raw, err := buildUserIdentify(cfg.DiscordToken)
		if err != nil {
			return nil, fmt.Errorf("build user identify: %w", err)
		}
		s.RawIdentifyData = raw
	} else {
		// Bot intents: guild/thread state + guild/DM messages + reactions + message content.
		s.Identify.Intents = discordgo.IntentsGuilds |
			discordgo.IntentsGuildMessages |
			discordgo.IntentsDirectMessages |
			discordgo.IntentMessageContent |
			discordgo.IntentsGuildMessageReactions |
			discordgo.IntentsDirectMessageReactions
	}
	b := &bot{session: s, cfg: cfg}
	b.lastInboundAt.Store(time.Now().Unix())
	b.typing = chanlib.NewTypingRefresher(4*time.Second, chanlib.DefaultTypingMaxTTL, b.sendTyping)
	return b, nil
}

func (b *bot) start(rc *chanlib.RouterClient) error {
	b.rc = rc
	b.snapshotCursors()
	b.session.AddHandler(b.onMessage)
	b.session.AddHandler(b.onReactionAdd)
	b.session.AddHandler(b.onPress)
	b.session.AddHandler(b.onReady)
	b.session.AddHandler(b.onGuildCreate)
	if err := b.session.Open(); err != nil {
		return fmt.Errorf("discord open: %w", err)
	}
	slog.Info("discord connected", "user", b.session.State.User.Username)
	return nil
}

// buildUserIdentify produces the OP 2 `d` payload for user-account gateway sessions.
// Shape mirrors discord.py-self's gateway.identify(). Critically NO `intents` key —
// its presence flips the gateway to bot-filtering semantics and collapses
// MESSAGE_CREATE to mentions only.
func buildUserIdentify(token string) (json.RawMessage, error) {
	payload := map[string]any{
		"token": token,
		// Capabilities bits: 0,2,3,4,5,6,7,8,9,10,12,14 (discord.py-self
		// Capabilities.default; matches official client). = 22525.
		"capabilities": 22525,
		"properties": map[string]any{
			"os":                       "Mac OS X",
			"browser":                  "Chrome",
			"device":                   "",
			"system_locale":            "en-US",
			"browser_user_agent":       "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/136.0.0.0 Safari/537.36",
			"browser_version":          "136.0.0.0",
			"os_version":               "10.15.7",
			"referrer":                 "",
			"referring_domain":         "",
			"referrer_current":         "",
			"referring_domain_current": "",
			"release_channel":          "stable",
			"client_build_number":      397755,
			"client_event_source":      nil,
		},
		"presence": map[string]any{
			"status":     "online",
			"since":      0,
			"activities": []any{},
			"afk":        false,
		},
		"compress": false,
		"client_state": map[string]any{
			"guild_versions": map[string]any{},
		},
	}
	return json.Marshal(payload)
}

func (b *bot) stop() {
	b.typing.Stop()
	_ = b.session.Close()
}

func (b *bot) isConnected() bool {
	return b.session != nil && b.session.DataReady
}

func (b *bot) channelName(id string) string {
	ch, err := b.session.State.Channel(id)
	if err == nil && ch.Name != "" {
		return "#" + ch.Name
	}
	return ""
}

// buildAttachments appends attachment text to content and returns chanlib attachments.
// Proxies through the adapter's own `/files/<id>` path when listenURL is set.
func buildAttachments(
	ctx context.Context, raw []*discordgo.MessageAttachment, content, listenURL string,
	files *chanstore.Store,
) (string, []chanlib.InboundAttachment) {
	var atts []chanlib.InboundAttachment
	for _, att := range raw {
		if att == nil || att.URL == "" {
			continue
		}
		name := att.Filename
		if name == "" {
			name = "attachment"
		}
		content += fmt.Sprintf(" [Attachment: %s]", name)
		u := att.URL
		if listenURL != "" && files != nil {
			id := chanstore.FileID(att.URL)
			// the proxy answers 404 for the id and routd renders the notice
			if err := files.RecordFileURL(ctx, id, att.URL); err != nil {
				slog.ErrorContext(ctx, "attachment url not recorded", "id", id, "err", err)
			}
			u = fmt.Sprintf("%s/files/%s", listenURL, id)
		}
		atts = append(atts, chanlib.InboundAttachment{
			Mime: att.ContentType, Filename: name, URL: u,
		})
	}
	return content, atts
}

func (b *bot) onMessage(_ *discordgo.Session, m *discordgo.MessageCreate) {
	if m == nil || m.Author == nil || m.Author.Bot {
		return
	}
	if m.Type != discordgo.MessageTypeDefault && m.Type != discordgo.MessageTypeReply {
		return
	}
	// User-mode: Discord echoes our own MESSAGE_CREATE over the gateway.
	// Author.Bot is false for user accounts, so the line above doesn't catch
	// it. Drop self-authored messages to avoid an infinite retrigger loop.
	if self := b.session.State.User; self != nil && m.Author.ID == self.ID {
		return
	}
	// The gateway handler carries no context of its own.
	content, atts := buildAttachments(context.Background(), m.Attachments, m.Content,
		b.cfg.ListenURL, b.files)
	if content == "" {
		return
	}
	content = replaceMentions(content, b.cfg.AssistantName, b.session.State.User, m.Mentions)

	jid, topic, ch := b.chatAndTopic(m.GuildID, m.ChannelID)
	chatName := b.channelName(m.ChannelID)
	isGroup := isGroupChannel(ch)

	// Guild @mentions use verb "mention"; other guild messages use the default
	// "message" verb. Route mode (target?observe) plus verb-specific match
	// rows control which verbs fire the agent (mention-only channels keep a
	// high-priority `verb=mention` trigger row + catch-all `?observe`).
	// DMs always use "message".
	verb := ""
	if isGroup && b.isMentioned(m) {
		verb = "mention"
	}
	im := chanlib.InboundMsg{
		ID:          m.ID,
		ChatJID:     jid,
		Sender:      "discord:user/" + m.Author.ID,
		SenderName:  m.Author.Username,
		Content:     content,
		Verb:        verb,
		Timestamp:   m.Timestamp.Unix(),
		Topic:       topic,
		Attachments: atts,
		IsGroup:     isGroup,
		ChatName:    chatName,
	}
	if m.MessageReference != nil {
		im.ReplyTo = m.MessageReference.MessageID
		im.ReplyToThread = parentThread(m.Message, jid)
	}
	if r := m.ReferencedMessage; r != nil && r.Author != nil {
		im.ReplyToSender, im.ReplyToText = r.Author.Username, r.Content
	}
	if err := b.rc.SendMessage(im); err != nil {
		slog.Error("deliver failed", "jid", jid, "err", err)
		return
	}
	b.lastInboundAt.Store(time.Now().Unix())
	b.advanceCursor(chatJID(m.GuildID, m.ChannelID), m.ID)
	slog.Debug("inbound", "chat_jid", jid, "sender_jid", "discord:user/"+m.Author.ID, "message_id", m.ID, "content_len", len(content))
}

// parentThread names the surface of a reply's parent when it is not the one m was
// written on: a thread's id, or the root of the channel jid. A thread's starter
// message has the thread's own id and belongs to it.
func parentThread(m *discordgo.Message, jid string) string {
	ref := m.MessageReference
	switch {
	case ref.Type != discordgo.MessageReferenceTypeDefault, ref.ChannelID == "",
		ref.ChannelID == m.ChannelID, ref.MessageID == m.ChannelID:
		return ""
	case ref.ChannelID == chanID(jid):
		return core.RootThread
	}
	return ref.ChannelID
}

func (b *bot) advanceCursor(jid, messageID string) {
	if b.cursors == nil || jid == "" {
		return
	}
	id, err := strconv.ParseUint(messageID, 10, 64)
	if err != nil {
		slog.Error("cursor not advanced: message id is not a snowflake", "jid", jid, "message_id", messageID)
		return
	}
	if err := b.cursors.Advance(context.Background(), jid, id); err != nil {
		slog.Error("cursor not advanced", "jid", jid, "message_id", messageID, "err", err)
	}
}

// cursorJID names the cursor of channel chID under jid's guild: the key
// onMessage advances for a message posted in chID. A legacy jid without a
// guild names none.
func cursorJID(jid, chID string) string {
	guild, _, ok := strings.Cut(strings.TrimPrefix(jid, "discord:"), "/")
	if !ok {
		return ""
	}
	if guild == "dm" {
		guild = ""
	}
	return chatJID(guild, chID)
}

// onReady starts the catch-up of a new gateway session: a resumed session
// replays its missed events and fires no Ready. Bot accounts receive their
// guilds later, one GuildCreate each; DM channels are the ones with a cursor.
func (b *bot) onReady(_ *discordgo.Session, r *discordgo.Ready) {
	b.cursorMu.Lock()
	if b.readySession != "" && r.SessionID != b.readySession {
		b.takeSnapshot()
	}
	b.readySession = r.SessionID
	b.cursorMu.Unlock()
	for _, g := range r.Guilds {
		channels := slices.Concat(g.Channels, g.Threads)
		if len(channels) == 0 {
			continue
		}
		if cursors, ok := b.catchUpCursors(g.ID); ok {
			b.catchUp(cursors, g.ID, channels)
		}
	}
	cursors, ok := b.catchUpCursors("")
	if !ok {
		return
	}
	var dms []*discordgo.Channel
	for jid := range cursors {
		id, isDM := strings.CutPrefix(jid, "discord:dm/")
		if !isDM {
			continue
		}
		ch, err := b.session.State.Channel(id)
		if err != nil {
			ch = &discordgo.Channel{ID: id}
		}
		dms = append(dms, ch)
	}
	b.catchUp(cursors, "", dms)
}

func (b *bot) onGuildCreate(_ *discordgo.Session, g *discordgo.GuildCreate) {
	cursors, ok := b.catchUpCursors(g.ID)
	if !ok {
		return
	}
	b.catchUp(cursors, g.ID, slices.Concat(g.Channels, g.Threads))
}

// snapshotCursors keeps the stored cursors from before the gateway delivers,
// because a live message moves a cursor past what was missed.
func (b *bot) snapshotCursors() {
	b.cursorMu.Lock()
	defer b.cursorMu.Unlock()
	b.takeSnapshot()
}

func (b *bot) takeSnapshot() {
	b.bootCursors, _ = b.readCursors()
	b.servedGuilds = map[string]bool{}
}

// catchUpCursors serves the snapshot once to each guild ("" is the DMs); a
// later call reads the store, so an old snapshot re-delivers nothing.
func (b *bot) catchUpCursors(guildID string) (map[string]uint64, bool) {
	b.cursorMu.Lock()
	snapshot := b.bootCursors
	if snapshot != nil && !b.servedGuilds[guildID] {
		b.servedGuilds[guildID] = true
		b.cursorMu.Unlock()
		return snapshot, true
	}
	b.cursorMu.Unlock()
	return b.readCursors()
}

func (b *bot) readCursors() (map[string]uint64, bool) {
	if b.cursors == nil {
		return nil, false
	}
	cursors, err := b.cursors.Cursors(context.Background())
	if err != nil {
		slog.Error("discord catch-up skipped", "err", err)
		return nil, false
	}
	return cursors, true
}

// catchUp delivers what each channel received after its cursor, oldest first,
// through onMessage. Only a channel with a cursor is fetched, so history older
// than the adapter never arrives as new; a channel whose last message is the
// cursor costs no request. One page bounds the fetch.
func (b *bot) catchUp(cursors map[string]uint64, guildID string, channels []*discordgo.Channel) {
	for _, ch := range channels {
		after, ok := cursors[chatJID(guildID, ch.ID)]
		if !ok || !isAfter(ch.LastMessageID, after) {
			continue
		}
		msgs, err := b.session.ChannelMessages(ch.ID, 100, "", strconv.FormatUint(after, 10), "")
		if err != nil {
			slog.Warn("discord catch-up fetch failed", "channel", ch.ID, "err", err)
			continue
		}
		slices.SortFunc(msgs, func(x, y *discordgo.Message) int {
			return cmp.Or(cmp.Compare(len(x.ID), len(y.ID)), strings.Compare(x.ID, y.ID))
		})
		for _, m := range msgs {
			m.GuildID = guildID
			b.onMessage(b.session, &discordgo.MessageCreate{Message: m})
		}
		if len(msgs) > 0 {
			slog.Info("discord catch-up", "channel", ch.ID, "after", after, "messages", len(msgs))
		}
	}
}

// isAfter reports whether a channel's last message id is newer than the cursor;
// an unknown last id counts as newer, so the fetch decides.
func isAfter(lastMessageID string, cursor uint64) bool {
	last, err := strconv.ParseUint(lastMessageID, 10, 64)
	return err != nil || last > cursor
}

// onReactionAdd emits verb=like/dislike for each reaction; bot's own reactions
// skipped. Reactions targeting one of the bot's own messages are promoted to
// verb=mention (direct engagement) regardless of the emoji.
func (b *bot) onReactionAdd(_ *discordgo.Session, m *discordgo.MessageReactionAdd) {
	if m == nil || m.MessageReaction == nil {
		return
	}
	if b.session.State != nil && b.session.State.User != nil && m.UserID == b.session.State.User.ID {
		return
	}
	emoji := m.Emoji.Name
	if emoji == "" {
		return
	}
	jid, topic, ch := b.chatAndTopic(m.GuildID, m.ChannelID)
	verb := chanlib.ClassifyEmoji(emoji)
	senderName := ""
	if m.Member != nil && m.Member.User != nil {
		senderName = m.Member.User.Username
	}
	if err := b.rc.SendMessage(chanlib.InboundMsg{
		ID:         m.MessageID + ":r:" + emoji,
		ChatJID:    jid,
		Topic:      topic,
		Sender:     "discord:user/" + m.UserID,
		SenderName: senderName,
		Content:    emoji,
		Timestamp:  time.Now().Unix(),
		Verb:       verb,
		ReplyTo:    m.MessageID,
		Reaction:   emoji,
		IsGroup:    isGroupChannel(ch),
		ChatName:   b.channelName(m.ChannelID),
	}); err != nil {
		slog.Error("deliver reaction failed", "jid", jid, "err", err)
		return
	}
	b.lastInboundAt.Store(time.Now().Unix())
}

// chatJID renders the canonical Discord chat JID. guildID is empty for
// DMs (→ discord:dm/<channel>) and non-empty for guild channels and
// threads (→ discord:<guild>/<channel>).
func chatJID(guildID, channelID string) string {
	if guildID == "" {
		return "discord:dm/" + channelID
	}
	return "discord:" + guildID + "/" + channelID
}

// chanID extracts the platform-side channel ID from a JID. Accepts both
// the legacy `discord:<channel>` and the new
// `discord:<guild>/<channel>` / `discord:dm/<channel>` /
// `discord:_/<channel>` (legacy migrated rows without a known guild).
func chanID(jid string) string {
	rest := strings.TrimPrefix(jid, "discord:")
	if _, ch, ok := strings.Cut(rest, "/"); ok {
		return ch
	}
	return rest
}

// chatAndTopic places a message: a thread is a topic under its parent channel's
// jid, so routes, engagement and history see the whole conversation. ch is nil
// when the channel could not be resolved.
func (b *bot) chatAndTopic(guildID, channelID string) (jid, topic string, ch *discordgo.Channel) {
	jid = chatJID(guildID, channelID)
	ch, err := b.session.State.Channel(channelID)
	if err != nil {
		ch, err = b.session.Channel(channelID)
	}
	if err != nil {
		return jid, "", nil
	}
	if ch.IsThread() {
		topic = channelID
		if ch.ParentID != "" {
			jid = chatJID(guildID, ch.ParentID)
		}
	}
	return jid, topic, ch
}

// isGroupChannel: anything other than a 1:1 DM is multi-user (guild text,
// threads, group DMs). An unresolved channel counts as multi-user, so
// user-scope secrets stay closed by default.
func isGroupChannel(ch *discordgo.Channel) bool {
	return ch == nil || ch.Type != discordgo.ChannelTypeDM
}

// buttons draws the options as one actions row, or nil when there are none.
// Discord allows five buttons in a row; the rest are dropped rather than
// failing the send.
func buttons(options []chanlib.Option) []discordgo.MessageComponent {
	if len(options) == 0 {
		return nil
	}
	row := discordgo.ActionsRow{}
	for _, o := range options[:min(len(options), 5)] {
		row.Components = append(row.Components, discordgo.Button{
			Label:    o.Label,
			Style:    discordgo.SecondaryButton,
			CustomID: o.Send(),
		})
	}
	return []discordgo.MessageComponent{row}
}

// onPress delivers a button press as the inbound message its CustomID would be
// if typed (chanlib.Option). Discord drops an interaction unacknowledged for
// three seconds, so the ack goes first and its failure does not stop the press.
func (b *bot) onPress(_ *discordgo.Session, i *discordgo.InteractionCreate) {
	if i == nil || i.Type != discordgo.InteractionMessageComponent {
		return
	}
	if err := b.session.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseDeferredMessageUpdate,
	}); err != nil {
		slog.Warn("discord interaction ack failed", "err", err)
	}
	user := i.User
	if i.Member != nil && i.Member.User != nil {
		user = i.Member.User
	}
	data := i.MessageComponentData().CustomID
	if user == nil || data == "" {
		return
	}
	jid, topic, ch := b.chatAndTopic(i.GuildID, i.ChannelID)
	promptID := ""
	if i.Message != nil {
		promptID = i.Message.ID
	}
	if err := b.rc.SendMessage(chanlib.InboundMsg{
		ID:         promptID + ":cb:" + i.ID,
		ChatJID:    jid,
		Sender:     "discord:user/" + user.ID,
		SenderName: user.Username,
		Content:    data,
		Timestamp:  time.Now().Unix(),
		Topic:      topic,
		ReplyTo:    promptID,
		IsGroup:    isGroupChannel(ch),
		ChatName:   b.channelName(i.ChannelID),
	}); err != nil {
		slog.Error("deliver press failed", "jid", jid, "err", err)
		return
	}
	b.lastInboundAt.Store(time.Now().Unix())
}

// neverFailOnReference is fail_if_not_exists=false in the pointer form the
// wire struct takes.
var neverFailOnReference = false

func (b *bot) Send(req chanlib.SendRequest) (string, error) {
	chID, err := b.threadDestination(req.ChatJID, req.ThreadID, req.ThreadRoot, req.Title)
	if err != nil {
		return "", err
	}
	replyTo := req.ReplyTo
	if req.ThreadID == "" && req.ThreadRoot != "" && replyTo == req.ThreadRoot && chID != chanID(req.ChatJID) {
		replyTo = ""
	}
	var firstID, lastID string
	chunks := chanlib.Chunk(req.Content, 2000)
	for i, c := range chunks {
		var msg *discordgo.Message
		var err error
		send := &discordgo.MessageSend{Content: c}
		// The buttons ride the LAST chunk so they sit under the whole prompt.
		if i == len(chunks)-1 {
			send.Components = buttons(req.Options)
		}
		if replyTo != "" && i == 0 {
			// Discord resolves a reference inside the destination channel only,
			// so a reply to a parent-channel message from inside its thread is
			// "Unknown message" (400, code 50035). That refused every such reply
			// on sloth, and the sweep's retry landed the text in the parent
			// channel. fail_if_not_exists=false posts a plain message in the
			// thread instead: the place is what the reader needs, the quote
			// banner is decoration.
			send.Reference = &discordgo.MessageReference{MessageID: replyTo, FailIfNotExists: &neverFailOnReference}
		}
		msg, err = b.session.ChannelMessageSendComplex(chID, send)
		if err != nil {
			return "", classifySendErr(err, firstID)
		}
		if msg != nil {
			if firstID == "" {
				firstID = msg.ID
			}
			lastID = msg.ID
		}
	}
	b.advanceCursor(cursorJID(req.ChatJID, chID), lastID)
	slog.Debug("send", "chat_jid", req.ChatJID, "message_id", firstID, "source", "discord")
	return firstID, nil
}

func threadName(title string) string {
	title = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(title), "🤖"))
	if title == "" {
		return ""
	}
	name := []rune("🤖 " + title)
	if len(name) > 100 {
		name = name[:100]
	}
	return string(name)
}

func (b *bot) threadFrom(chID, rootID, title string) (string, error) {
	name := threadName(title)
	if name == "" {
		thread, err := b.session.Channel(rootID)
		if err == nil && thread != nil && thread.IsThread() && thread.ID == rootID {
			return rootID, nil
		}
		return "", fmt.Errorf("%w: %w: pass title to start a Discord thread", chanlib.ErrNotDelivered, chanlib.ErrPermanent)
	}
	th, err := b.session.MessageThreadStartComplex(chID, rootID, &discordgo.ThreadStart{
		Name:                name,
		AutoArchiveDuration: 1440,
	})
	if err != nil {
		var rest *discordgo.RESTError
		if errors.As(err, &rest) && rest.Message != nil &&
			rest.Message.Code == discordgo.ErrCodeThreadAlreadyCreatedForThisMessage {
			b.rename(rootID, name)
			return rootID, nil
		}
		return "", err
	}
	return th.ID, nil
}

func (b *bot) rename(threadID, name string) {
	if name == "" {
		return
	}
	if ch, err := b.session.State.Channel(threadID); err == nil && ch.Name == name {
		return
	}
	if _, err := b.session.ChannelEdit(threadID, &discordgo.ChannelEdit{Name: name}); err != nil {
		slog.Warn("thread rename failed", "thread", threadID, "err", err)
	}
}

func (b *bot) threadDestination(jid, threadID, threadRoot, title string) (string, error) {
	if threadID != "" {
		b.rename(threadID, threadName(title))
		return threadID, nil
	}
	channel := chanID(jid)
	if threadRoot == "" || strings.HasPrefix(jid, "discord:dm/") {
		return channel, nil
	}
	thread, err := b.threadFrom(channel, threadRoot, title)
	if err != nil {
		return "", classifySendErr(err, "")
	}
	b.advanceCursor(cursorJID(jid, thread), thread)
	return thread, nil
}

// SendVoice attaches the synthesized audio as a Discord file. Discord
// has no native push-to-talk in chat, but inline audio attachments
// (.ogg/.opus) play with a built-in player, which is the closest
// equivalent. The agent picks send_voice when the persona is voice-first
// or the inbound was voice; we deliver a clickable audio bubble.
func (b *bot) SendVoice(jid, audioPath, caption, threadID, threadRoot, title string) (string, error) {
	chID, err := b.threadDestination(jid, threadID, threadRoot, title)
	if err != nil {
		return "", err
	}
	return b.sendUpload(jid, audioPath, filepath.Base(audioPath), chID, caption, "audio/ogg")
}

func (b *bot) SendFile(jid, path, name, caption, _, threadID, threadRoot, title string) (string, error) {
	chID, err := b.threadDestination(jid, threadID, threadRoot, title)
	if err != nil {
		return "", err
	}
	if name == "" {
		name = filepath.Base(path)
	}
	return b.sendUpload(jid, path, name, chID, caption, discordMimeFor(name))
}

func (b *bot) sendUpload(jid, path, name, chID, caption, contentType string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("discord open file: %w", err)
	}
	defer func() { _ = f.Close() }()
	msg, err := b.session.ChannelMessageSendComplex(chID, &discordgo.MessageSend{
		Content: caption,
		Files: []*discordgo.File{{
			Name:        name,
			ContentType: contentType,
			Reader:      f,
		}},
	})
	if err != nil {
		return "", classifySendErr(err, "")
	}
	if msg != nil {
		b.advanceCursor(cursorJID(jid, chID), msg.ID)
		return msg.ID, nil
	}
	return "", nil
}

// discordMimeFor maps known extensions to MIME types so Discord's UI
// renders rich previews (image bubble, video player, audio player)
// instead of a blank attachment chip. Unknown → empty string ⇒ Discord
// picks application/octet-stream and the user sees a generic file.
func discordMimeFor(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".mp4":
		return "video/mp4"
	case ".mov":
		return "video/quicktime"
	case ".webm":
		return "video/webm"
	case ".mp3":
		return "audio/mpeg"
	case ".ogg", ".opus":
		return "audio/ogg"
	case ".m4a":
		return "audio/mp4"
	case ".flac":
		return "audio/flac"
	case ".pdf":
		return "application/pdf"
	}
	return ""
}

// Typing keys the refresher by the channel it types in: the thread when the
// turn has a topic, else the parent channel (BUGS L882).
func (b *bot) Typing(jid, topic string, on bool) { b.typing.Set(typingChannel(jid, topic), on) }

func typingChannel(jid, topic string) string {
	if topic != "" {
		return topic
	}
	return chanID(jid)
}

func (b *bot) Post(req chanlib.PostRequest) (string, error) {
	if len(req.MediaPaths) > 0 {
		return "", chanlib.Unsupported("post", "discord",
			"Discord post does not bundle media. Call `send_file` per attachment.")
	}
	return b.Send(chanlib.SendRequest{ChatJID: req.ChatJID, Content: req.Content})
}

func (b *bot) Like(req chanlib.LikeRequest) error {
	emoji := req.Reaction
	if emoji == "" {
		emoji = "👍"
	}
	if err := b.session.MessageReactionAdd(chanID(req.ChatJID), req.TargetID, emoji); err != nil {
		return fmt.Errorf("discord like: %w", err)
	}
	return nil
}

func (b *bot) Delete(req chanlib.DeleteRequest) error {
	channel := chanID(req.ChatJID)
	if req.ThreadID != "" {
		channel = req.ThreadID
	}
	if err := b.session.ChannelMessageDelete(channel, req.TargetID); err != nil {
		return fmt.Errorf("discord delete: %w", err)
	}
	return nil
}

func (b *bot) Forward(chanlib.ForwardRequest) (string, error) {
	return "", chanlib.Unsupported("forward", "discord",
		"Discord has no native forward. Use `send(jid=<target>, content=\"<quoted text>\\n\\n— from <source>\")` to relay manually.")
}

// Quote: same-channel reply with own commentary referencing the source.
func (b *bot) Quote(req chanlib.QuoteRequest) (string, error) {
	msg, err := b.session.ChannelMessageSendReply(
		chanID(req.ChatJID), req.Comment,
		&discordgo.MessageReference{MessageID: req.SourceMsgID},
	)
	if err != nil {
		return "", fmt.Errorf("discord quote: %w", err)
	}
	if msg == nil {
		return "", nil
	}
	b.advanceCursor(cursorJID(req.ChatJID, chanID(req.ChatJID)), msg.ID)
	return msg.ID, nil
}

func (b *bot) Dislike(chanlib.DislikeRequest) error {
	return chanlib.Unsupported("dislike", "discord",
		"Discord uses emoji reactions, not a downvote primitive. Use `like(target_id=..., emoji=\"👎\")` (or any negative emoji like 💩, 😡) to express disagreement.")
}

func (b *bot) Edit(req chanlib.EditRequest) error {
	channel := chanID(req.ChatJID)
	if req.ThreadID != "" {
		channel = req.ThreadID
	}
	if _, err := b.session.ChannelMessageEdit(channel, req.TargetID, req.Content); err != nil {
		return fmt.Errorf("discord edit: %w", err)
	}
	return nil
}

func (b *bot) Pin(req chanlib.PinRequest) error {
	if err := b.session.ChannelMessagePin(chanID(req.ChatJID), req.TargetID); err != nil {
		return fmt.Errorf("discord pin: %w", err)
	}
	return nil
}

func (b *bot) Unpin(req chanlib.UnpinRequest) error {
	if req.All {
		return chanlib.Unsupported("unpin_all", "discord",
			"Discord has no bulk-unpin primitive. Call `unpin_message(target_id=...)` per pinned message id (fetch via channel.messages.pins on the Discord side).")
	}
	if err := b.session.ChannelMessageUnpin(chanID(req.ChatJID), req.TargetID); err != nil {
		return fmt.Errorf("discord unpin: %w", err)
	}
	return nil
}

// discordEpochMs is the Discord snowflake epoch (2015-01-01T00:00:00Z).
const discordEpochMs = 1420070400000

func (b *bot) FetchHistory(req chanlib.HistoryRequest) (chanlib.HistoryResponse, error) {
	chID := chanID(req.ChatJID)
	if chID == "" {
		return chanlib.HistoryResponse{}, fmt.Errorf("invalid chat_jid")
	}
	limit := req.Limit
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	var beforeID string
	if !req.Before.IsZero() {
		ms := max(req.Before.UnixMilli()-discordEpochMs, 0)
		beforeID = fmt.Sprintf("%d", ms<<22)
	}
	msgs, err := b.session.ChannelMessages(chID, limit, beforeID, "", "")
	if err != nil {
		return chanlib.HistoryResponse{}, fmt.Errorf("discord history: %w", err)
	}
	out := make([]chanlib.InboundMsg, 0, len(msgs))
	for _, m := range msgs {
		if m == nil || m.Author == nil {
			continue
		}
		content, atts := buildAttachments(context.Background(), m.Attachments, m.Content,
			b.cfg.ListenURL, b.files)
		if content == "" && len(atts) == 0 {
			continue
		}
		content = replaceMentions(content, b.cfg.AssistantName, b.session.State.User, m.Mentions)
		var replyTo string
		if m.MessageReference != nil {
			replyTo = m.MessageReference.MessageID
		}
		out = append(out, chanlib.InboundMsg{
			ID:          m.ID,
			ChatJID:     req.ChatJID,
			Sender:      "discord:user/" + m.Author.ID,
			SenderName:  m.Author.Username,
			Content:     content,
			Timestamp:   m.Timestamp.Unix(),
			ReplyTo:     replyTo,
			Attachments: atts,
			ChatName:    b.channelName(chID),
		})
	}
	return chanlib.HistoryResponse{Source: "platform", Messages: out}, nil
}

func (b *bot) sendTyping(ch string) bool {
	if err := b.session.ChannelTyping(ch); err != nil {
		slog.Warn("discord typing failed", "channel", ch, "err", err)
		return false
	}
	return true
}

func classifySendErr(err error, firstID string) error {
	var rest *discordgo.RESTError
	var limited *discordgo.RateLimitError
	var failure retry.Failure
	refused, invalid := false, false
	if errors.As(err, &limited) {
		failure = retry.Failure{Kind: "transient", RetryAt: time.Now().Add(limited.RetryAfter)}
		refused = true
	} else if errors.As(err, &rest) && rest.Response != nil {
		code := rest.Response.StatusCode
		failure = retry.HTTPFailure(code, rest.Response.Header.Get("Retry-After"), nil, time.Now())
		refused = code >= 400 && code < 500 && code != 408
		invalid = failure.Kind == "permanent" && code >= 400 && code < 500
		if code == 401 {
			err = fmt.Errorf("discord rejects the bot token; an operator sets a valid DISCORD_TOKEN: %w", err)
		}
	} else {
		return fmt.Errorf("discord send: %w", err)
	}
	wrapped := &retry.Error{Failure: failure, Err: err}
	if invalid {
		err = fmt.Errorf("%w: %w", chanlib.ErrInvalidRequest, wrapped)
	} else {
		err = wrapped
	}
	if firstID == "" && refused {
		return fmt.Errorf("%w: %w", chanlib.ErrNotDelivered, err)
	}
	return err
}

// isMentioned returns true when the bot is in the Discord-populated
// Mentions list — i.e. the user typed `@<bot>` in body. Reply-to-bot
// promotion lives in gateway/api (ROUTING.md), driven by ReplyTo + the
// stored is_bot_message column; no per-adapter ring buffer needed.
func (b *bot) isMentioned(m *discordgo.MessageCreate) bool {
	botID := b.session.State.User.ID
	for _, u := range m.Mentions {
		if u != nil && u.ID == botID {
			return true
		}
	}
	return false
}

// replaceMentions rewrites raw mention tokens to readable names: every
// mentioned user becomes @Username (resolved from the message's Mentions list,
// which Discord populates for every in-content mention). Unresolved tokens stay
// verbatim.
//
// The bot's OWN mention is DROPPED, not rewritten. Rendering it as
// @<assistant name> put an `@name` at the head of every mention-triggered
// message, and routd's prefix layer reads a leading `@name` as a delegation to
// the child group of that name: one sloth message produced 7 `@prefix: child
// group not found` warnings, and a child group actually named after the
// assistant would turn every plain mention into a silent delegation (BUGS
// L158). The `verb=mention` trigger already carries "the bot was addressed";
// the text does not have to.
//
// A message that is nothing BUT the mention falls back to the bare assistant
// name — routd rejects empty content with 400, so a bare ping must keep some
// text. With no assistant name configured the raw token stays, unchanged.
func replaceMentions(content, assistantName string, self *discordgo.User, mentions []*discordgo.User) string {
	if self != nil {
		if s := dropMention(content, self.ID); strings.TrimSpace(s) != "" {
			content = s
		} else if assistantName != "" {
			content = assistantName
		}
	}
	for _, u := range mentions {
		if u == nil || u.Username == "" {
			continue
		}
		at := "@" + u.Username
		content = strings.ReplaceAll(content, "<@"+u.ID+">", at)
		content = strings.ReplaceAll(content, "<@!"+u.ID+">", at)
	}
	return content
}

// dropMention removes one user's mention tokens together with a single adjacent
// space, so the removal leaves neither a doubled space nor a leading one. It
// touches only the token, never the surrounding formatting.
func dropMention(content, id string) string {
	for _, tok := range []string{"<@" + id + ">", "<@!" + id + ">"} {
		content = strings.ReplaceAll(content, tok+" ", "")
		content = strings.ReplaceAll(content, " "+tok, "")
		content = strings.ReplaceAll(content, tok, "")
	}
	return content
}
