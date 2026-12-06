package store

import (
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
)

func TestOpenMem(t *testing.T) {
	s, err := OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
}

func TestGroupCRUD(t *testing.T) {
	s := openMem(t)
	defer s.Close()

	g := core.Group{
		Folder:  "main",
		AddedAt: time.Now(),
	}
	if err := s.PutGroupRow(g); err != nil {
		t.Fatal(err)
	}

	all := s.AllGroups()
	if len(all) != 1 {
		t.Fatalf("expected 1 group, got %d", len(all))
	}
	if _, ok := all["main"]; !ok {
		t.Fatal("group not found by folder key")
	}
}

func TestSessionState(t *testing.T) {
	s := openMem(t)
	defer s.Close()

	s.SetSession("main", "", "sess-1")
	if got, ok := s.GetSession("main", ""); !ok || got != "sess-1" {
		t.Fatalf("expected sess-1, got %q", got)
	}

	s.DeleteSession("main", "")
	if got, _ := s.GetSession("main", ""); got != "" {
		t.Fatalf("expected empty after delete, got %q", got)
	}
}

func TestTaskCRUD(t *testing.T) {
	s := openMem(t)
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
	if err := s.CreateTask(task); err != nil {
		t.Fatal(err)
	}

	got, ok := s.GetTask("t1")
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
	if err := s.SetTaskStatus("t1", TaskStatusFiring); err != nil {
		t.Fatal(err)
	}
	if err := s.RescheduleTask("t1", past.Format(time.RFC3339)); err != nil {
		t.Fatal("RescheduleTask:", err)
	}
	got, ok = s.GetTask("t1")
	if !ok {
		t.Fatal("task not found after update")
	}
	if got.NextRun == nil || got.NextRun.After(now) {
		t.Fatal("next_run should be in the past after update")
	}
}

func TestTaskGetNonexistent(t *testing.T) {
	s := openMem(t)
	defer s.Close()

	_, ok := s.GetTask("does-not-exist")
	if ok {
		t.Fatal("expected not found for nonexistent task")
	}
}

func TestTaskDuplicateID(t *testing.T) {
	s := openMem(t)
	defer s.Close()

	now := time.Now()
	task := core.Task{
		ID: "dup-1", Owner: "main", ChatJID: "tg:1",
		Prompt: "first", Status: "active", Created: now,
	}
	if err := s.CreateTask(task); err != nil {
		t.Fatal(err)
	}
	task.Prompt = "second"
	err := s.CreateTask(task)
	if err == nil {
		t.Fatal("expected error on duplicate task ID")
	}
}

func TestTaskListByFolder(t *testing.T) {
	s := openMem(t)
	defer s.Close()

	now := time.Now()
	s.CreateTask(core.Task{
		ID: "lf-1", Owner: "alpha", ChatJID: "tg:1",
		Prompt: "alpha task", Status: "active", Created: now,
	})
	s.CreateTask(core.Task{
		ID: "lf-2", Owner: "beta", ChatJID: "tg:2",
		Prompt: "beta task", Status: "active", Created: now.Add(time.Second),
	})
	s.CreateTask(core.Task{
		ID: "lf-3", Owner: "alpha", ChatJID: "tg:3",
		Prompt: "alpha task 2", Status: "active", Created: now.Add(2 * time.Second),
	})

	// non-root: filter by folder
	alpha := s.ListTasks("alpha", false)
	if len(alpha) != 2 {
		t.Fatalf("expected 2 alpha tasks, got %d", len(alpha))
	}

	beta := s.ListTasks("beta", false)
	if len(beta) != 1 {
		t.Fatalf("expected 1 beta task, got %d", len(beta))
	}

	// root: all tasks
	all := s.ListTasks("", true)
	if len(all) != 3 {
		t.Fatalf("expected 3 total tasks, got %d", len(all))
	}
}

