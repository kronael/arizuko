package runed

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/runed/runstore"
	"github.com/kronael/arizuko/types"
)

const interactiveFolder = "demo"

func interactiveReq(topic string) runedv1.RunRequest {
	return runedv1.RunRequest{
		Packages: []string{"core"}, Folder: interactiveFolder, Topic: topic,
		MessageBatch: "hi", Interactive: true,
	}
}

func agentReq(topic string) runedv1.RunRequest {
	req := interactiveReq(topic)
	req.Interactive = false
	return req
}

func okRuntime() FakeRuntime {
	return FakeRuntime{Fn: func(context.Context, Turn) RunResult {
		return RunResult{Outcome: runedv1.OutcomeOK}
	}}
}

func seedLive(t *testing.T, db *DB, runID, kind, topic string) {
	t.Helper()
	err := db.CreateSpawn(t.Context(), runstore.Spawn{
		RunID: runID, Folder: interactiveFolder, Topic: topic, Kind: kind, State: "running",
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestInteractiveAdmissionTable(t *testing.T) {
	cells := []struct {
		ask, live string
		sameTopic bool
		busy      bool
	}{
		{"agent turn", runstore.KindAgent, false, false},
		{"agent turn", runstore.KindAgent, true, true},
		{"agent turn", KindHold, false, true},
		{"agent turn", runstore.KindInteractive, false, true},
		{"hold", runstore.KindAgent, false, true},
		{"hold", KindHold, false, true},
		{"hold", runstore.KindInteractive, false, true},
		{"interactive", runstore.KindAgent, false, true},
		{"interactive", runstore.KindAgent, true, true},
		{"interactive", KindHold, false, true},
		{"interactive", runstore.KindInteractive, false, true},
	}
	for _, c := range cells {
		t.Run(fmt.Sprintf("%s vs %s same topic %v", c.ask, c.live, c.sameTopic), func(t *testing.T) {
			db, mgr := newHoldMgr(t, okRuntime(), 5, time.Minute)
			seedLive(t, db, "run_live", c.live, "t")
			topic := "u"
			if c.sameTopic {
				topic = "t"
			}
			var busy bool
			var err error
			switch c.ask {
			case "agent turn":
				var out runedv1.RunOutcome
				out, err = mgr.Run(t.Context(), agentReq(topic))
				busy = out.Busy
			case "interactive":
				var out runedv1.RunOutcome
				out, err = mgr.Run(t.Context(), interactiveReq(topic))
				busy = out.Busy
			case "hold":
				var out runedv1.HoldOutcome
				out, err = mgr.Hold(t.Context(), types.Folder(interactiveFolder), "why")
				busy = out.Busy
			}
			if err != nil {
				t.Fatal(err)
			}
			if busy != c.busy {
				t.Errorf("busy=%v want %v", busy, c.busy)
			}
		})
	}
}

func TestInteractiveCountsTowardAgentCap(t *testing.T) {
	db, mgr := newHoldMgr(t, okRuntime(), 1, time.Minute)
	seedLive(t, db, "run_live", runstore.KindInteractive, "")
	if n, err := db.LiveAgentSpawnCount(t.Context()); err != nil || n != 1 {
		t.Fatalf("agent count=%d err=%v want 1", n, err)
	}
	req := agentReq("")
	req.Folder = "elsewhere"
	if out, _ := mgr.Run(t.Context(), req); !out.Busy {
		t.Errorf("agent turn admitted at cap 1 with a live interactive run: %+v", out)
	}
	req.Interactive = true
	if out, _ := mgr.Run(t.Context(), req); !out.Busy {
		t.Errorf("interactive run admitted at cap 1 with a live interactive run: %+v", out)
	}
}

func TestInteractiveFrameAndSession(t *testing.T) {
	for _, tc := range []struct {
		name, session string
		interactive   bool
		logRows       int
	}{
		{"fresh", "", true, 0},
		{"resumed", "11111111-2222-3333-4444-555555555555", true, 0},
		{"chat turn", "11111111-2222-3333-4444-555555555555", false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdin []byte
			rt := FakeRuntime{Fn: func(_ context.Context, turn Turn) RunResult {
				stdin = turn.Stdin
				return RunResult{Outcome: runedv1.OutcomeOK}
			}}
			db, mgr := newHoldMgr(t, rt, 5, time.Minute)
			req := interactiveReq("")
			req.Interactive, req.SessionID = tc.interactive, tc.session
			if out, err := mgr.Run(t.Context(), req); err != nil || out.Outcome != runedv1.OutcomeOK {
				t.Fatalf("run=%+v err=%v", out, err)
			}
			var frame map[string]any
			if err := json.Unmarshal(stdin, &frame); err != nil {
				t.Fatal(err)
			}
			if got, _ := frame["interactive"].(bool); got != tc.interactive {
				t.Errorf("frame interactive=%v want %v", got, tc.interactive)
			}
			if got, _ := frame["sessionId"].(string); tc.session != "" && got != tc.session {
				t.Errorf("frame sessionId=%q want %q", got, tc.session)
			}
			if _, has := frame["sessionId"]; tc.session == "" && has {
				t.Errorf("fresh interactive frame carries sessionId %v", frame["sessionId"])
			}
			rows, _ := db.RecentSessions(t.Context(), interactiveFolder, 10)
			if len(rows) != tc.logRows {
				t.Errorf("session_log rows=%d want %d", len(rows), tc.logRows)
			}
		})
	}
}

func TestInteractiveSpawnRowKeepsNoMintedSession(t *testing.T) {
	var runID string
	var db *DB
	rt := FakeRuntime{Fn: func(_ context.Context, turn Turn) RunResult {
		runID = turn.Handle
		sp, err := db.SpawnByRunID(context.Background(), runID)
		if err != nil || sp.SessionID != "" || sp.Kind != runstore.KindInteractive {
			t.Errorf("live row=%+v err=%v want kind interactive, empty session", sp, err)
		}
		return RunResult{Outcome: runedv1.OutcomeOK}
	}}
	db, mgr := newHoldMgr(t, rt, 5, time.Minute)
	if out, _ := mgr.Run(t.Context(), interactiveReq("")); out.Outcome != runedv1.OutcomeOK {
		t.Fatalf("outcome=%+v", out)
	}
	if runID == "" {
		t.Fatal("runtime never ran")
	}
}

// blockingRuntime holds its first run until the run's context ends; later runs
// finish at once.
func blockingRuntime(started chan<- struct{}) FakeRuntime {
	var calls atomic.Int32
	return FakeRuntime{Fn: func(ctx context.Context, _ Turn) RunResult {
		if calls.Add(1) > 1 {
			return RunResult{Outcome: runedv1.OutcomeOK}
		}
		started <- struct{}{}
		<-ctx.Done()
		return RunResult{Outcome: runedv1.OutcomeError, Error: ctx.Err().Error()}
	}}
}

func assertFolderFree(t *testing.T, mgr *Manager) {
	t.Helper()
	out, err := mgr.Run(context.Background(), agentReq("x"))
	if err != nil || out.Busy || out.Outcome != runedv1.OutcomeOK {
		t.Fatalf("agent turn after release=%+v err=%v", out, err)
	}
}

func TestInteractiveCancelFreesFolder(t *testing.T) {
	started := make(chan struct{}, 1)
	_, mgr := newHoldMgr(t, blockingRuntime(started), 5, time.Minute)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan runedv1.RunOutcome, 1)
	go func() {
		out, _ := mgr.Run(ctx, interactiveReq(""))
		done <- out
	}()
	<-started
	if out, _ := mgr.Run(context.Background(), agentReq("x")); !out.Busy {
		t.Fatalf("agent turn admitted beside a live interactive run: %+v", out)
	}
	cancel()
	<-done
	assertFolderFree(t, mgr)
}

func TestInteractiveRunTTLFreesFolder(t *testing.T) {
	_, mgr := newHoldMgr(t, blockingRuntime(make(chan struct{}, 1)), 5, 30*time.Millisecond)

	out, err := mgr.Run(t.Context(), interactiveReq(""))
	if err != nil || !out.TimedOut {
		t.Fatalf("interactive run=%+v err=%v want timed out", out, err)
	}
	assertFolderFree(t, mgr)
}

func TestExpireOrphansEndsLiveInteractive(t *testing.T) {
	db, mgr := newHoldMgr(t, okRuntime(), 5, time.Minute)
	seedLive(t, db, "run_orphan", runstore.KindInteractive, "")
	if out, _ := mgr.Run(t.Context(), agentReq("x")); !out.Busy {
		t.Fatalf("agent turn admitted beside a live interactive row: %+v", out)
	}
	if n, err := db.ExpireOrphans(t.Context()); err != nil || n != 1 {
		t.Fatalf("expired %d err=%v want 1", n, err)
	}
	if n, _ := db.LiveAgentSpawnCount(t.Context()); n != 0 {
		t.Errorf("agent count=%d after expiry want 0", n)
	}
	assertFolderFree(t, mgr)
}

func TestKillReachesAgentExecutorForInteractive(t *testing.T) {
	started := make(chan struct{}, 1)
	rt := &killRecorder{FakeRuntime: blockingRuntime(started)}
	db, mgr := newHoldMgr(t, rt, 5, time.Minute)

	done := make(chan runedv1.RunOutcome, 1)
	go func() {
		out, _ := mgr.Run(context.Background(), interactiveReq(""))
		done <- out
	}()
	<-started
	live, err := db.LiveSpawnsInFolder(t.Context(), interactiveFolder)
	if err != nil || len(live) != 1 {
		t.Fatalf("live=%v err=%v", live, err)
	}
	if err := mgr.Kill(t.Context(), live[0].RunID); err != nil {
		t.Fatal(err)
	}
	<-done
	if n := atomic.LoadInt32(&rt.killed); n != 1 {
		t.Errorf("agent executor kills=%d want 1", n)
	}
}
