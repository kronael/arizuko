package routd

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/tasks"
)

func TestScheduleTasks(t *testing.T) {
	db, srv, _ := newTestRoutd(t)
	past := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	for _, task := range []core.Task{
		{ID: "once", Owner: "main", ChatJID: "web:main", Prompt: "hello", NextRun: &past, Status: core.TaskActive, ContextMode: "isolated"},
		{ID: "retry", Owner: "main", ChatJID: "web:main", NextRun: &past, Status: core.TaskActive},
		{ID: "cron", Owner: "main", ChatJID: "web:main", Cron: "0 9 * * *", NextRun: &past, Status: core.TaskActive},
	} {
		if err := tasks.CreateTask(store.NewOver(db.Obj()), task); err != nil {
			t.Fatal(err)
		}
	}
	srv.fireTasks()
	appendAccepted(t, srv, "main")
	id := "sched-once@" + past.Format(time.RFC3339)
	msg, ok := messages.MessageByID(db.Store, "main", id)
	if !ok || msg.Sender != "timed-isolated:once" || msg.ForwardedFrom != "web:main" {
		t.Fatalf("message = %+v, found %v", msg, ok)
	}
	once, _ := tasks.GetTask(db.Store, "once")
	if once.Status != core.TaskCompleted {
		t.Fatalf("once = %+v", once)
	}
	for _, id := range []string{"retry", "cron"} {
		if got, _ := tasks.GetTask(db.Store, id); got.Status != core.TaskError {
			t.Fatalf("%s with no prompt = %+v", id, got)
		}
	}
	cronLogs := tasks.ReadTaskRunLogs(store.NewOver(db.Obj()), "cron", 10)
	if len(cronLogs) != 1 || cronLogs[0].Status != "error" {
		t.Fatalf("cron failure logs = %+v", cronLogs)
	}
	onceLogs := tasks.ReadTaskRunLogs(store.NewOver(db.Obj()), "once", 10)
	if len(onceLogs) != 1 || onceLogs[0].Status != "success" {
		t.Fatalf("one-shot logs = %+v", onceLogs)
	}
	logs := tasks.ReadTaskRunLogs(store.NewOver(db.Obj()), "retry", 10)
	if len(logs) != 1 || logs[0].Status != "error" || logs[0].Error == "" {
		t.Fatalf("logs = %+v", logs)
	}
	if srv.schedule.Fired != 3 || srv.schedule.Err == "" || srv.schedule.LastTick.IsZero() {
		t.Fatalf("state = %+v", srv.schedule)
	}
}

func TestScheduleLoopStops(t *testing.T) {
	_, srv, _ := newTestRoutd(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	srv.ScheduleLoop(ctx)
	if srv.schedule.LastTick.IsZero() {
		t.Fatal("startup tick missing")
	}
}

func TestScheduleRetryKeepsMessageIdentity(t *testing.T) {
	db, srv, _ := newTestRoutd(t)
	past := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
	task := core.Task{ID: "retry-id", Owner: "main", ChatJID: "web:main", Prompt: "retry", NextRun: &past, Status: core.TaskActive}
	if err := tasks.CreateTask(store.NewOver(db.Obj()), task); err != nil {
		t.Fatal(err)
	}
	id := "sched-retry-id@" + past.Format(time.RFC3339)
	if err := db.PutMessage(core.Message{ID: id, ChatJID: "main", Sender: core.ScheduledSender, Content: "first", Timestamp: past}); err != nil {
		t.Fatal(err)
	}
	srv.fireTasks()
	appendAccepted(t, srv, "main")
	msg, ok := messages.MessageByID(db.Store, "main", id)
	if !ok || msg.Content != "first" {
		t.Fatalf("retry replaced original: %+v, found %v", msg, ok)
	}
	task, _ = tasks.GetTask(db.Store, task.ID)
	if task.Status != core.TaskCompleted {
		t.Fatalf("task = %+v", task)
	}
}

// A scheduled prompt that reads like a chat command still goes to the agent.
func TestScheduledPromptIsNoChatCommand(t *testing.T) {
	for _, mode := range []string{"group", "isolated"} {
		for _, prompt := range []string{"/ping", "#deploys", "#deploys report"} {
			t.Run(mode+" "+prompt, func(t *testing.T) {
				db, srv, runner := newTestRoutd(t)
				if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
					t.Fatal(err)
				}
				past := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
				task := core.Task{ID: "cmd", Owner: "demo", ChatJID: "demo", ContextMode: mode, Prompt: prompt, NextRun: &past, Status: core.TaskActive}
				if err := tasks.CreateTask(db.Store, task); err != nil {
					t.Fatal(err)
				}
				srv.fireTasks()
				if err := srv.loop.processGroupMessages("demo"); err != nil {
					t.Fatal(err)
				}
				if want := "sched-cmd@" + past.Format(time.RFC3339); runner.gotTurn != want {
					t.Fatalf("turn = %q, want %q", runner.gotTurn, want)
				}
			})
		}
	}
}

