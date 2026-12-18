package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store/messages"
)

func getAs(t *testing.T, s *server, sub, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	if sub != "" {
		for k, v := range signUserHeaders(map[string]string{"X-User-Sub": sub, "X-User-Name": "Alice<b>"}) {
			req.Header.Set(k, v)
		}
	}
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, req)
	return w
}

func TestChatPageRendersTheDashShell(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "atlas", "Atlas")
	seedACL(t, st, "alice", "interact", "atlas", "allow")
	w := getAs(t, s, "user:alice", "/me/")
	body := w.Body.String()
	if w.Code != 200 {
		t.Fatalf("status = %d: %s", w.Code, body)
	}
	for _, want := range []string{`data-mode="user"`, `<nav class="rail"`, `href="/me/" title="chat" aria-label="chat" aria-current="page"`, `/assets/chat.js`, `role="log"`, `<label for="msg"`} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(body, "Alice<b>") || strings.Contains(body, "data-refused") {
		t.Errorf("name unescaped or a refusal on an open page: %s", body)
	}
}

func TestChatPageSignedOutRedirectsToLogin(t *testing.T) {
	s, _, _ := newTestServer(t)
	w := getAs(t, s, "", "/me/")
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/auth/login" {
		t.Errorf("status %d to %q, want 303 to /auth/login", w.Code, w.Header().Get("Location"))
	}
}

func TestChatPageNamesARefusedAgent(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "atlas", "Atlas")
	seedGroup(t, st, "bistro", "Bistro")
	seedACL(t, st, "alice", "interact", "atlas", "allow")
	w := getAs(t, s, "user:alice", "/me/?folder=bistro")
	body := w.Body.String()
	if w.Code != http.StatusForbidden || !strings.Contains(body, "You do not have access to bistro.") ||
		!strings.Contains(body, `<a href="/me/">Back to your agents</a>`) || !strings.Contains(body, `<nav class="rail"`) {
		t.Errorf("refused page: %d %s", w.Code, body)
	}
	if strings.Contains(body, "Shared with everyone") {
		t.Error("the refused page shows the audience line")
	}
	if w := getAs(t, s, "user:alice", "/me/?folder=atlas"); w.Code != 200 {
		t.Errorf("allowed agent: status %d", w.Code)
	}
}

// The pages the chat replaced answer 404, and /me/chats serves the stream only.
func TestRemovedPagesAnswer404(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "atlas", "Atlas")
	seedACL(t, st, "alice", "interact", "atlas", "allow")
	for _, path := range []string{
		"/panel/atlas", "/", "/x/groups", "/x/groups/atlas/topics", "/me/chats/", "/me/chats/new",
		"/me/chats/atlas/t1", "/me/settings", "/me/folders/atlas", "/me/x/chats", "/static/style.css",
	} {
		if w := getAs(t, s, "user:alice", path); w.Code != http.StatusNotFound {
			t.Errorf("GET %s: status %d, want 404", path, w.Code)
		}
	}
}

func TestChatStreamRefusesADeniedFolder(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "a/open", "Open")
	seedGroup(t, st, "a/secret", "Secret")
	seedACL(t, st, "alice", "interact", "a/**", "allow")
	seedACL(t, st, "alice", "interact", "a/secret", "deny")
	if w := getAs(t, s, "user:alice", "/me/chats/a/secret/t1/sse"); w.Code != http.StatusForbidden {
		t.Errorf("denied folder: status %d, want 403", w.Code)
	}
	if w := getAs(t, s, "user:alice", "/me/?folder=a/secret"); w.Code != http.StatusForbidden {
		t.Errorf("denied folder page: status %d, want 403", w.Code)
	}
}

