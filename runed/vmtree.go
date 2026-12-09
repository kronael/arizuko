package runed

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/kronael/arizuko/container"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/mountsec"
	"github.com/kronael/arizuko/safefs"
	"golang.org/x/sys/unix"
)

// The turn dir's fixed names. One dir per turn holds everything the guest is
// served from, so the reap knows what to remove without remembering it.
const (
	// treeDirName is the staging tree, and it is virtiofsd's source for the
	// `turn` share.
	treeDirName = "tree"
	// treeManifestName sits at the tree root — inside the share, so the guest
	// reads the same declaration the host wrote, rather than a second copy on
	// the control channel. No family mounts at /mounts.json, so it collides
	// with nothing the tree mirrors.
	treeManifestName = "mounts.json"
	// rootfsDirName is where the release rootfs is bound READ-ONLY, and it is
	// virtiofsd's source for the `root` share. The bind is the enforcement: 1.10.1
	// has no read-only export flag, so without it the share's guarantee rests on
	// the GUEST choosing to mount it ro — and a guest is the untrusted half. A
	// guest that mounted it rw would write the release every later turn boots from,
	// on every instance, because the artifact is shared by content hash (BUGS
	// `L381`).
	rootfsDirName = "rootfs"
	// tmpDirName is the turn's /tmp on disk, bound into the tree like any
	// family. Each turn gets it empty and the reap deletes it, so /tmp is wiped
	// per turn without holding guest RAM.
	tmpDirName   = "tmp"
	guestTmp     = "/tmp"
	rootSockName = "root.sock"
	turnSockName = "turn.sock"
	qemuPidName  = "qemu.pid"
)

// treeEntry is one family in the staging tree. Path is the guest path, and it is
// ALSO the tree-relative path: the tree mirrors the guest's own layout, so there
// is no second naming scheme for the two sides to disagree about. An encoding
// that flattened the paths would have to escape, and `/mnt/a-b` and `/mnt/a/b`
// would collide the moment an operator declared both.
type treeEntry struct {
	// Host is the path on the host that this family's bytes come from.
	Host string `json:"-"`
	// Path is where the guest sees it, which is where the host stages it.
	Path string `json:"path"`
	// RO is enforced on the HOST: the bind is remounted read-only before
	// virtiofsd starts, so every write the daemon attempts is EROFS rather
	// than a mode the guest kernel could choose to ignore.
	RO bool `json:"ro"`
}

// treeManifest is what the host declares and guest-init reads. The guest
// bind-mounts each entry from /turn onto its own Path, in the order given, and
// mounts a tmpfs at each Tmpfs path.
type treeManifest struct {
	Mounts []treeEntry `json:"mounts"`
	// Tmpfs are the guest-local paths that are NOT in the share. A unix socket
	// does not cross virtio-fs — a bind-mounted socket answers "Operation not
	// supported" — so the agent's ipc dir is a guest tmpfs and its socket is
	// bridged over vsock instead (spec 8/41 §"The mechanisms").
	Tmpfs []string `json:"tmpfs"`
}

// treePlan turns the rendered mount table into the staging tree's plan. Pure:
// every path decision the guest sees is made here, so one Turn always yields one
// tree.
//
// Sorted by guest path, which puts a parent before its children
// (/home/node before /home/node/.codex before /home/node/.codex/auth.json) —
// the order both the host binds and the guest mounts in, and the layering the
// mount renderer already relies on.
func treePlan(mounts []core.Mount) treeManifest {
	var m treeManifest
	for _, mt := range mounts {
		if mt.Container == ipcMount {
			m.Tmpfs = append(m.Tmpfs, mt.Container)
			continue
		}
		m.Mounts = append(m.Mounts, treeEntry{Host: mt.Host, Path: mt.Container, RO: mt.RO})
	}
	sort.SliceStable(m.Mounts, func(i, j int) bool { return m.Mounts[i].Path < m.Mounts[j].Path })
	slices.Sort(m.Tmpfs)
	return m
}

// turnTree is one turn's staging tree on disk.
type turnTree struct {
	// dir is the tree root, which is virtiofsd's source for `turn`.
	dir string
	// turnDir is the tree's parent. teardown scans it rather than dir, so ONE
	// mountinfo pass covers the tree's binds and the read-only rootfs beside it.
	turnDir string
	// guard are the tenant-writable roots (the groups dir, the web dir) that a
	// mount source is resolved beneath with no symlink.
	guard      []string
	extraRoots []string
}