// failOneRearm refuses the first write that returns a task to 'active'.
type failOneRearm struct {
	objstore.Store
	failed bool
}

func (s *failOneRearm) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	for _, w := range writes {
		if !s.failed && w.Entity == schema.ScheduledTasks && w.Attrs[schema.AttrTaskStatus] == core.TaskActive {
			s.failed = true
			return false, errors.New("injected re-arm failure")
		}
	}
	return s.Store.GuardedBatch(ctx, checks, writes)
}

func TestScheduleRearmsAfterFailedWrite(t *testing.T) {
	db, srv, _ := newTestRoutd(t)
	past := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	task := core.Task{ID: "recurring", Owner: "main", ChatJID: "web:main", Prompt: "tick", Cron: "0 9 * * *", NextRun: &past, Status: core.TaskActive}
	if err := tasks.CreateTask(db.Store, task); err != nil {
		t.Fatal(err)
	}
	fault := &failOneRearm{Store: db.raw()}
	db.setRaw(fault)
	srv.fireTasks()
	if !fault.failed || srv.schedule.Err == "" {
		t.Fatalf("re-arm did not fail: state = %+v", srv.schedule)
	}
	srv.fireTasks()
	got, _ := tasks.GetTask(db.Store, task.ID)
	if got.Status != core.TaskActive || got.NextRun == nil || !got.NextRun.After(time.Now()) {
		t.Fatalf("task = %+v", got)
	}
	appendAccepted(t, srv, "main")
	msgs, err := messages.MessagesSince(db.Store, "main", time.Time{})
	if err != nil || len(msgs) != 1 || msgs[0].ID != "sched-recurring@"+past.Format(time.RFC3339) {
		t.Fatalf("messages = %+v, %v", msgs, err)
	}
}

// failInbound refuses every inbound write, the store failing under ingress.
type failInbound struct {
	objstore.Store
}

func (s failInbound) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	for _, w := range writes {
		if w.Entity == schema.Inbound {
			return false, errors.New("injected inbound failure")
		}
	}
	return s.Store.GuardedBatch(ctx, checks, writes)
}

func TestScheduleRejectedOneShotStops(t *testing.T) {
	db, srv, _ := newTestRoutd(t)
	past := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	task := core.Task{ID: "invalid", Owner: "main", ChatJID: "web:main", NextRun: &past, Status: core.TaskActive}
	if err := tasks.CreateTask(db.Store, task); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		srv.fireTasks()
	}
	got, _ := tasks.GetTask(db.Store, task.ID)
	logs := tasks.ReadTaskRunLogs(db.Store, task.ID, 10)
	if got.Status != core.TaskError || len(logs) != 1 {
		t.Fatalf("status = %q, attempts = %d", got.Status, len(logs))
	}
}

func TestScheduleFailedOneShotBacksOff(t *testing.T) {
	db, srv, _ := newTestRoutd(t)
	past := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	task := core.Task{ID: "flaky", Owner: "main", ChatJID: "web:main", Prompt: "once", NextRun: &past, Status: core.TaskActive}
	if err := tasks.CreateTask(db.Store, task); err != nil {
		t.Fatal(err)
	}
	healthy := db.raw()
	db.setRaw(failInbound{healthy})
	// due ends the backoff wait, which the test does not sit through.
	due := func() {
		if pending, ok := srv.rearms[task.ID]; ok {
			pending.at = time.Time{}
			srv.rearms[task.ID] = pending
		}
	}
	srv.fireTasks()
	srv.fireTasks()
	if logs := tasks.ReadTaskRunLogs(db.Store, task.ID, 20); len(logs) != 1 {
		t.Fatalf("attempts inside the backoff = %d", len(logs))
	}
	due()
	srv.fireTasks()
	if got := srv.backoff[task.ID]; got.Failures != 2 || time.Until(got.NextAt) <= 30*time.Second {
		t.Fatalf("second backoff = %+v", got)
	}
	db.setRaw(healthy)
	due()
	srv.fireTasks()
	appendAccepted(t, srv, "main")
	got, _ := tasks.GetTask(db.Store, task.ID)
	msgs, err := messages.MessagesSince(db.Store, "main", time.Time{})
	if got.Status != core.TaskCompleted || err != nil || len(msgs) != 1 || msgs[0].ID != "sched-flaky@"+past.Format(time.RFC3339) {
		t.Fatalf("task = %+v, messages = %+v, %v", got, msgs, err)
	}

	task.ID = "dead"
	if err := tasks.CreateTask(db.Store, task); err != nil {
		t.Fatal(err)
	}
	db.setRaw(failInbound{healthy})
	for range 20 {
		srv.fireTasks()
		due()
	}
	got, _ = tasks.GetTask(db.Store, task.ID)
	if logs := tasks.ReadTaskRunLogs(db.Store, task.ID, 20); got.Status != core.TaskError || len(logs) != 10 {
		t.Fatalf("status = %q, attempts = %d", got.Status, len(logs))
	}
}

