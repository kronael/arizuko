package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf16"

	tgbotapi "github.com/matterbridge/telegram-bot-api/v6"

	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/retry"
	"github.com/kronael/arizuko/settings"
)

type bot struct {
	api       *tgbotapi.BotAPI
	cfg       config
	cancel    context.CancelFunc
	done      chan struct{}
	mentionRe *regexp.Regexp
	typing    *chanlib.TypingRefresher
	offsetMu  sync.Mutex
	// saveFailStreak counts consecutive saveOffset failures, guarded by offsetMu.
	// A lone failure is logged and ignored (transient write hiccups happen); a
	// run of maxSaveFailStreak means the mount is persistently broken (full or
	// read-only disk) and every further update would be re-answered on the next
	// restart, so the process exits loudly instead of polling on regardless.
	saveFailStreak int
	// connected reflects the long-poll liveness to Telegram's Bot API.
	// Set true after getMe in newBot; cleared when the updates channel closes
	// (auth revocation or unrecoverable transport failure).
	connected     atomic.Bool
	refused       atomic.Bool
	lastInboundAt atomic.Int64
}

func (b *bot) isConnected() bool    { return b.connected.Load() }
func (b *bot) LastInboundAt() int64 { return b.lastInboundAt.Load() }

func (b *bot) AdapterFault() string {
	if b.refused.Load() {
		return chanlib.CredentialStatus(settings.ErrInvalid)
	}
	return ""
}

func telegramRefused(err error) bool {
	var rejected *tgbotapi.Error
	return errors.As(err, &rejected) && (rejected.Code == 401 || rejected.Code == 404 || rejected.Code == 403)
}