func TestTaskListEmpty(t *testing.T) {
	s := openMem(t)
	defer s.Close()

	tasks := s.ListTasks("main", false)
	if len(tasks) != 0 {
		t.Fatalf("expected 0 tasks, got %d", len(tasks))
	}

	all := s.ListTasks("", true)
	if len(all) != 0 {
		t.Fatalf("expected 0 tasks (root), got %d", len(all))
	}
}

func TestTaskOneShotNoCron(t *testing.T) {
	s := openMem(t)
	defer s.Close()

	now := time.Now()
	next := now.Add(time.Hour)
	s.CreateTask(core.Task{
		ID: "os-1", Owner: "main", ChatJID: "tg:1",
		Prompt: "run once", NextRun: &next,
		Status: "active", Created: now,
	})

	got, ok := s.GetTask("os-1")
	if !ok {
		t.Fatal("task not found")
	}
	if got.Cron != "" {
		t.Fatalf("cron should be empty for one-shot, got %q", got.Cron)
	}
}

// ROUTING.md — engagement primitives.
func TestEngagement_SetAndCheck(t *testing.T) {
	s := openMem(t)
	defer s.Close()

	now := time.Now()
	if engagedNow(s, "jid1", "") {
		t.Fatal("missing row should be idle")
	}
	if err := s.BumpEngagement("jid1", "", "folderA", now.Add(10*time.Minute)); err != nil {
		t.Fatalf("SetEngagement: %v", err)
	}
	if !engagedNow(s, "jid1", "") {
		t.Fatal("expected engaged after SetEngagement")
	}
	if err := s.BumpEngagement("jid1", "", "folderA", time.Time{}); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if engagedNow(s, "jid1", "") {
		t.Fatal("expected idle after clear")
	}
	if err := s.BumpEngagement("jid1", "", "folderA", now.Add(-time.Second)); err != nil {
		t.Fatalf("past: %v", err)
	}
	if engagedNow(s, "jid1", "") {
		t.Fatal("expected idle for past deadline")
	}
}

// SetLastReply preserves last_reply_id on empty replyID and records the
// folder in engaged_folder. BumpEngagement toggles engaged_until without
// stomping last_reply_id.
func TestEngagement_SetLastReplyAndBump(t *testing.T) {
	s := openMem(t)
	defer s.Close()
	now := time.Now()

	if err := s.SetLastReply("jid1", "", "rid-1", "folderA"); err != nil {
		t.Fatal(err)
	}
	if err := s.BumpEngagement("jid1", "", "folderA", now.Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got := s.LastReplyID("jid1", ""); got != "rid-1" {
		t.Fatalf("last_reply_id = %q", got)
	}
	if !engagedNow(s, "jid1", "") {
		t.Fatal("expected engaged")
	}
	if err := s.BumpEngagement("jid1", "", "folderA", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if got := s.LastReplyID("jid1", ""); got != "rid-1" {
		t.Fatalf("last_reply_id should be preserved, got %q", got)
	}
	if engagedNow(s, "jid1", "") {
		t.Fatal("expected cleared")
	}
}

// The window names its folder with no prior reply: BumpEngagement writes both.
// A SetEngagement on a fresh (jid, topic) still surfaces the folder.
func TestEngagement_WindowNamesItsFolder(t *testing.T) {
	s := openMem(t)
	defer s.Close()
	now := time.Now()

	if e, live := s.Engagement("jid1", ""); live || e.Folder != "" {
		t.Fatalf("empty case = %q, live=%v", e.Folder, live)
	}

	if err := s.BumpEngagement("jid1", "", "folderA", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if e, live := s.Engagement("jid1", ""); !live || e.Folder != "folderA" {
		t.Fatalf("engaged folder (no prior reply) = %q live=%v, want folderA", e.Folder, live)
	}
}

// engagedNow reports whether (jid, topic) has a live window.
func engagedNow(s *Store, jid, topic string) bool {
	_, live := s.Engagement(jid, topic)
	return live
}
