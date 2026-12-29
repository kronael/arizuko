package routd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/turns"
)

func TestDelegationPreservesExplicitForeignTarget(t *testing.T) {
	dl := &recChannel{}
	db, srv := newProgressTurn(t, dl, "")
	if _, err := turns.OpenTurnContext(db.Store, "delegated", "demo", "42", progressJID, "u1", "slack:T/C/origin", nil); err != nil {
		t.Fatal(err)
	}
	if _, topic, err := srv.mcpDeliver("delegated", "demo", progressJID, "parent notice", "", "send-id", "", false); err != nil || topic != "" {
		t.Fatalf("explicit send topic=%q err=%v", topic, err)
	}
	if _, topic, err := srv.mcpDeliver("delegated", "demo", progressJID, "answer", "", "reply-id", "", true); err != nil || topic != "42" {
		t.Fatalf("delegated reply topic=%q err=%v", topic, err)
	}
	if dl.sends[0].jid != progressJID || dl.sends[0].threadID != "" || dl.sends[0].threadRoot != "" ||
		dl.sends[1].jid != "slack:T/C/origin" || dl.sends[1].threadID != "42" {
		t.Fatalf("delegated destinations: %+v", dl.sends)
	}
	const foreign = "slack:T/C/foreign"
	if _, _, err := srv.mcpDeliver("delegated", "demo", foreign, "explicit destination", "", "foreign-id", "", false); err != nil {
		t.Fatal(err)
	}
	if dl.sends[2].jid != foreign || dl.sends[2].threadID != "" || dl.sends[2].threadRoot != "" {
		t.Fatalf("explicit destination inherited delegation or thread: %+v", dl.sends[2])
	}
	fns := srv.buildRoutdFns(turnMCP{turnID: "delegated", folder: "demo"})
	if _, topic, err := fns.SendDocument(foreign, "/tmp/report.pdf", "report.pdf", "report", "", "42", "file-id", ""); err != nil || topic != "" {
		t.Fatalf("foreign file inherited the active topic: topic=%q err=%v", topic, err)
	}
	tts, _ := ttsStub(t)
	srv.SetTTS(TTSConfig(true, tts.URL, "voice", "model", time.Second, t.TempDir()))
	if _, topic, err := fns.SendVoice(foreign, "spoken result", "", "demo", "42", ""); err != nil || topic != "" {
		t.Fatalf("foreign voice inherited the active topic: topic=%q err=%v", topic, err)
	}
	if dl.docs[0].jid != foreign || dl.docs[0].threadID != "" || dl.docs[0].threadRoot != "" ||
		dl.voices[0].jid != foreign || dl.voices[0].threadID != "" || dl.voices[0].threadRoot != "" {
		t.Fatal("an explicit attachment destination inherited delegation or thread")
	}
	srv.SetDisabledGroups([]string{"demo"})
	if id, topic, err := fns.SendReply(progressJID, "muted", "", "muted-reply", ""); err != nil || id != "" || topic != "42" {
		t.Fatalf("muted reply id=%q topic=%q err=%v", id, topic, err)
	}
	if id, topic, err := fns.SendDocument(progressJID, "/tmp/report.pdf", "report.pdf", "", "", "", "muted-file", ""); err != nil || id != "" || topic != "42" {
		t.Fatalf("muted file id=%q topic=%q err=%v", id, topic, err)
	}
	if len(dl.sends) != 3 || len(dl.docs) != 1 {
		t.Fatal("muted delegated creation reached the channel")
	}
}

func TestCrossChatReplyUsesTargetMessageThread(t *testing.T) {
	dl := &recChannel{}
	db, srv := newProgressTurn(t, dl, "")
	const jid = "discord:guild/channel"
	if err := chats.SetChatIsGroup(db.Store, jid, true); err != nil {
		t.Fatal(err)
	}
	if _, err := turns.OpenTurnContext(db.Store, "escalated", "demo", "", "demo", "u1", "", nil); err != nil {
		t.Fatal(err)
	}
	for _, m := range []core.Message{
		{ID: "root", ChatJID: jid, Timestamp: time.Now()},
		{ID: "nested", ChatJID: jid, Topic: "thread-1", Timestamp: time.Now()},
	} {
		if err := db.PutMessage(m); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ replyTo, threadID, threadRoot string }{
		{"root", "", "root"},
		{"nested", "thread-1", ""},
		{"", "", ""},
	} {
		if _, _, err := srv.mcpDeliver("escalated", "demo", jid, "answer", tc.replyTo, "id-"+tc.replyTo, "", true); err != nil {
			t.Fatal(err)
		}
		got := dl.sends[len(dl.sends)-1]
		if got.threadID != tc.threadID || got.threadRoot != tc.threadRoot {
			t.Errorf("reply to %q: threadID=%q threadRoot=%q; want %q, %q", tc.replyTo, got.threadID, got.threadRoot, tc.threadID, tc.threadRoot)
		}
	}
}

// send_file, send_voice and post refuse a chat id without a platform before
// delivery and leave no row, while a delegated turn still names its own chat by
// folder.
func TestAttachmentAndPostRefuseAChatWithoutPlatform(t *testing.T) {
	const bare = "user/137865889"
	dl := &recChannel{}
	db, srv := newProgressTurn(t, dl, "")
	srv.groupsDir = t.TempDir()
	if err := os.MkdirAll(filepath.Join(srv.groupsDir, "demo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srv.groupsDir, "demo", "report.pdf"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	sock := serveAgentSocket(t, srv, "demo", "folder:demo", true, nil)
	file := core.ContainerHome + "/report.pdf"
	for tool, args := range map[string]map[string]any{
		"send_file":  {"chatJid": bare, "filepath": file},
		"send_voice": {"chatJid": bare, "text": "hello"},
		"post":       {"chatJid": bare, "content": "hello"},
	} {
		if _, failure := callToolText(t, sock, tool, args); !strings.Contains(failure, "chat id names no platform") {
			t.Errorf("%s: failure = %q", tool, failure)
		}
	}
	if rows, err := messages.MessagesSince(db.Store, bare, time.Time{}); err != nil || len(rows) != 0 {
		t.Errorf("a refused delivery left rows: %+v %v", rows, err)
	}
	if len(dl.docs)+len(dl.voices) != 0 {
		t.Errorf("a refused delivery reached the channel")
	}

	if _, err := turns.OpenTurnContext(db.Store, "delegated", "demo", "", "demo", "u1", progressJID, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := srv.mcpAppendDoc("delegated", "demo", "demo", "/tmp/report.pdf", "report.pdf", "", "", "", "f1", ""); err != nil {
		t.Fatalf("a delegated file named by folder: %v", err)
	}
	if len(dl.docs) != 1 || dl.docs[0].jid != progressJID {
		t.Fatalf("delegated file went to %+v", dl.docs)
	}
}
