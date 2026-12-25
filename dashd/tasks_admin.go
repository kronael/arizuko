package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/dashd/dashstore"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/tasks"
	"github.com/kronael/arizuko/theme"
)

func (d *dash) handleTaskDetail(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		http.NotFound(w, r)
		return
	}
	if _, ok := requireUser(w, r); !ok {
		return
	}
	crumbs := []crumb{{"/dash/tasks/", "tasks"}, {"", id}}
	task, found, err := d.getTask(r.Context(), id)
	if err != nil {
		slog.Warn("task detail: read", "id", id, "err", err)
		pageError(w, r, http.StatusServiceUnavailable, "could not reach routd for the task", "Task "+id, crumbs...)
		return
	}
	if !found {
		pageError(w, r, http.StatusNotFound, "No task has the id "+id+".", "Task "+id, crumbs...)
		return
	}
	var nextRun string
	if task.NextRun != nil {
		nextRun = task.NextRun.UTC().Format(time.RFC3339)
	}
	allowed, _ := d.callerScope(r)
	if !visible(allowed, task.Owner) {
		auth.Forbidden(w, "dashd", "You do not have access to this task.")
		return
	}

	pageTopFor(w, r, "Task "+id, crumbs...)

	health, dot := taskHealth(task)

	_, _ = fmt.Fprintf(w, `<table>%s%s%s%s%s%s%s%s%s</table>`,
		htmlDetail("ID", `<code>`+esc(id)+`</code>`),
		htmlDetail("Group", esc(task.Owner)),
		htmlDetail("Chat JID", `<code>`+esc(task.ChatJID)+`</code>`),
		htmlDetail("Cron", `<code>`+esc(task.Cron)+`</code>`),
		htmlDetail("Status", esc(task.Status)),
		htmlDetail("Works", `<span class="dot `+dot+`"></span>`+esc(health)),
		htmlDetail("Created", theme.AbbrTS(task.Created.UTC().Format(time.RFC3339))),
		htmlDetail("Next Run", theme.AbbrTS(nextRun)),
		htmlDetail("Context Mode", esc(task.ContextMode)),
	)

	if task.Command != "" {
		_, _ = fmt.Fprintf(w, `<h2>Command</h2><p class="dim">Runs on every fire. The prompt runs only when its outcome changes.</p><pre>%s</pre>`, esc(task.Command))
	}
	_, _ = fmt.Fprintf(w, `<h2>Prompt</h2><pre>%s</pre>`, esc(task.Prompt))

	_, _ = fmt.Fprint(w, `<h2>Actions</h2><div class="form-inline-group">`)
	if task.Status == "active" {
		_, _ = fmt.Fprintf(w,
			`<form method="post" action="/dash/tasks/%s/pause">`+
				`<button type="submit">pause</button></form>`, esc(id))
	}
	if task.Status == "paused" {
		_, _ = fmt.Fprintf(w,
			`<form method="post" action="/dash/tasks/%s/resume">`+
				`<button type="submit">resume</button></form>`, esc(id))
	}
	if task.Status != "cancelled" {
		_, _ = fmt.Fprintf(w,
			`<form method="post" action="/dash/tasks/%s/cancel"`+
				` onsubmit="return confirm('cancel task %s?')">`+
				`<button type="submit">cancel</button></form>`, esc(id), esc(id))
	}
	_, _ = fmt.Fprint(w, `</div>`)

	_, _ = fmt.Fprint(w, `<h2>Run history</h2>`)
	runs, err := d.taskRuns(r.Context(), id)
	if err != nil {
		slog.Warn("task detail: run logs", "id", id, "err", err)
		_, _ = fmt.Fprint(w, htmlBanner("err", "could not reach routd for run history"))
		pageClose(w, r)
		return
	}

	var logRows [][]string
	for _, run := range runs {
		logRows = append(logRows, []string{
			theme.AbbrTS(run.RunAt.UTC().Format(time.RFC3339)),
			esc(run.Status),
			fmt.Sprintf(`%d ms`, run.DurationMS),
			esc(run.Result),
			esc(run.Error),
		})
	}
	_, _ = fmt.Fprint(w, htmlTable([]string{"Run At", "Status", "Duration", "Result", "Error"}, logRows))

	pageClose(w, r)
}