func newBot(ctx context.Context, cfg config) (*bot, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	client := telegramClient{client: &http.Client{Timeout: 45 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	api, err := tgbotapi.NewBotAPIWithClient(cfg.TelegramToken, tgbotapi.APIEndpoint,
		telegramClient{client: client.client, startup: ctx})
	if err != nil {
		if telegramRefused(err) {
			return nil, settings.ErrInvalid
		}
		return nil, settings.ErrUnavailable
	}
	api.Client = client
	slog.Info("telegram connected", "id", api.Self.ID, "username", api.Self.UserName)
	b := &bot{api: api, cfg: cfg, done: make(chan struct{})}
	b.connected.Store(true)
	b.lastInboundAt.Store(time.Now().Unix())
	b.typing = chanlib.NewTypingRefresher(5*time.Second, chanlib.DefaultTypingMaxTTL, b.sendTyping)
	if cfg.AssistantName != "" {
		b.mentionRe = regexp.MustCompile(
			fmt.Sprintf(`(?i)^@%s\b`, regexp.QuoteMeta(cfg.AssistantName)))
	}
	return b, nil
}

type telegramClient struct {
	client  *http.Client
	startup context.Context
}

func (c telegramClient) Do(req *http.Request) (*http.Response, error) {
	if c.startup != nil {
		req = req.WithContext(c.startup)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, errors.New("telegram request failed")
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusForbidden {
		// The response may repeat the credential from the URL.
		_ = resp.Body.Close()
		return nil, &tgbotapi.Error{Code: resp.StatusCode, Message: "Telegram request refused"}
	}
	return resp, nil
}

// loadOffset reads the persisted getUpdates offset. An absent file is a genuine
// first run: offset 0, which makes Telegram send its whole retained queue. A
// file that exists but cannot be read or parsed is NOT a first run — silently
// falling back to 0 there re-delivers up to 24h of updates and the agent answers
// every one of them again, so it errors and the adapter refuses to poll.
func (b *bot) loadOffset() (int, error) {
	if b.cfg.StateFile == "" {
		return 0, nil // persistence disabled; saveOffset is a no-op too
	}
	data, err := os.ReadFile(b.cfg.StateFile)
	if os.IsNotExist(err) {
		slog.Info("no saved telegram offset; starting from the queued backlog",
			"state_file", b.cfg.StateFile)
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read offset state %s: %w", b.cfg.StateFile, err)
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return 0, fmt.Errorf("parse offset state %s: %w", b.cfg.StateFile, err)
	}
	return n, nil
}

// maxSaveFailStreak is how many consecutive saveOffset failures teled tolerates
// before treating the mount as persistently broken rather than transiently busy.
const maxSaveFailStreak = 3

// fatalExit is os.Exit, indirected so tests can assert the escalation fires
// without killing the test binary.
var fatalExit = os.Exit

// atomic write: tmp + fsync + rename so a crash never leaves a partial file. A single
// failure is logged and swallowed — transient write hiccups must not crash-loop the
// poll goroutine. maxSaveFailStreak consecutive failures means the mount is actually
// broken, so the process exits now instead: that bounds the replay to the updates
// since the last good save rather than up to 24h, and surfaces the failure loudly via
// the restart, where a Warn log would sit unread.
func (b *bot) saveOffset(offset int) {
	if b.cfg.StateFile == "" {
		return
	}
	b.offsetMu.Lock()
	defer b.offsetMu.Unlock()
	tmp := b.cfg.StateFile + ".tmp"
	if err := writeAtomic(tmp, b.cfg.StateFile, strconv.Itoa(offset)); err != nil {
		b.saveFailStreak++
		slog.Warn("offset save failed", "err", err, "consecutive", b.saveFailStreak)
		if b.saveFailStreak >= maxSaveFailStreak {
			slog.Error("offset save failing persistently; exiting so the mount problem is visible",
				"consecutive", b.saveFailStreak, "state_file", b.cfg.StateFile)
			fatalExit(1)
		}
		return
	}
	b.saveFailStreak = 0
}

func writeAtomic(tmp, dst, content string) error {
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			_ = f.Close()
			_ = os.Remove(tmp)
		}
	}()
	if _, err := f.WriteString(content); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	ok = true
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// do wraps MakeRequest for methods not yet in tgbotapi v6.5's typed surface.
func (b *bot) do(method string, params tgbotapi.Params) (json.RawMessage, error) {
	resp, err := b.api.MakeRequest(method, params)
	if err != nil {
		return nil, err
	}
	return resp.Result, nil
}

// rawUpdate adds MessageReaction (Bot API 6.4) absent from tgbotapi v6.5.
type rawUpdate struct {
	UpdateID        int                     `json:"update_id"`
	Message         *tgbotapi.Message       `json:"message,omitempty"`
	MessageReaction *messageReactionUpdated `json:"message_reaction,omitempty"`
	CallbackQuery   *tgbotapi.CallbackQuery `json:"callback_query,omitempty"`
}

type reactionType struct {
	Type  string `json:"type"`
	Emoji string `json:"emoji,omitempty"`
}

type messageReactionUpdated struct {
	Chat struct {
		ID int64 `json:"id"`
	} `json:"chat"`
	MessageID   int            `json:"message_id"`
	User        *tgbotapi.User `json:"user,omitempty"`
	Date        int64          `json:"date"`
	OldReaction []reactionType `json:"old_reaction"`
	NewReaction []reactionType `json:"new_reaction"`
}

func (b *bot) poll(ctx context.Context, rc *chanlib.RouterClient, offset int) {
	defer close(b.done)
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		updates, err := b.fetchUpdates(offset)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			b.connected.Store(false)
			if telegramRefused(err) {
				if !b.refused.Swap(true) {
					slog.Error("telegram credential refused")
				}
			} else {
				slog.Warn("getUpdates failed", "err", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(3 * time.Second):
			}
			continue
		}
		b.refused.Store(false)
		b.connected.Store(true)
		for _, u := range updates {
			delivered := true
			switch {
			case u.Message != nil:
				delivered = b.handle(u.Message, rc)
			case u.MessageReaction != nil:
				delivered = b.handleReaction(u.MessageReaction, rc)
			case u.CallbackQuery != nil:
				delivered = b.handlePress(u.CallbackQuery, rc)
			}
			if delivered {
				offset = u.UpdateID + 1
				b.saveOffset(offset)
			} else {
				break // stop advancing; Telegram redelivers on next poll
			}
		}
	}
}

func (b *bot) fetchUpdates(offset int) ([]rawUpdate, error) {
	result, err := b.do("getUpdates", tgbotapi.Params{
		"offset":          strconv.Itoa(offset),
		"timeout":         "30",
		"allowed_updates": `["message","message_reaction","callback_query"]`,
	})
	if err != nil {
		return nil, err
	}
	var out []rawUpdate
	if err := json.Unmarshal(result, &out); err != nil {
		return nil, fmt.Errorf("decode updates: %w", err)
	}
	return out, nil
}

func (b *bot) handleReaction(r *messageReactionUpdated, rc *chanlib.RouterClient) bool {
	old := map[string]bool{}
	for _, e := range r.OldReaction {
		if e.Type == "emoji" {
			old[e.Emoji] = true
		}
	}
	for _, e := range r.NewReaction {
		if e.Type != "emoji" || old[e.Emoji] {
			continue
		}
		jid := chatJIDFromID(r.Chat.ID, b.api.Self.ID)
		im := chanlib.InboundMsg{
			ID:         jid + "/" + strconv.Itoa(r.MessageID) + ":r:" + e.Emoji,
			ChatJID:    jid,
			Sender:     "telegram:user/" + userID(r.User),
			SenderName: userName(r.User),
			Content:    e.Emoji,
			Timestamp:  r.Date,
			Verb:       chanlib.ClassifyEmoji(e.Emoji),
			ReplyTo:    jid + "/" + strconv.Itoa(r.MessageID),
			Reaction:   e.Emoji,
			IsGroup:    r.Chat.ID < 0,
		}
		if err := rc.SendMessage(im); err != nil {
			slog.Error("deliver reaction failed", "jid", jid, "err", err)
			return false
		}
		b.lastInboundAt.Store(time.Now().Unix())
	}
	return true
}

// handlePress delivers an inline-keyboard press as the inbound message its Data
// would be if typed (chanlib.Option).
func (b *bot) handlePress(q *tgbotapi.CallbackQuery, rc *chanlib.RouterClient) bool {
	// answerCallbackQuery only clears the client's spinner, so its failure must
	// not stop the press.
	if _, err := b.do("answerCallbackQuery", tgbotapi.Params{"callback_query_id": q.ID}); err != nil {
		slog.Warn("answerCallbackQuery failed", "err", err)
	}
	if q.Message == nil || q.Message.Chat == nil || q.Data == "" {
		return true // nothing to route; do not stall the offset on it
	}
	msg := q.Message
	jid := chatJIDFromID(msg.Chat.ID, b.api.Self.ID)
	promptID := jid + "/" + strconv.Itoa(msg.MessageID)
	im := chanlib.InboundMsg{
		ID:         promptID + ":cb:" + q.ID,
		ChatJID:    jid,
		Sender:     "telegram:user/" + userID(q.From),
		SenderName: userName(q.From),
		Content:    q.Data,
		Timestamp:  time.Now().Unix(),
		Topic:      topicOf(msg),
		ReplyTo:    promptID,
		IsGroup:    msg.Chat.ID < 0,
		ChatName:   msg.Chat.Title,
	}
	if err := rc.SendMessage(im); err != nil {
		slog.Error("deliver press failed", "jid", jid, "err", err)
		return false
	}
	b.lastInboundAt.Store(time.Now().Unix())
	return true
}

func (b *bot) stop() {
	if b.cancel != nil {
		b.cancel()
	}
	b.typing.Stop()
	select { // wait for in-flight saveOffset to complete
	case <-b.done:
	case <-time.After(5 * time.Second):
		slog.Warn("poll goroutine did not exit within timeout")
	}
}

func (b *bot) handle(msg *tgbotapi.Message, rc *chanlib.RouterClient) bool {
	// Drop self only — third-party bots in the same group must reach the gateway so
	// routes can `?observe` them. The pre-fix behavior filtered every `From.IsBot=true`,
	// which silently dropped legitimate bot-published content (witnessed on sloth/main:
	// zero DeeperDexBot messages despite the bot posting daily).
	if msg.From != nil && msg.From.ID == b.api.Self.ID {
		return true
	}
	jid := chatJIDFromID(msg.Chat.ID, b.api.Self.ID)

	res := extractMedia(msg, b.cfg.ListenURL)
	content := res.content
	if content == "" {
		content = msg.Text
		if content == "" {
			content = msg.Caption
		}
	}
	if content == "" {
		return true
	}

	// Check for @bot mention in groups — set verb="mention" so routing rules
	// can distinguish explicit engagement from ambient messages (consistent
	// with slakd/discd). Also rewrite @username to @AssistantName.
	isGroup := msg.Chat.ID < 0
	verb := ""
	text, entities := msg.Text, msg.Entities
	if text == "" {
		text, entities = msg.Caption, msg.CaptionEntities
	}
	if b.api.Self.UserName != "" {
		mention := "@" + b.api.Self.UserName
		for _, e := range entities {
			if e.Type == "mention" && strings.EqualFold(entity(text, e), mention) {
				if isGroup {
					verb = "mention"
				}
				if b.mentionRe != nil && !b.mentionRe.MatchString(content) {
					content = "@" + b.cfg.AssistantName + " " + content
				}
				break
			}
		}
	}

	im := chanlib.InboundMsg{
		ID:          jid + "/" + strconv.Itoa(msg.MessageID),
		ChatJID:     jid,
		Sender:      "telegram:user/" + userID(msg.From),
		SenderName:  userName(msg.From),
		Content:     content,
		Verb:        verb,
		Timestamp:   int64(msg.Date),
		Topic:       topicOf(msg),
		Attachments: res.attachments,
		IsGroup:     isGroup,
		ChatName:    msg.Chat.Title,
	}
	if r := msg.ReplyToMessage; r != nil {
		im.ReplyTo = jid + "/" + strconv.Itoa(r.MessageID)
		im.ReplyToSender = userName(r.From)
		im.ReplyToText = r.Text
		if im.ReplyToText == "" {
			im.ReplyToText = r.Caption
		}
	}
	if err := rc.SendMessage(im); err != nil {
		slog.Error("deliver failed", "jid", jid, "err", err)
		return false
	}
	b.lastInboundAt.Store(time.Now().Unix())
	slog.Debug("inbound", "chat_jid", jid, "sender_jid", im.Sender, "message_id", im.ID, "content_len", len(content))
	return true
}

func topicOf(msg *tgbotapi.Message) string {
	if msg.MessageThreadID == 0 {
		return ""
	}
	return strconv.Itoa(msg.MessageThreadID)
}

// buttons draws the options as an inline keyboard, one per row, or nil when
// there are none.
func buttons(options []chanlib.Option) any {
	if len(options) == 0 {
		return nil
	}
	// One row: a verdict is a choice BETWEEN the answers, and stacking them
	// reads as a list of separate actions. Telegram allows 8 to a row.
	row := make([]tgbotapi.InlineKeyboardButton, 0, len(options))
	for _, o := range options[:min(len(options), 8)] {
		row = append(row, tgbotapi.NewInlineKeyboardButtonData(o.Label, o.Send()))
	}
	return tgbotapi.NewInlineKeyboardMarkup(row)
}

func (b *bot) Send(req chanlib.SendRequest) (string, error) {
	id, err := parseChatID(req.ChatJID, b.api.Self.ID)
	if err != nil {
		return "", err
	}
	replyMsgID := 0
	if req.ReplyTo != "" {
		raw := req.ReplyTo
		if _, last, found := strings.CutLast(raw, "/"); found {
			raw = last
		}
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
			replyMsgID = int(n)
		}
	}
	msgThreadID := 0
	if req.ThreadID != "" {
		if n, err := strconv.Atoi(req.ThreadID); err == nil {
			msgThreadID = n
		}
	}
	var firstID string
	chunks := chanlib.Chunk(req.Content, 4096)
	// Chunk the plain source so HTML and plain-fallback share the same
	// boundaries: a chunk that fails HTML parsing (400, e.g. a tag split
	// across the 4096 limit) retries as plain text on its own — never
	// re-sending earlier chunks that already landed (which duplicated them).
	for i, p := range chunks {
		chunkReply := replyMsgID // 0 after the first chunk
		replyMsgID = 0           // only first chunk replies
		// The buttons ride the LAST chunk so they sit under the whole prompt.
		var keys any
		if i == len(chunks)-1 {
			keys = buttons(req.Options)
		}
		sentID, err := b.sendHTML(p, firstID, func(text, parseMode string) (string, error) {
			m := tgbotapi.NewMessage(id, text)
			m.ParseMode = parseMode
			m.ReplyMarkup = keys
			if chunkReply != 0 {
				m.ReplyToMessageID = chunkReply
			}
			if msgThreadID != 0 {
				m.MessageThreadID = msgThreadID
			}
			sent, err := b.api.Send(m)
			if err != nil {
				return "", err
			}
			return strconv.Itoa(sent.MessageID), nil
		})
		if err != nil {
			return "", err
		}
		if firstID == "" {
			firstID = sentID
		}
	}
	slog.Debug("send", "chat_jid", req.ChatJID, "message_id", firstID, "source", "telegram")
	return firstID, nil
}

