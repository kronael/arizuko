package runed

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestUnmountStagedMountsClearsAnOvermountedTree(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("mounting needs root; run in a private mount namespace")
	}
	stage := filepath.Join(t.TempDir(), "run_x")
	for _, slot := range []string{"0", "1"} {
		path := filepath.Join(stage, slot)
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := unix.Mount("tmpfs", path, "tmpfs", 0, ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := unix.Mount("tmpfs", stage, "tmpfs", 0, ""); err != nil {
		t.Fatal(err)
	}
	for _, slot := range []string{"0", "1"} {
		if err := os.Mkdir(filepath.Join(stage, slot), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _ = unmountStagedMounts(stage) })
	if err := unmountStagedMounts(stage); err != nil {
		t.Fatalf("overmounted staging tree not torn down: %v", err)
	}
}
