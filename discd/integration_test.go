package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/chanlib/chanstore"
	"github.com/kronael/arizuko/objstore/dynstore/dyntest"
	"github.com/kronael/arizuko/retry"
	"github.com/kronael/arizuko/tests/testutils"
)

// A refused upload reports that no message was delivered.
func TestSendFileRefusalIsNotDelivered(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"message":"bad request"}`))
	}))
	defer srv.Close()
	defer mockDiscordEndpoints(srv.URL)()
	path := t.TempDir() + "/file.txt"
	os_WriteFile(t, path, []byte("data"))
	b := &bot{session: newTestSession(t)}
	_, err := b.SendFile("discord:ch-1", path, "file.txt", "", "", "", "", "")
	if !errors.Is(err, chanlib.ErrNotDelivered) {
		t.Fatalf("error = %v, want ErrNotDelivered", err)
	}
}

func TestMain(m *testing.M) { dyntest.Main(m) }

func fileStore(t *testing.T) *chanstore.Store {
	t.Helper()
	return chanstore.New(dyntest.Store(t, chanstore.Entities...))
}

// A refused voice upload preserves rate-limit classification and releases its claim.
func TestSendVoiceRateLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"message":"rate limited","retry_after":1,"global":false}`))
	}))
	defer srv.Close()
	defer mockDiscordEndpoints(srv.URL)()
	path := t.TempDir() + "/voice.ogg"
	os_WriteFile(t, path, []byte("OggS"))
	b := &bot{session: newTestSession(t)}
	_, err := b.SendVoice("discord:ch-1", path, "", "", "", "")
	if failure := retry.FromError(err, time.Now()); failure.Kind != "transient" ||
		!errors.Is(err, chanlib.ErrNotDelivered) {
		t.Fatalf("failure = %+v, error = %v", failure, err)
	}
}

func TestPartialSendKeepsClaim(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			_, _ = w.Write([]byte(`{"id":"first"}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"message":"bad"}`))
	}))
	defer server.Close()
	defer mockDiscordEndpoints(server.URL)()
	b := &bot{session: newTestSession(t)}
	st := chanstore.New(dyntest.Store(t, chanstore.Entities...))
	mux := chanlib.NewAdapterMux("discord", []string{"discord:"}, b, func() bool { return true }, b.LastInboundAt, st)
	body, err := json.Marshal(chanlib.SendRequest{ChatJID: "discord:ch-1", Content: strings.Repeat("x", 2001), IdempotencyKey: "partial"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/send", bytes.NewReader(body)))
		if w.Code != http.StatusBadRequest {
			t.Errorf("status = %d, body = %s", w.Code, w.Body)
		}
	}
	if calls != 2 {
		t.Fatalf("provider calls = %d, want 2", calls)
	}
}

// TestOnMessage_SkipsSelfAuthor verifies user-mode self-echo filter:
// Discord delivers our own MESSAGE_CREATE over the gateway, and in user
// mode Author.Bot is false, so without the Author.ID check we'd loop.
func TestOnMessage_SkipsSelfAuthor(t *testing.T) {
	var deliveries atomic.Int32
	router := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/v1/messages") {
			deliveries.Add(1)
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	defer router.Close()

	s := newTestSession(t)
	addChannel(t, s, "ch-1", discordgo.ChannelTypeGuildText)
	b := &bot{
		session: s,
		rc:      chanlib.NewRouterClient(router.URL),
		cfg:     config{AssistantName: "sloth"},
	}

	// Self-authored message — must be dropped.
	b.onMessage(s, &discordgo.MessageCreate{Message: &discordgo.Message{
		ID: "m1", ChannelID: "ch-1", GuildID: "g1", Content: "hi",
		Author:    &discordgo.User{ID: "bot-self", Username: "sloth"},
		Timestamp: time.Now(),
	}})
	if got := deliveries.Load(); got != 0 {
		t.Errorf("self-authored message delivered %d times, want 0", got)
	}

	// Different author — must deliver.
	b.onMessage(s, &discordgo.MessageCreate{Message: &discordgo.Message{
		ID: "m2", ChannelID: "ch-1", GuildID: "g1", Content: "hello",
		Author:    &discordgo.User{ID: "user-other", Username: "alice"},
		Timestamp: time.Now(),
	}})
	// Allow async delivery to run.
	time.Sleep(50 * time.Millisecond)
	if got := deliveries.Load(); got != 1 {
		t.Errorf("other-author delivered %d times, want 1", got)
	}
}

