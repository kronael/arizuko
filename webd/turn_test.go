package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/turns"
)

// authorizeTurn is the data-isolation boundary between chat widgets: a turn is
// reachable only through the route-token whose JID owns it. (a) an unknown token
// 404s; (b) a turn owned by a DIFFERENT token's JID 404s even with a valid token
// — otherwise widget A could read widget B's turn frames.
func TestTurnSnapshot_CrossTokenIsolation(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "alpha", "Alpha")
	seedGroup(t, st, "bravo", "Bravo")
	tokA := seedChatToken(t, st, "alpha")
	tokB := seedChatToken(t, st, "bravo")

	// A turn that belongs to alpha's JID only.
	if err := messages.PutMessage(st, core.Message{
		ID: "turnA", ChatJID: "web:alpha", Content: "secret",
		Timestamp: time.Now(), Topic: "tt", TurnID: "turnA",
	}); err != nil {
		t.Fatalf("put turnA: %v", err)
	}

	srv := httptest.NewServer(s.handler())
	defer srv.Close()

	// (a) unknown route-token → 404.
	resp, err := http.Get(srv.URL + "/chat/nope-not-a-token/turnA")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown token status = %d, want 404", resp.StatusCode)
	}

	// (b) tokB is valid but turnA belongs to alpha's JID → 404 (containment).
	resp, err = http.Get(srv.URL + "/chat/" + tokB + "/turnA")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("cross-token turn status = %d, want 404 (isolation breach)", resp.StatusCode)
	}

	// Sanity: tokA (the owner) reaches its own turn.
	resp, err = http.Get(srv.URL + "/chat/" + tokA + "/turnA")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("owner token status = %d, want 200", resp.StatusCode)
	}
}

// A route token minted with a jid suffix has JID "web:main/widget" but
// target folder "main". The per-turn SSE stream must key its topic lookup
// and hub subscription on the chat JID verbatim ("web:main/widget" — what
// routd publishes round_done on), not the target folder. Deriving from the
// target folder 500s the topic lookup and, even past that, subscribes on
// a key round_done never reaches — the widget hangs forever.
func TestTurnSSE_JidSuffixToken(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "main", "Main")

	raw := routes.GenRouteToken()
	rt := routes.RouteToken{JID: "web:main/widget", OwnerFolder: "main", TargetFolder: "main"}
	if err := routes.InsertRouteToken(st, raw, rt); err != nil {
		t.Fatalf("InsertRouteToken: %v", err)
	}

	now := time.Now()
	if err := messages.PutMessage(st, core.Message{
		ID: "turnS", ChatJID: "web:main/widget", Content: "q",
		Timestamp: now, Topic: "tt", TurnID: "turnS",
	}); err != nil {
		t.Fatalf("put turnS: %v", err)
	}
	if err := messages.PutMessage(st, core.Message{
		ID: "turnS-bot1", ChatJID: "web:main/widget", Content: "hi",
		Timestamp: now.Add(time.Millisecond), Topic: "tt", TurnID: "turnS", BotMsg: true,
	}); err != nil {
		t.Fatalf("put turnS-bot1: %v", err)
	}

	srv := httptest.NewServer(s.handler())
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/chat/"+raw+"/turnS/sse", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d, want 200 (topic lookup must use the chat JID)", resp.StatusCode)
	}

	go func() {
		time.Sleep(50 * time.Millisecond)
		// routd publishes on the chat JID verbatim — the suffixed JID.
		s.hub.publish("web:main/widget", "tt", "round_done", `{"turn_id":"turnS","status":"ok"}`)
	}()

	r := bufio.NewReader(resp.Body)
	closed := false
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := r.ReadString('\n'); err != nil {
			closed = true
			break
		}
	}
	if !closed {
		t.Error("stream did not close on round_done published on the chat-JID key")
	}
}

