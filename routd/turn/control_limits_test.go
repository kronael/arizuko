package turn

import (
	"fmt"
	"testing"
	"testing/synctest"
)

func TestTurnControlLimits(t *testing.T) {
	for _, n := range []int{1, 2} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				q := New(Config{MaxConcurrent: n}, nil, nil)
				started := make(chan string, 4)
				release := make(chan struct{})
				defer close(release)
				setProcess(q, func(jid string) error {
					if !q.Reserve(jid, jid, "", jid != "chat", jid) {
						return nil
					}
					started <- jid
					<-release
					return nil
				})
				q.EnqueueMessageCheck("cron1")
				if got := <-started; got != "cron1" {
					t.Fatal(got)
				}
				q.EnqueueMessageCheck("cron2")
				synctest.Wait()
				q.EnqueueMessageCheck("chat")
				synctest.Wait()
				if q.ActiveCount() != n {
					t.Fatalf("total limit: active=%d want=%d", q.ActiveCount(), n)
				}
				if n == 2 {
					if got := <-started; got != "chat" {
						t.Fatalf("cron limit blocked chat or admitted two cron: %s", got)
					}
				}
				select {
				case got := <-started:
					t.Fatalf("admitted extra execution: %s", got)
				default:
				}
				q.Shutdown()
			})
		})
	}
}
