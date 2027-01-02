package turn

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/kronael/arizuko/core"
	apiv1 "github.com/kronael/arizuko/routd/api/v1"
	"github.com/kronael/arizuko/safefs"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/tasks"
	"github.com/kronael/arizuko/store/turns"
)

// maxCompactionLog caps the read of a log that the agent writes.
const maxCompactionLog = 4 << 20

// RecordTaskOutcome logs how a scheduled turn ended, beside the 'queued' row its
// fire wrote. A command that exits non-zero is an error whatever the agent made
// of it, in the turn or in its continuation. A memory task that reports success
// without a log line of this run in groupsDir is an error. Another turn logs
// nothing.
func RecordTaskOutcome(st *store.Store, groupsDir string, tc turns.TurnContext, status, failure string, command *apiv1.CommandOutcome) {
	id := ScheduledTask(tc)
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
	if status == tasks.RunSuccess {
		task, _, err := tasks.TaskByID(st, id)
		if err != nil {
			slog.Error("scheduled task not read", "task", id, "turn_id", tc.TurnID, "err", err)
		}
		since := tc.StartedAt
		if core.ScheduledTaskID(tc.TurnID) == "" {
			// the fire turn may have logged before its checkpoint
			since = task.LastQueued
			if task.LastStatus == tasks.RunError && !task.LastEnded.Before(task.LastQueued) {
				run.Status, run.Error = task.LastStatus, task.LastError
			}
		}
		lens := tasks.CompactionLens(task.Prompt)
		if lens != "" && command == nil && run.Status == tasks.RunSuccess {
			path := filepath.Join(groupsDir, tc.Folder, lens, ".compact-log.jl")
			if err := checkCompactionLog(groupsDir, path, since); err != nil {
				run.Status, run.Error = tasks.RunError, err.Error()
			}
		}
	}
	if err := tasks.RecordTaskRun(st, run); err != nil {
		slog.Error("task run outcome not logged", "task", id, "turn_id", tc.TurnID, "status", run.Status, "err", err)
	}
}

func checkCompactionLog(groupsDir, path string, since time.Time) error {
	raw, err := safefs.ReadFile(groupsDir, path, maxCompactionLog)
	if err != nil {
		return fmt.Errorf("compaction wrote no .compact-log.jl line: %w", err)
	}
	lines := bytes.Split(bytes.TrimSpace(raw), []byte("\n"))
	var line struct {
		TS      time.Time `json:"ts"`
		Outcome string    `json:"outcome"`
	}
	if err := json.Unmarshal(lines[len(lines)-1], &line); err != nil {
		return fmt.Errorf("compaction's last .compact-log.jl line not read: %w", err)
	}
	if line.TS.Before(since.Truncate(time.Second)) {
		return errors.New("compaction wrote no .compact-log.jl line in this run")
	}
	if line.Outcome == "SKIP_VALIDATION_FAIL" {
		return errors.New("compaction validation failed")
	}
	return nil
}

// recordFailedTask logs a scheduled turn that ended with no result of its own.
func (e *Engine) recordFailedTask(tc turns.TurnContext) {
	if ScheduledTask(tc) == "" {
		return
	}
	result, err := turns.GetTurnResult(e.st, tc.Folder, tc.TurnID)
	if err != nil {
		slog.Error("result of a scheduled turn not read", "turn_id", tc.TurnID, "err", err)
	}
	if err != nil || result.Status == "pending" || result.Status == "checkpoint" {
		RecordTaskOutcome(e.st, "", tc, tasks.RunError, cmp.Or(tc.FailureCause, "the turn ended without a result"), nil)
	}
}

// ScheduledTask is the task a turn runs for. A continuation has its own turn id
// and keeps the trigger's.
func ScheduledTask(tc turns.TurnContext) string {
	return cmp.Or(core.ScheduledTaskID(tc.TurnID), core.ScheduledTaskID(tc.TriggerMsgID))
}
