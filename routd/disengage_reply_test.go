package routd

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/turns"
)

func TestDisengageSurvivesTrailingReply(t *testing.T) {
	for _, topic := range []string{"", "thread-1"} {
		for _, path := range []string{"tool", "new-thread"} {
			t.Run(topic+"/"+path, func(t *testing.T) {
				db := memDB(t)
				const jid = "slack:T/C"
				const folder = "eng"
				if err := groups.PutGroupRow(db.Store, core.Group{Folder: folder}); err != nil {
					t.Fatal(err)
				}
				srv := NewServer(db, nil, &recChannel{}, nil, time.Hour, "")
				if _, err := turns.OpenTurnContext(db.Store, "old", folder, topic, jid, "user", "", nil); err != nil {
					t.Fatal(err)
				}
				fns := srv.buildStoreFns(turnMCP{folder: folder, topic: topic, chatJID: jid, turnID: "old", trigger: "user"})
				if err := fns.SetEngagement(jid, topic, folder, time.Time{}); err != nil {
					t.Fatal(err)
				}
				destTopic := topic
				if path == "new-thread" && topic == "" {
					destTopic = "new-thread"
				}
				if err := fns.SetLastReply(jid, destTopic, "answer", folder); err != nil {
					t.Fatal(err)
				}
				if err := fns.BumpEngagement(jid, destTopic, folder, time.Now().Add(time.Hour)); err != nil {
					t.Fatal(err)
				}
				if _, live := db.Engaged(jid, topic); live {
					t.Fatal("trailing answer reopened disengaged conversation")
				}
				if _, live := db.Engaged(jid, destTopic); live {
					t.Fatal("trailing answer opened a new thread after disengage")
				}
				if _, err := turns.OpenTurnContext(db.Store, "fresh", folder, topic, jid, "user", "", nil); err != nil {
					t.Fatal(err)
				}
				srv.replyForTest(t, "fresh", jid, "fresh mention answer")
				if owner, live := db.Engaged(jid, topic); !live || owner != folder {
					t.Fatalf("fresh turn engagement = %q,%v", owner, live)
				}
			})
		}
	}
}

