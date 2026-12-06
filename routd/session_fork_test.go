package routd

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/feeds"
	"github.com/kronael/arizuko/store/groups"
)

// newForkLoop builds a Loop on an in-memory DB with a temp groups dir so
// l.folders.GroupPath resolves under it (mirrors gateway_test's testGateway
// for the fork/session-copy path).
func newForkLoop(t *testing.T) (*DB, *Loop) {
	t.Helper()
	db := memDB(t)
	loop := NewLoop(db, nopRunner{}, LoopConfig{GroupsDir: t.TempDir()})
	loop.StopQueue()
	return db, loop
}

// seedParentSession writes a parent topic's session row + its jsonl under the
// group's container-mounted projects dir, returning the projects dir.
func seedParentSession(t *testing.T, l *Loop, db *DB, folder, parentTopic, uuid string, body []byte) string {
	t.Helper()
	if err := chats.SetSession(db.Store, folder, parentTopic, uuid); err != nil {
		t.Fatalf("put parent session: %v", err)
	}
	groupDir, err := l.folders.GroupPath(folder)
	if err != nil {
		t.Fatalf("group path: %v", err)
	}
	projDir := filepath.Join(groupDir, ".claude", "projects", "-home-node")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projDir, uuid+".jsonl"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	return projDir
}

// ROUTING.md (G7): fork_topic copies the parent's Claude Code session jsonl so
// the child resumes with full history. routd's ForkTopic MCP fn wraps
// db.ForkTopic with the cp step (mirrors gateway.forkTopic).
func TestForkTopic_CopiesParentSession(t *testing.T) {
	db, loop := newForkLoop(t)
	folder := "main"

	parentUUID := "parent-uuid"
	parentBody := []byte(`{"type":"summary"}` + "\n")
	projDir := seedParentSession(t, loop, db, folder, "", parentUUID, parentBody)

	// Drive the same logic the MCP ForkTopic fn does: fork the row with a
	// fresh child uuid, then copy the parent session under it.
	childUUID := "child-uuid"
	if err := chats.ForkTopic(db.Store, folder, "", "#deploy", childUUID, false); err != nil {
		t.Fatalf("ForkTopic: %v", err)
	}
	loop.copyParentSession(folder, "", childUUID)

	got, err := os.ReadFile(filepath.Join(projDir, childUUID+".jsonl"))
	if err != nil {
		t.Fatalf("child file not created: %v", err)
	}
	if string(got) != string(parentBody) {
		t.Errorf("child file content drift\nwant: %q\n got: %q", parentBody, got)
	}
}

// Default-fork-from-main path: the first turn on a previously-unseen topic
// creates the lineage row AND copies the parent topic's session, so the child
// resumes from the parent's tail instead of cold (mirrors
// gateway.ensureTopicWithFork). A second call is a no-op.
func TestEnsureTopicWithFork_CopiesParentSession(t *testing.T) {
	db, loop := newForkLoop(t)
	folder := "main"

	parentUUID := "main-uuid"
	projDir := seedParentSession(t, loop, db, folder, "", parentUUID, []byte("parent\n"))

	loop.ensureTopicWithFork(folder, "#deploy", "")

	childUUID := db.SessionID(folder, "#deploy")
	if childUUID == "" {
		t.Fatal("child session row missing")
	}
	got, err := os.ReadFile(filepath.Join(projDir, childUUID+".jsonl"))
	if err != nil {
		t.Fatalf("child file not copied: %v", err)
	}
	if string(got) != "parent\n" {
		t.Errorf("child content drift\nwant: %q\n got: %q", "parent\n", got)
	}

	// Second call must be a no-op: same child uuid, no re-fork (lineage row
	// already exists so EnsureTopicLineage returns inserted=false).
	loop.ensureTopicWithFork(folder, "#deploy", "")
	if got2 := db.SessionID(folder, "#deploy"); got2 != childUUID {
		t.Errorf("second call clobbered session id: %q -> %q", childUUID, got2)
	}
}