func TestAPIAnswersJSONWhenRefused(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "atlas", "Atlas")
	seedGroup(t, st, "bistro", "Bistro")
	seedACL(t, st, "alice", "interact", "atlas", "allow")
	for _, c := range []struct {
		sub, path string
		code      int
		err       string
	}{
		{"", "/api/groups", 401, "unauthorized"},
		{"", "/api/groups/atlas/messages", 401, "unauthorized"},
		{"user:alice", "/api/groups/bistro/messages", 403, "forbidden"},
		{"user:alice", "/api/groups/bistro/topics", 403, "forbidden"},
	} {
		w := getAs(t, s, c.sub, c.path)
		if w.Code != c.code || !strings.Contains(w.Header().Get("Content-Type"), "json") ||
			!strings.Contains(w.Body.String(), `"error":"`+c.err+`"`) || !strings.Contains(w.Body.String(), `"message"`) {
			t.Errorf("%s as %q: %d %s, want %d %s JSON", c.path, c.sub, w.Code, w.Body.String(), c.code, c.err)
		}
	}
}

func TestGuestChatPageIsPinnedWithoutTheRail(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "atlas", "Atlas")
	token := seedChatToken(t, st, "atlas")
	w := getAs(t, s, "", "/chat/"+token+"/")
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, `data-mode="guest"`) || !strings.Contains(body, `data-folder="atlas"`) ||
		strings.Contains(body, `<nav class="rail"`) || strings.Contains(body, `<ul id="agents" aria-labelledby`) {
		t.Errorf("guest page: %d %s", w.Code, body)
	}
}

// The page names its browser-storage key by a hash of the link, never by the link.
func TestGuestChatPageKeysItsStorageByAHashOfTheToken(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "atlas", "Atlas")
	token := seedChatToken(t, st, "atlas")
	other := seedChatToken(t, st, "atlas")
	body := getAs(t, s, "", "/chat/"+token+"/").Body.String()
	otherBody := getAs(t, s, "", "/chat/"+other+"/").Body.String()
	key := regexp.MustCompile(`data-store="([0-9a-f]+)"`)
	k1, k2 := key.FindStringSubmatch(body), key.FindStringSubmatch(otherBody)
	if k1 == nil || k2 == nil || k1[1] == k2[1] || len(k1[1]) < 32 || strings.Contains(body, `data-store="`+token) {
		t.Errorf("storage keys of two links: %v, %v; want distinct hashes of 32+ hex digits", k1, k2)
	}
}

func TestFramesCarryAnOpaqueSenderKey(t *testing.T) {
	a := frameOf(core.Message{ID: "1", Sender: "user:google:alice", Name: "Sam"})
	b := frameOf(core.Message{ID: "2", Sender: "google:alice", Name: "Sam"})
	c := frameOf(core.Message{ID: "3", Sender: "google:bob", Name: "Sam"})
	if a.By == "" || a.By != b.By || a.By == c.By || strings.Contains(a.By, "alice") {
		t.Errorf("by keys %q %q %q: want the same person equal, another person different, no sub in it", a.By, b.By, c.By)
	}
	if got := frameOf(core.Message{ID: "4", BotMsg: true, Sender: "atlas"}).By; got != "" {
		t.Errorf("an agent's frame carries by %q, want none", got)
	}
}

// The guest history pages back by position, like the signed-in one: the
// 100 newest, then the 100 before the oldest held, with no tie skipped.
func TestGuestHistoryPagesBackFromTheOldestHeld(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "atlas", "Atlas")
	token := seedChatToken(t, st, "atlas")
	base := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	for i := range 130 {
		putRows(t, st, core.Message{ID: fmt.Sprintf("g%03d", i), ChatJID: "web:atlas", Sender: "anon:1", Content: "hi", Timestamp: base, Topic: "gt"})
	}
	get := func(query string) []frame {
		w := getAs(t, s, "", "/chat/"+token+"/gt/messages"+query)
		var out []frame
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 {
			t.Fatalf("%s: %d %s", query, w.Code, w.Body.String())
		}
		return out
	}
	page := get("")
	if len(page) != 100 {
		t.Fatalf("newest page %d, want 100", len(page))
	}
	older := get("?before=" + url.QueryEscape(page[0].CreatedAt) + "&before_id=" + page[0].ID)
	if len(older) != 30 {
		t.Fatalf("older page %d, want the 30 tied messages left", len(older))
	}
}