// treeFor names a turn dir's tree without touching the disk, so the disk scan
// can tear down a tree whose plan it never had.
func treeFor(turnDir string) *turnTree {
	return &turnTree{dir: filepath.Join(turnDir, treeDirName), turnDir: turnDir}
}

// bindRootfs binds the release rootfs read-only inside the turn dir and answers the
// path to export as the `root` share.
//
// The read-only-ness is the HOST's, which is the whole point: virtiofsd 1.10.1
// exports whatever it is given with no read-only flag, and it serves the root share
// as root, so the only thing standing between a guest and the release tree was the
// guest's own mount options. MS_RDONLY makes it a kernel fact the guest cannot
// influence (BUGS `L381`).
func (t *turnTree) bindRootfs(src string) (string, error) {
	target := filepath.Join(t.turnDir, rootfsDirName)
	if err := os.MkdirAll(target, 0o755); err != nil {
		return "", fmt.Errorf("rootfs mount point: %w", err)
	}
	if err := unix.Mount(src, target, "", unix.MS_BIND|unix.MS_REC, ""); err != nil {
		return "", fmt.Errorf("bind rootfs %s -> %s: %w", src, target, err)
	}
	if err := unix.Mount("", target, "", unix.MS_REMOUNT|unix.MS_BIND|unix.MS_RDONLY, ""); err != nil {
		return "", fmt.Errorf("remount rootfs ro %s: %w", target, err)
	}
	return target, nil
}

// prepareTmp makes the turn's /tmp, empty, and answers it as a family the tree
// binds. A dir an earlier turn left under the same turn dir is deleted first, so
// no turn starts with another's scratch. Root-owned 1777, as /tmp is in any
// distro: the agent writes through the sticky bit, not through ownership.
func prepareTmp(turnDir string) (core.Mount, error) {
	dir := filepath.Join(turnDir, tmpDirName)
	if err := os.RemoveAll(dir); err != nil {
		return core.Mount{}, fmt.Errorf("stale turn tmp %s: %w", dir, err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return core.Mount{}, fmt.Errorf("turn tmp: %w", err)
	}
	// Chmod, because Mkdir's mode passes through the umask.
	if err := os.Chmod(dir, os.ModeSticky|0o777); err != nil {
		return core.Mount{}, fmt.Errorf("turn tmp: %w", err)
	}
	return core.Mount{Host: dir, Container: guestTmp}, nil
}

// stageTargets creates the tree's mount points and writes the manifest. It makes
// no mount, so it needs no privilege — which is what lets a test assert the
// shape of the tree without a hypervisor or root.
//
// A bind target must match its source's kind: the two codex credentials are
// single FILES overmounted read-only, and a directory target for a file source
// is ENOTDIR at mount time.
func (t *turnTree) stageTargets(plan treeManifest) error {
	if err := os.MkdirAll(t.dir, 0o755); err != nil {
		return fmt.Errorf("staging tree: %w", err)
	}
	uid, _ := container.RunUID()
	for i, e := range plan.Mounts {
		root, target, nested := t.stagePath(plan.Mounts, i)
		src, err := t.pinSource(e.Host)
		if err != nil {
			// A source the renderer named and the host does not have: the
			// Docker substrate would materialize it as root, which is the
			// failure buildMounts' mkSlot exists to avoid. Refuse instead.
			return fmt.Errorf("staging tree: mount source %s (guest %s): %w", e.Host, e.Path, err)
		}
		fi, err := src.Stat()
		_ = src.Close()
		if err != nil {
			return fmt.Errorf("staging tree: mount source %s (guest %s): %w", e.Host, e.Path, err)
		}
		// A mount point inside a bound source is inside a group's home, which the
		// agent rearranges; each directory made there goes to the run uid, and
		// none is made through a symlink the agent planted.
		owner := -1
		if nested {
			owner = uid
		}
		dir := target
		if !fi.IsDir() {
			dir = filepath.Dir(target)
		}
		if err := safefs.MkdirAll(root, dir, 0o755, owner); err != nil {
			return fmt.Errorf("staging tree: target %s: %w", target, err)
		}
		if fi.IsDir() {
			continue
		}
		f, err := safefs.OpenFile(root, target, os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return fmt.Errorf("staging tree: file target %s: %w", target, err)
		}
		_ = f.Close()
	}
	b, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(t.dir, treeManifestName), append(b, '\n'), 0o644)
}