// A thread rename arrived as an inbound row, became the default reply target,
// and Discord refused the reply: 400 REPLIES_CANNOT_REPLY_TO_SYSTEM_MESSAGE.
func TestOnMessage_SkipsSystemMessages(t *testing.T) {
	var deliveries atomic.Int32
	router := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/v1/messages") {
			deliveries.Add(1)
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	defer router.Close()

	s := newTestSession(t)
	addChannel(t, s, "ch-1", discordgo.ChannelTypeGuildText)
	b := &bot{
		session: s,
		rc:      chanlib.NewRouterClient(router.URL),
		cfg:     config{AssistantName: "sloth"},
	}
	for id, typ := range map[string]discordgo.MessageType{"m0": discordgo.MessageTypeChannelNameChange, "m1": discordgo.MessageTypeReply} {
		b.onMessage(s, &discordgo.MessageCreate{Message: &discordgo.Message{
			ID: id, ChannelID: "ch-1", GuildID: "g1", Content: "Server Decomision",
			Type: typ, Author: &discordgo.User{ID: "user-other", Username: "alice"}, Timestamp: time.Now(),
		}})
	}
	if got := deliveries.Load(); got != 1 {
		t.Errorf("delivered %d messages, want 1: the rename is dropped, the reply is kept", got)
	}
}

// mockDiscordEndpoints overrides the package-level endpoint vars used by
// Session.ChannelMessageSend / ChannelTyping so requests land on httptest.
// Restores previous values via the returned cleanup.
func mockDiscordEndpoints(base string) func() {
	oldMsgs := discordgo.EndpointChannelMessages
	oldTyping := discordgo.EndpointChannelTyping
	oldInteraction := discordgo.EndpointInteractionResponse
	discordgo.EndpointChannelMessages = func(cID string) string {
		return base + "/channels/" + cID + "/messages"
	}
	discordgo.EndpointChannelTyping = func(cID string) string {
		return base + "/channels/" + cID + "/typing"
	}
	discordgo.EndpointInteractionResponse = func(iID, token string) string {
		return base + "/interactions/" + iID + "/" + token + "/callback"
	}
	return func() {
		discordgo.EndpointChannelMessages = oldMsgs
		discordgo.EndpointChannelTyping = oldTyping
		discordgo.EndpointInteractionResponse = oldInteraction
	}
}

func newTestSession(t *testing.T) *discordgo.Session {
	t.Helper()
	s, err := discordgo.New("Bot test-token")
	if err != nil {
		t.Fatal(err)
	}
	s.ShouldRetryOnRateLimit = false
	s.MaxRestRetries = 0
	s.State = discordgo.NewState()
	s.State.User = &discordgo.User{ID: "bot-self"}
	// Register a guild so non-DM ChannelAdd calls succeed in state.
	s.State.GuildAdd(&discordgo.Guild{ID: "g1"})
	return s
}

func addChannel(t *testing.T, s *discordgo.Session, id string, typ discordgo.ChannelType) {
	t.Helper()
	if err := s.State.ChannelAdd(&discordgo.Channel{ID: id, GuildID: "g1", Type: typ}); err != nil {
		t.Fatalf("ChannelAdd(%s): %v", id, err)
	}
}

