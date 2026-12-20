package tasks

import (
	"context"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
)

// The memory upkeep BUGS L974 measured as missing (a diary day with no
// summary, no fact verified in 14 days, a sender with no profile) rides on the
// episodes day and week tasks every group already holds, so the release image
// delivers it with no task edit. The test reads the seeded prompts and the
// skills those prompts run.
func TestDefaultTasksCarryMemoryUpkeep(t *testing.T) {
	read := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	compact := read("../../ant/skills/compact-memories/SKILL.md")
	_, upkeep, found := strings.Cut(compact, "\n## Upkeep\n")
	if !found {
		t.Fatal("compact-memories has no ## Upkeep section")
	}
	upkeep, _, _ = strings.Cut(upkeep, "\n## ")

	for _, c := range []struct{ prompt, cron, step string }{
		{"/compact-memories episodes day", "0 2 * * *", "`~/diary/YYYYMMDD.md`"},
		{"/compact-memories episodes week", "0 3 * * 1", "`/users sweep`"},
		{"/compact-memories episodes week", "0 3 * * 1", "`/find stale`"},
	} {
		seeded := false
		for _, dt := range defaultTasks {
			seeded = seeded || (dt.prompt == c.prompt && dt.cron == c.cron)
		}
		if !seeded {
			t.Errorf("no default task %q at %q", c.prompt, c.cron)
		}
		level := "- `" + strings.TrimPrefix(c.prompt, "/compact-memories ") + "`:"
		_, item, ok := strings.Cut(upkeep, level)
		item, _, _ = strings.Cut(item, "\n- `")
		if !ok || !strings.Contains(item, c.step) {
			t.Errorf("compact-memories § Upkeep gives %s no %s step", level, c.step)
		}
	}
	if !strings.Contains(read("../../ant/skills/users/SKILL.md"), "\n## Sweep\n") {
		t.Error("users has no ## Sweep section for /users sweep")
	}
	if !strings.Contains(read("../../ant/skills/find/SKILL.md"), "\n## Stale\n") {
		t.Error("find has no ## Stale section for /find stale")
	}
}

func TestSeedDefaultTasks(t *testing.T) {
	s, err := store.OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if err := SeedDefaultTasks(s, "alice", "alice"); err != nil {
		t.Fatal(err)
	}

	seeded := ListTasks(s, "alice", false)
	if len(seeded) != len(defaultTasks) {
		t.Fatalf("want %d tasks, got %d", len(defaultTasks), len(seeded))
	}

	seen := map[string]bool{}
	for _, task := range seeded {
		seen[task.ID] = true
		if task.ChatJID != "alice" {
			t.Errorf("want chat_jid=alice, got %q", task.ChatJID)
		}
		if task.Status != "active" {
			t.Errorf("want status=active, got %q", task.Status)
		}
		if task.ContextMode != "isolated" {
			t.Errorf("want context_mode=isolated, got %q", task.ContextMode)
		}
	}
	for i, dt := range defaultTasks {
		id := "alice-mem-" + strconv.Itoa(i)
		if !seen[id] {
			t.Errorf("missing task %s (%s)", id, dt.prompt)
		}
	}

	// Idempotent: second seed does not duplicate.
	if err := SeedDefaultTasks(s, "alice", "alice"); err != nil {
		t.Fatal(err)
	}
	if again := ListTasks(s, "alice", false); len(again) != len(defaultTasks) {
		t.Fatalf("after re-seed want %d, got %d", len(defaultTasks), len(again))
	}

	first, ok := GetTask(s, "alice-mem-0")
	if !ok {
		t.Fatal("alice-mem-0 missing after the re-seed")
	}
	if first.Prompt != defaultTasks[0].prompt || first.Cron != defaultTasks[0].cron {
		t.Errorf("alice-mem-0 got (%q,%q), want (%q,%q)",
			first.Prompt, first.Cron, defaultTasks[0].prompt, defaultTasks[0].cron)
	}
}

