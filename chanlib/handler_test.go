package chanlib

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/retry"
)

func TestFailureFactsOnHTTP(t *testing.T) {
	due := time.Now().UTC().Add(3 * time.Hour).Truncate(time.Second)
	w := httptest.NewRecorder()
	writeBotResult(w, "", &retry.Error{Failure: retry.Failure{Kind: "transient", RetryAt: due}, Err: errors.New("limited")})
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") != due.Format(http.TimeFormat) {
		t.Fatalf("status = %d, Retry-After = %q", w.Code, w.Header().Get("Retry-After"))
	}
	w = httptest.NewRecorder()
	writeBotResult(w, "", errors.New("unknown"))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("unknown status = %d", w.Code)
	}
}

type mockBot struct {
	sendReq   SendRequest
	sendID    string
	sendErr   error
	fileJID   string
	fileName  string
	fileID    string
	fileErr   error
	voiceJID  string
	voicePath string
	voiceCap  string
	voiceErr  error
	voiceID   string
	typJID    string
	typTopic  string
	typOn     bool
	NoSocial
}

func (m *mockBot) Send(req SendRequest) (string, error) {
	m.sendReq = req
	return m.sendID, m.sendErr
}

func (m *mockBot) SendFile(jid, _, name, _, _, _, _ string, _ string) (string, error) {
	m.fileJID = jid
	m.fileName = name
	return m.fileID, m.fileErr
}

func (m *mockBot) SendVoice(jid, audioPath, caption, _, _ string, _ string) (string, error) {
	m.voiceJID = jid
	m.voicePath = audioPath
	m.voiceCap = caption
	return m.voiceID, m.voiceErr
}

func (m *mockBot) Typing(jid, topic string, on bool) {
	m.typJID = jid
	m.typTopic = topic
	m.typOn = on
}

func mux(bot *mockBot) http.Handler {
	return NewAdapterMux("test", []string{"test:"}, bot,
		func() bool { return true }, func() int64 { return time.Now().Unix() }, nil)
}

func muxConn(bot *mockBot, connected func() bool) http.Handler {
	return NewAdapterMux("test", []string{"test:"}, bot, connected,
		func() int64 { return time.Now().Unix() }, nil)
}

func muxFull(bot *mockBot, connected func() bool, lastInbound func() int64) http.Handler {
	return NewAdapterMux("test", []string{"test:"}, bot, connected, lastInbound, nil)
}

