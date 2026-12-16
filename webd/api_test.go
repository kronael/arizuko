package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store/messages"
)

// POST /v1/round_done resolves turn_id→topic and publishes round_done to the
// chatJID/topic key the SSE subscriber listens on — the wire carries the chat
// JID verbatim (BUGS L30). This drives every SSE turn-close, so a regression
// hangs the chat widget. (The routd→webd auth gate itself — ES256
// service:routd — is covered in chanlib/auth_test.go.)
func TestHandleRoundDone(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "main", "Main")

	// Seed the turn message so turn_id→topic resolves, then assert publish lands
	// on the matching chatJID/topic key.
	turnID := "turn-rd"
	if err := messages.PutMessage(st, core.Message{
		ID: turnID, ChatJID: "web:main", Content: "q",
		Timestamp: time.Now(), Topic: "tt", TurnID: turnID,
	}); err != nil {
		t.Fatalf("PutMessage: %v", err)
	}
	ch, unsub := s.hub.subscribe("web:main", "tt")
	defer unsub()

	body := `{"turn_id":"` + turnID + `","chat_jid":"web:main","status":"ok"}`
	req := httptest.NewRequest("POST", "/v1/round_done", strings.NewReader(body))
	w := httptest.NewRecorder()
	s.handleRoundDone(w, req)
	if w.Code != 200 {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	select {
	case frame := <-ch:
		if !strings.Contains(frame, `"turn_id":"`+turnID+`"`) ||
			!strings.Contains(frame, "round_done") {
			t.Errorf("round_done frame wrong: %s", frame)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("no round_done publish on the turn's chatJID/topic key")
	}
}

// A hook: chat JID must round-trip the round_done path untouched: topic lookup
// AND hub key use the wire chat_jid verbatim. The old handler rebuilt
// "web:"+folder, so a hook chat's topic lookup missed and the event published
// under an empty-topic key nobody subscribes to (BUGS L30).
func TestHandleRoundDone_HookJID(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "acme", "Acme")

	turnID := "turn-hook"
	if err := messages.PutMessage(st, core.Message{
		ID: turnID, ChatJID: "hook:acme/stripe", Content: "q",
		Timestamp: time.Now(), Topic: "tt", TurnID: turnID,
	}); err != nil {
		t.Fatalf("PutMessage: %v", err)
	}
	ch, unsub := s.hub.subscribe("hook:acme/stripe", "tt")
	defer unsub()

	body := `{"turn_id":"` + turnID + `","chat_jid":"hook:acme/stripe","status":"ok"}`
	req := httptest.NewRequest("POST", "/v1/round_done", strings.NewReader(body))
	w := httptest.NewRecorder()
	s.handleRoundDone(w, req)
	if w.Code != 200 {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	select {
	case frame := <-ch:
		if !strings.Contains(frame, `"turn_id":"`+turnID+`"`) ||
			!strings.Contains(frame, "round_done") {
			t.Errorf("round_done frame wrong: %s", frame)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("no round_done publish on the hook chat's chatJID/topic key")
	}
}

// GET /api/groups returns groups the user has ACL for, via s.groupList().
func TestAPIGroups_ListsAll(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "main", "Main")
	seedGroup(t, st, "other", "Other")
	seedACL(t, st, "alice", "interact", "**", "allow")

	req := httptest.NewRequest("GET", "/api/groups", nil)
	req.Header.Set("X-User-Sub", "user:alice")
	w := httptest.NewRecorder()
	s.handleAPIGroups(w, req)

	if w.Code != 200 {
		t.Fatalf("status = %d", w.Code)
	}
	var resp struct {
		Data []groupOut `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(resp.Data) != 2 {
		t.Fatalf("groups = %d, want 2: %+v", len(resp.Data), resp.Data)
	}
}

// GET /api/groups/<folder>/topics returns topic summaries.
func TestAPITopics(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "main", "Main")

	now := time.Now()
	_ = messages.PutMessage(st, core.Message{
		ID: "m1", ChatJID: "web:main", Content: "hello",
		Timestamp: now, Topic: "ta",
	})

	req := httptest.NewRequest("GET", "/api/groups/main/topics", nil)
	req.SetPathValue("folder", "main")
	w := httptest.NewRecorder()
	s.handleAPITopics(w, req)

	if w.Code != 200 {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"ta"`) {
		t.Errorf("want topic id ta in body: %s", w.Body.String())
	}
}

// GET /api/groups/<folder>/messages returns the topic message list with
// role mapping (bot => assistant).
func TestAPIMessages(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "main", "Main")

	now := time.Now()
	_ = messages.PutMessage(st, core.Message{
		ID: "u1", ChatJID: "web:main", Content: "ping",
		Timestamp: now.Add(-time.Second), Topic: "t1", Name: "Alice",
	})
	_ = messages.PutMessage(st, core.Message{
		ID: "b1", ChatJID: "web:main", Content: "pong",
		Timestamp: now, Topic: "t1", BotMsg: true,
	})

	req := httptest.NewRequest("GET", "/api/groups/main/messages?topic=t1", nil)
	req.SetPathValue("folder", "main")
	w := httptest.NewRecorder()
	s.handleAPIMessages(w, req)

	if w.Code != 200 {
		t.Fatalf("status = %d", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, `"role":"assistant"`) {
		t.Errorf("bot role should map to assistant: %s", body)
	}
	if !strings.Contains(body, `"role":"user"`) {
		t.Errorf("user role missing: %s", body)
	}
}

// Invalid before= parameter falls through to default (now), returning the
// regular list — the code path swallows the parse error.
func TestAPIMessages_InvalidBefore(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "main", "Main")
	_ = messages.PutMessage(st, core.Message{
		ID: "x1", ChatJID: "web:main", Content: "x",
		Timestamp: time.Now(), Topic: "t1",
	})

	req := httptest.NewRequest("GET",
		"/api/groups/main/messages?topic=t1&before=not-a-date", nil)
	req.SetPathValue("folder", "main")
	w := httptest.NewRecorder()
	s.handleAPIMessages(w, req)

	if w.Code != 200 {
		t.Fatalf("status = %d", w.Code)
	}
}

