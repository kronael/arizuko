package tasks

import (
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store/storetest"
)

// Only a task whose last run ended well, with no run that hangs and no fire that
// is late, reads ok.
func TestHealthNamesATaskThatDoesNotWork(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	soon, missed := now.Add(time.Hour), ago(3*time.Hour)
	active := func(queued, ended time.Time, status, err string) core.Task {
		return core.Task{Status: core.TaskActive, NextRun: &soon, LastQueued: queued, LastEnded: ended, LastStatus: status, LastError: err}
	}
	late := active(ago(25*time.Hour), ago(24*time.Hour), RunSuccess, "")
	late.NextRun = &missed
	for name, c := range map[string]struct {
		task core.Task
		want string
	}{
		"last run ended well":        {active(ago(2*time.Hour), ago(time.Hour), RunSuccess, ""), "ok, last run 2026-12-25T11:00:00Z"},
		"last run failed":            {active(ago(2*time.Hour), ago(time.Hour), RunError, "no route"), "failing: 2026-12-25T11:00:00Z no route"},
		"a run that never ended":     {active(ago(3*time.Hour), ago(4*time.Hour), RunSuccess, ""), "never ended"},
		"the first run under way":    {active(ago(time.Minute), time.Time{}, "", ""), "running since"},
		"under way after a good run": {active(ago(time.Minute), ago(time.Hour), RunSuccess, ""), "ok, last run"},
		"under way after a bad run":  {active(ago(time.Minute), ago(time.Hour), RunError, "x"), "failing"},
		"a fire that did not come":   {late, "late: it was due"},
		"stopped on an error":        {core.Task{Status: core.TaskError, LastEnded: now, LastStatus: RunSuccess}, "stopped: error"},
		"not fired yet":              {active(time.Time{}, time.Time{}, "", ""), "no run yet"},
	} {
		if got := Health(c.task, now); !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// A turn can end before the scheduler writes its fire: the run stays ended.
func TestLateFireRecordKeepsTheEnd(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	fired := time.Now()
	next := fired.Add(time.Hour)
	if err := CreateTask(s, core.Task{ID: "t1", Owner: "main", ChatJID: "tg:1", Prompt: "p", NextRun: &next, Status: core.TaskActive}); err != nil {
		t.Fatal(err)
	}
	for _, l := range []TaskRunLog{{TaskID: "t1", Status: RunSuccess}, {TaskID: "t1", Status: RunQueued, RunAt: fired}} {
		if err := RecordTaskRun(s, l); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := GetTask(s, "t1"); got.LastQueued.After(got.LastEnded) {
		t.Errorf("queued %v after ended %v: Health reads a finished run as open", got.LastQueued, got.LastEnded)
	}
}
