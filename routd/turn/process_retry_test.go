package turn

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kronael/arizuko/retry"
)

func TestProcessRetryPolicy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := New(Config{MaxConcurrent: 1}, nil, nil)
		var calls atomic.Int32
		setProcess(q, func(string) error {
			if calls.Add(1) == 3 {
				return nil
			}
			return &retry.Error{Failure: retry.Failure{Kind: "transient"}, Err: errors.New("unavailable")}
		})
		q.EnqueueMessageCheck("chat")
		synctest.Wait()
		if calls.Load() != 1 {
			t.Fatalf("calls=%d", calls.Load())
		}
		time.Sleep(30 * time.Second)
		synctest.Wait()
		if calls.Load() != 2 {
			t.Fatalf("calls=%d", calls.Load())
		}
		time.Sleep(60 * time.Second)
		synctest.Wait()
		if calls.Load() != 3 || q.getGroup("chat").decision.Failures != 0 {
			t.Fatalf("calls=%d failures=%d", calls.Load(), q.getGroup("chat").decision.Failures)
		}
		q.EnqueueMessageCheck("chat")
		synctest.Wait()
		time.Sleep(30 * time.Second)
		synctest.Wait()
		if calls.Load() != 5 {
			t.Fatalf("reset did not restore first delay: calls=%d", calls.Load())
		}
		q.Shutdown()
	})
}

func TestProcessRetryMaintenanceCannotRearm(t *testing.T) {
	for _, transient := range []bool{false, true} {
		t.Run(fmt.Sprint(transient), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				q := New(Config{MaxConcurrent: 1}, nil, nil)
				defer q.Shutdown()
				calls := 0
				cause := errors.New("permanent")
				if transient {
					cause = &retry.Error{Failure: retry.Failure{Kind: "transient"}, Err: cause}
				}
				setProcess(q, func(string) error {
					calls++
					return cause
				})
				q.EnqueueMessageCheck("chat")
				synctest.Wait()
				q.EnqueueMessageCheck("chat")
				synctest.Wait()
				if calls != 1 {
					t.Fatalf("maintenance bypassed retry state: calls=%d", calls)
				}
			})
		})
	}
}

func TestProcessRetryAgainAndStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := New(Config{MaxConcurrent: 1}, nil, nil)
		calls := 0
		setProcess(q, func(string) error {
			calls++
			if calls == 1 {
				q.Wake("chat")
			}
			return errors.New("unknown")
		})
		q.EnqueueMessageCheck("chat")
		synctest.Wait()
		if calls != 2 {
			t.Fatalf("again calls=%d", calls)
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		if calls != 2 {
			t.Fatalf("unknown error retried: calls=%d", calls)
		}
		q.Shutdown()
		q.EnqueueMessageCheck("chat")
		synctest.Wait()
		if calls != 2 {
			t.Fatalf("shutdown calls=%d", calls)
		}
	})
}

func TestProcessRetryWrappedTransient(t *testing.T) {
	for _, cause := range []error{context.DeadlineExceeded, &net.DNSError{Err: "lookup failed"}} {
		synctest.Test(t, func(t *testing.T) {
			q := New(Config{MaxConcurrent: 1}, nil, nil)
			defer q.Shutdown()
			var calls atomic.Int32
			setProcess(q, func(string) error {
				calls.Add(1)
				return fmt.Errorf("%w: %w", ErrDependencyDown, cause)
			})
			q.EnqueueMessageCheck("chat")
			synctest.Wait()
			time.Sleep(29 * time.Second)
			synctest.Wait()
			if calls.Load() != 1 {
				t.Fatalf("wrapped %v called %d times before due", cause, calls.Load())
			}
			time.Sleep(time.Second)
			synctest.Wait()
			if calls.Load() != 2 {
				t.Fatalf("wrapped %v called %d times at due", cause, calls.Load())
			}
		})
	}
}

func TestProcessRetryWrappedPermanent(t *testing.T) {
	for _, cause := range []error{context.Canceled, errors.New("permanent")} {
		synctest.Test(t, func(t *testing.T) {
			q := New(Config{MaxConcurrent: 1}, nil, nil)
			calls := 0
			setProcess(q, func(string) error { calls++; return fmt.Errorf("%w: %w", ErrDependencyDown, cause) })
			q.EnqueueMessageCheck("chat")
			synctest.Wait()
			time.Sleep(time.Hour)
			synctest.Wait()
			if calls != 1 {
				t.Fatalf("wrapped %v retried %d times", cause, calls)
			}
		})
	}
}

func TestProcessRetryShutdownDuringFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := New(Config{MaxConcurrent: 1}, nil, nil)
		calls := 0
		setProcess(q, func(string) error {
			calls++
			q.Shutdown()
			return context.DeadlineExceeded
		})
		q.EnqueueMessageCheck("chat")
		synctest.Wait()
		q.mu.Lock()
		q.shuttingDown = false
		q.mu.Unlock()
		time.Sleep(time.Hour)
		synctest.Wait()
		if calls != 1 {
			t.Fatalf("shutdown retried %d times", calls)
		}
	})
}

// A pass that fails is retried after the backoff, not left for the next message.
func TestFailedPassIsRetried(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := New(Config{MaxConcurrent: 1}, nil, nil)
		var passes atomic.Int32
		setProcess(q, func(string) error {
			if passes.Add(1) == 1 {
				return context.DeadlineExceeded
			}
			return nil
		})
		q.EnqueueMessageCheck("chat")
		time.Sleep(30*time.Second + time.Second)
		synctest.Wait()
		if got := passes.Load(); got != 2 {
			t.Fatalf("passes = %d, want 2: the failed pass was not retried", got)
		}
		q.Shutdown()
	})
}

// New input runs a key at once, however its last pass failed, and the retry
// timer that pass set does not run it again.
func TestProcessRetryNewInputBypassesBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := New(Config{MaxConcurrent: 1}, nil, nil)
		defer q.Shutdown()
		var calls atomic.Int32
		setProcess(q, func(string) error {
			if calls.Add(1) == 1 {
				return &retry.Error{Failure: retry.Failure{Kind: "transient"}, Err: errors.New("unavailable")}
			}
			return nil
		})
		q.EnqueueMessageCheck("chat")
		synctest.Wait()
		q.Wake("chat")
		synctest.Wait()
		if calls.Load() != 2 {
			t.Fatalf("new input did not run the backed-off key: calls=%d", calls.Load())
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		if calls.Load() != 2 {
			t.Fatalf("an obsolete retry timer ran the key: calls=%d", calls.Load())
		}
	})
}

// A maintenance check that lands during a failing pass waits for the backoff.
func TestProcessRetryMaintenanceDuringAFailingPass(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := New(Config{MaxConcurrent: 1}, nil, nil)
		defer q.Shutdown()
		var calls atomic.Int32
		setProcess(q, func(string) error {
			if calls.Add(1) == 1 {
				q.EnqueueMessageCheck("chat")
			}
			return errors.New("permanent")
		})
		q.EnqueueMessageCheck("chat")
		synctest.Wait()
		if calls.Load() != 1 {
			t.Fatalf("the check during the pass re-ran a stopped key: calls=%d", calls.Load())
		}
	})
}

// The operator asks for a retry while a pass is failing: the work runs again.
func TestProcessRetryOperatorAsksDuringAFailingPass(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := New(Config{MaxConcurrent: 1}, nil, nil)
		defer q.Shutdown()
		calls := 0
		setProcess(q, func(string) error {
			if calls++; calls == 1 {
				q.ForgetFailure("chat")
			}
			return errors.New("permanent")
		})
		q.EnqueueMessageCheck("chat")
		synctest.Wait()
		if calls != 2 {
			t.Fatalf("calls = %d, want 2", calls)
		}
	})
}

// A maintenance check and the retry timer that meet at the due time run the
// work once.
func TestProcessRetryRunsOnceWhenACheckMeetsTheTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := New(Config{MaxConcurrent: 1}, nil, nil)
		defer q.Shutdown()
		calls := 0
		setProcess(q, func(string) error {
			if calls++; calls == 2 {
				time.Sleep(time.Second)
				return errors.New("permanent")
			}
			return &retry.Error{Failure: retry.Failure{Kind: "transient"}, Err: errors.New("unavailable")}
		})
		q.EnqueueMessageCheck("chat")
		synctest.Wait()
		due := q.getGroup("chat").decision.NextAt
		time.Sleep(time.Until(due) - time.Millisecond)
		q.mu.Lock()
		q.now = func() time.Time { return due }
		q.mu.Unlock()
		q.EnqueueMessageCheck("chat")
		time.Sleep(time.Minute)
		synctest.Wait()
		if calls != 2 {
			t.Fatalf("calls = %d, want 2", calls)
		}
	})
}
