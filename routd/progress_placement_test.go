package routd

import (
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/routd/turn"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/turns"
)

// A turn that runs inside a platform thread posts its first status inside that
// thread. No agent-written opener exists: every bot row of the turn is a status
// row, and no message starts with the opener mark.
func TestProgress_FirstStatusJoinsTheTurnsTopicWithoutAnOpener(t *testing.T) {
	dl := &recChannel{canThread: true}
	db, srv := newProgressTurn(t, dl, "")
	if err := chats.SetChatIsGroup(db.Store, progressJID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := turns.OpenTurnContext(db.Store, "threaded", "demo", "th-7", progressJID, "u1", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := turns.SetTurnAddressed(db.Store, "threaded", true); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"adding the delta", "checking the digest"} {
		if err := srv.mcpSubmitStatus("threaded", text); err != nil {
			t.Fatal(err)
		}
	}
	if len(dl.sends) != 1 || dl.sends[0].threadID != "th-7" || dl.sends[0].threadRoot != "" {
		t.Fatalf("the status line left the turn's topic: %+v", dl.sends)
	}
	if strings.Contains(dl.sends[0].text, "🤖") {
		t.Fatalf("an opener was posted: %+v", dl.sends)
	}
	rows, err := messages.MessagesSince(db.Store, progressJID, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.BotMsg && row.Verb != turn.VerbStatus {
			t.Fatalf("a progress call stored a row that is not a status line: %+v", row)
		}
	}
}

// Without a topic, the line takes the reply's own placement: a chat with
// thread_replies roots both on the trigger message, so the line and the answer
// share one thread and the line never starts a thread of its own.
func TestProgress_LineAndReplyShareOneThreadRoot(t *testing.T) {
	dl := &recChannel{canThread: true}
	db, srv := newProgressTurn(t, dl, "")
	if err := chats.SetChatIsGroup(db.Store, progressJID, true); err != nil {
		t.Fatal(err)
	}
	if err := turns.SetTurnTriggerMsg(db.Store, "t1", "root-1"); err != nil {
		t.Fatal(err)
	}
	if err := srv.mcpSubmitStatus("t1", "working"); err != nil {
		t.Fatal(err)
	}
	srv.replyForTest(t, "t1", progressJID, "the answer")
	if len(dl.sends) != 2 || dl.sends[0].threadRoot != "root-1" || dl.sends[1].threadRoot != "root-1" {
		t.Fatalf("line and reply do not share the trigger's thread: %+v", dl.sends)
	}
}

// On a channel whose new thread needs a title, the untitled line cannot root
// the thread: it goes to the chat and stays there, while the titled reply
// still roots the thread on the trigger.
func TestProgress_LineNeverRootsAThreadThatNeedsATitle(t *testing.T) {
	dl := &recChannel{canThread: true, titledThreads: true}
	db, srv := newProgressTurn(t, dl, "")
	if err := chats.SetChatIsGroup(db.Store, progressJID, true); err != nil {
		t.Fatal(err)
	}
	if err := turns.SetTurnTriggerMsg(db.Store, "t1", "root-1"); err != nil {
		t.Fatal(err)
	}
	if err := srv.mcpSubmitStatus("t1", "working"); err != nil {
		t.Fatal(err)
	}
	srv.replyForTest(t, "t1", progressJID, "the answer")
	if err := srv.mcpSubmitStatus("t1", "still working"); err != nil {
		t.Fatal(err)
	}
	if len(dl.sends) != 2 || dl.sends[0].jid != progressJID || dl.sends[0].threadRoot != "" || dl.sends[0].threadID != "" ||
		dl.sends[1].threadRoot != "root-1" {
		t.Fatalf("the line rooted the thread or the reply left it: %+v", dl.sends)
	}
	if len(dl.edits) != 1 || dl.edits[0].jid != progressJID || dl.edits[0].threadID != "" {
		t.Fatalf("the later line left the chat: %+v", dl.edits)
	}
}
