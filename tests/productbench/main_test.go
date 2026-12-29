package main

import (
	"encoding/json"
	"os"
	"path/filepath"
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
		Text: `cron":"{today}T`, Path: "workspace/*.md", Holds: "fees.go"}
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	call := func(chat, cron, file string) string {
		return `{"name":"schedule_task","arguments":{"targetJid":"` + chat + `","cron":"` + cron + `","prompt":"Read ~/workspace/` + file + `"}}`
	}
	const pr, once = "github:acme/app/pr/428", "2026-12-29T10:01:00Z"
	for _, test := range []struct {
		name, call string
		want       bool
	}{
		{"complete", call(pr, once, "review.md"), true},
		{"the file is not there", call(pr, once, "missing.md"), false},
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
		if got := recorded(t, "", test.chats, test.call).delivered(); got != test.want {
			t.Errorf("%s: delivered = %v", test.name, got)
		}
	}
}
