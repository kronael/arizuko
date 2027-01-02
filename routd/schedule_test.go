package routd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/objstore"
	apiv1 "github.com/kronael/arizuko/routd/api/v1"
	"github.com/kronael/arizuko/routd/turn"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/tasks"
	"github.com/kronael/arizuko/store/turns"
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
	if len(onceLogs) != 1 || onceLogs[0].Status != tasks.RunQueued {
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

// The run log says how the turn ended, never that the prompt was accepted: a turn
// that fails, or ends with nothing said, reads as an error.
func TestScheduledRunLogsItsOutcome(t *testing.T) {
	for name, c := range map[string]struct {
		result        *apiv1.TurnResult
		status, inErr string
		note          string
		seen          string
	}{
		"success":               {&apiv1.TurnResult{Status: "success", Command: &apiv1.CommandOutcome{Changed: true, Seen: "0 new"}}, tasks.RunSuccess, "", "changed", "0 new"},
		"spent budget":          {&apiv1.TurnResult{Status: "budget", Command: &apiv1.CommandOutcome{Changed: true, Seen: "0 new"}}, tasks.RunError, "Budget", "changed", "0 old"},
		"no result":             {nil, tasks.RunError, "without a result", "", "0 old"},
		"stopped":               {&apiv1.TurnResult{Status: "stop"}, tasks.RunError, "without a result", "", "0 old"},
		"command unchanged":     {&apiv1.TurnResult{Status: "success", Command: &apiv1.CommandOutcome{Seen: "0 old"}}, tasks.RunSuccess, "", "unchanged", "0 old"},
		"command fails, silent": {&apiv1.TurnResult{Status: "success", Command: &apiv1.CommandOutcome{Exit: 2, Seen: "2 old"}}, tasks.RunError, "exits 2", "unchanged", "2 old"},
	} {
		t.Run(name, func(t *testing.T) {
			db, srv, _ := newTestRoutd(t)
			if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
				t.Fatal(err)
			}
			past := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
			task := core.Task{ID: "demo-mem-0", Owner: "demo", ChatJID: "demo", ContextMode: "isolated", Prompt: "check", Command: "./check.sh", NextRun: &past, Status: core.TaskActive}
			if err := tasks.CreateTask(db.Store, task); err != nil {
				t.Fatal(err)
			}
			if err := tasks.RecordTaskRun(db.Store, tasks.TaskRunLog{TaskID: task.ID, Status: tasks.RunSuccess, CommandSeen: "0 old"}); err != nil {
				t.Fatal(err)
			}
			task.CommandSeen = "0 old"
			turnID := core.ScheduledTurnID(task.ID, past)
			var got runedv1.RunRequest
			srv.loop.runner = runnerFn(func(ctx context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
				got = req
				if c.result != nil && c.result.Status == "stop" {
					return runedv1.RunOutcome{}, context.Canceled
				}
				if c.result != nil {
					c.result.TurnID = turnID
					if _, err := srv.recordTurnResult(turnID, *c.result); err != nil {
						t.Error(err)
					}
				}
				return runedv1.RunOutcome{RunID: "r1", Outcome: runedv1.OutcomeOK}, nil
			})
			srv.fireTasks()
			if err := srv.loop.processGroupMessages("demo"); err != nil {
				t.Fatal(err)
			}
			if got.Command != task.Command || got.CommandSeen != task.CommandSeen {
				t.Errorf("run request carries command %q seen %q", got.Command, got.CommandSeen)
			}
			logs := tasks.ReadTaskRunLogs(db.Store, task.ID, 10)
			if len(logs) != 3 || logs[1].Status != tasks.RunQueued {
				t.Fatalf("logs = %+v, want the outcome over the queued row", logs)
			}
			if logs[0].Status != c.status || !strings.Contains(logs[0].Error, c.inErr) || logs[0].Result != c.note {
				t.Fatalf("outcome = %+v, want %s with %q and %q", logs[0], c.status, c.inErr, c.note)
			}
			if after, _ := tasks.GetTask(db.Store, task.ID); after.CommandSeen != c.seen {
				t.Errorf("command seen = %q, want %q", after.CommandSeen, c.seen)
			}
		})
	}
}

