package tasks

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

const (
	attrTaskChatJID     = "chat_jid"
	attrTaskPrompt      = "prompt"
	attrTaskCron        = "cron"
	attrTaskCreatedAt   = "created_at"
	attrTaskContextMode = "context_mode"
	attrTaskCommand     = "command"
	attrTaskCommandSeen = "command_seen"
	attrTaskLastQueued  = "last_queued"
	attrTaskLastEnded   = "last_ended"
	attrTaskLastStatus  = "last_status"
	attrTaskLastError   = "last_error"
)

const TaskContextGroup = "group"

func ResumeTaskInto(s *store.Store, ws *store.WriteSet, t core.Task, refused error) error {
	if t.Status != core.TaskPaused {
		return nil
	}
	var next *string
	if t.Cron != "" {
		cleared := ""
		next = &cleared
	}
	return MoveTaskInto(s, ws, t, core.TaskActive, next, refused)
}

func taskKey(id string) (objstore.Key, error) {
	if id == "" {
		return objstore.Key{}, fmt.Errorf("scheduled task carries no id, which is its coordinate")
	}
	return objstore.Key{Partition: schema.OwnerRoutd, Sort: id}, nil
}

func taskFrom(it objstore.Item) core.Task {
	t := core.Task{
		ID:          it.Key.Sort,
		Owner:       it.Attrs[schema.AttrTaskOwner],
		ChatJID:     it.Attrs[attrTaskChatJID],
		Prompt:      it.Attrs[attrTaskPrompt],
		Cron:        it.Attrs[attrTaskCron],
		Status:      it.Attrs[schema.AttrTaskStatus],
		ContextMode: it.Attrs[attrTaskContextMode],
		Command:     it.Attrs[attrTaskCommand],
		CommandSeen: it.Attrs[attrTaskCommandSeen],
		LastStatus:  it.Attrs[attrTaskLastStatus],
		LastError:   it.Attrs[attrTaskLastError],
	}
	t.LastQueued, _ = time.Parse(core.TSLayout, it.Attrs[attrTaskLastQueued])
	t.LastEnded, _ = time.Parse(core.TSLayout, it.Attrs[attrTaskLastEnded])
	t.Created, _ = time.Parse(core.TSLayout, it.Attrs[attrTaskCreatedAt])
	if run, ok := schema.TaskNextRun(it); ok {
		t.NextRun = &run
	}
	if t.ContextMode == "" {
		t.ContextMode = TaskContextGroup
	}
	return t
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
	schema.SetAttr(attrs, schema.AttrTaskOwner, t.Owner)
	schema.SetAttr(attrs, attrTaskChatJID, t.ChatJID)
	schema.SetAttr(attrs, attrTaskPrompt, t.Prompt)
	schema.SetAttr(attrs, attrTaskCommand, t.Command)
	schema.SetAttr(attrs, schema.AttrTaskStatus, t.Status)
	schema.SetAttr(attrs, attrTaskCron, t.Cron)
	if t.NextRun != nil {
		attrs[schema.AttrTaskNextRun] = t.NextRun.Format(time.RFC3339)
	}
	return attrs
}

