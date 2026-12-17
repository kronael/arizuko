package main

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store/feeds"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/turns"
)

func TestProgress_FirstSendUsesStoredIdentity(t *testing.T) {
	s, _, st := newTestServer(t)
	row := core.Message{ID: "status-id", ChatJID: "web:main", Topic: "topic", TurnID: "turn", BotMsg: true, Verb: "status", Content: "working", Timestamp: time.Now()}
	if err := feeds.PutOutbound(context.Background(), st, row, core.MessageStatusPending); err != nil {
		t.Fatal(err)
	}
	ch, unsub := s.hub.subscribe(row.ChatJID, row.Topic)
	defer unsub()
	w := httptest.NewRecorder()
	s.handleSend(w, httptest.NewRequest("POST", "/send", strings.NewReader(`{"chat_jid":"web:main","content":"working","idempotency_key":"status-id"}`)))
	if !strings.Contains(w.Body.String(), `"id":"status-id"`) {
		t.Fatalf("response %s", w.Body.String())
	}
	select {
	case msg := <-ch:
		if !strings.Contains(msg, `"kind":"status"`) || !strings.Contains(msg, `"turn_id":"turn"`) || !strings.Contains(msg, `"id":"status-id"`) {
			t.Fatalf("frame %s", msg)
		}
	case <-time.After(time.Second):
		t.Fatal("missing status frame")
	}
	foreign, cancel := s.hub.subscribe("web:other", "")
	defer cancel()
	w = httptest.NewRecorder()
	s.handleSend(w, httptest.NewRequest("POST", "/send", strings.NewReader(`{"chat_jid":"web:other","content":"ordinary","idempotency_key":"status-id"}`)))
	select {
	case msg := <-foreign:
		if strings.Contains(msg, `"kind":"status"`) || strings.Contains(msg, `"turn_id":"turn"`) {
			t.Fatalf("foreign identity leaked: %s", msg)
		}
	case <-time.After(time.Second):
		t.Fatal("missing ordinary frame")
	}
}

