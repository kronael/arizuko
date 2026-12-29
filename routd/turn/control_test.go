package turn

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// setExecutionProcessor reserves each chat's folder as the worker does; a nil
// folderOf, or an empty folder, reserves the chat itself.
func setExecutionProcessor(q *Engine, folderOf func(string) string, fn func(string) error) {
	setProcess(q, func(jid string) error {
		folder := jid
		if folderOf != nil && folderOf(jid) != "" {
			folder = folderOf(jid)
		}
		if !q.Reserve(jid, folder, "", false, jid) {
			return nil
		}
		return fn(jid)
	})
}

func assertRecoveryDoesNotBlockQueue(t *testing.T) {
	t.Helper()
	q := New(Config{MaxConcurrent: 1}, nil, nil)
	entered, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	go func() { _, _ = q.WithIdleTopic("a", "", func() error { close(entered); <-release; return nil }) }()
	<-entered
	go func() { q.EnqueueMessageCheck("b"); close(finished) }()
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("recovery blocked queue")
	}
}

func TestWithIdleTopicExcludesAdmission(t *testing.T) {
	for _, failure := range []bool{false, true} {
		t.Run(fmt.Sprintf("error=%t", failure), func(t *testing.T) {
			assertRecoveryDoesNotBlockQueue(t)
			synctest.Test(t, func(t *testing.T) {
				release := make(chan struct{})
				unblock := sync.OnceFunc(func() { close(release) })
				defer unblock()
				q := New(Config{MaxConcurrent: 1}, nil, nil)
				started := make(chan string, 4)
				setExecutionProcessor(q, nil, func(jid string) error { started <- jid; return nil })
				entered, recovered := make(chan struct{}), make(chan error, 1)
				want := errors.New("recovery failed")
				go func() {
					_, err := q.WithIdleTopic("a", "", func() error {
						close(entered)
						<-release
						if failure {
							return want
						}
						return nil
					})
					recovered <- err
				}()
				<-entered
				go q.EnqueueMessageCheck("a")
				go q.EnqueueMessageCheck("b")
				synctest.Wait()
				select {
				case <-release:
					t.Fatal("recovery blocked queue")
				default:
				}
				select {
				case jid := <-started:
					if jid != "b" {
						t.Fatalf("started %s during recovery", jid)
					}
				default:
					t.Fatal("other folder did not start")
				}
				duplicate := make(chan bool, 1)
				go func() { ok, _ := q.WithIdleTopic("a", "", func() error { return nil }); duplicate <- ok }()
				synctest.Wait()
				select {
				case ok := <-duplicate:
					if ok {
						t.Fatal("duplicate recovery started")
					}
				default:
					t.Fatal("duplicate recovery blocked")
				}
				select {
				case jid := <-started:
					t.Fatalf("started %s during recovery", jid)
				default:
				}
				unblock()
				synctest.Wait()
				err := <-recovered
				if (failure && !errors.Is(err, want)) || (!failure && err != nil) {
					t.Fatalf("recovery error: %v", err)
				}
				select {
				case jid := <-started:
					if jid != "a" {
						t.Fatalf("started %s", jid)
					}
				default:
					t.Fatal("waiting folder did not start")
				}
				select {
				case jid := <-started:
					t.Fatalf("started twice: %s", jid)
				default:
				}
			})
		})
	}
}

func TestWithIdleTopicShutdown(t *testing.T) {
	assertRecoveryDoesNotBlockQueue(t)
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		unblock := sync.OnceFunc(func() { close(release) })
		defer unblock()
		q := New(Config{MaxConcurrent: 1}, nil, nil)
		started := make(chan string, 1)
		setExecutionProcessor(q, nil, func(jid string) error { started <- jid; return nil })
		entered, recovered := make(chan struct{}), make(chan struct{})
		go func() {
			_, _ = q.WithIdleTopic("a", "", func() error { close(entered); <-release; return nil })
			close(recovered)
		}()
		<-entered
		go q.EnqueueMessageCheck("a")
		synctest.Wait()
		select {
		case <-release:
			t.Fatal("admission blocked")
		default:
		}
		stopped := make(chan struct{})
		go func() { q.Shutdown(); close(stopped) }()
		synctest.Wait()
		select {
		case <-stopped:
		default:
			t.Fatal("shutdown blocked")
		}
		unblock()
		synctest.Wait()
		<-recovered
		select {
		case jid := <-started:
			t.Fatalf("started after shutdown: %s", jid)
		default:
		}
	})
}

