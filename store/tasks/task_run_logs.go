package tasks

// task_run_logs.go holds every read and write of `task_run_logs`: one item per
// execution of a scheduled task, appended when the scheduler reports a run.
//
// The partition is OwnerRoutd and the sort key the instant: three of the four
// reads name no task and ask for the newest, so they are ordered ranges; the
// per-task history filters on a `task_id` attribute over the partition (1,451
// items on krons, about ten a day, no drainage). THE INSTANT IS THE IDENTITY:
// `id` and `run_at` were two renderings of one instant that could disagree
// (BUGS L257), so the position is core.TS plus a suffix and `run_at` is not
// stored a second time.
//
// A run log outlives the task it names: removing a task removes nothing else,
// the same verdict folder_scope.go makes for a group delete.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

// The attributes a run log carries. The instant is the coordinate.
const (
	attrRunTask       = "task_id"
	attrRunDurationMS = "duration_ms"
	attrRunStatus     = "status"
	attrRunResult     = "result"
	attrRunError      = "error"
)

// The statuses a run log carries: queued when the scheduler hands the prompt to
// the folder, then success or error when the turn ends.
const (
	RunQueued  = "queued"
	RunSuccess = "success"
	RunError   = "error"
)

// TaskRunLog is one recorded event of a task's run, as an operator and the agent read it.
type TaskRunLog struct {
	// ID is the run's position, which is its identity: a fixed-width instant
	// and a suffix.
	ID         string    `json:"id"`
	TaskID     string    `json:"task_id"`
	RunAt      time.Time `json:"run_at"`
	DurationMS int64     `json:"duration_ms"`
	Status     string    `json:"status"`
	Result     string    `json:"result,omitempty"`
	Error      string    `json:"error,omitempty"`

	// CommandSeen is the command outcome the agent has dealt with. It goes to the
	// task and not to the log.
	CommandSeen string `json:"-"`
}

// RunStamp assembles a run's position from a rendered instant and a suffix, so
// the live writer and the move build one shape.
func RunStamp(ts, suffix string) string { return ts + "-" + suffix }

// runNowStamp is the position a run recorded now takes.
func runNowStamp() (string, error) {
	raw := make([]byte, schema.RunSuffixHex/2)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("run log position: %w", err)
	}
	return RunStamp(core.NowTS(), hex.EncodeToString(raw)), nil
}

// runLogKey is the coordinate of one recorded run.
func runLogKey(at string) (objstore.Key, error) {
	if len(at) != schema.RunStampWidth {
		return objstore.Key{}, fmt.Errorf("run log position %q is %d bytes and a position is "+
			"%d; the feed is read in position order, so a short one sorts into the wrong "+
			"place instead of failing (BUGS L97)", at, len(at), schema.RunStampWidth)
	}
	return objstore.Key{Partition: schema.OwnerRoutd, Sort: at}, nil
}

// runLogFrom reads one item back into the shape the operator surfaces render.
func runLogFrom(it objstore.Item) TaskRunLog {
	l := TaskRunLog{
		ID:     it.Key.Sort,
		TaskID: it.Attrs[attrRunTask],
		Status: it.Attrs[attrRunStatus],
		Result: it.Attrs[attrRunResult],
		Error:  it.Attrs[attrRunError],
	}
	// A run whose position this cannot parse still renders, with a zero time:
	// dropping the row would hide a failed run from the operator looking for
	// exactly that.
	if t, err := time.Parse(core.TSLayout, runInstant(it.Key.Sort)); err == nil {
		l.RunAt = t
	}
	if ms, err := strconv.ParseInt(it.Attrs[attrRunDurationMS], 10, 64); err == nil {
		l.DurationMS = ms
	}
	return l
}

// runInstant is the instant half of a position.
func runInstant(at string) string {
	if len(at) < schema.TsWidth {
		return ""
	}
	return at[:schema.TsWidth]
}

// RecordTaskRun appends one event of a run and moves the task's own state in the
// same batch, so the history and Health cannot disagree. A log outlives its task:
// a task deleted under the write is read again as absent, and only the log lands.
func RecordTaskRun(s *store.Store, l TaskRunLog) error {
	for range 2 {
		at, err := runNowStamp()
		if err != nil {
			return err
		}
		key, err := runLogKey(at)
		if err != nil {
			return err
		}
		attrs := map[string]string{}
		schema.SetAttr(attrs, attrRunTask, l.TaskID)
		schema.SetAttr(attrs, attrRunStatus, l.Status)
		schema.SetAttr(attrs, attrRunResult, l.Result)
		schema.SetAttr(attrs, attrRunError, l.Error)
		if l.DurationMS != 0 {
			attrs[attrRunDurationMS] = strconv.FormatInt(l.DurationMS, 10)
		}
		writes := []objstore.Write{{
			Op: objstore.Put, Entity: schema.TaskRunLogs, Key: key, Attrs: attrs,
			Cond: objstore.Cond{Item: objstore.ItemAbsent},
		}}
		state, err := taskStateWrites(s, l)
		if err != nil {
			return err
		}
		recorded, err := s.TryWriteEntities(context.Background(), nil, append(writes, state...)...)
		if err != nil {
			return fmt.Errorf("record a run of %s: %w", l.TaskID, err)
		}
		if recorded {
			return nil
		}
	}
	return fmt.Errorf("record a run of %s: its position or its task moved under two writes", l.TaskID)
}