func (b *bot) sendHTML(plain, firstID string, send func(text, parseMode string) (string, error)) (string, error) {
	rendered := mdToHTML(plain)
	mode := ""
	if rendered != "" {
		mode = "HTML"
	}
	id, err := send(rendered, mode)
	if err != nil {
		var tgErr *tgbotapi.Error
		if errors.As(err, &tgErr) && tgErr.Code == 400 && rendered != plain {
			id, err = send(plain, "")
		}
		if err != nil {
			return "", classifySendErr(err, firstID)
		}
	}
	return id, nil
}

func classifySendErr(err error, firstID string) error {
	var tgErr *tgbotapi.Error
	if errors.As(err, &tgErr) {
		failure := retry.HTTPFailure(tgErr.Code, strconv.Itoa(tgErr.RetryAfter), nil, time.Now())
		err = &retry.Error{Failure: failure, Err: err}
		if tgErr.Code == 400 || tgErr.Code == 403 {
			err = fmt.Errorf("%w: %w", chanlib.ErrInvalidRequest, err)
		}
		if firstID == "" && tgErr.Code >= 400 && tgErr.Code < 500 && tgErr.Code != 408 {
			return fmt.Errorf("%w: %w", chanlib.ErrNotDelivered, err)
		}
	}
	return fmt.Errorf("telegram send: %w", err)
}