// POST /api/groups/<folder>/typing returns 202 Accepted (no-op).
func TestAPITyping(t *testing.T) {
	s, _, _ := newTestServer(t)
	req := httptest.NewRequest("POST", "/api/groups/main/typing", nil)
	w := httptest.NewRecorder()
	s.handleAPITyping(w, req)
	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202", w.Code)
	}
}

// POST /send (channel callback from routd) publishes assistant message on the
// hub and returns the new id. routd is the sole message appender — webd only
// publishes to SSE subscribers, no local storage.
func TestHandleSend(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "main", "Main")

	// Subscribe to hub before send so we can assert publish happened.
	// The key is the chat JID verbatim.
	ch, unsub := s.hub.subscribe("web:main", "")
	defer unsub()

	body := `{"chat_jid":"web:main","content":"bot reply"}`
	req := httptest.NewRequest("POST", "/send", strings.NewReader(body))
	w := httptest.NewRecorder()
	s.handleSend(w, req)

	if w.Code != 200 {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		OK bool   `json:"ok"`
		ID string `json:"id"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if !resp.OK || resp.ID == "" {
		t.Fatalf("bad resp: %s", w.Body.String())
	}

	// Hub received publish? (no local storage — routd is the sole appender)
	select {
	case frame := <-ch:
		if !strings.Contains(frame, `"role":"assistant"`) {
			t.Errorf("hub frame wrong: %s", frame)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("no hub publish")
	}
}

// /send rejects missing chat_jid or content.
func TestHandleSend_BadBody(t *testing.T) {
	s, _, _ := newTestServer(t)
	cases := []string{
		`{}`,
		`{"chat_jid":"web:main"}`,
		`{"content":"hi"}`,
		`not json`,
	}
	for _, body := range cases {
		req := httptest.NewRequest("POST", "/send", strings.NewReader(body))
		w := httptest.NewRecorder()
		s.handleSend(w, req)
		if w.Code != 400 {
			t.Errorf("body=%q status = %d, want 400", body, w.Code)
		}
	}
}

// /typing is a liveness no-op — returns {ok:true}.
func TestHandleTyping(t *testing.T) {
	s, _, _ := newTestServer(t)
	req := httptest.NewRequest("POST", "/typing", nil)
	w := httptest.NewRecorder()
	s.handleTyping(w, req)
	if w.Code != 200 {
		t.Fatalf("status = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Errorf("body = %s", w.Body.String())
	}
}

// /health reports the adapter metadata.
func TestHandleHealth(t *testing.T) {
	s, _, _ := newTestServer(t)
	req := httptest.NewRequest("GET", "/health", nil)
	w := httptest.NewRecorder()
	s.handleHealth(w, req)
	if w.Code != 200 {
		t.Fatalf("status = %d", w.Code)
	}
	var got map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if got["status"] != "ok" || got["name"] != "web" {
		t.Errorf("health payload wrong: %+v", got)
	}
}

func TestGroupListsRespectFolderGrants(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "private", "Private")
	seedGroup(t, st, "allowed", "Allowed")
	seedACL(t, st, "alice", "interact", "allowed", "allow")
	for _, path := range []string{"/api/groups", "/x/groups"} {
		req := httptest.NewRequest("GET", path, nil)
		for k, v := range signUserHeaders(map[string]string{"X-User-Sub": "user:alice", "X-User-Groups": `["allowed"]`}) {
			req.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		s.handler().ServeHTTP(w, req)
		if w.Code != 200 || strings.Contains(w.Body.String(), "private") || !strings.Contains(w.Body.String(), "allowed") {
			t.Errorf("%s: status=%d body=%s", path, w.Code, w.Body.String())
		}
	}
}

func TestNewTopicIDsAreUniqueAtSameTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := newTopicID(), newTopicID()
		if a == b {
			t.Fatalf("duplicate topic %q", a)
		}
	})
}

// A deny row removes a folder from every listing and gate even under an allow
// that covers it; a `*` grant covers direct children only. The stamped
// X-User-Groups header decides nothing.
func TestFolderAccessIsAuthorizeOnTheFolder(t *testing.T) {
	s, _, st := newTestServer(t)
	for _, f := range []string{"a/open", "a/secret", "a/open/deep", "b"} {
		seedGroup(t, st, f, f)
	}
	seedACL(t, st, "alice", "interact", "a/**", "allow")
	seedACL(t, st, "alice", "interact", "a/secret", "deny")

	req := httptest.NewRequest("GET", "/api/groups", nil)
	req.Header.Set("X-User-Sub", "user:alice")
	req.Header.Set("X-User-Groups", `["**"]`)
	w := httptest.NewRecorder()
	s.handleAPIGroups(w, req)
	var resp struct {
		Data []groupOut `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, g := range resp.Data {
		got[g.Folder] = true
	}
	if !got["a/open"] || !got["a/open/deep"] || got["a/secret"] || got["b"] {
		t.Errorf("listing = %v, want a/open and a/open/deep only", got)
	}
	if s.mayFolder(req, "a/secret") || !s.mayFolder(req, "a/open") || s.mayFolder(req, "b") {
		t.Error("mayFolder disagrees with the listing")
	}
}
