package runed

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/retry"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/runed/runstore"
	"github.com/kronael/arizuko/types"
)

func newMgr(t *testing.T, rt Runtime, max int) (*DB, *Manager) {
	t.Helper()
	db := openTestDB(t)
	cfg, folders := renderWiring(t)
	cfg.MaxAgents = max
	mgr := NewManager(db, rt, ManagerConfig{
		Cfg: cfg, Folders: folders,
	})
	return db, mgr
}

func TestManagerUsesConfiguredCap(t *testing.T) {
	for _, tc := range []struct{ input, want int }{{-1, 5}, {0, 5}, {2, 2}} {
		got := maxAgents(&core.Config{MaxAgents: tc.input})
		if got != tc.want {
			t.Errorf("cap %d: got %d, want %d", tc.input, got, tc.want)
		}
	}
}

// TestSerializationNoConcurrentDoubleSpawn: many concurrent Run for ONE idle
// folder never run two containers at once in the shared workspace — the
// steer-check + spawn-row claim are one locked critical section
// (runed/README.md § "Admission is claim or reject"). Without steer wired,
// the losers are rejected busy (no internal queue); at most one runs at a time.
func TestSerializationNoConcurrentDoubleSpawn(t *testing.T) {
	var live, peak int32
	var mu sync.Mutex
	rt := FakeRuntime{Fn: func(ctx context.Context, turn Turn) RunResult {
		n := atomic.AddInt32(&live, 1)
		mu.Lock()
		if n > peak {
			peak = n
		}
		mu.Unlock()
		time.Sleep(5 * time.Millisecond) // hold the slot to expose any overlap
		atomic.AddInt32(&live, -1)
		return RunResult{Outcome: runedv1.OutcomeOK}
	}}
	_, mgr := newMgr(t, rt, 5)

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			mgr.Run(context.Background(), runedv1.RunRequest{Packages: []string{"core"}, Folder: "demo", MessageBatch: "m"})
		})
	}
	wg.Wait()
	if peak != 1 {
		t.Fatalf("peak concurrent containers for one folder=%d want 1 (folder-exclusivity)", peak)
	}
	if c := testActiveCount(t, mgr.db); c != 0 {
		t.Fatalf("active count after drain=%d want 0", c)
	}
}

