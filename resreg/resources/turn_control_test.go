package resources

import (
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
	"github.com/kronael/arizuko/store/turns"
)

func TestListTurnControlRows(t *testing.T) {
	s, _ := storetest.OpenRaw(t)
	if rows, err := ListTurnControl(t.Context(), s); err != nil || len(rows) != 0 {
		t.Fatalf("idle instance: rows=%+v err=%v", rows, err)
	}
	at := time.Now().UTC().Truncate(time.Second)
	breaker := turns.TurnControlState{Phase: "open", Episode: "outage", Reason: "rate_limit", NextProbeAt: at}
	if ok, err := turns.WriteTurnControl(t.Context(), s, nil, breaker); err != nil || !ok {
		t.Fatalf("open breaker: %v %v", ok, err)
	}
	for id, state := range map[string]string{"waits": schema.TurnPendingRetry, "runs": schema.TurnRunning} {
		storetest.Seed(t, s, schema.TurnContexts, objstore.Key{Partition: schema.OwnerRoutd, Sort: id}, map[string]string{
			"folder": "a", "chat_jid": "web:a", "state": state, "attempt_id": "x",
			"next_attempt_at": core.TS(at), "failure_cause": "rate_limit", "retry_count": "2",
		})
	}
	rows, err := ListTurnControl(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	want := []TurnControlRow{
		{Cause: "rate_limit", NextAttemptAt: core.TS(at)},
		{TurnID: "waits", Folder: "a", ChatJID: "web:a", Cause: "rate_limit", RetryCount: 2, NextAttemptAt: core.TS(at)},
	}
	if len(rows) != 2 || rows[0] != want[0] || rows[1] != want[1] {
		t.Fatalf("rows = %+v, want %+v", rows, want)
	}
}