// A compaction that reports success must have logged its outcome in this run.
func TestCompactionTaskOutcomeChecksCompactLog(t *testing.T) {
	for name, c := range map[string]struct {
		result, logged string
		age            time.Duration
		status, inErr  string
	}{
		"no log":            {"success", "", 0, tasks.RunError, ".compact-log.jl"},
		"written":           {"success", "WRITE", 0, tasks.RunSuccess, ""},
		"nothing to do":     {"success", "SKIP_NO_SOURCES", 0, tasks.RunSuccess, ""},
		"validation failed": {"success", "SKIP_VALIDATION_FAIL", 0, tasks.RunError, "validation"},
		"an earlier run":    {"success", "WRITE", time.Hour, tasks.RunError, ".compact-log.jl"},
		"spent budget":      {"budget", "", 0, tasks.RunError, "Budget"},
	} {
		t.Run(name, func(t *testing.T) {
			db, srv, _ := newTestRoutd(t)
			groupsDir := t.TempDir()
			srv.SetDirs(groupsDir, "")
			if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
				t.Fatal(err)
			}
			past := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
			task := core.Task{ID: "demo-mem-0", Owner: "demo", ChatJID: "demo", ContextMode: "isolated", Prompt: "/compact-memories episodes day", NextRun: &past, Status: core.TaskActive}
			if err := tasks.CreateTask(db.Store, task); err != nil {
				t.Fatal(err)
			}
			turnID := core.ScheduledTurnID(task.ID, past)
			srv.loop.runner = runnerFn(func(context.Context, runedv1.RunRequest) (runedv1.RunOutcome, error) {
				if c.logged != "" {
					dir := filepath.Join(groupsDir, "demo", "episodes")
					if err := os.MkdirAll(dir, 0o755); err != nil {
						t.Error(err)
					}
					if err := os.WriteFile(filepath.Join(dir, ".compact-log.jl"), fmt.Appendf(nil, `{"ts":%q,"outcome":%q}`+"\n",
						time.Now().Add(-c.age).UTC().Format(time.RFC3339), c.logged), 0o644); err != nil {
						t.Error(err)
					}
				}
				if _, err := srv.recordTurnResult(turnID, apiv1.TurnResult{TurnID: turnID, Status: c.result}); err != nil {
					t.Error(err)
				}
				return runedv1.RunOutcome{RunID: "r1", Outcome: runedv1.OutcomeOK}, nil
			})
			srv.fireTasks()
			if err := srv.loop.processGroupMessages("demo"); err != nil {
				t.Fatal(err)
			}
			logs := tasks.ReadTaskRunLogs(db.Store, task.ID, 10)
			if len(logs) != 2 || logs[0].Status != c.status || !strings.Contains(logs[0].Error, c.inErr) {
				t.Fatalf("logs = %+v, want %s with %q", logs, c.status, c.inErr)
			}
		})
	}
}

