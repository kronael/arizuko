package tasks

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
)

func TestDueTasksReadOnlyDueRows(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	now := time.Now()
	for i := range 40 {
		due := now.Add(time.Hour)
		if i == 0 {
			due = now.Add(-time.Minute)
		}
		if err := CreateTask(s, core.Task{ID: fmt.Sprint(i), Owner: "alice", Status: core.TaskActive, NextRun: &due}); err != nil {
			t.Fatal(err)
		}
	}
	c := &storetest.ReadCounter{Store: s.Obj()}
	reader := store.NewOver(c)
	tasks, err := DueTasks(reader, now)
	if err != nil || len(tasks) != 1 || tasks[0].ID != "0" {
		t.Fatalf("due tasks = %+v, %v", tasks, err)
	}
	if c.Rows > 4 {
		t.Fatalf("one due task read %d rows; want at most 4", c.Rows)
	}
	c.Rows = 0
	if tasks, err := DueTasks(reader, now); err != nil || len(tasks) != 0 || c.Rows != 0 {
		t.Fatalf("claimed task still due: %v, %v, rows=%d", tasks, err, c.Rows)
	}
}

func TestStateIndexMigrationRunsOnce(t *testing.T) {
	s, raw := storetest.OpenRaw(t)
	defer s.Close()
	ctx := context.Background()
	due := time.Now().Add(-time.Minute)
	w, err := taskCreate(core.Task{ID: "legacy", Status: core.TaskActive, NextRun: &due})
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := raw.GuardedBatch(ctx, nil, []objstore.Write{w}); err != nil || !ok {
		t.Fatalf("seed legacy: %v %v", ok, err)
	}
	if err := s.MigrateStateIndexes(ctx); err != nil {
		t.Fatal(err)
	}
	tasks, err := DueTasks(s, time.Now())
	if err != nil || len(tasks) != 1 || tasks[0].ID != "legacy" {
		t.Fatalf("migration lost work: %v %v", tasks, err)
	}
	c := &storetest.ReadCounter{Store: raw}
	if err := store.NewOver(c).MigrateStateIndexes(ctx); err != nil || c.Rows != 7 {
		t.Fatalf("second migration: %v, read %d rows", err, c.Rows)
	}
}

type stateRace struct {
	objstore.Store
	other *store.Store
	fired bool
	attrs map[string]string
}

func (r *stateRace) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	if !r.fired {
		r.fired = true
		attrs := r.attrs
		if attrs == nil {
			attrs = map[string]string{schema.AttrTaskStatus: core.TaskPaused}
		}
		key, _ := taskKey("race")
		if err := r.other.WriteEntities(ctx, nil, objstore.Write{
			Op: objstore.Update, Entity: schema.ScheduledTasks, Key: key, Attrs: attrs,
		}); err != nil {
			return false, err
		}
	}
	return r.Store.GuardedBatch(ctx, checks, writes)
}

func TestDueTaskClaimKeepsConcurrentReschedule(t *testing.T) {
	s, raw := storetest.OpenRaw(t)
	defer s.Close()
	now := time.Now()
	due := now.Add(-time.Minute)
	if err := CreateTask(s, core.Task{ID: "race", Status: core.TaskActive, NextRun: &due}); err != nil {
		t.Fatal(err)
	}
	race := store.NewOver(&stateRace{Store: raw, other: s,
		attrs: map[string]string{schema.AttrTaskNextRun: now.Add(time.Hour).Format(time.RFC3339)},
	})
	tasks, err := DueTasks(race, now)
	if err != nil || len(tasks) != 0 {
		t.Fatalf("claimed a rescheduled task: %v %v", tasks, err)
	}
	task, _ := GetTask(s, "race")
	if task.Status != core.TaskActive || task.NextRun == nil || !task.NextRun.After(now) {
		t.Fatalf("reschedule lost: %+v", task)
	}
}

func TestStateIndexKeepsConcurrentTransition(t *testing.T) {
	s, raw := storetest.OpenRaw(t)
	defer s.Close()
	due := time.Now().Add(-time.Minute)
	if err := CreateTask(s, core.Task{ID: "race", Status: core.TaskActive, NextRun: &due}); err != nil {
		t.Fatal(err)
	}
	race := store.NewOver(&stateRace{Store: raw, other: s})
	key, _ := taskKey("race")
	if err := race.WriteEntities(context.Background(), nil, objstore.Write{
		Op: objstore.Update, Entity: schema.ScheduledTasks, Key: key,
		Attrs: map[string]string{attrTaskPrompt: "changed"},
	}); err != nil {
		t.Fatal(err)
	}
	task, ok := GetTask(s, "race")
	if !ok || task.Status != core.TaskPaused || task.Prompt != "changed" {
		t.Fatalf("concurrent pause lost: %+v", task)
	}
	c := &storetest.ReadCounter{Store: raw}
	tasks, err := DueTasks(store.NewOver(c), time.Now())
	if err != nil || len(tasks) != 0 || c.Rows != 0 {
		t.Fatalf("paused task left due work: %v %v rows=%d", tasks, err, c.Rows)
	}
}

func TestStateIndexWriteSemantics(t *testing.T) {
	s, raw := storetest.OpenRaw(t)
	defer s.Close()
	ctx := context.Background()
	key, _ := taskKey("ops")
	write := func(w objstore.Write) {
		t.Helper()
		w.Entity, w.Key = schema.ScheduledTasks, key
		if err := s.WriteEntities(ctx, nil, w); err != nil {
			t.Fatal(err)
		}
	}
	write(objstore.Write{Op: objstore.Merge,
		Init:  map[string]string{schema.AttrTaskStatus: core.TaskActive},
		Attrs: map[string]string{schema.AttrTaskNextRun: "2020-01-01T00:00:00Z", attrTaskPrompt: "first"}})
	write(objstore.Write{Op: objstore.Merge,
		Init:  map[string]string{attrTaskPrompt: "wrong"},
		Attrs: map[string]string{schema.AttrTaskStatus: core.TaskPaused}})
	task, ok := GetTask(s, "ops")
	if !ok || task.Prompt != "first" || task.Status != core.TaskPaused {
		t.Fatalf("merge changed initial values: %+v", task)
	}
	write(objstore.Write{Op: objstore.Put, Attrs: map[string]string{
		schema.AttrTaskStatus: core.TaskActive, schema.AttrTaskNextRun: "2020-01-01T00:00:00Z"}})
	task, _ = GetTask(s, "ops")
	if task.Prompt != "" {
		t.Fatalf("put retained old attributes: %+v", task)
	}
	write(objstore.Write{Op: objstore.Update, Remove: []string{schema.AttrTaskStatus}})
	c := &storetest.ReadCounter{Store: raw}
	if tasks, err := DueTasks(store.NewOver(c), time.Now()); err != nil || len(tasks) != 0 || c.Rows != 0 {
		t.Fatalf("removed state remains indexed: %v %v rows=%d", tasks, err, c.Rows)
	}
	write(objstore.Write{Op: objstore.Update, Attrs: map[string]string{schema.AttrTaskStatus: core.TaskActive}})
	write(objstore.Write{Op: objstore.Delete})
	c.Rows = 0
	if tasks, err := DueTasks(store.NewOver(c), time.Now()); err != nil || len(tasks) != 0 || c.Rows != 0 {
		t.Fatalf("deleted state remains indexed: %v %v rows=%d", tasks, err, c.Rows)
	}
}
