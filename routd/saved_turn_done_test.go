package routd

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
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

func putRowAt(t *testing.T, db *DB, at *time.Time, jid, id, sender, text string) {
	t.Helper()
	*at = at.Add(time.Second)
	if err := db.PutMessage(core.Message{ID: id, ChatJID: jid, Sender: sender,
		Content: text, Timestamp: *at, Verb: "message"}); err != nil {
		t.Fatal(err)
	}
}

type dropAfterReplyRunner struct {
	db   *DB
	mu   sync.Mutex
	runs map[string]int
}

func (r *dropAfterReplyRunner) Run(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
	r.mu.Lock()
	r.runs[req.TurnID]++
	n := r.runs[req.TurnID]
	r.mu.Unlock()
	_ = r.db.PutMessage(core.Message{ID: "reply-" + req.TurnID + "-" + string(rune('0'+n)), ChatJID: req.ChatJID,
		Sender: "demo", BotMsg: true, FromMe: true, TurnID: req.TurnID, RoutedTo: "demo",
		Content: "the answer", Timestamp: time.Now()})
	if n == 1 {
		return runedv1.RunOutcome{}, io.ErrUnexpectedEOF
	}
	return runedv1.RunOutcome{Outcome: runedv1.OutcomeOK}, nil
}

func (r *dropAfterReplyRunner) StopFolder(context.Context, string, string) (runedv1.StopRunResponse, error) {
	return runedv1.StopRunResponse{}, nil
}

// An answered turn whose run connection dropped is done; a command before its re-feed
// must not save it as a pending turn again.
func TestCommandAfterAnsweredFailedTurnDoesNotRerunIt(t *testing.T) {
	db := memDB(t)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	doSetRoutes(t, db, []core.Route{{Match: "platform=telegram", Target: "demo"}})
	r := &dropAfterReplyRunner{db: db, runs: map[string]int{}}
	l := NewLoop(db, r, LoopConfig{})
	l.StopQueue()
	at := time.Now().Add(-time.Minute)
	putRowAt(t, db, &at, "telegram:1", "m1", "telegram:u1", "a question")
	if err := l.processGroupMessages("telegram:1"); err == nil {
		t.Fatal("the dropped run returned no error")
	}
	tc, ok := turns.TurnContextOf(db.Store, "m1")
	if !ok || tc.State != schema.TurnDone {
		t.Fatalf("setup: m1 = %+v, want a done turn", tc)
	}
	m1, _ := messages.MessageByID(db.Store, "telegram:1", "m1")
	if cur := db.GetAgentCursor("telegram:1"); cur >= messages.MessageCursor(m1) {
		t.Fatalf("setup: cursor %q already passed m1", cur)
	}
	putRowAt(t, db, &at, "telegram:1", "ping", "telegram:u1", "/ping")
	if err := l.processAndReplay("telegram:1"); err != nil {
		t.Fatal(err)
	}
	if r.runs["m1"] != 1 {
		t.Fatalf("m1 ran %d times, want 1: the answered turn ran again", r.runs["m1"])
	}
}

// A command landing while routd tears down a finished turn must not run the turn again.
func TestCommandDuringTeardownDoesNotRerunFinishedTurn(t *testing.T) {
	db := memDB(t)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	doSetRoutes(t, db, []core.Route{{Match: "platform=telegram", Target: "demo"}})
	fake, _ := newFakeGateway(t)
	revoking := make(chan struct{}, 8)
	release := make(chan struct{})
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/key/delete" {
			revoking <- struct{}{}
			<-release
		}
		fake.ServeHTTP(w, r)
	}))
	t.Cleanup(gateway.Close)
	var mu sync.Mutex
	runs := map[string]int{}
	l := NewLoop(db, runnerFn(func(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
		mu.Lock()
		runs[req.TurnID]++
		n := runs[req.TurnID]
		mu.Unlock()
		_ = db.PutMessage(core.Message{ID: "reply-" + req.TurnID + "-" + string(rune('0'+n)), ChatJID: req.ChatJID,
			Sender: "demo", BotMsg: true, FromMe: true, TurnID: req.TurnID, RoutedTo: "demo",
			Content: "the answer", Timestamp: time.Now()})
		return runedv1.RunOutcome{Outcome: runedv1.OutcomeOK}, nil
	}), LoopConfig{GroupsDir: t.TempDir(), RunTimeout: 20 * time.Minute, GatewayURL: gateway.URL, GatewayKey: "sk-master"})
	t.Cleanup(l.StopQueue)
	at := time.Now().Add(-time.Minute)

	putRowAt(t, db, &at, "telegram:1", "m1", "telegram:u1", "a question")
	l.Enqueue("telegram:1")
	select {
	case <-revoking:
	case <-time.After(awaitBudget):
		t.Fatal("m1's turn never reached its key revoke")
	}
	putRowAt(t, db, &at, "telegram:1", "ping", "telegram:u1", "/ping")
	l.Enqueue("telegram:1")
	ping, _ := messages.MessageByID(db.Store, "telegram:1", "ping")
	awaitCond(t, "the command pass never consumed /ping", func() bool {
		return db.GetAgentCursor("telegram:1") >= messages.MessageCursor(ping)
	})
	close(release)
	awaitCond(t, "the queue never went idle", func() bool { return !l.q.Busy() && l.q.ActiveCount() == 0 })
	time.Sleep(500 * time.Millisecond)
	awaitCond(t, "the queue never went idle", func() bool { return !l.q.Busy() && l.q.ActiveCount() == 0 })
	mu.Lock()
	defer mu.Unlock()
	if runs["m1"] != 1 {
		t.Fatalf("m1 ran %d times, want 1", runs["m1"])
	}
}
