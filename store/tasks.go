package store

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
)

const (
	attrTaskOwner       = "owner"
	attrTaskChatJID     = "chat_jid"
	attrTaskPrompt      = "prompt"
	attrTaskCron        = "cron"
	attrTaskNextRun     = "next_run"
	attrTaskStatus      = "status"
	attrTaskCreatedAt   = "created_at"
	attrTaskContextMode = "context_mode"
)

const TaskContextGroup = "group"

func (s *Store) ResumeTaskInto(ws *WriteSet, t core.Task, refused error) error {
	if t.Status != core.TaskPaused {
		return nil
	}
	var next *string
	if t.Cron != "" {
		cleared := ""
		next = &cleared
	}
	return s.MoveTaskInto(ws, t, core.TaskActive, next, refused)
}

const TaskStatusFiring = "firing"

func taskKey(id string) (objstore.Key, error) {
	if id == "" {
		return objstore.Key{}, fmt.Errorf("scheduled task carries no id, which is its coordinate")
	}
	return objstore.Key{Partition: OwnerRoutd, Sort: id}, nil
}

func taskFrom(it objstore.Item) core.Task {
	t := core.Task{
		ID:          it.Key.Sort,
		Owner:       it.Attrs[attrTaskOwner],
		ChatJID:     it.Attrs[attrTaskChatJID],
		Prompt:      it.Attrs[attrTaskPrompt],
		Cron:        it.Attrs[attrTaskCron],
		Status:      it.Attrs[attrTaskStatus],
		ContextMode: it.Attrs[attrTaskContextMode],
	}
	t.Created, _ = time.Parse(core.TSLayout, it.Attrs[attrTaskCreatedAt])
	if run, ok := taskNextRun(it); ok {
		t.NextRun = &run
	}
	if t.ContextMode == "" {
		t.ContextMode = TaskContextGroup
	}
	return t
}

func taskNextRun(it objstore.Item) (time.Time, bool) {
	raw := it.Attrs[attrTaskNextRun]
	if raw == "" {
		return time.Time{}, false
	}
	run, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, false
	}
	return run, true
}

func taskAttrs(t core.Task) map[string]string {
	created := t.Created
	if created.IsZero() {
		created = time.Now()
	}
	mode := t.ContextMode
	if mode == "" {
		mode = TaskContextGroup
	}
	attrs := map[string]string{
		attrTaskCreatedAt:   core.TS(created),
		attrTaskContextMode: mode,
	}
	setAttr(attrs, attrTaskOwner, t.Owner)
	setAttr(attrs, attrTaskChatJID, t.ChatJID)
	setAttr(attrs, attrTaskPrompt, t.Prompt)
	setAttr(attrs, attrTaskStatus, t.Status)
	setAttr(attrs, attrTaskCron, t.Cron)
	if t.NextRun != nil {
		attrs[attrTaskNextRun] = t.NextRun.Format(time.RFC3339)
	}
	return attrs
}

func (s *Store) allTasks(ctx context.Context) ([]objstore.Item, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: ScheduledTasks, Partition: OwnerRoutd,
	})
	if err != nil {
		return nil, fmt.Errorf("read scheduled tasks: %w", err)
	}
	return items, nil
}

// CreateTask inserts one scheduled task: the ONE insert store owns. It emits
// no audit row, because dashd's form and routd's `/v1` resource each emit
// their own. A refusal is an ERROR: the id is a caller-chosen handle, and a
// create that silently replaced one would take over a live schedule's prompt
// and cron under the operator who owns it.
func (s *Store) CreateTask(t core.Task) error {
	w, err := taskCreate(t)
	if err != nil {
		return err
	}
	committed, err := s.TryWriteEntities(context.Background(), nil, w)
	if err != nil {
		return err
	}
	return taskCreateRefusal(committed, t.ID)
}

func taskCreate(t core.Task) (objstore.Write, error) {
	key, err := taskKey(t.ID)
	if err != nil {
		return objstore.Write{}, err
	}
	return objstore.Write{
		Op: objstore.Put, Entity: ScheduledTasks, Key: key, Attrs: taskAttrs(t),
		Cond: objstore.Cond{Item: objstore.ItemAbsent},
	}, nil
}

func taskCreateRefusal(committed bool, id string) error {
	if committed {
		return nil
	}
	return fmt.Errorf("scheduled task %q already exists", id)
}

