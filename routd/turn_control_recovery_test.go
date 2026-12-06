package routd

import (
	"context"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	apiv1 "github.com/kronael/arizuko/routd/api/v1"
	"github.com/kronael/arizuko/routd/turn"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

// setRunID records a run on a turn whose run has not returned: the state a
// routd that stopped during the run leaves behind.
func setRunID(db *DB, turnID, runID string) error {
	return db.WriteEntities(context.Background(), nil, objstore.Write{Op: objstore.Update,
		Entity: schema.TurnContexts, Key: objstore.Key{Partition: schema.OwnerRoutd, Sort: turnID},
		Attrs: map[string]string{"run_id": runID}})
}

func providerRefusal(t *testing.T, db *DB, p *pauseProvider) turns.TurnContext {
	t.Helper()
	pauseInput(t, db, "web:a", "refused", "u", "saved", time.Now())
	msg, _ := messages.MessageByID(db.Store, "web:a", "refused")
	keys, _ := turn.MessageKeys([]core.Message{msg})
	ok, err := turns.OpenTurnContext(db.Store, "refused", "a", "", "web:a", "u", "", &turns.TurnAdmission{AttemptID: "attempt", InputLast: messages.MessageCursor(msg), InputKeys: keys})
	if err != nil || !ok {
		t.Fatalf("open: %v %v", ok, err)
	}
	if err := setRunID(db, "refused", "captured"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.srv.recordTurnResultAttempt("refused", "attempt", apiv1.TurnResult{
		Status: "error", ProviderFailure: &apiv1.ProviderFailure{Reason: "outage"},
	}); err != nil {
		t.Fatal(err)
	}
	tc, _ := turns.TurnContextOf(db.Store, "refused")
	return tc
}

func TestTurnControlPollContinuesAfterProviderRecoveryError(t *testing.T) {
	db, _, p, dl := pauseFixture(t)
	tc := providerRefusal(t, db, p)
	if err := turns.SetRunReturned(db.Store, tc.TurnID, ""); err != nil {
		t.Fatal(err)
	}
	p.stopErr = context.DeadlineExceeded
	pauseInput(t, db, "web:b", "command", "u", "/ping", time.Now())
	poller := NewLoop(db, p, LoopConfig{Channels: dl})
	var polled atomic.Int32
	setProcess(poller, func(jid string) error {
		if jid == "web:b" {
			polled.Add(1)
		}
		return nil
	})
	poller.maybeRecoverTurns(time.Now())
	poller.sweepChats(t.Context())
	for poller.q.Busy() {
		runtime.Gosched()
	}
	poller.StopQueue()
	if polled.Load() == 0 {
		t.Fatal("recovery error suppressed independent command polling")
	}
	after, _ := turns.TurnContextOf(db.Store, tc.TurnID)
	control, _, _ := turns.ReadTurnControl(t.Context(), db.Store)
	if after.State != schema.TurnRunning || control.Phase != "probe" || len(p.kills) != 1 {
		t.Fatalf("failed recovery released ownership: turn=%+v control=%+v kills=%v", after, control, p.kills)
	}
}

func TestTurnControlRefusedInputSurvivesGCBeforeRuntimeReturn(t *testing.T) {
	db, l, p, _ := pauseFixture(t)
	tc := providerRefusal(t, db, p)
	if err := db.WriteEntities(t.Context(), nil, objstore.Write{
		Op: objstore.Update, Entity: schema.TurnContexts,
		Key:   objstore.Key{Partition: schema.OwnerRoutd, Sort: tc.TurnID},
		Attrs: map[string]string{"started_at": core.TS(time.Now().Add(-24 * time.Hour))},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := turns.SweepExpiredRunning(db.Store, time.Second); err != nil {
		t.Fatal(err)
	}
	if err := l.q.Recover(true); err != nil {
		t.Fatal(err)
	}
	after, _ := turns.TurnContextOf(db.Store, tc.TurnID)
	control, _, _ := turns.ReadTurnControl(t.Context(), db.Store)
	l.q.SetClock(func() time.Time { return control.NextProbeAt })
	processPauseChat(t, l, tc.ChatJID)
	if after.State == schema.TurnExpired || len(p.kills) == 0 || len(p.runs) != 0 {
		t.Fatalf("refused input expired and replayed without reconciliation: state=%s kills=%v runs=%d",
			after.State, p.kills, len(p.runs))
	}
	if after.State != schema.TurnPendingRetry || after.RetryCount != 1 || p.kills[0] != "captured" {
		t.Fatalf("refusal recovery lost ownership: turn=%+v kills=%v", after, p.kills)
	}
}