// A fresh turn waits for the active run, then starts under its own identity.
func TestFollowupWaitsForActiveRun(t *testing.T) {
	var spawns atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	rt := FakeRuntime{Fn: func(ctx context.Context, _ Turn) RunResult {
		if spawns.Add(1) == 1 {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
		return RunResult{Outcome: runedv1.OutcomeOK}
	}}
	_, mgr := newMgr(t, rt, 5)

	done := make(chan struct{})
	go func() {
		mgr.Run(t.Context(), runedv1.RunRequest{Packages: []string{"core"}, Folder: "demo", TurnID: "first", MessageBatch: "first"})
		close(done)
	}()
	<-started

	out, err := mgr.Run(t.Context(), runedv1.RunRequest{Packages: []string{"core"}, Folder: "demo", TurnID: "second", MessageBatch: "second"})
	close(release)
	<-done
	if err != nil || !out.Busy || out.RunID != "" {
		t.Fatalf("fresh turn entered the active run: out=%+v err=%v", out, err)
	}
	out, err = mgr.Run(t.Context(), runedv1.RunRequest{Packages: []string{"core"}, Folder: "demo", TurnID: "second", MessageBatch: "second"})
	if err != nil || out.Busy || out.RunID == "" || spawns.Load() != 2 {
		t.Fatalf("follow-up did not start after release: out=%+v err=%v spawns=%d", out, err, spawns.Load())
	}
}

// TestConcurrencyCap: with MaxConcurrent=2 and 3 distinct busy folders, at
// most 2 containers run at once; the 3rd is rejected busy
// (runed/README.md § "Admission is claim or reject").
func TestConcurrencyCap(t *testing.T) {
	var live, peak int32
	release := make(chan struct{})
	var mu sync.Mutex
	rt := FakeRuntime{Fn: func(ctx context.Context, turn Turn) RunResult {
		n := atomic.AddInt32(&live, 1)
		mu.Lock()
		if n > peak {
			peak = n
		}
		mu.Unlock()
		<-release
		atomic.AddInt32(&live, -1)
		return RunResult{Outcome: runedv1.OutcomeOK}
	}}
	_, mgr := newMgr(t, rt, 2)

	var wg sync.WaitGroup
	for _, f := range []string{"a", "b", "c"} {
		wg.Add(1)
		go func(folder string) {
			defer wg.Done()
			mgr.Run(context.Background(), runedv1.RunRequest{Packages: []string{"core"}, Folder: types.Folder(folder), MessageBatch: "m"})
		}(f)
	}
	// let the cap fill, then confirm the third is blocked (live never > cap).
	deadline := time.After(2 * time.Second)
	for atomic.LoadInt32(&live) < 2 {
		select {
		case <-deadline:
			t.Fatal("cap never reached 2")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	time.Sleep(50 * time.Millisecond) // window for an over-cap 3rd to (wrongly) start
	if l := atomic.LoadInt32(&live); l > 2 {
		t.Fatalf("live=%d exceeded cap 2", l)
	}
	close(release)
	wg.Wait()
	if peak > 2 {
		t.Fatalf("peak concurrency=%d exceeded cap 2", peak)
	}
}

func TestRepeatedRunFailuresKeepAdmission(t *testing.T) {
	outcome := runedv1.OutcomeError
	runs := 0
	_, mgr := newMgr(t, FakeRuntime{Fn: func(context.Context, Turn) RunResult {
		runs++
		return RunResult{Outcome: outcome}
	}}, 1)
	for i, next := range []string{runedv1.OutcomeError, runedv1.OutcomeError,
		runedv1.OutcomeError, runedv1.OutcomeError, runedv1.OutcomeOK, runedv1.OutcomeOK} {
		outcome = next
		out, err := mgr.Run(t.Context(), runedv1.RunRequest{Packages: []string{"core"}, Folder: "demo", MessageBatch: "saved"})
		if err != nil || out.Busy || out.Outcome != next || runs != i+1 || testActiveCount(t, mgr.db) != 0 {
			t.Fatalf("attempt %d: outcome=%+v runs=%d err=%v", i, out, runs, err)
		}
	}
}

// TestRunTTLBecomesTheCtxDeadline: m.runTTL is the run ceiling and it reaches
// the executor as ctx's deadline — the ONE deadline of the port (runed/README.md § "The port carries one rendered turn").
// A substrate with a timer of its own reads it from there, so nothing on the
// port carries a duration. TestManagerAppliesRunTTLDeadline covers the kill the
// elapsed deadline causes; TestDockerCtxDeadlineKills covers the substrate's
// side of honouring it.
func TestRunTTLBecomesTheCtxDeadline(t *testing.T) {
	var gotTTL atomic.Int64
	rt := FakeRuntime{Fn: func(ctx context.Context, turn Turn) RunResult {
		if dl, ok := ctx.Deadline(); ok {
			gotTTL.Store(int64(time.Until(dl)))
		}
		return RunResult{Outcome: runedv1.OutcomeOK}
	}}
	db := openTestDB(t)
	cfg, folders := renderWiring(t)
	mgr := NewManager(db, rt, ManagerConfig{
		RunTTL: 20 * time.Millisecond,
		Cfg:    cfg, Folders: folders,
	})

	gotTTL.Store(0)
	mgr.Run(context.Background(), runedv1.RunRequest{Packages: []string{"core"}, Folder: "demo", MessageBatch: "m"})
	got := time.Duration(gotTTL.Load())
	if got <= 0 || got > 20*time.Millisecond {
		t.Fatalf("ctx deadline left %s, want just under the 20ms ceiling", got)
	}
}

// TestManagerAppliesRunTTLDeadline: runed/README.md § Admission is
// claim or reject — Manager.spawn arms the RunTTL kill-deadline by wrapping
// ctx with context.WithTimeout at the shared dispatch site, not inside any
// one executor. This exercises a minimal Runtime double that does nothing
// but honor ctx.Done(), proving the
// deadline actually reaches the executor through Manager — not just that
// Turn.RunTTL carries the raw value (TestRunTTLThreadedToRuntime).
func TestManagerAppliesRunTTLDeadline(t *testing.T) {
	rt := ctxWatchingRuntime{}
	db := openTestDB(t)
	cfg, folders := renderWiring(t)
	mgr := NewManager(db, rt, ManagerConfig{
		RunTTL: 20 * time.Millisecond,
		Cfg:    cfg, Folders: folders,
	})

	out, _ := mgr.Run(context.Background(), runedv1.RunRequest{Packages: []string{"core"}, Folder: "demo", MessageBatch: "m"})
	if out.Outcome != runedv1.OutcomeError || !out.TimedOut {
		t.Fatalf("outcome=%+v, want error with timed_out (ctx deadline elapsed mid-run)", out)
	}
}

// TestTerminalOnWire: Manager.spawn copies RunResult.Terminal onto the
// pinned RunOutcome, so routd receives the retry decision, not the raw
// exit code (runed/README.md § "How a turn ends", BUGS F73).
func TestTerminalOnWire(t *testing.T) {
	rt := FakeRuntime{Fn: func(context.Context, Turn) RunResult {
		return RunResult{
			Outcome: runedv1.OutcomeError, Terminal: true,
			Error: "Container exited with code 125: pull access denied",
		}
	}}
	_, mgr := newMgr(t, rt, 5)

	out, err := mgr.Run(context.Background(), runedv1.RunRequest{Packages: []string{"core"}, Folder: "demo", MessageBatch: "m"})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if !out.Terminal {
		t.Fatalf("RunOutcome.Terminal=false want true (out=%+v)", out)
	}
}

// ctxWatchingRuntime blocks until ctx.Done(), the contract every Runtime
// keeps (end the run on ctx death), with no guest behind it — used to prove
// Manager wires the RunTTL deadline onto ctx.
type ctxWatchingRuntime struct{}

func (ctxWatchingRuntime) Run(ctx context.Context, _ Turn) RunResult {
	<-ctx.Done()
	return RunResult{Outcome: runedv1.OutcomeError, Error: ctx.Err().Error()}
}
func (ctxWatchingRuntime) Kill(string) error { return nil }

func TestKillDoesNotRelabelCompletedRun(t *testing.T) {
	db, mgr := newMgr(t, FakeRuntime{}, 5)
	_ = db.CreateSpawn(t.Context(), runstore.Spawn{RunID: "r", Folder: "demo", State: "queued"})
	_, _ = db.StartSpawn(t.Context(), "r")
	if err := db.EndSpawn(t.Context(), "r", "exited", "ok"); err != nil {
		t.Fatalf("end spawn: %v", err)
	}
	if err := mgr.Kill(t.Context(), "r"); err != nil {
		t.Fatalf("kill: %v", err)
	}
	if sp, _ := db.SpawnByRunID(t.Context(), "r"); sp.State != "exited" || sp.Outcome != "ok" {
		t.Fatalf("Kill relabeled a completed run: state=%q outcome=%q want exited/ok", sp.State, sp.Outcome)
	}
}

// TestIsolatedRunNoSessionLineage: isolated (timed-isolated:*) runs are
// one-off containers — runed must NOT persist session lineage (no session_log
// row), matching gated's `if !isolated` guards. A non-isolated run DOES record
// one (gap 4).
func TestIsolatedRunNoSessionLineage(t *testing.T) {
	rt := FakeRuntime{Fn: func(context.Context, Turn) RunResult {
		return RunResult{Outcome: runedv1.OutcomeOK}
	}}
	db, mgr := newMgr(t, rt, 5)

	out, _ := mgr.Run(context.Background(), runedv1.RunRequest{Packages: []string{"core"}, Folder: "demo", MessageBatch: "m", Isolated: true})
	if out.Outcome != runedv1.OutcomeOK {
		t.Fatalf("isolated run outcome=%q want ok", out.Outcome)
	}
	if rows, _ := db.RecentSessions(t.Context(), "demo", 10); len(rows) != 0 {
		t.Fatalf("isolated run wrote %d session_log rows, want 0 (no lineage)", len(rows))
	}

	// a NON-isolated run does record a session_log row.
	mgr.Run(context.Background(), runedv1.RunRequest{Packages: []string{"core"}, Folder: "demo", MessageBatch: "m"})
	if rows, _ := db.RecentSessions(t.Context(), "demo", 10); len(rows) != 1 {
		t.Fatalf("non-isolated run wrote %d session_log rows, want 1", len(rows))
	}
}

// TestGatewaySpawnWithoutAKeyIsRefused: a gateway instance withholds the model
// credential from the guest (spawnSecrets), so a turn with no minted virtual key
// would reach no model at all and read as a harness fault. The refusal is
// terminal — the only way here is a routd that did not mint, which a retry
// cannot repair — and nothing is started.
func TestGatewaySpawnWithoutAKeyIsRefused(t *testing.T) {
	var ran atomic.Bool
	rt := FakeRuntime{Fn: func(context.Context, Turn) RunResult {
		ran.Store(true)
		return RunResult{Outcome: runedv1.OutcomeOK}
	}}
	db := openTestDB(t)
	cfg, folders := renderWiring(t)
	cfg.ModelGatewayURL = "http://litellm:4000"
	mgr := NewManager(db, rt, ManagerConfig{
		Cfg: cfg, Folders: folders,
	})

	out, _ := mgr.Run(context.Background(), runedv1.RunRequest{Packages: []string{"core"}, Folder: "demo", MessageBatch: "m"})
	if out.Outcome != runedv1.OutcomeError || !out.Terminal {
		t.Fatalf("outcome=%q terminal=%v want a terminal error", out.Outcome, out.Terminal)
	}
	if !strings.Contains(out.Error, "no virtual key") {
		t.Errorf("error=%q — it must name the missing minted key", out.Error)
	}
	if ran.Load() {
		t.Error("the runtime ran on a turn that can reach no model")
	}
	// With the key, the same request runs.
	out, _ = mgr.Run(context.Background(), runedv1.RunRequest{Packages: []string{"core"}, Folder: "demo", MessageBatch: "m", ModelGatewayKey: "sk-virtual"})
	if out.Outcome != runedv1.OutcomeOK || !ran.Load() {
		t.Fatalf("a minted key must run: outcome=%q ran=%v", out.Outcome, ran.Load())
	}
}

// TestAgentRunWithoutARendererIsRefused: with no renderer wiring there is no
// envelope, and a guest started without one would run with no mounts and no
// prompt. The refusal is loud and terminal rather than a bare Turn.
func TestAgentRunWithoutARendererIsRefused(t *testing.T) {
	var ran atomic.Bool
	rt := FakeRuntime{Fn: func(context.Context, Turn) RunResult {
		ran.Store(true)
		return RunResult{Outcome: runedv1.OutcomeOK}
	}}
	db := openTestDB(t)
	mgr := NewManager(db, rt, ManagerConfig{})

	out, _ := mgr.Run(context.Background(), runedv1.RunRequest{Packages: []string{"core"}, Folder: "demo", MessageBatch: "m"})
	if out.Outcome != runedv1.OutcomeError || !out.Terminal {
		t.Fatalf("outcome=%q terminal=%v want a terminal error", out.Outcome, out.Terminal)
	}
	if ran.Load() {
		t.Error("the runtime ran with no envelope to deliver")
	}
}

func TestRunFailureClassification(t *testing.T) {
	for _, tc := range []struct {
		name     string
		err      error
		terminal bool
	}{
		{"unknown", errors.New("unknown"), false},
		{"unclassified errno", syscall.ENOTDIR, false},
		{"transport", fmt.Errorf("wrapped: %w", syscall.ECONNRESET), false},
		{"timeout", context.DeadlineExceeded, false},
		{"fact", &retry.Error{Failure: retry.Failure{Kind: "transient"}, Err: errors.New("crash")}, false},
		{"permanent fact", &retry.Error{Failure: retry.Failure{Kind: "permanent"}, Err: syscall.ECONNRESET}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := runFailure(context.Background(), tc.err)
			if result.Terminal != tc.terminal || result.Error != tc.err.Error() || result.Outcome != runedv1.OutcomeError {
				t.Fatalf("result = %+v", result)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if result := runFailure(ctx, syscall.ECONNRESET); !result.Terminal {
		t.Fatalf("canceled result = %+v", result)
	}
}

type captureKillRuntime struct{ handle string }

func (r *captureKillRuntime) Run(context.Context, Turn) RunResult { return RunResult{} }
func (r *captureKillRuntime) Kill(handle string) error            { r.handle = handle; return nil }

func TestKillUsesRunIDAndLegacyHandle(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprint(legacy), func(t *testing.T) {
			rt := &captureKillRuntime{}
			db, mgr := newMgr(t, rt, 5)
			if err := db.CreateSpawn(t.Context(), runstore.Spawn{RunID: "run_x", Folder: "demo", State: "queued"}); err != nil {
				t.Fatal(err)
			}
			want := "run_x"
			if legacy {
				want = "arizuko-old-demo-123-abcd"
				ok, err := db.obj.GuardedBatch(t.Context(), nil, []objstore.Write{{Op: objstore.Update, Entity: runstore.Spawns, Key: objstore.Key{Partition: "spawn", Sort: "run_x"}, Attrs: map[string]string{"container_name": want}}})
				if err != nil || !ok {
					t.Fatalf("legacy row: %v %v", ok, err)
				}
			}
			if err := mgr.Kill(t.Context(), "run_x"); err != nil {
				t.Fatal(err)
			}
			if rt.handle != want {
				t.Fatalf("kill handle=%q want %q", rt.handle, want)
			}
		})
	}
}

func TestRunUsesRunIDAsHandle(t *testing.T) {
	var handle string
	_, mgr := newMgr(t, FakeRuntime{Fn: func(_ context.Context, turn Turn) RunResult {
		handle = turn.Handle
		return RunResult{Outcome: runedv1.OutcomeOK}
	}}, 5)
	out, err := mgr.Run(t.Context(), runedv1.RunRequest{Packages: []string{"core"}, Folder: "demo", MessageBatch: "m"})
	if err != nil || handle == "" || handle != out.RunID {
		t.Fatalf("handle=%q run=%q err=%v", handle, out.RunID, err)
	}
}

// Delay only the terminal store write until the runtime's deadline passes.
type slowCleanup struct {
	objstore.Store
	turnDone <-chan struct{}
}

func (s *slowCleanup) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	for _, w := range writes {
		if w.Entity == runstore.Spawns && w.Attrs["state"] == "error" {
			select {
			case <-s.turnDone:
			case <-ctx.Done():
				return false, ctx.Err()
			}
		}
	}
	return s.Store.GuardedBatch(ctx, checks, writes)
}

func TestCleanupDoesNotTimeOutFinishedHandler(t *testing.T) {
	s := &slowCleanup{Store: openTestDB(t).Obj()}
	cfg, folders := renderWiring(t)
	rt := FakeRuntime{Fn: func(ctx context.Context, _ Turn) RunResult {
		if ctx.Err() != nil {
			t.Fatal("deadline already passed at runtime exit")
		}
		s.turnDone = ctx.Done()
		return RunResult{Outcome: runedv1.OutcomeError, Error: "handler exited 78", Terminal: true}
	}}
	mgr := NewManager(OpenOver(s), rt, ManagerConfig{Cfg: cfg, Folders: folders, RunTTL: time.Second})
	out, err := mgr.Run(t.Context(), runedv1.RunRequest{Folder: "demo", Packages: []string{"core"}})
	if err != nil || !out.Terminal || out.Error != "handler exited 78" {
		t.Fatalf("run = %+v, %v", out, err)
	}
	if out.TimedOut {
		t.Fatalf("handler exited before ceiling; outcome has terminal=%v timed_out=%v", out.Terminal, out.TimedOut)
	}
}
