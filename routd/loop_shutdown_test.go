package routd

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

// syncBuf is an io.Writer a slog handler and the test goroutine can share.
type syncBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// captureLogs routes slog to a buffer for the duration of a test.
func captureLogs(t *testing.T) *syncBuf {
	t.Helper()
	buf := &syncBuf{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf
}

// TestLoopWaitBlocksWhileRunning: Wait is what routd's main holds the DB open
// on. It must not report "stopped" while the poll loop is still running —
// otherwise the deferred db.Close() lands mid-poll, Routes() fails and
// resolve() fails FORWARD: cursor advanced, message dropped as a route-miss
// (BUGS L160).
func TestLoopWaitBlocksWhileRunning(t *testing.T) {
	db := memDB(t)

	loop := NewLoop(db, &stubRunner{t: t}, LoopConfig{PollEvery: 10 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go loop.Run(ctx)

	if loop.Wait(50 * time.Millisecond) {
		t.Fatal("Wait reported stopped while Run is live — the DB would be closed under a poll")
	}

	cancel()
	if !loop.Wait(5 * time.Second) {
		t.Fatal("Wait did not observe Run returning after cancel; shutdown would hang")
	}
}

// TestLoopShutdownDropsNoMessage: the whole point of the wait. Close the DB
// only after Wait reports the loop stopped, and the route-miss drop resolve()
// logs on a failed Routes() read never fires. sloth logged exactly that 22 ms
// after "routd stopping" (BUGS L160).
func TestLoopShutdownDropsNoMessage(t *testing.T) {
	logs := captureLogs(t)

	db := memDB(t)
	loop := NewLoop(db, &stubRunner{t: t}, LoopConfig{PollEvery: time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	go loop.Run(ctx)

	// Let the loop poll a few times, then shut down in routd main's order.
	time.Sleep(20 * time.Millisecond)
	cancel()
	if !loop.Wait(5 * time.Second) {
		t.Fatal("poll loop did not stop")
	}
	db.Close()

	// Nothing may touch the DB after this point; give a stray poll room to log.
	time.Sleep(20 * time.Millisecond)

	if got := logs.String(); strings.Contains(got, "message dropped") ||
		strings.Contains(got, "database is closed") {
		t.Fatalf("shutdown logged a route-miss drop:\n%s", got)
	}
}

func TestSettingsRestartWaitsForActiveTurns(t *testing.T) {
	runner := newGateRunner("a1", "b1")
	db, loop, put := webTopicLoop(t, runner)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "other"}); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer func() {
		runner.open("a1")
		runner.open("b1")
		stop()
		if !loop.Wait(5 * time.Second) {
			t.Error("poll loop did not stop")
		}
	}()
	go loop.Run(ctx)
	put("a1", "a", "finish this turn")
	loop.Enqueue("web:demo")
	runner.awaitStart(t, "a1")

	changed := make(chan struct{})
	restart := make(chan bool, 1)
	go func() {
		restart <- loop.RestartWhenIdle(ctx, changed)
		stop()
	}()
	select {
	case changed <- struct{}{}:
	case <-time.After(5 * time.Second):
		t.Fatal("restart wait did not receive the revision change")
	}

	if err := db.PutMessage(core.Message{
		ID: "b1", ChatJID: "web:other", Sender: "u", Content: "start another turn",
		Timestamp: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	loop.Enqueue("web:other")
	runner.awaitStart(t, "b1")
	runner.open("a1")
	awaitCond(t, "first turn did not finish", func() bool {
		row, ok := turns.TurnContextOf(db.Store, "a1")
		return ok && row.State == schema.TurnDone
	})
	if loop.Wait(250 * time.Millisecond) {
		t.Fatal("poll loop stopped while the second turn was active")
	}

	runner.open("b1")
	select {
	case ready := <-restart:
		if !ready {
			t.Fatal("cancelled while waiting to restart")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("restart did not proceed after both turns finished")
	}
	row, ok := turns.TurnContextOf(db.Store, "b1")
	if !ok || row.State != schema.TurnDone {
		t.Fatal("second turn did not finish before restart")
	}
}
