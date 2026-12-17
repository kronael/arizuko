package routd

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

// gateRunner blocks every Run on its turn's gate until the test opens it or a
// stop does, and records what started and what was stopped.
type gateRunner struct {
	mu      sync.Mutex
	gates   map[string]chan struct{}
	started chan string
	stopped []string
	busy    map[string]bool
}

func newGateRunner(turnIDs ...string) *gateRunner {
	r := &gateRunner{gates: map[string]chan struct{}{}, started: make(chan string, 16)}
	for _, id := range turnIDs {
		r.gates[id] = make(chan struct{})
	}
	return r
}

func (r *gateRunner) open(turnID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if g := r.gates[turnID]; g != nil {
		close(g)
		r.gates[turnID] = nil
	}
}

func (r *gateRunner) Run(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
	r.mu.Lock()
	g := r.gates[req.TurnID]
	r.mu.Unlock()
	r.started <- req.TurnID
	if r.busy[req.TurnID] {
		return runedv1.RunOutcome{Busy: true}, nil
	}
	if g != nil {
		<-g
	}
	return runedv1.RunOutcome{RunID: "r-" + req.TurnID, Outcome: runedv1.OutcomeOK}, nil
}

func (r *gateRunner) StopFolder(_ context.Context, _, turnID string) (runedv1.StopRunResponse, error) {
	r.mu.Lock()
	r.stopped = append(r.stopped, turnID)
	r.mu.Unlock()
	r.open(turnID)
	return runedv1.StopRunResponse{Killed: true}, nil
}

func (r *gateRunner) awaitStart(t *testing.T, turnID string) {
	t.Helper()
	select {
	case got := <-r.started:
		if got != turnID {
			t.Fatalf("started %q, want %q", got, turnID)
		}
	case <-time.After(awaitBudget):
		t.Fatalf("turn %q never started", turnID)
	}
}

func (r *gateRunner) next(t *testing.T) string {
	t.Helper()
	select {
	case got := <-r.started:
		return got
	case <-time.After(5 * time.Second):
		t.Fatal("expected a turn to start")
		return ""
	}
}

func (r *gateRunner) noStart(t *testing.T, what string) {
	t.Helper()
	select {
	case got := <-r.started:
		t.Fatalf("%s: turn %q started", what, got)
	case <-time.After(200 * time.Millisecond):
	}
}

func webTopicLoop(t *testing.T, r Runner) (*DB, *Loop, func(id, topic, text string)) {
	t.Helper()
	db := memDB(t)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	l := NewLoop(db, r, LoopConfig{})
	t.Cleanup(l.StopQueue)
	at := time.Now().Add(-time.Minute)
	put := func(id, topic, text string) {
		t.Helper()
		at = at.Add(time.Second)
		if err := db.PutMessage(core.Message{ID: id, ChatJID: "web:demo", Sender: "u",
			Topic: topic, Content: text, Timestamp: at}); err != nil {
			t.Fatal(err)
		}
	}
	return db, l, put
}

func awaitCursor(t *testing.T, db *DB, msg core.Message) {
	t.Helper()
	awaitCond(t, "the agent cursor never reached "+msg.ID, func() bool {
		return db.GetAgentCursor("web:demo") >= messages.MessageCursor(msg)
	})
}

// Two conversations of one folder share the chat web:<folder>: B's turn starts
// while A's Run is still blocked.
func TestWebTopicsRunConcurrently(t *testing.T) {
	r := newGateRunner("a1", "b1")
	db, l, put := webTopicLoop(t, r)
	put("a1", "a", "slow question")
	put("b1", "b", "quick question")
	l.Enqueue("web:demo")
	first := r.next(t)
	second := r.next(t)
	if first+second != "a1b1" && first+second != "b1a1" {
		t.Fatalf("started %q and %q, want a1 and b1", first, second)
	}
	r.open("b1")
	r.open("a1")
	awaitCond(t, "both turns finish", func() bool {
		a, aok := turns.TurnContextOf(db.Store, "a1")
		b, bok := turns.TurnContextOf(db.Store, "b1")
		return aok && bok && a.State == schema.TurnDone && b.State == schema.TurnDone
	})
	last, _ := messages.MessageByID(db.Store, "web:demo", "b1")
	awaitCursor(t, db, last)
}

// A second message in a conversation whose turn is running waits for that turn.
func TestWebBusyTopicWaits(t *testing.T) {
	r := newGateRunner("a1", "a2", "b1")
	db, l, put := webTopicLoop(t, r)
	put("a1", "a", "first")
	l.Enqueue("web:demo")
	r.awaitStart(t, "a1")
	put("a2", "a", "second")
	l.Enqueue("web:demo")
	r.noStart(t, "a2 ran beside a1 in one topic")
	put("b1", "b", "other conversation")
	l.Enqueue("web:demo")
	r.awaitStart(t, "b1")
	r.open("b1")
	r.open("a1")
	r.awaitStart(t, "a2")
	r.open("a2")
	last, _ := messages.MessageByID(db.Store, "web:demo", "b1")
	awaitCursor(t, db, last)
}

// /stop in conversation A stops A's turn and leaves B's running.
func TestWebStopStopsOneConversation(t *testing.T) {
	r := newGateRunner("a1", "b1")
	db, l, put := webTopicLoop(t, r)
	put("a1", "a", "slow question")
	put("b1", "b", "other question")
	l.Enqueue("web:demo")
	r.next(t)
	r.next(t)
	put("stop", "a", "/stop")
	l.Enqueue("web:demo")
	awaitCond(t, "StopFolder never ran", func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return len(r.stopped) > 0
	})
	r.mu.Lock()
	stopped := append([]string(nil), r.stopped...)
	r.mu.Unlock()
	if len(stopped) != 1 || stopped[0] != "a1" {
		t.Fatalf("StopFolder turn ids = %v, want [a1]", stopped)
	}
	b, ok := turns.TurnContextOf(db.Store, "b1")
	if !ok || b.State == schema.TurnDone {
		t.Fatalf("b1 was stopped with a1: %+v", b)
	}
	r.open("b1")
}

// processAndReplay is processGroupMessages for a web chat in a test with the
// queue stopped: the turns this call saved run in order, the way the queue runs
// them.
func (l *Loop) processAndReplay(jid string) error {
	before := map[string]bool{}
	pending := func() ([]turns.TurnContext, error) {
		return turns.DeferredTurns(context.Background(), l.db.Store, time.Now().Add(24*time.Hour))
	}
	prior, err := pending()
	if err != nil {
		return err
	}
	for _, tc := range prior {
		before[tc.TurnID] = true
	}
	if err := l.processGroupMessages(jid); err != nil {
		return err
	}
	saved, err := pending()
	if err != nil {
		return err
	}
	for _, tc := range saved {
		if tc.ChatJID != jid || before[tc.TurnID] {
			continue
		}
		if err := l.replay(tc.TurnID); err != nil {
			return err
		}
	}
	return nil
}
