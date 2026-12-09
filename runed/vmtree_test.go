package runed

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/iotest"

	"github.com/kronael/arizuko/container"
	"github.com/kronael/arizuko/core"
)

// turnMounts is the shape buildMounts produces: nine families, one of which is
// the agent's ipc dir and two of which are single files.
func turnMounts() []core.Mount {
	return []core.Mount{
		{Host: "/srv/g/solo/inbox", Container: "/home/node"},
		{Host: "/srv/app-src", Container: "/opt/arizuko", RO: true},
		{Host: "/srv/g/solo/share", Container: "/var/lib/share"},
		{Host: "/srv/ipc/solo/inbox", Container: ipcMount},
		{Host: "/srv/g/solo/inbox/.codex", Container: "/home/node/.codex"},
		{Host: "/root/.codex/auth.json", Container: "/home/node/.codex/auth.json", RO: true},
		{Host: "/srv/web/pub", Container: "/var/lib/www", RO: true},
	}
}

// The tree mirrors the guest's own layout, and the ipc dir is NOT in it.
//
// Both halves are load-bearing. A unix socket does not cross virtio-fs — a
// bind-mounted socket answers "Operation not supported" — so an ipc dir staged
// into the share would give the agent a socket that exists and cannot be dialed,
// which is a turn that makes no tool call and says nothing about why. And the
// order is a parent before its children, because the guest mounts them in this
// order: /home/node/.codex staged before /home/node would be overlaid by it.
func TestTreePlanMirrorsGuestPathsAndKeepsIpcOutOfTheShare(t *testing.T) {
	plan := treePlan(turnMounts())
	want := []treeEntry{
		{Host: "/srv/g/solo/inbox", Path: "/home/node", RO: false},
		{Host: "/srv/g/solo/inbox/.codex", Path: "/home/node/.codex", RO: false},
		{Host: "/root/.codex/auth.json", Path: "/home/node/.codex/auth.json", RO: true},
		{Host: "/srv/app-src", Path: "/opt/arizuko", RO: true},
		{Host: "/srv/g/solo/share", Path: "/var/lib/share", RO: false},
		{Host: "/srv/web/pub", Path: "/var/lib/www", RO: true},
	}
	if !reflect.DeepEqual(plan.Mounts, want) {
		t.Errorf("staging plan\ngot:  %+v\nwant: %+v", plan.Mounts, want)
	}
	if !slices.Equal(plan.Tmpfs, []string{ipcMount}) {
		t.Errorf("the ipc dir must be a guest tmpfs, got tmpfs=%v", plan.Tmpfs)
	}
	for _, e := range plan.Mounts {
		if e.Path == ipcMount {
			t.Fatal("the ipc dir must not reach the share: its socket cannot cross virtio-fs")
		}
	}
}

// Read-only survives the plan. A grant that downgrades a family to ro is the
// whole reason the flag exists, and a tree that dropped it would hand a folder a
// writable copy of what it was granted read.
func TestTreePlanKeepsReadOnly(t *testing.T) {
	plan := treePlan([]core.Mount{
		{Host: "/srv/share", Container: "/var/lib/share", RO: true},
	})
	if len(plan.Mounts) != 1 || !plan.Mounts[0].RO {
		t.Errorf("ro lost in the plan: %+v", plan.Mounts)
	}
}

// A bind target must match its source's kind: the two codex credentials are
// single files overmounted read-only, and a directory target for a file source is
// ENOTDIR at mount time — a failure that would only show up on a host with
// HOST_CODEX_DIR set.
func TestStageTargetsMatchTheSourceKind(t *testing.T) {
	root := t.TempDir()
	hostDir := filepath.Join(root, "home")
	hostFile := filepath.Join(root, "auth.json")
	if err := os.MkdirAll(hostDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hostFile, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	tree := treeFor(filepath.Join(root, "vm"))
	plan := treePlan([]core.Mount{
		{Host: hostDir, Container: "/home/node"},
		{Host: hostFile, Container: "/home/node/.codex/auth.json", RO: true},
	})
	if err := tree.stageTargets(plan); err != nil {
		t.Fatalf("stageTargets: %v", err)
	}
	fi, err := os.Stat(filepath.Join(tree.dir, "home/node"))
	if err != nil || !fi.IsDir() {
		t.Errorf("a directory source needs a directory target: %v", err)
	}
	// /home/node is bound over the tree first, so a point under it must exist in
	// the home's source, where the nested bind resolves (a missing one failed
	// every turn of v0.71.4 with ENOENT).
	fi, err = os.Stat(filepath.Join(hostDir, ".codex/auth.json"))
	if err != nil || !fi.Mode().IsRegular() {
		t.Errorf("a file source under a bound home needs a file target in the home's source: %v", err)
	}
	// The manifest is inside the share, so the guest reads the same declaration
	// the host wrote instead of a second copy on the control channel.
	b, err := os.ReadFile(filepath.Join(tree.dir, treeManifestName))
	if err != nil {
		t.Fatalf("manifest: %v", err)
	}
	var got treeManifest
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("manifest is not JSON: %v", err)
	}
	if len(got.Mounts) != 2 || got.Mounts[0].Path != "/home/node" || !got.Mounts[1].RO {
		t.Errorf("manifest does not declare the plan the guest must mount: %+v", got)
	}
	if got.Mounts[0].Host != "" {
		t.Error("the manifest must not name host paths: the guest has no use for them")
	}
}

