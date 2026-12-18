package routd

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/routd/turn"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

// The idle reset and the new-day event read the chat's agent cursor as it stood
// before the hand-off, even when that cursor's row is no longer stored.
func TestWebTurnIdleUsesSavedCursorWithoutItsRow(t *testing.T) {
	db := memDB(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	var got runedv1.RunRequest
	loop := NewLoop(db, runnerFn(func(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
		got = req
		return runedv1.RunOutcome{Outcome: runedv1.OutcomeOK}, nil
	}), LoopConfig{})
	loop.StopQueue()
	old := time.Now().Add(-72 * time.Hour)
	_ = chats.SetAgentCursor(db.Store, "web:demo", schema.MsgStamp(core.TS(old), "m0"))
	_ = chats.SetSession(db.Store, "demo", "a", "sess-a")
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

// A status row newer than the old agent cursor does not stand for the cursor.
func TestWebTurnIdleIgnoresRecentStatusRow(t *testing.T) {
	db := memDB(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	var got runedv1.RunRequest
	loop := NewLoop(db, runnerFn(func(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
		got = req
		return runedv1.RunOutcome{Outcome: runedv1.OutcomeOK}, nil
	}), LoopConfig{})
	loop.StopQueue()
	now := time.Now()
	jid := "web:demo"
	old := core.Message{ID: "old", ChatJID: jid, Topic: "a", Sender: "u", Content: "old question", Timestamp: now.Add(-72 * time.Hour)}
	_ = db.PutMessage(old)
	_ = chats.SetAgentCursor(db.Store, jid, messages.MessageCursor(old))
	_ = chats.SetSession(db.Store, "demo", "a", "sess-a")
	_ = db.PutMessage(core.Message{ID: "status-old", ChatJID: jid, Topic: "a", Sender: "demo", BotMsg: true,
		Verb: "status", Content: "Turn stopped.", Timestamp: now})
	_ = db.PutMessage(core.Message{ID: "new", ChatJID: jid, Topic: "a", Sender: "u", Content: "new question",
		Timestamp: now.Add(time.Second)})
	if err := loop.processAndReplay(jid); err != nil {
		t.Fatal(err)
	}
	if got.SessionID == "sess-a" || !strings.Contains(got.MessageBatch, "Date changed") {
		t.Fatalf("a recent status row hid the 72-hour-old agent cursor: session=%q", got.SessionID)
	}
}

type failingGroupRead struct {
	objstore.Store
	failed bool
}

func (s *failingGroupRead) Query(ctx context.Context, q objstore.Query) ([]objstore.Item, error) {
	if q.Entity == schema.Groups && !s.failed {
		s.failed = true
		return nil, errors.New("temporary group lookup failure")
	}
	return s.Store.Query(ctx, q)
}

// One failed read of the group is not proof the group is gone: the saved turn
// stays pending and runs on the next replay.
func TestSavedTurnSurvivesTransientGroupRead(t *testing.T) {
	r := newGateRunner()
	db, l, put := webTopicLoop(t, r)
	l.StopQueue()
	l.channels = &recChannel{}
	put("a1", "a", "question")
	if err := l.processGroupMessages("web:demo"); err != nil {
		t.Fatal(err)
	}
	gate := &failingGroupRead{Store: db.Obj()}
	db.setRaw(gate)
	if err := l.replay("a1"); err == nil {
		t.Fatal("a failed group read was swallowed")
	}
	first, _ := turns.TurnContextOf(db.Store, "a1")
	if !gate.failed || first.State != schema.TurnPendingRetry {
		t.Fatalf("lookup failed=%v state=%s, want the saved turn still pending", gate.failed, first.State)
	}
	if err := l.replay("a1"); err != nil {
		t.Fatal(err)
	}
	r.awaitStart(t, "a1")
}

// /stop names the turn's effective topic: with a sticky pin, a command typed in
// topic a stops the turn that ran in the pin and not a turn that ran in a.
func TestStopWithPinStopsOnlyEffectiveTopic(t *testing.T) {
	db := memDB(t)
	r := newGateRunner()
	l := NewLoop(db, r, LoopConfig{})
	l.StopQueue()
	l.channels = &recChannel{}
	const jid, folder = "tg:1", "demo"
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: folder}); err != nil {
		t.Fatal(err)
	}
	doSetRoutes(t, db, []core.Route{{Match: "chat_jid=tg:1", Target: "demo"}})
	for _, tc := range []struct{ id, topic string }{{"raw-turn", "a"}, {"pin-turn", "x"}} {
		if _, err := turns.OpenTurnContext(db.Store, tc.id, folder, tc.topic, jid, "u", "", nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := chats.SetStickyTopic(db.Store, jid, "x"); err != nil {
		t.Fatal(err)
	}
	msg := core.Message{ID: "stop", ChatJID: jid, Topic: "a", Sender: "u", Verb: "message", Content: "/stop", Timestamp: time.Now()}
	if err := db.PutMessage(msg); err != nil {
		t.Fatal(err)
	}
	if err := l.processGroupMessages(jid); err != nil {
		t.Fatal(err)
	}
	raw, _ := turns.TurnContextOf(db.Store, "raw-turn")
	pin, _ := turns.TurnContextOf(db.Store, "pin-turn")
	if raw.State != schema.TurnRunning || pin.State != schema.TurnDone {
		t.Fatalf("stopped %v: raw=%s pin=%s, want only the pin turn", r.stopped, raw.State, pin.State)
	}
}

// Two chats routed to one folder both run at topic "": /stop in one leaves the
// other running.
func TestStopLeavesOtherChatOfFolderRunning(t *testing.T) {
	db := memDB(t)
	sr := &stopRunner{resp: runedv1.StopRunResponse{Killed: true}}
	l := NewLoop(db, sr, LoopConfig{})
	l.StopQueue()
	l.channels = &recChannel{}
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	for id, jid := range map[string]string{"t1": "tg:1", "t2": "tg:2"} {
		if _, err := turns.OpenTurnContext(db.Store, id, "demo", "", jid, "u", "", nil); err != nil {
			t.Fatal(err)
		}
	}
	l.cmdStop("tg:1", "demo", core.Message{ID: "stop"})
	if tc, _ := turns.TurnContextOf(db.Store, "t1"); tc.State != schema.TurnDone {
		t.Errorf("t1 was not stopped: %+v", tc)
	}
	if tc, _ := turns.TurnContextOf(db.Store, "t2"); tc.State != schema.TurnRunning {
		t.Errorf("t2 of another chat was stopped with t1: %+v", tc)
	}
}

// A turn answered in another chat belongs to the stop sent there, not to the
// chat it was read from.
func TestStopMatchesTheChatTheTurnRepliesIn(t *testing.T) {
	db := memDB(t)
	sr := &stopRunner{resp: runedv1.StopRunResponse{Killed: true}}
	l := NewLoop(db, sr, LoopConfig{})
	l.StopQueue()
	l.channels = &recChannel{}
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	if _, err := turns.OpenTurnContext(db.Store, "t1", "demo", "", "tg:1", "u", "tg:2", nil); err != nil {
		t.Fatal(err)
	}
	l.cmdStop("tg:1", "demo", core.Message{ID: "stop"})
	if tc, _ := turns.TurnContextOf(db.Store, "t1"); tc.State != schema.TurnRunning {
		t.Fatalf("a stop in tg:1 stopped a turn that replies in tg:2: %+v", tc)
	}
	l.cmdStop("tg:2", "demo", core.Message{ID: "stop"})
	if tc, _ := turns.TurnContextOf(db.Store, "t1"); tc.State != schema.TurnDone {
		t.Fatalf("a stop in the reply chat did not stop the turn: %+v", tc)
	}
}

// A route that pins a topic runs the turn in it, so /stop typed in the incoming
// topic stops that turn.
func TestStopFollowsRoutePin(t *testing.T) {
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

// A saved turn that is also found by the startup scan and by a wake of its chat
// runs once.
func TestSavedTurnBeforeEnqueueRunsOnce(t *testing.T) {
	db := memDB(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	l := NewLoop(db, newGateRunner(), LoopConfig{})
	l.StopQueue()
	m := core.Message{ID: "before-crash", ChatJID: "web:demo", Topic: "a", Sender: "u", Content: "question", Timestamp: time.Now()}
	if err := db.PutMessage(m); err != nil {
		t.Fatal(err)
	}
	if err := l.processGroupMessages(m.ChatJID); err != nil {
		t.Fatal(err)
	}
	if saved, ok := turns.TurnContextOf(db.Store, m.ID); !ok || saved.State != schema.TurnPendingRetry || db.GetAgentCursor(m.ChatJID) != messages.MessageCursor(m) {
		t.Fatalf("hand-off failed: state=%s cursor=%q", saved.State, db.GetAgentCursor(m.ChatJID))
	}
	r := newGateRunner()
	recovered := NewLoop(db, r, LoopConfig{})
	t.Cleanup(recovered.StopQueue)
	recovered.recoverPending()
	recovered.q.Tick()
	r.awaitStart(t, m.ID)
	awaitCond(t, "saved turn did not finish", func() bool {
		tc, ok := turns.TurnContextOf(db.Store, m.ID)
		return ok && tc.State == schema.TurnDone
	})
	recovered.q.Tick()
	recovered.Enqueue(m.ChatJID)
	r.noStart(t, "after the repeated tick and the original chat wake")
}

type observedWriteGate struct {
	objstore.Store
	entered chan struct{}
	release chan struct{}
	stamp   string
}

func (s *observedWriteGate) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	for _, w := range writes {
		if w.Entity == schema.Sessions && w.Attrs[schema.AttrSessObservedCursor] == s.stamp {
			select {
			case s.entered <- struct{}{}:
				<-s.release
			default:
			}
			break
		}
	}
	return s.Store.GuardedBatch(ctx, checks, writes)
}

// The next turn of a conversation does not build its prompt until the finished
// turn has moved the observed cursor, so it never repeats an observed row.
func TestNextTurnWaitsForObservedAdvance(t *testing.T) {
	db := memDB(t)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	gate := &observedWriteGate{Store: db.Obj(), entered: make(chan struct{}, 1), release: make(chan struct{}), stamp: core.TS(time.Now().Add(-time.Minute))}
	db.setRaw(gate)
	defer close(gate.release)
	runs := make(chan runedv1.RunRequest, 4)
	unblock := make(chan struct{})
	unblocked := false
	defer func() {
		if !unblocked {
			close(unblock)
		}
	}()
	l := NewLoop(db, runnerFn(func(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
		runs <- req
		if req.TurnID == "a1" {
			<-unblock
		}
		return runedv1.RunOutcome{Outcome: runedv1.OutcomeOK}, nil
	}), LoopConfig{ObserveWindowMessages: 20, ObserveWindowChars: 10000})
	t.Cleanup(l.StopQueue)
	doSetRoutes(t, db, []core.Route{{Match: "platform=slack", Target: "demo?observe"}})
	at, err := time.Parse(time.RFC3339Nano, gate.stamp)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.PutMessage(core.Message{ID: "observed", ChatJID: "slack:T/C/X", Sender: "u", Content: "observed note", Timestamp: at}); err != nil {
		t.Fatal(err)
	}
	if err := l.processGroupMessages("slack:T/C/X"); err != nil {
		t.Fatal(err)
	}
	put := func(id string) {
		t.Helper()
		if err := db.PutMessage(core.Message{ID: id, ChatJID: "web:demo", Topic: "a", Sender: "u", Content: id, Timestamp: time.Now()}); err != nil {
			t.Fatal(err)
		}
		l.Enqueue("web:demo")
	}
	put("a1")
	select {
	case req := <-runs:
		if req.TurnID != "a1" || !strings.Contains(req.MessageBatch, "observed note") {
			t.Fatalf("first turn did not include observed row: %q %q", req.TurnID, req.MessageBatch)
		}
	case <-time.After(awaitBudget):
		t.Fatal("first turn did not run")
	}
	put("a2")
	awaitCond(t, "second turn did not wait for the reservation", func() bool {
		for _, k := range l.q.Waiting() {
			if k == turn.DeferredWorkPrefix+"a2" {
				return true
			}
		}
		return false
	})
	close(unblock)
	unblocked = true
	select {
	case <-gate.entered:
	case <-time.After(awaitBudget):
		t.Fatal("observed cursor write was never attempted")
	}
	select {
	case req := <-runs:
		t.Fatalf("%s launched before a1 moved the observed cursor; repeated observed row=%v", req.TurnID, strings.Contains(req.MessageBatch, "observed note"))
	case <-time.After(time.Second):
	}
}

// A turn that finishes in one folder does not replay work another folder's open
// breaker still holds.
func TestSuccessInOtherFolderDoesNotWakeHeldTurn(t *testing.T) {
	db := memDB(t)
	for _, folder := range []string{"held", "free"} {
		if err := groups.PutGroupRow(db.Store, core.Group{Folder: folder}); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	control := turns.TurnControlState{Phase: "open", Folder: "held", Episode: "wake", NextProbeAt: now.Add(time.Hour)}
	if ok, err := turns.WriteTurnControl(t.Context(), db.Store, nil, control); err != nil || !ok {
		t.Fatalf("open breaker: %v %v", ok, err)
	}
	r := newGateRunner()
	l := NewLoop(db, r, LoopConfig{})
	t.Cleanup(l.StopQueue)
	l.q.SetClock(func() time.Time { return now })
	for _, msg := range []core.Message{
		{ChatJID: "web:held", ID: "waiting", Sender: "u", Topic: "a", Content: "question", Timestamp: now},
		{ChatJID: "web:free", ID: "success", Sender: "u", Topic: "b", Content: "question", Timestamp: now},
	} {
		if err := db.PutMessage(msg); err != nil {
			t.Fatal(err)
		}
	}
	l.Enqueue("web:held")
	awaitCond(t, "held work did not settle", func() bool {
		state := l.q.Group(turn.DeferredWorkPrefix + "waiting")
		return state.Refused && !state.Active
	})
	logs := captureLogs(t)
	l.Enqueue("web:free")
	r.awaitStart(t, "success")
	awaitCond(t, "free work did not finish", func() bool {
		tc, ok := turns.TurnContextOf(db.Store, "success")
		return ok && tc.State == schema.TurnDone && !l.q.Group(turn.DeferredWorkPrefix+"success").Active
	})
	time.Sleep(300 * time.Millisecond)
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, "turn_id=waiting outcome=blocked") {
			t.Fatalf("a success in another folder replayed still-held work: %s", line)
		}
	}
}

// A follow-up saved behind a command in one poll starts without waiting for
// the next tick.
func TestDeferredSteerFollowupStartsWithoutTick(t *testing.T) {
	r := newGateRunner()
	_, l, put := webTopicLoop(t, r)
	put("q1", "a", "question")
	put("ping", "a", "/ping")
	l.Enqueue("web:demo")
	r.awaitStart(t, "q1")
}

// A sticky pin on a web chat moves every conversation of the folder, so a guest
// (anon:) cannot set it: the row is answered, and the next conversation runs in
// its own topic.
func TestWebGuestCannotPinTopic(t *testing.T) {
	r := newGateRunner()
	db, l, put := webTopicLoop(t, r)
	l.channels = &recChannel{}
	if err := db.PutMessage(core.Message{ID: "guest-pin", ChatJID: "web:demo", Sender: "anon:1a2b3c4d",
		Topic: "guest", Content: "#x", Timestamp: time.Now().Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := l.processGroupMessages("web:demo"); err != nil {
		t.Fatal(err)
	}
	put("a1", "a", "question")
	l.Enqueue("web:demo")
	r.awaitStart(t, "a1")
	if _, pin := db.StickyState("web:demo"); pin != "" {
		t.Fatalf("a guest pinned topic %q", pin)
	}
	if tc, _ := turns.TurnContextOf(db.Store, "a1"); tc.Topic != "a" {
		t.Fatalf("turn ran in topic %q, want its own conversation a", tc.Topic)
	}
	r.open("a1")
}

// A signed-in sender with an allow scope on the folder pins the topic; a
// signed-in sender without one does not.
func TestWebPinNeedsAccessToTheFolder(t *testing.T) {
	r := newGateRunner()
	db, l, _ := webTopicLoop(t, r)
	l.StopQueue()
	l.channels = &recChannel{}
	if err := addMembership(db, "member", "role:operator", "test"); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-time.Minute)
	pin := func(id, sender, text string) {
		t.Helper()
		at = at.Add(time.Second)
		if err := db.PutMessage(core.Message{ID: id, ChatJID: "web:demo", Sender: sender, Topic: "a", Content: text, Timestamp: at}); err != nil {
			t.Fatal(err)
		}
		if err := l.processGroupMessages("web:demo"); err != nil {
			t.Fatal(err)
		}
	}
	pin("outsider-pin", "google:outsider", "#x")
	if _, got := db.StickyState("web:demo"); got != "" {
		t.Fatalf("a sender without access pinned topic %q", got)
	}
	pin("member-pin", "member", "#x")
	if _, got := db.StickyState("web:demo"); got != "x" {
		t.Fatalf("pin = %q, want x set by a sender with access", got)
	}
}

// With a pin set, a follow-up of the pinned conversation waits behind its own
// older retry even though its row names another topic.
func TestPinnedWebFollowupWaitsBehindOlderRetry(t *testing.T) {
	r := newGateRunner()
	r.busy = map[string]bool{"a1": true}
	db, l, put := webTopicLoop(t, r)
	if err := chats.SetStickyTopic(db.Store, "web:demo", "x"); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	l.q.SetClock(func() time.Time { return now })
	put("a1", "a", "older")
	l.Enqueue("web:demo")
	r.awaitStart(t, "a1")
	awaitCond(t, "older turn did not defer", func() bool {
		tc, ok := turns.TurnContextOf(db.Store, "a1")
		return ok && tc.State == schema.TurnPendingRetry && tc.RetryCount == 1
	})
	awaitCond(t, "older turn still owns its reservation", func() bool {
		return !l.q.Group(turn.DeferredWorkPrefix + "a1").Active
	})
	put("a2", "a", "newer")
	l.Enqueue("web:demo")
	select {
	case id := <-r.started:
		t.Fatalf("%s overtook the older retry of its own conversation", id)
	case <-time.After(2 * time.Second):
	}
}

// A pinned web /stop stops the turn that ran in the pin and answers where that
// turn replied: in the pin topic.
func TestPinnedWebStopAnswersInPinTopic(t *testing.T) {
	r := newGateRunner("a1")
	db, l, put := webTopicLoop(t, r)
	dl := &recChannel{}
	l.channels = dl
	if err := chats.SetStickyTopic(db.Store, "web:demo", "x"); err != nil {
		t.Fatal(err)
	}
	put("a1", "a", "slow")
	l.Enqueue("web:demo")
	r.awaitStart(t, "a1")
	put("stop", "a", "/stop")
	l.Enqueue("web:demo")
	awaitCond(t, "the stop never reached the turn", func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return len(r.stopped) == 1
	})
	awaitCond(t, "the stop was never answered", func() bool { return len(dl.sentMsgs()) > 0 })
	for _, sent := range dl.sentMsgs() {
		if sent.threadID != "x" {
			t.Fatalf("answer %+v left the pin topic x", sent)
		}
	}
}