func (b *bot) SendFile(jid, path, name, caption, replyTo, threadID, _, _ string) (string, error) {
	id, err := parseChatID(jid, b.api.Self.ID)
	if err != nil {
		return "", err
	}
	tid := threadMsgID(threadID)
	reply := replyMsgID(replyTo)
	ext := fileExt(path, name)
	return b.sendHTML(caption, "", func(text, parseMode string) (string, error) {
		return b.requestUpload(fileMessage(id, tid, reply, ext, path, text, parseMode))
	})
}

// replyMsgID reads the Telegram message id out of a reply target; 0 means none.
func replyMsgID(replyTo string) int {
	if _, last, found := strings.CutLast(replyTo, "/"); found {
		replyTo = last
	}
	n, err := strconv.Atoi(replyTo)
	if err != nil {
		return 0
	}
	return n
}

func fileExt(path, name string) string {
	if ext := filepath.Ext(name); ext != "" {
		return strings.ToLower(ext)
	}
	return strings.ToLower(filepath.Ext(path))
}

// SendAlbum sends the items as one media group. Telegram groups photos with
// videos, documents only with documents and audio only with audio, and refuses
// any other mix.
func (b *bot) SendAlbum(jid string, items []chanlib.AlbumItem, replyTo, threadID, _, _ string) ([]string, error) {
	if len(items) < chanlib.AlbumMin || len(items) > chanlib.AlbumMax {
		return nil, fmt.Errorf("%w: telegram album requires %d to %d files",
			chanlib.ErrInvalidRequest, chanlib.AlbumMin, chanlib.AlbumMax)
	}
	id, err := parseChatID(jid, b.api.Self.ID)
	if err != nil {
		return nil, err
	}
	marked := false
	send := func(html bool) ([]string, error) {
		media := make([]any, len(items))
		for i, it := range items {
			caption, mode := it.Caption, ""
			if html && caption != "" {
				caption, mode = mdToHTML(caption), "HTML"
				marked = marked || caption != it.Caption
			}
			media[i] = albumMedia(it, caption, mode)
		}
		cfg := tgbotapi.NewMediaGroup(id, media)
		cfg.MessageThreadID = threadMsgID(threadID)
		cfg.ReplyToMessageID = replyMsgID(replyTo)
		var sent []tgbotapi.Message
		if err := b.request(cfg, &sent); err != nil {
			return nil, err
		}
		ids := make([]string, len(sent))
		for i, m := range sent {
			ids[i] = strconv.Itoa(m.MessageID)
		}
		return ids, nil
	}
	ids, err := send(true)
	var tgErr *tgbotapi.Error
	if errors.As(err, &tgErr) && tgErr.Code == 400 && marked {
		ids, err = send(false)
	}
	if err != nil {
		return nil, classifySendErr(err, "")
	}
	return ids, nil
}

