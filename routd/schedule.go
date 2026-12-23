package routd

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/retry"
	apiv1 "github.com/kronael/arizuko/routd/api/v1"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/tasks"
)

// rearm is the write that ends one claim on a task, due at `at`.
type rearm struct {
	at    time.Time
	write func() error
}

var errClaimLost = errors.New("task left 'firing'")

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
		s.rearms = map[string]rearm{}
		s.backoff = map[string]retry.Decision{}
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
		status, errorText := "success", ""
		if err != nil {
			status = "error"
			errorText = err.Error()
			state.Err = errorText
			slog.Error("enqueue task message", "task", task.ID, "jid", task.ChatJID, "err", errorText)
		}
		if status == "error" {
			s.recordScheduleRun(task.ID, status, errorText, start, &state)
		}
		s.rearms[task.ID] = s.rearmAfter(task, err)
		s.rearm(task.ID, &state.Err)
		if status == "success" {
			s.recordScheduleRun(task.ID, status, errorText, start, &state)
		}
	}
	s.scheduleMu.Lock()
	s.schedule = state
	s.scheduleMu.Unlock()
}

// rearmAfter is what an enqueue result does to the claimed task. A permanent
// failure stops it at 'error'. A failed one-shot stays claimed through the retry
// backoff, so its next_run and with it the message id do not change. A recurring
// task's retry is its next cron instant.
func (s *Server) rearmAfter(task core.Task, err error) rearm {
	now := time.Now()
	backoff := s.backoff[task.ID]
	delete(s.backoff, task.ID)
	if err == nil || (task.Cron != "" && !retry.Next(0, retry.FromError(err, now), now, time.Time{}).Stop) {
		return rearm{write: func() error { return tasks.RescheduleTask(s.db.Store, task.ID, "") }}
	}
	backoff.Record(err, now, time.Time{})
	if backoff.Stop {
		return rearm{write: func() error { return s.moveClaimed(task, core.TaskError) }}
	}
	s.backoff[task.ID] = backoff
	return rearm{at: backoff.NextAt, write: func() error { return s.moveClaimed(task, core.TaskActive) }}
}

// moveClaimed writes a claimed task's status and leaves its next_run. A task
// that left 'firing' since the claim keeps its newer state.
func (s *Server) moveClaimed(task core.Task, status string) error {
	var ws store.WriteSet
	if err := tasks.MoveTaskInto(s.db.Store, &ws, task, status, nil, errClaimLost); err != nil {
		return err
	}
	if err := s.db.Apply(context.Background(), &ws); !errors.Is(err, errClaimLost) {
		return err
	}
	delete(s.backoff, task.ID)
	return nil
}

// rearm writes a claimed task's re-arm once it is due. A failed write stays
// pending and the task stays 'firing', so a later tick writes it without firing
// again.
func (s *Server) rearm(id string, errText *string) {
	pending := s.rearms[id]
	if time.Now().Before(pending.at) {
		return
	}
	if err := pending.write(); err != nil {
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
