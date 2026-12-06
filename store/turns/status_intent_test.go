package turns

import (
	"testing"

	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store/schema"
)

func TestStatusIntentFenced(t *testing.T) {
	s := openTurnEntities(t)
	if ok, err := OpenTurnContext(s, "status-turn", "demo", "", "web:demo", "u", "", nil); err != nil || !ok {
		t.Fatalf("open %v %v", ok, err)
	}
	tc, _ := TurnContextOf(s, "status-turn")
	tc.FailureCause = "Server storage is full"
	if ok, err := FinishControlledTurn(t.Context(), s, tc, nil, nil); err != nil || !ok {
		t.Fatalf("finish %v %v", ok, err)
	}
	current, _ := TurnContextOf(s, tc.TurnID)
	if current.StatusOwed != "final" || current.FailureCause != tc.FailureCause {
		t.Fatalf("lost final intent: %+v", current)
	}
	for _, field := range []string{"attempt", "phase", "state", "count"} {
		stale := current
		switch field {
		case "attempt":
			stale.AttemptID = "old"
		case "phase":
			stale.StatusOwed = "waiting"
		case "state":
			stale.State = schema.TurnRunning
		case "count":
			stale.RetryCount = 1
		}
		if err := AcknowledgeTurnStatus(t.Context(), s, stale); err != nil {
			t.Fatal(err)
		}
		got, _ := TurnContextOf(s, tc.TurnID)
		if got.StatusOwed != "final" {
			t.Fatalf("stale %s cleared final intent", field)
		}
	}
	if err := AcknowledgeTurnStatus(t.Context(), s, current); err != nil {
		t.Fatal(err)
	}
	got, _ := TurnContextOf(s, tc.TurnID)
	if got.StatusOwed != "" {
		t.Fatalf("intent not acknowledged: %+v", got)
	}
}

func TestStatusFinalIntentWinsCompletion(t *testing.T) {
	s := openTurnEntities(t)
	if ok, err := OpenTurnContext(s, "final-turn", "demo", "", "web:demo", "u", "", nil); err != nil || !ok {
		t.Fatalf("open %v %v", ok, err)
	}
	running, _ := TurnContextOf(s, "final-turn")
	if ok, err := FinishControlledTurn(t.Context(), s, running, nil, nil); err != nil || !ok {
		t.Fatalf("finish %v %v", ok, err)
	}
	stale, _ := TurnContextOf(s, "final-turn")
	current := stale
	current.FailureCause = "Agent stopped unexpectedly"
	if ok, err := RecordControlledStatus(t.Context(), s, current, nil, TurnControlState{Phase: "open", Episode: "failure"}); err != nil || !ok {
		t.Fatalf("failure %v %v", ok, err)
	}
	if ok, err := FinishTurnStatus(t.Context(), s, stale); err != nil || ok {
		t.Fatalf("stale cleanup replaced final: %v %v", ok, err)
	}
	current, _ = TurnContextOf(s, stale.TurnID)
	for _, field := range []string{"attempt", "state"} {
		old := current
		if field == "attempt" {
			old.AttemptID = "old"
		} else {
			old.State = schema.TurnRunning
		}
		if ok, err := FinishTurnStatus(t.Context(), s, old); err != nil || ok {
			t.Fatalf("stale completion %s accepted: %v %v", field, ok, err)
		}
	}
	if ok, err := FinishTurnStatus(t.Context(), s, current); err != nil || !ok {
		t.Fatalf("completion %v %v", ok, err)
	}
	current, _ = TurnContextOf(s, stale.TurnID)
	if current.StatusOwed != "final" {
		t.Fatalf("completion cleared failure intent: %+v", current)
	}
}

func TestFinishTurnStatusClosesLegacyRowWithoutAttempt(t *testing.T) {
	s := openTurnEntities(t)
	if ok, err := OpenTurnContext(s, "legacy-turn", "demo", "", "web:demo", "u", "", nil); err != nil || !ok {
		t.Fatalf("open %v %v", ok, err)
	}
	if err := SetTurnState(s, "legacy-turn", schema.TurnPendingRetry); err != nil {
		t.Fatal(err)
	}
	key, err := schema.TurnKey("legacy-turn")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := s.TryWriteEntities(t.Context(), nil, objstore.Write{Op: objstore.Update, Entity: schema.TurnContexts, Key: key, Remove: []string{"attempt_id"}}); err != nil || !ok {
		t.Fatalf("drop attempt %v %v", ok, err)
	}
	tc, _ := TurnContextOf(s, "legacy-turn")
	if tc.AttemptID != "" {
		t.Fatalf("fixture has an attempt: %q", tc.AttemptID)
	}
	if ok, err := FinishTurnStatus(t.Context(), s, tc); err != nil || !ok {
		t.Fatalf("legacy finish %v %v", ok, err)
	}
	got, _ := TurnContextOf(s, "legacy-turn")
	if got.State != schema.TurnDone {
		t.Fatalf("legacy turn left %s", got.State)
	}
}