func TestBadChatLinkRendersANotValidPage(t *testing.T) {
	s, _, _ := newTestServer(t)
	w := getAs(t, s, "", "/chat/not-a-token/")
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "This chat link is not valid") ||
		!strings.Contains(w.Header().Get("Content-Type"), "text/html") {
		t.Errorf("bad link: %d %s", w.Code, w.Body.String())
	}
}

func TestMeFolderTopic(t *testing.T) {
	for _, c := range []struct{ raw, folder, topic string }{
		{"main/t1/sse", "main", "t1"},
		{"org/eng/t2/sse", "org/eng", "t2"},
		{"bare", "", ""},
	} {
		req := httptest.NewRequest("GET", "/", nil)
		req.SetPathValue("folder", c.raw)
		if f, tp := meFolderTopic(req); f != c.folder || tp != c.topic {
			t.Errorf("meFolderTopic(%q) = (%q,%q), want (%q,%q)", c.raw, f, tp, c.folder, c.topic)
		}
	}
}

// The chat script reads history as {data, has_more} frames; a conversation
// the person wrote in lists with its first message as the title.
func TestChatScriptEndpointsServeWhatItReads(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "atlas", "Atlas")
	seedACL(t, st, "alice", "interact", "atlas", "allow")
	if err := messages.PutMessage(st, core.Message{ID: "m1", ChatJID: "web:atlas", Sender: "user:alice", Content: "first words", Timestamp: time.Now().Add(-time.Minute), Topic: "t1"}); err != nil {
		t.Fatal(err)
	}
	w := getAs(t, s, "user:alice", "/api/groups/atlas/topics")
	if !strings.Contains(w.Body.String(), `"preview":"first words"`) {
		t.Errorf("topics: %s", w.Body.String())
	}
}

func TestGuestPageMarksNoOneForAnAnonymousViewer(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "atlas", "Atlas")
	token := seedChatToken(t, st, "atlas")
	if body := getAs(t, s, "", "/chat/"+token+"/").Body.String(); strings.Contains(body, "data-me=") {
		t.Errorf("anonymous guest page carries a viewer key: %s", body)
	}
}

func TestSenderKeyIsKeyedByTheInstanceSecret(t *testing.T) {
	defer func(old []byte) { senderSecret = old }(senderSecret)
	senderSecret = []byte("instance-one")
	one := senderKey("bob")
	senderSecret = []byte("instance-two")
	two := senderKey("bob")
	plain := sha256.Sum256([]byte("bob"))
	if one == two || one == hex.EncodeToString(plain[:8]) {
		t.Errorf("sender key %q does not depend on the secret (other %q)", one, two)
	}
}

func TestEveryDoorRefusesTheSameTopics(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "atlas", "Atlas")
	token := seedChatToken(t, st, "atlas")
	srv := httptest.NewServer(s.handler())
	defer srv.Close()
	for _, topic := range []string{".", "..", "a\nb", "a\x01b", "a/b"} {
		body, _ := json.Marshal(map[string]string{"content": "hi", "topic": topic})
		req, _ := http.NewRequest("POST", srv.URL+"/chat/"+token, strings.NewReader(string(body)))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 400 {
			t.Errorf("guest post of topic %q: status %d, want 400", topic, resp.StatusCode)
		}
		if validTopic(topic) {
			t.Errorf("validTopic(%q) is true", topic)
		}
	}
	for _, topic := range []string{"t1", "visitor-abc", "pw-1234"} {
		if !validTopic(topic) {
			t.Errorf("validTopic(%q) is false", topic)
		}
	}
}