// SetTaskStatus updates one task's status. It exists for the status half of
// the DueTasks contract (a paused task leaves the due set, a resumed one
// returns); the agent's pause and resume reach routd's `/v1` resource. A
// missing task is an ERROR: it has not been paused.
func (s *Store) SetTaskStatus(id, status string) error {
	key, err := taskKey(id)
	if err != nil {
		return err
	}
	err = s.WriteEntities(context.Background(), nil, objstore.Write{
		Op: objstore.Update, Entity: ScheduledTasks, Key: key,
		Attrs: map[string]string{attrTaskStatus: status},
	})
	return err
}

// RescheduleTask re-arms a fired task WITHOUT an audit_log row: the write half
// of the scheduler, behind POST /v1/tasks/{id}/reschedule. A non-empty
// nextRun is stored verbatim (a retry of the same fire). An empty one is the
// task's own cron read forward: the next instant for a recurring task, no
// further run and status 'completed' for a one-shot, status 'error' for a cron
// that will not parse. The write is CONDITIONAL on the task still being
// 'firing': a task deleted since the claim stays deleted, and a pause_task or a
// reschedule_task written in the window between the claim and this re-arm is the
// job's word and is not undone.
func (s *Store) RescheduleTask(id, nextRun string) error {
	t, ok, err := s.TaskByID(id)
	if err != nil || !ok {
		return err
	}
	key, err := taskKey(id)
	if err != nil {
		return err
	}
	w := objstore.Write{
		Op: objstore.Update, Entity: ScheduledTasks, Key: key,
		Attrs: map[string]string{attrTaskStatus: core.TaskActive},
		Cond: objstore.Cond{Where: []objstore.Cmp{
			{Attr: attrTaskStatus, Op: objstore.Eq, Value: TaskStatusFiring},
		}},
	}
	if nextRun != "" {
		w.Attrs[attrTaskNextRun] = nextRun
		return s.writeRearm(w)
	}
	next, err := core.NextRun(t.Cron, core.Timezone())
	switch {
	case errors.Is(err, core.ErrNoSchedule):
		w.Attrs[attrTaskStatus] = core.TaskCompleted
		w.Remove = []string{attrTaskNextRun}
	case err != nil:
		w.Attrs[attrTaskStatus] = core.TaskError
		w.Remove = []string{attrTaskNextRun}
		logBadCron(t)
	default:
		w.Attrs[attrTaskNextRun] = next.Format(time.RFC3339)
	}
	return s.writeRearm(w)
}

func (s *Store) writeRearm(w objstore.Write) error {
	// A refusal is the task having left 'firing'; its new state stands.
	_, err := s.TryWriteEntities(context.Background(), nil, w)
	return err
}

// logBadCron is the loud half of a recurring task whose cron will not parse.
// Leaving it ('active', no next_run) is the one state nothing recovers from:
// the row reports itself as scheduled and is never claimed (BUGS L74; sloth and
// marinade carried 14 such rows, dead since June and invisible). A bad cron is a
// misconfiguration, not a transient fault, so it stops with status 'error'.
func logBadCron(t core.Task) {
	slog.Error("task cron will not parse; marking it error rather than leaving it active with no next run",
		"task", t.ID, "cron", t.Cron, "jid", t.ChatJID)
}

func attrIs(name, value string) objstore.Cmp {
	if value == "" {
		return objstore.Cmp{Attr: name, Op: objstore.Absent}
	}
	return objstore.Cmp{Attr: name, Op: objstore.Eq, Value: value}
}

// MoveTaskInto buffers the move of one task into `to` on the caller's write
// set: the three state transitions dashd's operator pages make, each riding
// one batch with its own audit row.
//
// `t` is the task the caller READ, and the write is CONDITIONED on the status
// the transition starts from and the cron a next_run was computed from: a task
// another surface moved in between answers false rather than being moved
// twice, and a task cannot resume against a cron line that changed underneath
// it. nextRun nil leaves the fire time alone; a non-nil empty one TAKES THE
// ATTRIBUTE AWAY. Which statuses a task may move FROM is the caller's state
// machine; refused is what the CONDITION failing means.
func (s *Store) MoveTaskInto(ws *WriteSet, t core.Task, to string,
	nextRun *string, refused error) error {
	key, err := taskKey(t.ID)
	if err != nil {
		return err
	}
	w := objstore.Write{
		Op: objstore.Update, Entity: ScheduledTasks, Key: key,
		Attrs: map[string]string{attrTaskStatus: to},
		Cond: objstore.Cond{Where: []objstore.Cmp{
			attrIs(attrTaskStatus, t.Status),
			attrIs(attrTaskCron, t.Cron),
		}},
	}
	if nextRun != nil {
		if *nextRun == "" {
			w.Remove = []string{attrTaskNextRun}
		} else {
			w.Attrs[attrTaskNextRun] = *nextRun
		}
	}
	return ws.AddGuarded(refused, w)
}