func albumMedia(it chanlib.AlbumItem, caption, parseMode string) any {
	f := tgbotapi.FilePath(it.Path)
	switch fileExt(it.Path, it.Name) {
	case ".png", ".jpg", ".jpeg", ".webp":
		m := tgbotapi.NewInputMediaPhoto(f)
		m.Caption, m.ParseMode = caption, parseMode
		return m
	case ".mp4", ".mov", ".webm":
		m := tgbotapi.NewInputMediaVideo(f)
		m.Caption, m.ParseMode = caption, parseMode
		return m
	case ".mp3", ".m4a", ".flac", ".ogg":
		m := tgbotapi.NewInputMediaAudio(f)
		m.Caption, m.ParseMode = caption, parseMode
		return m
	default:
		m := tgbotapi.NewInputMediaDocument(f)
		m.Caption, m.ParseMode = caption, parseMode
		return m
	}
}

func fileMessage(id int64, tid, reply int, ext, path, caption, parseMode string) tgbotapi.Chattable {
	f := tgbotapi.FilePath(path)
	switch ext {
	case ".png", ".jpg", ".jpeg", ".webp":
		p := tgbotapi.NewPhoto(id, f)
		p.Caption = caption
		p.ParseMode = parseMode
		p.MessageThreadID = tid
		p.ReplyToMessageID = reply
		return p
	case ".mp4", ".mov", ".webm":
		v := tgbotapi.NewVideo(id, f)
		v.Caption = caption
		v.ParseMode = parseMode
		v.MessageThreadID = tid
		v.ReplyToMessageID = reply
		return v
	case ".gif":
		a := tgbotapi.NewAnimation(id, f)
		a.Caption = caption
		a.ParseMode = parseMode
		a.MessageThreadID = tid
		a.ReplyToMessageID = reply
		return a
	case ".mp3", ".m4a", ".flac", ".ogg":
		// .ogg goes here as music attachment; voice notes use SendVoice
		// (separate MCP tool / endpoint with sendVoice/ptt semantics).
		a := tgbotapi.NewAudio(id, f)
		a.Caption = caption
		a.ParseMode = parseMode
		a.MessageThreadID = tid
		a.ReplyToMessageID = reply
		return a
	default:
		d := tgbotapi.NewDocument(id, f)
		d.Caption = caption
		d.ParseMode = parseMode
		d.MessageThreadID = tid
		d.ReplyToMessageID = reply
		return d
	}
}

func (b *bot) requestUpload(m tgbotapi.Chattable) (string, error) {
	var sent tgbotapi.Message
	if err := b.request(m, &sent); err != nil {
		return "", err
	}
	return strconv.Itoa(sent.MessageID), nil
}

