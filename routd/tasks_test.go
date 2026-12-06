package routd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/tasks"
)

// doGet issues a GET against h (no body) and returns the recorder.
func doGet(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestTaskListEndpoint: GET /v1/tasks (tasks:read) returns every task; the
// ?status= filter narrows by status; a token without tasks:read is 403.
func TestTaskListEndpoint(t *testing.T) {
	db, h := authSrv(t, fakeVerifier{sub: "service:dashd", scope: []string{"tasks:read"}})
	seedTask(t, db, "tl-active", "main", "web:main", "live")
	s := store.NewOver(db.Obj())
	if err := tasks.CreateTask(s, core.Task{
		ID: "tl-paused", Owner: "main", ChatJID: "web:main", Prompt: "off",
		Status: core.TaskPaused, Created: time.Now(),
	}); err != nil {
		t.Fatalf("seed paused: %v", err)
	}

	rec := doGet(t, h, "/v1/tasks")
	if rec.Code != 200 {
		t.Fatalf("GET /v1/tasks = %d want 200 body=%s", rec.Code, rec.Body.String())
	}
	// Bare []core.Task after the resreg/README.md REST fold (one shape with the MCP list).
	var all []core.Task
	if err := json.Unmarshal(rec.Body.Bytes(), &all); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("tasks = %d want 2 (%+v)", len(all), all)
	}

	// ?status=active filters to just the active task.
	recA := doGet(t, h, "/v1/tasks?status=active")
	var act []core.Task
	if err := json.Unmarshal(recA.Body.Bytes(), &act); err != nil {
		t.Fatalf("decode active: %v", err)
	}
	if len(act) != 1 || act[0].ID != "tl-active" {
		t.Fatalf("active filter = %+v want [tl-active]", act)
	}

	// Gated by tasks:read.
	_, h2 := authSrv(t, fakeVerifier{sub: "user:u", scope: []string{"routes:read"}})
	if rec := doGet(t, h2, "/v1/tasks"); rec.Code != 403 {
		t.Fatalf("GET /v1/tasks without tasks:read = %d want 403", rec.Code)
	}
}

// TestTaskGetEndpoint: GET /v1/tasks/{id} (tasks:read) returns one task; a
// missing id is 404; a token without tasks:read is 403.
func TestTaskGetEndpoint(t *testing.T) {
	db, h := authSrv(t, fakeVerifier{sub: "service:dashd", scope: []string{"tasks:read"}})
	seedTask(t, db, "tg-1", "main", "web:main", "fetch me")

	rec := doGet(t, h, "/v1/tasks/tg-1")
	if rec.Code != 200 {
		t.Fatalf("GET /v1/tasks/tg-1 = %d want 200 body=%s", rec.Code, rec.Body.String())
	}
	var got core.Task
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.ID != "tg-1" || got.Prompt != "fetch me" {
		t.Fatalf("task = %+v want id=tg-1 prompt='fetch me'", got)
	}

	if rec := doGet(t, h, "/v1/tasks/nope"); rec.Code != 404 {
		t.Fatalf("GET missing task = %d want 404", rec.Code)
	}

	_, h2 := authSrv(t, fakeVerifier{sub: "user:u", scope: []string{"routes:read"}})
	if rec := doGet(t, h2, "/v1/tasks/tg-1"); rec.Code != 403 {
		t.Fatalf("GET /v1/tasks/{id} without tasks:read = %d want 403", rec.Code)
	}
}