// RecoverFiringTasks re-arms tasks stranded in 'firing' by a crash between
// claim and reschedule: the poll only claims 'active' rows, so a stuck task
// never fires again (main/trading's daily compaction stayed stranded for days
// after a restart storm). Call ONLY at startup: nothing is legitimately
// mid-fire then, which is what makes the unconditional write safe.
func (s *Store) RecoverFiringTasks() (int64, error) {
	ctx := context.Background()
	items, err := objstore.IndexItems(ctx, s.Obj(), "tasks/firing", objstore.KeyPredicate{}, 0)
	if err != nil {
		return 0, fmt.Errorf("read firing tasks: %w", err)
	}
	writes := make([]objstore.Write, 0, len(items))
	for _, it := range items {
		writes = append(writes, objstore.Write{
			Op: objstore.Update, Entity: ScheduledTasks, Key: it.Key,
			Attrs: map[string]string{attrTaskStatus: core.TaskActive},
		})
	}
	if len(writes) == 0 {
		return 0, nil
	}
	n, err := s.applyInChunks(ctx, "recover firing tasks", writes)
	return int64(n), err
}

// DueTasks claims active tasks whose next_run has passed, marking them
// 'firing' so concurrent pollers skip them, and returns them: the read half of
// the scheduler, behind GET /v1/tasks/due. The claim is per task and
// CONDITIONAL on the status still being 'active', so a task another poller
// took in between is dropped from the answer rather than fired twice.
func (s *Store) DueTasks(now time.Time) ([]core.Task, error) {
	ctx := context.Background()
	items, err := objstore.IndexItems(ctx, s.Obj(), "tasks/due",
		objstore.KeyPredicate{Op: objstore.LtKey, Value: core.TS(now) + "\x7f"}, 0)
	if err != nil {
		return nil, fmt.Errorf("read due tasks: %w", err)
	}
	var out []core.Task
	for _, it := range items {
		if it.Attrs[attrTaskStatus] != core.TaskActive {
			continue
		}
		if it.Attrs[attrTaskNextRun] == "" {
			if err := s.fillNextRun(ctx, it); err != nil {
				slog.Error("fill next_run failed; the task waits for the next poll", "err", err)
			}
			continue
		}
		run, ok := taskNextRun(it)
		if !ok || run.After(now) {
			continue
		}
		claimed, err := s.TryWriteEntities(ctx, nil, objstore.Write{
			Op: objstore.Update, Entity: ScheduledTasks, Key: it.Key,
			Attrs: map[string]string{attrTaskStatus: TaskStatusFiring},
			Cond: objstore.Cond{Where: []objstore.Cmp{
				{Attr: attrTaskStatus, Op: objstore.Eq, Value: core.TaskActive},
				attrIs(attrTaskNextRun, it.Attrs[attrTaskNextRun]),
			}},
		})
		if err != nil {
			return nil, fmt.Errorf("claim task %q: %w", it.Key.Sort, err)
		}
		if !claimed {
			continue
		}
		t := taskFrom(it)
		t.Status = TaskStatusFiring
		out = append(out, t)
	}
	return out, nil
}