func (d *dash) handleTaskAction(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	action := r.PathValue("action")
	if id == "" || action == "" {
		http.NotFound(w, r)
		return
	}
	sub, ok := d.requireAdmin(w, r, "**")
	if !ok {
		return
	}

	st := d.ds()
	var newStatus string
	var move func(audit.Event) error
	switch action {
	case "pause":
		newStatus = "paused"
		move = func(ev audit.Event) error { return st.PauseTask(r.Context(), id, ev) }
	case "resume":
		newStatus = "active"
		move = func(ev audit.Event) error { return st.ResumeTask(r.Context(), id, ev) }
	case "cancel":
		newStatus = "cancelled"
		move = func(ev audit.Event) error { return st.CancelTask(r.Context(), id, ev) }
	default:
		http.NotFound(w, r)
		return
	}
	err := move(audit.Event{
		Category: audit.CategoryMutation,
		Action:   "task.update",
		Actor:    "user:" + sub,
		ActorSub: sub,
		Surface:  audit.SurfaceREST,
		Resource: "scheduled_tasks/" + id,
		Outcome:  audit.OutcomeOK,
		ParamsSummary: map[string]any{
			"status": newStatus,
		},
	})
	switch {
	case errors.Is(err, dashstore.ErrTaskMissing):
		http.Error(w, "not found", http.StatusNotFound)
		return
	case errors.Is(err, dashstore.ErrTaskState):
		http.Error(w, "invalid state transition", http.StatusConflict)
		return
	case err != nil:
		slog.Warn("task action", "id", id, "action", action, "err", err)
		http.Error(w, "write failed", http.StatusInternalServerError)
		return
	}
	slog.Info("task action", "id", id, "action", action, "status", newStatus)
	http.Redirect(w, r, "/dash/tasks/"+id, http.StatusSeeOther)
}

func (d *dash) handleTaskCreate(w http.ResponseWriter, r *http.Request) {
	sub, ok := d.requireAdmin(w, r, "**")
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	owner := strings.TrimSpace(r.FormValue("owner"))
	chatJID := strings.TrimSpace(r.FormValue("chat_jid"))
	prompt := strings.TrimSpace(r.FormValue("prompt"))
	cronVal := strings.TrimSpace(r.FormValue("cron"))
	if owner == "" || chatJID == "" || prompt == "" || cronVal == "" {
		http.Error(w, "owner, chat_jid, prompt, cron required", http.StatusBadRequest)
		return
	}
	nextRun, cronStore, err := core.ParseTaskSchedule(cronVal)
	if err != nil {
		http.Error(w, "invalid cron expression", http.StatusBadRequest)
		return
	}

	st := d.ds()
	id, err := st.NewTaskID()
	if err != nil {
		slog.Warn("task create: gen id", "err", err)
		http.Error(w, "id gen failed", http.StatusInternalServerError)
		return
	}

	if err := st.CreateTask(r.Context(), dashstore.NewTask{
		ID:      id,
		Owner:   owner,
		ChatJID: chatJID,
		Prompt:  prompt,
		Cron:    cronStore,
		NextRun: nextRun,
	}, audit.Event{
		Category: audit.CategoryMutation,
		Action:   "task.create",
		Actor:    "user:" + sub,
		ActorSub: sub,
		Surface:  audit.SurfaceREST,
		Resource: "scheduled_tasks/" + id,
		Folder:   owner,
		Outcome:  audit.OutcomeOK,
		ParamsSummary: map[string]any{
			"cron": cronVal,
		},
	}); err != nil {
		slog.Warn("task create: insert", "err", err)
		http.Error(w, "insert failed", http.StatusInternalServerError)
		return
	}
	slog.Info("task created", "id", id, "owner", owner, "cron", cronVal)
	http.Redirect(w, r, "/dash/tasks/"+id, http.StatusSeeOther)
}

func truncate64(s string) string {
	const limit = 60
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	return string(runes[:limit]) + "…"
}

// taskHealth is a task's health phrase and the dot that shows it.
func taskHealth(t core.Task) (health, dot string) {
	health = tasks.Health(t, time.Now())
	if strings.HasPrefix(health, "ok") {
		return health, "dot-ok"
	}
	return health, "dot-warn"
}

func (d *dash) tasksViaRoutd(ctx context.Context) ([]core.Task, error) {
	var tasks []core.Task
	_, err := objstore.ReadConsistent(ctx, d.routd, schema.OwnerScope(schema.OwnerRoutd),
		func(ctx context.Context) error {
			var err error
			tasks, err = d.loadTasks(ctx)
			return err
		})
	if err != nil {
		return nil, err
	}
	return tasks, nil
}

func (d *dash) loadTasks(ctx context.Context) ([]core.Task, error) {
	var rows []core.Task
	err := d.readRoutd(ctx, "/v1/tasks", &rows)
	return rows, err
}

func (d *dash) getTask(ctx context.Context, id string) (core.Task, bool, error) {
	var t core.Task
	err := d.readRoutd(ctx, "/v1/tasks/"+url.PathEscape(id), &t)
	var refused *upstreamStatus
	if errors.As(err, &refused) && refused.status == http.StatusNotFound {
		return core.Task{}, false, nil
	}
	return t, err == nil, err
}

func (d *dash) taskRuns(ctx context.Context, id string) ([]tasks.TaskRunLog, error) {
	var out struct {
		Runs []tasks.TaskRunLog `json:"runs"`
	}
	err := d.readRoutd(ctx, "/v1/tasks/"+url.PathEscape(id)+"/runs", &out)
	return out.Runs, err
}