func TestProgress_TurnSnapshotKeepsNormalCursor(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "main", "Main")
	token := seedChatToken(t, st, "main")
	base := time.Now().Add(-time.Minute)
	rows := []core.Message{
		{ID: "turn", ChatJID: "web:main", Topic: "tt", Content: "question", Timestamp: base},
		{ID: "progress", ChatJID: "web:main", Topic: "tt", TurnID: "turn", BotMsg: true, Verb: "status", Content: "working", Timestamp: base.Add(time.Second)},
		{ID: "cursor", ChatJID: "web:main", Topic: "tt", TurnID: "turn", BotMsg: true, Content: "cursor", Timestamp: base.Add(2 * time.Second)},
		{ID: "answer", ChatJID: "web:main", Topic: "tt", TurnID: "turn", BotMsg: true, Content: "answer", Timestamp: base.Add(3 * time.Second)},
	}
	for _, row := range rows {
		if err := messages.PutMessage(st, row); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := turns.OpenTurnContext(st, "turn", "main", "tt", "web:main", "u", "", nil); err != nil {
		t.Fatal(err)
	}
	progress, ok := messages.MessageByID(st, "web:main", "progress")
	if !ok {
		t.Fatal("missing progress")
	}
	if err := feeds.QueueStatus(t.Context(), st, progress, "edited", progress.StatusPhase); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/?after=cursor", nil)
	req.SetPathValue("token", token)
	req.SetPathValue("id", "turn")
	w := httptest.NewRecorder()
	s.handleTurnSnapshot(w, req)
	var response struct {
		Frames []frame `json:"frames"`
		Last   string  `json:"last_frame_id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || response.Last != "answer" || len(response.Frames) != 2 || response.Frames[0].Kind != "status" || response.Frames[0].Content != "edited" {
		t.Fatalf("snapshot: %s %v", w.Body.String(), err)
	}
	req.URL.RawQuery = "after=answer"
	w = httptest.NewRecorder()
	s.handleTurnSnapshot(w, req)
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || response.Last != "" || len(response.Frames) != 1 || response.Frames[0].Content != "edited" {
		t.Fatalf("status only: %s %v", w.Body.String(), err)
	}
	req.URL.RawQuery = "after=cursor"
	if err := turns.SetTurnState(st, "turn", "done"); err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	s.handleTurnSnapshot(w, req)
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || len(response.Frames) != 1 || response.Frames[0].ID != "answer" {
		t.Fatalf("ended snapshot: %s %v", w.Body.String(), err)
	}
}

func TestProgress_BufferedDeletePrecedesSnapshot(t *testing.T) {
	ch := make(chan string, 2)
	ch <- "event: delete\ndata: {\"id\":\"a\",\"turn_id\":\"t\"}\n\n"
	ch <- "event: round_done\ndata: {\"turn_id\":\"u\"}\n\n"
	queued, active := bufferedProgress(ch, []frame{{ID: "a", TurnID: "t"}, {ID: "b", TurnID: "u"}})
	if len(queued) != 2 || len(active) != 1 || active[0].ID != "b" {
		t.Fatalf("queued %v active %v", queued, active)
	}
	if !strings.Contains(progressEvent(active), `"id":"b"`) {
		t.Fatal("retained snapshot missing")
	}
}

func TestProgress_TurnSSEReplaysStatusWithoutCursor(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "main", "Main")
	token := seedChatToken(t, st, "main")
	base := time.Now().Add(-time.Minute)
	for _, row := range []core.Message{
		{ID: "turn", ChatJID: "web:main", Topic: "tt", Content: "question", Timestamp: base},
		{ID: "progress", ChatJID: "web:main", Topic: "tt", TurnID: "turn", BotMsg: true, Verb: "status", Content: "working", Timestamp: base.Add(time.Second)},
	} {
		if err := messages.PutMessage(st, row); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := turns.OpenTurnContext(st, "turn", "main", "tt", "web:main", "u", "", nil); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(s.handler())
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", server.URL+"/chat/"+token+"/turn/sse", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	reader := bufio.NewReader(resp.Body)
	var data strings.Builder
	for !strings.Contains(data.String(), "event: progress") {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		data.WriteString(line)
	}
	if !strings.Contains(data.String(), "event: status\n") || strings.Contains(data.String(), "id: progress") {
		t.Fatalf("replay: %s", data.String())
	}
	w := httptest.NewRecorder()
	if !s.writeTurnEvent(w, nil, "web:main", "turn", "event: delete\ndata: {\"turn_id\":\"other\",\"id\":\"progress\"}\n\n") || w.Body.Len() != 0 {
		t.Fatalf("foreign delete: %s", w.Body.String())
	}
}

func TestProgress_RecheckUsesLatestAndDropsEndedEvents(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "main", "Main")
	if _, err := turns.OpenTurnContext(st, "turn", "main", "tt", "web:main", "u", "", nil); err != nil {
		t.Fatal(err)
	}
	row := core.Message{ID: "progress", ChatJID: "web:main", Topic: "tt", TurnID: "turn", BotMsg: true, Verb: "status", Content: "latest", Timestamp: time.Now()}
	if err := messages.PutMessage(st, row); err != nil {
		t.Fatal(err)
	}
	frames, err := s.currentProgress("web:main", "tt", "", []frame{{ID: "progress", TurnID: "turn", Content: "old"}})
	if err != nil || len(frames) != 1 || frames[0].Content != "latest" {
		t.Fatalf("recheck: %+v %v", frames, err)
	}
	msg := "event: message\ndata: {\"id\":\"progress\",\"turn_id\":\"turn\",\"kind\":\"status\",\"content\":\"edit\"}\n\n"
	if !s.activeProgressEvent("web:main", "tt", msg) {
		t.Fatal("active edit dropped")
	}
	if err := turns.SetTurnState(st, "turn", "done"); err != nil {
		t.Fatal(err)
	}
	if s.activeProgressEvent("web:main", "tt", msg) {
		t.Fatal("ended edit restored status")
	}
}

func TestProgress_TopicHistoryAndReconnect(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "main", "Main")
	token := seedChatToken(t, st, "main")
	base := time.Now().Add(-time.Minute)
	for _, row := range []core.Message{
		{ID: "progress", ChatJID: "web:main", Topic: "tt", TurnID: "turn", BotMsg: true, Verb: "status", Content: "working", Timestamp: base},
		{ID: "cursor", ChatJID: "web:main", Topic: "tt", Content: "later", Timestamp: base.Add(time.Second)},
	} {
		if err := messages.PutMessage(st, row); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := turns.OpenTurnContext(st, "turn", "main", "tt", "web:main", "u", "", nil); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(s.handler())
	defer server.Close()
	resp, err := http.Get(server.URL + "/chat/" + token + "/tt/messages")
	if err != nil {
		t.Fatal(err)
	}
	var history []struct {
		ID     string `json:"id"`
		Kind   string `json:"kind"`
		TurnID string `json:"turn_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&history); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(history) != 2 || history[0].ID != "progress" || history[0].Kind != "status" || history[0].TurnID != "turn" {
		t.Fatalf("history: %+v", history)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", server.URL+"/chat/stream?token="+token+"&topic=tt", nil)
	req.Header.Set("Last-Event-ID", "cursor")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	reader := bufio.NewReader(resp.Body)
	var data strings.Builder
	for !strings.Contains(data.String(), `"frames":`) {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		data.WriteString(line)
	}
	if !strings.Contains(data.String(), `"id":"progress"`) {
		t.Fatalf("reconnect: %s", data.String())
	}
}

func TestTurnStatusFinalSurvivesCompletion(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "main", "Main")
	token := seedChatToken(t, st, "main")
	if _, err := turns.OpenTurnContext(st, "turn", "main", "tt", "web:main", "u", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := messages.PutMessage(st, core.Message{ID: "turn", ChatJID: "web:main", Topic: "tt", Content: "question", Timestamp: time.Now().Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	row := core.Message{ID: "status", ChatJID: "web:main", Topic: "tt", TurnID: "turn", Verb: "status", BotMsg: true, Timestamp: time.Now()}
	if err := feeds.QueueStatus(t.Context(), st, row, "Server storage is full. Stopped after 3 retries.", "final"); err != nil {
		t.Fatal(err)
	}
	if err := turns.SetTurnState(st, "turn", "done"); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.SetPathValue("token", token)
	req.SetPathValue("id", "turn")
	w := httptest.NewRecorder()
	s.handleTurnSnapshot(w, req)
	if !strings.Contains(w.Body.String(), "Stopped after 3 retries") {
		t.Fatalf("final missing on reconnect: %s", w.Body.String())
	}
	ch := make(chan string, 1)
	ch <- "event: round_done\ndata: {\"turn_id\":\"turn\"}\n\n"
	rows, err := messages.ActiveProgress(st, "web:main", "tt", "turn")
	if err != nil {
		t.Fatal(err)
	}
	_, frames := bufferedProgress(ch, messageFrames(rows))
	if len(frames) != 1 {
		t.Fatalf("buffered completion removed final: %+v", frames)
	}
	row, _ = messages.MessageByID(st, row.ChatJID, row.ID)
	if err := feeds.QueueStatus(t.Context(), st, row, "completed", "cleared"); err != nil {
		t.Fatal(err)
	}
	rows, err = messages.ActiveProgress(st, "web:main", "tt", "turn")
	if err != nil || len(rows) != 0 {
		t.Fatalf("pending delete still visible: %+v %v", rows, err)
	}
}

func TestTurnStatusLiveBrowserRetainsFinal(t *testing.T) {
	text := chatWidgetHTML
	start := strings.Index(text, "function connect(topic){")
	end := strings.Index(text[start:], "\nasync function send")
	if start < 0 || end < 0 {
		t.Fatal("missing live browser handler")
	}
	script := `var reconnectTimer,es,cur={topic:'tt'},token='token',folder='main';
 var handlers={},removed=0;globalThis.EventSource=class{addEventListener(name,fn){handlers[name]=fn}close(){}};
 var node={dataset:{turn:'turn'},remove(){removed++}};
 globalThis.document={querySelectorAll(){return[node]},getElementById(){return node}};
 ` + text[start:start+end] + `
 connect('tt');if(handlers.round_done)handlers.round_done({data:JSON.stringify({turn_id:'turn'})});
 if(removed)throw Error('completion deleted retained final');
 handlers.delete({data:JSON.stringify({id:'status',turn_id:'turn'})});
 if(removed!==1)throw Error('explicit delete did not remove status');`
	out, err := exec.Command("bun", "-e", script).CombinedOutput()
	if err != nil {
		t.Fatalf("live browser status: %v\n%s", err, out)
	}
}

func TestTurnStatusWebResendIdentity(t *testing.T) {
	s, _, st := newTestServer(t)
	row := core.Message{ID: "status", StatusSendKey: "status-3", ChatJID: "web:main", TurnID: "turn", Verb: "status", BotMsg: true, Timestamp: time.Now()}
	if err := feeds.QueueStatus(t.Context(), st, row, "Agent stopped unexpectedly.", "final"); err != nil {
		t.Fatal(err)
	}
	ch, unsub := s.hub.subscribe(row.ChatJID, "")
	defer unsub()
	w := httptest.NewRecorder()
	s.handleSend(w, httptest.NewRequest("POST", "/send", strings.NewReader(`{"chat_jid":"web:main","content":"Agent stopped unexpectedly.","idempotency_key":"status-3"}`)))
	select {
	case frame := <-ch:
		if !strings.Contains(frame, `"kind":"status"`) || !strings.Contains(frame, `"id":"status"`) || !strings.Contains(frame, `"turn_id":"turn"`) {
			t.Fatalf("resend lost status identity: %s", frame)
		}
	default:
		t.Fatalf("missing resend frame: %s", w.Body.String())
	}
}

func TestFramesCarryRolePhaseAndMarkdown(t *testing.T) {
	now := time.Now()
	user := frameOf(core.Message{ID: "u", Name: "Alice", Content: "# hi", Timestamp: now})
	if user.Role != "user" || user.Sender != "Alice" || user.HTML != "" || user.Kind != "message" {
		t.Errorf("user frame %+v", user)
	}
	bot := frameOf(core.Message{ID: "b", BotMsg: true, Content: "# hi", Timestamp: now})
	if bot.Role != "assistant" || !strings.Contains(bot.HTML, "<h1>hi</h1>") {
		t.Errorf("assistant frame %+v", bot)
	}
	final := frameOf(core.Message{ID: "s", BotMsg: true, Verb: "status", StatusPhase: "final", Content: "timed out", Timestamp: now})
	if final.Kind != "status" || final.Phase != "final" {
		t.Errorf("final frame %+v", final)
	}
}

func TestFinalStatusReachesHistoryAndStream(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "atlas", "Atlas")
	if _, err := turns.OpenTurnContext(st, "turn", "atlas", "tt", "web:atlas", "u", "", nil); err != nil {
		t.Fatal(err)
	}
	putRows(t, st, core.Message{ID: "turn", ChatJID: "web:atlas", Topic: "tt", Sender: "alice", Content: "q", Timestamp: time.Now().Add(-time.Minute)})
	row := core.Message{ID: "status", StatusSendKey: "status-1", ChatJID: "web:atlas", Topic: "tt", TurnID: "turn", Verb: "status", BotMsg: true, Timestamp: time.Now()}
	if err := feeds.QueueStatus(t.Context(), st, row, "Timed out.", "final"); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest("GET", "/api/groups/atlas/messages?topic=tt", nil)
	req.SetPathValue("folder", "atlas")
	w := httptest.NewRecorder()
	s.handleAPIMessages(w, req)
	if !strings.Contains(w.Body.String(), `"kind":"status","phase":"final"`) {
		t.Errorf("history lacks the final status frame: %s", w.Body.String())
	}

	ch, unsub := s.hub.subscribe("web:atlas", "tt")
	defer unsub()
	s.handleSend(httptest.NewRecorder(), httptest.NewRequest("POST", "/send",
		strings.NewReader(`{"chat_jid":"web:atlas","content":"Timed out.","idempotency_key":"status-1"}`)))
	select {
	case msg := <-ch:
		if !strings.Contains(msg, `"kind":"status","phase":"final"`) || !strings.Contains(msg, `"role":"assistant"`) {
			t.Errorf("stream frame %s", msg)
		}
	case <-time.After(time.Second):
		t.Fatal("no status frame on the stream")
	}
}

func TestMeSSEReplaysActiveProgressAtConnect(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "atlas", "Atlas")
	putRows(t, st, core.Message{ID: "progress", ChatJID: "web:atlas", Topic: "tt", TurnID: "turn", BotMsg: true, Verb: "status", Content: "working", Timestamp: time.Now()})
	if _, err := turns.OpenTurnContext(st, "turn", "atlas", "tt", "web:atlas", "u", "", nil); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /me/chats/{folder...}", s.handleMeSSE)
	server := httptest.NewServer(mux)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	seedACL(t, st, "alice", "interact", "atlas", "allow")
	req, _ := http.NewRequestWithContext(ctx, "GET", server.URL+"/me/chats/atlas/tt/sse", nil)
	for k, v := range signUserHeaders(map[string]string{"X-User-Sub": "user:alice"}) {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	reader := bufio.NewReader(resp.Body)
	var data strings.Builder
	for !strings.Contains(data.String(), `"frames":`) {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("no progress event: %v\n%s", err, data.String())
		}
		data.WriteString(line)
	}
	if !strings.Contains(data.String(), "event: progress") || !strings.Contains(data.String(), `"id":"progress"`) {
		t.Errorf("connect replay: %s", data.String())
	}
}