// request runs one Bot API call and decodes its result into out. An upload
// reports the error code only on the response, so it is copied onto the error.
func (b *bot) request(m tgbotapi.Chattable, out any) error {
	resp, err := b.api.Request(m)
	if err != nil {
		var apiErr *tgbotapi.Error
		if resp != nil && errors.As(err, &apiErr) && apiErr.Code == 0 {
			apiErr.Code = resp.ErrorCode
		}
		return err
	}
	if err := json.Unmarshal(resp.Result, out); err != nil {
		return fmt.Errorf("telegram upload: %w", err)
	}
	return nil
}

func (b *bot) sendUpload(m tgbotapi.Chattable) (string, error) {
	id, err := b.requestUpload(m)
	if err != nil {
		return "", classifySendErr(err, "")
	}
	return id, nil
}

// threadMsgID parses a Telegram forum-topic id; 0 means no thread.
func threadMsgID(threadID string) int {
	if threadID == "" {
		return 0
	}
	n, err := strconv.Atoi(threadID)
	if err != nil {
		return 0
	}
	return n
}

func (b *bot) SendVoice(jid, audioPath, caption, threadID, _, _ string) (string, error) {
	id, err := parseChatID(jid, b.api.Self.ID)
	if err != nil {
		return "", err
	}
	v := tgbotapi.NewVoice(id, tgbotapi.FilePath(audioPath))
	v.Caption = caption
	v.MessageThreadID = threadMsgID(threadID)
	return b.sendUpload(v)
}

func (b *bot) Typing(jid, _ string, on bool) { b.typing.Set(jid, on) }

// Forward: source_msg_id must be "<sourceChatJid>|<msgId>".
func (b *bot) Forward(req chanlib.ForwardRequest) (string, error) {
	parts := strings.SplitN(req.SourceMsgID, "|", 2)
	if len(parts) != 2 {
		return "", chanlib.Unsupported("forward", "telegram",
			"telegram forward needs source_msg_id formatted as \"<sourceChatJid>|<messageId>\".")
	}
	fromID, err := parseChatID(parts[0], b.api.Self.ID)
	if err != nil {
		return "", fmt.Errorf("telegram forward: source chat: %w", err)
	}
	msgID, err := strconv.Atoi(parts[1])
	if err != nil {
		return "", fmt.Errorf("telegram forward: message id: %w", err)
	}
	toID, err := parseChatID(req.TargetJID, b.api.Self.ID)
	if err != nil {
		return "", fmt.Errorf("telegram forward: target chat: %w", err)
	}
	cfg := tgbotapi.NewForward(toID, fromID, msgID)
	sent, err := b.api.Send(cfg)
	if err != nil {
		return "", fmt.Errorf("telegram forward: %w", err)
	}
	return strconv.Itoa(sent.MessageID), nil
}

func (b *bot) Quote(chanlib.QuoteRequest) (string, error) {
	return "", chanlib.Unsupported("quote", "telegram",
		"Telegram has no quote primitive. Use `reply(replyToId=...)` to thread, or `send` referencing the source.")
}

func (b *bot) Dislike(chanlib.DislikeRequest) error {
	return chanlib.Unsupported("dislike", "telegram",
		"Telegram uses emoji reactions, not a downvote primitive. Use `like(target_id=..., emoji=\"👎\")` to express disagreement.")
}

func (b *bot) Like(req chanlib.LikeRequest) error {
	emoji := req.Reaction
	if emoji == "" {
		emoji = "👍"
	}
	return b.setReaction(req.ChatJID, req.TargetID, emoji, "like")
}

func (b *bot) setReaction(chatJID, targetID, emoji, tool string) error {
	chatID, err := parseChatID(chatJID, b.api.Self.ID)
	if err != nil {
		return fmt.Errorf("telegram %s: %w", tool, err)
	}
	msgID, err := strconv.Atoi(targetID)
	if err != nil {
		return fmt.Errorf("telegram %s: invalid target_id: %w", tool, err)
	}
	_, err = b.do("setMessageReaction", tgbotapi.Params{
		"chat_id":    strconv.FormatInt(chatID, 10),
		"message_id": strconv.Itoa(msgID),
		"reaction":   fmt.Sprintf(`[{"type":"emoji","emoji":%q}]`, emoji),
	})
	if err != nil {
		return fmt.Errorf("telegram %s: %w", tool, err)
	}
	return nil
}

func (b *bot) Delete(req chanlib.DeleteRequest) error {
	chatID, err := parseChatID(req.ChatJID, b.api.Self.ID)
	if err != nil {
		return fmt.Errorf("telegram delete: %w", err)
	}
	msgID, err := strconv.Atoi(req.TargetID)
	if err != nil {
		return fmt.Errorf("telegram delete: invalid target_id: %w", err)
	}
	_, err = b.do("deleteMessage", tgbotapi.Params{
		"chat_id":    strconv.FormatInt(chatID, 10),
		"message_id": strconv.Itoa(msgID),
	})
	if err != nil {
		return fmt.Errorf("telegram delete: %w", err)
	}
	return nil
}

