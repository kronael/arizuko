package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"maps"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	routv1 "github.com/kronael/arizuko/routd/api/v1"
)

// --- numArg helper ---

func TestNumArg(t *testing.T) {
	cases := []struct {
		name string
		args map[string]any
		key  string
		want int
		ok   bool
	}{
		{"present float64", map[string]any{"n": float64(42)}, "n", 42, true},
		{"missing key", map[string]any{}, "n", 0, false},
		{"nil value", map[string]any{"n": nil}, "n", 0, false},
		{"wrong type string", map[string]any{"n": "42"}, "n", 0, false},
		{"zero value", map[string]any{"n": float64(0)}, "n", 0, true},
		{"negative", map[string]any{"n": float64(-5)}, "n", -5, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := numArg(c.args, c.key)
			if ok != c.ok {
				t.Errorf("ok = %v, want %v", ok, c.ok)
			}
			if got != c.want {
				t.Errorf("got = %d, want %d", got, c.want)
			}
		})
	}
}

// --- renderHeaders / scrubSecrets ---

func TestRenderHeaders(t *testing.T) {
	m := RenderSecrets(map[string]string{
		"X-Api-Key": "{secret:MY_KEY}",
		"X-Static":  "no-substitution",
	}, map[string]string{"MY_KEY": "secret123"})
	if m["X-Api-Key"] != "secret123" {
		t.Errorf("X-Api-Key = %q, want secret123", m["X-Api-Key"])
	}
	if m["X-Static"] != "no-substitution" {
		t.Errorf("X-Static = %q, want no-substitution", m["X-Static"])
	}
}

func TestExpandSecret_MultiplePlaceholders(t *testing.T) {
	got := RenderSecrets(map[string]string{"x": "prefix-{secret:K1}-middle-{secret:K2}-suffix"}, map[string]string{"K1": "aaa", "K2": "bbb"})
	if got["x"] != "prefix-aaa-middle-bbb-suffix" {
		t.Fatalf("got %q", got["x"])
	}
}

func TestScrubSecrets_ReplacesNonEmpty(t *testing.T) {
	s := scrubSecrets(`{"text":"the secret abc and more abc"}`,
		map[string]string{"TOK": "abc", "EMPTY": ""})
	if strings.Contains(s, "abc") {
		t.Errorf("raw secret still present: %q", s)
	}
	if !strings.Contains(s, "«redacted»") {
		t.Errorf("scrub marker missing: %q", s)
	}
	// Empty secret must NOT be replaced (would wipe the whole string).
	if strings.Contains(s, "«redacted»«redacted»") {
		t.Errorf("empty secret was scrubbed: %q", s)
	}
}

// --- decodePanePrompts ---

func TestDecodePanePrompts(t *testing.T) {
	valid := []any{
		map[string]any{"title": "Q1", "message": "What?"},
		map[string]any{"title": "Q2", "message": "How?"},
	}
	out, err := decodePanePrompts(valid)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("len = %d, want 2", len(out))
	}
	if out[0].Title != "Q1" || out[0].Message != "What?" {
		t.Errorf("first prompt = %+v", out[0])
	}
}