// A packaged skill is mounted at ~/.claude/skills/<name>, a point staged inside
// the group's home. The directories staging creates there belong to the run uid:
// the agent adds its own skills beside the packaged ones, and a root-owned
// ~/.claude/skills answered "Permission denied" to mkdir in a new group.
func TestStageTargetsInsideAHomeBelongToTheRunUID(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root to tell the run uid from the caller")
	}
	root := t.TempDir()
	for _, dir := range []string{filepath.Dir(root), root} {
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	home := filepath.Join(root, "home")
	skill := filepath.Join(root, "skill")
	for _, dir := range []string{home, skill} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	uid, _ := container.RunUID()
	if err := os.Chown(home, uid, uid); err != nil {
		t.Fatal(err)
	}
	tree := treeFor(filepath.Join(root, "vm"))
	plan := treePlan([]core.Mount{
		{Host: home, Container: "/home/node"},
		{Host: skill, Container: "/home/node/.claude/skills/packaged", RO: true},
	})
	if err := tree.stageTargets(plan); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/usr/bin/mkdir", filepath.Join(home, ".claude/skills/own"))
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(uid)}}
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("run uid cannot add a skill: %v: %s", err, output)
	}
}

// A source the renderer named and the host does not have is a refusal. The
// Docker substrate materializes a missing bind source as root, which is the
// failure buildMounts' own mkSlot exists to avoid.
func TestStageTargetsRefusesAMissingSource(t *testing.T) {
	tree := treeFor(t.TempDir())
	err := tree.stageTargets(treePlan([]core.Mount{
		{Host: filepath.Join(t.TempDir(), "gone"), Container: "/home/node"},
	}))
	if err == nil {
		t.Fatal("a missing mount source must refuse rather than be created")
	}
	if !strings.Contains(err.Error(), "/home/node") {
		t.Errorf("the refusal must name the guest path: %v", err)
	}
}

