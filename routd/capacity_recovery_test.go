package routd

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/routd/turn"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

func TestBusyRejectsNewerAttempt(t *testing.T) {
	db, loop, _ := recLoop(t)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	msg := core.Message{ID: "input", ChatJID: "web:demo", Sender: "u", Content: "question", Timestamp: time.Now()}
	if err := db.PutMessage(msg); err != nil {
		t.Fatal(err)
	}
	keys, err := turn.MessageKeys([]core.Message{msg})
	if err != nil {
		t.Fatal(err)
	}
	loop.runner = runnerFn(func(_ context.Context, _ runedv1.RunRequest) (runedv1.RunOutcome, error) {
		ok, err := turns.OpenTurnContext(db.Store, msg.ID, "demo", "", msg.ChatJID, msg.Sender, "", &turns.TurnAdmission{AttemptID: "newer", InputLast: messages.MessageCursor(msg), InputKeys: keys})
		if err != nil || !ok {
			t.Fatalf("replace attempt: %v %v", ok, err)
		}
		return runedv1.RunOutcome{Busy: true}, nil
	})
	_, err = loop.runTurn("demo", "", msg.ChatJID, msg.ID, false, []core.Message{msg}, nil)
	if !errors.Is(err, schema.ErrRefused) {
		t.Fatalf("stale Busy: %v", err)
	}
	tc, ok, err := turns.ReadTurnContext(t.Context(), db.Store, msg.ID)
	if err != nil || !ok || tc.State != schema.TurnRunning || tc.AttemptID != "newer" || tc.RunReturned || !tc.NextAttemptAt.IsZero() || db.GetAgentCursor(msg.ChatJID) != "" {
		t.Fatalf("newer attempt changed: %+v, exists=%v, err=%v", tc, ok, err)
	}
}

func TestDeferredProbeRestartRearmsWithoutKill(t *testing.T) {
	db, loop, runner, _ := pauseFixture(t)
	jid := "web:a"
	pauseInput(t, db, jid, "input", "u", "question", time.Now())
	runner.busy = true
	processPauseChat(t, loop, jid)
	tc, ok, err := turns.ReadTurnContext(t.Context(), db.Store, "input")
	if err != nil || !ok || tc.State != schema.TurnPendingRetry {
		t.Fatalf("wait: %+v, %v", tc, err)
	}
	probe := turns.TurnControlState{Phase: "probe", Episode: "episode", ProbeTurnID: tc.TurnID, ProbeAttemptID: tc.AttemptID, NextProbeAt: tc.NextAttemptAt}
	before, exists, err := turns.ReadTurnControl(t.Context(), db.Store)
	if err != nil || exists {
		t.Fatalf("busy opened turn control: %+v exists=%v err=%v", before, exists, err)
	}
	if ok, err := turns.WriteTurnControl(t.Context(), db.Store, nil, probe); err != nil || !ok {
		t.Fatalf("probe: %v %v", ok, err)
	}
	if err := loop.q.Recover(true); err != nil {
		t.Fatal(err)
	}
	after, exists, err := turns.ReadTurnControl(t.Context(), db.Store)
	current, ok, readErr := turns.ReadTurnContext(t.Context(), db.Store, tc.TurnID)
	if err != nil || !exists || after.Phase != "open" || after.ProbeAttemptID != "" || after.ProbeTurnID != tc.TurnID || after.Episode != probe.Episode || !after.NextProbeAt.Equal(probe.NextProbeAt) || readErr != nil || !ok || current.State != schema.TurnPendingRetry || current.AttemptID != tc.AttemptID || current.RetryCount != tc.RetryCount || !current.NextAttemptAt.Equal(tc.NextAttemptAt) || len(runner.kills) != 0 || runner.stops != 0 {
		t.Fatalf("restart: control=%+v turn=%+v kills=%v stops=%d errors=%v/%v", after, current, runner.kills, runner.stops, err, readErr)
	}
}