func (s *Store) fillNextRun(ctx context.Context, it objstore.Item) error {
	t := taskFrom(it)
	w := objstore.Write{
		Op: objstore.Update, Entity: ScheduledTasks, Key: it.Key,
		Cond: objstore.Cond{Where: []objstore.Cmp{
			{Attr: attrTaskStatus, Op: objstore.Eq, Value: core.TaskActive},
			attrIs(attrTaskNextRun, ""),
		}},
	}
	next, err := core.NextRun(t.Cron, core.Timezone())
	switch {
	case errors.Is(err, core.ErrNoSchedule):
		w.Attrs = map[string]string{attrTaskStatus: core.TaskError}
		slog.Error("active task has no cron and no next_run, so it can never fire; marking it error",
			"task", t.ID, "jid", t.ChatJID)
	case err != nil:
		w.Attrs = map[string]string{attrTaskStatus: core.TaskError}
		logBadCron(t)
	default:
		w.Attrs = map[string]string{attrTaskNextRun: next.Format(time.RFC3339)}
	}
	// A refusal is a concurrent poller's fill, an explicit next_run or a status
	// change winning the race: the task is no longer this poll's to fill.
	if _, err := s.TryWriteEntities(ctx, nil, w); err != nil {
		return fmt.Errorf("fill next_run of task %q: %w", t.ID, err)
	}
	return nil
}

func (s *Store) GetTask(id string) (core.Task, bool) {
	t, ok, err := s.TaskByID(id)
	if err != nil {
		return core.Task{}, false
	}
	return t, ok
}

// TaskByID answers the task one id names, and SEPARATES "no such task" from
// "the partition could not be read": an operator told "no such task" about
// one that still fires goes and creates a second.
func (s *Store) TaskByID(id string) (core.Task, bool, error) {
	key, err := taskKey(id)
	if err != nil {
		return core.Task{}, false, err
	}
	items, err := s.Obj().Query(context.Background(), objstore.Query{
		Entity: ScheduledTasks, Partition: OwnerRoutd,
		Key: objstore.KeyPredicate{Op: objstore.ExactKey, Value: key.Sort},
	})
	if err != nil {
		return core.Task{}, false, fmt.Errorf("read task %q: %w", id, err)
	}
	if len(items) == 0 {
		return core.Task{}, false, nil
	}
	return taskFrom(items[0]), true, nil
}

// ListTasks returns one owner's tasks, newest first, or every task for a root
// caller. `owner` is an attribute, so this reads the partition and filters;
// `created_at` DESC is applied after the read.
func (s *Store) ListTasks(folder string, isRoot bool) []core.Task {
	tasks, _ := s.ListTasksChecked(folder, isRoot)
	return tasks
}

// ListTasksChecked returns the task list or its read failure.
func (s *Store) ListTasksChecked(folder string, isRoot bool) ([]core.Task, error) {
	owner := folder
	if isRoot {
		owner = ""
	}
	items, err := s.allTasks(context.Background())
	if err != nil {
		return nil, err
	}
	var out []core.Task
	for _, it := range items {
		if owner != "" && it.Attrs[attrTaskOwner] != owner {
			continue
		}
		out = append(out, taskFrom(it))
	}

	slices.SortStableFunc(out, func(a, b core.Task) int { return b.Created.Compare(a.Created) })
	return out, nil
}

func (s *Store) CountActiveTasks() int {
	items, err := s.Obj().Query(context.Background(), objstore.Query{
		Entity: ScheduledTasks, Partition: OwnerRoutd,
		Where: []objstore.Cmp{{Attr: attrTaskStatus, Op: objstore.Eq, Value: core.TaskActive}},
	})
	if err != nil {
		return 0
	}
	return len(items)
}

var defaultTasks = [...]struct{ prompt, cron string }{
	{"/compact-memories episodes day", "0 2 * * *"},
	{"/compact-memories episodes week", "0 3 * * 1"},
	{"/compact-memories episodes month", "0 4 1 * *"},
	{"/compact-memories diary week", "0 3 * * 1"},
	{"/compact-memories diary month", "0 4 1 * *"},
	{"/compact-memories diary day", "0 1 * * *"},
	{"/users sweep", "0 5 * * 1"},
	{"/find stale", "0 5 * * 4"},
}

const defaultsSeededBeforeMarker = 5

// SeedDefaultTasks inserts the memory-upkeep tasks for a new group.
// Idempotent: each write is create-if-absent, so a task an operator has since
// edited survives a re-seed. One write per task rather than one batch: a batch
// is all-or-nothing, so a single task already there would refuse the others.
func (s *Store) SeedDefaultTasks(folder, chatJID string) error {
	return s.seedDefaultTasks(context.Background(), folder, chatJID, 0)
}

