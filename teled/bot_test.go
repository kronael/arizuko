package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tgbotapi "github.com/matterbridge/telegram-bot-api/v6"

	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/retry"
	"github.com/kronael/arizuko/tests/testutils"
)

func TestL553PrivateChatPerBot(t *testing.T) {
	router := testutils.NewRouterStub()
	defer router.Close()
	rc := chanlib.NewRouterClient(router.Srv.URL)
	msg := &tgbotapi.Message{
		MessageID: 7,
		Chat:      &tgbotapi.Chat{ID: 5, Type: "private"},
		From:      &tgbotapi.User{ID: 5},
		Text:      "hello",
	}
	for _, account := range []struct {
		id   int64
		name string
	}{{111, "telegram"}, {222, "atlas"}} {
		b := &bot{
			api: &tgbotapi.BotAPI{Self: tgbotapi.User{ID: account.id}},
			cfg: config{Name: account.name},
		}
		if !b.handle(msg, rc) {
			t.Fatalf("bot %d did not deliver", account.id)
		}
	}
	router.Mu.Lock()
	defer router.Mu.Unlock()
	if len(router.Msgs) != 2 {
		t.Fatalf("messages = %d, want 2", len(router.Msgs))
	}
	for i, want := range []string{"telegram:111/user/5", "telegram:222/user/5"} {
		got := router.Msgs[i]
		if got.ChatJID != want {
			t.Errorf("ChatJID = %q, want %q", got.ChatJID, want)
		}
		if got.ID != want+"/7" {
			t.Errorf("ID = %q, want %q", got.ID, want+"/7")
		}
		if got.Sender != "telegram:user/5" {
			t.Errorf("Sender = %q, want telegram:user/5", got.Sender)
		}
	}
}

// A caption mention uses caption entities and reaches mention routes.
func TestCaptionMention(t *testing.T) {
	router := testutils.NewRouterStub()
	defer router.Close()
	b := &bot{
		api: &tgbotapi.BotAPI{Self: tgbotapi.User{ID: 1, UserName: "TestBot"}},
		cfg: config{AssistantName: "Agent"},
	}
	msg := &tgbotapi.Message{
		MessageID: 7, Chat: &tgbotapi.Chat{ID: -100, Type: "supergroup"},
		From:            &tgbotapi.User{ID: 5},
		Photo:           []tgbotapi.PhotoSize{{FileID: "photo", Width: 1, Height: 1}},
		Caption:         "😀 @TestBot examine this",
		CaptionEntities: []tgbotapi.MessageEntity{{Type: "mention", Offset: 3, Length: 8}},
	}
	if !b.handle(msg, chanlib.NewRouterClient(router.Srv.URL)) {
		t.Fatal("delivery failed")
	}
	router.Mu.Lock()
	defer router.Mu.Unlock()
	if len(router.Msgs) != 1 || router.Msgs[0].Verb != "mention" {
		t.Fatalf("caption messages = %+v, want one mention", router.Msgs)
	}
}

func TestParseChatID(t *testing.T) {
	tests := []struct {
		jid     string
		want    int64
		wantErr bool
	}{
		{"telegram:111/user/123456", 123456, false},
		{"telegram:group/1001234567890", -1001234567890, false},
		{"telegram:222/user/123456", 0, true},
		{"telegram:user/123456", 0, true},
		{"telegram:123456", 0, true},
		{"telegram:-1001234567890", 0, true},
		{"111/user/123456", 0, true},
		{"discord:111/user/123456", 0, true},
		{"telegram:111/user/", 0, true},
		{"telegram:111/user/abc", 0, true},
		{"telegram:111/user/0", 0, true},
		{"telegram:111/user/-5", 0, true},
		{"telegram:111/user/5/7", 0, true},
		{"telegram:group/-5", 0, true},
		{"telegram:group/0", 0, true},
		{"telegram:group/", 0, true},
	}
	for _, tt := range tests {
		got, err := parseChatID(tt.jid, 111)
		if (err != nil) != tt.wantErr {
			t.Errorf("parseChatID(%q) error: %v", tt.jid, err)
		}
		if got != tt.want {
			t.Errorf("parseChatID(%q) = %d, want %d", tt.jid, got, tt.want)
		}
	}
}

