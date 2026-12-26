package turn

import (
	"cmp"
	"fmt"
	"log/slog"
	"time"

	"github.com/kronael/arizuko/core"
	apiv1 "github.com/kronael/arizuko/routd/api/v1"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/tasks"
	"github.com/kronael/arizuko/store/turns"
)

// RecordTaskOutcome logs how a scheduled turn ended, beside the 'queued' row its
// fire wrote. A command that exits non-zero is an error whatever the agent made
// of it, in the turn or in its continuation. Another turn logs nothing.
func RecordTaskOutcome(st *store.Store, tc turns.TurnContext, status, failure string, command *apiv1.CommandOutcome) {
	id := scheduledTask(tc)
	if id == "" {
		return
	}
	if status != tasks.RunSuccess {
		status = tasks.RunError
	}
	run := tasks.TaskRunLog{TaskID: id, Status: status, Error: failure}
	if !tc.StartedAt.IsZero() {
		run.DurationMS = time.Since(tc.StartedAt).Milliseconds()
	}
	if command != nil {
		run.Result = "unchanged"
		if command.Changed {
			run.Result = "changed"
		}
		if status == tasks.RunSuccess {
			run.CommandSeen = command.Seen
		}
		if command.Exit != 0 && status == tasks.RunSuccess {
			run.Status, run.Error = tasks.RunError, fmt.Sprintf("the command exits %d", command.Exit)
		}
	}
	if status == tasks.RunSuccess && core.ScheduledTaskID(tc.TurnID) == "" {
		task, _, err := tasks.TaskByID(st, id)
		if err != nil {
			slog.Error("task of a continuation not read", "task", id, "turn_id", tc.TurnID, "err", err)
		}
		if task.LastStatus == tasks.RunError && !task.LastEnded.Before(task.LastQueued) {
			run.Status, run.Error = task.LastStatus, task.LastError
		}
	}
	if err := tasks.RecordTaskRun(st, run); err != nil {
		slog.Error("task run outcome not logged", "task", id, "turn_id", tc.TurnID, "status", run.Status, "err", err)
	}
}

// recordFailedTask logs a scheduled turn that ended with no result of its own.
func (e *Engine) recordFailedTask(tc turns.TurnContext) {
	if scheduledTask(tc) == "" {
		return
	}
	result, err := turns.GetTurnResult(e.st, tc.Folder, tc.TurnID)
	if err != nil {
		slog.Error("result of a scheduled turn not read", "turn_id", tc.TurnID, "err", err)
	}
	if err != nil || result.Status == "pending" || result.Status == "checkpoint" {
		RecordTaskOutcome(e.st, tc, tasks.RunError, cmp.Or(tc.FailureCause, "the turn ended without a result"), nil)
	}
}

// scheduledTask is the task a turn runs for. A continuation has its own turn id
// and keeps the trigger's.
func scheduledTask(tc turns.TurnContext) string {
	return cmp.Or(core.ScheduledTaskID(tc.TurnID), core.ScheduledTaskID(tc.TriggerMsgID))
}