// MigrateDefaultTasks gives every group the default tasks past the count its
// marker records, then records the full count. A task's index is its id
// suffix, so a new default goes at the end of the list. A store with no marker
// holds the first five on each group, the set group creation seeded before the
// marker existed. A default an operator deleted is not seeded again.
func (s *Store) MigrateDefaultTasks(ctx context.Context) error {
	marker := objstore.Key{Partition: OwnerRoutd, Sort: "default-tasks"}
	items, err := s.obj.Query(ctx, objstore.Query{
		Entity: Counters, Partition: OwnerRoutd,
		Key: objstore.KeyPredicate{Op: objstore.ExactKey, Value: marker.Sort},
	})
	if err != nil {
		return err
	}
	seeded := defaultsSeededBeforeMarker
	if len(items) != 0 {
		if seeded, err = strconv.Atoi(items[0].Attrs["seeded"]); err != nil {
			return fmt.Errorf("default-tasks marker: %w", err)
		}
	}
	if seeded >= len(defaultTasks) {
		return nil
	}
	folders, err := s.GroupFolders(0)
	if err != nil {
		return err
	}
	for _, folder := range folders {
		if err := s.seedDefaultTasks(ctx, folder, folder, seeded); err != nil {
			return err
		}
	}
	return s.WriteEntities(ctx, nil, objstore.Write{
		Op: objstore.Put, Entity: Counters, Key: marker,
		Attrs: map[string]string{"seeded": strconv.Itoa(len(defaultTasks))},
	})
}

func (s *Store) seedDefaultTasks(ctx context.Context, folder, chatJID string, from int) error {
	now := time.Now()
	for i := from; i < len(defaultTasks); i++ {
		t := defaultTasks[i]
		id := folder + "-mem-" + strconv.Itoa(i)
		task := core.Task{
			ID:          id,
			Owner:       folder,
			ChatJID:     chatJID,
			Prompt:      t.prompt,
			Cron:        t.cron,
			Status:      core.TaskActive,
			Created:     now,
			ContextMode: "isolated",
		}
		key, err := taskKey(task.ID)
		if err != nil {
			return err
		}
		// A refusal is the task already being seeded: the operator's own edits
		// to it must survive the next start.
		if _, err := s.TryWriteEntities(ctx, nil, objstore.Write{
			Op: objstore.Put, Entity: ScheduledTasks, Key: key, Attrs: taskAttrs(task),
			Cond: objstore.Cond{Item: objstore.ItemAbsent},
		}); err != nil {
			return fmt.Errorf("seed task %s: %w", task.ID, err)
		}
	}
	return nil
}

// CreateTaskInto buffers one scheduled task's creation: CreateTask's write-set
// twin, refusing a taken id for the same reason.
func (s *Store) CreateTaskInto(ws *WriteSet, t core.Task, refused error) error {
	w, err := taskCreate(t)
	if err != nil {
		return err
	}
	return ws.AddGuarded(refused, w)
}

// SetTaskStatusInto buffers one task's status flip (pause and resume). An
// Update writes nothing when the task is missing, and refused is what that
// means.
func (s *Store) SetTaskStatusInto(ws *WriteSet, id, status string, refused error) error {
	key, err := taskKey(id)
	if err != nil {
		return err
	}
	return ws.AddGuarded(refused, objstore.Write{
		Op: objstore.Update, Entity: ScheduledTasks, Key: key,
		Attrs: map[string]string{attrTaskStatus: status},
	})
}

// PatchTaskInto buffers the REST PATCH partial update: status and/or next_run,
// at least one non-empty. `next_run` is stored VERBATIM; the operator hands it
// in and the read parses it as RFC3339 (file header). A patch naming no field
// buffers nothing.
func (s *Store) PatchTaskInto(ws *WriteSet, id, status, nextRun string, refused error) error {
	key, err := taskKey(id)
	if err != nil {
		return err
	}
	attrs := map[string]string{}
	setAttr(attrs, attrTaskStatus, status)
	setAttr(attrs, attrTaskNextRun, nextRun)
	if len(attrs) == 0 {
		return nil
	}
	return ws.AddGuarded(refused, objstore.Write{
		Op: objstore.Update, Entity: ScheduledTasks, Key: key, Attrs: attrs,
	})
}

// DeleteTaskInto buffers one task's removal (cancel). Unconditional: asking
// twice is the same answer.
func (s *Store) DeleteTaskInto(ws *WriteSet, id string) error {
	key, err := taskKey(id)
	if err != nil {
		return err
	}
	ws.Add(objstore.Write{Op: objstore.Delete, Entity: ScheduledTasks, Key: key})
	return nil
}