func TestDecodePanePrompts_Errors(t *testing.T) {
	cases := []struct {
		name string
		raw  any
	}{
		{"not array", "bad"},
		{"empty array", []any{}},
		{"too many", make([]any, 17)},
		{"non-object element", []any{"string-not-map"}},
		{"missing title", []any{map[string]any{"message": "m"}}},
		{"missing message", []any{map[string]any{"title": "t"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := decodePanePrompts(c.raw)
			if err == nil {
				t.Errorf("expected error for %q", c.name)
			}
		})
	}
}

// --- handleSubmitTurn direct coverage ---

func TestHandleSubmitTurn_MissingTurnID(t *testing.T) {
	dir := t.TempDir()
	sock := dir + "/gated.sock"
	routd := RoutdFns{
		SubmitTurn: func(folder string, t TurnResult) (TurnAck, error) { return TurnAck{OK: true}, nil },
	}
	stop, err := ServeMCP(sock, routd, StoreFns{}, "world", false, 0, "")
	if err != nil {
		t.Fatalf("ServeMCP: %v", err)
	}
	defer stop()

	c, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()

	req := `{"jsonrpc":"2.0","id":2,"method":"submit_turn","params":{"status":"success"}}` + "\n"
	c.Write([]byte(req))
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	resp, err := bufio.NewReader(c).ReadBytes('\n')
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var parsed struct {
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(resp, &parsed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if parsed.Error == nil {
		t.Fatal("expected error for missing turn_id, got nil")
	}
	if !strings.Contains(parsed.Error.Message, "turn_id") {
		t.Errorf("error message = %q, want mention of turn_id", parsed.Error.Message)
	}
}

func TestHandleSubmitTurn_NilSubmitTurn(t *testing.T) {
	dir := t.TempDir()
	sock := dir + "/gated.sock"
	// SubmitTurn is nil — should return a config error.
	stop, err := ServeMCP(sock, RoutdFns{}, StoreFns{}, "world", false, 0, "")
	if err != nil {
		t.Fatalf("ServeMCP: %v", err)
	}
	defer stop()

	c, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()

	req := `{"jsonrpc":"2.0","id":3,"method":"submit_turn","params":{"turn_id":"x","status":"success"}}` + "\n"
	c.Write([]byte(req))
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	resp, err := bufio.NewReader(c).ReadBytes('\n')
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var parsed struct {
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(resp, &parsed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if parsed.Error == nil {
		t.Fatal("expected error for nil SubmitTurn")
	}
	if !strings.Contains(parsed.Error.Message, "not configured") {
		t.Errorf("error = %q, want 'not configured'", parsed.Error.Message)
	}
}

func TestHandleSubmitTurn_ParseError(t *testing.T) {
	dir := t.TempDir()
	sock := dir + "/gated.sock"
	stop, err := ServeMCP(sock, RoutdFns{}, StoreFns{}, "world", false, 0, "")
	if err != nil {
		t.Fatalf("ServeMCP: %v", err)
	}
	defer stop()

	c, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()

	// Invalid JSON.
	c.Write([]byte("not-json\n"))
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	resp, err := bufio.NewReader(c).ReadBytes('\n')
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var parsed struct {
		Error *struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(resp, &parsed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if parsed.Error == nil {
		t.Fatal("expected parse error")
	}
	if parsed.Error.Code != -32700 {
		t.Errorf("error code = %d, want -32700 (parse error)", parsed.Error.Code)
	}
}

// --- inspect_messages access-denied for non-owner ---

func TestServeMCP_InspectMessages_AccessDenied(t *testing.T) {
	dir := t.TempDir()
	sock := dir + "/gated.sock"
	now := time.Now()

	called := 0
	db := StoreFns{
		MessagesBefore: func(jid string, before time.Time, limit int) ([]core.Message, error) {
			called++
			return []core.Message{{ID: "m1", Timestamp: now, Content: "secret"}}, nil
		},
		// tier-2 caller; the jid is NOT routed to their folder.
		JIDRoutedToFolder: func(jid, folder string) bool { return false },
	}
	stop, err := ServeMCP(sock, RoutdFns{}, db, "world/a/b", false, 0, "")
	if err != nil {
		t.Fatalf("ServeMCP: %v", err)
	}
	defer stop()

	_, errText := callTool(t, sock, "inspect_messages", map[string]any{
		"chat_jid": "telegram:foreign",
	})
	if !strings.Contains(errText, "access_denied") {
		t.Fatalf("expected access_denied, got %q", errText)
	}
	if called != 0 {
		t.Errorf("MessagesBefore should not be called on denial; called %d times", called)
	}
}

// --- fetch_history access-denied ---

func TestServeMCP_FetchHistory_AccessDenied(t *testing.T) {
	dir := t.TempDir()
	sock := dir + "/gated.sock"

	called := 0
	routd := RoutdFns{
		FetchPlatformHistory: func(jid string, before time.Time, limit int) (PlatformHistory, error) {
			called++
			return PlatformHistory{Source: "platform"}, nil
		},
	}
	db := StoreFns{
		JIDRoutedToFolder: func(jid, folder string) bool { return false },
	}
	stop, err := ServeMCP(sock, routd, db, "world/a/b", false, 0, "")
	if err != nil {
		t.Fatalf("ServeMCP: %v", err)
	}
	defer stop()

	_, errText := callTool(t, sock, "fetch_history", map[string]any{
		"chat_jid": "telegram:foreign",
	})
	if !strings.Contains(errText, "access_denied") {
		t.Fatalf("expected access_denied, got %q", errText)
	}
	if called != 0 {
		t.Errorf("FetchPlatformHistory should not be called on denial; called %d times", called)
	}
}

// --- fetch_history happy path ---

// Every history tool refuses a `before` that is no timestamp, a numeric message
// id included, and says what its rows do not cover.
func TestHistoryToolsStateTheirBoundsAndCoverage(t *testing.T) {
	sock := t.TempDir() + "/gated.sock"
	source := "platform"
	rows := []core.Message{{ID: "m1", ChatJID: "telegram:123", Content: "hi", Timestamp: time.Now()}}
	stop, err := ServeMCP(sock, RoutdFns{
		FetchPlatformHistory: func(string, time.Time, int) (PlatformHistory, error) {
			return PlatformHistory{Source: source, Messages: rows}, nil
		},
	}, StoreFns{
		MessagesBefore:   func(string, time.Time, int) ([]core.Message, error) { return rows, nil },
		MessagesByThread: func(string, string, time.Time, int) ([]core.Message, error) { return rows, nil },
		FindMessages: func(context.Context, routv1.FindRequest) (routv1.FindResponse, error) {
			return routv1.FindResponse{}, nil
		},
	}, "root", true, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	defer stop()

	args := func(extra map[string]any) map[string]any {
		all := map[string]any{"chat_jid": "telegram:123", "topic": "t1", "query": "x"}
		maps.Copy(all, extra)
		return all
	}
	for _, tool := range []string{"inspect_messages", "get_thread", "fetch_history", "find_messages"} {
		for _, before := range []any{"4242", float64(4242)} {
			if _, e := callTool(t, sock, tool, args(map[string]any{"before": before})); !strings.Contains(e, "RFC3339") {
				t.Errorf("%s before=%v answered %q, want a refusal that names RFC3339", tool, before, e)
			}
		}
	}
	if _, e := callTool(t, sock, "find_messages", args(map[string]any{"since": float64(4242)})); !strings.Contains(e, "since 4242 is not") {
		t.Errorf("a numeric since answered %q", e)
	}
	for _, c := range []struct{ tool, source, want string }{
		{"inspect_messages", "", "not proof"},
		{"get_thread", "", "not proof"},
		{"fetch_history", "cache", "not proof"},
		{"fetch_history", "platform-capped", "cap"},
		{"fetch_history", "platform", "every message the platform returned"},
	} {
		source = c.source
		got, e := callTool(t, sock, c.tool, args(map[string]any{"limit": 1}))
		coverage, _ := got["coverage"].(string)
		if e != "" || !strings.Contains(coverage, c.want) || !strings.Contains(coverage, "before=oldest") {
			t.Errorf("%s from %q: coverage=%q err=%q", c.tool, c.source, coverage, e)
		}
	}
}

func TestServeMCP_FetchHistory_HappyPath(t *testing.T) {
	dir := t.TempDir()
	sock := dir + "/gated.sock"
	now := time.Now()

	routd := RoutdFns{
		FetchPlatformHistory: func(jid string, before time.Time, limit int) (PlatformHistory, error) {
			return PlatformHistory{
				Source: "platform",
				Messages: []core.Message{
					{ID: "m1", ChatJID: jid, Content: "hi", Timestamp: now},
				},
			}, nil
		},
	}
	db := StoreFns{
		// tier-0 (root folder) bypasses JIDRoutedToFolder entirely.
	}
	stop, err := ServeMCP(sock, routd, db, "root", true, 0, "")
	if err != nil {
		t.Fatalf("ServeMCP: %v", err)
	}
	defer stop()

	payload, errText := callTool(t, sock, "fetch_history", map[string]any{
		"chat_jid": "telegram:123",
	})
	if errText != "" {
		t.Fatalf("fetch_history error: %s", errText)
	}
	if payload["source"] != "platform" {
		t.Errorf("source = %v, want platform", payload["source"])
	}
	if payload["count"].(float64) != 1 {
		t.Errorf("count = %v, want 1", payload["count"])
	}
}

// The next page starts before the oldest row, whichever order the platform used.
func TestFetchHistoryNamesTheOldestRow(t *testing.T) {
	at := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	rows := []core.Message{{ID: "new", Timestamp: at.Add(time.Hour)}, {ID: "old", Timestamp: at}, {ID: "mid", Timestamp: at.Add(time.Minute)}}
	sock := t.TempDir() + "/gated.sock"
	stop, err := ServeMCP(sock, RoutdFns{
		FetchPlatformHistory: func(string, time.Time, int) (PlatformHistory, error) { return PlatformHistory{Messages: rows}, nil },
	}, StoreFns{}, "root", true, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if text := callToolText(t, sock, "fetch_history", map[string]any{"chat_jid": "discord:1/2"}); !strings.Contains(text, `"oldest":"2026-12-29T10:00:00Z"`) {
		t.Errorf("fetch_history answered %s", text)
	}
}
