package routd

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/kronael/arizuko/ipc"
	"github.com/kronael/arizuko/objstore"
	apiv1 "github.com/kronael/arizuko/routd/api/v1"
	"github.com/kronael/arizuko/routd/turn"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

type callbackReadGate struct {
	objstore.Store
	mu            sync.Mutex
	blocked       bool
	read, release chan struct{}
}

func (g *callbackReadGate) Query(ctx context.Context, q objstore.Query) ([]objstore.Item, error) {
	items, err := g.Store.Query(ctx, q)
	if q.Entity == schema.TurnContexts {
		g.mu.Lock()
		first := !g.blocked
		g.blocked = true
		g.mu.Unlock()
		if first {
			close(g.read)
			<-g.release
		}
	}
	return items, err
}

func TestModelPauseStaleCallbackAcrossRebind(t *testing.T) {
	for _, status := range []string{"error", "success"} {
		t.Run(status, func(t *testing.T) {
			db, l, p, _ := pauseFixture(t)
			pauseInput(t, db, "web:a", "held", "u", "saved", time.Now())
			msgs, err := messages.NewMessagesForChat(context.Background(), db.Store, "web:a", "", 0)
			if err != nil {
				t.Fatal(err)
			}
			keys, _ := turn.MessageKeys(msgs)
			live, err := turns.OpenTurnContext(db.Store, "held", "a", "", "web:a", "u", "", &turns.TurnAdmission{AttemptID: "old", InputLast: messages.MessageCursor(msgs[0]), InputKeys: keys})
			if err != nil || !live {
				t.Fatalf("open: %v %v", live, err)
			}
			_, err = p.srv.mcpSubmitTurn("a", ipc.TurnResult{TurnID: "held", Status: "error", ProviderFailure: &apiv1.ProviderFailure{Reason: "outage"}})
			if err != nil {
				t.Fatal(err)
			}
			old, _ := turns.TurnContextOf(db.Store, "held")
			if _, err := l.q.Complete(old, runedv1.RunOutcome{Outcome: runedv1.OutcomeError}, nil, turn.Work{}); err != nil {
				t.Fatal(err)
			}
			modelPauseDue(t, l)
			p.blockAt, p.started, p.release = 1, make(chan struct{}), make(chan struct{})
			gate := &callbackReadGate{Store: db.raw(), read: make(chan struct{}), release: make(chan struct{})}
			db.setRaw(gate)
			result := ipc.TurnResult{TurnID: "held", Status: status, TimedOut: status == "success"}
			if status == "error" {
				result.ProviderFailure = &apiv1.ProviderFailure{Reason: "outage"}
			}
			fns := p.srv.buildRoutdFns(turnMCP{turnID: "held", folder: "a", attempt: "old"})
			done := make(chan error, 1)
			go func() { _, err := fns.SubmitTurn("a", result); done <- err }()
			<-gate.read
			runDone := make(chan error, 1)
			go func() { err := l.replay("held"); runDone <- err }()
			<-p.started
			close(gate.release)
			callbackErr := <-done
			tc, ok := turns.TurnContextOf(db.Store, "held")
			control, _, err := turns.ReadTurnControl(t.Context(), db.Store)
			if err != nil {
				t.Fatal(err)
			}
			recorded := db.TurnResultRecorded("a", "held")
			if _, err := p.StopFolder(t.Context(), "a", ""); err != nil {
				t.Fatal(err)
			}
			<-runDone
			if callbackErr == nil || !ok || tc.AttemptID == "old" || tc.State != schema.TurnRunning || recorded ||
				control.Phase != "probe" || control.ProbeAttemptID != tc.AttemptID {
				t.Fatalf("stale callback: err=%v context=%+v control=%+v", callbackErr, tc, control)
			}
		})
	}
}

func (s *Server) mcpSubmitTurn(_ string, result ipc.TurnResult) (ipc.TurnAck, error) {
	return s.mcpSubmitTurnAttempt(result, "")
}

func (s *Server) recordTurnResult(turnID string, result apiv1.TurnResult) (ipc.TurnAck, error) {
	return s.recordTurnResultAttempt(turnID, "", result)
}
