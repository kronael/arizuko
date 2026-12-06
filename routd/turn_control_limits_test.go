package routd

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/groups"
)

func TestTurnControlOccurrenceIsolation(t *testing.T) {
	db := memDB(t)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "cron"}); err != nil {
		t.Fatal(err)
	}
	var ids []string
	l := NewLoop(db, runnerFn(func(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
		ids = append(ids, req.TurnID)
		return runedv1.RunOutcome{Outcome: runedv1.OutcomeSilent}, nil
	}), LoopConfig{})
	l.StopQueue()
	for i := range 2 {
		if err := db.PutMessage(core.Message{ID: fmt.Sprint(i), ChatJID: "web:cron", Sender: "timed",
			Content: "scheduled", Timestamp: time.Now().Add(time.Duration(i) * time.Second)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.processGroupMessages("web:cron"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ids, []string{"0", "1"}) {
		t.Fatalf("scheduled occurrences combined: %v", ids)
	}
}