// A round_done for a different turn sharing the same topic must NOT close
// this turn's per-turn SSE stream; only the matching turn_id closes it.
func TestTurnSSE_RoundDoneFilteredByTurnID(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "main", "Main")
	tok := seedChatToken(t, st, "main")

	// Two pending turns sharing topic "tt" on the same chat JID.
	now := time.Now()
	if err := messages.PutMessage(st, core.Message{
		ID: "turnA", ChatJID: "web:main", Content: "a",
		Timestamp: now, Topic: "tt", TurnID: "turnA",
	}); err != nil {
		t.Fatalf("put turnA: %v", err)
	}
	// One bot frame for turnA so the snapshot flushes headers immediately
	// (Do() returns once the response head is written).
	if err := messages.PutMessage(st, core.Message{
		ID: "turnA-bot1", ChatJID: "web:main", Content: "hi",
		Timestamp: now.Add(time.Millisecond), Topic: "tt", TurnID: "turnA", BotMsg: true,
	}); err != nil {
		t.Fatalf("put turnA-bot1: %v", err)
	}

	srv := httptest.NewServer(s.handler())
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/chat/"+tok+"/turnA/sse", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d", resp.StatusCode)
	}

	go func() {
		time.Sleep(50 * time.Millisecond)
		// Wrong turn's round_done — must be ignored by this stream.
		s.hub.publish("web:main", "tt", "round_done", `{"turn_id":"turnB","status":"ok"}`)
		time.Sleep(50 * time.Millisecond)
		// This turn's round_done — must close the stream.
		s.hub.publish("web:main", "tt", "round_done", `{"turn_id":"turnA","status":"ok"}`)
	}()

	r := bufio.NewReader(resp.Body)
	sawWrong := false
	closedOnRight := false
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		line, err := r.ReadString('\n')
		if err != nil {
			closedOnRight = true
			break
		}
		if strings.Contains(line, `"turn_id":"turnB"`) {
			sawWrong = true
		}
	}
	if sawWrong {
		t.Error("stream forwarded a round_done for a different turn (turnB)")
	}
	if !closedOnRight {
		t.Error("stream did not close on matching round_done (turnA)")
	}
}

type replayFailStore struct{ objstore.Store }

func (s replayFailStore) Query(ctx context.Context, q objstore.Query) ([]objstore.Item, error) {
	if strings.HasPrefix(q.Partition, "message/reply/") {
		return nil, errors.New("replay unavailable")
	}
	return s.Store.Query(ctx, q)
}

func TestTurnSSEReportsReplayFailure(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "main", "Main")
	token := seedChatToken(t, st, "main")
	if err := messages.PutMessage(st, core.Message{ID: "turn", ChatJID: "web:main", Content: "q", Timestamp: time.Now(), Topic: "tt", TurnID: "turn"}); err != nil {
		t.Fatal(err)
	}
	if _, err := turns.RecordTurnResult(st, "main", "turn", "", "success", "", turns.TurnUsage{}); err != nil {
		t.Fatal(err)
	}
	s.stRoutd = store.NewOver(replayFailStore{st.Obj()})
	req := httptest.NewRequest("GET", "/chat/"+token+"/turn/sse", nil)
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, req)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

// The stream of one turn carries the agent's reply while the turn runs. The
// send below holds the fields routd puts on the wire (chanreg.SendOptionsCtx),
// which has no turn_id, and the stream drops every frame whose turn_id is not
// its own.
func TestTurnSSE_CarriesTheLiveReply(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "main", "Main")
	tok := seedChatToken(t, st, "main")
	putRows(t, st, core.Message{ID: "turnL", ChatJID: "web:main", Sender: "anon:aaaa", Content: "q", Timestamp: time.Now(), Topic: "tt"})
	srv := httptest.NewServer(s.handler())
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/chat/"+tok+"/turnL/sse", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	go func() {
		time.Sleep(100 * time.Millisecond)
		sendFromRoutd(t, s, map[string]string{"chat_jid": "web:main", "content": "the answer", "reply_to": "turnL", "thread_id": "tt", "idempotency_key": "mcp-1"})
		w := httptest.NewRecorder()
		s.handleRoundDone(w, httptest.NewRequest("POST", "/v1/round_done",
			strings.NewReader(`{"chat_jid":"web:main","turn_id":"turnL","status":"success"}`)))
	}()

	stream, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(stream), "event: round_done") {
		t.Fatalf("the stream did not end on round_done:\n%s", stream)
	}
	if !strings.Contains(string(stream), "the answer") {
		t.Fatalf("the turn's stream ended without the reply:\n%s", stream)
	}
}
