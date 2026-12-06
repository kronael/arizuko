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
	"github.com/kronael/arizuko/store/turns"
)

func TestFailureNoticePerChat(t *testing.T) {
	db := memDB(t)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	dl := &recChannel{}
	cause := ""
	runner := runnerFn(func(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
		if cause == "" {
			if _, err := turns.RecordTurnResult(db.Store, string(req.Folder), req.TurnID, "session", "success", "", turns.TurnUsage{}); err != nil {
				t.Fatal(err)
			}
			return runedv1.RunOutcome{Outcome: runedv1.OutcomeOK, RunID: "success-run"}, nil
		}
		return runedv1.RunOutcome{Outcome: runedv1.OutcomeError, Error: cause, Terminal: true}, nil
	})
	loop := NewLoop(db, runner, LoopConfig{Channels: dl})
	loop.StopQueue()
	doSetRoutes(t, db, []core.Route{{Match: "platform=slack", Target: "demo"}})
	steps := []struct {
		jid, cause string
		want       []string
	}{
		{"slack:T/A/U", "Monthly spend limit reached", []string{"slack:T/A/U"}},
		{"slack:T/A/U", "Organization spend limit reached", []string{"slack:T/A/U", "slack:T/A/U"}},
		{"slack:T/A/U", "container failed", []string{"slack:T/A/U", "slack:T/A/U", "slack:T/A/U"}},
		{"slack:T/B/U", "usage limit reached", []string{"slack:T/A/U", "slack:T/A/U", "slack:T/A/U", "slack:T/B/U"}},
		{"slack:T/A/U", "", []string{"slack:T/A/U", "slack:T/A/U", "slack:T/A/U", "slack:T/B/U"}},
		{"slack:T/A/U", "usage limit reached", []string{"slack:T/A/U", "slack:T/A/U", "slack:T/A/U", "slack:T/B/U", "slack:T/A/U"}},
		{"slack:T/B/U", "spend limit reached", []string{"slack:T/A/U", "slack:T/A/U", "slack:T/A/U", "slack:T/B/U", "slack:T/A/U", "slack:T/B/U"}},
	}
	for i, step := range steps {
		if i == 2 {
			loop = NewLoop(db, runner, LoopConfig{Channels: dl})
			loop.StopQueue()
		}
		cause = step.cause
		control, _, err := turns.ReadTurnControl(t.Context(), db.Store)
		if err != nil {
			t.Fatal(err)
		}
		now := maxTime(time.Now().UTC(), control.NextProbeAt)
		loop.q.SetClock(func() time.Time { return now })
		if err := db.PutMessage(core.Message{ID: fmt.Sprintf("m%d", i), ChatJID: step.jid, Sender: "u", Content: "hi", Timestamp: time.Now().UTC().Add(time.Duration(i) * time.Second), Verb: "message"}); err != nil {
			t.Fatal(err)
		}
		if err := loop.processGroupMessages(step.jid); err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		if err := loop.processGroupMessages(step.jid); err != nil {
			t.Fatal(err)
		}
		if control, _, err := turns.ReadTurnControl(t.Context(), db.Store); err != nil || control.Holds("other") {
			t.Fatalf("raw failure prose paused the instance: %+v %v", control, err)
		}
		var got []string
		for _, send := range dl.sentMsgs() {
			got = append(got, send.jid)
		}
		if !slices.Equal(got, step.want) {
			t.Fatalf("step %d: recipients=%v, want %v", i, got, step.want)
		}
	}
	keys := map[string]bool{}
	for _, send := range dl.sentMsgs() {
		if send.idem == "" || keys[send.idem] {
			t.Fatalf("per-turn notice key reused: %q", send.idem)
		}
		keys[send.idem] = true
	}
}

func TestFailureNoticeDoesNotRetryFailedDelivery(t *testing.T) {
	db := memDB(t)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	recorded := &recChannel{}
	dl := &noticeFailingChannel{recorded}
	runner := runnerFn(func(context.Context, runedv1.RunRequest) (runedv1.RunOutcome, error) {
		return runedv1.RunOutcome{Outcome: runedv1.OutcomeError, Error: "spend limit reached", Terminal: true}, nil
	})
	loop := NewLoop(db, runner, LoopConfig{Channels: dl})
	loop.StopQueue()
	doSetRoutes(t, db, []core.Route{{Match: "platform=slack", Target: "demo"}})
	for i := range 2 {
		control, _, err := turns.ReadTurnControl(t.Context(), db.Store)
		if err != nil {
			t.Fatal(err)
		}
		now := maxTime(time.Now().UTC(), control.NextProbeAt)
		loop.q.SetClock(func() time.Time { return now })
		if err := db.PutMessage(core.Message{ID: fmt.Sprintf("failed%d", i), ChatJID: "slack:T/A/U", Sender: "u", Content: "hi", Timestamp: time.Now().UTC().Add(time.Duration(i) * time.Second), Verb: "message"}); err != nil {
			t.Fatal(err)
		}
		if err := loop.processGroupMessages("slack:T/A/U"); err != nil {
			t.Fatal(err)
		}
	}
	if len(recorded.sends) != 2 || recorded.sends[0].jid != "slack:T/A/U" ||
		recorded.sends[0].idem == recorded.sends[1].idem {
		t.Fatalf("delivery attempts=%+v, want two turns with distinct keys", recorded.sends)
	}
}

// BUGS L930 (a), L982: a failed run is its own turn's failure and holds no
// folder. After a terminal failure the folder's next message runs at once;
// after a retryable one it waits for the older input, as input order says.
func TestFailedRunHoldsNoFolder(t *testing.T) {
	for _, terminal := range []bool{false, true} {
		db := memDB(t)
		if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
			t.Fatal(err)
		}
		launches := 0
		runner := runnerFn(func(context.Context, runedv1.RunRequest) (runedv1.RunOutcome, error) {
			launches++
			return runedv1.RunOutcome{Outcome: runedv1.OutcomeError, Error: "boom", Terminal: terminal}, nil
		})
		loop := NewLoop(db, runner, LoopConfig{Channels: &recChannel{}})
		loop.StopQueue()
		doSetRoutes(t, db, []core.Route{{Match: "platform=slack", Target: "demo"}})
		for i, jid := range []string{"slack:T/A/U", "slack:T/B/U"} {
			if err := db.PutMessage(core.Message{ID: fmt.Sprint("m", i), ChatJID: jid, Sender: "u",
				Content: "hi", Timestamp: time.Now().UTC(), Verb: "message"}); err != nil {
				t.Fatal(err)
			}
			if err := loop.processGroupMessages(jid); err != nil {
				t.Fatal(err)
			}
			control, _, err := turns.ReadTurnControl(t.Context(), db.Store)
			if err != nil || control.Holds("demo") {
				t.Fatalf("terminal=%v: a failed run holds the folder: %+v %v", terminal, control, err)
			}
		}
		if terminal && launches != 2 {
			t.Fatalf("the second chat's turn did not run at once: launches=%d", launches)
		}
	}
}

func maxTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return b
	}
	return a
}
