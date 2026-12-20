package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/feeds"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/turns"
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

// An invalid before= parameter is a 400 JSON error.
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

	if w.Code != 400 || !strings.Contains(w.Body.String(), `"error":"bad_before"`) {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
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

// The frame of a reply carries routd's id for the row, so the next reply of the
// turn, which names that id as reply_to, lands in the same conversation.
func TestHandleSendRoutesATurnsSecondReplyToItsTopic(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "main", "Main")
	putRows(t, st, core.Message{ID: "trigger", ChatJID: "web:main", Sender: "op", Content: "twice", Timestamp: time.Now(), Topic: "t1"},
		core.Message{ID: "first-row", ChatJID: "web:main", BotMsg: true, Content: "first", Timestamp: time.Now(), Topic: "t1"})
	ch, unsub := s.hub.subscribe("web:main", "t1")
	defer unsub()
	send := func(body string) string {
		w := httptest.NewRecorder()
		s.handleSend(w, httptest.NewRequest("POST", "/send", strings.NewReader(body)))
		return w.Body.String()
	}
	if got := send(`{"chat_jid":"web:main","content":"first","reply_to":"trigger","idempotency_key":"first-row"}`); !strings.Contains(got, `"id":"first-row"`) {
		t.Fatalf("send answered %s, want routd's row id", got)
	}
	<-ch
	send(`{"chat_jid":"web:main","content":"second","reply_to":"first-row","idempotency_key":"second-row"}`)
	select {
	case frame := <-ch:
		if !strings.Contains(frame, `"content":"second"`) || !strings.Contains(frame, `"id":"second-row"`) {
			t.Errorf("frame %s", frame)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("the second reply did not reach topic t1")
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
	for _, path := range []string{"/api/groups"} {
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
// that covers it. The stamped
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

func putRows(t *testing.T, st *store.Store, rows ...core.Message) {
	t.Helper()
	for _, row := range rows {
		if err := messages.PutMessage(st, row); err != nil {
			t.Fatal(err)
		}
	}
}

func apiTopicIDs(t *testing.T, s *server, sub string) []string {
	t.Helper()
	req := httptest.NewRequest("GET", "/api/groups/atlas/topics", nil)
	req.SetPathValue("folder", "atlas")
	req.Header.Set("X-User-Sub", sub)
	w := httptest.NewRecorder()
	s.handleAPITopics(w, req)
	if w.Code != 200 {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data []struct{ ID string } `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, d := range resp.Data {
		ids = append(ids, d.ID)
	}
	return ids
}

func TestAPITopicsListOnlyTheCallersConversations(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "atlas", "Atlas")
	now := time.Now().Add(-time.Hour)
	putRows(t, st,
		core.Message{ID: "o1", ChatJID: "web:atlas", Sender: "op", Content: "op question", Timestamp: now, Topic: "top-op"},
		core.Message{ID: "o2", ChatJID: "web:atlas", Content: "op answer", Timestamp: now.Add(time.Second), Topic: "top-op", BotMsg: true},
		core.Message{ID: "a1", ChatJID: "web:atlas", Sender: "alice", Content: "alice question", Timestamp: now.Add(2 * time.Second), Topic: "top-alice"},
		core.Message{ID: "a2", ChatJID: "web:atlas", Content: "alice answer", Timestamp: now.Add(3 * time.Second), Topic: "top-alice", BotMsg: true},
	)
	if got := apiTopicIDs(t, s, "alice"); len(got) != 1 || got[0] != "top-alice" {
		t.Errorf("alice sees %v, want [top-alice]", got)
	}
	if got := apiTopicIDs(t, s, "op"); len(got) != 1 || got[0] != "top-op" {
		t.Errorf("op sees %v, want [top-op]", got)
	}
}

func TestAPIMessagesMergesProgressAndPages(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "atlas", "Atlas")
	base := time.Now().Add(-time.Hour).Truncate(time.Second)
	for i := range 60 {
		putRows(t, st, core.Message{
			ID: fmt.Sprintf("m%02d", i), ChatJID: "web:atlas", Sender: "alice", Name: "Alice",
			Content: "hi", Timestamp: base.Add(time.Duration(i) * time.Millisecond), Topic: "t1",
		})
	}
	putRows(t, st, core.Message{ID: "prog", ChatJID: "web:atlas", Topic: "t1", TurnID: "turn", BotMsg: true, Verb: "status", Content: "working", Timestamp: base.Add(time.Second)})
	if _, err := turns.OpenTurnContext(st, "turn", "atlas", "t1", "web:atlas", "u", "", nil); err != nil {
		t.Fatal(err)
	}
	get := func(query string) (frames []frame, more bool) {
		req := httptest.NewRequest("GET", "/api/groups/atlas/messages?"+query, nil)
		req.SetPathValue("folder", "atlas")
		w := httptest.NewRecorder()
		s.handleAPIMessages(w, req)
		if w.Code != 200 {
			t.Fatalf("%s: status %d: %s", query, w.Code, w.Body.String())
		}
		var resp struct {
			Data    []frame `json:"data"`
			HasMore bool    `json:"has_more"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		return resp.Data, resp.HasMore
	}
	page, more := get("topic=t1")
	if !more || len(page) != 51 {
		t.Fatalf("newest page: %d frames, has_more %v; want 50 messages and the progress row, true", len(page), more)
	}
	last := page[len(page)-1]
	if last.ID != "prog" || last.Kind != "status" || last.Role != "assistant" {
		t.Errorf("last frame = %+v, want the progress row", last)
	}
	older, more := get("topic=t1&before=" + url.QueryEscape(page[0].CreatedAt))
	if more || len(older) != 10 {
		t.Fatalf("older page: %d frames, has_more %v; want 10, false", len(older), more)
	}
	seen := map[string]bool{}
	for _, f := range append(older, page...) {
		if seen[f.ID] {
			t.Errorf("%s is on both pages", f.ID)
		}
		seen[f.ID] = true
	}
	if len(seen) != 61 {
		t.Errorf("pages hold %d rows, want 61 with no gap at the shared second", len(seen))
	}
}

func TestAPIMessagesPostErrors(t *testing.T) {
	s, mr, st := newTestServer(t)
	seedGroup(t, st, "atlas", "Atlas")
	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/groups/atlas/messages", strings.NewReader(body))
		req.SetPathValue("folder", "atlas")
		req.Header.Set("X-User-Sub", "alice")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.handleAPIMessagesPost(w, req)
		return w
	}
	check := func(name string, w *httptest.ResponseRecorder, code int, errCode string) {
		t.Helper()
		var e struct{ Error, Message string }
		_ = json.Unmarshal(w.Body.Bytes(), &e)
		if w.Code != code || e.Error != errCode || e.Message == "" {
			t.Errorf("%s: %d %s, want %d with error %q and a message", name, w.Code, w.Body.String(), code, errCode)
		}
	}
	check("empty content", post(`{"content":"  "}`), 400, "content_required")
	check("long topic", post(`{"content":"hi","topic":"`+strings.Repeat("t", 129)+`"}`), 400, "bad_topic")
	check("slash in topic", post(`{"content":"hi","topic":"a/b"}`), 400, "bad_topic")
	check("dot topic", post(`{"content":"hi","topic":"."}`), 400, "bad_topic")
	check("newline topic", post(`{"content":"hi","topic":"a\nb"}`), 400, "bad_topic")
	check("dot-dot topic", post(`{"content":"hi","topic":".."}`), 400, "bad_topic")

	w := post(`{"content":"hi","topic":"t1"}`)
	var ok struct{ ID, Topic string }
	_ = json.Unmarshal(w.Body.Bytes(), &ok)
	if w.Code != 202 || ok.ID == "" || ok.Topic != "t1" {
		t.Errorf("send: %d %s, want 202 {id, topic}", w.Code, w.Body.String())
	}

	mr.close()
	check("routd down", post(`{"content":"hi","topic":"t1"}`), 502, "router_unavailable")
}

func postAs(s *server, sub string, headers map[string]string, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/api/groups/atlas/messages", strings.NewReader(body))
	req.SetPathValue("folder", "atlas")
	req.Header.Set("X-User-Sub", sub)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	s.handleAPIMessagesPost(w, req)
	return w
}

// routd matches a sender-specific grant or deny against the person's bare sub
// ("google:alice"), not the "user:" form the login stamps.
func TestAPIMessagesPostForwardsTheBareSub(t *testing.T) {
	s, mr, st := newTestServer(t)
	seedGroup(t, st, "atlas", "Atlas")
	w := postAs(s, "user:google:alice", map[string]string{"Content-Type": "application/json"}, `{"content":"hi","topic":"t1"}`)
	if w.Code != 202 {
		t.Fatalf("send: %d %s", w.Code, w.Body.String())
	}
	if sent := mr.sent(); len(sent) != 1 || sent[0].Sender != "google:alice" {
		t.Fatalf("routd got %+v, want sender google:alice", sent)
	}
}

// A page on another origin of the same site can make the browser send the
// login cookie; it cannot send JSON without a preflight webd never answers.
func TestAPIMessagesPostRefusesWhatTheChatPageDoesNotSend(t *testing.T) {
	s, mr, st := newTestServer(t)
	seedGroup(t, st, "atlas", "Atlas")
	body := `{"content":"hi","topic":"t1"}`
	for name, h := range map[string]map[string]string{
		"no content type":      {},
		"form content type":    {"Content-Type": "application/x-www-form-urlencoded"},
		"text/plain":           {"Content-Type": "text/plain"},
		"same-site other page": {"Content-Type": "application/json", "Sec-Fetch-Site": "same-site"},
		"cross-site":           {"Content-Type": "application/json", "Sec-Fetch-Site": "cross-site"},
	} {
		if w := postAs(s, "alice", h, body); w.Code != 403 {
			t.Errorf("%s: status %d, want 403", name, w.Code)
		}
	}
	if n := len(mr.sent()); n != 0 {
		t.Errorf("%d refused sends reached routd", n)
	}
	for name, h := range map[string]map[string]string{
		"page fetch":     {"Content-Type": "application/json; charset=utf-8", "Sec-Fetch-Site": "same-origin"},
		"script, no hdr": {"Content-Type": "application/json"},
	} {
		if w := postAs(s, "alice", h, body); w.Code != 202 {
			t.Errorf("%s: status %d, want 202", name, w.Code)
		}
	}
}

func historyOf(t *testing.T, s *server, query string) (frames []frame, more bool) {
	t.Helper()
	req := httptest.NewRequest("GET", "/api/groups/atlas/messages?"+query, nil)
	req.SetPathValue("folder", "atlas")
	w := httptest.NewRecorder()
	s.handleAPIMessages(w, req)
	if w.Code != 200 {
		t.Fatalf("%s: status %d: %s", query, w.Code, w.Body.String())
	}
	var resp struct {
		Data    []frame `json:"data"`
		HasMore bool    `json:"has_more"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	return resp.Data, resp.HasMore
}

// The next page starts at the oldest MESSAGE shown, by position: messages that
// share its instant are not skipped, a notice older than the newest page comes
// with the older page that holds its messages, and it never moves the cursor.
func TestAPIMessagesPagingKeepsTiesAndFindsOldNotices(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "atlas", "Atlas")
	base := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	putRows(t, st, core.Message{ID: "old-final", ChatJID: "web:atlas", Topic: "t1", TurnID: "turn-old", BotMsg: true,
		Verb: "status", StatusPhase: "final", Content: "failed long ago", Timestamp: base.Add(-time.Minute)})
	for i := range 60 {
		putRows(t, st, core.Message{
			ID: fmt.Sprintf("m%02d", i), ChatJID: "web:atlas", Sender: "alice", Content: "hi",
			Timestamp: base, Topic: "t1",
		})
	}

	page, more := historyOf(t, s, "topic=t1")
	if !more || len(page) != 50 {
		t.Fatalf("newest page: %d frames, has_more %v; want 50 messages (the old notice is outside its window), true", len(page), more)
	}
	if page[0].Kind == "status" {
		t.Fatalf("a notice older than the page leads it: %+v", page[0])
	}
	older, more := historyOf(t, s, "topic=t1&before="+url.QueryEscape(page[0].CreatedAt)+"&before_id="+page[0].ID)
	if more || len(older) != 11 || older[0].ID != "old-final" {
		t.Fatalf("older page: %d frames, has_more %v; want the 10 tied messages and the old notice first, false", len(older), more)
	}
	seen := map[string]bool{}
	for _, f := range append(older, page...) {
		seen[f.ID] = true
	}
	if len(seen) != 61 {
		t.Errorf("pages hold %d distinct frames, want 60 messages and the notice", len(seen))
	}
}

func TestAPITopicsAndHistoryRefuseASlashInTheTopic(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "atlas", "Atlas")
	putRows(t, st,
		core.Message{ID: "s1", ChatJID: "web:atlas", Sender: "alice", Content: "slashed", Timestamp: time.Now().Add(-time.Minute), Topic: "a/b"},
		core.Message{ID: "s2", ChatJID: "web:atlas", Sender: "alice", Content: "plain", Timestamp: time.Now().Add(-time.Second), Topic: "ab"},
	)
	if got := apiTopicIDs(t, s, "alice"); len(got) != 1 || got[0] != "ab" {
		t.Errorf("topics = %v, want [ab]: a slashed topic has no stream path", got)
	}
	req := httptest.NewRequest("GET", "/api/groups/atlas/messages?topic=a/b", nil)
	req.SetPathValue("folder", "atlas")
	w := httptest.NewRecorder()
	s.handleAPIMessages(w, req)
	if w.Code != 400 {
		t.Errorf("history of a/b: %d, want 400", w.Code)
	}
}

// message_count is the number of messages in the conversation. It also counts
// the turn's progress row.
func TestTopics_CountSkipsProgressRows(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "main", "Main")
	tok := seedChatToken(t, st, "main")
	now := time.Now()
	putRows(t, st,
		core.Message{ID: "q", ChatJID: "web:main", Topic: "tt", Sender: "anon:aaaa", Content: "q", Timestamp: now.Add(-3 * time.Second)},
		core.Message{ID: "a", ChatJID: "web:main", Topic: "tt", BotMsg: true, TurnID: "q", Content: "a", Timestamp: now.Add(-time.Second)})
	row := core.Message{ID: "status", StatusSendKey: "status-1", ChatJID: "web:main", Topic: "tt", TurnID: "q", Verb: "status", BotMsg: true, Timestamp: now.Add(-2 * time.Second)}
	if err := feeds.QueueStatus(t.Context(), st, row, "⏳ Reading your message", "cleared"); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, httptest.NewRequest("GET", "/chat/"+tok+"/topics", nil))
	var list topicList
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || len(list.Data) != 1 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if list.Data[0].MessageCount != 2 {
		t.Fatalf("message_count = %d for a question and an answer, want 2", list.Data[0].MessageCount)
	}
}
