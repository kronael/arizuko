package runed

import (
	"context"
	"maps"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kronael/arizuko/objstore"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/runed/runstore"
)

type pausedStartStore struct {
	mu      sync.Mutex
	attrs   map[string]string
	key     objstore.Key
	started chan struct{}
	resume  chan struct{}
}

func (s *pausedStartStore) Query(_ context.Context, q objstore.Query) ([]objstore.Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.attrs) == 0 || q.Entity != runstore.Spawns {
		return nil, nil
	}
	return []objstore.Item{{Key: s.key, Attrs: maps.Clone(s.attrs)}}, nil
}

func (s *pausedStartStore) GuardedBatch(_ context.Context, _ []objstore.Check, writes []objstore.Write) (bool, error) {
	s.mu.Lock()
	pause := false
	for _, w := range writes {
		if w.Entity == runstore.SessionLog && w.Op == objstore.Put {
			pause = true
		}
		if w.Entity != runstore.Spawns {
			continue
		}
		if s.attrs == nil {
			s.attrs = make(map[string]string)
		}
		s.key = w.Key
		if w.Attrs["state"] == "exited" || w.Attrs["state"] == "error" {
			if s.attrs["state"] == "killed" {
				continue
			}
		}
		maps.Copy(s.attrs, w.Attrs)
	}
	s.mu.Unlock()
	if pause {
		close(s.started)
		<-s.resume
	}
	return true, nil
}

func TestKillBeforeRuntimeStart(t *testing.T) {
	store := &pausedStartStore{started: make(chan struct{}), resume: make(chan struct{})}
	var starts atomic.Int32
	cfg, folders := renderWiring(t)
	runtime := FakeRuntime{Fn: func(context.Context, Turn) RunResult {
		starts.Add(1)
		return RunResult{Outcome: runedv1.OutcomeOK}
	}}
	manager := NewManager(OpenOver(store), runtime, ManagerConfig{Cfg: cfg, Folders: folders})
	req := runedv1.RunRequest{Folder: "demo", Packages: []string{"core"}}
	claim, _, ok, err := manager.admit(t.Context(), req, runstore.KindAgent)
	if err != nil || !ok {
		t.Fatalf("admit: ok=%v err=%v", ok, err)
	}
	done := make(chan runedv1.RunOutcome, 1)
	go func() { done <- manager.spawn(req, claim, runstore.KindAgent) }()
	<-store.started
	err = manager.Kill(t.Context(), claim.runID)
	close(store.resume)
	if out, want := <-done, (runedv1.RunOutcome{RunID: claim.runID}); !reflect.DeepEqual(out, want) {
		t.Errorf("killed run outcome = %+v, want %+v", out, want)
	}
	if err != nil {
		t.Fatalf("kill: %v", err)
	}
	if n := starts.Load(); n != 0 {
		t.Errorf("runtime starts = %d, want 0", n)
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if got := store.attrs["state"]; got != "killed" {
		t.Errorf("state = %q, want killed", got)
	}
}