func TestMemberCanDisengageOwnConversation(t *testing.T) {
	db := memDB(t)
	const folder = "eng"
	const jid = "slack:T/C"
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: folder}); err != nil {
		t.Fatal(err)
	}
	doSetRoutes(t, db, []core.Route{{Match: "chat_jid=" + jid, Target: folder}})
	if _, err := turns.OpenTurnContext(db.Store, "turn", folder, "", jid, "user", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := db.SetEngagement(jid, "", folder, time.Hour); err != nil {
		t.Fatal(err)
	}
	const foreign = "slack:T/OTHER"
	if err := db.SetEngagement(foreign, "", "other", time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := turns.SetTurnTriggerMsg(db.Store, "turn", "thread-root"); err != nil {
		t.Fatal(err)
	}
	if err := chats.SetChatIsGroup(db.Store, jid, true); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(db, nil, &recChannel{pid: "answer"}, nil, time.Hour, "")
	ipcDir := filepath.Join(t.TempDir(), "ipc")
	stop, err := srv.ServeTurnMCP(turnMCP{folder: folder, chatJID: jid, turnID: "turn", trigger: "user"}, ipcDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	sock := groupfolder.IpcSocket(ipcDir)
	names := listToolNames(t, sock)
	if !names["disengage"] {
		t.Fatal("role:member cannot see disengage")
	}
	if names["engage"] {
		t.Fatal("role:member gained unsolicited engage access")
	}
	if _, errText := callToolOverSock(t, sock, "disengage", map[string]any{"jid": foreign}); errText == "" {
		t.Fatal("member cleared a foreign conversation")
	}
	if _, live := db.Engaged(foreign, ""); !live {
		t.Fatal("foreign conversation changed")
	}
	if _, errText := callToolOverSock(t, sock, "reply", map[string]any{"chatJid": jid, "text": "answer before disengage"}); errText != "" {
		t.Fatal(errText)
	}
	if _, errText := callToolOverSock(t, sock, "disengage", map[string]any{"jid": jid}); errText != "" {
		t.Fatal(errText)
	}
	if _, errText := callToolOverSock(t, sock, "reply", map[string]any{"chatJid": jid, "text": "one-shot answer"}); errText != "" {
		t.Fatal(errText)
	}
	srv.replyForTest(t, "turn", jid, "final answer")
	for _, topic := range []string{"", "thread-root"} {
		if _, live := db.Engaged(jid, topic); live {
			t.Fatalf("answer cancelled member disengage on %q", topic)
		}
	}
}

func TestMemberDisengageRequiresOwnedConversation(t *testing.T) {
	db := memDB(t)
	const folder = "eng"
	const jid = "slack:T/C"
	const foreign = "slack:T/FOREIGN"
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: folder}); err != nil {
		t.Fatal(err)
	}
	doSetRoutes(t, db, []core.Route{{Match: "chat_jid=" + jid, Target: "other"}, {Match: "chat_jid=" + foreign, Target: "other"}})
	if _, err := turns.OpenTurnContext(db.Store, "turn", folder, "", jid, "user", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := db.SetEngagement(foreign, "", "other", time.Hour); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(db, nil, nil, nil, time.Hour, "")
	binding := turnMCP{folder: folder, chatJID: jid, turnID: "turn", trigger: "user"}
	ipcDir := filepath.Join(t.TempDir(), "ipc")
	stop, err := srv.ServeTurnMCP(binding, ipcDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	sock := groupfolder.IpcSocket(ipcDir)
	if _, errText := callToolOverSock(t, sock, "disengage", map[string]any{"jid": foreign, "topic": "thread"}); errText == "" {
		t.Fatal("member cleared a fresh foreign thread")
	}
	if stopped, err := chats.ThreadDisengaged(db.Store, foreign, "thread"); err != nil || stopped {
		t.Fatalf("foreign thread changed: stopped=%v err=%v", stopped, err)
	}
	if _, errText := callToolOverSock(t, sock, "disengage", map[string]any{"jid": jid}); errText != "" {
		t.Fatalf("active source cannot stop before first answer: %s", errText)
	}
	fns := srv.buildStoreFns(binding)
	if !fns.JIDRoutedToFolder(jid, folder) {
		t.Fatal("active source binding missing")
	}
	if fns.JIDRoutedToFolder(foreign, folder) {
		t.Fatal("active-source ownership widened to foreign chat")
	}
	if fns.JIDRoutedToFolder(jid, "other") != db.JIDRoutedToFolder(jid, "other") {
		t.Fatal("backend changed another folder's route ownership")
	}
}

// A /root send reaches a chat of another world and leaves its engagement alone,
// so the person's next message still runs in that world.
func TestRootSendOpensNoWindowInAnotherWorld(t *testing.T) {
	db := memDB(t)
	const foreign, own = "slack:T/THEIRS", "slack:T/OURS"
	doSetRoutes(t, db, []core.Route{{Match: "chat_jid=" + foreign, Target: "theirs"}, {Match: "chat_jid=" + own, Target: "ours"}})
	for _, folder := range []string{"ours", "theirs"} {
		if err := groups.PutGroupRow(db.Store, core.Group{Folder: folder}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := turns.OpenTurnContext(db.Store, "t1", "ours", "", own, "user", "", nil); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(db, nil, &recChannel{pid: "p"}, nil, time.Hour, "")
	ipcDir := filepath.Join(t.TempDir(), "ipc")
	stop, err := srv.ServeTurnMCP(turnMCP{folder: "ours", chatJID: own, turnID: "t1", trigger: "user", elevated: true}, ipcDir)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	for jid, want := range map[string]bool{foreign: false, own: true} {
		if _, e := callToolOverSock(t, groupfolder.IpcSocket(ipcDir), "send", map[string]any{"chatJid": jid, "text": "hello"}); e != "" {
			t.Fatalf("send to %s: %s", jid, e)
		}
		if _, live := db.Engaged(jid, ""); live != want {
			t.Errorf("%s engaged = %v after a /root send, want %v", jid, live, want)
		}
	}
}