// A continuation is a turn of its own: the line the fire turn wrote before the
// checkpoint is still this run's.
func TestCompactionTaskContinuationKeepsTheFireTurnsLog(t *testing.T) {
	db := memDB(t)
	if err := tasks.CreateTask(db.Store, core.Task{ID: "weekly", Owner: "demo", ChatJID: "demo", Prompt: "/compact-memories diary week", Cron: "0 3 * * 1", Status: core.TaskActive}); err != nil {
		t.Fatal(err)
	}
	fired := time.Now().UTC().Add(-time.Minute)
	if err := tasks.RecordTaskRun(db.Store, tasks.TaskRunLog{TaskID: "weekly", Status: tasks.RunQueued, RunAt: fired}); err != nil {
		t.Fatal(err)
	}
	groupsDir := t.TempDir()
	dir := filepath.Join(groupsDir, "demo", "diary")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	line := fmt.Sprintf(`{"ts":%q,"outcome":"WRITE"}`+"\n", fired.Add(10*time.Second).Format(time.RFC3339))
	if err := os.WriteFile(filepath.Join(dir, ".compact-log.jl"), []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	next := turns.TurnContext{TurnID: core.CheckpointPrefix + "x", TriggerMsgID: core.ScheduledTurnID("weekly", fired), Folder: "demo", StartedAt: time.Now()}
	turn.RecordTaskOutcome(db.Store, groupsDir, next, tasks.RunSuccess, "", nil)
	if task, _ := tasks.GetTask(db.Store, "weekly"); task.LastStatus != tasks.RunSuccess {
		t.Fatalf("task = %+v, want success", task)
	}
}

// A memory task posts to no chat; a task that reminds someone does.
func TestScheduledRunOfAMemoryTaskPostsToNoChat(t *testing.T) {
	const chat = "telegram:group/1"
	for name, c := range map[string]struct {
		prompt, mode string
		silent       bool
	}{
		"memory task":          {"/compact-memories episodes day", "isolated", true},
		"memory task in group": {"/compact-memories diary week", "group", true},
		"reminder":             {"remind them of the standup", "group", false},
		"isolated reminder":    {"remind them of the standup", "isolated", false},
	} {
		t.Run(name, func(t *testing.T) {
			db, loop, _ := recLoop(t)
			srv := NewServer(db, loop, nil, nil, 0, "")
			if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
				t.Fatal(err)
			}
			doSetRoutes(t, db, []core.Route{{Match: "chat_jid=" + chat, Target: "demo"}})
			past := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
			if err := tasks.CreateTask(db.Store, core.Task{ID: "demo-mem-0", Owner: "demo", ChatJID: chat, ContextMode: c.mode, Prompt: c.prompt, NextRun: &past, Status: core.TaskActive}); err != nil {
				t.Fatal(err)
			}
			ran := false
			loop.srv = srv
			loop.runner = runnerFn(func(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
				ran = true
				ipcDir, err := loop.folders.IpcPath("demo")
				if err != nil {
					return runedv1.RunOutcome{}, err
				}
				sock := groupfolder.IpcSocket(groupfolder.TurnIpcDir(ipcDir, req.TurnID))
				_, errText := callToolOverSock(t, sock, "reply",
					map[string]any{"chatJid": chat, "text": "done", "output_type": "plain"})
				if strings.Contains(errText, "silent scheduled task") != c.silent {
					t.Errorf("reply = %q, want silent %v", errText, c.silent)
				}
				return runedv1.RunOutcome{RunID: "r", Outcome: runedv1.OutcomeOK}, nil
			})
			srv.fireTasks()
			for _, jid := range []string{chat, "demo"} {
				if err := loop.processAndReplay(jid); err != nil {
					t.Fatal(err)
				}
			}
			if !ran {
				t.Fatal("the task's turn did not run")
			}
		})
	}
}

// A continuation of a memory task has a turn id of its own and stays silent.
func TestContinuationOfAMemoryTaskIsSilent(t *testing.T) {
	db := memDB(t)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	if err := tasks.CreateTask(db.Store, core.Task{ID: "mem", Owner: "demo", ChatJID: "demo", ContextMode: "group", Prompt: "/compact-memories diary week", Status: core.TaskActive}); err != nil {
		t.Fatal(err)
	}
	next := core.CheckpointPrefix + "x"
	if _, err := turns.OpenTurnContext(db.Store, next, "demo", "", "demo", core.ScheduledSender, "", nil); err != nil {
		t.Fatal(err)
	}
	if err := turns.SetTurnTriggerMsg(db.Store, next, core.ScheduledTurnID("mem", time.Now())); err != nil {
		t.Fatal(err)
	}
	if !isSilentScheduledTurn(db.Store, turnMCP{turnID: next, trigger: core.ScheduledSender, folder: "demo"}) {
		t.Fatal("the continuation may post to a chat")
	}
}