func (b *bot) Post(req chanlib.PostRequest) (string, error) {
	if len(req.MediaPaths) > 0 {
		return "", chanlib.Unsupported("post", "telegram",
			"Telegram post does not bundle media. Call `send_file(chat_jid, path)` per attachment.")
	}
	return b.Send(chanlib.SendRequest{ChatJID: req.ChatJID, Content: req.Content})
}

func (b *bot) Edit(req chanlib.EditRequest) error {
	id, err := parseChatID(req.ChatJID, b.api.Self.ID)
	if err != nil {
		return err
	}
	msgID, err := strconv.Atoi(req.TargetID)
	if err != nil {
		return fmt.Errorf("telegram edit: invalid target_id: %w", err)
	}
	cfg := tgbotapi.NewEditMessageText(id, msgID, req.Content)
	if _, err := b.api.Send(cfg); err != nil {
		return fmt.Errorf("telegram edit: %w", err)
	}
	return nil
}

func (b *bot) Pin(req chanlib.PinRequest) error {
	chatID, err := parseChatID(req.ChatJID, b.api.Self.ID)
	if err != nil {
		return fmt.Errorf("telegram pin: %w", err)
	}
	msgID, err := strconv.Atoi(req.TargetID)
	if err != nil {
		return fmt.Errorf("telegram pin: invalid target_id: %w", err)
	}
	_, err = b.do("pinChatMessage", tgbotapi.Params{
		"chat_id":    strconv.FormatInt(chatID, 10),
		"message_id": strconv.Itoa(msgID),
	})
	if err != nil {
		return fmt.Errorf("telegram pin: %w", err)
	}
	return nil
}

func (b *bot) Unpin(req chanlib.UnpinRequest) error {
	chatID, err := parseChatID(req.ChatJID, b.api.Self.ID)
	if err != nil {
		return fmt.Errorf("telegram unpin: %w", err)
	}
	params := tgbotapi.Params{"chat_id": strconv.FormatInt(chatID, 10)}
	endpoint := "unpinChatMessage"
	if req.All {
		endpoint = "unpinAllChatMessages"
	} else {
		msgID, err := strconv.Atoi(req.TargetID)
		if err != nil {
			return fmt.Errorf("telegram unpin: invalid target_id: %w", err)
		}
		params["message_id"] = strconv.Itoa(msgID)
	}
	if _, err := b.do(endpoint, params); err != nil {
		return fmt.Errorf("telegram unpin: %w", err)
	}
	return nil
}

// teled is deliberately NOT a chanlib.HistoryProvider: the Telegram Bot API
// can't read past messages (getUpdates only streams new ones, getChat returns
// metadata + the pinned message). With no FetchHistory method, the gateway
// serves history from its own messages.db cache (fetchPlatformHistory's
// cache-only fallback) — the honest source of past Telegram messages.

func (b *bot) sendTyping(jid string) bool {
	id, err := parseChatID(jid, b.api.Self.ID)
	if err != nil {
		return false
	}
	if _, err := b.api.Request(tgbotapi.NewChatAction(id, tgbotapi.ChatTyping)); err != nil {
		slog.Warn("typing failed", "jid", jid, "err", err)
		return false
	}
	return true
}

func chatJIDFromID(id, botID int64) string {
	if id < 0 {
		return "telegram:group/" + strconv.FormatInt(-id, 10)
	}
	return fmt.Sprintf("telegram:%d/user/%d", botID, id)
}

func parseChatID(jid string, botID int64) (int64, error) {
	id, group := strings.CutPrefix(jid, "telegram:group/")
	if !group {
		var ok bool
		id, ok = strings.CutPrefix(jid, fmt.Sprintf("telegram:%d/user/", botID))
		if !ok {
			return 0, fmt.Errorf("invalid telegram chat JID: %q", jid)
		}
	}
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return 0, err
	}
	if n <= 0 {
		return 0, fmt.Errorf("invalid telegram chat ID: %q", id)
	}
	if group {
		return -n, nil
	}
	return n, nil
}

func userName(u *tgbotapi.User) string {
	if u == nil {
		return "unknown"
	}
	n := u.FirstName
	if u.LastName != "" {
		n += " " + u.LastName
	}
	if n == "" {
		return strconv.FormatInt(u.ID, 10)
	}
	return n
}

func userID(u *tgbotapi.User) string {
	if u == nil {
		return ""
	}
	return strconv.FormatInt(u.ID, 10)
}

// entity slices text at e's offsets, which are UTF-16 code units (not runes).
func entity(text string, e tgbotapi.MessageEntity) string {
	u := utf16.Encode([]rune(text))
	if e.Offset < 0 || e.Offset > len(u) {
		return ""
	}
	end := min(e.Offset+e.Length, len(u))
	if end < e.Offset {
		return ""
	}
	return string(utf16.Decode(u[e.Offset:end]))
}

type mediaResult struct {
	content     string
	attachments []chanlib.InboundAttachment
}