// First turn on a fresh folder whose parent (main) has no session yet: the
// lineage row is still created with a fresh uuid, but no jsonl is copied
// (child starts cold without erroring). Guards the brand-new-folder case.
func TestEnsureTopicWithFork_NoParentSessionIsNoOp(t *testing.T) {
	db, loop := newForkLoop(t)
	folder := "main"

	loop.ensureTopicWithFork(folder, "#deploy", "")

	childUUID := db.SessionID(folder, "#deploy")
	if childUUID == "" {
		t.Fatal("child lineage row should still be created")
	}
	groupDir, _ := loop.folders.GroupPath(folder)
	dst := filepath.Join(groupDir, ".claude", "projects", "-home-node", childUUID+".jsonl")
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Errorf("child jsonl created with no parent session: %v", err)
	}
}

// A fork stamps observed_cursor=now so the child reads only post-fork context —
// which is right when it inherits the parent transcript and wrong when it does
// not. With no parent session there is nothing to inherit, so the child must
// keep its ambient window; otherwise its first turn carries no context at all,
// which is what users saw as "it starts over without context" (BUGS L54).
func TestEnsureTopicWithFork_NoParentSessionKeepsObservedWindow(t *testing.T) {
	db, loop := newForkLoop(t)
	folder := "main"

	loop.ensureTopicWithFork(folder, "#deploy", "")

	line, ok := chats.TopicLineage(db.Store, folder, "#deploy")
	if !ok {
		t.Fatal("child lineage row missing")
	}
	if line.ObservedCursor != "" {
		t.Errorf("observed cursor = %q; the child inherited no transcript, so it must still see ambient context",
			line.ObservedCursor)
	}
}

// The mirror case: the child DID inherit the parent transcript, so its cursor
// survives the fork. The value it keeps is the PARENT's cursor, never `now` —
// stamping now discarded the channel's ambient backlog at the moment a thread
// was created, so a new thread opened blind to everything said before it
// existed (BUGS L87, fixed 64aae191). This test asserted the pre-L87 rule and
// failed from that commit until 2026-08-24 (BUGS L90).
func TestEnsureTopicWithFork_CopiedSessionKeepsParentCursor(t *testing.T) {
	db, loop := newForkLoop(t)
	folder := "main"

	seedParentSession(t, loop, db, folder, "", "main-uuid", []byte("parent\n"))
	parentCursor := core.TS(time.Date(2026, 8, 24, 6, 0, 0, 0, time.UTC))
	if err := chats.AdvanceObservedCursor(db.Store, folder, "", parentCursor); err != nil {
		t.Fatalf("seed parent cursor: %v", err)
	}

	loop.ensureTopicWithFork(folder, "#deploy", "")

	line, ok := chats.TopicLineage(db.Store, folder, "#deploy")
	if !ok {
		t.Fatal("child lineage row missing")
	}
	if line.ObservedCursor != parentCursor {
		t.Errorf("observed cursor = %q, want the parent's %q — a fork inherits the parent's ambient window, and a transcript it copied must not clear it",
			line.ObservedCursor, parentCursor)
	}
}

// A parent with no cursor of its own hands down no cursor. The child still
// inherited the transcript, so nothing may CLEAR anything here — the empty
// value is the parent's, and the cold-root path reads the whole trailing
// window (capped by observe_window_*), which is what a fresh thread wants.
func TestEnsureTopicWithFork_CursorlessParentHandsDownNothing(t *testing.T) {
	db, loop := newForkLoop(t)
	folder := "main"

	seedParentSession(t, loop, db, folder, "", "main-uuid", []byte("parent\n"))
	loop.ensureTopicWithFork(folder, "#deploy", "")

	line, ok := chats.TopicLineage(db.Store, folder, "#deploy")
	if !ok {
		t.Fatal("child lineage row missing")
	}
	if line.ObservedCursor != "" {
		t.Errorf("observed cursor = %q, want empty — the parent had none to hand down", line.ObservedCursor)
	}
}

