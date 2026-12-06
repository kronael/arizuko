package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/routd"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/tasks"
)

// realRoutd serves routd's own handler over the store the test seeds, so a
// reader is checked against the body the daemon writes and not against the
// stub's copy of it.
func realRoutd(t *testing.T, db objstore.Store) string {
	t.Helper()
	owner := routd.OpenOver(db)
	srv := httptest.NewServer(routd.NewServer(owner,
		routd.NewLoop(owner, nil, routd.LoopConfig{}), nil, nil, 0, "").Handler())
	t.Cleanup(srv.Close)
	return srv.URL
}

// A page that cannot decode routd's answer shows "could not reach routd" for
// data that is there. Each reader decodes the live handler's body and returns
// the seeded row.
func TestReadersDecodeRoutdsOwnAnswer(t *testing.T) {
	db := routdDB(t)
	seedFolder(t, db, "team")
	seedRouteToken(t, db, routes.RouteToken{JID: "web:team", OwnerFolder: "team", TargetFolder: "team"})
	seedRouteToken(t, db, routes.RouteToken{JID: "web:other", OwnerFolder: "other", TargetFolder: "other"})
	seedScheduledTask(t, db, core.Task{ID: "t-1", Owner: "team", ChatJID: "web:team",
		Prompt: "p", Cron: "0 9 * * *", Status: core.TaskActive})
	if err := tasks.RecordTaskRun(store.NewOver(db), tasks.TaskRunLog{
		TaskID: "t-1", RunAt: time.Now().UTC(), DurationMS: 12, Status: "ok",
	}); err != nil {
		t.Fatalf("seed run log: %v", err)
	}
	seedRoute(t, db, core.Route{Seq: 1, Match: "room=1", Target: "team"})
	seedGrant(t, db, core.ACLRow{Principal: "bob@x", Action: "mcp:send", Scope: "team", Effect: "allow"})

	d := &dash{routd: db, routdURL: realRoutd(t, db)}
	ctx := context.Background()

	t.Run("route tokens", func(t *testing.T) {
		rows, err := d.listRouteTokens(ctx, "team")
		if err != nil {
			t.Fatalf("listRouteTokens: %v", err)
		}
		if len(rows) != 1 || rows[0].JID != "web:team" {
			t.Fatalf("route tokens = %+v, want the one seeded for web:team", rows)
		}
	})
	t.Run("task runs", func(t *testing.T) {
		runs, err := d.taskRuns(ctx, "t-1")
		if err != nil {
			t.Fatalf("taskRuns: %v", err)
		}
		if len(runs) != 1 || runs[0].Status != "ok" || runs[0].DurationMS != 12 {
			t.Fatalf("task runs = %+v, want the one seeded run", runs)
		}
	})
	t.Run("folders", func(t *testing.T) {
		folders, err := d.foldersViaRoutd(ctx)
		if err != nil || len(folders) != 1 || folders[0] != "team" {
			t.Fatalf("folders = %v, %v", folders, err)
		}
	})
	t.Run("tasks", func(t *testing.T) {
		tasks, err := d.loadTasks(ctx)
		if err != nil || len(tasks) != 1 || tasks[0].ID != "t-1" {
			t.Fatalf("tasks = %+v, %v", tasks, err)
		}
	})
	t.Run("task", func(t *testing.T) {
		task, found, err := d.getTask(ctx, "t-1")
		if err != nil || !found || task.Owner != "team" {
			t.Fatalf("task = %+v, %v, %v", task, found, err)
		}
		if _, found, err := d.getTask(ctx, "t-none"); err != nil || found {
			t.Fatalf("missing task: found=%v err=%v, want not found and no error", found, err)
		}
	})
	t.Run("routes", func(t *testing.T) {
		routes, err := d.listRoutes(ctx)
		if err != nil || len(routes) != 1 || routes[0].Target != "team" {
			t.Fatalf("routes = %+v, %v", routes, err)
		}
	})
	t.Run("acl", func(t *testing.T) {
		rows, err := d.listACL(ctx, "team")
		if err != nil {
			t.Fatalf("listACL: %v", err)
		}
		var found bool
		for _, r := range rows {
			found = found || r.Principal == "bob@x"
		}
		if !found {
			t.Fatalf("acl = %+v, want bob@x's row", rows)
		}
	})
	t.Run("group", func(t *testing.T) {
		g, err := d.getGroup(ctx, "team")
		if err != nil || g.Folder != "team" {
			t.Fatalf("group = %+v, %v", g, err)
		}
	})
	t.Run("aggregates", func(t *testing.T) {
		if _, err := d.sessionCountsViaRoutd(ctx); err != nil {
			t.Errorf("session counts: %v", err)
		}
		if _, err := d.messageVolumeViaRoutd(ctx); err != nil {
			t.Errorf("message volume: %v", err)
		}
		if _, err := d.activityViaRoutd(ctx, "", 10); err != nil {
			t.Errorf("activity: %v", err)
		}
		if _, err := d.principalsViaRoutd(ctx); err != nil {
			t.Errorf("principals: %v", err)
		}
		if _, err := d.listUnrouted(ctx); err != nil {
			t.Errorf("unrouted: %v", err)
		}
		if _, err := d.answeringViaRoutd(ctx); err != nil {
			t.Errorf("answering: %v", err)
		}
		if _, err := d.costSummary(ctx, core.TS(time.Now().Add(-time.Hour))); err != nil {
			t.Errorf("cost summary: %v", err)
		}
	})
	t.Run("pages", func(t *testing.T) {
		for _, path := range []string{"/dash/engagement/", "/dash/approvals/", "/dash/github_sources/", "/dash/turn-control/"} {
			w := httptest.NewRecorder()
			newMux(d).ServeHTTP(w, asOperator(httptest.NewRequest("GET", path, nil)))
			if w.Code != http.StatusOK || strings.Contains(w.Body.String(), `class="banner-err"`) {
				t.Errorf("GET %s = %d, body=%q", path, w.Code, w.Body.String())
			}
		}
	})
}
