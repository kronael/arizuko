package routd

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/runed"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	runedtest "github.com/kronael/arizuko/runed/testutil"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

func TestTurnControlRetriesManagerCrash(t *testing.T) {
	db, loop, _ := recLoop(t)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	runDB := runedtest.Open(t)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "packages/core"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "packages/core/arizuko.yml"), []byte("name: core\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &core.Config{Name: "test", ProjectRoot: root, HostAppDir: root,
		GroupsDir: filepath.Join(root, "groups"), IpcDir: filepath.Join(root, "ipc"),
		WebDir: filepath.Join(root, "web"), Timezone: "UTC"}
	launches := 0
	runtime := runedtest.FakeRuntime{Fn: func(context.Context, runed.Turn) runed.RunResult {
		launches++
		return runed.RunResult{Outcome: runedv1.OutcomeError, Error: "guest ended without an exit frame"}
	}}
	loop.runner = runed.NewManager(runDB, runtime, runed.ManagerConfig{Cfg: cfg,
		Folders: &groupfolder.Resolver{GroupsDir: cfg.GroupsDir, IpcDir: cfg.IpcDir}})
	now := time.Date(2026, 11, 9, 10, 0, 0, 0, time.UTC)
	loop.q.SetClock(func() time.Time { return now })
	if err := db.PutMessage(core.Message{ID: "crash", ChatJID: "web:demo", Sender: "user",
		Content: "question", Timestamp: now}); err != nil {
		t.Fatal(err)
	}
	if err := loop.processAndReplay("web:demo"); err != nil {
		t.Fatal(err)
	}
	tc, _ := turns.TurnContextOf(db.Store, "crash")
	if tc.State != schema.TurnPendingRetry || tc.RetryCount != 1 || launches != 1 {
		t.Fatalf("crash did not defer: %+v launches=%d", tc, launches)
	}
	if err := loop.replay("crash"); err != nil || launches != 1 {
		t.Fatalf("early retry: launches=%d err=%v", launches, err)
	}
	now = tc.NextAttemptAt
	if err := loop.replay("crash"); err != nil || launches != 2 {
		t.Fatalf("due retry: launches=%d err=%v", launches, err)
	}
}