func TestNewQueue(t *testing.T) {
	q := New(Config{MaxConcurrent: 3}, nil, nil)
	if q.maxConcurrent != 3 {
		t.Fatalf("expected maxConcurrent 3, got %d", q.maxConcurrent)
	}
	if q.ActiveCount() != 0 {
		t.Fatal("expected 0 active")
	}
}

func TestEnqueueMessageCheckStartsContainer(t *testing.T) {
	q := New(Config{MaxConcurrent: 5}, nil, nil)

	var called atomic.Bool
	setExecutionProcessor(q, nil, func(jid string) error {
		called.Store(true)
		return nil
	})

	q.EnqueueMessageCheck("g1")
	time.Sleep(50 * time.Millisecond)
	if !called.Load() {
		t.Fatal("processMessages not called")
	}
}

// Enqueues for a group that is already running COLLAPSE into one more pass
// after the run: no poll comes along later to find what arrived (BUGS L821).
func TestEnqueueMessageCheckCollapsesWhileActive(t *testing.T) {
	q := New(Config{MaxConcurrent: 5}, nil, nil)

	var calls atomic.Int32
	started := make(chan struct{}, 1)
	block := make(chan struct{})
	setExecutionProcessor(q, nil, func(jid string) error {
		if calls.Add(1) == 1 {
			started <- struct{}{}
			<-block // only first call blocks
		}
		return nil
	})

	q.EnqueueMessageCheck("g1")
	<-started

	q.EnqueueMessageCheck("g1")
	q.EnqueueMessageCheck("g1")
	if n := calls.Load(); n != 1 {
		t.Fatalf("enqueue while active started %d runs, want 1", n)
	}

	close(block)
	time.Sleep(100 * time.Millisecond)

	if n := calls.Load(); n != 2 {
		t.Fatalf("group ran %d times, want 2: one more pass for what arrived during the run", n)
	}
	if q.ActiveCount() != 0 {
		t.Fatalf("activeCount = %d after the run, want 0", q.ActiveCount())
	}
}

func TestConcurrencyLimit(t *testing.T) {
	q := New(Config{MaxConcurrent: 1}, nil, nil)

	started := make(chan struct{})
	block := make(chan struct{})
	setExecutionProcessor(q, nil, func(jid string) error {
		select {
		case started <- struct{}{}:
		default:
		}
		<-block
		return nil
	})

	q.EnqueueMessageCheck("g1")
	<-started

	// g2 should be queued, not started
	q.EnqueueMessageCheck("g2")
	time.Sleep(50 * time.Millisecond)

	if q.ActiveCount() != 1 {
		t.Fatalf("expected 1 active, got %d", q.ActiveCount())
	}

	q.mu.Lock()
	waiting := len(q.waitingGroups)
	q.mu.Unlock()
	if waiting != 1 {
		t.Fatalf("expected 1 waiting, got %d", waiting)
	}

	close(block)
	time.Sleep(100 * time.Millisecond)
}

func TestShutdownBlocksEnqueue(t *testing.T) {
	q := New(Config{MaxConcurrent: 5}, nil, nil)
	setExecutionProcessor(q, nil, func(jid string) error {
		return nil
	})

	q.Shutdown()

	var called atomic.Bool
	setExecutionProcessor(q, nil, func(jid string) error {
		called.Store(true)
		return nil
	})

	q.EnqueueMessageCheck("g1")
	time.Sleep(50 * time.Millisecond)
	if called.Load() {
		t.Fatal("should not process after shutdown")
	}
}

