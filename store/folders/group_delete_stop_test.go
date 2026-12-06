package folders

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
)

type failGroupList struct {
	objstore.Store
	fired bool
}

func (s *failGroupList) Query(ctx context.Context, q objstore.Query) ([]objstore.Item, error) {
	if q.Entity == schema.Groups && !s.fired {
		s.fired = true
		return nil, errors.New("group list unavailable")
	}
	return s.Store.Query(ctx, q)
}

func TestDeleteGroupStopsBeforePurgeOnChildListError(t *testing.T) {
	base := storetest.OpenMem(t)
	for _, folder := range []string{"world", "world/child"} {
		if err := groups.PutGroupRow(base, core.Group{Folder: folder}); err != nil {
			t.Fatal(err)
		}
	}
	fault := &failGroupList{Store: base.Obj()}
	s := store.NewOver(fault)
	var stopped []string
	removed, _, err := DeleteGroupStopping(t.Context(), s, "world", func(_ context.Context, folder string) error { stopped = append(stopped, folder); return nil })
	if err == nil || !fault.fired || removed != 0 || len(stopped) != 0 {
		t.Fatalf("removed = %d, stopped = %v, error = %v", removed, stopped, err)
	}
	for _, folder := range []string{"world", "world/child"} {
		if _, ok := groups.GroupByFolder(base, folder); !ok {
			t.Fatalf("group %s was deleted", folder)
		}
	}
}

// Deleting `eval` with a child `eval/child` -> stop is called once for each of
// the two folders, and neither folder resolves any more at that moment, so
// routd cannot dispatch into a folder whose run is being stopped.
func TestDeleteGroupStoppingStopsEachFolderAfterThePurge(t *testing.T) {
	s := storetest.OpenMem(t)
	for _, folder := range []string{"eval", "eval/child", "keeper"} {
		if err := groups.PutGroupRow(s, core.Group{Folder: folder, AddedAt: time.Now()}); err != nil {
			t.Fatalf("seed %s: %v", folder, err)
		}
	}
	var stopped []string
	stillResolved := map[string]bool{}
	stop := func(_ context.Context, folder string) error {
		stopped = append(stopped, folder)
		_, stillResolved[folder] = groups.GroupByFolder(s, folder)
		return nil
	}

	removed, _, err := DeleteGroupStopping(context.Background(), s, "eval", stop)
	if err != nil {
		t.Fatalf("DeleteGroupStopping: %v", err)
	}

	if removed != 2 {
		t.Errorf("removed = %d, want 2", removed)
	}
	slices.Sort(stopped)
	if !slices.Equal(stopped, []string{"eval", "eval/child"}) {
		t.Fatalf("stopped = %v, want [eval eval/child]", stopped)
	}
	for _, folder := range stopped {
		if stillResolved[folder] {
			t.Errorf("%s still had a groups row when its run was stopped", folder)
		}
	}
	if _, ok := groups.GroupByFolder(s, "keeper"); !ok {
		t.Error("keeper was deleted")
	}
}

// One stop fails -> the purge stands, the other folder is still stopped, and
// the error names the folder whose stop failed.
func TestDeleteGroupStoppingReturnsStopErrorsAfterThePurge(t *testing.T) {
	s := storetest.OpenMem(t)
	for _, folder := range []string{"eval", "eval/child"} {
		if err := groups.PutGroupRow(s, core.Group{Folder: folder, AddedAt: time.Now()}); err != nil {
			t.Fatalf("seed %s: %v", folder, err)
		}
	}
	var stopped []string
	stop := func(_ context.Context, folder string) error {
		stopped = append(stopped, folder)
		if folder == "eval" {
			return errors.New("runed unreachable")
		}
		return nil
	}

	removed, _, err := DeleteGroupStopping(context.Background(), s, "eval", stop)

	if err == nil || !strings.Contains(err.Error(), "stop eval: runed unreachable") {
		t.Fatalf("err = %v, want it to name the failed stop of eval", err)
	}
	if removed != 2 {
		t.Errorf("removed = %d, want 2: the purge must stand", removed)
	}
	if len(stopped) != 2 {
		t.Errorf("stopped = %v, want both folders tried", stopped)
	}
	if _, ok := groups.GroupByFolder(s, "eval"); ok {
		t.Error("the stop error undid the purge")
	}
}