// The removal is what makes the teardown safe rather than merely ordered. A bind
// that is still mounted shows the GROUP'S OWN FILES inside the tree, so a
// recursive delete would delete a folder's home on the host. Anything the tree
// did not create stops it.
func TestTreeRemoveRefusesContentItDidNotCreate(t *testing.T) {
	tree := treeFor(t.TempDir())
	plan := treePlan([]core.Mount{{Host: t.TempDir(), Container: "/home/node"}})
	if err := tree.stageTargets(plan); err != nil {
		t.Fatal(err)
	}
	live := filepath.Join(tree.dir, "home/node/PERSONA.md")
	if err := os.WriteFile(live, []byte("# a group's own file\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := tree.remove()
	if err == nil {
		t.Fatal("a tree holding a non-empty file must not be removed")
	}
	if !strings.Contains(err.Error(), "PERSONA.md") {
		t.Errorf("the refusal must name the file it found: %v", err)
	}
	if _, serr := os.Stat(live); serr != nil {
		t.Errorf("the file must still be there: %v", serr)
	}
	// With it gone, the same tree removes cleanly: the refusal is about content,
	// not about the tree being unremovable.
	if err := os.Remove(live); err != nil {
		t.Fatal(err)
	}
	if err := tree.remove(); err != nil {
		t.Fatalf("an emptied tree must remove: %v", err)
	}
	if _, serr := os.Stat(tree.dir); !os.IsNotExist(serr) {
		t.Errorf("the tree dir must be gone: %v", serr)
	}
}

// The teardown reads the live mount table rather than the plan, so a disk scan
// after a runed crash tears down a tree whose plan died with the process that
// made it. Deepest first: a parent cannot unmount while a child is mounted in it.
func TestMountedUnderFindsThisTreesBindsDeepestFirst(t *testing.T) {
	const mountinfo = `25 30 0:22 / /proc rw,nosuid,nodev,noexec,relatime shared:5 - proc proc rw
712 30 253:1 /srv/data/arizuko_krons/groups/solo/inbox /srv/data/arizuko_krons/vms/h1/tree/home/node rw,relatime shared:1 - ext4 /dev/sda1 rw
713 712 253:1 /root/.codex /srv/data/arizuko_krons/vms/h1/tree/home/node/.codex ro,relatime shared:1 - ext4 /dev/sda1 rw
714 30 253:1 /srv/other /srv/data/arizuko_krons/vms/h2/tree/home/node rw,relatime shared:1 - ext4 /dev/sda1 rw
715 30 253:1 /srv/w /srv/data/arizuko_krons/vms/h1/tree/var/lib/my\040share rw,relatime shared:1 - ext4 /dev/sda1 rw
`
	got := mustReadMounts(t, strings.NewReader(mountinfo), "/srv/data/arizuko_krons/vms/h1/tree")
	want := []string{
		"/srv/data/arizuko_krons/vms/h1/tree/home/node/.codex",
		"/srv/data/arizuko_krons/vms/h1/tree/var/lib/my share",
		"/srv/data/arizuko_krons/vms/h1/tree/home/node",
	}
	if !slices.Equal(got, want) {
		t.Errorf("mounts under the tree\ngot:  %v\nwant: %v", got, want)
	}
	// Another guest's tree is not this one's, and a prefix match on the string
	// alone would take it: h1/tree must not match h10/tree either.
	if len(mustReadMounts(t, strings.NewReader(mountinfo), "/srv/data/arizuko_krons/vms/h")) != 0 {
		t.Error("a partial path must not match a mount point")
	}
}

// TestTeardownScansTheTurnDirSoTheRootfsBindGoesToo pins BUGS `L381`. The release
// rootfs is exported through a read-only bind, because virtiofsd 1.10.1 has no
// read-only export flag and serves the `root` share as root — so the share's
// guarantee is the HOST's bind, not the guest's mount options.
//
// The bind sits BESIDE the tree rather than inside it: a release inside the tree
// would reach the guest through the `turn` share as well, writable. That places it
// outside a scan of the tree dir, so the teardown scans the TURN dir and one pass
// takes both. A scan of the tree alone leaves the release bound after every turn,
// and the turn dir can never be removed.
func TestTeardownScansTheTurnDirSoTheRootfsBindGoesToo(t *testing.T) {
	const mountinfo = `25 30 0:22 / /proc rw,nosuid,nodev,noexec,relatime shared:5 - proc proc rw
712 30 253:1 /srv/data/arizuko_krons/groups/solo/inbox /srv/data/arizuko_krons/vms/h1/tree/home/node rw,relatime shared:1 - ext4 /dev/sda1 rw
716 30 253:1 /srv/data/arizuko_images/rootfs-abc /srv/data/arizuko_krons/vms/h1/rootfs ro,relatime shared:1 - ext4 /dev/sda1 rw
714 30 253:1 /srv/other /srv/data/arizuko_krons/vms/h2/tree/home/node rw,relatime shared:1 - ext4 /dev/sda1 rw
`
	tree := treeFor("/srv/data/arizuko_krons/vms/h1")

	got := mustReadMounts(t, strings.NewReader(mountinfo), tree.scanRoot())
	want := []string{
		"/srv/data/arizuko_krons/vms/h1/tree/home/node",
		"/srv/data/arizuko_krons/vms/h1/rootfs",
	}
	if !slices.Equal(got, want) {
		t.Errorf("the teardown must find both binds, deepest first\ngot:  %v\nwant: %v", got, want)
	}

	// The rootfs bind is outside the tree, which is why the scan root had to move.
	// This is the assertion that fails if someone stages the release into the tree.
	if inTree := mustReadMounts(t, strings.NewReader(mountinfo), tree.dir); slices.Contains(inTree, want[1]) {
		t.Error("the release must not be bound inside the tree: the `turn` share exports it writable")
	}

	// A tree built from a path alone — a disk scan after a runed crash — still
	// scans the turn dir, because treeFor is the only way to make one.
	if tree.scanRoot() != "/srv/data/arizuko_krons/vms/h1" {
		t.Errorf("scanRoot = %q, want the turn dir", tree.scanRoot())
	}
}

// The turn's /tmp is a family on disk, handed to the tree like any other, and it
// starts empty even where a turn under the same dir left scratch behind. Mode is
// /tmp's own: the guest writes through the sticky bit, not through ownership.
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

func mustReadMounts(t *testing.T, r io.Reader, dir string) []string {
	t.Helper()
	mounts, err := mountedUnder(r, dir)
	if err != nil {
		t.Fatal(err)
	}
	return mounts
}

func TestMountedUnderRejectsPartialInventory(t *testing.T) {
	r := io.MultiReader(strings.NewReader("1 2 0:1 / /stage/0 rw - tmpfs tmpfs rw\n"), iotest.ErrReader(io.ErrUnexpectedEOF))
	got, err := mountedUnder(r, "/stage")
	if got != nil || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated inventory: %v, %v", got, err)
	}
}

func TestQemuTreeRejectsSymlinkInExtraRoot(t *testing.T) {
	root := t.TempDir()
	extra, outside := filepath.Join(root, "extra"), filepath.Join(root, "outside")
	for _, dir := range []string{extra, outside} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	source := filepath.Join(extra, "source")
	if err := os.Symlink(outside, source); err != nil {
		t.Fatal(err)
	}
	tree := treeFor(t.TempDir())
	tree.extraRoots = []string{extra}
	plan := treePlan([]core.Mount{{Host: source, Container: "/extra", RO: true}})
	if err := tree.stageTargets(plan); err == nil || !errors.Is(err, syscall.ELOOP) {
		t.Fatalf("staging did not reject a symlink under an extra root: %v", err)
	}
}