// recoveryGate holds the recovery query until the test allows it to finish.
type recoveryGate struct {
	objstore.Store
	entered chan struct{}
	release chan struct{}
	tick    chan struct{}
}

func (g *recoveryGate) Query(ctx context.Context, q objstore.Query) ([]objstore.Item, error) {
	if q.Entity == objstore.IndexEntity {
		switch q.Partition {
		case "tasks/firing":
			close(g.entered)
			<-g.release
		case "tasks/due":
			close(g.tick)
		}
	}
	return g.Store.Query(ctx, q)
}

func TestScheduleWaitsForRecovery(t *testing.T) {
	db, srv, _ := newTestRoutd(t)
	gate := &recoveryGate{Store: db.raw(), entered: make(chan struct{}), release: make(chan struct{}), tick: make(chan struct{})}
	db.setRaw(gate)
	loop := srv.loop
	loop.BindServer(srv)
	ctx, cancel := context.WithCancel(context.Background())
	go loop.Run(ctx)
	select {
	case <-gate.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("recovery never queried the tasks/firing index")
	}
	select {
	case <-gate.tick:
		t.Error("scheduler started before recovery finished")
	case <-time.After(100 * time.Millisecond):
	}
	close(gate.release)
	select {
	case <-gate.tick:
	case <-time.After(5 * time.Second):
		t.Error("scheduler did not start after recovery")
	}
	cancel()
	if !loop.Wait(5 * time.Second) {
		t.Fatal("loop did not stop")
	}
}

// A router killed after a tick ingested a one-shot task's message but before
// it re-armed the task leaves the task 'firing'. The restarted router recovers
// it, fires it again under the same sched-<id>@<time> identity, keeps the
// first message and completes the task; a second restart fires nothing.
func TestScheduleRestartRefiresClaimedTask(t *testing.T) {
	db, srv, _ := newTestRoutd(t)
	past := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
	task := core.Task{ID: "crash", Owner: "main", ChatJID: "web:main", Prompt: "again", NextRun: &past, Status: core.TaskActive}
	if err := tasks.CreateTask(store.NewOver(db.Obj()), task); err != nil {
		t.Fatal(err)
	}
	claimed, err := tasks.DueTasks(db.Store, time.Now())
	if err != nil || len(claimed) != 1 {
		t.Fatalf("claim = %+v, %v", claimed, err)
	}
	id := "sched-crash@" + past.Format(time.RFC3339)
	if err := db.PutMessage(core.Message{ID: id, ChatJID: "main", Sender: core.ScheduledSender, Content: "first", Timestamp: past}); err != nil {
		t.Fatal(err)
	}
	restart := func() scheduleState {
		srv.scheduleMu.Lock()
		srv.schedule = scheduleState{}
		srv.scheduleMu.Unlock()
		loop := NewLoop(db, &stubRunner{t: t}, LoopConfig{})
		loop.StopQueue()
		loop.BindServer(srv)
		ctx, cancel := context.WithCancel(context.Background())
		go loop.Run(ctx)
		deadline := time.Now().Add(5 * time.Second)
		var state scheduleState
		for state.LastTick.IsZero() && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
			srv.scheduleMu.Lock()
			state = srv.schedule
			srv.scheduleMu.Unlock()
		}
		cancel()
		if !loop.Wait(5 * time.Second) {
			t.Fatal("loop did not stop")
		}
		return state
	}
	if state := restart(); state.Fired != 1 || state.Err != "" {
		t.Fatalf("first restart = %+v", state)
	}
	msgs, err := messages.MessagesSince(db.Store, "main", time.Time{})
	if err != nil || len(msgs) != 1 || msgs[0].ID != id || msgs[0].Content != "first" {
		t.Fatalf("messages = %+v, %v", msgs, err)
	}
	got, _ := tasks.GetTask(db.Store, task.ID)
	if got.Status != core.TaskCompleted {
		t.Fatalf("task = %+v", got)
	}
	if state := restart(); state.Fired != 0 || state.LastTick.IsZero() {
		t.Fatalf("second restart = %+v", state)
	}
}
