package safefs

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// tree makes root/home (the tenant) and root/victim (another tenant), and a
// secret outside root.
func tree(t *testing.T) (root, home, victim, secret string) {
	t.Helper()
	top := t.TempDir()
	root = filepath.Join(top, "groups")
	home = filepath.Join(root, "a")
	victim = filepath.Join(root, "b")
	for _, d := range []string{home, victim} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	secret = filepath.Join(top, ".env")
	if err := os.WriteFile(secret, []byte("TOKEN=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return root, home, victim, secret
}

func TestReadFileRefusesSymlinks(t *testing.T) {
	root, home, victim, secret := tree(t)
	if err := os.WriteFile(filepath.Join(victim, "v.md"), []byte("victim"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "own.md"), []byte("own"), 0o644); err != nil {
		t.Fatal(err)
	}
	links := map[string]string{
		"env.md":  secret,                        // out of the root
		"peer.md": filepath.Join(victim, "v.md"), // another tenant
		"same.md": "own.md",                      // inside the home: still a link
	}
	for name, target := range links {
		if err := os.Symlink(target, filepath.Join(home, name)); err != nil {
			t.Fatal(err)
		}
		if data, err := ReadFile(root, filepath.Join(home, name), 1<<10); err == nil {
			t.Errorf("%s read through a symlink: %q", name, data)
		}
	}
	if err := os.Symlink("../b", filepath.Join(home, "dir")); err != nil {
		t.Fatal(err)
	}
	if data, err := ReadFile(root, filepath.Join(home, "dir", "v.md"), 1<<10); err == nil {
		t.Errorf("read through a symlinked directory: %q", data)
	}
	// An ancestor another group planted.
	if err := os.Symlink(victim, filepath.Join(root, "c")); err != nil {
		t.Fatal(err)
	}
	if data, err := ReadFile(root, filepath.Join(root, "c", "v.md"), 1<<10); err == nil {
		t.Errorf("read through a symlinked ancestor: %q", data)
	}
	if data, err := ReadFile(root, filepath.Join(home, "own.md"), 1<<10); err != nil || string(data) != "own" {
		t.Errorf("plain file = %q, %v", data, err)
	}
}

func TestReadFileMissingIsNotExist(t *testing.T) {
	root, home, _, _ := tree(t)
	if _, err := ReadFile(root, filepath.Join(home, "none"), 10); !os.IsNotExist(err) {
		t.Errorf("err = %v, want not-exist", err)
	}
}

func TestReadFileRefusesFIFOWithoutBlocking(t *testing.T) {
	root, home, _, _ := tree(t)
	fifo := filepath.Join(home, "SYSTEM.md")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := ReadFile(root, fifo, 10)
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, ErrNotRegular) {
			t.Errorf("err = %v, want ErrNotRegular", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ReadFile hung on a FIFO")
	}
}

func TestReadFileCap(t *testing.T) {
	root, home, _, _ := tree(t)
	p := filepath.Join(home, "big")
	if err := os.WriteFile(p, bytes.Repeat([]byte("x"), 11), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFile(root, p, 10); !errors.Is(err, ErrTooLarge) {
		t.Errorf("err = %v, want ErrTooLarge", err)
	}
	if data, err := ReadFile(root, p, 11); err != nil || len(data) != 11 {
		t.Errorf("at the cap: %d bytes, %v", len(data), err)
	}
}

func TestWriteFileReplacesALinkNeverWritesThrough(t *testing.T) {
	root, home, victim, secret := tree(t)
	target := filepath.Join(victim, "v.md")
	if err := os.WriteFile(target, []byte("victim"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, dst := range map[string]string{"caps": target, "env": secret} {
		link := filepath.Join(home, name)
		if err := os.Symlink(dst, link); err != nil {
			t.Fatal(err)
		}
		if err := WriteFile(root, link, []byte("new"), 0o644); err != nil {
			t.Fatal(err)
		}
		if fi, err := os.Lstat(link); err != nil || !fi.Mode().IsRegular() {
			t.Errorf("%s: the link was not replaced by a file: %v", name, err)
		}
	}
	for _, p := range []string{target, secret} {
		if data, _ := os.ReadFile(p); string(data) == "new" {
			t.Errorf("%s was written through a symlink", p)
		}
	}
}

func TestWriteFileRefusesLinkedDirectory(t *testing.T) {
	root, home, victim, _ := tree(t)
	if err := os.Symlink(victim, filepath.Join(home, ".claude")); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(root, filepath.Join(home, ".claude", "settings.json"), []byte("x"), 0o644); err == nil {
		t.Error("wrote through a symlinked directory")
	}
	if _, err := os.Stat(filepath.Join(victim, "settings.json")); err == nil {
		t.Error("file appeared in the victim's tree")
	}
}

func TestMkdirAllRefusesLinks(t *testing.T) {
	root, home, victim, _ := tree(t)
	if err := os.Symlink(victim, filepath.Join(home, "d")); err != nil {
		t.Fatal(err)
	}
	if err := MkdirAll(root, filepath.Join(home, "d", "x", "y"), 0o755, -1); err == nil {
		t.Error("MkdirAll followed a symlink")
	}
	if _, err := os.Stat(filepath.Join(victim, "x")); err == nil {
		t.Error("directory created in the victim's tree")
	}
	if err := MkdirAll(root, filepath.Join(home, "p", "q"), 0o755, -1); err != nil {
		t.Errorf("plain MkdirAll: %v", err)
	}
	if err := MkdirAll(root, filepath.Join(root, "..", "x"), 0o755, -1); err == nil {
		t.Error("MkdirAll left the root")
	}
}

// The pinned dir stays the one that was made after its name is renamed away.
func TestMkdirAllPinHoldsTheDirectory(t *testing.T) {
	root, home, _, _ := tree(t)
	dir := filepath.Join(home, "t", "turn")
	pin, err := MkdirAllPin(root, dir, 0o755, -1)
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Close() //nolint:errcheck // test cleanup
	moved := filepath.Join(home, "t", "moved")
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fmt.Sprintf("/proc/self/fd/%d/f", pin.Fd()), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(moved, "f")); err != nil {
		t.Errorf("write through the pin missed the moved dir: %v", err)
	}
}

func TestPinRefusesSymlinkAndOutside(t *testing.T) {
	root, home, victim, _ := tree(t)
	if err := os.Symlink(victim, filepath.Join(home, "share")); err != nil {
		t.Fatal(err)
	}
	if f, err := Pin(root, filepath.Join(home, "share")); err == nil {
		_ = f.Close()
		t.Error("Pin followed a symlink")
	}
	if f, err := Pin(root, filepath.Dir(root)); err == nil {
		_ = f.Close()
		t.Error("Pin left the root")
	}
	f, err := Pin(root, home)
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
}