func TestSend_Success(t *testing.T) {
	var calls int32
	var captured struct {
		sync.Mutex
		content   string
		channelID string
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		captured.Lock()
		captured.content, _ = body["content"].(string)
		parts := strings.Split(r.URL.Path, "/")
		captured.channelID = parts[2]
		captured.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"id":"msg-1","channel_id":"ch-1","content":"hi"}`))
	}))
	defer srv.Close()
	defer mockDiscordEndpoints(srv.URL)()

	b := &bot{session: newTestSession(t)}
	id, err := b.Send(chanlib.SendRequest{ChatJID: "discord:ch-1", Content: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if id != "msg-1" {
		t.Errorf("id = %q", id)
	}
	captured.Lock()
	defer captured.Unlock()
	if captured.content != "hello" {
		t.Errorf("content = %q", captured.content)
	}
	if captured.channelID != "ch-1" {
		t.Errorf("channel = %q", captured.channelID)
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Errorf("calls = %d", calls)
	}
}

func TestSend_Chunks(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		w.Write([]byte(`{"id":"msg-` + string(rune('0'+n)) + `"}`))
	}))
	defer srv.Close()
	defer mockDiscordEndpoints(srv.URL)()

	b := &bot{session: newTestSession(t)}
	// 2500 chars → 2 chunks at 2000 each
	content := strings.Repeat("a", 2500)
	id, err := b.Send(chanlib.SendRequest{ChatJID: "discord:ch-1", Content: content})
	if err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt32(&calls) != 2 {
		t.Errorf("expected 2 calls for chunked send, got %d", calls)
	}
	if id != "msg-1" {
		t.Errorf("id = %q (should be first chunk's id)", id)
	}
}

func TestSend_UsesThreadID(t *testing.T) {
	var capturedPath string
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		capturedPath = r.URL.Path
		mu.Unlock()
		w.Write([]byte(`{"id":"m1"}`))
	}))
	defer srv.Close()
	defer mockDiscordEndpoints(srv.URL)()

	b := &bot{session: newTestSession(t)}
	_, err := b.Send(chanlib.SendRequest{
		ChatJID: "discord:ch-1", Content: "x", ThreadID: "thread-99",
	})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(capturedPath, "thread-99") {
		t.Errorf("path did not use thread id: %q", capturedPath)
	}
}

func TestSend_Reply(t *testing.T) {
	var captured struct {
		sync.Mutex
		hasRef  bool
		refID   string
		callIdx int
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		captured.Lock()
		captured.callIdx++
		idx := captured.callIdx
		if ref, ok := body["message_reference"].(map[string]any); ok {
			captured.hasRef = true
			captured.refID, _ = ref["message_id"].(string)
		}
		captured.Unlock()
		w.Write([]byte(`{"id":"r` + string(rune('0'+idx)) + `"}`))
	}))
	defer srv.Close()
	defer mockDiscordEndpoints(srv.URL)()

	b := &bot{session: newTestSession(t)}
	_, err := b.Send(chanlib.SendRequest{
		ChatJID: "discord:ch-1", Content: "reply text",
		ReplyTo: "parent-42",
	})
	if err != nil {
		t.Fatal(err)
	}
	captured.Lock()
	defer captured.Unlock()
	if !captured.hasRef {
		t.Error("first chunk should carry message_reference")
	}
	if captured.refID != "parent-42" {
		t.Errorf("refID = %q", captured.refID)
	}
}

func TestSend_RateLimitOneAttempt(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusBadGateway} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var calls int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				n := atomic.AddInt32(&calls, 1)
				if n == 1 {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(status)
					w.Write([]byte(`{"message":"You are being rate limited.","retry_after":0.01,"global":false}`))
					return
				}
				w.Write([]byte(`{"id":"ok"}`))
			}))
			defer srv.Close()
			defer mockDiscordEndpoints(srv.URL)()

			b, err := newBot(config{DiscordToken: "test-token"})
			if err != nil {
				t.Fatal(err)
			}
			_, err = b.Send(chanlib.SendRequest{ChatJID: "discord:ch-1", Content: "hi"})
			if err == nil || atomic.LoadInt32(&calls) != 1 {
				t.Errorf("err = %v, calls = %d", err, calls)
			}
		})
	}
}

func TestSend_NonRetryableError(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(`{"message":"forbidden","code":50001}`))
	}))
	defer srv.Close()
	defer mockDiscordEndpoints(srv.URL)()

	b := &bot{session: newTestSession(t)}
	_, err := b.Send(chanlib.SendRequest{ChatJID: "discord:ch-1", Content: "hi"})
	if err == nil {
		t.Fatal("expected error")
	}
	// Should not retry non-rate-limit errors — expect exactly 1 call.
	if atomic.LoadInt32(&calls) != 1 {
		t.Errorf("non-retryable should fire once; calls = %d", calls)
	}
}

func TestSendFile(t *testing.T) {
	var hitCount int32
	var gotFilename string
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hitCount, 1)
		r.ParseMultipartForm(32 << 20)
		if r.MultipartForm != nil {
			for _, fh := range r.MultipartForm.File {
				if len(fh) > 0 {
					mu.Lock()
					gotFilename = fh[0].Filename
					mu.Unlock()
				}
			}
		}
		w.Write([]byte(`{"id":"f1"}`))
	}))
	defer srv.Close()
	defer mockDiscordEndpoints(srv.URL)()

	tmpDir := t.TempDir()
	path := tmpDir + "/hello.txt"
	os_WriteFile(t, path, []byte("hi"))

	b := &bot{session: newTestSession(t)}
	id, err := b.SendFile("discord:ch-1", path, "hello.txt", "caption", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if id != "f1" {
		t.Errorf("id = %q, want f1 (platform message id must round-trip)", id)
	}
	if atomic.LoadInt32(&hitCount) != 1 {
		t.Errorf("hits = %d", hitCount)
	}
	mu.Lock()
	defer mu.Unlock()
	if gotFilename != "hello.txt" {
		t.Errorf("filename = %q", gotFilename)
	}
}

// A SendFile with threadID set must POST into the thread channel, not the
// parent — mirrors Send's chID override (was the parent-channel leak).
func TestSendFile_ThreadOverridesChannel(t *testing.T) {
	var gotPath string
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotPath = r.URL.Path
		mu.Unlock()
		w.Write([]byte(`{"id":"f1"}`))
	}))
	defer srv.Close()
	defer mockDiscordEndpoints(srv.URL)()

	tmpDir := t.TempDir()
	path := tmpDir + "/hello.txt"
	os_WriteFile(t, path, []byte("hi"))

	b := &bot{session: newTestSession(t)}
	if _, err := b.SendFile("discord:ch-1", path, "hello.txt", "caption", "", "thread-99", "", ""); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if gotPath != "/channels/thread-99/messages" {
		t.Errorf("posted to %q, want /channels/thread-99/messages (file leaked to parent)", gotPath)
	}
}

func TestSendFile_OpenFails(t *testing.T) {
	b := &bot{session: newTestSession(t)}
	_, err := b.SendFile("discord:ch-1", "/nonexistent/path", "x", "c", "", "", "", "")
	if err == nil {
		t.Fatal("expected open error")
	}
}

func TestTyping_DebouncesAndSends(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(204)
	}))
	defer srv.Close()
	defer mockDiscordEndpoints(srv.URL)()

	b := &bot{session: newTestSession(t)}
	// Use a fast refresher so the test stays under budget.
	b.typing = chanlib.NewTypingRefresher(20*time.Millisecond, time.Second, b.sendTyping)
	defer b.typing.Stop()

	b.Typing("discord:ch-1", "", true)
	// Allow at least one tick
	time.Sleep(80 * time.Millisecond)
	b.Typing("discord:ch-1", "", false)

	if atomic.LoadInt32(&calls) < 1 {
		t.Errorf("expected typing send; calls = %d", calls)
	}
}

func TestTyping_Off_NoSend(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&calls, 1)
	}))
	defer srv.Close()
	defer mockDiscordEndpoints(srv.URL)()

	b := &bot{session: newTestSession(t)}
	b.typing = chanlib.NewTypingRefresher(20*time.Millisecond, time.Second, b.sendTyping)
	defer b.typing.Stop()

	// Set off without ever setting on — should not trigger any API call.
	b.Typing("discord:ch-1", "", false)
	time.Sleep(60 * time.Millisecond)
	if atomic.LoadInt32(&calls) != 0 {
		t.Errorf("typing=off without on should not call API; calls = %d", calls)
	}
}

// TestOnMessage_Inbound exercises onMessage by wiring a router mock and
// preloading channel state so the handler doesn't hit the real HTTP API.
func TestOnMessage_Inbound(t *testing.T) {
	mr := testutils.NewRouterStub()
	defer mr.Close()
	rc := chanlib.NewRouterClient(mr.Srv.URL)
	rc.SetToken("tok")

	sess := newTestSession(t)
	addChannel(t, sess, "ch-1", discordgo.ChannelTypeGuildText)

	b := &bot{session: sess, cfg: config{AssistantName: "Ari", ListenURL: "http://discd:9002"}, rc: rc, files: fileStore(t)}

	msg := &discordgo.MessageCreate{Message: &discordgo.Message{
		ID:        "m1",
		ChannelID: "ch-1",
		Content:   "hi <@bot-self>",
		Author:    &discordgo.User{ID: "user-42", Username: "alice"},
		Timestamp: time.Unix(1_700_000_000, 0),
	}}
	b.onMessage(sess, msg)

	mr.Mu.Lock()
	defer mr.Mu.Unlock()
	if len(mr.Msgs) != 1 {
		t.Fatalf("dispatched %d, want 1", len(mr.Msgs))
	}
	got := mr.Msgs[0]
	if got.ChatJID != "discord:dm/ch-1" {
		t.Errorf("ChatJID = %q", got.ChatJID)
	}
	if got.Sender != "discord:user/user-42" {
		t.Errorf("Sender = %q", got.Sender)
	}
	// The self-mention is dropped, not rendered: an `@name` at the head of the
	// text is a child-group delegation to routd's prefix layer (BUGS L158).
	if got.Content != "hi" {
		t.Errorf("self-mention not dropped: %q", got.Content)
	}
	if got.Topic != "" {
		t.Errorf("non-thread should have empty topic, got %q", got.Topic)
	}
}

func TestOnMessage_ThreadChannelTopic(t *testing.T) {
	mr := testutils.NewRouterStub()
	defer mr.Close()
	rc := chanlib.NewRouterClient(mr.Srv.URL)
	rc.SetToken("tok")

	sess := newTestSession(t)
	addChannel(t, sess, "thread-7", discordgo.ChannelTypeGuildPublicThread)

	b := &bot{session: sess, cfg: config{}, rc: rc, files: fileStore(t)}
	b.onMessage(sess, &discordgo.MessageCreate{Message: &discordgo.Message{
		ID: "t1", ChannelID: "thread-7", Content: "hi",
		Author: &discordgo.User{ID: "u1"}, Timestamp: time.Now(),
	}})

	mr.Mu.Lock()
	defer mr.Mu.Unlock()
	if len(mr.Msgs) != 1 || mr.Msgs[0].Topic != "thread-7" {
		t.Errorf("thread topic not set: %+v", mr.Msgs)
	}
}

// TestOnMessage_ThreadInGuild_UsesParentJID verifies that a thread message
// in a guild stores chat_jid pointing at the *parent* channel with topic =
// thread ID. Without this fix, fetch_history(thread_jid) misses the parent
// channel reply that spawned the thread (real-world bug: sloth replied at
// 14:09 in parent channel; user followed up at 14:55 in spawned thread;
// agent's fetch_history on the thread returned only the follow-up, missing
// its own prior reply).
func TestOnMessage_ThreadInGuild_UsesParentJID(t *testing.T) {
	mr := testutils.NewRouterStub()
	defer mr.Close()
	rc := chanlib.NewRouterClient(mr.Srv.URL)
	rc.SetToken("tok")

	sess := newTestSession(t)
	// Parent text channel + thread channel with ParentID linking it.
	if err := sess.State.ChannelAdd(&discordgo.Channel{ID: "ch-parent", GuildID: "g1", Type: discordgo.ChannelTypeGuildText}); err != nil {
		t.Fatalf("ChannelAdd parent: %v", err)
	}
	if err := sess.State.ChannelAdd(&discordgo.Channel{ID: "thread-9", GuildID: "g1", Type: discordgo.ChannelTypeGuildPublicThread, ParentID: "ch-parent"}); err != nil {
		t.Fatalf("ChannelAdd thread: %v", err)
	}

	b := &bot{session: sess, cfg: config{}, rc: rc, files: fileStore(t)}
	b.onMessage(sess, &discordgo.MessageCreate{Message: &discordgo.Message{
		ID: "t9", ChannelID: "thread-9", GuildID: "g1", Content: "follow-up",
		Author: &discordgo.User{ID: "u1"}, Timestamp: time.Now(),
	}})

	mr.Mu.Lock()
	defer mr.Mu.Unlock()
	if len(mr.Msgs) != 1 {
		t.Fatalf("dispatched %d, want 1", len(mr.Msgs))
	}
	if mr.Msgs[0].ChatJID != "discord:g1/ch-parent" {
		t.Errorf("ChatJID = %q, want discord:g1/ch-parent (parent channel)", mr.Msgs[0].ChatJID)
	}
	if mr.Msgs[0].Topic != "thread-9" {
		t.Errorf("Topic = %q, want thread-9", mr.Msgs[0].Topic)
	}
}

func TestOnMessage_BotIgnored(t *testing.T) {
	mr := testutils.NewRouterStub()
	defer mr.Close()
	rc := chanlib.NewRouterClient(mr.Srv.URL)
	rc.SetToken("tok")

	sess := newTestSession(t)
	b := &bot{session: sess, rc: rc, files: fileStore(t)}
	b.onMessage(sess, &discordgo.MessageCreate{Message: &discordgo.Message{
		ID: "x", ChannelID: "ch-1", Content: "hi",
		Author: &discordgo.User{ID: "bot-other", Bot: true},
	}})
	if len(mr.Msgs) != 0 {
		t.Errorf("bot message should be ignored, got %d", len(mr.Msgs))
	}
}

func TestOnMessage_NilAuthor(t *testing.T) {
	b := &bot{session: newTestSession(t), files: fileStore(t)}
	// nil message
	b.onMessage(nil, nil)
	// nil author
	b.onMessage(nil, &discordgo.MessageCreate{Message: &discordgo.Message{ChannelID: "x"}})
}

func TestOnMessage_Attachment(t *testing.T) {
	mr := testutils.NewRouterStub()
	defer mr.Close()
	rc := chanlib.NewRouterClient(mr.Srv.URL)
	rc.SetToken("tok")

	sess := newTestSession(t)
	addChannel(t, sess, "ch-1", discordgo.ChannelTypeGuildText)

	b := &bot{session: sess, cfg: config{ListenURL: "http://discd:9002"}, rc: rc, files: fileStore(t)}

	b.onMessage(sess, &discordgo.MessageCreate{Message: &discordgo.Message{
		ID: "m1", ChannelID: "ch-1", Content: "see attached",
		Author: &discordgo.User{ID: "u1"}, Timestamp: time.Now(),
		Attachments: []*discordgo.MessageAttachment{
			{URL: "https://cdn.discordapp.com/a.png", Filename: "a.png", ContentType: "image/png", Size: 1000},
		},
	}})
	mr.Mu.Lock()
	defer mr.Mu.Unlock()
	if len(mr.Msgs) != 1 {
		t.Fatalf("messages = %d", len(mr.Msgs))
	}
	m := mr.Msgs[0]
	if len(m.Attachments) != 1 {
		t.Fatalf("attachments = %d", len(m.Attachments))
	}
	if !strings.Contains(m.Content, "[Attachment: a.png]") {
		t.Errorf("content = %q", m.Content)
	}
	if !strings.HasPrefix(m.Attachments[0].URL, "http://discd:9002/files/") {
		t.Errorf("attachment URL = %q", m.Attachments[0].URL)
	}
}

func TestOnMessage_EmptyContentAndNoAttachments_Skipped(t *testing.T) {
	mr := testutils.NewRouterStub()
	defer mr.Close()
	rc := chanlib.NewRouterClient(mr.Srv.URL)
	rc.SetToken("tok")

	sess := newTestSession(t)
	addChannel(t, sess, "ch-1", discordgo.ChannelTypeGuildText)

	b := &bot{session: sess, rc: rc, files: fileStore(t)}
	b.onMessage(sess, &discordgo.MessageCreate{Message: &discordgo.Message{
		ID: "m1", ChannelID: "ch-1", Content: "",
		Author: &discordgo.User{ID: "u1"}, Timestamp: time.Now(),
	}})
	mr.Mu.Lock()
	defer mr.Mu.Unlock()
	if len(mr.Msgs) != 0 {
		t.Errorf("empty content should be skipped, got %d", len(mr.Msgs))
	}
}

// Discord sends the parent with a reply. The excerpt names a parent routd cannot
// find by id, such as the second chunk of a long bot message.
func TestOnMessageCarriesTheReplyParent(t *testing.T) {
	mr := testutils.NewRouterStub()
	defer mr.Close()
	rc := chanlib.NewRouterClient(mr.Srv.URL)
	rc.SetToken("tok")
	sess := newTestSession(t)
	b := &bot{session: sess, rc: rc, files: fileStore(t)}
	b.onMessage(sess, &discordgo.MessageCreate{Message: &discordgo.Message{
		ID: "m1", ChannelID: "ch-1", Content: "why?",
		Author: &discordgo.User{ID: "u1"}, Timestamp: time.Now(),
		MessageReference:  &discordgo.MessageReference{MessageID: "chunk-2"},
		ReferencedMessage: &discordgo.Message{ID: "chunk-2", Content: "second half", Author: &discordgo.User{Username: "sloth"}},
	}})
	mr.Mu.Lock()
	defer mr.Mu.Unlock()
	if len(mr.Msgs) != 1 || mr.Msgs[0].ReplyTo != "chunk-2" || mr.Msgs[0].ReplyToText != "second half" || mr.Msgs[0].ReplyToSender != "sloth" {
		t.Fatalf("reply parent not carried: %+v", mr.Msgs)
	}
}

func TestOnReactionAdd_LikeAndDislike(t *testing.T) {
	mr := testutils.NewRouterStub()
	defer mr.Close()
	rc := chanlib.NewRouterClient(mr.Srv.URL)
	rc.SetToken("tok")

	sess := newTestSession(t)
	b := &bot{session: sess, cfg: config{}, rc: rc}

	b.onReactionAdd(sess, &discordgo.MessageReactionAdd{MessageReaction: &discordgo.MessageReaction{
		UserID: "u1", MessageID: "m1", ChannelID: "ch-1",
		Emoji: discordgo.Emoji{Name: "👍"},
	}})
	b.onReactionAdd(sess, &discordgo.MessageReactionAdd{MessageReaction: &discordgo.MessageReaction{
		UserID: "u2", MessageID: "m2", ChannelID: "ch-1",
		Emoji: discordgo.Emoji{Name: "👎"},
	}})

	mr.Mu.Lock()
	defer mr.Mu.Unlock()
	if len(mr.Msgs) != 2 {
		t.Fatalf("got %d msgs, want 2", len(mr.Msgs))
	}
	if mr.Msgs[0].Verb != "like" || mr.Msgs[0].Reaction != "👍" {
		t.Errorf("msg[0] verb=%q reaction=%q", mr.Msgs[0].Verb, mr.Msgs[0].Reaction)
	}
	if mr.Msgs[1].Verb != "dislike" || mr.Msgs[1].Reaction != "👎" {
		t.Errorf("msg[1] verb=%q reaction=%q", mr.Msgs[1].Verb, mr.Msgs[1].Reaction)
	}
	if mr.Msgs[0].ReplyTo != "m1" {
		t.Errorf("ReplyTo = %q, want m1", mr.Msgs[0].ReplyTo)
	}
}

// A group DM reaction retains the multi-user classification.
func TestOnReactionAddGroupDM(t *testing.T) {
	mr := testutils.NewRouterStub()
	defer mr.Close()
	rc := chanlib.NewRouterClient(mr.Srv.URL)
	rc.SetToken("tok")
	sess := newTestSession(t)
	addChannel(t, sess, "group", discordgo.ChannelTypeGroupDM)
	b := &bot{session: sess, rc: rc}
	b.onReactionAdd(sess, &discordgo.MessageReactionAdd{MessageReaction: &discordgo.MessageReaction{
		UserID: "u1", MessageID: "m1", ChannelID: "group", Emoji: discordgo.Emoji{Name: "👍"},
	}})
	mr.Mu.Lock()
	defer mr.Mu.Unlock()
	if len(mr.Msgs) != 1 || !mr.Msgs[0].IsGroup {
		t.Fatalf("reaction = %+v, want group", mr.Msgs)
	}
}

// A reaction inside a thread lands on the parent channel's chat with the thread
// as its topic, as a message does: the reacted message is stored there.
func TestOnReactionAddInThreadUsesTheParentChat(t *testing.T) {
	mr := testutils.NewRouterStub()
	defer mr.Close()
	rc := chanlib.NewRouterClient(mr.Srv.URL)
	rc.SetToken("tok")
	sess := newTestSession(t)
	if err := sess.State.ChannelAdd(&discordgo.Channel{ID: "ch-parent", GuildID: "g1", Type: discordgo.ChannelTypeGuildText}); err != nil {
		t.Fatal(err)
	}
	if err := sess.State.ChannelAdd(&discordgo.Channel{ID: "thread-9", GuildID: "g1", Type: discordgo.ChannelTypeGuildPublicThread, ParentID: "ch-parent"}); err != nil {
		t.Fatal(err)
	}
	b := &bot{session: sess, cfg: config{}, rc: rc}
	b.onReactionAdd(sess, &discordgo.MessageReactionAdd{MessageReaction: &discordgo.MessageReaction{
		UserID: "u1", MessageID: "m1", ChannelID: "thread-9", GuildID: "g1",
		Emoji: discordgo.Emoji{Name: "👍"},
	}})
	mr.Mu.Lock()
	defer mr.Mu.Unlock()
	if len(mr.Msgs) != 1 || mr.Msgs[0].ChatJID != chatJID("g1", "ch-parent") || mr.Msgs[0].Topic != "thread-9" {
		t.Fatalf("thread reaction placed at %+v, want the parent chat with topic thread-9", mr.Msgs)
	}
}

func TestLoadConfig_Defaults(t *testing.T) {
	t.Setenv("DISCORD_TOKEN", "Bot tok")
	t.Setenv("ROUTER_URL", "http://router:7000")
	t.Setenv("CHANNEL_NAME", "")
	t.Setenv("LISTEN_ADDR", "")
	t.Setenv("LISTEN_URL", "")
	cfg := loadConfig(os.Getenv)
	if cfg.Name != "discord" {
		t.Errorf("name = %q", cfg.Name)
	}
	if cfg.ListenAddr != ":8080" || cfg.ListenURL != "http://discord:8080" {
		t.Errorf("addr = %q", cfg.ListenAddr)
	}
}

func TestFetchHistory(t *testing.T) {
	var capturedQuery string
	var capturedPath string
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		capturedPath = r.URL.Path
		capturedQuery = r.URL.RawQuery
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`[
			{"id":"m2","channel_id":"ch-1","content":"second","timestamp":"2026-04-18T12:00:00Z",
			 "author":{"id":"u1","username":"alice"},
			 "message_reference":{"message_id":"parent-9"}},
			{"id":"m1","channel_id":"ch-1","content":"first","timestamp":"2026-04-18T11:00:00Z",
			 "author":{"id":"u1","username":"alice"},
			 "attachments":[{"id":"a1","filename":"pic.png","url":"https://cdn/x","content_type":"image/png","size":42}]}
		]`))
	}))
	defer srv.Close()
	defer mockDiscordEndpoints(srv.URL)()

	b := &bot{session: newTestSession(t), cfg: config{AssistantName: "Ari"}}
	// leave b.files nil — FetchHistory should fall back to the raw CDN URL.

	before, _ := time.Parse(time.RFC3339, "2026-04-19T00:00:00Z")
	resp, err := b.FetchHistory(chanlib.HistoryRequest{
		ChatJID: "discord:ch-1", Before: before, Limit: 50,
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Source != "platform" {
		t.Errorf("source = %q", resp.Source)
	}
	if len(resp.Messages) != 2 {
		t.Fatalf("got %d messages", len(resp.Messages))
	}
	if resp.Messages[0].ID != "m2" || resp.Messages[0].ReplyTo != "parent-9" {
		t.Errorf("msg[0] = %+v", resp.Messages[0])
	}
	if resp.Messages[1].ID != "m1" || len(resp.Messages[1].Attachments) != 1 {
		t.Errorf("msg[1] = %+v", resp.Messages[1])
	}
	if resp.Messages[1].Attachments[0].URL != "https://cdn/x" {
		t.Errorf("attachment url = %q (expected raw CDN when files cache nil)", resp.Messages[1].Attachments[0].URL)
	}
	if resp.Messages[1].Sender != "discord:user/u1" || resp.Messages[1].SenderName != "alice" {
		t.Errorf("sender = %s / %s", resp.Messages[1].Sender, resp.Messages[1].SenderName)
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.HasSuffix(capturedPath, "/channels/ch-1/messages") {
		t.Errorf("path = %q", capturedPath)
	}
	if !strings.Contains(capturedQuery, "limit=50") {
		t.Errorf("query missing limit: %q", capturedQuery)
	}
	if !strings.Contains(capturedQuery, "before=") {
		t.Errorf("query missing before snowflake: %q", capturedQuery)
	}
}

func TestFetchHistory_ClampsLimit(t *testing.T) {
	var captured string
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		captured = r.URL.RawQuery
		mu.Unlock()
		w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	defer mockDiscordEndpoints(srv.URL)()

	b := &bot{session: newTestSession(t)}
	_, err := b.FetchHistory(chanlib.HistoryRequest{ChatJID: "discord:ch-1", Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(captured, "limit=100") {
		t.Errorf("limit not clamped to 100: %q", captured)
	}
}

func TestFetchHistory_HTTPRegistered(t *testing.T) {
	// The adapter mux should register /v1/history when the bot implements
	// HistoryProvider. Assert that the real *bot satisfies the interface.
	var _ chanlib.HistoryProvider = (*bot)(nil)
}

func os_WriteFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestIsMentioned(t *testing.T) {
	const botID = "bot-1"
	b := &bot{
		session: &discordgo.Session{
			State: &discordgo.State{Ready: discordgo.Ready{User: &discordgo.User{ID: botID}}},
		},
	}

	t.Run("explicit @mention", func(t *testing.T) {
		m := &discordgo.MessageCreate{Message: &discordgo.Message{
			Mentions: []*discordgo.User{{ID: botID}},
		}}
		if !b.isMentioned(m) {
			t.Fatal("explicit @mention should be detected")
		}
	})

	t.Run("reply via ReferencedMessage no longer counts (gateway handles)", func(t *testing.T) {
		m := &discordgo.MessageCreate{Message: &discordgo.Message{
			ReferencedMessage: &discordgo.Message{Author: &discordgo.User{ID: botID}},
		}}
		if b.isMentioned(m) {
			t.Fatal("reply-to-bot promotion lives in gateway now; isMentioned must NOT classify it")
		}
	})

	t.Run("non-reply, no mention", func(t *testing.T) {
		m := &discordgo.MessageCreate{Message: &discordgo.Message{Content: "hi"}}
		if b.isMentioned(m) {
			t.Fatal("plain message should not count as mention")
		}
	})
}

// A thread turn types in the thread channel and a root turn in the parent; the
// two indicators are independent (BUGS L882).
func TestTyping_TopicTargetsThread(t *testing.T) {
	var mu sync.Mutex
	hit := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hit[r.URL.Path]++
		mu.Unlock()
		w.WriteHeader(204)
	}))
	defer srv.Close()
	defer mockDiscordEndpoints(srv.URL)()

	b := &bot{session: newTestSession(t)}
	b.typing = chanlib.NewTypingRefresher(20*time.Millisecond, time.Second, b.sendTyping)
	defer b.typing.Stop()

	count := func(path string) int {
		mu.Lock()
		defer mu.Unlock()
		return hit[path]
	}
	b.Typing("discord:g/parent", "thread-1", true)
	b.Typing("discord:g/parent", "", true)
	if count("/channels/thread-1/typing") < 1 || count("/channels/parent/typing") < 1 {
		t.Fatalf("typing hits = %v, want a send in thread-1 and in parent", hit)
	}
	// Stopping the root leaves the thread's indicator refreshing.
	b.Typing("discord:g/parent", "", false)
	time.Sleep(30 * time.Millisecond)
	root, thread := count("/channels/parent/typing"), count("/channels/thread-1/typing")
	time.Sleep(100 * time.Millisecond)
	if count("/channels/parent/typing") != root {
		t.Errorf("root kept typing after its stop")
	}
	if count("/channels/thread-1/typing") <= thread {
		t.Errorf("the root's stop ended the thread's indicator")
	}
}