// TestTaskRunLogsEndpoint: GET /v1/tasks/{id}/runs (tasks:read) returns that
// task's run history; a token without tasks:read is 403.
func TestTaskRunLogsEndpoint(t *testing.T) {
	db, h := authSrv(t, fakeVerifier{sub: "service:dashd", scope: []string{"tasks:read"}})
	seedTask(t, db, "trl-1", "main", "web:main", "logged")
	s := store.NewOver(db.Obj())
	if err := tasks.RecordTaskRun(s, tasks.TaskRunLog{TaskID: "trl-1", Status: "ok", DurationMS: 7}); err != nil {
		t.Fatalf("record run: %v", err)
	}

	rec := doGet(t, h, "/v1/tasks/trl-1/runs")
	if rec.Code != 200 {
		t.Fatalf("GET /v1/tasks/trl-1/runs = %d want 200 body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Runs []tasks.TaskRunLog `json:"runs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(resp.Runs) != 1 || resp.Runs[0].TaskID != "trl-1" || resp.Runs[0].DurationMS != 7 {
		t.Fatalf("runs = %+v want one trl-1/7 row", resp.Runs)
	}

	_, h2 := authSrv(t, fakeVerifier{sub: "user:u", scope: []string{"routes:read"}})
	if rec := doGet(t, h2, "/v1/tasks/trl-1/runs"); rec.Code != 403 {
		t.Fatalf("GET runs without tasks:read = %d want 403", rec.Code)
	}
}

// TestTaskPatchEndpoint: PATCH /v1/tasks/{id} (tasks:write) sets status and/or
// next_run; an empty body is 400; a token without tasks:write is 403.
func TestTaskPatchEndpoint(t *testing.T) {
	db, h := authSrv(t, fakeVerifier{sub: "service:dashd", scope: []string{"tasks:write"}})
	seedTask(t, db, "tp-1", "main", "web:main", "patch me")

	// PATCH status=paused flips the status; the response echoes the new task.
	rec := doJSON(t, h, "PATCH", "/v1/tasks/tp-1", "",
		map[string]string{"status": core.TaskPaused})
	if rec.Code != 200 {
		t.Fatalf("PATCH status = %d want 200 body=%s", rec.Code, rec.Body.String())
	}
	var got core.Task
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Status != core.TaskPaused {
		t.Errorf("response status = %q want paused", got.Status)
	}
	if stored, _ := tasks.GetTask(db.Store, "tp-1"); stored.Status != core.TaskPaused {
		t.Errorf("stored status = %q want paused", stored.Status)
	}

	// PATCH next_run sets the run time (run-now path).
	next := time.Now().Add(time.Minute).UTC().Format(time.RFC3339)
	rec2 := doJSON(t, h, "PATCH", "/v1/tasks/tp-1", "",
		map[string]string{"next_run": next})
	if rec2.Code != 200 {
		t.Fatalf("PATCH next_run = %d want 200 body=%s", rec2.Code, rec2.Body.String())
	}
	stored, _ := tasks.GetTask(db.Store, "tp-1")
	if stored.NextRun == nil || stored.NextRun.Format(time.RFC3339) != next {
		t.Errorf("stored next_run = %v want %s", stored.NextRun, next)
	}

	// Empty body → 400.
	if rec := doJSON(t, h, "PATCH", "/v1/tasks/tp-1", "", map[string]string{}); rec.Code != 400 {
		t.Fatalf("PATCH empty body = %d want 400", rec.Code)
	}

	// Gated by tasks:write.
	_, h2 := authSrv(t, fakeVerifier{sub: "user:u", scope: []string{"tasks:read"}})
	rec3 := doJSON(t, h2, "PATCH", "/v1/tasks/tp-1", "", map[string]string{"status": core.TaskPaused})
	if rec3.Code != 403 {
		t.Fatalf("PATCH without tasks:write = %d want 403", rec3.Code)
	}
}

// TestTaskDeleteEndpoint: DELETE /v1/tasks/{id} (tasks:write) removes the task
// and returns 200 {ok:true} (the shared cancel action's resreg shape); a token
// without tasks:write is 403.
func TestTaskDeleteEndpoint(t *testing.T) {
	db, h := authSrv(t, fakeVerifier{sub: "service:dashd", scope: []string{"tasks:write"}})
	seedTask(t, db, "td-1", "main", "web:main", "delete me")

	req := httptest.NewRequest("DELETE", "/v1/tasks/td-1", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("DELETE /v1/tasks/td-1 = %d want 200 body=%s", rec.Code, rec.Body.String())
	}
	if _, ok := tasks.GetTask(db.Store, "td-1"); ok {
		t.Fatal("task still present after DELETE")
	}

	// Gated by tasks:write.
	db2, h2 := authSrv(t, fakeVerifier{sub: "user:u", scope: []string{"tasks:read"}})
	seedTask(t, db2, "td-2", "main", "web:main", "kept")
	req2 := httptest.NewRequest("DELETE", "/v1/tasks/td-2", nil)
	rec2 := httptest.NewRecorder()
	h2.ServeHTTP(rec2, req2)
	if rec2.Code != 403 {
		t.Fatalf("DELETE without tasks:write = %d want 403", rec2.Code)
	}
	if _, ok := tasks.GetTask(db2.Store, "td-2"); !ok {
		t.Fatal("task removed despite 403")
	}
}

// PATCH status=active on a paused cron task resumes it the way resume_task does:
// the stale next_run goes and the scheduler fills the next cron instant.
func TestTaskPatchResumeClearsNextRun(t *testing.T) {
	db, h := authSrv(t, fakeVerifier{sub: "service:dashd", scope: []string{"tasks:write"}})
	stale := time.Now().Add(-48 * time.Hour)
	if err := tasks.CreateTask(store.NewOver(db.Obj()), core.Task{
		ID: "tp-resume", Owner: "main", ChatJID: "web:main", Prompt: "p",
		Cron: "0 9 * * *", NextRun: &stale, Status: core.TaskPaused, Created: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	rec := doJSON(t, h, "PATCH", "/v1/tasks/tp-resume", "", map[string]string{"status": core.TaskActive})
	if rec.Code != 200 {
		t.Fatalf("PATCH = %d body=%s", rec.Code, rec.Body.String())
	}
	if got, _ := tasks.GetTask(db.Store, "tp-resume"); got.Status != core.TaskActive || got.NextRun != nil {
		t.Errorf("status %q next_run %v, want active with no next_run", got.Status, got.NextRun)
	}
}

func TestTaskAuxFolderBoundary(t *testing.T) {
	db, h := authSrv(t, fakeVerifier{sub: "user:a", folder: "alice", scope: []string{"tasks:read", "tasks:write"}})
	for _, task := range []struct{ id, owner string }{{"own", "alice"}, {"child", "alice/team"}, {"other", "bob"}} {
		seedTask(t, db, task.id, task.owner, "web:"+task.owner, task.id)
	}
	for _, tc := range []struct {
		id   string
		want int
	}{{"own", 200}, {"child", 200}, {"other", 403}, {"missing", 404}} {
		t.Run(tc.id, func(t *testing.T) {
			if r := doGet(t, h, "/v1/tasks/"+tc.id+"/runs"); r.Code != tc.want {
				t.Errorf("read: %d, want %d", r.Code, tc.want)
			}
		})
	}
	verifier := fakeVerifier{sub: "service:routd", scope: []string{"tasks:read"}}
	open := NewServer(db, nil, nil, verifier, 0, "").Handler()
	if r := doGet(t, open, "/v1/tasks/missing/runs"); r.Code != 200 {
		t.Errorf("unrestricted missing read: %d", r.Code)
	}
}