func TestChatJIDFromID(t *testing.T) {
	cases := []struct {
		id, botID int64
		want      string
	}{
		{123456, 111, "telegram:111/user/123456"},
		{123456, 222, "telegram:222/user/123456"},
		{-1001234, 111, "telegram:group/1001234"},
		{-1001234, 222, "telegram:group/1001234"},
	}
	for _, tt := range cases {
		if got := chatJIDFromID(tt.id, tt.botID); got != tt.want {
			t.Errorf("chatJIDFromID(%d) = %q, want %q", tt.id, got, tt.want)
		}
	}
}

func TestMdToHTML(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"**bold**", "<b>bold</b>"},
		{"`code`", "<code>code</code>"},
		{"```\nblock\n```", "<pre>block\n</pre>"},
		{"# Header", "<b>Header</b>"},
		// italic: the (^|[^*]) anchor must not swallow the surrounding chars
		// and must not fire on a lone/bold asterisk run.
		{"a *italic* b", "a <i>italic</i> b"},
		{"*italic*", "<i>italic</i>"},
		{"**bold** and *italic*", "<b>bold</b> and <i>italic</i>"},
		{"x*y", "x*y"}, // single unmatched asterisk stays literal
		// HTML metachars inside code must be entity-escaped (escape runs before
		// the code wrap), else Telegram rejects the message as malformed HTML.
		{"`a < b > c`", "<code>a &lt; b &gt; c</code>"},
		// unclosed bold stays literal — must not emit a dangling <b>.
		{"**unclosed", "**unclosed"},
		// links: http and https become anchors; URLs with _, *, & or " stay intact
		// and escaped; links in code and other schemes stay literal.
		{"[docs](https://example.com)", `<a href="https://example.com">docs</a>`},
		{"[http](http://example.com/path)", `<a href="http://example.com/path">http</a>`},
		{"[spec](https://example.com/a_b*c*d**e**?x=1&y=2)", `<a href="https://example.com/a_b*c*d**e**?x=1&amp;y=2">spec</a>`},
		{`[quote](https://example.com/a"b)`, `<a href="https://example.com/a&quot;b">quote</a>`},
		{"`[docs](https://example.com)`", `<code>[docs](https://example.com)</code>`},
		{"```\n[docs](https://example.com)\n```", "<pre>[docs](https://example.com)\n</pre>"},
		{"[js](javascript:alert(1))", "[js](javascript:alert(1))"},
		{"[ftp](ftp://example.com/a)", "[ftp](ftp://example.com/a)"},
		{"[mail](mailto:a@b.com)", "[mail](mailto:a@b.com)"},
	}
	for _, tt := range tests {
		if got := mdToHTML(tt.in); got != tt.want {
			t.Errorf("mdToHTML(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestExtractMedia_Photo(t *testing.T) {
	msg := &tgbotapi.Message{
		Photo:   []tgbotapi.PhotoSize{{FileID: "abc", FileSize: 1024}},
		Caption: "nice shot",
	}
	r := extractMedia(msg, "http://teled:9001")
	if r.content != "[Photo] nice shot" {
		t.Errorf("content = %q", r.content)
	}
	if len(r.attachments) != 1 {
		t.Fatalf("attachments = %d, want 1", len(r.attachments))
	}
	att := r.attachments[0]
	if att.Mime != "image/jpeg" {
		t.Errorf("mime = %q, want image/jpeg", att.Mime)
	}
	if !strings.HasSuffix(att.URL, "/files/abc") {
		t.Errorf("URL = %q, want suffix /files/abc", att.URL)
	}
}

func TestExtractMedia_Voice(t *testing.T) {
	msg := &tgbotapi.Message{
		Voice: &tgbotapi.Voice{FileID: "xyz", FileSize: 512},
	}
	r := extractMedia(msg, "http://teled:9001")
	if r.content != "[Voice message]" {
		t.Errorf("content = %q", r.content)
	}
	if len(r.attachments) != 1 {
		t.Fatalf("attachments = %d, want 1", len(r.attachments))
	}
	if r.attachments[0].Mime != "audio/ogg" {
		t.Errorf("mime = %q, want audio/ogg", r.attachments[0].Mime)
	}
}

func TestExtractMedia_Document(t *testing.T) {
	msg := &tgbotapi.Message{
		Document: &tgbotapi.Document{FileID: "docid", FileName: "report.pdf", MimeType: "application/pdf"},
	}
	r := extractMedia(msg, "http://teled:9001")
	if !strings.Contains(r.content, "report.pdf") {
		t.Errorf("content = %q, want to contain filename", r.content)
	}
	if len(r.attachments) != 1 {
		t.Fatalf("attachments = %d, want 1", len(r.attachments))
	}
	if r.attachments[0].Filename != "report.pdf" {
		t.Errorf("filename = %q, want report.pdf", r.attachments[0].Filename)
	}
}

func TestExtractMedia_NoListenURL(t *testing.T) {
	msg := &tgbotapi.Message{
		Photo: []tgbotapi.PhotoSize{{FileID: "abc", FileSize: 1024}},
	}
	r := extractMedia(msg, "")
	if len(r.attachments) != 1 {
		t.Fatalf("attachments = %d, want 1", len(r.attachments))
	}
	if r.attachments[0].URL != "" {
		t.Errorf("URL should be empty when listenURL is empty, got %q", r.attachments[0].URL)
	}
}

func TestExtractMedia_Audio(t *testing.T) {
	// audio with explicit filename
	msg := &tgbotapi.Message{
		Audio: &tgbotapi.Audio{FileID: "aud1", FileName: "track.mp3", FileSize: 2048},
	}
	r := extractMedia(msg, "http://teled:9001")
	if r.content != "[Audio]" {
		t.Errorf("content = %q, want [Audio]", r.content)
	}
	if len(r.attachments) != 1 {
		t.Fatalf("attachments = %d, want 1", len(r.attachments))
	}
	if r.attachments[0].Filename != "track.mp3" {
		t.Errorf("filename = %q, want track.mp3", r.attachments[0].Filename)
	}

	// audio with no filename falls back to fileID.mp3
	msg2 := &tgbotapi.Message{
		Audio: &tgbotapi.Audio{FileID: "aud2", FileSize: 512},
	}
	r2 := extractMedia(msg2, "http://teled:9001")
	if r2.attachments[0].Filename != "aud2.mp3" {
		t.Errorf("fallback filename = %q, want aud2.mp3", r2.attachments[0].Filename)
	}
}

func TestExtractMedia_Sticker(t *testing.T) {
	msg := &tgbotapi.Message{
		Sticker: &tgbotapi.Sticker{Emoji: "🔥"},
	}
	r := extractMedia(msg, "http://teled:9001")
	if !strings.Contains(r.content, "Sticker") {
		t.Errorf("content = %q", r.content)
	}
	if len(r.attachments) != 0 {
		t.Errorf("sticker should have no attachments, got %d", len(r.attachments))
	}
}

func TestExtractMedia_NoMedia(t *testing.T) {
	msg := &tgbotapi.Message{Text: "plain text"}
	r := extractMedia(msg, "http://teled:9001")
	if r.content != "" {
		t.Errorf("content = %q, want empty for plain text message", r.content)
	}
	if len(r.attachments) != 0 {
		t.Errorf("attachments = %d, want 0", len(r.attachments))
	}
}

func TestUserName(t *testing.T) {
	cases := []struct {
		u    *tgbotapi.User
		want string
	}{
		{nil, "unknown"},
		{&tgbotapi.User{FirstName: "Alice", LastName: "Liddell"}, "Alice Liddell"},
		{&tgbotapi.User{FirstName: "Bob"}, "Bob"},
		{&tgbotapi.User{ID: 42}, "42"},
	}
	for _, c := range cases {
		if got := userName(c.u); got != c.want {
			t.Errorf("userName(%+v) = %q, want %q", c.u, got, c.want)
		}
	}
}

func TestUserID(t *testing.T) {
	if userID(nil) != "" {
		t.Error("nil user should return empty ID")
	}
	if userID(&tgbotapi.User{ID: 123}) != "123" {
		t.Error("user ID should be stringified")
	}
}

func TestEntityExtract(t *testing.T) {
	// "@bot hello" — mention at offset 0 length 4
	text := "@bot hello"
	e := tgbotapi.MessageEntity{Type: "mention", Offset: 0, Length: 4}
	if got := entity(text, e); got != "@bot" {
		t.Errorf("entity = %q, want @bot", got)
	}
	// Clamp over-length
	e2 := tgbotapi.MessageEntity{Type: "mention", Offset: 0, Length: 999}
	if got := entity(text, e2); got != text {
		t.Errorf("clamped = %q, want %q", got, text)
	}
}

func TestLoadSaveOffset(t *testing.T) {
	dir := t.TempDir()
	stateFile := filepath.Join(dir, "offset")
	b := &bot{cfg: config{StateFile: stateFile}}

	// No file → first run, offset 0, no error
	got, err := b.loadOffset()
	if got != 0 || err != nil {
		t.Errorf("loadOffset first run = (%d, %v), want (0, nil)", got, err)
	}

	b.saveOffset(42)
	if got, err := b.loadOffset(); got != 42 || err != nil {
		t.Errorf("loadOffset after save = (%d, %v), want (42, nil)", got, err)
	}

	// Whitespace tolerated
	os.WriteFile(stateFile, []byte("  99\n"), 0o644)
	if got, err := b.loadOffset(); got != 99 || err != nil {
		t.Errorf("loadOffset whitespace = (%d, %v), want (99, nil)", got, err)
	}
}

// A state file that exists but can't be read or parsed must NOT degrade to
// offset 0 — Telegram would re-send its ~24h backlog and the agent would answer
// all of it. The adapter fails to start instead.
func TestLoadOffsetUnusableStateIsLoud(t *testing.T) {
	dir := t.TempDir()

	corrupt := filepath.Join(dir, "corrupt")
	os.WriteFile(corrupt, []byte("not-a-number"), 0o644)
	b := &bot{cfg: config{StateFile: corrupt}}
	if _, err := b.loadOffset(); err == nil {
		t.Error("corrupt offset state must error, not silently read as 0")
	}

	// Unreadable: a directory at the state path fails ReadFile with EISDIR.
	// (A 0o000 file stays readable for root, which CI often is.)
	unreadable := filepath.Join(dir, "unreadable")
	if err := os.Mkdir(unreadable, 0o755); err != nil {
		t.Fatal(err)
	}
	b = &bot{cfg: config{StateFile: unreadable}}
	if _, err := b.loadOffset(); err == nil {
		t.Error("unreadable offset state must error, not silently read as 0")
	}
}

// A single saveOffset failure is a transient hiccup and must not crash the
// poll loop — only a persistent run of failures should.
func TestSaveOffsetTransientFailureDoesNotExit(t *testing.T) {
	dir := t.TempDir()
	// Parent dir doesn't exist, so every write fails with ENOENT.
	stateFile := filepath.Join(dir, "missing-subdir", "offset")
	b := &bot{cfg: config{StateFile: stateFile}}

	exited := 0
	orig := fatalExit
	fatalExit = func(int) { exited++ }
	defer func() { fatalExit = orig }()

	for i := 0; i < maxSaveFailStreak-1; i++ {
		b.saveOffset(i)
	}
	if exited != 0 {
		t.Fatalf("exited after %d consecutive failures, want 0 (below threshold %d)",
			maxSaveFailStreak-1, maxSaveFailStreak)
	}
}

// maxSaveFailStreak consecutive failures means the mount is actually broken
// (full/read-only disk); the process must exit rather than keep polling
// while every offset since the last good save goes unpersisted.
func TestSaveOffsetPersistentFailureExits(t *testing.T) {
	dir := t.TempDir()
	stateFile := filepath.Join(dir, "missing-subdir", "offset")
	b := &bot{cfg: config{StateFile: stateFile}}

	var exitCode, exited int
	orig := fatalExit
	fatalExit = func(code int) { exited++; exitCode = code }
	defer func() { fatalExit = orig }()

	for i := 0; i < maxSaveFailStreak; i++ {
		b.saveOffset(i)
	}
	if exited != 1 {
		t.Fatalf("fatalExit called %d times, want exactly 1 after %d consecutive failures",
			exited, maxSaveFailStreak)
	}
	if exitCode != 1 {
		t.Errorf("exit code = %d, want 1", exitCode)
	}
}

// A successful save must reset the streak, so an occasional blip on an
// otherwise-healthy mount never accumulates toward the exit threshold.
func TestSaveOffsetStreakResetsOnSuccess(t *testing.T) {
	dir := t.TempDir()
	badFile := filepath.Join(dir, "missing-subdir", "offset")
	goodFile := filepath.Join(dir, "offset")
	b := &bot{cfg: config{StateFile: badFile}}

	exited := 0
	orig := fatalExit
	fatalExit = func(int) { exited++ }
	defer func() { fatalExit = orig }()

	for i := 0; i < maxSaveFailStreak-1; i++ {
		b.saveOffset(i)
	}
	b.cfg.StateFile = goodFile
	b.saveOffset(100) // succeeds, resets streak
	b.cfg.StateFile = badFile
	for i := 0; i < maxSaveFailStreak-1; i++ {
		b.saveOffset(i)
	}
	if exited != 0 {
		t.Fatalf("exited = %d, want 0 — the reset after a success must not carry over", exited)
	}
}

func TestLoadSaveOffsetEmptyStateFile(t *testing.T) {
	// Empty StateFile → no-op (no panic, no file created)
	b := &bot{cfg: config{StateFile: ""}}
	b.saveOffset(123)
	if got, err := b.loadOffset(); got != 0 || err != nil {
		t.Errorf("empty state file path = (%d, %v), want (0, nil)", got, err)
	}
}

func TestExtractMedia_Video(t *testing.T) {
	msg := &tgbotapi.Message{
		Video:   &tgbotapi.Video{FileID: "vid1", FileSize: 5000},
		Caption: "cool",
	}
	r := extractMedia(msg, "http://teled:9001")
	if r.content != "[Video] cool" {
		t.Errorf("content = %q", r.content)
	}
	if len(r.attachments) != 1 || r.attachments[0].Mime != "video/mp4" {
		t.Errorf("attachments = %+v", r.attachments)
	}
}

// A shared contact or place names what the person shared: an operator shares a
// contact to say which person to route.
func TestExtractMediaNamesContactsAndPlaces(t *testing.T) {
	place := &tgbotapi.Location{Latitude: 50.0875, Longitude: 14.4213}
	for want, msg := range map[string]*tgbotapi.Message{
		"[Location: 50.087500,14.421300]":                          {Location: place},
		"[Location: 50.087500,14.421300, Old Town, Main Sq. 1]":    {Location: place, Venue: &tgbotapi.Venue{Location: *place, Title: "Old Town", Address: "Main Sq. 1"}},
		"[Contact: Jane Doe, +420600000000, telegram:user/123456]": {Contact: &tgbotapi.Contact{FirstName: "Jane", LastName: "Doe", PhoneNumber: "+420600000000", UserID: 123456}},
		"[Contact: +1]":       {Contact: &tgbotapi.Contact{PhoneNumber: "+1"}},
		"[Contact: Jane, +1]": {Contact: &tgbotapi.Contact{FirstName: "Jane", PhoneNumber: "+1"}},
	} {
		if got := extractMedia(msg, "").content; got != want {
			t.Errorf("content = %q, want %q", got, want)
		}
	}
}

func TestMdToHTMLEscape(t *testing.T) {
	// HTML specials must be escaped before markdown conversion
	if got := mdToHTML("<script>"); got != "&lt;script&gt;" {
		t.Errorf("mdToHTML(<script>) = %q", got)
	}
	if got := mdToHTML("a & b"); got != "a &amp; b" {
		t.Errorf("mdToHTML(a & b) = %q", got)
	}
}

// teled must NOT be a HistoryProvider (the Bot API can't read past messages),
// so the gateway falls back to its own messages.db cache. Advertising
// fetch_history or implementing FetchHistory would short-circuit that.
func TestNotAHistoryProvider(t *testing.T) {
	if _, ok := chanlib.BotHandler(&bot{}).(chanlib.HistoryProvider); ok {
		t.Error("teled must not implement HistoryProvider; the Bot API has no history API")
	}
	if caps["fetch_history"] {
		t.Error("fetch_history cap must be false; gateway serves history from cache")
	}
}

func TestChunk(t *testing.T) {
	c := chanlib.Chunk("abcdefgh", 3)
	if len(c) != 3 || c[0] != "abc" || c[1] != "def" || c[2] != "gh" {
		t.Errorf("chunk = %v", c)
	}
	if s := chanlib.Chunk("ab", 10); len(s) != 1 || s[0] != "ab" {
		t.Errorf("single = %v", s)
	}
	if s := chanlib.Chunk("", 10); len(s) != 1 || s[0] != "" {
		t.Errorf("empty = %v", s)
	}
}

func TestClassifySendErr(t *testing.T) {
	api429 := &tgbotapi.Error{Code: 429, Message: "Too Many Requests"}
	cases := []struct {
		name    string
		err     error
		firstID string
		want    error
	}{
		{"chat gone", &tgbotapi.Error{Code: 403, Message: "bot was kicked"}, "", chanlib.ErrInvalidRequest},
		{"chat gone after a chunk", &tgbotapi.Error{Code: 403, Message: "bot was kicked"}, "17", chanlib.ErrInvalidRequest},
		{"429 before any chunk", api429, "", chanlib.ErrNotDelivered},
		{"408 unknown outcome", &tgbotapi.Error{Code: 408}, "", nil},
		{"425 refusal", &tgbotapi.Error{Code: 425}, "", chanlib.ErrNotDelivered},
		{"429 after a delivered chunk", api429, "17", nil},
		{"server error", &tgbotapi.Error{Code: 500, Message: "server error"}, "", nil},
		{"transport error", errors.New("connection reset"), "", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := classifySendErr(c.err, c.firstID)
			if c.name == "408 unknown outcome" || c.name == "425 refusal" {
				if failure := retry.FromError(got, time.Now()); failure.Kind != "transient" {
					t.Fatalf("failure = %+v", failure)
				}
			}
			if got == nil {
				t.Fatal("classifySendErr must always return an error")
			}
			if c.want != nil && !errors.Is(got, c.want) {
				t.Fatalf("err = %v, want %v", got, c.want)
			}
			if c.want == nil && (errors.Is(got, chanlib.ErrNotDelivered) || errors.Is(got, chanlib.ErrInvalidRequest)) {
				t.Fatalf("err = %v, want unclassified", got)
			}
			if c.firstID != "" && errors.Is(got, chanlib.ErrNotDelivered) {
				t.Fatalf("partial delivery released: %v", got)
			}
		})
	}
}

func TestAudioKeepsPlatformMIME(t *testing.T) {
	b := &bot{api: &tgbotapi.BotAPI{Self: tgbotapi.User{ID: 1}}}
	router := testutils.NewRouterStub()
	defer router.Close()
	msg := &tgbotapi.Message{Chat: &tgbotapi.Chat{ID: 55}, From: &tgbotapi.User{ID: 55}, MessageID: 38, Audio: &tgbotapi.Audio{FileID: "track", MimeType: "audio/mp4", FileName: "song.m4a"}}
	if !b.handle(msg, chanlib.NewRouterClient(router.Srv.URL)) {
		t.Fatal("inbound delivery failed")
	}
	router.Mu.Lock()
	defer router.Mu.Unlock()
	atts := router.Msgs[0].Attachments
	if len(atts) != 1 || atts[0].Mime != msg.Audio.MimeType {
		t.Fatalf("router received %+v, want MIME %s", atts, msg.Audio.MimeType)
	}
}

// SendFile renders captions as HTML via mdToHTML and retries as plain text on
// a Telegram 400 when markup changed the caption.
func TestSendFileCaptionHTMLAndFallback(t *testing.T) {
	type uploadCall struct {
		method, caption, parseMode, replyTo, threadID string
	}
	var (
		calls    []uploadCall
		failHTML bool
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(r.URL.Path, "/")
		method := parts[len(parts)-1]
		if method == "getMe" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"result": map[string]any{"id": 1, "is_bot": true, "username": "TestBot"},
			})
			return
		}
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			t.Errorf("parse multipart: %v", err)
		}
		call := uploadCall{
			method:    method,
			caption:   r.FormValue("caption"),
			parseMode: r.FormValue("parse_mode"),
			replyTo:   r.FormValue("reply_to_message_id"),
			threadID:  r.FormValue("message_thread_id"),
		}
		calls = append(calls, call)
		if failHTML && call.parseMode == "HTML" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": false, "error_code": 400, "description": "Bad Request: can't parse entities",
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":     true,
			"result": map[string]any{"message_id": 77, "chat": map[string]any{"id": 55}, "date": 1700000000},
		})
	}))
	defer srv.Close()

	api, err := tgbotapi.NewBotAPIWithAPIEndpoint("tok", srv.URL+"/bot%s/%s")
	if err != nil {
		t.Fatal(err)
	}
	b := &bot{api: api, cfg: config{Name: "telegram"}}

	photo := filepath.Join(t.TempDir(), "shot.png")
	if err := os.WriteFile(photo, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	rawCaption := "see [docs](https://example.com/a_b*c*?x=1&y=2)"
	wantHTML := `see <a href="https://example.com/a_b*c*?x=1&amp;y=2">docs</a>`

	if _, err := b.SendFile("telegram:1/user/55", photo, "shot.png", rawCaption, "telegram:1/user/55/9", "12", "", ""); err != nil {
		t.Fatalf("SendFile HTML: %v", err)
	}
	if len(calls) != 1 || calls[0].parseMode != "HTML" || calls[0].caption != wantHTML {
		t.Fatalf("HTML upload calls = %+v, want 1 HTML call with %q", calls, wantHTML)
	}

	calls = nil
	if _, err := b.SendVoice("telegram:1/user/55", photo, rawCaption, "12", "", ""); err != nil {
		t.Fatalf("SendVoice HTML: %v", err)
	}
	if len(calls) != 1 || calls[0].parseMode != "HTML" || calls[0].caption != wantHTML {
		t.Fatalf("voice calls = %+v, want 1 HTML call with %q", calls, wantHTML)
	}

	calls = nil
	failHTML = true
	if _, err := b.SendFile("telegram:1/user/55", photo, "shot.png", rawCaption, "telegram:1/user/55/9", "12", "", ""); err != nil {
		t.Fatalf("SendFile fallback: %v", err)
	}
	if len(calls) != 2 || calls[0].parseMode != "HTML" || calls[1].parseMode != "" || calls[1].caption != rawCaption || calls[1].replyTo != "9" || calls[1].threadID != "12" {
		t.Fatalf("fallback calls = %+v, want HTML then plain retry preserving reply/thread", calls)
	}

	calls = nil
	if _, err := b.SendFile("telegram:1/user/55", photo, "shot.png", "plain", "", "", "", ""); err == nil || len(calls) != 1 {
		t.Fatalf("unchanged caption retry: err=%v calls=%+v, want error after 1 attempt", err, calls)
	}
}