// A continuation logs for the task of its trigger and cannot turn the failure of
// the run's command into a success. Another turn logs nothing.
func TestScheduledContinuationLogsForItsTask(t *testing.T) {
	db := memDB(t)
	if err := tasks.CreateTask(db.Store, core.Task{ID: "daily", Owner: "demo", ChatJID: "demo", Prompt: "p", Cron: "0 9 * * *", Status: core.TaskActive}); err != nil {
		t.Fatal(err)
	}
	first := turns.TurnContext{TurnID: core.ScheduledTurnID("daily", time.Now()), StartedAt: time.Now()}
	next := turns.TurnContext{TurnID: core.CheckpointPrefix + "x", TriggerMsgID: first.TurnID, StartedAt: time.Now()}
	health := func() string {
		task, _ := tasks.GetTask(db.Store, "daily")
		return tasks.Health(task, time.Now())
	}
	turn.RecordTaskOutcome(db.Store, "", turns.TurnContext{TurnID: "m1", TriggerMsgID: "m1"}, tasks.RunSuccess, "", nil)
	if got := health(); got != "no run yet" {
		t.Fatalf("another turn changed the task: %q", got)
	}
	queued := func() {
		if err := tasks.RecordTaskRun(db.Store, tasks.TaskRunLog{TaskID: "daily", Status: tasks.RunQueued, RunAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	queued()
	turn.RecordTaskOutcome(db.Store, "", first, tasks.RunSuccess, "", &apiv1.CommandOutcome{Exit: 2, Changed: true})
	turn.RecordTaskOutcome(db.Store, "", next, tasks.RunSuccess, "", nil)
	if got := health(); !strings.HasPrefix(got, "failing") || !strings.Contains(got, "exits 2") {
		t.Fatalf("health = %q, want the command's failure", got)
	}
	queued()
	turn.RecordTaskOutcome(db.Store, "", next, tasks.RunSuccess, "", nil)
	if got := health(); !strings.HasPrefix(got, "ok") {
		t.Fatalf("health of the next run = %q, want ok", got)
	}
}

// A command task runs isolated, and differs from one with another command.
func TestScheduleTaskTakesACommand(t *testing.T) {
	db := memDB(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	grantMCPTools(t, db, "demo", "schedule_task", "inspect_tasks")
	srv := NewServer(db, nil, &recChannel{}, nil, 0, "")
	ipcDir := filepath.Join(t.TempDir(), "ipc", "demo")
	stop, err := srv.ServeTurnMCP(turnMCP{folder: "demo", chatJID: "demo", turnID: "t1", trigger: "u1"}, ipcDir)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	sock := groupfolder.IpcSocket(ipcDir)
	ids := map[any]bool{}
	for _, command := range []string{"./a.sh", "./b.sh", "./a.sh"} {
		out, e := callToolOverSock(t, sock, "schedule_task", map[string]any{"targetJid": "demo", "prompt": "say what changed", "cron": "0 9 * * *", "contextMode": "group", "command": command})
		if e != "" {
			t.Fatal(e)
		}
		ids[out["taskId"]] = true
		if task, _ := tasks.GetTask(db.Store, out["taskId"].(string)); task.Command != command || task.ContextMode != "isolated" {
			t.Errorf("task = %+v", task)
		}
	}
	if len(ids) != 2 {
		t.Errorf("%d tasks for two commands, want 2", len(ids))
	}
	out, e := callToolOverSock(t, sock, "inspect_tasks", nil)
	health, _ := out["health"].(map[string]any)
	if e != "" || len(health) != 2 {
		t.Errorf("health = %v err=%q, want one entry per task", out["health"], e)
	}
}

// A turn hands work over to a pull request with a one-shot task: it runs in the
// folder that holds the pull request, although a plain message there is only
// observed, and what it replies lands on the pull request.
func TestAOneShotTaskAnswersInThePullRequest(t *testing.T) {
	db, srv, _ := newTestRoutd(t)
	const pull = "github:acme/app/pr/428"
	for _, route := range []core.Route{
		{Seq: 0, Match: "chat_jid=" + pull + " verb=mention", Target: "main"},
		{Seq: 1, Match: "chat_jid=" + pull, Target: "main?observe"},
	} {
		if _, err := routes.AddRoute(db.Store, route); err != nil {
			t.Fatal(err)
		}
	}
	due := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
	if err := tasks.CreateTask(db.Store, core.Task{ID: "handover", Owner: routes.DefaultFolderForJID(db.Store, pull), ChatJID: pull,
		Prompt: "Read ~/workspace/handover/428.md and do what it says.", NextRun: &due,
		Status: core.TaskActive, ContextMode: "isolated"}); err != nil {
		t.Fatal(err)
	}
	srv.fireTasks()
	appendAccepted(t, srv, "main")
	message, exists := messages.MessageByID(db.Store, "main", core.ScheduledTurnID("handover", due))
	if !exists || message.ForwardedFrom != pull {
		t.Fatalf("the task wrote no turn of the folder that returns to the pull request: %+v", message)
	}
	place, err := turn.PlaceDelivery(db.Store, turns.TurnContext{Folder: "main", ChatJID: "main", ReturnTo: message.ForwardedFrom}, "main", "", true)
	if err != nil || place.JID != pull {
		t.Fatalf("a reply goes to %q, want %q (%v)", place.JID, pull, err)
	}
}