// The explicit fork_topic MCP tool forks through the same rule as an implicit
// thread fork: both call inheritParentSession, so neither can drift into
// stamping a cursor over a child that inherited nothing.
func TestInheritParentSession_ExplicitForkWithNoParentKeepsObservedWindow(t *testing.T) {
	db, loop := newForkLoop(t)
	folder := "main"

	childUUID := "child-uuid"
	if err := chats.ForkTopic(db.Store, folder, "", "#deploy", childUUID, false); err != nil {
		t.Fatalf("ForkTopic: %v", err)
	}
	loop.inheritParentSession(folder, "", "#deploy", childUUID)

	line, ok := chats.TopicLineage(db.Store, folder, "#deploy")
	if !ok {
		t.Fatal("child lineage row missing")
	}
	if line.ObservedCursor != "" {
		t.Errorf("observed cursor = %q; the child inherited no transcript, so it must still see ambient context",
			line.ObservedCursor)
	}
}

// A reply into a thread the bot's own reply rooted forks from the session of
// the turn that was answered: the bot row stores the topic an inbound reply in
// that thread carries, and a topic with no session yet resolves to main.
func TestReplyIntoBotRootedThreadCopiesParentSession(t *testing.T) {
	db, loop := newForkLoop(t)
	folder := "main"
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: folder}); err != nil {
		t.Fatal(err)
	}
	jid := "telegram:group/100"
	body := []byte(`{"type":"summary"}` + "\n")
	projDir := seedParentSession(t, loop, db, folder, "", "main-uuid", body)

	dl := &recDeliverer{pid: "152"}
	srv := NewServer(db, loop, dl, nil, 0, "")
	_ = chats.SetChatIsGroup(db.Store, jid, true)
	threadTurn(t, db, "t1", folder, jid, jid+"/151")
	if _, root, err := srv.mcpDeliver("t1", folder, jid, "answer", "", "m1", "", true); err != nil || root != "151" {
		t.Fatalf("mcpDeliver thread root = %q, %v; want the bare thread id 151", root, err)
	}
	if got := dl.sends[0].threadRoot; got != "151" {
		t.Errorf("thread root sent = %q, want the bare thread id 151", got)
	}
	bot := core.Message{ID: "out-1", ChatJID: jid, Sender: "main", BotMsg: true, FromMe: true,
		Timestamp: time.Now().UTC(), Topic: "151", PlatformID: "152"}
	if err := feeds.PutOutbound(context.Background(), db.Store, bot, core.MessageStatusSent); err != nil {
		t.Fatal(err)
	}

	last := core.Message{ChatJID: jid, Topic: "151", ReplyToID: jid + "/152"}
	loop.ensureTopicWithFork(folder, "151", loop.forkParent(folder, last))

	childUUID, ok := chats.GetSession(db.Store, folder, "151")
	if !ok {
		t.Fatal("thread session row missing")
	}
	got, err := os.ReadFile(filepath.Join(projDir, childUUID+".jsonl"))
	if err != nil {
		t.Fatalf("thread transcript not copied from the parent: %v", err)
	}
	if string(got) != string(body) {
		t.Errorf("thread transcript = %q, want %q", got, body)
	}
}

// A bot row written with the "<chat jid>/<id>" topic spelling still resolves
// to the bare thread id on read.
func TestTopicByIDReadsFullJIDSpelling(t *testing.T) {
	db := memDB(t)
	jid := "telegram:group/100"
	row := core.Message{ID: "out-1", ChatJID: jid, Sender: "main", BotMsg: true, FromMe: true,
		Timestamp: time.Now().UTC(), Topic: jid + "/151", PlatformID: "152"}
	if err := feeds.PutOutbound(context.Background(), db.Store, row, core.MessageStatusSent); err != nil {
		t.Fatal(err)
	}
	if got := db.TopicByID(jid, jid+"/152"); got != "151" {
		t.Errorf("TopicByID = %q, want 151", got)
	}
}
