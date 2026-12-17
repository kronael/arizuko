package container

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/tasks"
)

const defaultTaskCount = 5

func groupCreateFixture(t *testing.T) (*store.Store, *core.Config) {
	t.Helper()
	s, err := store.OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	root := t.TempDir()
	return s, &core.Config{
		GroupsDir: filepath.Join(root, "groups"),
		IpcDir:    filepath.Join(root, "ipc"),
		WebDir:    filepath.Join(root, "web"),
	}
}

func TestCreateGroupWritesTheRowItsTasksAndTheRepo(t *testing.T) {
	s, cfg := groupCreateFixture(t)

	created, err := CreateGroup(context.Background(), s, cfg,
		core.Group{Folder: "atlas", AddedAt: time.Now()}, "")
	if err != nil || !created {
		t.Fatalf("CreateGroup = %v, %v; want created", created, err)
	}

	if _, ok := groups.GroupByFolder(s, "atlas"); !ok {
		t.Error("no group row")
	}
	if got := len(tasks.ListTasks(s, "atlas", false)); got != defaultTaskCount {
		t.Errorf("%d default tasks, want %d", got, defaultTaskCount)
	}
	if _, err := os.Stat(filepath.Join(cfg.GroupsDir, "atlas", ".git")); err != nil {
		t.Errorf("group dir is not a git repository: %v", err)
	}
}

// A registration carries no container_config, so a create that merged over an
// existing row would wipe the operator's mounts (BUGS L656). The refused batch
// also seeds no task for a folder that was already someone's.
func TestCreateGroupOverAFolderWithMountsChangesNothing(t *testing.T) {
	s, cfg := groupCreateFixture(t)
	mounts := core.GroupConfig{Mounts: []core.Mount{{Host: "/srv/x", Container: "x"}}}
	if err := groups.PutGroupRow(s, core.Group{Folder: "ops", Config: mounts}); err != nil {
		t.Fatal(err)
	}

	created, err := CreateGroup(context.Background(), s, cfg, core.Group{Folder: "ops"}, "")
	if err != nil || created {
		t.Fatalf("CreateGroup = %v, %v; want not created", created, err)
	}

	got, ok := groups.GroupByFolder(s, "ops")
	if !ok || len(got.Config.Mounts) != 1 {
		t.Errorf("mounts wiped: ok=%v config=%+v", ok, got.Config)
	}
	if n := len(tasks.ListTasks(s, "ops", false)); n != 0 {
		t.Errorf("%d tasks seeded for a folder somebody else created", n)
	}
}

// Both creators run the whole body. One wins the batch; the loser changes
// nothing in the store and removes nothing from the directory.
func TestTwoCreatesOfOneFolderLeaveOneGroupAndKeepTheDirectory(t *testing.T) {
	s, cfg := groupCreateFixture(t)
	keep := filepath.Join(cfg.GroupsDir, "race", "keep.txt")
	if err := os.MkdirAll(filepath.Dir(keep), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keep, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	won := 0
	for range 2 {
		wg.Go(func() {
			created, err := CreateGroup(context.Background(), s, cfg, core.Group{Folder: "race"}, "")
			if err != nil {
				t.Errorf("CreateGroup: %v", err)
			}
			if created {
				mu.Lock()
				won++
				mu.Unlock()
			}
		})
	}
	wg.Wait()

	if won != 1 {
		t.Errorf("%d creators won the folder, want 1", won)
	}
	if got := len(tasks.ListTasks(s, "race", false)); got != defaultTaskCount {
		t.Errorf("%d default tasks, want %d", got, defaultTaskCount)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("the directory lost a file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cfg.GroupsDir, "race", ".git")); err != nil {
		t.Errorf("group dir is not a git repository: %v", err)
	}
}

// The batch has committed when SetupGroup fails, so the folder exists; the
// retry finds it, makes the directory and the repository, and reports the
// folder as not created.
func TestCreateGroupRetryFinishesWhatAFailedSetupLeft(t *testing.T) {
	s, cfg := groupCreateFixture(t)
	if err := os.MkdirAll(cfg.WebDir, 0o755); err != nil {
		t.Fatal(err)
	}
	block := filepath.Join(cfg.WebDir, "pub")
	if err := os.WriteFile(block, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	created, err := CreateGroup(context.Background(), s, cfg, core.Group{Folder: "late"}, "")
	if err == nil || !created {
		t.Fatalf("CreateGroup = %v, %v; want created with the setup error", created, err)
	}
	if _, ok := groups.GroupByFolder(s, "late"); !ok {
		t.Fatal("the failed setup took the committed row with it")
	}
	if _, err := os.Stat(filepath.Join(cfg.GroupsDir, "late", ".git")); err == nil {
		t.Fatal("the repository exists before the retry")
	}

	if err := os.Remove(block); err != nil {
		t.Fatal(err)
	}
	created, err = CreateGroup(context.Background(), s, cfg, core.Group{Folder: "late"}, "")
	if err != nil || created {
		t.Fatalf("retry = %v, %v; want the existing folder finished", created, err)
	}
	if _, err := os.Stat(filepath.Join(cfg.WebDir, "pub", "late")); err != nil {
		t.Errorf("retry made no web slot: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cfg.GroupsDir, "late", ".git")); err != nil {
		t.Errorf("retry made no repository: %v", err)
	}
	if got := len(tasks.ListTasks(s, "late", false)); got != defaultTaskCount {
		t.Errorf("%d default tasks, want %d", got, defaultTaskCount)
	}
}

// A CLI run as root makes the repository as root. Everything in the group dir
// belongs to the agent's uid afterwards, or the agent cannot commit.
func TestGroupRepoBelongsToTheGroupUID(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("a non-root run cannot make a root-owned file to find")
	}
	dir := filepath.Join(t.TempDir(), "g")
	ensureGroupGitRepo(dir)
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		t.Fatalf("no repository: %v", err)
	}
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if uid := int(info.Sys().(*syscall.Stat_t).Uid); uid != containerUID {
			t.Errorf("%s is owned by uid %d, want %d", p, uid, containerUID)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
