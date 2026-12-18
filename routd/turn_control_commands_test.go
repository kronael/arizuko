package routd

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/routd/turn"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

func TestTurnControlCommandsWhileActive(t *testing.T) {
	db, l, _ := recLoop(t)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	if err := addMembership(db, "u", "role:operator", "test"); err != nil {
		t.Fatal(err)
	}
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	runner := &recoveryRunner{run: runnerFn(func(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
		if _, err := turns.RecordTurnResult(db.Store, "demo", req.TurnID, "", "success", "", turns.TurnUsage{}); err != nil {
			t.Error(err)
		}
		l.q.FinishTurn(nil, req.TurnID, turn.EndDone)
		close(entered)
		<-release
		return runedv1.RunOutcome{Outcome: runedv1.OutcomeError}, nil
	})}
	l.runner = runner
	l.q = turn.New(turn.Config{MaxConcurrent: 1}, db.Store, loopHost{l})
	var doneOnce sync.Once
	setProcess(l, func(jid string) error {
		err := l.processGroupMessages(jid)
		doneOnce.Do(func() { close(done) })
		return err
	})
	dl := &recChannel{}
	l.channels = dl
	base := time.Now().Add(-time.Minute)
	put := func(id, text string, offset time.Duration) {
		t.Helper()
		if err := db.PutMessage(core.Message{ID: id, ChatJID: "web:demo", Sender: "u",
			Content: text, Timestamp: base.Add(offset)}); err != nil {
			t.Fatal(err)
		}
	}
	put("active", "question", 0)
	l.Enqueue("web:demo")
	<-entered
	put("fresh", "next question", time.Second)
	put("ping", "/ping", 2*time.Second)
	l.Enqueue("web:demo")
	awaitCond(t, "command waited for active execution", func() bool {
		fresh, ok := turns.TurnContextOf(db.Store, "fresh")
		return ok && fresh.State == schema.TurnPendingRetry && fresh.RetryCount == 0 &&
			len(dl.sentMsgs()) == 1 && l.q.ActiveCount() == 1
	})
	put("topic", "#next", 3*time.Second)
	l.Enqueue("web:demo")
	awaitCond(t, "navigation command waited for active execution", func() bool {
		_, topic := db.StickyState("web:demo")
		return topic == "next" && len(dl.sentMsgs()) == 2
	})
	if err := chats.SetStickyTopic(db.Store, "web:demo", ""); err != nil {
		t.Fatal(err)
	}
	l.cmdStop("web:demo", "demo", core.Message{})
	closed, _ := turns.TurnContextOf(db.Store, "active")
	if !closed.RunReturned || runner.killed != "demo" || l.q.ActiveCount() != 1 {
		t.Error("stop did not close the submitted attempt before kill")
	}
	cursor := db.GetAgentCursor("web:demo")
	// The rows enqueued during the run would take a second pass; this body
	// asserts the first pass's completion alone.
	l.StopQueue()
	close(release)
	<-done
	if db.GetAgentCursor("web:demo") != cursor {
		t.Fatal("active completion rewound command cursor")
	}
	control, exists, err := turns.ReadTurnControl(t.Context(), db.Store)
	if err != nil || (exists && control.Phase != "closed") {
		t.Fatalf("intentional stop opened breaker: %+v %v", control, err)
	}
}

type cancelObserver struct {
	recRunner
	db       *DB
	turnID   string
	canceled bool
}

func (r *cancelObserver) StopFolder(_ context.Context, _, _ string) (runedv1.StopRunResponse, error) {
	tc, ok := turns.TurnContextOf(r.db.Store, r.turnID)
	control, _, err := turns.ReadTurnControl(context.Background(), r.db.Store)
	r.canceled = ok && tc.State == schema.TurnDone && tc.RunReturned && control.ProbeTurnID == ""
	return runedv1.StopRunResponse{Killed: true}, err
}

func TestTurnControlCancelBeforeKill(t *testing.T) {
	db, l, _, tc, _ := deferredFixture(t)
	now := tc.NextAttemptAt
	l.q.SetClock(func() time.Time { return now })
	l.runner = runnerFn(func(context.Context, runedv1.RunRequest) (runedv1.RunOutcome, error) {
		return runedv1.RunOutcome{Outcome: runedv1.OutcomeError}, nil
	})
	if err := l.replay(tc.TurnID); err != nil {
		t.Fatal(err)
	}
	before, _, _ := turns.ReadTurnControl(t.Context(), db.Store)
	r := &cancelObserver{db: db, turnID: tc.TurnID}
	l.runner = r
	l.cmdStop(tc.ReturnTo, tc.Folder, core.Message{Topic: tc.Topic})
	if !r.canceled {
		t.Fatal("kill preceded deferred cancellation")
	}
	canceled, _ := turns.TurnContextOf(db.Store, tc.TurnID)
	if _, err := l.q.Complete(canceled, runedv1.RunOutcome{Outcome: runedv1.OutcomeError}, nil, turn.Work{}); err != nil {
		t.Fatal(err)
	}
	after, _, _ := turns.ReadTurnControl(t.Context(), db.Store)
	if !after.NextProbeAt.Equal(before.NextProbeAt) || after.ProbeTurnID != "" {
		t.Fatalf("cancel changed cooldown or retained ownership: %+v", after)
	}
	now = before.NextProbeAt
	if err := l.replay(tc.TurnID); err != nil || len(r.runs) != 0 {
		t.Fatalf("canceled turn replayed: %v", err)
	}
}
