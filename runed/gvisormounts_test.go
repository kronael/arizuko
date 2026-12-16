package runed

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/kronael/arizuko/core"
	"golang.org/x/sys/unix"
)

func mustReadMounts(t *testing.T, r io.Reader, dir string) []string {
	t.Helper()
	mounts, err := mountedUnder(r, dir)
	if err != nil {
		t.Fatal(err)
	}
	return mounts
}

// The teardown reads the live mount table rather than the plan, so a disk scan
// after a runed crash tears down a tree whose plan died with the process that
// made it. Longest path first: a parent cannot unmount while a child is mounted in it.
func TestMountedUnderFindsThisStagingBindsLongestFirst(t *testing.T) {
	const mountinfo = `25 30 0:22 / /proc rw,nosuid,nodev,noexec,relatime shared:5 - proc proc rw
712 30 253:1 /srv/data/arizuko_krons/groups/solo/inbox /srv/data/arizuko_krons/gvisor-slots/h1/0 rw,relatime shared:1 - ext4 /dev/sda1 rw
713 712 253:1 /root/.codex /srv/data/arizuko_krons/gvisor-slots/h1/0/.codex ro,relatime shared:1 - ext4 /dev/sda1 rw
714 30 253:1 /srv/other /srv/data/arizuko_krons/gvisor-slots/h2/0 rw,relatime shared:1 - ext4 /dev/sda1 rw
715 30 253:1 /srv/w /srv/data/arizuko_krons/gvisor-slots/h1/1/my\040share rw,relatime shared:1 - ext4 /dev/sda1 rw
`
	got := mustReadMounts(t, strings.NewReader(mountinfo), "/srv/data/arizuko_krons/gvisor-slots/h1")
	want := []string{
		"/srv/data/arizuko_krons/gvisor-slots/h1/1/my share",
		"/srv/data/arizuko_krons/gvisor-slots/h1/0/.codex",
		"/srv/data/arizuko_krons/gvisor-slots/h1/0",
	}
	if !slices.Equal(got, want) {
		t.Errorf("mounts under the staging dir\ngot:  %v\nwant: %v", got, want)
	}
	if len(mustReadMounts(t, strings.NewReader(mountinfo), "/srv/data/arizuko_krons/gvisor-slots/h")) != 0 {
		t.Error("a partial path must not match a mount point")
	}
}

func TestMountedUnderRejectsPartialInventory(t *testing.T) {
	r := io.MultiReader(strings.NewReader("1 2 0:1 / /stage/0 rw - tmpfs tmpfs rw\n"), iotest.ErrReader(io.ErrUnexpectedEOF))
	got, err := mountedUnder(r, "/stage")
	if got != nil || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated inventory: %v, %v", got, err)
	}
}

// The turn's /tmp starts empty even where a turn under the same dir left
// scratch behind, and has /tmp's own mode.
func TestPrepareTmpStartsEmptyAndIsTheGuestsTmp(t *testing.T) {
	turnDir := t.TempDir()
	stale := filepath.Join(turnDir, "tmp", "left-by-an-earlier-turn", "f")
	if err := os.MkdirAll(filepath.Dir(stale), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stale, []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := prepareTmp(turnDir)
	if err != nil {
		t.Fatalf("prepareTmp: %v", err)
	}
	want := core.Mount{Host: filepath.Join(turnDir, "tmp"), Container: "/tmp"}
	if m != want {
		t.Errorf("mount = %+v, want %+v", m, want)
	}
	left, err := os.ReadDir(m.Host)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Errorf("the turn's /tmp holds %d entries from an earlier turn", len(left))
	}
	fi, err := os.Stat(m.Host)
	if err != nil {
		t.Fatal(err)
	}
	if got := fi.Mode() & (os.ModePerm | os.ModeSticky); got != os.ModeSticky|0o777 {
		t.Errorf("mode = %v, want %v", got, os.ModeSticky|0o777)
	}
}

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

func TestParseTurnMemory(t *testing.T) {
	for in, want := range map[string]int64{"1G": 1 << 30, "3g": 3 << 30, "2047": 2047 << 20, "512M": 512 << 20} {
		got, err := parseTurnMemory(in)
		if err != nil || got != want {
			t.Errorf("parseTurnMemory(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "2T", "-1G", "lots"} {
		if _, err := parseTurnMemory(in); err == nil {
			t.Errorf("parseTurnMemory(%q) must refuse", in)
		}
	}
	if got, err := parseTurnMemory(guestMemDefault); err != nil || got != 1<<30 {
		t.Errorf("guestMemDefault %q = %d, %v; want 1 GiB", guestMemDefault, got, err)
	}
}
