package routd

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/groups"
)

// Proves BUGS L917 item 2 for a leading @name; the batch policy awaits sign-off.
func TestAtNameRowRunsInItsOwnFolder(t *testing.T) {
	t.Skip("BUGS L917 item 2: splitting a batch by destination awaits owner sign-off")
	db := memDB(t)
	for _, folder := range []string{"world", "world/killer"} {
		if err := groups.PutGroupRow(db.Store, core.Group{Folder: folder}); err != nil {
			t.Fatal(err)
		}
	}
	doSetRoutes(t, db, []core.Route{{Match: "platform=telegram", Target: "world"}})
	var mu sync.Mutex
	var runs []runedv1.RunRequest
	l := NewLoop(db, runnerFn(func(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
		mu.Lock()
		runs = append(runs, req)
		mu.Unlock()
		return runedv1.RunOutcome{Outcome: runedv1.OutcomeOK}, nil
	}), LoopConfig{EngagementTTL: 30 * time.Minute})
	l.StopQueue()
	at := time.Now().Add(-time.Minute)
	putRowAt(t, db, &at, "telegram:1", "m1", "telegram:alice", "@killer clean up the queue")
	putRowAt(t, db, &at, "telegram:1", "m2", "telegram:bob", "hello")
	if err := l.processGroupMessages("telegram:1"); err != nil {
		t.Fatal(err)
	}
	for _, run := range runs {
		t.Logf("turn %s ran in %s", run.TurnID, run.Folder)
		if strings.Contains(run.MessageBatch, "clean up the queue") && string(run.Folder) != "world/killer" {
			t.Errorf("the @killer row ran in %q, want world/killer", run.Folder)
		}
	}
	if folder, ok := db.Engaged("telegram:1", ""); ok {
		t.Logf("the chat is now engaged for %q", folder)
	}
}
