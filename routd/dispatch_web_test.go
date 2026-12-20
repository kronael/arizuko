package routd

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/routd/turn"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

func startedWithin(r *gateRunner, d time.Duration) []string {
	var got []string
	deadline := time.After(d)
	for {
		select {
		case id := <-r.started:
			got = append(got, id)
		case <-deadline:
			return got
		}
	}
}

// A row the folder observed in another chat reaches the next web turn's prompt
// as observed context.
func TestWebTurnKeepsObservedWindow(t *testing.T) {
	db := memDB(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	var got runedv1.RunRequest
	loop := NewLoop(db, runnerFn(func(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
		got = req
		return runedv1.RunOutcome{Outcome: runedv1.OutcomeOK}, nil
	}), LoopConfig{ObserveWindowMessages: 20, ObserveWindowChars: 10000})
	loop.StopQueue()
	doSetRoutes(t, db, []core.Route{{Match: "platform=slack", Target: "demo?observe"}})
	observedAt := time.Now().Add(-time.Minute)
	_ = db.PutMessage(core.Message{ID: "o1", ChatJID: "slack:T/C/X", Sender: "bob", Content: "the deploy is broken",
		Timestamp: observedAt, Verb: "message"})
	if err := loop.processGroupMessages("slack:T/C/X"); err != nil {
		t.Fatal(err)
	}
	if w := db.ObservedSince("demo", "", 10, 100000); len(w) != 1 {
		t.Fatalf("observe setup: %+v", w)
	}
	_ = db.PutMessage(core.Message{ID: "m1", ChatJID: "web:demo", Sender: "u", Topic: "a",
		Content: "what did bob say?", Timestamp: time.Now()})
	if err := loop.processAndReplay("web:demo"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.MessageBatch, "the deploy is broken") {
		t.Error("observed row missing from the web turn's prompt")
	}
	line, _ := chats.TopicLineage(db.Store, "demo", "a")
	if line.ObservedCursor != core.TS(observedAt) {
		t.Errorf("the observed cursor of topic a = %q, want %q", line.ObservedCursor, core.TS(observedAt))
	}
	w := db.ObservedSince("demo", line.ObservedCursor, 10, 100000)
	if slices.ContainsFunc(w, func(m core.Message) bool { return m.ID == "o1" }) {
		t.Errorf("topic a still sees the observed row: %+v", w)
	}
}

// A web conversation idle for three days starts a fresh session and is told the
// date changed: both read the message before the turn's input, not the cursor
// the hand-off already moved.
func TestWebTurnResetsIdleSessionAndNewDay(t *testing.T) {
	db := memDB(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	var got runedv1.RunRequest
	loop := NewLoop(db, runnerFn(func(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
		got = req
		return runedv1.RunOutcome{Outcome: runedv1.OutcomeOK}, nil
	}), LoopConfig{})
	loop.StopQueue()
	old := core.Message{ID: "m0", ChatJID: "web:demo", Sender: "u", Topic: "a", Content: "hello",
		Timestamp: time.Now().Add(-72 * time.Hour)}
	_ = db.PutMessage(old)
	_ = chats.SetAgentCursor(db.Store, "web:demo", messages.MessageCursor(old))
	_ = chats.SetSession(db.Store, "demo", "a", "sess-a")
	_ = chats.SetSession(db.Store, "demo", "", "sess-root")
	_ = db.PutMessage(core.Message{ID: "m1", ChatJID: "web:demo", Sender: "u", Topic: "a",
		Content: "hello again", Timestamp: time.Now()})
	if err := loop.processAndReplay("web:demo"); err != nil {
		t.Fatal(err)
	}
	if got.SessionID == "sess-a" {
		t.Error("idle session was resumed, not reset")
	}
	if !strings.Contains(got.MessageBatch, "Date changed") {
		t.Error("no new_day event in the prompt")
	}
}

// /stop typed in the reply thread of a turn that ran at the top level names the
// thread, which is rooted on the turn's trigger.
func TestStopInReplyThread(t *testing.T) {
	db := memDB(t)
	sr := &stopRunner{resp: runedv1.StopRunResponse{Killed: true}}
	loop := NewLoop(db, sr, LoopConfig{})
	loop.StopQueue()
	dl := &recChannel{}
	loop.channels = dl
	jid := "slack:T/C/X"
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	on := true
	_ = chats.SetChatIsGroup(db.Store, jid, true)
	var ws store.WriteSet
	if err := chats.SetChatThreadRepliesInto(db.Store, &ws, jid, &on); err != nil {
		t.Fatal(err)
	}
	if err := db.Apply(t.Context(), &ws); err != nil {
		t.Fatal(err)
	}
	trigger := jid + "/1700.0001"
	if _, err := turns.OpenTurnContext(db.Store, trigger, "demo", "", jid, "u", "",
		&turns.TurnAdmission{TriggerMsgID: trigger, InputLast: "x"}); err != nil {
		t.Fatal(err)
	}
	loop.handleCommand(jid, core.Message{ChatJID: jid, Sender: "u", Topic: "1700.0001",
		Content: "/stop", Timestamp: time.Now()}, "demo")
	if sr.folder != "demo" {
		t.Errorf("/stop in the reply thread did not stop the turn: runed asked for %q", sr.folder)
	}
}

// A sticky pin runs every conversation's turn in the pinned topic, so /stop sent
// in conversation a stops it.
func TestStopFollowsStickyPin(t *testing.T) {
	r := newGateRunner("a1")
	db, l, put := webTopicLoop(t, r)
	if err := chats.SetStickyTopic(db.Store, "web:demo", "x"); err != nil {
		t.Fatal(err)
	}
	put("a1", "a", "slow")
	l.Enqueue("web:demo")
	r.awaitStart(t, "a1")
	if tc, _ := turns.TurnContextOf(db.Store, "a1"); tc.Topic != "x" {
		t.Fatalf("turn topic = %q, want the pin", tc.Topic)
	}
	put("stop", "a", "/stop")
	l.Enqueue("web:demo")
	awaitCond(t, "/stop in conversation a did not stop a1", func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return len(r.stopped) == 1 && r.stopped[0] == "a1"
	})
}

// /stop on a channel with topics stops the topic it is sent in and no other.
func TestStopStopsOnlyItsTopic(t *testing.T) {
	db := memDB(t)
	sr := &stopRunner{resp: runedv1.StopRunResponse{Killed: true}}
	loop := NewLoop(db, sr, LoopConfig{})
	loop.StopQueue()
	loop.channels = &recChannel{}
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	for _, id := range []string{"t1", "t2"} {
		if _, err := turns.OpenTurnContext(db.Store, id, "demo", id, "tg:1", "u", "", nil); err != nil {
			t.Fatal(err)
		}
	}
	loop.cmdStop("tg:1", "demo", core.Message{ID: "stop", Topic: "t1"})
	if tc, _ := turns.TurnContextOf(db.Store, "t1"); tc.State != schema.TurnDone {
		t.Errorf("t1 was not stopped: %+v", tc)
	}
	if tc, _ := turns.TurnContextOf(db.Store, "t2"); tc.State != schema.TurnRunning {
		t.Errorf("t2 was stopped with t1: %+v", tc)
	}
}

// The no-active ack of a web /stop is a reply to the command, so webd files it
// in the conversation that sent it.
func TestWebStopAckStaysInConversation(t *testing.T) {
	db := memDB(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	loop := NewLoop(db, &stopRunner{resp: runedv1.StopRunResponse{}}, LoopConfig{})
	loop.StopQueue()
	dl := &recChannel{}
	loop.channels = dl
	_ = db.PutMessage(core.Message{ID: "stop", ChatJID: "web:demo", Sender: "u", Topic: "a",
		Content: "/stop", Timestamp: time.Now()})
	if err := loop.processGroupMessages("web:demo"); err != nil {
		t.Fatal(err)
	}
	sent := dl.sentMsgs()
	if len(sent) != 1 || sent[0].text != "No active turn for this chat." || sent[0].replyTo != "stop" {
		t.Fatalf("ack = %+v, want the no-active text as a reply to the command", sent)
	}
}

// A saved turn whose folder was deleted ends with one setup notice; it does not
// come back every tick.
func TestSavedTurnOfDeletedGroupEnds(t *testing.T) {
	r := newGateRunner()
	db, l, put := webTopicLoop(t, r)
	l.StopQueue()
	dl := &recChannel{}
	l.channels = dl
	put("a1", "a", "question")
	if err := l.processGroupMessages("web:demo"); err != nil {
		t.Fatal(err)
	}
	if err := groups.DeleteGroupRow(db.Store, "demo"); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		if err := l.replay("a1"); err != nil {
			t.Fatalf("replay %d: %v", i, err)
		}
	}
	tc, ok := turns.TurnContextOf(db.Store, "a1")
	due, _ := turns.DeferredTurns(t.Context(), db.Store, time.Now().Add(time.Minute))
	if !ok || tc.State != schema.TurnDone || len(due) != 0 || len(dl.sentMsgs()) != 1 {
		t.Fatalf("turn=%+v due=%d sends=%d, want a finished turn and one notice", tc, len(due), len(dl.sentMsgs()))
	}
}

// With one slot, a follow-up behind a turn that waits for the slot starts when
// that turn ends, not at the next tick.
func TestWebFollowupBehindCapWaitStartsWhenEarlierEnds(t *testing.T) {
	r := newGateRunner("b1")
	db, l, put := webTopicLoop(t, r)
	l.q = turn.New(turn.Config{MaxConcurrent: 1}, db.Store, loopHost{l})
	put("b1", "b", "slow")
	l.Enqueue("web:demo")
	r.awaitStart(t, "b1")
	put("a1", "a", "first")
	l.Enqueue("web:demo")
	time.Sleep(300 * time.Millisecond)
	put("a2", "a", "second")
	l.Enqueue("web:demo")
	time.Sleep(300 * time.Millisecond)
	r.open("b1")
	if got := startedWithin(r, 5*time.Second); len(got) != 2 {
		t.Fatalf("started %v after the slot freed, want a1 and a2", got)
	}
}

// Another topic of the same web chat is not ordered behind a turn that waits
// out a busy retry.
func TestWebSiblingTopicNotOrderedBehindBusyRetry(t *testing.T) {
	r := newGateRunner()
	r.busy = map[string]bool{"a1": true}
	db, l, put := webTopicLoop(t, r)
	put("a1", "a", "busy")
	l.Enqueue("web:demo")
	r.awaitStart(t, "a1")
	awaitCond(t, "a1 never deferred", func() bool {
		tc, ok := turns.TurnContextOf(db.Store, "a1")
		return ok && tc.State == schema.TurnPendingRetry && tc.RetryCount == 1
	})
	put("b1", "b", "other conversation")
	l.Enqueue("web:demo")
	r.awaitStart(t, "b1")
}

// A saved turn held behind an older input marks its key refused, so the wake
// that follows the older turn reaches it, and stops showing typing.
func TestReplayHeldByOlderInputMarksKeyRefused(t *testing.T) {
	db, l, _, tc, now := deferredFixture(t)
	dl := &recChannel{}
	l.channels = dl
	l.q.SetClock(func() time.Time { return now.Add(time.Hour) })
	msg := core.Message{ID: "newer", ChatJID: "telegram:group/9", Sender: "u", Content: "q", Timestamp: now.Add(time.Second)}
	if err := db.PutMessage(msg); err != nil {
		t.Fatal(err)
	}
	saved := turns.TurnContext{TurnID: msg.ID, ChatJID: msg.ChatJID, Folder: tc.Folder, Trigger: "u",
		TriggerMsgID: msg.ID, InputLast: messages.MessageCursor(msg), Addressed: true}
	if err := l.q.SavePending(saved, []core.Message{msg}, nil); err != nil {
		t.Fatal(err)
	}
	if err := l.replay(msg.ID); err != nil {
		t.Fatal(err)
	}
	if !l.q.Group(turn.DeferredWorkPrefix + msg.ID).Refused {
		t.Fatal("the held saved turn is not marked refused")
	}
	if !slices.Contains(dl.typings, typingEvent{msg.ChatJID, "", false}) {
		t.Fatalf("a held turn left the typing indicator on: %+v", dl.typings)
	}
}

// Waiting turns have a wake of their own; the tick does not replay them.
func TestTickLeavesWaitingWebTurnsAlone(t *testing.T) {
	logs := captureLogs(t)
	r := newGateRunner("a1")
	db, l, put := webTopicLoop(t, r)
	put("a1", "a", "slow")
	l.Enqueue("web:demo")
	r.awaitStart(t, "a1")
	put("a2", "a", "follow-up")
	l.Enqueue("web:demo")
	awaitCond(t, "a2 never saved", func() bool {
		tc, ok := turns.TurnContextOf(db.Store, "a2")
		return ok && tc.State == schema.TurnPendingRetry
	})
	awaitCond(t, "a2 never queued", func() bool {
		return strings.Contains(logs.String(), "turn_id=a2")
	})
	before := strings.Count(logs.String(), "turn_id=a2")
	l.q.Tick()
	time.Sleep(200 * time.Millisecond)
	if after := strings.Count(logs.String(), "turn_id=a2"); after != before {
		t.Fatalf("the tick replayed a waiting turn: %d lines before, %d after", before, after)
	}
	r.open("a1")
	r.awaitStart(t, "a2")
	r.open("a2")
}

// A leading @name is a routing prefix for routed chats; a web chat names its
// folder, so the agent reads the text as typed.
func TestWebTurnKeepsLeadingAtName(t *testing.T) {
	db, loop, rr := recLoop(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	_ = db.PutMessage(core.Message{ID: "m1", ChatJID: "web:demo", Sender: "u", Topic: "a",
		Content: "@helper hello", Timestamp: time.Now()})
	if err := loop.processAndReplay("web:demo"); err != nil {
		t.Fatal(err)
	}
	if len(rr.runs) != 1 || !strings.Contains(rr.runs[0].batch, "@helper hello") {
		t.Fatalf("runs = %+v", rr.runs)
	}
}

// A command typed in a web conversation closes its round, so the page stops
// waiting for a turn that never starts.
func TestCommandEndsItsRound(t *testing.T) {
	db := memDB(t)
	loop := NewLoop(db, runnerFn(nil), LoopConfig{})
	loop.StopQueue()
	dl := &recChannel{}
	loop.channels = dl
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	loop.handleCommand("web:demo", core.Message{ID: "cmd", ChatJID: "web:demo", Sender: "u", Content: "/ping", Timestamp: time.Now()}, "demo")
	if len(dl.roundDones) != 1 {
		t.Fatalf("round_done fired %d times after /ping, want 1", len(dl.roundDones))
	}
}
