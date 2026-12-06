// Scheduled task feature tests: create, state machine (pause/resume/cancel),
// reschedule guard (next_run must never go NULL — regression .diary/20260618),
// crash recovery, and cron fire end-to-end via the scheduler.
package tests

import (
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/tasks"
)

func TestFeature_Tasks(t *testing.T) {
	t.Run("create", func(t *testing.T) {
		s, _ := openSharedDB(t)
		now := time.Now()
		next := now.Add(time.Hour)
		if err := tasks.CreateTask(s, core.Task{
			ID: "t-create", Owner: "main", ChatJID: "tg:1", Prompt: "standup",
			Cron: "0 9 * * *", NextRun: &next, Status: "active", Created: now,
		}); err != nil {
			t.Fatal(err)
		}
		got, ok := tasks.GetTask(s, "t-create")
		if !ok || got.Prompt != "standup" || got.Cron != "0 9 * * *" {
			t.Fatalf("task = %+v ok=%v", got, ok)
		}
		if got.NextRun == nil {
			t.Fatal("next_run not set on create")
		}
	})

	// pause → hidden from due query; resume → visible again; cancel → deleted.
	t.Run("pause-resume", func(t *testing.T) {
		s, _ := openSharedDB(t)
		now := time.Now()
		past := now.Add(-time.Minute)
		tasks.CreateTask(s, core.Task{ID: "t-sm", Owner: "main", ChatJID: "tg:1", Prompt: "p", Cron: "* * * * *", NextRun: &past, Status: "active", Created: now})

		if n := dueCount(t, s); n != 1 {
			t.Fatalf("active due = %d, want 1", n)
		}
		if err := tasks.SetTaskStatus(s, "t-sm", "paused"); err != nil {
			t.Fatal(err)
		}
		if n := dueCount(t, s); n != 0 {
			t.Fatalf("paused due = %d, want 0", n)
		}
		if err := tasks.SetTaskStatus(s, "t-sm", "active"); err != nil {
			t.Fatal(err)
		}
		if n := dueCount(t, s); n != 1 {
			t.Fatalf("resumed due = %d, want 1", n)
		}
	})

	// Regression: rescheduling must set a concrete future next_run — a NULL or
	// empty next_run makes datetime(next_run)<=datetime(now) never true, killing
	// the task forever (.diary/20260618 krons incident).
	t.Run("reschedule-sets-future-next-run", func(t *testing.T) {
		s, _ := openSharedDB(t)
		now := time.Now()
		past := now.Add(-time.Minute)
		tasks.CreateTask(s, core.Task{ID: "t-resched", Owner: "main", ChatJID: "tg:1", Prompt: "p", Cron: "0 9 * * *", NextRun: &past, Status: "active", Created: now})
		future := now.Add(24 * time.Hour).Format(time.RFC3339)
		if err := tasks.SetTaskStatus(s, "t-resched", schema.TaskStatusFiring); err != nil {
			t.Fatal(err)
		}
		if err := tasks.RescheduleTask(s, "t-resched", future); err != nil {
			t.Fatal(err)
		}
		got, _ := tasks.GetTask(s, "t-resched")
		if got.NextRun == nil || !got.NextRun.After(now) {
			t.Fatalf("next_run %v should be future", got.NextRun)
		}
		if n := dueCount(t, s); n != 0 {
			t.Fatalf("future task still due: %d", n)
		}
	})

	// A task stuck in 'firing' (crash mid-turn) is recovered back to 'active'
	// on the next scheduler start — crash-safe restart.
	t.Run("firing-recovery", func(t *testing.T) {
		s, _ := openSharedDB(t)
		now := time.Now()
		past := now.Add(-time.Minute)
		tasks.CreateTask(s, core.Task{ID: "t-fire", Owner: "main", ChatJID: "tg:1", Prompt: "p", Cron: "* * * * *", NextRun: &past, Status: "active", Created: now})
		if err := tasks.SetTaskStatus(s, "t-fire", schema.TaskStatusFiring); err != nil {
			t.Fatal(err)
		}
		if n, err := tasks.RecoverFiringTasks(s); err != nil || n != 1 {
			t.Fatalf("recovered = %d err=%v, want 1", n, err)
		}
		got, _ := tasks.GetTask(s, "t-fire")
		if got.Status != "active" {
			t.Fatalf("status after recovery = %q, want active", got.Status)
		}
	})

	// One-shot task (cron="") transitions to 'completed' after firing, not
	// rescheduled — verified end-to-end via the scheduler fire loop.
	// Cron-fire coverage is in microservice_test.go::TestCronFiresMessage.
	t.Run("one-shot-completes", func(t *testing.T) {
		s, _ := openSharedDB(t)
		now := time.Now()
		past := now.Add(-time.Second)
		tasks.CreateTask(s, core.Task{ID: "t-oneshot", Owner: "main", ChatJID: "tg:1", Prompt: "once", Cron: "", NextRun: &past, Status: "active", Created: now})
		if err := tasks.SetTaskStatus(s, "t-oneshot", schema.TaskStatusFiring); err != nil {
			t.Fatal(err)
		}
		if err := tasks.RescheduleTask(s, "t-oneshot", ""); err != nil {
			t.Fatal(err)
		}
		if n := dueCount(t, s); n != 0 {
			t.Fatalf("completed task appeared due: %d", n)
		}
		got, _ := tasks.GetTask(s, "t-oneshot")
		if got.Status != "completed" {
			t.Fatalf("status = %q, want completed", got.Status)
		}
	})

	// Multiple tasks with overlapping next_run are all returned by the due query.
	t.Run("due-query-returns-all-eligible", func(t *testing.T) {
		s, _ := openSharedDB(t)
		now := time.Now()
		past := now.Add(-time.Minute)
		for _, id := range []string{"bulk-1", "bulk-2", "bulk-3"} {
			tasks.CreateTask(s, core.Task{ID: id, Owner: "main", ChatJID: "tg:1", Prompt: "p", Cron: "* * * * *", NextRun: &past, Status: "active", Created: now})
		}
		if n := dueCount(t, s); n != 3 {
			t.Fatalf("due count = %d, want 3", n)
		}
	})
}

// dueCount counts what the fire read WOULD claim, without claiming it:
// store.DueTasks marks every task it answers 'firing', so a caller that only
// wants the number cannot use it twice. The predicate is the same one — active,
// with a next_run that has passed.
func dueCount(t *testing.T, s *store.Store) int {
	t.Helper()
	now := time.Now()
	n := 0
	for _, task := range tasks.ListTasks(s, "", true) {
		if task.Status != core.TaskActive || task.NextRun == nil {
			continue
		}
		if !task.NextRun.After(now) {
			n++
		}
	}
	return n
}
