package routd

import (
	"context"
	"log/slog"
	"time"

	"github.com/kronael/arizuko/core"
	apiv1 "github.com/kronael/arizuko/routd/api/v1"
	"github.com/kronael/arizuko/store/tasks"
)

type scheduleState struct {
	LastTick time.Time
	Fired    int
	Err      string
}

func (s *Server) ScheduleLoop(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	s.fireTasks()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.fireTasks()
		}
	}
}

func (s *Server) fireTasks() {
	if s.rearms == nil {
		s.rearms = map[string]func() error{}
	}
	var rearmErr string
	for id := range s.rearms {
		s.rearm(id, &rearmErr)
	}
	due, err := tasks.DueTasks(s.db.Store, time.Now())
	state := scheduleState{LastTick: time.Now(), Fired: len(due), Err: rearmErr}
	if err != nil {
		state.Err = err.Error()
		slog.Error("claim due tasks", "err", err)
	}
	for _, task := range due {
		start := time.Now()
		next := task.NextRun.UTC().Format(time.RFC3339)
		id := "sched-" + task.ID + "@" + next
		sender := core.ScheduledSender
		if task.ContextMode == "isolated" {
			sender = core.IsolatedSenderPrefix + task.ID
		}
		_, err := s.ingestMessage(apiv1.Message{ID: id, ChatJID: task.Owner, ForwardedFrom: task.ChatJID, Sender: sender, Content: task.Prompt, Timestamp: task.NextRun.Unix()}, "service:routd", "")
		status, errorText, retry := "success", "", ""
		if err != nil {
			status = "error"
			errorText = err.Error()
			state.Err = errorText
			slog.Error("enqueue task message", "task", task.ID, "jid", task.ChatJID, "err", errorText)
			if task.Cron == "" {
				retry = next
			}
		}
		if status == "error" {
			s.recordScheduleRun(task.ID, status, errorText, start, &state)
		}
		s.rearms[task.ID] = func() error { return tasks.RescheduleTask(s.db.Store, task.ID, retry) }
		s.rearm(task.ID, &state.Err)
		if status == "success" {
			s.recordScheduleRun(task.ID, status, errorText, start, &state)
		}
	}
	s.scheduleMu.Lock()
	s.schedule = state
	s.scheduleMu.Unlock()
}

// rearm writes a claimed task's pending re-arm. A failed write stays pending and
// the task stays 'firing', so a later tick writes it without firing again.
func (s *Server) rearm(id string, errText *string) {
	if err := s.rearms[id](); err != nil {
		*errText = err.Error()
		slog.Error("re-arm task; it stays claimed until a tick writes it", "task", id, "err", err)
		return
	}
	delete(s.rearms, id)
}

func (s *Server) recordScheduleRun(id, status, errorText string, start time.Time, state *scheduleState) {
	if err := tasks.RecordTaskRun(s.db.Store, tasks.TaskRunLog{TaskID: id, Status: status, Error: errorText, DurationMS: time.Since(start).Milliseconds()}); err != nil {
		state.Err = err.Error()
		slog.Error("task run log", "task", id, "err", err)
	}
}