// runLogLimit clamps what a reader may ask for.
func runLogLimit(limit int) int {
	if limit <= 0 || limit > 200 {
		return 50
	}
	return limit
}

// ReadTaskRunLogs answers one task's most recent runs, newest first: the read that
// names a task, so it filters on an attribute over the whole partition.
func ReadTaskRunLogs(s *store.Store, taskID string, limit int) []TaskRunLog {
	items, err := s.Obj().Query(context.Background(), objstore.Query{
		Entity: schema.TaskRunLogs, Partition: schema.OwnerRoutd,
		Where:      []objstore.Cmp{{Attr: attrRunTask, Op: objstore.Eq, Value: taskID}},
		Descending: true, Limit: runLogLimit(limit),
	})
	if err != nil {
		return nil
	}
	return runLogsFrom(items)
}

// FailedRunsSince answers every run that errored at or after `since`, newest
// first, capped at limit: ONE read serving both halves of the portal's
// failed-run dot, so they cannot disagree. The window is a sort-key range; a
// 19-byte `datetime('now')` cutoff, with a space where the T is, put every run
// of the cutoff's own DAY inside the window whatever its time.
func FailedRunsSince(ctx context.Context, s *store.Store, since time.Time, limit int) ([]TaskRunLog, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: schema.TaskRunLogs, Partition: schema.OwnerRoutd,
		Key:        objstore.KeyPredicate{Op: objstore.GeKey, Value: runFloor(since)},
		Where:      []objstore.Cmp{{Attr: attrRunStatus, Op: objstore.Eq, Value: RunError}},
		Descending: true, Limit: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("read the failed runs since %s: %w", core.TS(since), err)
	}
	return runLogsFrom(items), nil
}

// runFloor is the LOWEST position an instant can carry: the instant itself and
// a suffix of zeros. The bound has to be a whole position, because an ordered
// key is compared at its declared width and a short one is refused.
func runFloor(at time.Time) string {
	return RunStamp(core.TS(at), strings.Repeat("0", schema.RunSuffixHex))
}

// runLogsFrom renders a read's items: ONE renderer for all four reads.
func runLogsFrom(items []objstore.Item) []TaskRunLog {
	out := make([]TaskRunLog, 0, len(items))
	for _, it := range items {
		out = append(out, runLogFrom(it))
	}
	return out
}

// taskStateWrites renders what an event changes on the task itself: the oldest
// fire with no end yet, or the last end. Health reads these and no log, because a
// busy task's rows would push a daily one out of any window.
func taskStateWrites(s *store.Store, l TaskRunLog) ([]objstore.Write, error) {
	t, ok, err := TaskByID(s, l.TaskID)
	if err != nil || !ok || l.Status == RunQueued && t.LastQueued.After(t.LastEnded) {
		return nil, err
	}
	key, err := taskKey(t.ID)
	if err != nil {
		return nil, err
	}
	w := objstore.Write{Op: objstore.Update, Entity: schema.ScheduledTasks, Key: key, Attrs: map[string]string{},
		Cond: objstore.Cond{Item: objstore.ItemPresent}}
	if l.Status == RunQueued {
		// The turn can end before this write: the fire's own instant stays before it.
		w.Attrs[attrTaskLastQueued] = core.TS(l.RunAt)
		return []objstore.Write{w}, nil
	}
	w.Attrs[attrTaskLastEnded], w.Attrs[attrTaskLastStatus] = core.NowTS(), l.Status
	schema.SetAttr(w.Attrs, attrTaskCommandSeen, l.CommandSeen)
	if l.Error == "" {
		w.Remove = []string{attrTaskLastError}
	} else {
		w.Attrs[attrTaskLastError] = l.Error
	}
	return []objstore.Write{w}, nil
}

// overdue is how long a run may take, or a fire may be late, before Health says
// that the task does not work.
const overdue = 2 * time.Hour

// Health says in one phrase whether t works. It starts with "ok" only when the
// last run ended well, none hangs and the next is not late.
func Health(t core.Task, now time.Time) string {
	stamp := func(at time.Time) string { return at.UTC().Format(time.RFC3339) }
	running := t.LastQueued.After(t.LastEnded)
	switch {
	case t.Status != core.TaskActive && t.Status != schema.TaskStatusFiring:
		return "stopped: " + t.Status
	case t.NextRun != nil && now.Sub(*t.NextRun) > overdue:
		return "late: it was due " + stamp(*t.NextRun)
	case running && now.Sub(t.LastQueued) > overdue:
		return "failing: the run of " + stamp(t.LastQueued) + " never ended"
	case running && t.LastEnded.IsZero():
		return "running since " + stamp(t.LastQueued)
	case t.LastEnded.IsZero():
		return "no run yet"
	case t.LastStatus != RunSuccess:
		return "failing: " + stamp(t.LastEnded) + " " + t.LastError
	}
	return "ok, last run " + stamp(t.LastEnded)
}