// Two JIDs that map to the same folder must serialize: only one container
// runs at a time, the other waits and starts after the first finishes.
// Regression: at startup, recoverPendingMessages and checkMigrationVersion
// would enqueue different JIDs (telegram:..., atlas) for the same
// folder, spawning two parallel containers that double-narrated logs.
func TestEnqueueSerializesByFolder(t *testing.T) {
	q := New(Config{MaxConcurrent: 5}, nil, nil)
	folder := func(jid string) string {
		switch jid {
		case "telegram:atlas", "atlas":
			return "atlas"
		}
		return ""
	}

	var concurrent atomic.Int32
	var maxSeen atomic.Int32
	seenJids := map[string]bool{}
	var smu sync.Mutex
	gate := make(chan struct{})
	setExecutionProcessor(q, folder, func(jid string) error {
		n := concurrent.Add(1)
		if n > maxSeen.Load() {
			maxSeen.Store(n)
		}
		smu.Lock()
		seenJids[jid] = true
		smu.Unlock()
		<-gate
		concurrent.Add(-1)
		return nil
	})

	q.EnqueueMessageCheck("telegram:atlas")
	q.EnqueueMessageCheck("atlas")

	time.Sleep(80 * time.Millisecond)
	if got := concurrent.Load(); got != 1 {
		t.Fatalf("expected 1 concurrent run for shared folder, got %d", got)
	}
	q.mu.Lock()
	waiting := len(q.waitingGroups)
	q.mu.Unlock()
	if waiting != 1 {
		t.Fatalf("expected 1 jid waiting on folder, got %d", waiting)
	}

	close(gate)
	time.Sleep(150 * time.Millisecond)

	if maxSeen.Load() != 1 {
		t.Fatalf("expected max concurrency 1, got %d", maxSeen.Load())
	}
	smu.Lock()
	defer smu.Unlock()
	if !seenJids["telegram:atlas"] || !seenJids["atlas"] {
		t.Fatalf("both JIDs must run; saw %v", seenJids)
	}
}

func groupKeys(q *Engine) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.groups)
}

// A saved turn's key leaves the scheduler's table when its run ends with
// nothing to repeat, so the table does not grow by one key per web turn; a key
// the breaker or the input order refused stays for the wake.
func TestDeferredKeyStateGoneAfterIdleRun(t *testing.T) {
	q := New(Config{MaxConcurrent: 5}, nil, nil)
	idle, refused := DeferredWorkPrefix+"idle", DeferredWorkPrefix+"refused"
	setProcess(q, func(key string) error {
		if key == refused {
			q.MarkRefused(key, "demo")
		}
		return nil
	})
	q.EnqueueMessageCheck(idle)
	q.EnqueueMessageCheck(refused)
	deadline := time.Now().Add(5 * time.Second)
	for q.ActiveCount() != 0 || q.Busy() {
		if time.Now().After(deadline) {
			t.Fatal("runs did not end")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if n := groupKeys(q); n != 1 {
		t.Fatalf("scheduler holds %d keys, want only the refused one", n)
	}
}

// A finished turn wakes the refused keys of its own folder only.
func TestWakeRefusedStaysInFolder(t *testing.T) {
	q := New(Config{MaxConcurrent: 5}, nil, nil)
	woken := make(chan string, 4)
	setProcess(q, func(key string) error {
		woken <- key
		return nil
	})
	q.MarkRefused("held", "held")
	q.MarkRefused("same", "free")
	q.WakeRefused("free")
	select {
	case key := <-woken:
		if key != "same" {
			t.Fatalf("woke %q, want the key of folder free", key)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the key of the finished folder was not woken")
	}
	select {
	case key := <-woken:
		t.Fatalf("woke %q of another folder", key)
	case <-time.After(200 * time.Millisecond):
	}
	q.WakeRefused("")
	got := map[string]bool{<-woken: true}
	got[<-woken] = true
	if !got["held"] {
		t.Fatalf("an empty folder wakes every refused key, woke %v", got)
	}
}

// A finished turn gives no rerun to a key being processed for another folder.
func TestWakeRefusedSkipsAKeyInFlightElsewhere(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := New(Config{MaxConcurrent: 5}, nil, nil)
		defer q.Shutdown()
		hold := make(chan struct{})
		setProcess(q, func(key string) error {
			q.SetCandidate(key, true)
			defer q.SetCandidate(key, false)
			if folder, known := strings.CutPrefix(key, "in-"); known {
				q.SetFolder(key, folder)
			}
			<-hold
			return nil
		})
		for _, key := range []string{"in-held", "in-free", "unresolved"} {
			q.EnqueueMessageCheck(key)
		}
		synctest.Wait()
		q.WakeRefused("free")
		for key, again := range map[string]bool{"in-held": false, "in-free": true, "unresolved": true} {
			if got := q.Group(key).Again; got != again {
				t.Errorf("%s: runs again = %v, want %v", key, got, again)
			}
		}
		close(hold)
	})
}