// A seeded task carries no next_run; the first poll fills it with the first
// instant its OWN cron names, so a new group is not already due the moment it
// is created. Seeding `now` made the next scheduler sweep fire all five compaction
// tasks at once, on the group's root topic, and the root session each of those
// turns persisted then aborted the next capability eval (BUGS L312).
//
// The expectation is read off the expression by hand rather than from
// core.NextRun, which is the code under test.
func TestSeedDefaultTasks_FirstRunFollowsItsCron(t *testing.T) {
	// firstRun asserts the wall-clock fields each seeded expression names.
	firstRun := map[string]func(time.Time) bool{
		"0 2 * * *": func(r time.Time) bool { return r.Hour() == 2 && r.Minute() == 0 },
		"0 3 * * 1": func(r time.Time) bool {
			return r.Hour() == 3 && r.Minute() == 0 && r.Weekday() == time.Monday
		},
		"0 4 1 * *": func(r time.Time) bool { return r.Hour() == 4 && r.Minute() == 0 && r.Day() == 1 },
	}

	s, err := store.OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	loc, err := time.LoadLocation(core.Timezone())
	if err != nil {
		t.Fatal(err)
	}
	seededAt := time.Now()
	if err := SeedDefaultTasks(s, "alice", "alice"); err != nil {
		t.Fatal(err)
	}
	for i := range defaultTasks {
		id := "alice-mem-" + strconv.Itoa(i)
		if task, _ := GetTask(s, id); task.NextRun != nil {
			t.Fatalf("%s: seeded with next_run %v, want it left to the scheduler", id, task.NextRun)
		}
	}

	// The behaviour that cost the five turns: the fire loop's own reader must
	// claim nothing from a group that was just created, and fills each run.
	due, err := DueTasks(s, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 0 {
		t.Fatalf("a freshly seeded group is already due: %d tasks claimed", len(due))
	}
	for i, dt := range defaultTasks {
		id := "alice-mem-" + strconv.Itoa(i)
		task, ok := GetTask(s, id)
		if !ok {
			t.Fatalf("%s missing after seeding", id)
		}
		if task.NextRun == nil {
			t.Fatalf("%s: the poll left no next_run", id)
		}
		run := task.NextRun.In(loc)
		if !run.After(seededAt) {
			t.Errorf("%s (%s): next_run %s is not after the seed instant %s",
				id, dt.cron, run, seededAt)
		}
		want, known := firstRun[dt.cron]
		if !known {
			t.Fatalf("%s: no expectation written for cron %q", id, dt.cron)
		}
		if !want(run) {
			t.Errorf("%s: next_run %s does not match cron %q", id, run, dt.cron)
		}
	}
}

// The scheduler alone fills next_run: an active task with a cron and none gets
// the cron's first instant, is not fired by the poll that filled it, and keeps
// that instant on the next poll.
func TestDueTasks_FillsAMissingNextRun(t *testing.T) {
	s, err := store.OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := CreateTask(s, core.Task{
		ID: "fill", Owner: "main", ChatJID: "tg:1", Prompt: "p",
		Cron: "0 9 * * *", Status: core.TaskActive, Created: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	due, err := DueTasks(s, time.Now().Add(72*time.Hour))
	if err != nil || len(due) != 0 {
		t.Fatalf("first poll = %d tasks, err %v; it fills next_run and fires nothing", len(due), err)
	}
	got, _ := GetTask(s, "fill")
	if got.NextRun == nil || !got.NextRun.After(time.Now()) ||
		got.NextRun.Hour() != 9 || got.NextRun.Minute() != 0 {
		t.Fatalf("next_run = %v, want the next 09:00", got.NextRun)
	}
	if got.Status != core.TaskActive {
		t.Fatalf("status = %q, want active (filled, not fired)", got.Status)
	}
	filled := *got.NextRun

	due, err = DueTasks(s, time.Now().Add(72*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 || !due[0].NextRun.Equal(filled) {
		t.Fatalf("second poll = %+v, want the task due at the filled %v", due, filled)
	}
}

// A task whose next_run an operator or the job itself set keeps it: the fill
// never overwrites one.
func TestDueTasks_FillKeepsAnExplicitNextRun(t *testing.T) {
	s, err := store.OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	explicit := time.Now().Add(240 * time.Hour).Truncate(time.Second)
	if err := CreateTask(s, core.Task{
		ID: "kept", Owner: "main", ChatJID: "tg:1", Prompt: "p",
		Cron: "0 9 * * *", NextRun: &explicit, Status: core.TaskActive, Created: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := DueTasks(s, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got, _ := GetTask(s, "kept"); got.NextRun == nil || !got.NextRun.Equal(explicit) {
		t.Fatalf("next_run = %v, want the explicit %v", got.NextRun, explicit)
	}
}

// A recurring task whose cron will not parse stops with status 'error' rather
// than staying active with no next_run, the state nothing recovers from
// (BUGS L74). An active task with no cron and no next_run can never fire, so it
// stops with 'error' too.
func TestDueTasks_BadCronIsAnError(t *testing.T) {
	s, err := store.OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for id, cron := range map[string]string{"bad": "not a cron", "bare": ""} {
		if err := CreateTask(s, core.Task{
			ID: id, Owner: "main", ChatJID: "tg:1", Prompt: "p",
			Cron: cron, Status: core.TaskActive, Created: time.Now(),
		}); err != nil {
			t.Fatal(err)
		}
	}
	due, err := DueTasks(s, time.Now().Add(72*time.Hour))
	if err != nil || len(due) != 0 {
		t.Fatalf("DueTasks = %d tasks, err %v; want none", len(due), err)
	}
	if got, _ := GetTask(s, "bad"); got.Status != core.TaskError || got.NextRun != nil {
		t.Fatalf("bad cron: status %q next_run %v, want error with no next_run", got.Status, got.NextRun)
	}
	if got, _ := GetTask(s, "bare"); got.Status != core.TaskError || got.NextRun != nil {
		t.Fatalf("no cron: status %q next_run %v, want error with no next_run", got.Status, got.NextRun)
	}
}

// RescheduleTask with no next_run reads the task's own cron: the next instant
// for a recurring task, 'completed' for a one-shot, 'error' for a cron that will
// not parse. An explicit next_run is stored as given, and a task deleted since
// the claim stays deleted.
func TestRescheduleTask_ReadsTheCron(t *testing.T) {
	s, err := store.OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now()
	for id, cron := range map[string]string{"rec": "0 9 * * *", "once": "", "bad": "not a cron"} {
		if err := CreateTask(s, core.Task{
			ID: id, Owner: "main", ChatJID: "tg:1", Prompt: "p", Cron: cron,
			NextRun: &now, Status: schema.TaskStatusFiring, Created: now,
		}); err != nil {
			t.Fatal(err)
		}
		if err := RescheduleTask(s, id, ""); err != nil {
			t.Fatal(err)
		}
	}
	rec, _ := GetTask(s, "rec")
	if rec.Status != core.TaskActive || rec.NextRun == nil || !rec.NextRun.After(now) ||
		rec.NextRun.Hour() != 9 || rec.NextRun.Minute() != 0 {
		t.Errorf("recurring: status %q next_run %v, want active at the next 09:00", rec.Status, rec.NextRun)
	}
	once, _ := GetTask(s, "once")
	if once.Status != core.TaskCompleted || once.NextRun != nil {
		t.Errorf("one-shot: status %q next_run %v, want completed with none", once.Status, once.NextRun)
	}
	bad, _ := GetTask(s, "bad")
	if bad.Status != core.TaskError || bad.NextRun != nil {
		t.Errorf("bad cron: status %q next_run %v, want error with none", bad.Status, bad.NextRun)
	}

	explicit := now.Add(time.Hour).Truncate(time.Second)
	if err := SetTaskStatus(s, "rec", schema.TaskStatusFiring); err != nil {
		t.Fatal(err)
	}
	if err := RescheduleTask(s, "rec", explicit.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if got, _ := GetTask(s, "rec"); got.NextRun == nil || !got.NextRun.Equal(explicit) {
		t.Errorf("explicit: next_run %v, want %v", got.NextRun, explicit)
	}
	if err := RescheduleTask(s, "gone", ""); err != nil {
		t.Errorf("a deleted task: %v, want nothing written and no error", err)
	}
	if _, ok := GetTask(s, "gone"); ok {
		t.Error("RescheduleTask created the deleted task")
	}
}

// DueTasks must claim each due task exactly once: the UPDATE...RETURNING
// flips status='active'→'firing' atomically, so a second poll over the same
// due set returns nothing (no two pollers fire the same task).
func TestDueTasks_ClaimsOnce(t *testing.T) {
	s, err := store.OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	past := time.Now().Add(-time.Hour)
	if err := CreateTask(s, core.Task{
		ID: "t1", Owner: "alice", ChatJID: "alice", Prompt: "/ping",
		NextRun: &past, Status: core.TaskActive, Created: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	first, err := DueTasks(s, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 1 || first[0].ID != "t1" {
		t.Fatalf("first claim: want [t1], got %v", first)
	}
	if first[0].Status != "firing" {
		t.Errorf("claimed task status: want firing, got %q", first[0].Status)
	}

	// Second poll of the same due set claims nothing — t1 is already 'firing'.
	second, err := DueTasks(s, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(second) != 0 {
		t.Fatalf("second claim: want none, got %v (double-fire)", second)
	}
}

// A task stranded in 'firing' by a mid-fire crash is re-armed by startup
// recovery; an 'active' task is left untouched.
func TestRecoverFiringTasks(t *testing.T) {
	s, err := store.OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	past := time.Now().Add(-time.Hour)
	if err := CreateTask(s, core.Task{
		ID: "stuck", Owner: "a", ChatJID: "a", Prompt: "/ping",
		NextRun: &past, Status: core.TaskActive, Created: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	// Claim it → 'firing', then simulate a crash before reschedule.
	if _, err := DueTasks(s, time.Now()); err != nil {
		t.Fatal(err)
	}
	// Stuck: the next poll claims nothing (it's 'firing').
	if due, _ := DueTasks(s, time.Now()); len(due) != 0 {
		t.Fatalf("expected stuck task, got %v", due)
	}
	// Startup recovery re-arms it.
	n, err := RecoverFiringTasks(s)
	if err != nil || n != 1 {
		t.Fatalf("RecoverFiringTasks = %d, %v; want 1, nil", n, err)
	}
	// Now it fires again.
	due, err := DueTasks(s, time.Now())
	if err != nil || len(due) != 1 || due[0].ID != "stuck" {
		t.Fatalf("after recovery: want [stuck], got %v (err %v)", due, err)
	}
}

// A next_run written between the poll's read and its fill stands: the fill is
// conditional on the attribute still being absent.
func TestFillNextRun_LosesToAWriteAfterTheRead(t *testing.T) {
	s, err := store.OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := CreateTask(s, core.Task{
		ID: "race", Owner: "main", ChatJID: "tg:1", Prompt: "p",
		Cron: "0 9 * * *", Status: core.TaskActive, Created: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	items, err := allTasks(context.Background(), s)
	if err != nil || len(items) != 1 {
		t.Fatalf("read tasks: %d items, err %v", len(items), err)
	}
	stale := items[0]

	explicit := time.Now().Add(100 * time.Hour).Truncate(time.Second)
	ws := &store.WriteSet{}
	if err := PatchTaskInto(s, ws, "race", "", explicit.Format(time.RFC3339), errors.New("gone")); err != nil {
		t.Fatal(err)
	}
	if err := s.Apply(context.Background(), ws); err != nil {
		t.Fatal(err)
	}

	if err := fillNextRun(context.Background(), s, stale); err != nil {
		t.Fatal(err)
	}
	if got, _ := GetTask(s, "race"); got.NextRun == nil || !got.NextRun.Equal(explicit) {
		t.Fatalf("next_run = %v, the fill overwrote the write that came after its read (want %v)",
			got.NextRun, explicit)
	}
}

// RescheduleTask is the re-arm of a CLAIMED task: a task that is no longer
// firing (paused or moved by the job in the window) is not touched.
func TestRescheduleTask_OnlyReArmsAFiringTask(t *testing.T) {
	s, err := store.OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now()
	moved := now.Add(72 * time.Hour).Truncate(time.Second)
	for id, st := range map[string]string{"paused": core.TaskPaused, "moved": core.TaskActive} {
		if err := CreateTask(s, core.Task{
			ID: id, Owner: "main", ChatJID: "tg:1", Prompt: "p", Cron: "0 9 * * *",
			NextRun: &moved, Status: st, Created: now,
		}); err != nil {
			t.Fatal(err)
		}
		if err := RescheduleTask(s, id, ""); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := GetTask(s, "paused"); got.Status != core.TaskPaused || !got.NextRun.Equal(moved) {
		t.Errorf("paused: status %q next_run %v, want untouched", got.Status, got.NextRun)
	}
	if got, _ := GetTask(s, "moved"); !got.NextRun.Equal(moved) {
		t.Errorf("job-moved: next_run %v, want the job's %v", got.NextRun, moved)
	}
}

// Resume drops a cron task's stale next_run so the scheduler fills the next
// instant, keeps a one-shot's (it has no cron to fill from), and leaves a task
// that is not paused alone.
func TestResumeTaskInto(t *testing.T) {
	s, err := store.OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	stale := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	seeds := map[string]core.Task{
		"cron":   {Cron: "0 9 * * *", Status: core.TaskPaused},
		"shot":   {Status: core.TaskPaused},
		"active": {Cron: "0 9 * * *", Status: core.TaskActive},
	}
	for id, task := range seeds {
		task.ID, task.Owner, task.ChatJID, task.Prompt = id, "main", "tg:1", "p"
		task.NextRun, task.Created = &stale, time.Now()
		if err := CreateTask(s, task); err != nil {
			t.Fatal(err)
		}
		cur, _ := GetTask(s, id)
		ws := &store.WriteSet{}
		if err := ResumeTaskInto(s, ws, cur, errors.New("refused")); err != nil {
			t.Fatal(err)
		}
		if err := s.Apply(context.Background(), ws); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := GetTask(s, "cron"); got.Status != core.TaskActive || got.NextRun != nil {
		t.Errorf("cron: status %q next_run %v, want active with none", got.Status, got.NextRun)
	}
	if got, _ := GetTask(s, "shot"); got.Status != core.TaskActive || got.NextRun == nil || !got.NextRun.Equal(stale) {
		t.Errorf("one-shot: status %q next_run %v, want active keeping %v", got.Status, got.NextRun, stale)
	}
	if got, _ := GetTask(s, "active"); got.NextRun == nil || !got.NextRun.Equal(stale) {
		t.Errorf("active: next_run %v, want untouched", got.NextRun)
	}
}

func TestTaskCRUD(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	now := time.Now()
	next := now.Add(time.Hour)
	task := core.Task{
		ID:      "t1",
		Owner:   "main",
		ChatJID: "tg:1",
		Prompt:  "check weather",
		Cron:    "0 9 * * *",
		NextRun: &next,
		Status:  "active",
		Created: now,
	}
	if err := CreateTask(s, task); err != nil {
		t.Fatal(err)
	}

	got, ok := GetTask(s, "t1")
	if !ok {
		t.Fatal("task not found")
	}
	if got.Prompt != "check weather" {
		t.Fatalf("unexpected prompt: %q", got.Prompt)
	}
	if got.Cron != "0 9 * * *" {
		t.Fatalf("cron = %q, want '0 9 * * *'", got.Cron)
	}
	if got.Owner != "main" {
		t.Fatalf("owner = %q, want 'main'", got.Owner)
	}
	if got.Status != "active" {
		t.Fatalf("status = %q, want 'active'", got.Status)
	}
	if got.NextRun == nil {
		t.Fatal("next_run is nil")
	}

	past := now.Add(-time.Hour)
	if err := SetTaskStatus(s, "t1", schema.TaskStatusFiring); err != nil {
		t.Fatal(err)
	}
	if err := RescheduleTask(s, "t1", past.Format(time.RFC3339)); err != nil {
		t.Fatal("RescheduleTask:", err)
	}
	got, ok = GetTask(s, "t1")
	if !ok {
		t.Fatal("task not found after update")
	}
	if got.NextRun == nil || got.NextRun.After(now) {
		t.Fatal("next_run should be in the past after update")
	}
}

func TestTaskGetNonexistent(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	_, ok := GetTask(s, "does-not-exist")
	if ok {
		t.Fatal("expected not found for nonexistent task")
	}
}

func TestTaskDuplicateID(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	now := time.Now()
	task := core.Task{
		ID: "dup-1", Owner: "main", ChatJID: "tg:1",
		Prompt: "first", Status: "active", Created: now,
	}
	if err := CreateTask(s, task); err != nil {
		t.Fatal(err)
	}
	task.Prompt = "second"
	err := CreateTask(s, task)
	if err == nil {
		t.Fatal("expected error on duplicate task ID")
	}
}

func TestTaskListByFolder(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	now := time.Now()
	CreateTask(s, core.Task{
		ID: "lf-1", Owner: "alpha", ChatJID: "tg:1",
		Prompt: "alpha task", Status: "active", Created: now,
	})
	CreateTask(s, core.Task{
		ID: "lf-2", Owner: "beta", ChatJID: "tg:2",
		Prompt: "beta task", Status: "active", Created: now.Add(time.Second),
	})
	CreateTask(s, core.Task{
		ID: "lf-3", Owner: "alpha", ChatJID: "tg:3",
		Prompt: "alpha task 2", Status: "active", Created: now.Add(2 * time.Second),
	})

	// non-root: filter by folder
	alpha := ListTasks(s, "alpha", false)
	if len(alpha) != 2 {
		t.Fatalf("expected 2 alpha tasks, got %d", len(alpha))
	}

	beta := ListTasks(s, "beta", false)
	if len(beta) != 1 {
		t.Fatalf("expected 1 beta task, got %d", len(beta))
	}

	// root: all tasks
	all := ListTasks(s, "", true)
	if len(all) != 3 {
		t.Fatalf("expected 3 total tasks, got %d", len(all))
	}
}

func TestTaskListEmpty(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	tasks := ListTasks(s, "main", false)
	if len(tasks) != 0 {
		t.Fatalf("expected 0 tasks, got %d", len(tasks))
	}

	all := ListTasks(s, "", true)
	if len(all) != 0 {
		t.Fatalf("expected 0 tasks (root), got %d", len(all))
	}
}

func TestTaskOneShotNoCron(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	now := time.Now()
	next := now.Add(time.Hour)
	CreateTask(s, core.Task{
		ID: "os-1", Owner: "main", ChatJID: "tg:1",
		Prompt: "run once", NextRun: &next,
		Status: "active", Created: now,
	})

	got, ok := GetTask(s, "os-1")
	if !ok {
		t.Fatal("task not found")
	}
	if got.Cron != "" {
		t.Fatalf("cron should be empty for one-shot, got %q", got.Cron)
	}
}

// A re-seed creates what is absent and leaves what an operator has edited:
// the pause of a task survives the next seeding.
func TestSeedDefaultTasks_LeavesAnEditedTaskAlone(t *testing.T) {
	s, err := store.OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if err := SeedDefaultTasks(s, "alice", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := SetTaskStatus(s, "alice-mem-0", core.TaskPaused); err != nil {
		t.Fatal(err)
	}
	if err := SeedDefaultTasks(s, "alice", "alice"); err != nil {
		t.Fatal(err)
	}

	task, ok := GetTask(s, "alice-mem-0")
	if !ok || task.Status != core.TaskPaused {
		t.Errorf("alice-mem-0 = %+v after the re-seed, want it still paused", task)
	}
}

type claimFault struct{ objstore.Store }

func (s claimFault) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	for _, w := range writes {
		if w.Entity == schema.ScheduledTasks && w.Key.Sort == "second" &&
			w.Attrs[schema.AttrTaskStatus] == schema.TaskStatusFiring {
			return false, syscall.ECONNRESET
		}
	}
	return s.Store.GuardedBatch(ctx, checks, writes)
}

func TestDueTasksReturnsClaimedBeforeFault(t *testing.T) {
	s, raw := storetest.OpenRaw(t)
	now := time.Now()
	for i, id := range []string{"first", "second"} {
		at := now.Add(time.Duration(i-2) * time.Minute)
		if err := CreateTask(s, core.Task{ID: id, Owner: "demo", Status: core.TaskActive, NextRun: &at}); err != nil {
			t.Fatal(err)
		}
	}
	first, err := DueTasks(store.NewOver(claimFault{raw}), now)
	if !errors.Is(err, syscall.ECONNRESET) {
		t.Fatalf("claim fault = %v", err)
	}
	second, err := DueTasks(s, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	var dispatched []string
	for _, task := range append(first, second...) {
		dispatched = append(dispatched, task.ID)
	}
	if !slices.Equal(dispatched, []string{"first", "second"}) {
		stuck, _ := GetTask(s, "first")
		t.Fatalf("polls handed scheduler %v; first task state = %q", dispatched, stuck.Status)
	}
}

func TestRecoverFiringTasksKeepsConcurrentPause(t *testing.T) {
	s, raw := storetest.OpenRaw(t)
	at := time.Now().Add(-time.Minute)
	for _, id := range []string{"race", "other"} {
		if err := CreateTask(s, core.Task{ID: id, Owner: "demo", Status: core.TaskActive, NextRun: &at}); err != nil {
			t.Fatal(err)
		}
	}
	claimed, err := DueTasks(s, time.Now())
	if err != nil || len(claimed) != 2 {
		t.Fatalf("claims before restart = %d, %v", len(claimed), err)
	}
	// The package's race fixture commits the operator's pause of "race"
	// immediately before the recovery writer commits its rearm.
	race := &stateRace{Store: raw, other: s}
	n, err := RecoverFiringTasks(store.NewOver(race))
	if err != nil || !race.fired {
		t.Fatalf("recover = %d, %v; pause injected = %v", n, err, race.fired)
	}
	next, err := DueTasks(s, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, task := range next {
		ids = append(ids, task.ID)
	}
	slices.Sort(ids)
	if n != 1 || !slices.Equal(ids, []string{"other"}) {
		t.Fatalf("recovered %d, next poll claimed %v; operator paused race", n, ids)
	}
}
