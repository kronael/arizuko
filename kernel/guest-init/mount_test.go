package main

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestGuestMountRefusesNestedSymlink(t *testing.T) {
	root, source := t.TempDir(), t.TempDir()
	parent := filepath.Join(root, "home")
	if err := os.Mkdir(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(source, filepath.Join(parent, "linked")); err != nil {
		t.Fatal(err)
	}
	op := mountOp{Source: source, Target: filepath.Join(parent, "linked", "target"), Flags: syscall.MS_BIND}
	err := applyMount(root, op, func(_, _, _ string, _ uintptr, _ string) error {
		t.Error("mount reached a symlink component")
		return syscall.EPERM
	})
	if !errors.Is(err, syscall.ELOOP) {
		t.Fatalf("mount error = %v, want ELOOP", err)
	}
	if _, err := os.Stat(filepath.Join(source, "target")); !os.IsNotExist(err) {
		t.Fatalf("created a target through a symlink: %v", err)
	}
}

func TestGuestMountPinsDestination(t *testing.T) {
	root, source := t.TempDir(), t.TempDir()
	target := filepath.Join(root, "home", "target")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	original, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	op := mountOp{Source: source, Target: target, Flags: syscall.MS_BIND}
	err = applyMount(root, op, func(_, pinned, _ string, _ uintptr, _ string) error {
		if err := os.Rename(target, target+"-old"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(target, 0o755); err != nil {
			t.Fatal(err)
		}
		got, err := os.Stat(pinned)
		if err != nil || !os.SameFile(original, got) {
			t.Errorf("mount target %q lost the checked inode: %v", pinned, err)
		}
		return syscall.EPERM
	})
	if !errors.Is(err, syscall.EPERM) {
		t.Fatalf("mount error = %v, want the injected EPERM", err)
	}
}