func TestHandlerSend(t *testing.T) {
	bot := &mockBot{sendID: "msg-1"}
	h := mux(bot)
	body, _ := json.Marshal(map[string]string{
		"chat_jid": "test:1", "content": "hi", "reply_to": "r1", "thread_id": "t1",
	})
	req := httptest.NewRequest("POST", "/send", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer secret")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)

	if w.Code != 200 {
		t.Fatalf("status = %d", w.Code)
	}
	var resp map[string]any
	json.NewDecoder(w.Body).Decode(&resp)
	if resp["ok"] != true {
		t.Errorf("ok = %v", resp["ok"])
	}
	if resp["id"] != "msg-1" {
		t.Errorf("id = %v", resp["id"])
	}
	if bot.sendReq.ChatJID != "test:1" || bot.sendReq.Content != "hi" {
		t.Errorf("send req = %+v", bot.sendReq)
	}
	if bot.sendReq.ReplyTo != "r1" || bot.sendReq.ThreadID != "t1" {
		t.Errorf("send req = %+v", bot.sendReq)
	}
}

func TestHandlerSendNoID(t *testing.T) {
	bot := &mockBot{sendID: ""}
	h := mux(bot)
	body, _ := json.Marshal(map[string]string{"chat_jid": "test:1", "content": "hi"})
	req := httptest.NewRequest("POST", "/send", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer secret")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)

	var resp map[string]any
	json.NewDecoder(w.Body).Decode(&resp)
	if _, ok := resp["id"]; ok {
		t.Errorf("id should be absent, got %v", resp["id"])
	}
}

func TestHandlerSendMissing(t *testing.T) {
	bot := &mockBot{}
	h := mux(bot)
	body, _ := json.Marshal(map[string]string{"chat_jid": "test:1"})
	req := httptest.NewRequest("POST", "/send", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer secret")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 400 {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}

func TestHandlerSendError(t *testing.T) {
	bot := &mockBot{sendErr: errors.New("fail")}
	h := mux(bot)
	body, _ := json.Marshal(map[string]string{"chat_jid": "test:1", "content": "hi"})
	req := httptest.NewRequest("POST", "/send", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer secret")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	// An unknown send outcome is a terminal 4xx (plan-09 writeBotResult).
	if w.Code != 400 {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}

// bot.Send returning ErrInvalidRequest (a permanent caller error, e.g.
// thread_not_found) must produce 400, not 502 — routd must not retry a
// request the platform will never accept.
func TestHandlerSendInvalidRequest(t *testing.T) {
	bot := &mockBot{sendErr: fmt.Errorf("%w: thread_not_found", ErrInvalidRequest)}
	h := mux(bot)
	body, _ := json.Marshal(map[string]string{"chat_jid": "test:1", "content": "hi"})
	req := httptest.NewRequest("POST", "/send", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer secret")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 400 {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}

func TestHandlerSendFile(t *testing.T) {
	bot := &mockBot{fileID: "file-1"}
	h := mux(bot)
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mw.WriteField("chat_jid", "test:1")
	mw.WriteField("filename", "pic.jpg")
	fw, _ := mw.CreateFormFile("file", "pic.jpg")
	fw.Write([]byte("data"))
	mw.Close()

	req := httptest.NewRequest("POST", "/send-file", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer secret")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)

	if w.Code != 200 {
		t.Fatalf("status = %d", w.Code)
	}
	if bot.fileJID != "test:1" || bot.fileName != "pic.jpg" {
		t.Errorf("file = %q %q", bot.fileJID, bot.fileName)
	}
	var resp map[string]any
	json.NewDecoder(w.Body).Decode(&resp)
	if resp["id"] != "file-1" {
		t.Errorf("id = %v, want file-1 (platform message id must round-trip)", resp["id"])
	}
}

func TestHandlerSendFileMissingJID(t *testing.T) {
	bot := &mockBot{}
	h := mux(bot)
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mw.WriteField("filename", "pic.jpg")
	fw, _ := mw.CreateFormFile("file", "pic.jpg")
	fw.Write([]byte("data"))
	mw.Close()

	req := httptest.NewRequest("POST", "/send-file", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer secret")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 400 {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}

func TestHandlerSendFileError(t *testing.T) {
	bot := &mockBot{fileErr: errors.New("boom")}
	h := mux(bot)
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mw.WriteField("chat_jid", "test:1")
	fw, _ := mw.CreateFormFile("file", "pic.jpg")
	fw.Write([]byte("data"))
	mw.Close()

	req := httptest.NewRequest("POST", "/send-file", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer secret")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	// An unknown send outcome is a terminal 4xx (plan-09 writeBotResult).
	if w.Code != 400 {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}

func TestHandlerSendFileBadMultipart(t *testing.T) {
	bot := &mockBot{}
	h := mux(bot)
	// multipart content-type header but a body that isn't a valid multipart stream.
	req := httptest.NewRequest("POST", "/send-file", bytes.NewReader([]byte("garbage")))
	req.Header.Set("Content-Type", "multipart/form-data; boundary=xyz")
	req.Header.Set("Authorization", "Bearer secret")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 400 {
		t.Fatalf("status = %d, want 400 for bad multipart", w.Code)
	}
}

// receiveUpload sanitizes the attacker-controlled filename so an upload can't
// escape the temp dir. Pure-traversal names are rejected (400); names with a
// safe basename are collapsed to that basename. Either way the bot must never
// see a path separator or "..". Regression = path-traversal write.
func TestHandlerSendFilePathTraversalFilename(t *testing.T) {
	for _, tt := range []struct {
		name, want string // want="" ⇒ expect 400 reject
	}{
		{"..", ""},
		{"../..", ""},
		{"../escape", "escape"},
		{"../../etc/passwd", "passwd"},
		{"a/b", "b"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			bot := &mockBot{}
			h := mux(bot)
			var buf bytes.Buffer
			mw := multipart.NewWriter(&buf)
			mw.WriteField("chat_jid", "test:1")
			mw.WriteField("filename", tt.name)
			fw, _ := mw.CreateFormFile("file", "pic.jpg")
			fw.Write([]byte("data"))
			mw.Close()

			req := httptest.NewRequest("POST", "/send-file", &buf)
			req.Header.Set("Content-Type", mw.FormDataContentType())
			req.Header.Set("Authorization", "Bearer secret")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)

			if tt.want == "" {
				if w.Code != 400 {
					t.Fatalf("status = %d, want 400 reject for %q", w.Code, tt.name)
				}
				return
			}
			if w.Code != 200 {
				t.Fatalf("status = %d, want 200 for %q", w.Code, tt.name)
			}
			if bot.fileName != tt.want {
				t.Errorf("filename %q sanitized to %q, want %q", tt.name, bot.fileName, tt.want)
			}
			if strings.ContainsAny(bot.fileName, `/\`) || strings.Contains(bot.fileName, "..") {
				t.Errorf("filename %q reached bot unsanitized as %q", tt.name, bot.fileName)
			}
		})
	}
}

func TestHandlerTyping(t *testing.T) {
	for _, tt := range []struct {
		name  string
		body  any
		code  int
		jid   string
		on    bool
		topic string
	}{
		{"topic", map[string]any{"chat_jid": "test:1", "topic": "th-9", "on": true}, 200, "test:1", true, "th-9"},
		{"on", map[string]any{"chat_jid": "test:1", "on": true}, 200, "test:1", true, ""},
		{"off", map[string]any{"chat_jid": "test:1", "on": false}, 200, "test:1", false, ""},
		{"missing_jid", map[string]any{"on": true}, 400, "", false, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			bot := &mockBot{}
			h := mux(bot)
			b, _ := json.Marshal(tt.body)
			req := httptest.NewRequest("POST", "/typing", bytes.NewReader(b))
			req.Header.Set("Authorization", "Bearer secret")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if w.Code != tt.code {
				t.Fatalf("status = %d, want %d", w.Code, tt.code)
			}
			if tt.code == 200 && (bot.typJID != tt.jid || bot.typOn != tt.on || bot.typTopic != tt.topic) {
				t.Errorf("typing = %q %v, want %q %v", bot.typJID, bot.typOn, tt.jid, tt.on)
			}
		})
	}
}

func TestHandlerTypingInvalidJSON(t *testing.T) {
	bot := &mockBot{}
	h := mux(bot)
	req := httptest.NewRequest("POST", "/typing", bytes.NewReader([]byte("not json")))
	req.Header.Set("Authorization", "Bearer secret")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 400 {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}

func TestHandlerHealth(t *testing.T) {
	for _, tt := range []struct {
		name      string
		connected bool
		wantCode  int
		wantStat  string
	}{
		{"connected", true, 200, "ok"},
		{"disconnected", false, 503, "disconnected"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			bot := &mockBot{}
			connected := tt.connected
			h := muxConn(bot, func() bool { return connected })
			req := httptest.NewRequest("GET", "/health", nil)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)

			if w.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d", w.Code, tt.wantCode)
			}
			var resp map[string]any
			json.NewDecoder(w.Body).Decode(&resp)
			if resp["status"] != tt.wantStat {
				t.Errorf("status = %v, want %v", resp["status"], tt.wantStat)
			}
			if resp["name"] != "test" {
				t.Errorf("name = %v", resp["name"])
			}
		})
	}
}

func TestHandlerPanicsOnNilIsConnected(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("expected panic when isConnected is nil")
		}
	}()
	NewAdapterMux("test", []string{"test:"}, &mockBot{}, nil,
		func() int64 { return 0 }, nil)
}

func TestHandlerPanicsOnNilLastInboundAt(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("expected panic when lastInboundAt is nil")
		}
	}()
	NewAdapterMux("test", []string{"test:"}, &mockBot{},
		func() bool { return true }, nil, nil)
}

func TestHandlerHealthStale(t *testing.T) {
	bot := &mockBot{}
	old := time.Now().Add(-10 * time.Minute).Unix()
	h := muxFull(bot, func() bool { return true }, func() int64 { return old })
	req := httptest.NewRequest("GET", "/health", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	var resp map[string]any
	json.NewDecoder(w.Body).Decode(&resp)
	if resp["status"] != "stale" {
		t.Errorf("status = %v, want stale", resp["status"])
	}
	if _, ok := resp["stale_seconds"]; !ok {
		t.Errorf("stale_seconds missing")
	}
}

func TestHandlerHealthDisconnectedBeatsStale(t *testing.T) {
	bot := &mockBot{}
	old := time.Now().Add(-10 * time.Minute).Unix()
	h := muxFull(bot, func() bool { return false }, func() int64 { return old })
	req := httptest.NewRequest("GET", "/health", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 503 {
		t.Fatalf("status = %d, want 503", w.Code)
	}
	var resp map[string]any
	json.NewDecoder(w.Body).Decode(&resp)
	if resp["status"] != "disconnected" {
		t.Errorf("status = %v, want disconnected", resp["status"])
	}
}

// bot.Post returning *UnsupportedError must produce a 501 body carrying
// tool/platform/hint.
func TestHandlerPostUnsupportedStructured(t *testing.T) {
	b := &mockBotPost{err: Unsupported("post", "test", "use send instead")}
	h := mux(&mockBot{}) // need a fresh mux pointing at b
	_ = h
	mux2 := NewAdapterMux("test", []string{"test:"}, b,
		func() bool { return true }, func() int64 { return time.Now().Unix() }, nil)
	body, _ := json.Marshal(map[string]string{"chat_jid": "test:1", "content": "x"})
	req := httptest.NewRequest("POST", "/post", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer secret")
	w := httptest.NewRecorder()
	mux2.ServeHTTP(w, req)
	if w.Code != 501 {
		t.Fatalf("status = %d, want 501", w.Code)
	}
	var resp map[string]any
	json.NewDecoder(w.Body).Decode(&resp)
	if resp["tool"] != "post" || resp["platform"] != "test" || resp["hint"] != "use send instead" {
		t.Errorf("body = %v", resp)
	}
}

// Plain ErrUnsupported still produces the legacy
// {"ok":false,"error":"unsupported"} body.
func TestHandlerPostUnsupportedPlain(t *testing.T) {
	b := &mockBotPost{err: ErrUnsupported}
	mux2 := NewAdapterMux("test", []string{"test:"}, b,
		func() bool { return true }, func() int64 { return time.Now().Unix() }, nil)
	body, _ := json.Marshal(map[string]string{"chat_jid": "test:1", "content": "x"})
	req := httptest.NewRequest("POST", "/post", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer secret")
	w := httptest.NewRecorder()
	mux2.ServeHTTP(w, req)
	if w.Code != 501 {
		t.Fatalf("status = %d, want 501", w.Code)
	}
	var resp map[string]any
	json.NewDecoder(w.Body).Decode(&resp)
	if resp["error"] != "unsupported" {
		t.Errorf("body = %v", resp)
	}
	if _, has := resp["hint"]; has {
		t.Errorf("plain unsupported should not carry hint, got %v", resp)
	}
}

func TestUnsupportedErrorIs(t *testing.T) {
	e := Unsupported("forward", "bluesky", "no native primitive")
	if !errors.Is(e, ErrUnsupported) {
		t.Error("structured UnsupportedError must satisfy errors.Is(ErrUnsupported)")
	}
}

type mockBotPost struct {
	NoFileSender
	NoVoiceSender
	NoSocial
	err error
}

func (m *mockBotPost) Send(SendRequest) (string, error) { return "", nil }
func (m *mockBotPost) Typing(string, string, bool)      {}
func (m *mockBotPost) Post(PostRequest) (string, error) { return "", m.err }

// writeBotResult maps error classes to HTTP status: a caller-input error
// (ErrInvalidRequest, e.g. slack invalid_name) must reach the agent as 400,
// not a 502 transport failure.
func TestWriteBotResult_StatusByErrorClass(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"ok", nil, 200},
		{"unsupported", ErrUnsupported, 501},
		{"invalid", fmt.Errorf("%w: bad emoji", ErrInvalidRequest), 400},
		{"upstream", errors.New("boom"), 400},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			writeBotResult(w, "", c.err)
			if w.Code != c.want {
				t.Errorf("status = %d, want %d", w.Code, c.want)
			}
		})
	}
}

// Every verb caps the request body at MaxAdapterJSONBody. Nothing covered
// that, so collapsing the ten handlers onto one shared shape could have
// dropped the cap silently — an unauthenticated POST would then stream
// unbounded JSON into the adapter's memory.
func TestHandlerSend_BodyIsCapped(t *testing.T) {
	bot := &mockBot{}
	h := mux(bot)
	huge := `{"chat_jid":"test:1","content":"` + strings.Repeat("a", MaxAdapterJSONBody+1024) + `"}`
	req := httptest.NewRequest("POST", "/send", strings.NewReader(huge))
	req.Header.Set("Authorization", "Bearer secret")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 400 {
		t.Fatalf("status = %d, want 400 — an oversize body must be refused", w.Code)
	}
	if bot.sendReq.ChatJID != "" {
		t.Fatalf("bot.Send saw %+v; an oversize body must never reach the adapter", bot.sendReq)
	}
}

// bot.Send returning ErrPermanent — a revoked credential, a deleted thread —
// must produce 400 too. At 502 chanreg read the refusal as transient: routd
// spent all ten attempts on it and the MCP path told the agent the router
// would re-send a message that never sends (BUGS L414).
func TestHandlerSendPermanentRefusal(t *testing.T) {
	bot := &mockBot{sendErr: fmt.Errorf("%w: github 401 Unauthorized", ErrPermanent)}
	h := mux(bot)
	body, _ := json.Marshal(map[string]string{"chat_jid": "test:1", "content": "hi"})
	req := httptest.NewRequest("POST", "/send", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer secret")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 400 {
		t.Fatalf("status = %d, want 400: routd reads 4xx as the refusal it is", w.Code)
	}
}

type albumBot struct {
	mockBot
	calls int
}

func (a *albumBot) SendAlbum(_ string, items []AlbumItem, _, _, _, _ string) ([]string, error) {
	a.calls++
	ids := make([]string, len(items))
	for i := range items {
		ids[i] = "m" + strconv.Itoa(i)
	}
	return ids, nil
}

// A retried album call under one key answers the first call's ids and sends
// nothing again.
func TestHandlerSendAlbumOncePerKey(t *testing.T) {
	bot := &albumBot{}
	h := handleSendAlbum(bot, testStore(t))
	for range 2 {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		mw.WriteField("chat_jid", "test:1")
		mw.WriteField("idempotency_key", "album-key")
		mw.WriteField("items", `[{"filename":"a.png"},{"filename":"b.png"}]`)
		for i := range 2 {
			fw, _ := mw.CreateFormFile("file_"+strconv.Itoa(i), "x")
			fw.Write([]byte("data"))
		}
		mw.Close()
		req := httptest.NewRequest("POST", "/send-album", &buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"ids":["m0","m1"]`) {
			t.Fatalf("status %d body %s", w.Code, w.Body)
		}
	}
	if bot.calls != 1 {
		t.Fatalf("album sent %d times, want 1", bot.calls)
	}
}
