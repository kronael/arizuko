package ipc

import (
	"strings"
	"testing"

	"github.com/kronael/arizuko/core"
)

func TestSilentScheduledTurnRefusesChatDeliveryAllowsIssues(t *testing.T) {
	sock := t.TempDir() + "/silent.sock"
	var outbound []outboundRow
	var messages []core.Message
	db := captureStore(&outbound)
	db.SilentTurn = true
	db.Authorize = func(_, _ string, _ map[string]string) bool { return true }
	db.DefaultFolderForJID = func(string) string { return "world/a" }
	db.PutMessage = func(m core.Message) error { messages = append(messages, m); return nil }
	sent, notices := 0, 0
	routd := RoutdFns{
		SendMessage: func(string, string, string, string) (string, string, error) {
			sent++
			return "m1", "", nil
		},
		QueueIssueNotice: func(string) (int, error) { notices++; return 1, nil },
	}
	stop, err := ServeMCP(sock, routd, db, "world/a", false, 0, "folder:world/a")
	if err != nil {
		t.Fatal(err)
	}
	defer stop()

	const chat = "telegram:group/1"
	for tool, args := range map[string]map[string]any{
		"reply":      {"chatJid": chat, "text": "done"},
		"send":       {"chatJid": chat, "text": "done"},
		"send_file":  {"chatJid": chat, "filepath": "/home/node/a.md"},
		"send_voice": {"chatJid": chat, "text": "done"},
		"post":       {"chatJid": chat, "content": "done"},
	} {
		if _, errText := callTool(t, sock, tool, args); !strings.Contains(errText, "silent scheduled task") {
			t.Errorf("%s = %q, want refused", tool, errText)
		}
	}
	if sent != 0 || len(outbound) != 0 {
		t.Errorf("delivered %d, rows %+v, want none", sent, outbound)
	}
	if _, errText := callTool(t, sock, "send", map[string]any{"chatJid": "#issues", "text": "[a] b"}); errText != "" || notices != 1 {
		t.Errorf("send #issues: %q, %d notices", errText, notices)
	}
	if _, errText := callTool(t, sock, "send", map[string]any{"chatJid": "world/peer", "text": "hi"}); errText != "" || len(messages) != 1 {
		t.Errorf("group send: %q, messages %+v", errText, messages)
	}
}