// mountSourceRoot is the trusted root that host is resolved beneath: the guard root that
// holds it, or the path itself when no tenant-writable root does.
func mountSourceRoot(guard []string, host string) string {
	for _, r := range guard {
		if _, ok := safefs.Under(r, host); ok {
			return r
		}
	}
	return host
}

// pinMountSource opens a mount source as an O_PATH handle. Under a guard root no
// component may be a symlink; elsewhere the path is the operator's own.
func pinMountSource(guard []string, host string) (*os.File, error) {
	if root := mountSourceRoot(guard, host); root != host {
		return safefs.Pin(root, host)
	}
	return os.OpenFile(host, unix.O_PATH|unix.O_CLOEXEC, 0)
}

func (t *turnTree) extraSource(host string) bool {
	return slices.ContainsFunc(t.extraRoots, func(root string) bool {
		return (mountsec.AllowedRoot{Path: root}).Contains(host)
	})
}

func (t *turnTree) pinSource(host string) (*os.File, error) {
	if t.extraSource(host) {
		return safefs.Pin("/", host)
	}
	return pinMountSource(t.guard, host)
}

// stagePath is where mount point i must exist when bindAll reaches it, with the
// root it is resolved beneath. Under an earlier bind, that bind hides the tree,
// so the point is made in the earlier bind's source. The plan is sorted by
// path, so the nearest earlier prefix is the deepest one.
func (t *turnTree) stagePath(mounts []treeEntry, i int) (root, path string, nested bool) {
	p := mounts[i].Path
	for j := i - 1; j >= 0; j-- {
		if rel, ok := strings.CutPrefix(p, mounts[j].Path+"/"); ok {
			host := mounts[j].Host
			root := mountSourceRoot(t.guard, host)
			if t.extraSource(host) {
				root = "/"
			}
			return root, filepath.Join(host, rel), true
		}
	}
	return t.dir, t.target(p), false
}

// target is the tree path for a guest path.
func (t *turnTree) target(guestPath string) string {
	return filepath.Join(t.dir, strings.TrimPrefix(guestPath, "/"))
}

// bindAll binds every family into the tree, read-only where the grant says so.
// It runs in runed's own mount namespace — runed is a compose service, so its
// container's namespace IS the private one, which is why this needs SYS_ADMIN
// and no unshare.
//
// Read-only is a bind plus a remount: MS_RDONLY on the initial MS_BIND is
// ignored by the kernel, so a single call would leave every "ro" family
// writable while reading as protected.
func (t *turnTree) bindAll(plan treeManifest) error {
	for _, e := range plan.Mounts {
		// Both ends are pinned with no symlink on the walk and bound through
		// /proc/self/fd, so what was checked is what is mounted: a link the
		// agent plants in its home cannot send a bind to another tenant's tree.
		src, err := t.pinSource(e.Host)
		if err != nil {
			return fmt.Errorf("bind source %s: %w", e.Host, err)
		}
		target := t.target(e.Path)
		dst, err := safefs.Pin(t.dir, target)
		if err != nil {
			_ = src.Close()
			return fmt.Errorf("bind target %s: %w", target, err)
		}
		err = bindPinnedMount(src, dst, unix.MS_REC)
		_ = src.Close()
		_ = dst.Close()
		if err != nil {
			return fmt.Errorf("bind %s -> %s: %w", e.Host, target, err)
		}
		if !e.RO {
			continue
		}
		// Pinned again: the handle above names the directory under the mount.
		bound, err := safefs.Pin(t.dir, target)
		if err != nil {
			return fmt.Errorf("remount ro %s: %w", target, err)
		}
		err = unix.Mount("", fdPath(bound), "", unix.MS_REMOUNT|unix.MS_BIND|unix.MS_RDONLY, "")
		_ = bound.Close()
		if err != nil {
			return fmt.Errorf("remount ro %s: %w", target, err)
		}
	}
	return nil
}

func bindPinnedMount(src, dst *os.File, flags uintptr) error {
	return unix.Mount(fdPath(src), fdPath(dst), "", unix.MS_BIND|flags, "")
}

func fdPath(f *os.File) string { return "/proc/self/fd/" + strconv.Itoa(int(f.Fd())) }

