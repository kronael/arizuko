package runed

import (
	"context"
	"errors"
	"testing"

	"github.com/kronael/arizuko/objstore"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/runed/runstore"
)

type failingRunEnd struct {
	objstore.Store
	runID    string
	failures int
}

func (s *failingRunEnd) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	for _, w := range writes {
		if w.Entity != runstore.Spawns || w.Attrs["state"] != "exited" {
			continue
		}
		if s.runID == "" {
			s.runID = w.Key.Sort
		}
		if w.Key.Sort == s.runID && s.failures > 0 {
			s.failures--
			return false, errors.New("injected EndSpawn failure")
		}
	}
	return s.Store.GuardedBatch(ctx, checks, writes)
}

// The end of a run fails to be written twice: the same topic is admitted under
// a cap of one anyway, and the row ends once the store accepts the write.
func TestFailedRunEndIsRetriedAndHoldsNoSlot(t *testing.T) {
	db := openTestDB(t)
	cfg, folders := renderWiring(t)
	cfg.MaxAgents = 1
	m := NewManager(OpenOver(&failingRunEnd{Store: db.Obj(), failures: 2}), FakeRuntime{},
		ManagerConfig{Cfg: cfg, Folders: folders})
	req := runedv1.RunRequest{Folder: "demo", Packages: []string{"core"}}

	var runIDs []string
	for range 3 {
		out, err := m.Run(t.Context(), req)
		if err != nil || out.Busy {
			t.Fatalf("run %d: busy=%t err=%v", len(runIDs)+1, out.Busy, err)
		}
		runIDs = append(runIDs, out.RunID)
	}

	first, err := db.SpawnByRunID(t.Context(), runIDs[0])
	if err != nil {
		t.Fatal(err)
	}
	if first.State != "exited" || first.Outcome != runedv1.OutcomeOK {
		t.Errorf("first run state=%q outcome=%q, want exited ok", first.State, first.Outcome)
	}
}

// With no further run, the timer's own pass writes the end the store refused.
func TestFailedRunEndSettlesWithoutAnotherRun(t *testing.T) {
	db := openTestDB(t)
	cfg, folders := renderWiring(t)
	m := NewManager(OpenOver(&failingRunEnd{Store: db.Obj(), failures: 1}), FakeRuntime{},
		ManagerConfig{Cfg: cfg, Folders: folders})
	out, err := m.Run(t.Context(), runedv1.RunRequest{Folder: "demo", Packages: []string{"core"}})
	if err != nil || out.Busy {
		t.Fatalf("busy=%t err=%v", out.Busy, err)
	}
	state := func() string {
		t.Helper()
		sp, err := db.SpawnByRunID(t.Context(), out.RunID)
		if err != nil {
			t.Fatal(err)
		}
		return sp.State
	}
	if got := state(); got == "exited" {
		t.Fatal("the store accepted the end; the test proves nothing")
	}
	m.settleEnds()
	if got := state(); got != "exited" || len(m.unrecorded) != 0 {
		t.Errorf("state=%q with %d ends left, want exited and none", got, len(m.unrecorded))
	}
}
