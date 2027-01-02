package routd

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

func webPin(t *testing.T, sender, text string, rows []core.ACLRow, member string) (string, string, *recChannel) {
	t.Helper()
	r := newGateRunner()
	db, l, _ := webTopicLoop(t, r)
	l.StopQueue()
	ch := &recChannel{}
	l.channels = ch
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo/child"}); err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if err := acl.AddACLRow(db.Store, row, ""); err != nil {
			t.Fatal(err)
		}
	}
	if member != "" {
		if err := addMembership(db, member, "role:operator", "test"); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.PutMessage(core.Message{ID: "pin", ChatJID: "web:demo", Sender: sender, Topic: "a",
		Content: text, Timestamp: time.Now().Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if err := l.processGroupMessages("web:demo"); err != nil {
		t.Fatal(err)
	}
	group, topic := db.StickyState("web:demo")
	return group, topic, ch
}

func grant(principal, scope, effect string) core.ACLRow {
	return core.ACLRow{Principal: principal, Action: "*", Scope: scope, Effect: effect}
}

// webd forwards a signed-in person as "user:<sub>"; the ACL rows hold the bare
// sub, so access is read through it.
func TestWebSignedInOperatorPinsWithPrefixedSub(t *testing.T) {
	if _, topic, _ := webPin(t, "user:member", "#x", nil, "member"); topic != "x" {
		t.Fatalf("operator signed in as user:member could not pin; pin=%q", topic)
	}
}

func TestWebSignedInGranteePinsWithPrefixedSub(t *testing.T) {
	_, topic, _ := webPin(t, "user:google:alice", "#x", []core.ACLRow{grant("google:alice", "demo", "allow")}, "")
	if topic != "x" {
		t.Fatalf("grantee signed in as user:google:alice could not pin; pin=%q", topic)
	}
}

func TestWebDeniedSenderCannotPin(t *testing.T) {
	_, topic, _ := webPin(t, "google:alice", "#x", []core.ACLRow{
		grant("google:alice", "demo", "allow"), grant("google:alice", "demo", "deny")}, "")
	if topic != "" {
		t.Fatalf("a sender denied on demo pinned %q", topic)
	}
}

// A grant on demo does not reach demo/child, and @demo/child sends the whole
// chat there: the target needs the access too.
func TestWebAtNamePinNeedsAccessToTarget(t *testing.T) {
	rows := []core.ACLRow{grant("google:alice", "demo", "allow")}
	if group, _, _ := webPin(t, "google:alice", "@demo/child", rows, ""); group != "" {
		t.Fatalf("a sender without access to demo/child pinned @%s", group)
	}
	rows = append(rows, grant("google:alice", "demo/child", "allow"))
	if group, _, _ := webPin(t, "google:alice", "@demo/child", rows, ""); group != "demo/child" {
		t.Fatalf("a sender with access to both folders pinned %q, want demo/child", group)
	}
}

// The pin and reset answers reply to the command row, so webd files them in
// the conversation that sent it.
func TestWebPinAckStaysInConversation(t *testing.T) {
	for _, text := range []string{"#x", "#", "@demo/child", "@"} {
		_, _, ch := webPin(t, "user:member", text, nil, "member")
		sent := ch.sentMsgs()
		if len(sent) != 1 || sent[0].replyTo != "pin" {
			t.Fatalf("%q answered %+v, want one answer replying to the command", text, sent)
		}
	}
}

// A retry has already reset the idle session and posted new_day in its first
// attempt; it reads no saved cursor.
func TestWebRetryDoesNotRepeatIdleReset(t *testing.T) {
	db := memDB(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	var runs []runedv1.RunRequest
	l := NewLoop(db, runnerFn(func(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
		runs = append(runs, req)
		return runedv1.RunOutcome{Outcome: runedv1.OutcomeOK, Busy: len(runs) == 1}, nil
	}), LoopConfig{})
	l.StopQueue()
	now := time.Now()
	old := core.Message{ID: "old", ChatJID: "web:demo", Topic: "a", Sender: "u", Content: "old", Timestamp: now.Add(-72 * time.Hour)}
	_ = db.PutMessage(old)
	_ = chats.SetAgentCursor(db.Store, "web:demo", messages.MessageCursor(old))
	_ = chats.SetSession(db.Store, "demo", "a", "sess-a")
	_ = db.PutMessage(core.Message{ID: "m1", ChatJID: "web:demo", Topic: "a", Sender: "u", Content: "again", Timestamp: now})
	if err := l.processGroupMessages("web:demo"); err != nil {
		t.Fatal(err)
	}
	if err := l.replay("m1"); err != nil {
		t.Fatal(err)
	}
	l.q.SetClock(func() time.Time { return now.Add(2 * time.Hour) })
	if err := l.replay("m1"); err != nil {
		t.Fatal(err)
	}
	if len(runs) != 2 {
		t.Fatalf("runs = %d, want the busy first attempt and its retry", len(runs))
	}
	if runs[0].SessionID == "sess-a" || runs[1].SessionID == "sess-a" {
		t.Fatalf("a run resumed the idle session: sessions %q then %q", runs[0].SessionID, runs[1].SessionID)
	}
	if !strings.Contains(runs[1].MessageBatch, `event="new_session"`) || strings.Contains(runs[1].MessageBatch, "Date changed") {
		t.Fatalf("the retry of a run that never started, want a new session and no second date notice:\n%s", runs[1].MessageBatch)
	}
}

// With a sticky pin set, a route that pins a topic still wins for /stop: the
// turn ran in the route's topic.
func TestStopFollowsRoutePinOverStickyPin(t *testing.T) {
	db := memDB(t)
	r := newGateRunner("question")
	defer r.open("question")
	l := NewLoop(db, r, LoopConfig{})
	t.Cleanup(l.StopQueue)
	l.channels = &recChannel{}
	const folder, jid = "demo", "discord:G/C"
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: folder}); err != nil {
		t.Fatal(err)
	}
	doSetRoutes(t, db, []core.Route{{Match: "chat_jid=" + jid, Target: folder + "#pinned"}})
	if err := chats.SetStickyTopic(db.Store, jid, "x"); err != nil {
		t.Fatal(err)
	}
	if err := db.PutMessage(core.Message{ID: "question", ChatJID: jid, Topic: "incoming", Sender: "u", Timestamp: time.Now(), Content: "question"}); err != nil {
		t.Fatal(err)
	}
	l.Enqueue(jid)
	r.awaitStart(t, "question")
	if err := db.PutMessage(core.Message{ID: "stop", ChatJID: jid, Topic: "incoming", Sender: "u", Timestamp: time.Now(), Content: "/stop"}); err != nil {
		t.Fatal(err)
	}
	if err := l.processChat(jid, true); err != nil {
		t.Fatal(err)
	}
	if tc, _ := turns.TurnContextOf(db.Store, "question"); tc.State != schema.TurnDone {
		t.Fatalf("route topic=%q state=%s stop IDs=%v", tc.Topic, tc.State, r.stopped)
	}
}

// A failed read of a web chat's group keeps its rows: they are not filed as
// ambient with the cursor moved past them.
func TestWebRowsKeptOnGroupReadError(t *testing.T) {
	r := newGateRunner()
	db, l, put := webTopicLoop(t, r)
	l.StopQueue()
	l.channels = &recChannel{}
	put("a1", "a", "question")
	gate := &failingGroupRead{Store: db.Obj()}
	db.setRaw(gate)
	if err := l.processGroupMessages("web:demo"); err == nil {
		t.Fatal("a failed group read was swallowed")
	}
	if cursor := db.GetAgentCursor("web:demo"); cursor != "" {
		t.Fatalf("cursor moved to %q past an unread row", cursor)
	}
	if err := l.processGroupMessages("web:demo"); err != nil {
		t.Fatal(err)
	}
	if tc, ok := turns.TurnContextOf(db.Store, "a1"); !ok || tc.State != schema.TurnPendingRetry {
		t.Fatalf("the kept row did not become a saved turn: %+v", tc)
	}
}
