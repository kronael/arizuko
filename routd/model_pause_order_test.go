package routd

import (
	"context"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/routd/turn"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

func TestModelPauseDueProbeDoesNotPostForWaitingInput(t *testing.T) {
	db, l, p, _ := pauseFixture(t, "rate_limit")
	pauseChatInFolder(t, db, "web:b", "a")
	now := time.Now()
	pauseInput(t, db, "web:a", "old", "u", "first", now)
	processPauseChat(t, l, "web:a")
	pauseInput(t, db, "web:b", "later", "v", "second", now.Add(time.Second))
	modelPauseDue(t, l)
	for range 2 {
		processPauseChat(t, l, "web:b")
	}
	rows, err := messages.MessagesSince(db.Store, "web:b", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	notices := 0
	for _, row := range rows {
		if row.Verb == "status" {
			notices++
		}
	}
	waiting, ok := turns.TurnContextOf(db.Store, "later")
	if len(p.runs) != 1 || notices != 0 || !ok || waiting.State != schema.TurnPendingRetry {
		t.Fatalf("due pause: runs=%d notices=%d later=%+v", len(p.runs), notices, waiting)
	}
}

func TestModelPauseOrderedCommandKeepsInput(t *testing.T) {
	db, l, p, _ := pauseFixture(t, "rate_limit")
	pauseChatInFolder(t, db, "web:b", "a")
	now := time.Now()
	pauseInput(t, db, "web:a", "held", "u", "saved", now)
	processPauseChat(t, l, "web:a")
	processPauseChat(t, l, "web:a")
	pauseInput(t, db, "web:b", "older", "v", "first", now.Add(time.Second))
	pauseInput(t, db, "web:a", "question", "u", "second", now.Add(2*time.Second))
	pauseInput(t, db, "web:a", "command", "u", "/new", now.Add(3*time.Second))
	processPauseChat(t, l, "web:a")
	question, ok := turns.TurnContextOf(db.Store, "question")
	if !ok || question.State != schema.TurnPendingRetry || question.RetryCount != 0 ||
		!strings.HasSuffix(db.GetAgentCursor("web:a"), "command") {
		t.Fatalf("command lost waiting input: %+v", question)
	}
	providerDue(t, l, "held")
	processPauseChat(t, l, "web:b")
	if err := l.replay("question"); err != nil {
		t.Fatal(err)
	}
	if len(p.runs) != 4 || p.runs[2].TurnID != "older" || p.runs[3].TurnID != "question" {
		t.Fatalf("ordered command lost input: %+v", p.runs)
	}
}

func TestModelPauseOrderedCommandRunsOnceAfterAllBatches(t *testing.T) {
	db, l, p, dl := pauseFixture(t)
	pauseChatInFolder(t, db, "web:b", "a")
	now := time.Now()
	pauseInput(t, db, "web:a", "first", "u", "first", now)
	pauseInput(t, db, "web:b", "second", "v", "second", now.Add(time.Second))
	if err := db.PutMessage(core.Message{ChatJID: "web:a", ID: "third", Sender: "u", Content: "third", Timestamp: now.Add(2 * time.Second), Topic: "other"}); err != nil {
		t.Fatal(err)
	}
	pauseInput(t, db, "web:a", "command", "u", "/new", now.Add(3*time.Second))
	if err := l.processGroupMessages("web:a"); err != nil {
		t.Fatal(err)
	}
	if cursor := db.GetAgentCursor("web:a"); !strings.HasSuffix(cursor, "command") || len(p.runs) != 0 {
		t.Fatalf("command waited for a launch: cursor=%q runs=%d", cursor, len(p.runs))
	}
	if err := l.replay("first"); err != nil {
		t.Fatal(err)
	}
	processPauseChat(t, l, "web:b")
	if err := l.replay("third"); err != nil {
		t.Fatal(err)
	}
	processPauseChat(t, l, "web:a")
	if len(p.runs) != 3 || p.runs[0].TurnID != "first" || p.runs[1].TurnID != "second" || p.runs[2].TurnID != "third" {
		t.Fatalf("command changed batch order: %+v", p.runs)
	}
	acks := 0
	for _, sent := range dl.sentMsgs() {
		if strings.HasPrefix(sent.idem, "ack-") {
			acks++
		}
	}
	commandCursor := messages.MessageCursor(core.Message{ID: "command", Timestamp: now.Add(3 * time.Second)})
	if acks != 1 || db.GetAgentCursor("web:a") < commandCursor {
		t.Fatalf("command acknowledgements=%d cursor=%q", acks, db.GetAgentCursor("web:a"))
	}
}

func TestModelPauseOrderedRootKeepsElevation(t *testing.T) {
	db, l, p, _ := pauseFixture(t)
	pauseChatInFolder(t, db, "web:b", "a")
	if err := addMembership(db, "u", "role:operator", "test"); err != nil {
		t.Fatal(err)
	}
	pauseInput(t, db, "web:b", "older", "v", "first", time.Now().Add(-time.Second))
	l.cmdRoot("web:a", "a", "root work", core.Message{Sender: "u"})
	rows, err := messages.NewMessagesForChat(context.Background(), db.Store, "web:a", "", 0)
	if err != nil || len(rows) != 1 {
		t.Fatalf("root input: %v %v", rows, err)
	}
	processPauseChat(t, l, "web:a")
	if _, ok := l.pendingElevation.Load(rows[0].ID); !ok {
		t.Fatal("ordering refusal consumed root elevation")
	}
	processPauseChat(t, l, "web:b")
	if err := l.replay(rows[0].ID); err != nil {
		t.Fatal(err)
	}
	if len(p.runs) != 2 || !p.runs[1].Elevated {
		t.Fatalf("root input ran without its elevation: %+v", p.runs)
	}
}

func TestModelPausePollHeldOrder(t *testing.T) {
	for _, due := range []string{"operator retry", "probe time"} {
		t.Run(due, func(t *testing.T) {
			db, setup, p, dl := pauseFixture(t, "rate_limit")
			pauseChatInFolder(t, db, "web:b", "a")
			pauseChatInFolder(t, db, "web:z", "a")
			now := time.Now().UTC()
			pauseInput(t, db, "web:a", "a0", "u", "held", now)
			processPauseChat(t, setup, "web:a")
			pauseInput(t, db, "web:a", "a1", "u", "first", now.Add(time.Second))
			pauseInput(t, db, "web:z", "b", "v", "second", now.Add(2*time.Second))
			if err := groups.PutGroupRow(db.Store, core.Group{Folder: "z"}); err != nil {
				t.Fatal(err)
			}
			if err := db.PutMessage(core.Message{ChatJID: "web:a", ID: "a3", Sender: "u", Content: "third", Timestamp: now.Add(3 * time.Second), Topic: "other"}); err != nil {
				t.Fatal(err)
			}
			pauseInput(t, db, "web:b", "c", "u", "fourth", now.Add(4*time.Second))
			l := NewLoop(db, p, LoopConfig{Channels: dl, MaxAgents: 1})
			p.srv = NewServer(db, l, dl, nil, 0, "")
			t.Cleanup(l.StopQueue)
			if due == "operator retry" {
				w := doJSON(t, p.srv.Handler(), "POST", "/v1/turn_control/retry", "", map[string]string{"turn_id": "a0"})
				if w.Code != 200 {
					t.Fatalf("retry=%d %s", w.Code, w.Body.String())
				}
			} else {
				modelPauseDue(t, l)
			}
			// Recovery and the sweep share the queue; drain each round before refeeding.
			for i := range 5 {
				l.maybeRecoverTurns(time.Now().Add(time.Duration(i) * turnsEvery))
				l.sweepChats(t.Context())
				for l.q.Busy() {
					runtime.Gosched()
				}
			}
			p.mu.Lock()
			defer p.mu.Unlock()
			got := make([]string, 0, len(p.runs)-1)
			for _, run := range p.runs[1:] {
				got = append(got, run.TurnID)
			}
			want := []string{"a0", "a1", "b", "a3", "c"}
			if len(got) != len(want) {
				t.Fatalf("admission order = %v, want %v", got, want)
			}
			for i := range want {
				if got[i] != want[i] {
					t.Fatalf("admission order = %v, want %v", got, want)
				}
			}
		})
	}
}

// BUGS L984: a0's replay holds the folder topic while web:z and then web:a
// wait for it; the drain reserves the topic for web:z first, and the older a1
// still runs before b.
func TestInputOrderDrainKeepsOlderInputFirst(t *testing.T) {
	db, setup, p, dl := pauseFixture(t)
	pauseChatInFolder(t, db, "web:z", "a")
	l := NewLoop(db, p, LoopConfig{Channels: dl, MaxAgents: 1})
	p.srv = NewServer(db, l, dl, nil, 0, "")
	t.Cleanup(l.StopQueue)
	setup.StopQueue()
	now := time.Now().UTC()
	pauseInput(t, db, "web:a", "a1", "u", "first", now)
	pauseInput(t, db, "web:z", "b", "v", "second", now.Add(time.Second))
	replayKey := turn.DeferredWorkPrefix + "a0"
	if !l.q.Reserve(replayKey, "a", "", false, "a0") {
		t.Fatal("a0 replay did not reserve the topic")
	}
	_ = l.processGroupMessages("web:z")
	_ = l.processGroupMessages("web:a")
	l.q.Release(replayKey)
	for l.q.Busy() {
		runtime.Gosched()
	}
	l.q.Tick()
	l.sweepChats(t.Context())
	for l.q.Busy() {
		runtime.Gosched()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	got := make([]string, 0, len(p.runs))
	for _, run := range p.runs {
		got = append(got, run.TurnID)
	}
	if len(got) != 2 || got[0] != "a1" || got[1] != "b" {
		t.Fatalf("admission order = %v, want [a1 b]", got)
	}
}

func TestInputOrderKeepsAdmissionAcrossRouteChange(t *testing.T) {
	db, l, _, _ := pauseFixture(t)
	now := time.Now()
	pauseInput(t, db, "web:a", "old", "u", "first", now)
	msg, _ := messages.MessageByID(db.Store, "web:a", "old")
	ok, err := turns.OpenTurnContext(db.Store, "old", "a", "", "web:a", "u", "", &turns.TurnAdmission{AttemptID: "attempt", InputLast: messages.MessageCursor(msg)})
	if err != nil || !ok {
		t.Fatalf("admit: %v %v", ok, err)
	}
	pauseChatInFolder(t, db, "web:a", "b")
	oldest, err := l.oldestModelInput("b", "web:b", "", core.Message{ID: "later", ChatJID: "web:b", Timestamp: now.Add(time.Second)})
	if err != nil || oldest.ID != "" {
		t.Fatalf("already admitted input became a blocker: %+v %v", oldest, err)
	}
}

// BUGS L920: an older input waiting for a topic that runs now cannot go first,
// so it must not hold back a younger input of a different topic.
func TestInputOrderSkipsARunningTopic(t *testing.T) {
	db, l, _, _ := pauseFixture(t)
	now := time.Now()
	pauseChatInFolder(t, db, "web:a", "b")
	if err := db.PutMessage(core.Message{ChatJID: "web:a", ID: "queued", Sender: "u", Content: "follow-up",
		Topic: "pr-1", Timestamp: now, Verb: "message"}); err != nil {
		t.Fatal(err)
	}
	later := core.Message{ID: "later", ChatJID: "web:b", Topic: "pr-2", Timestamp: now.Add(time.Second)}
	if oldest, err := l.oldestModelInput("b", "web:b", "", later); err != nil || oldest.ID != "queued" {
		t.Fatalf("an idle topic's older input does not lead: %+v %v", oldest, err)
	}
	l.q.Reserve("web:a", "b", "pr-1", false, "")
	if oldest, err := l.oldestModelInput("b", "web:b", "", later); err != nil || oldest.ID != "" {
		t.Fatalf("a running topic's queued input blocks another topic: %+v %v", oldest, err)
	}
}

func TestDeferredInputOrderWaitsForPeriodicReplay(t *testing.T) {
	logs := captureLogs(t)
	db, setup, p, dl := pauseFixture(t)
	pauseChatInFolder(t, db, "web:b", "a")
	now := time.Now()
	pauseInput(t, db, "web:b", "older", "v", "first", now)
	pauseInput(t, db, "web:a", "held", "u", "second", now.Add(time.Second))
	pauseInput(t, db, "web:a", "command", "u", "/new", now.Add(2*time.Second))
	processPauseChat(t, setup, "web:a")
	l := NewLoop(db, p, LoopConfig{Channels: dl, MaxAgents: 1})
	p.srv = NewServer(db, l, dl, nil, 0, "")
	t.Cleanup(l.StopQueue)
	for i := range 5 {
		l.maybeRecoverTurns(now.Add(time.Duration(i) * turnsEvery))
		for l.q.Busy() {
			runtime.Gosched()
		}
	}
	tc, ok := turns.TurnContextOf(db.Store, "held")
	if !ok || tc.State != schema.TurnPendingRetry || len(p.runs) != 0 {
		t.Fatalf("held turn: %+v runs=%d", tc, len(p.runs))
	}
	if strings.Contains(logs.String(), "level=ERROR") || strings.Contains(logs.String(), "Automatic retries stopped") {
		t.Fatalf("held turn logged failure: %s", logs.String())
	}
	processPauseChat(t, l, "web:b")
	l.maybeRecoverTurns(now.Add(5 * turnsEvery))
	for l.q.Busy() {
		runtime.Gosched()
	}
	if len(p.runs) != 2 || p.runs[0].TurnID != "older" || p.runs[1].TurnID != "held" {
		t.Fatalf("runs = %+v", p.runs)
	}
}