func allTasks(ctx context.Context, s *store.Store) ([]objstore.Item, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: schema.ScheduledTasks, Partition: schema.OwnerRoutd,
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
func CreateTask(s *store.Store, t core.Task) error {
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
		Op: objstore.Put, Entity: schema.ScheduledTasks, Key: key, Attrs: taskAttrs(t),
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
func SetTaskStatus(s *store.Store, id, status string) error {
	key, err := taskKey(id)
	if err != nil {
		return err
	}
	err = s.WriteEntities(context.Background(), nil, objstore.Write{
		Op: objstore.Update, Entity: schema.ScheduledTasks, Key: key,
		Attrs: map[string]string{schema.AttrTaskStatus: status},
	})
	return err
}

// RescheduleTask re-arms a fired task WITHOUT an audit_log row: the write half
// of the scheduler. It reads the task's own cron forward: the next instant for a
// recurring task, no further run and status 'completed' for a one-shot, status
// 'error' for a cron that will not parse. The write is CONDITIONAL on the task still being
// 'firing': a task deleted since the claim stays deleted, and a pause_task or a
// reschedule_task written in the window between the claim and this re-arm is the
// job's word and is not undone.
func RescheduleTask(s *store.Store, id string) error {
	t, ok, err := TaskByID(s, id)
	if err != nil || !ok {
		return err
	}
	key, err := taskKey(id)
	if err != nil {
		return err
	}
	w := objstore.Write{
		Op: objstore.Update, Entity: schema.ScheduledTasks, Key: key,
		Attrs: map[string]string{schema.AttrTaskStatus: core.TaskActive},
		Cond: objstore.Cond{Where: []objstore.Cmp{
			{Attr: schema.AttrTaskStatus, Op: objstore.Eq, Value: schema.TaskStatusFiring},
		}},
	}
	next, err := core.NextRun(t.Cron, core.Timezone())
	switch {
	case errors.Is(err, core.ErrNoSchedule):
		w.Attrs[schema.AttrTaskStatus] = core.TaskCompleted
		w.Remove = []string{schema.AttrTaskNextRun}
	case err != nil:
		w.Attrs[schema.AttrTaskStatus] = core.TaskError
		w.Remove = []string{schema.AttrTaskNextRun}
		logBadCron(t)
	default:
		w.Attrs[schema.AttrTaskNextRun] = next.Format(time.RFC3339)
	}
	return writeRearm(s, w)
}

func writeRearm(s *store.Store, w objstore.Write) error {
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

func AttrIs(name, value string) objstore.Cmp {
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
func MoveTaskInto(s *store.Store, ws *store.WriteSet, t core.Task, to string,
	nextRun *string, refused error) error {
	key, err := taskKey(t.ID)
	if err != nil {
		return err
	}
	w := objstore.Write{
		Op: objstore.Update, Entity: schema.ScheduledTasks, Key: key,
		Attrs: map[string]string{schema.AttrTaskStatus: to},
		Cond: objstore.Cond{Where: []objstore.Cmp{
			AttrIs(schema.AttrTaskStatus, t.Status),
			AttrIs(attrTaskCron, t.Cron),
		}},
	}
	if nextRun != nil {
		if *nextRun == "" {
			w.Remove = []string{schema.AttrTaskNextRun}
		} else {
			w.Attrs[schema.AttrTaskNextRun] = *nextRun
		}
	}
	return ws.AddGuarded(refused, w)
}

// RecoverFiringTasks re-arms tasks stranded in 'firing' by a crash between
// claim and reschedule: the poll only claims 'active' rows, so a stuck task
// never fires again (main/trading's daily compaction stayed stranded for days
// after a restart storm). Call ONLY at startup: nothing is legitimately
// mid-fire then, which is what makes the unconditional write safe.
func RecoverFiringTasks(s *store.Store) (int64, error) {
	ctx := context.Background()
	items, err := objstore.IndexItems(ctx, s.Obj(), "tasks/firing", objstore.KeyPredicate{}, 0)
	if err != nil {
		return 0, fmt.Errorf("read firing tasks: %w", err)
	}
	var recovered int64
	for _, it := range items {
		ok, err := s.TryWriteEntities(ctx, nil, objstore.Write{
			Op: objstore.Update, Entity: schema.ScheduledTasks, Key: it.Key,
			Attrs: map[string]string{schema.AttrTaskStatus: core.TaskActive},
			Cond:  objstore.Cond{Where: []objstore.Cmp{AttrIs(schema.AttrTaskStatus, schema.TaskStatusFiring)}},
		})
		if err != nil {
			return recovered, err
		}
		if ok {
			recovered++
		}
	}
	return recovered, nil
}

// DueTasks claims active tasks whose next_run has passed, marking them
// 'firing' so concurrent pollers skip them, and returns them: the read half of
// the scheduler, behind GET /v1/tasks/due. The claim is per task and
// CONDITIONAL on the status still being 'active', so a task another poller
// took in between is dropped from the answer rather than fired twice.
func DueTasks(s *store.Store, now time.Time) ([]core.Task, error) {
	ctx := context.Background()
	items, err := objstore.IndexItems(ctx, s.Obj(), "tasks/due",
		objstore.KeyPredicate{Op: objstore.LtKey, Value: core.TS(now) + "\x7f"}, 0)
	if err != nil {
		return nil, fmt.Errorf("read due tasks: %w", err)
	}
	var out []core.Task
	for _, it := range items {
		if it.Attrs[schema.AttrTaskStatus] != core.TaskActive {
			continue
		}
		if it.Attrs[schema.AttrTaskNextRun] == "" {
			if err := fillNextRun(ctx, s, it); err != nil {
				slog.Error("fill next_run failed; the task waits for the next poll", "err", err)
			}
			continue
		}
		run, ok := schema.TaskNextRun(it)
		if !ok || run.After(now) {
			continue
		}
		claimed, err := s.TryWriteEntities(ctx, nil, objstore.Write{
			Op: objstore.Update, Entity: schema.ScheduledTasks, Key: it.Key,
			Attrs: map[string]string{schema.AttrTaskStatus: schema.TaskStatusFiring},
			Cond: objstore.Cond{Where: []objstore.Cmp{
				{Attr: schema.AttrTaskStatus, Op: objstore.Eq, Value: core.TaskActive},
				AttrIs(schema.AttrTaskNextRun, it.Attrs[schema.AttrTaskNextRun]),
			}},
		})
		if err != nil {
			return out, fmt.Errorf("claim task %q: %w", it.Key.Sort, err)
		}
		if !claimed {
			continue
		}
		t := taskFrom(it)
		t.Status = schema.TaskStatusFiring
		out = append(out, t)
	}
	return out, nil
}

func fillNextRun(ctx context.Context, s *store.Store, it objstore.Item) error {
	t := taskFrom(it)
	w := objstore.Write{
		Op: objstore.Update, Entity: schema.ScheduledTasks, Key: it.Key,
		Cond: objstore.Cond{Where: []objstore.Cmp{
			{Attr: schema.AttrTaskStatus, Op: objstore.Eq, Value: core.TaskActive},
			AttrIs(schema.AttrTaskNextRun, ""),
		}},
	}
	next, err := core.NextRun(t.Cron, core.Timezone())
	switch {
	case errors.Is(err, core.ErrNoSchedule):
		w.Attrs = map[string]string{schema.AttrTaskStatus: core.TaskError}
		slog.Error("active task has no cron and no next_run, so it can never fire; marking it error",
			"task", t.ID, "jid", t.ChatJID)
	case err != nil:
		w.Attrs = map[string]string{schema.AttrTaskStatus: core.TaskError}
		logBadCron(t)
	default:
		w.Attrs = map[string]string{schema.AttrTaskNextRun: next.Format(time.RFC3339)}
	}
	// A refusal is a concurrent poller's fill, an explicit next_run or a status
	// change winning the race: the task is no longer this poll's to fill.
	if _, err := s.TryWriteEntities(ctx, nil, w); err != nil {
		return fmt.Errorf("fill next_run of task %q: %w", t.ID, err)
	}
	return nil
}

func GetTask(s *store.Store, id string) (core.Task, bool) {
	t, ok, err := TaskByID(s, id)
	if err != nil {
		return core.Task{}, false
	}
	return t, ok
}

// TaskByID answers the task one id names, and SEPARATES "no such task" from
// "the partition could not be read": an operator told "no such task" about
// one that still fires goes and creates a second.
func TaskByID(s *store.Store, id string) (core.Task, bool, error) {
	key, err := taskKey(id)
	if err != nil {
		return core.Task{}, false, err
	}
	items, err := s.Obj().Query(context.Background(), objstore.Query{
		Entity: schema.ScheduledTasks, Partition: schema.OwnerRoutd,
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
func ListTasks(s *store.Store, folder string, isRoot bool) []core.Task {
	tasks, _ := ListTasksChecked(s, folder, isRoot)
	return tasks
}

// ListTasksChecked returns the task list or its read failure.
func ListTasksChecked(s *store.Store, folder string, isRoot bool) ([]core.Task, error) {
	owner := folder
	if isRoot {
		owner = ""
	}
	items, err := allTasks(context.Background(), s)
	if err != nil {
		return nil, err
	}
	var out []core.Task
	for _, it := range items {
		if owner != "" && it.Attrs[schema.AttrTaskOwner] != owner {
			continue
		}
		out = append(out, taskFrom(it))
	}

	slices.SortStableFunc(out, func(a, b core.Task) int { return b.Created.Compare(a.Created) })
	return out, nil
}

func CountActiveTasks(s *store.Store) int {
	items, err := s.Obj().Query(context.Background(), objstore.Query{
		Entity: schema.ScheduledTasks, Partition: schema.OwnerRoutd,
		Where: []objstore.Cmp{{Attr: schema.AttrTaskStatus, Op: objstore.Eq, Value: core.TaskActive}},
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
}

// CompactionLens answers the lens of a memory task, one whose prompt is a
// /compact-memories call, and "" for any other prompt.
func CompactionLens(prompt string) string {
	args, ok := strings.CutPrefix(prompt, "/compact-memories ")
	if !ok {
		return ""
	}
	switch lens, _, _ := strings.Cut(args, " "); lens {
	case "diary", "episodes":
		return lens
	}
	return ""
}

// DefaultTaskWrites renders the 5 compact-memories tasks of a new group, for a
// caller that puts them in the batch that creates the group. Each is a Merge
// carrying only its birth attributes: it creates a task that is absent and
// leaves one an operator has since edited alone, and it refuses nothing, so it
// can ride beside the write whose refusal is the caller's answer.
func DefaultTaskWrites(folder, chatJID string) ([]objstore.Write, error) {
	now := time.Now()
	writes := make([]objstore.Write, 0, len(defaultTasks))
	for i, t := range defaultTasks {
		task := core.Task{
			ID:          folder + "-mem-" + strconv.Itoa(i),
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
			return nil, err
		}
		writes = append(writes, objstore.Write{
			Op: objstore.Merge, Entity: schema.ScheduledTasks, Key: key, Init: taskAttrs(task),
		})
	}
	return writes, nil
}

// SeedDefaultTasks writes DefaultTaskWrites on their own, for the instance's
// first folder. Idempotent.
func SeedDefaultTasks(s *store.Store, folder, chatJID string) error {
	writes, err := DefaultTaskWrites(folder, chatJID)
	if err != nil {
		return err
	}
	if err := s.WriteEntities(context.Background(), nil, writes...); err != nil {
		return fmt.Errorf("seed tasks of %s: %w", folder, err)
	}
	return nil
}

// CreateTaskInto buffers one scheduled task's creation: CreateTask's write-set
// twin, refusing a taken id for the same reason.
func CreateTaskInto(s *store.Store, ws *store.WriteSet, t core.Task, refused error) error {
	w, err := taskCreate(t)
	if err != nil {
		return err
	}
	return ws.AddGuarded(refused, w)
}

// SetTaskStatusInto buffers one task's status flip (pause and resume). An
// Update writes nothing when the task is missing, and refused is what that
// means.
func SetTaskStatusInto(s *store.Store, ws *store.WriteSet, id, status string, refused error) error {
	key, err := taskKey(id)
	if err != nil {
		return err
	}
	return ws.AddGuarded(refused, objstore.Write{
		Op: objstore.Update, Entity: schema.ScheduledTasks, Key: key,
		Attrs: map[string]string{schema.AttrTaskStatus: status},
	})
}

// PatchTaskInto buffers the REST PATCH partial update: status and/or next_run,
// at least one non-empty. `next_run` is stored VERBATIM; the operator hands it
// in and the read parses it as RFC3339 (file header). A patch naming no field
// buffers nothing.
func PatchTaskInto(s *store.Store, ws *store.WriteSet, id, status, nextRun string, refused error) error {
	key, err := taskKey(id)
	if err != nil {
		return err
	}
	attrs := map[string]string{}
	schema.SetAttr(attrs, schema.AttrTaskStatus, status)
	schema.SetAttr(attrs, schema.AttrTaskNextRun, nextRun)
	if len(attrs) == 0 {
		return nil
	}
	return ws.AddGuarded(refused, objstore.Write{
		Op: objstore.Update, Entity: schema.ScheduledTasks, Key: key, Attrs: attrs,
	})
}

// DeleteTaskInto buffers one task's removal (cancel). Unconditional: asking
// twice is the same answer.
func DeleteTaskInto(s *store.Store, ws *store.WriteSet, id string) error {
	key, err := taskKey(id)
	if err != nil {
		return err
	}
	ws.Add(objstore.Write{Op: objstore.Delete, Entity: schema.ScheduledTasks, Key: key})
	return nil
}