// scanRoot is what teardown unmounts under: the TURN dir when the tree knows it,
// so one pass covers the tree's own binds and the read-only rootfs beside them; the
// tree dir alone when a disk scan built this value from a path and nothing else.
func (t *turnTree) scanRoot() string {
	if t.turnDir != "" {
		return t.turnDir
	}
	return t.dir
}

// teardown unmounts everything under the turn dir and then removes the tree.
//
// The mount list comes from /proc/self/mountinfo rather than from the plan, so a
// disk scan after a runed crash tears down a tree whose plan died with the
// process that made it. Deepest first: a parent cannot unmount while a child is
// mounted inside it.
func (t *turnTree) teardown() error {
	if t == nil || t.dir == "" {
		return nil
	}
	if _, err := os.Stat(t.dir); os.IsNotExist(err) {
		return nil
	}
	if err := unmountStagedMounts(t.scanRoot()); err != nil {
		return err
	}
	return t.remove()
}

func unmountStagedMounts(root string) error {
	for range 2 {
		mounts, err := stagingMounts(root)
		if err != nil {
			return err
		}
		if len(mounts) == 0 {
			break
		}
		for _, m := range mounts {
			if err := unix.Unmount(m, 0); err != nil {
				// Lazy is the fallback, not the first try: a MNT_DETACH that
				// nobody re-checks leaves the bind alive under a dir the
				// removal below would then delete THROUGH.
				if err2 := unix.Unmount(m, unix.MNT_DETACH); err2 != nil {
					return fmt.Errorf("staging tree teardown: unmount %s: %w", m, err)
				}
			}
		}
	}
	left, err := stagingMounts(root)
	if err != nil {
		return err
	}
	if len(left) > 0 {
		return fmt.Errorf("staging tree %s still has %d mounts (%s); tree kept",
			root, len(left), strings.Join(left, ", "))
	}
	return nil
}

func stagingMounts(root string) ([]string, error) {
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return nil, fmt.Errorf("staging tree teardown: %w", err)
	}
	mounts, readErr := mountedUnder(f, root)
	if err := errors.Join(readErr, f.Close()); err != nil {
		return nil, fmt.Errorf("staging tree teardown: %w", err)
	}
	return mounts, nil
}

// remove deletes the emptied tree. It removes directories, the manifest and
// zero-length files — exactly what stageTargets created — and refuses on
// anything else.
//
// This is the check that makes the teardown safe rather than merely ordered: a
// bind that is still mounted shows the GROUP'S OWN FILES here, and a recursive
// delete would delete them on the host. A refusal that keeps a tree costs an
// operator one directory; the alternative costs a folder its home.
func (t *turnTree) remove() error {
	var dirs []string
	var foreign []string
	err := filepath.WalkDir(t.dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			dirs = append(dirs, p)
			return nil
		}
		if p == filepath.Join(t.dir, treeManifestName) {
			return os.Remove(p)
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		if fi.Size() != 0 || !fi.Mode().IsRegular() {
			foreign = append(foreign, p)
			return nil
		}
		return os.Remove(p)
	})
	if err != nil {
		return fmt.Errorf("staging tree %s: %w", t.dir, err)
	}
	if len(foreign) > 0 {
		return fmt.Errorf("staging tree %s holds %d file(s) it did not create (%s); tree kept",
			t.dir, len(foreign), strings.Join(foreign, ", "))
	}
	// Deepest first, so every dir is empty when it is removed.
	slices.Reverse(dirs)
	for _, d := range dirs {
		if err := os.Remove(d); err != nil {
			return fmt.Errorf("staging tree %s: %w", d, err)
		}
	}
	return nil
}

// mountedUnder returns every mount point at or under dir, deepest first, read
// from a mountinfo stream. Field 5 is the mount point (proc(5)
// /proc/<pid>/mountinfo); the kernel escapes space, tab, newline and backslash
// as octal there.
func mountedUnder(r io.Reader, dir string) ([]string, error) {
	var out []string
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 5 {
			continue
		}
		mp := unescapeMountinfo(f[4])
		if mp == dir || strings.HasPrefix(mp, dir+"/") {
			out = append(out, mp)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read mountinfo: %w", err)
	}
	sort.Slice(out, func(i, j int) bool { return len(out[i]) > len(out[j]) })
	return out, nil
}

// unescapeMountinfo undoes the octal escapes the kernel writes in a mount point.
func unescapeMountinfo(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			var v int
			if _, err := fmt.Sscanf(s[i+1:i+4], "%03o", &v); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