func TestTurnControlExecutionRetry(t *testing.T) {
	for _, sender := range []string{"user", core.ScheduledSender} {
		t.Run(sender, func(t *testing.T) {
			db, loop, _ := recLoop(t)
			if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
				t.Fatal(err)
			}
			now := time.Date(2026, 11, 9, 10, 0, 0, 0, time.UTC)
			loop.q.SetClock(func() time.Time { return now })
			launches := 0
			loop.runner = &recoveryRunner{run: runnerFn(func(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
				if req.TurnID == "retry" {
					launches++
				}
				return runedv1.RunOutcome{Outcome: runedv1.OutcomeError}, nil
			})}
			if err := db.PutMessage(core.Message{ID: "retry", ChatJID: "web:demo", Sender: sender,
				Timestamp: now, Content: "question"}); err != nil {
				t.Fatal(err)
			}
			if err := loop.processAndReplay("web:demo"); err != nil {
				t.Fatal(err)
			}
			delays := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 16 * time.Minute, 32 * time.Minute, time.Hour, time.Hour}
			for i, delay := range delays {
				tc, _ := turns.TurnContextOf(db.Store, "retry")
				if tc.State != schema.TurnPendingRetry || tc.RetryCount != i+1 || !tc.NextAttemptAt.Equal(now.Add(delay)) {
					t.Fatalf("retry %d: %+v, want delay %v", i+1, tc, delay)
				}
				if i == 0 {
					if err := db.PutMessage(core.Message{ID: "fresh", ChatJID: "web:demo", Sender: "other",
						Timestamp: now.Add(time.Second), Content: "fresh input"}); err != nil {
						t.Fatal(err)
					}
					if err := loop.processAndReplay("web:demo"); err != nil {
						t.Fatal(err)
					}
					bound, _ := turns.TurnContextOf(db.Store, "retry")
					if bound.RetryCount != tc.RetryCount || !bound.NextAttemptAt.Equal(tc.NextAttemptAt) {
						t.Fatalf("fresh input reset retry: %+v", bound)
					}
					waiting, ok := turns.TurnContextOf(db.Store, "fresh")
					if launches != 1 || !ok || waiting.State != schema.TurnPendingRetry || waiting.RetryCount != 0 {
						t.Fatalf("global admission ran fresh input: launches=%d fresh=%+v", launches, waiting)
					}
				}
				if err := loop.replay("retry"); err != nil || launches != i+1 {
					t.Fatalf("early replay: launches=%d err=%v", launches, err)
				}
				now = tc.NextAttemptAt
				if err := loop.replay("retry"); err != nil || launches != i+2 {
					t.Fatalf("due replay: launches=%d err=%v", launches, err)
				}
			}
			tc, _ := turns.TurnContextOf(db.Store, "retry")
			if tc.State != schema.TurnDone || tc.RetryCount != 9 {
				t.Fatalf("exhaustion: %+v", tc)
			}
		})
	}
	for _, exclusion := range []string{"terminal", "reply", "error", "success", "stop", "deadline", "silent"} {
		t.Run(exclusion, func(t *testing.T) {
			db, loop, _ := recLoop(t)
			if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC()
			loop.runner = &recoveryRunner{run: runnerFn(func(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
				out := runedv1.RunOutcome{Outcome: runedv1.OutcomeError}
				switch exclusion {
				case "terminal":
					out.Terminal = true
				case "reply":
					if err := db.PutMessage(core.Message{ID: "reply", ChatJID: testTurnChat(db, req.TurnID), Timestamp: now.Add(time.Second),
						Sender: "demo", Content: "answer", TurnID: req.TurnID, BotMsg: true}); err != nil {
						t.Fatal(err)
					}
				case "error", "success":
					if _, err := turns.RecordTurnResult(db.Store, "demo", req.TurnID, "", exclusion, "", turns.TurnUsage{}); err != nil {
						t.Fatal(err)
					}
				case "stop":
					return out, context.Canceled
				case "deadline":
					return out, context.DeadlineExceeded
				case "silent":
					out.Outcome = runedv1.OutcomeOK
				}
				return out, nil
			})}
			if err := db.PutMessage(core.Message{ID: "excluded", ChatJID: "web:demo", Sender: "user",
				Timestamp: now, Content: "question"}); err != nil {
				t.Fatal(err)
			}
			if err := loop.processAndReplay("web:demo"); err != nil {
				t.Fatal(err)
			}
			tc, _ := turns.TurnContextOf(db.Store, "excluded")
			if tc.RetryCount != 0 || tc.State == schema.TurnPendingRetry {
				t.Fatalf("excluded outcome retried: %+v", tc)
			}
		})
	}

}

func TestTurnControlExecutionFailureFacts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		unknown bool
		retry   bool
		delay   time.Duration
	}{
		{name: "bad request", status: 400},
		{name: "unknown", unknown: true},
		{name: "unavailable", status: 503, retry: true, delay: 2 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, loop, _ := recLoop(t)
			if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
				t.Fatal(err)
			}
			now := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
			loop.q.SetClock(func() time.Time { return now })
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Retry-After", "7200")
				w.WriteHeader(tc.status)
			}))
			defer srv.Close()
			client := runedv1.NewClient(srv.URL, "", time.Second)
			loop.runner = &recoveryRunner{run: runnerFn(func(ctx context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
				if tc.unknown {
					return runedv1.RunOutcome{}, errors.New("unknown failure")
				}
				return client.Run(ctx, req)
			})}
			if err := db.PutMessage(core.Message{ID: "facts", ChatJID: "web:demo", Sender: "user", Timestamp: now, Content: "question"}); err != nil {
				t.Fatal(err)
			}
			_ = loop.processAndReplay("web:demo")
			turn, ok := turns.TurnContextOf(db.Store, "facts")
			if !ok {
				t.Fatal("turn missing")
			}
			if tc.retry {
				if turn.State != schema.TurnPendingRetry || turn.RetryCount != 1 || !turn.NextAttemptAt.Equal(now.Add(tc.delay)) {
					t.Fatalf("turn: %+v", turn)
				}
			} else if turn.State != schema.TurnDone || turn.RetryCount != 0 {
				t.Fatalf("turn: %+v", turn)
			}
		})
	}
}