// joinSet joins the parts that hold text.
func joinSet(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(p string) bool { return p == "" }), ", ")
}

func extractMedia(msg *tgbotapi.Message, listenURL string) mediaResult {
	sfx := ""
	if msg.Caption != "" {
		sfx = " " + msg.Caption
	}
	att := func(content, fileID, mime, filename string) mediaResult {
		u := ""
		if listenURL != "" && fileID != "" {
			u = listenURL + "/files/" + fileID
		}
		return mediaResult{
			content:     content,
			attachments: []chanlib.InboundAttachment{{Mime: mime, Filename: filename, URL: u}},
		}
	}
	switch {
	case len(msg.Photo) > 0:
		p := msg.Photo[len(msg.Photo)-1]
		return att("[Photo]"+sfx, p.FileID, "image/jpeg", p.FileID+".jpg")
	case msg.Video != nil:
		v := msg.Video
		return att("[Video]"+sfx, v.FileID, "video/mp4", v.FileID+".mp4")
	case msg.Voice != nil:
		v := msg.Voice
		return att("[Voice message]"+sfx, v.FileID, "audio/ogg", v.FileID+".ogg")
	case msg.Audio != nil:
		a := msg.Audio
		fname := a.FileName
		if fname == "" {
			fname = a.FileID + ".mp3"
		}
		return att("[Audio]"+sfx, a.FileID, cmp.Or(a.MimeType, "audio/mpeg"), fname)
	case msg.Document != nil:
		d := msg.Document
		n := d.FileName
		if n == "" {
			n = d.FileID
		}
		return att(fmt.Sprintf("[Document: %s]%s", n, sfx), d.FileID, d.MimeType, n)
	case msg.Sticker != nil:
		return mediaResult{content: fmt.Sprintf("[Sticker %s]", msg.Sticker.Emoji)}
	case msg.Location != nil:
		at := fmt.Sprintf("%.6f,%.6f", msg.Location.Latitude, msg.Location.Longitude)
		if v := msg.Venue; v != nil {
			at = joinSet(at, v.Title, v.Address)
		}
		return mediaResult{content: "[Location: " + at + "]"}
	case msg.Contact != nil:
		c := msg.Contact
		sender := ""
		if c.UserID != 0 {
			sender = "telegram:user/" + strconv.FormatInt(c.UserID, 10)
		}
		return mediaResult{content: "[Contact: " + joinSet(strings.TrimSpace(c.FirstName+" "+c.LastName), c.PhoneNumber, sender) + "]"}
	}
	return mediaResult{}
}

var (
	reCodeBlock  = regexp.MustCompile("(?s)```(?:\\w*)\n?(.*?)```")
	reInlineCode = regexp.MustCompile("`([^`]+)`")
	reLink       = regexp.MustCompile(`\[([^\]\n]+)\]\((https?://(?:[^\s()]|\([^\s()]*\))+)\)`)
	reBold       = regexp.MustCompile(`\*\*(.+?)\*\*`)
	reItalic     = regexp.MustCompile(`(^|[^*])\*([^*]+)\*([^*]|$)`)
	reHeader     = regexp.MustCompile(`(?m)^#{1,6}\s+(.+)$`)
)

func mdToHTML(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")

	sentinel := "\x00"
	for strings.Contains(s, sentinel) {
		sentinel += "\x00"
	}
	var slots []string
	hold := func(html string) string {
		token := fmt.Sprintf("%s%d%s", sentinel, len(slots), sentinel)
		slots = append(slots, html)
		return token
	}

	s = reCodeBlock.ReplaceAllStringFunc(s, func(match string) string {
		sub := reCodeBlock.FindStringSubmatch(match)
		return hold("<pre>" + sub[1] + "</pre>")
	})
	s = reInlineCode.ReplaceAllStringFunc(s, func(match string) string {
		sub := reInlineCode.FindStringSubmatch(match)
		return hold("<code>" + sub[1] + "</code>")
	})
	s = reLink.ReplaceAllStringFunc(s, func(match string) string {
		sub := reLink.FindStringSubmatch(match)
		label := reBold.ReplaceAllString(sub[1], "<b>$1</b>")
		label = reItalic.ReplaceAllString(label, "${1}<i>${2}</i>${3}")
		href := strings.ReplaceAll(sub[2], `"`, "&quot;")
		return hold(`<a href="` + href + `">` + label + `</a>`)
	})

	s = reBold.ReplaceAllString(s, "<b>$1</b>")
	s = reItalic.ReplaceAllString(s, "${1}<i>${2}</i>${3}")
	s = reHeader.ReplaceAllString(s, "<b>$1</b>")

	for i := len(slots) - 1; i >= 0; i-- {
		token := fmt.Sprintf("%s%d%s", sentinel, i, sentinel)
		s = strings.ReplaceAll(s, token, slots[i])
	}
	return s
}
