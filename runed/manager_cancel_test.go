package runed

import (
	"context"
	"maps"
	"testing"

	"github.com/kronael/arizuko/objstore"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/runed/runstore"
)

type cancelStore struct {
	spawn, session   map[string]string
	cleanupDeadlines int
}

func (s *cancelStore) Query(ctx context.Context, q objstore.Query) ([]objstore.Item, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if q.Entity == runstore.Spawns && len(s.spawn) != 0 {
		return []objstore.Item{{Key: objstore.Key{Partition: q.Partition, Sort: q.Key.Value}, Attrs: maps.Clone(s.spawn)}}, nil
	}
	return nil, nil
}

func (s *cancelStore) GuardedBatch(ctx context.Context, _ []objstore.Check, writes []objstore.Write) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	for _, write := range writes {
		if write.Attrs["state"] == "error" || write.Attrs["ended_at"] != "" && write.Entity == runstore.SessionLog {
			if _, ok := ctx.Deadline(); ok {
				s.cleanupDeadlines++
			}
		}
		switch write.Entity {
		case runstore.Spawns:
			maps.Copy(s.spawn, write.Attrs)
		case runstore.SessionLog:
			maps.Copy(s.session, write.Attrs)
		}
	}
	return true, nil
}

func TestCanceledCallerClosesRunAndSession(t *testing.T) {
	store := &cancelStore{spawn: map[string]string{}, session: map[string]string{}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cfg, folders := renderWiring(t)
	manager := NewManager(OpenOver(store), FakeRuntime{Fn: func(context.Context, Turn) RunResult {
		cancel()
		return RunResult{Outcome: runedv1.OutcomeError, Error: "caller canceled"}
	}}, ManagerConfig{Cfg: cfg, Folders: folders})
	req := runedv1.RunRequest{Folder: "demo", Packages: []string{"core"}}
	if _, err := manager.Run(ctx, req); err != nil {
		t.Fatal(err)
	}
	if store.cleanupDeadlines != 2 {
		t.Errorf("bounded cleanup writes = %d, want 2", store.cleanupDeadlines)
	}
	if got := store.spawn["state"]; got != "error" {
		t.Errorf("spawn state = %q, want error", got)
	}
	if store.session["ended_at"] == "" || store.session["result"] != "error" || store.session["message_count"] != "0" {
		t.Errorf("session not closed: %v", store.session)
	}
}

func TestCanceledCallerBeforeStartReleasesClaim(t *testing.T) {
	store := &cancelStore{spawn: map[string]string{}, session: map[string]string{}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	manager := NewManager(OpenOver(store), FakeRuntime{}, ManagerConfig{})
	req := runedv1.RunRequest{Folder: "demo", Isolated: true}
	c, _, ok, err := manager.admit(ctx, req, runstore.KindAgent)
	if err != nil || !ok {
		t.Fatalf("admit: ok=%v err=%v", ok, err)
	}
	cancel()
	out := manager.spawn(req, c, runstore.KindAgent)
	if !out.Busy || store.spawn["state"] == "queued" || store.cleanupDeadlines != 1 {
		t.Fatalf("out=%+v spawn=%v deadlines=%d", out, store.spawn, store.cleanupDeadlines)
	}
}
