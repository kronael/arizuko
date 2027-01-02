package routd

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/routd/turn"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/feeds"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/turns"
)

func (s *Server) replyThreadRoot(tc turns.TurnContext, jid string) string {
	place, err := turn.PlaceDelivery(s.db.Store, tc, jid, "", true)
	if err != nil {
		return ""
	}
	return place.ThreadRoot
}

// threadTurn seeds a turn for the reply-into-thread tests: context + the
// trigger message id the dispatch path records via SetTurnTriggerMsg.
func threadTurn(t *testing.T, db *DB, turnID, folder, jid, trigger string) {
	t.Helper()
	if _, err := turns.OpenTurnContext(db.Store, turnID, folder, "", jid, "u1", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := turns.SetTurnTriggerMsg(db.Store, turnID, trigger); err != nil {
		t.Fatal(err)
	}
}

// A REPLY in a multi-user chat roots a new platform thread on the trigger
// message: Send receives threadRoot = the trigger message id. The top-level
// `send` verb rides the MCP path (TestMcpDeliverReplyThreadsSendDoesNot).
func TestReplyThreadsOnTrigger(t *testing.T) {
	db := memDB(t)
	dl := &recChannel{}
	srv := NewServer(db, nil, dl, nil, 0, "")
	jid := "discord:g1/ch-1"
	_ = chats.SetChatIsGroup(db.Store, jid, true)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	threadTurn(t, db, "t1", "demo", jid, "root-1")

	srv.replyForTest(t, "t1", jid, "answer")
	if len(dl.sends) != 1 || dl.sends[0].threadRoot != "root-1" {
		t.Fatalf("reply threadRoot: got %+v, want root-1", dl.sends)
	}
}

// No thread root when: the turn already runs in a thread (topic set → the
// adapter threads via threadID), the chat is a DM (is_group=0), or the
// chat's thread_replies preference is off.
func TestReplyThreadRootSuppressed(t *testing.T) {
	db := memDB(t)
	srv := NewServer(db, nil, &recChannel{}, nil, 0, "")

	// In-thread turn: topic set.
	jid := "discord:g1/ch-1"
	_ = chats.SetChatIsGroup(db.Store, jid, true)
	for _, folder := range []string{"demo", "child"} {
		if err := groups.PutGroupRow(db.Store, core.Group{Folder: folder}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := turns.OpenTurnContext(db.Store, "t-th", "demo", "th-9", jid, "u1", "", nil); err != nil {
		t.Fatal(err)
	}
	_ = turns.SetTurnTriggerMsg(db.Store, "t-th", "root-1")
	tc, _ := turns.TurnContextOf(db.Store, "t-th")
	if got := srv.replyThreadRoot(tc, jid); got != "" {
		t.Errorf("in-thread turn: threadRoot = %q, want empty", got)
	}

	// DM: chat not multi-user.
	dm := "discord:dm/d-1"
	threadTurn(t, db, "t-dm", "demo", dm, "root-2")
	tc, _ = turns.TurnContextOf(db.Store, "t-dm")
	if got := srv.replyThreadRoot(tc, dm); got != "" {
		t.Errorf("dm turn: threadRoot = %q, want empty", got)
	}

	// Preference off beats the group-chat default.
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	bFalse := false
	var off store.WriteSet
	if err := chats.SetChatThreadRepliesInto(db.Store, &off, jid, &bFalse); err != nil {
		t.Fatal(err)
	}
	if err := db.Apply(context.Background(), &off); err != nil {
		t.Fatal(err)
	}
	threadTurn(t, db, "t-off", "demo", jid, "root-3")
	tc, _ = turns.TurnContextOf(db.Store, "t-off")
	if got := srv.replyThreadRoot(tc, jid); got != "" {
		t.Errorf("pref off: threadRoot = %q, want empty", got)
	}

	// Preference on beats the DM default.
	bTrue := true
	var on store.WriteSet
	if err := chats.SetChatThreadRepliesInto(db.Store, &on, dm, &bTrue); err != nil {
		t.Fatal(err)
	}
	if err := db.Apply(context.Background(), &on); err != nil {
		t.Fatal(err)
	}
	threadTurn(t, db, "t-on", "demo", dm, "root-4")
	tc, _ = turns.TurnContextOf(db.Store, "t-on")
	if got := srv.replyThreadRoot(tc, dm); got != "root-4" {
		t.Errorf("pref on: threadRoot = %q, want root-4", got)
	}

	// Delegated turn: delivery redirected off the trigger chat.
	if _, err := turns.OpenTurnContext(db.Store, "t-del", "child", "", "web:child", "u1", "slack:T/C/ORIGIN", nil); err != nil {
		t.Fatal(err)
	}
	_ = turns.SetTurnTriggerMsg(db.Store, "t-del", "fwd-1")
	tc, _ = turns.TurnContextOf(db.Store, "t-del")
	if got := srv.replyThreadRoot(tc, turn.ReturnTarget(tc, "web:child")); got != "" {
		t.Errorf("delegated turn: threadRoot = %q, want empty", got)
	}
}

// The in-process MCP reply carries the thread root; send does not.
func TestMcpDeliverReplyThreadsSendDoesNot(t *testing.T) {
	db := memDB(t)
	dl := &recChannel{}
	srv := NewServer(db, nil, dl, nil, 0, "")
	jid := "slack:T/channel/C1"
	_ = chats.SetChatIsGroup(db.Store, jid, true)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	threadTurn(t, db, "t1", "demo", jid, "1700000111.000100")

	if _, _, err := srv.mcpDeliver("t1", "demo", jid, "answer", "", "mcp-1", "", true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := srv.mcpDeliver("t1", "demo", jid, "announce", "", "mcp-2", "", false); err != nil {
		t.Fatal(err)
	}
	if len(dl.sends) != 2 {
		t.Fatalf("sends = %d", len(dl.sends))
	}
	if dl.sends[0].threadRoot != "1700000111.000100" {
		t.Errorf("mcp reply threadRoot = %q", dl.sends[0].threadRoot)
	}
	if dl.sends[1].threadRoot != "" {
		t.Errorf("mcp send threadRoot = %q, want empty", dl.sends[1].threadRoot)
	}
}

// The row routd writes to start a turn has an id no platform knows: a reply
// neither roots a thread on it nor quotes it.
func TestReplyNeverUsesARowRoutdWrote(t *testing.T) {
	jid := "discord:g1/ch-1"
	for _, trigger := range []string{
		core.MsgID(core.RootMsgPrefix + "-demo"), core.MsgID(core.NewMsgPrefix), core.MsgID(core.TopicMsgPrefix), core.MsgID(core.GroupMsgPrefix),
		core.ScheduledTurnID("morning", time.Now()),
	} {
		db := memDB(t)
		dl := &recChannel{}
		srv := NewServer(db, nil, dl, nil, 0, "")
		_ = chats.SetChatIsGroup(db.Store, jid, true)
		if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
			t.Fatal(err)
		}
		threadTurn(t, db, "t1", "demo", jid, trigger)
		_ = chats.SetLastReply(db.Store, jid, "", trigger, "demo")

		srv.replyForTest(t, "t1", jid, "answer")
		srv.replyToForTest(t, "t1", jid, "quoting", trigger)
		if len(dl.sends) != 2 {
			t.Fatalf("%s: sends = %d, want 2", trigger, len(dl.sends))
		}
		for _, sent := range dl.sends {
			if sent.threadRoot != "" || sent.replyTo == trigger {
				t.Errorf("%s: threadRoot = %q, replyTo = %q", trigger, sent.threadRoot, sent.replyTo)
			}
		}
	}
}

// A turn on the channel root whose reply quotes a message of a thread lands in
// that thread; a quote of a root message, or of a #topic, starts none.
func TestReplyFollowsTheQuotedMessageIntoItsThread(t *testing.T) {
	jid := "discord:g1/ch-1"
	db := memDB(t)
	dl := &recChannel{}
	srv := NewServer(db, nil, dl, nil, 0, "")
	_ = chats.SetChatIsGroup(db.Store, jid, true)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	threadTurn(t, db, "t1", "demo", jid, "100")
	for id, topic := range map[string]string{"200": "th-9", "300": "", "400": "#notes"} {
		if err := db.PutMessage(core.Message{ID: id, ChatJID: jid, Sender: "u1", Content: "hi", Topic: topic, Timestamp: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ quoted, threadID, threadRoot string }{
		{"200", "th-9", ""}, {"300", "", "100"}, {"400", "", "100"},
	} {
		srv.replyToForTest(t, "t1", jid, "answer", tc.quoted)
		got := dl.sends[len(dl.sends)-1]
		if got.threadID != tc.threadID || got.threadRoot != tc.threadRoot {
			t.Errorf("quote %s: threadID = %q, threadRoot = %q, want %q and %q", tc.quoted, got.threadID, got.threadRoot, tc.threadID, tc.threadRoot)
		}
	}
}

// A task of a group that answers in a chat follows a quote into its thread, too.
func TestScheduledReplyFollowsTheQuotedMessageIntoItsThread(t *testing.T) {
	jid := "discord:g1/ch-1"
	db := memDB(t)
	dl := &recChannel{}
	srv := NewServer(db, nil, dl, nil, 0, "")
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	if _, err := turns.OpenTurnContext(db.Store, "t1", "demo", "", "demo", core.ScheduledSender, jid, nil); err != nil {
		t.Fatal(err)
	}
	if err := db.PutMessage(core.Message{ID: "200", ChatJID: jid, Sender: "u1", Content: "hi", Topic: "th-9", Timestamp: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := srv.mcpDeliver("t1", "demo", "demo", "answer", "200", "mcp-1", "", true); err != nil {
		t.Fatal(err)
	}
	if got := dl.sends[0]; got.jid != jid || got.threadID != "th-9" {
		t.Errorf("delivered to %s in thread %q", got.jid, got.threadID)
	}
}

// A retried reply goes to the thread it was meant for, and starts one only on
// the message that started the turn.
func TestRetriedReplyKeepsItsThread(t *testing.T) {
	jid := "discord:g1/ch-1"
	db := memDB(t)
	dl := &recChannel{}
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	threadTurn(t, db, "t1", "demo", jid, "100")
	loop := NewLoop(db, &recRunner{}, LoopConfig{Channels: dl})
	for topic, want := range map[string]string{"th-9": "th-9|", "100": "|100"} {
		loop.retryOutbound(time.Now(), feeds.PendingMessage{Message: core.Message{
			ID: "out-" + topic, ChatJID: jid, Topic: topic, TurnID: "t1", RoutedTo: "demo", Verb: "reply", Content: "answer",
			BotMsg: true, FromMe: true, Timestamp: time.Now()}})
		got := dl.sends[len(dl.sends)-1]
		if got.threadID+"|"+got.threadRoot != want {
			t.Errorf("topic %s: thread %q, root %q", topic, got.threadID, got.threadRoot)
		}
	}
}

// A reply that starts a thread records the destination topic for thread reads.
func TestReplyStartsThreadSetsTopic(t *testing.T) {
	db := memDB(t)
	dl := &recChannel{}
	srv := NewServer(db, nil, dl, nil, 0, "")
	jid := "discord:g1/ch-1"
	_ = chats.SetChatIsGroup(db.Store, jid, true)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	threadTurn(t, db, "t1", "demo", jid, "root-1")

	srv.replyForTest(t, "t1", jid, "answer")
	// The bot message row must have Topic = threadRoot.
	frames, err := messages.TurnFrames(db.Store, jid, "t1", "", 10)
	if err != nil || len(frames) == 0 {
		t.Fatalf("the bot row did not land: %d frames, %v", len(frames), err)
	}
	topic := frames[0].Topic
	if topic != "root-1" {
		t.Errorf("bot message topic = %q, want root-1", topic)
	}
}

// thread_replies=false suppresses new thread creation (threadRoot) but NOT
// continuation of an existing thread (threadID). A reply triggered from within
// a thread must stay in that thread so the person who asked can see the answer.
func TestReplyThreadPrefOffKeepsThreadID(t *testing.T) {
	db := memDB(t)
	dl := &recChannel{}
	srv := NewServer(db, nil, dl, nil, 0, "")
	jid := "slack:T/channel/C1"
	_ = chats.SetChatIsGroup(db.Store, jid, true)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "atlas"}); err != nil {
		t.Fatal(err)
	}
	atlFalse := false
	var off store.WriteSet
	if err := chats.SetChatThreadRepliesInto(db.Store, &off, jid, &atlFalse); err != nil {
		t.Fatal(err)
	}
	if err := db.Apply(context.Background(), &off); err != nil {
		t.Fatal(err)
	}
	// Turn is IN a thread: topic = existing thread_ts.
	if _, err := turns.OpenTurnContext(db.Store, "t1", "atlas", "1700000100.000100", jid, "u1", "", nil); err != nil {
		t.Fatal(err)
	}
	_ = turns.SetTurnTriggerMsg(db.Store, "t1", "1700000200.000200")

	srv.replyForTest(t, "t1", jid, "answer")
	if len(dl.sends) != 1 {
		t.Fatalf("sends = %d, want 1", len(dl.sends))
	}
	if dl.sends[0].threadRoot != "" {
		t.Errorf("threadRoot = %q, want empty (thread_replies=false)", dl.sends[0].threadRoot)
	}
	if dl.sends[0].threadID != "1700000100.000100" {
		t.Errorf("threadID = %q, want 1700000100.000100 (in-thread trigger stays in thread)", dl.sends[0].threadID)
	}
}

// A bot answer in a human thread does not address later ambient messages.
func TestHumanThreadParticipationDoesNotPromote(t *testing.T) {
	db := memDB(t)
	dl := &recChannel{}
	srv := NewServer(db, nil, dl, nil, 0, "")
	h := srv.Handler()
	jid := "discord:guild1/channel1"
	_ = chats.SetChatIsGroup(db.Store, jid, true)

	// Seed a bot message in the thread (topic = thread channel ID).
	threadID := "1234567890123456789"
	if err := db.PutMessage(core.Message{
		ID:      "bot-reply-1",
		ChatJID: jid,
		Topic:   threadID,
		BotMsg:  true, Timestamp: time.Now()}); err != nil {
		t.Fatal(err)
	}

	// User types in the thread without using the reply arrow → ReplyTo = "".
	in := chanlib.InboundMsg{
		ID:      "user-msg-1",
		ChatJID: jid,
		Sender:  "discord:user/u1",
		Content: "hello",
		Topic:   threadID,
		ReplyTo: "", // no explicit reply reference
		IsGroup: true,
	}
	rec := doJSON(t, h, "POST", "/v1/messages", "", in)
	if rec.Code != 200 {
		t.Fatalf("inbound status %d", rec.Code)
	}
	appendAccepted(t, srv, jid)

	seen, _ := messages.MessageByID(db.Store, jid, "user-msg-1")
	verb := seen.Verb
	if verb != "message" {
		t.Errorf("verb = %q, want message (human thread participation)", verb)
	}
}

// A document delivered from an in-thread turn carries the topic as threadID —
// files thread like text (Document used to hardcode "" and never threaded).
func TestDocumentThreadsOnTopic(t *testing.T) {
	db := memDB(t)
	dl := &recChannel{}
	srv := NewServer(db, nil, dl, nil, 0, "")
	jid := "slack:T/channel/C1"
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	if _, err := turns.OpenTurnContext(db.Store, "t1", "demo", "th-9", jid, "u1", "", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := srv.mcpAppendDoc("t1", "demo", jid, "/tmp/report.pdf", "report.pdf", "", "", "", "mcp-3", ""); err != nil {
		t.Fatal(err)
	}
	if len(dl.docs) != 1 || dl.docs[0].threadID != "th-9" {
		t.Fatalf("document threadID: got %+v, want th-9", dl.docs)
	}
}

func TestDocumentThreadsOnTrigger(t *testing.T) {
	db := memDB(t)
	dl := &recChannel{}
	srv := NewServer(db, nil, dl, nil, 0, "")
	jid := "discord:g1/ch-1"
	if err := chats.SetChatIsGroup(db.Store, jid, true); err != nil {
		t.Fatal(err)
	}
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	threadTurn(t, db, "t1", "demo", jid, "root-1")
	foreign := "discord:g1/ch-2"
	for _, dest := range []string{jid, foreign} {
		if _, _, err := srv.mcpAppendDoc("t1", "demo", dest, "/tmp/report.pdf", "report.pdf", "", "", "", "file-"+dest, ""); err != nil {
			t.Fatal(err)
		}
	}
	if len(dl.docs) != 2 {
		t.Fatalf("documents = %d, want 2", len(dl.docs))
	}
	if dl.docs[0].jid != jid || dl.docs[0].threadRoot != "root-1" {
		t.Errorf("own chat document = %+v, want thread root root-1", dl.docs[0])
	}
	if dl.docs[1].jid != foreign || dl.docs[1].threadRoot != "" || dl.docs[1].threadID != "" {
		t.Errorf("foreign chat document = %+v, want unthreaded", dl.docs[1])
	}
}

func TestMcpDeliverRefusesTitleQuotingOutsideBoundThread(t *testing.T) {
	db := memDB(t)
	dl := &recChannel{}
	srv := NewServer(db, nil, dl, nil, 0, "")
	jid := "discord:g1/ch-1"
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	if _, err := turns.OpenTurnContext(db.Store, "t1", "demo", "th-1", jid, "u1", "", nil); err != nil {
		t.Fatal(err)
	}
	_ = turns.SetTurnTriggerMsg(db.Store, "t1", "m-in")
	now := time.Now().UTC()
	for _, m := range []core.Message{
		{ID: "th-1", ChatJID: jid, Sender: "u1", Content: "starter", Topic: "", Timestamp: now},
		{ID: "m-in", ChatJID: jid, Sender: "u1", Content: "inside", Topic: "th-1", Timestamp: now.Add(time.Second)},
		{ID: "m-root", ChatJID: jid, Sender: "u2", Content: "channel root", Topic: "", Timestamp: now.Add(2 * time.Second)},
		{ID: "m-other", ChatJID: jid, Sender: "u2", Content: "other thread", Topic: "th-2", Timestamp: now.Add(3 * time.Second)},
	} {
		if err := db.PutMessage(m); err != nil {
			t.Fatal(err)
		}
	}

	for _, quoted := range []string{"m-root", "m-other", "m-not-stored"} {
		_, _, err := srv.mcpDeliver("t1", "demo", jid, "answer", quoted, "mcp-"+quoted, "Rename Attempt", true)
		if !errors.Is(err, chanlib.ErrPermanent) {
			t.Fatalf("quote %s with title: err = %v, want ErrPermanent", quoted, err)
		}
		if !strings.Contains(err.Error(), "th-1") || !strings.Contains(strings.ToLower(err.Error()), "title") {
			t.Errorf("quote %s error %q must name bound thread th-1 and dropping title", quoted, err.Error())
		}
	}
	if _, _, err := srv.mcpAppendDoc("t1", "demo", jid, "/tmp/r.md", "r.md", "report", "m-root", "", "mcp-doc", "Rename Attempt"); !errors.Is(err, chanlib.ErrPermanent) || len(dl.docs) != 0 {
		t.Fatalf("file that quotes m-root with title: err = %v, docs = %d, want ErrPermanent and none", err, len(dl.docs))
	}
	// recChannel answers ErrUnsupported when the guard lets an album through.
	if _, _, err := srv.mcpAppendAlbum("t1", "demo", jid, nil, "m-root", "mcp-album", "Rename Attempt"); !errors.Is(err, chanlib.ErrPermanent) {
		t.Fatalf("album that quotes m-root with title: err = %v, want ErrPermanent", err)
	}
	if len(dl.sends) != 0 {
		t.Fatalf("refused calls sent %d messages: %+v", len(dl.sends), dl.sends)
	}

	// Without title, quoting outside the bound thread stays unchanged.
	if _, _, err := srv.mcpDeliver("t1", "demo", jid, "no title", "m-root", "mcp-ok1", "", true); err != nil {
		t.Fatalf("quote outside without title failed: %v", err)
	}
	// With title, quoting a message inside the bound thread or its starter stays unchanged.
	if _, _, err := srv.mcpDeliver("t1", "demo", jid, "in thread", "m-in", "mcp-ok2", "Keep Rename", true); err != nil {
		t.Fatalf("quote inside with title failed: %v", err)
	}
	if _, _, err := srv.mcpDeliver("t1", "demo", jid, "starter", "th-1", "mcp-ok3", "Starter Rename", true); err != nil {
		t.Fatalf("quote starter with title failed: %v", err)
	}
	if len(dl.sends) != 3 {
		t.Fatalf("allowed sends = %d, want 3", len(dl.sends))
	}
}
