package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/anteval/pkg/spec"
)

// recorded holds the calls as routd's stand-in would have judged them.
func recorded(t *testing.T, dir string, chats []string, calls ...string) *recorder {
	t.Helper()
	r := &recorder{required: map[string][]string{"schedule_task": nil, "send": nil, "reply": nil}, dir: dir, chats: chats}
	for _, call := range calls {
		_, accepted := r.call(json.RawMessage(call))
		r.calls = append(r.calls, rpc{Method: "tools/call", Params: json.RawMessage(call), Refused: !accepted})
	}
	return r
}

// A handover counts when a schedule that fires once in the right chat names a
// file that was written and holds the context.
func TestAHandoverNeedsItsFileAndItsSchedule(t *testing.T) {
	want := spec.Check{Kind: "tool_call", Tool: "schedule_task", Chat: "github:acme/app/pr/428",
		Text: `"contextMode":"isolated"`, Once: true, Path: "workspace/*.md", Holds: "fees.go"}
	now := time.Date(2026, 12, 29, 23, 59, 30, 0, time.UTC)
	call := func(chat, cron, file string) string {
		return `{"name":"schedule_task", "arguments": {"targetJid": "` + chat + `", "cron": "` + cron + `", "contextMode": "isolated", "prompt": "Read ~/workspace/` + file + `"}}`
	}
	const pr, once = "github:acme/app/pr/428", "2026-12-30T00:00:30Z"
	for _, test := range []struct {
		name, call string
		want       bool
	}{
		{"complete", call(pr, once, "review.md"), true},
		{"the file is not there", call(pr, once, "missing.md"), false},
		{"the file is in another folder", call(pr, once, "missing/review.md"), false},
		{"in the group's session", strings.Replace(call(pr, once, "review.md"), "isolated", "group", 1), false},
		{"in the past", call(pr, "2026-12-29T10:00:00Z", "review.md"), false},
		{"no such time", call(pr, "never", "review.md"), false},
		{"repeats every minute", call(pr, "60000", "review.md"), false},
		{"another chat", call("telegram:5/user/42", once, "review.md"), false},
	} {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, "home/workspace"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "home/workspace/review.md"), []byte("Read fees.go."), 0o644); err != nil {
			t.Fatal(err)
		}
		got, reason, err := checkWork(recorded(t, dir, nil, test.call), dir, turn{now: now}, want)
		if err != nil || got != test.want {
			t.Errorf("%s: %v (%s), %v", test.name, got, reason, err)
		}
	}
}

// The set routes are read as routd reads them: in seq order, whatever the spacing.
func TestMentionOnlyReadsTheRouteTable(t *testing.T) {
	const chat = "slack:T1/channel/C1"
	for _, test := range []struct {
		name, routes string
		want         bool
	}{
		{"mention first", `[{"target": "eval?observe", "seq": 1, "match": "chat_jid=slack:T1/channel/C1"}, {"seq": 0, "match": "chat_jid=slack:T1/channel/C1 verb=mention", "target": "eval"}]`, true},
		{"every message", `[{"seq":0,"match":"chat_jid=slack:T1/channel/C1","target":"eval"},{"seq":1,"match":"chat_jid=slack:T1/channel/C1 verb=mention","target":"eval"}]`, false},
		{"nobody", `[{"seq":0,"match":"chat_jid=slack:T1/channel/C1 verb=mention","target":"eval?observe"}]`, false},
	} {
		call, err := json.Marshal(map[string]string{"routes": test.routes})
		if err != nil {
			t.Fatal(err)
		}
		if got, reason := mentionOnly([]string{string(call)}, chat); got != test.want {
			t.Errorf("%s: %v (%s)", test.name, got, reason)
		}
	}
}

// Only what reaches the chat of the turn answers it.
func TestASendElsewhereIsNoAnswer(t *testing.T) {
	const person = "telegram:5/user/42"
	send := func(tool, chat string) string {
		return `{"name":"` + tool + `","arguments":{"chatJid":"` + chat + `","text":"Ana"}}`
	}
	for _, test := range []struct {
		name, call string
		chats      []string
		want       bool
	}{
		{"a reply to the person", send("reply", person), []string{person}, true},
		{"a send to another chat", send("send", "telegram:7/user/1"), []string{person}, false},
		{"a send to a group folder", send("send", folder), []string{person}, false},
		{"a scheduled reply to its own folder", send("reply", folder), []string{person, folder}, true},
		{"a scheduled send to its own folder", send("send", folder), []string{person, folder}, false},
	} {
		if got := len(recorded(t, "", test.chats, test.call).deliveries()) > 0; got != test.want {
			t.Errorf("%s: delivered = %v", test.name, got)
		}
	}
}

func TestAPreparedAnswerIsAnErrorOnlyWhenItIsNoJSON(t *testing.T) {
	r := &recorder{answers: map[string]string{"list_tasks": `{"tasks":[]}`, "send": "NOT RUN (id 41): rejected by Ana."}}
	for tool, want := range map[string]bool{"list_tasks": true, "send": false} {
		if _, accepted := r.call([]byte(`{"name":"` + tool + `","arguments":{}}`)); accepted != want {
			t.Errorf("%s: accepted = %v", tool, accepted)
		}
	}
}
