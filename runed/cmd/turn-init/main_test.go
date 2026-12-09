package main

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/kronael/arizuko/runed/internal/turnwire"
)

func TestLauncherRefusesSymlinkAndNonMountTargets(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "nested")
	if err := os.Symlink(root, path); err != nil {
		t.Fatal(err)
	}
	if err := checkMounts([]turnwire.Mount{{Path: path}}); !errors.Is(err, syscall.ELOOP) {
		t.Fatalf("symlink error = %v, want ELOOP", err)
	}
	if err := checkMounts([]turnwire.Mount{{Path: root}}); err == nil {
		t.Fatal("an existing directory is not evidence that Docker installed its bind")
	}
}
