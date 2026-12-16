package runed

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/docker/docker/api/types/mount"
	"github.com/kronael/arizuko/container"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/safefs"
	"golang.org/x/sys/unix"
)

func (g *gvisorRuntime) stageMounts(ctx context.Context, t Turn) ([]mount.Mount, error) {
	root := g.stageDir(t.Handle)
	if err := os.Mkdir(root, 0o700); err != nil {
		return nil, err
	}
	tmp, err := prepareTmp(root)
	if err != nil {
		return nil, err
	}
	// A root-owned tmp maps to no ID in the sandbox, which then refuses the
	// agent's creates even at 1777.
	uid, _ := container.RunUID()
	if err := os.Chown(tmp.Host, uid, uid); err != nil {
		return nil, err
	}
	userns, err := openGVisorIDMap(ctx, g.scratchUID)
	if err != nil {
		return nil, err
	}
	defer userns.Close() //nolint:errcheck // namespace handle holds no data
	items := append(slices.Clone(t.Mounts), tmp)
	slices.SortFunc(items, func(a, b core.Mount) int { return strings.Compare(a.Container, b.Container) })
	var mounts []mount.Mount
	for i, item := range items {
		if item.Container == ipcMount {
			continue
		}
		name := strconv.Itoa(i)
		if err := g.stageSlot(root, name, item, userns); err != nil {
			return nil, fmt.Errorf("stage %s: %w", item.Container, err)
		}
		mounts = append(mounts, mount.Mount{
			Type: mount.TypeBind, Source: filepath.Join(g.hostSlots, t.Handle, name),
			Target: item.Container, ReadOnly: item.RO,
			BindOptions: &mount.BindOptions{Propagation: mount.PropagationRPrivate, NonRecursive: true},
		})
	}
	return mounts, nil
}

func (g *gvisorRuntime) stageSlot(root, name string, item core.Mount, userns *os.File) error {
	src, err := safefs.Pin("/", item.Host)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	info, err := src.Stat()
	if err != nil {
		return err
	}
	path := filepath.Join(root, name)
	switch {
	case info.IsDir():
		err = os.Mkdir(path, 0o700)
	case info.Mode().IsRegular():
		var file *os.File
		file, err = os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			err = file.Close()
		}
	default:
		return fmt.Errorf("mount source %s is not a regular file or directory", item.Host)
	}
	if err != nil {
		return err
	}
	dst, err := safefs.Pin(root, path)
	if err != nil {
		return err
	}
	defer func() { _ = dst.Close() }()
	if !item.RO {
		return bindIDMappedSlot(src, dst, userns)
	}
	if err := bindPinnedMount(src, dst, 0); err != nil {
		return err
	}
	bound, err := safefs.Pin(root, path)
	if err != nil {
		return err
	}
	defer func() { _ = bound.Close() }()
	return unix.Mount("", fdPath(bound), "", unix.MS_BIND|unix.MS_REMOUNT|unix.MS_RDONLY|unix.MS_NODEV|unix.MS_NOSUID, "")
}

func (g *gvisorRuntime) stageDir(handle string) string {
	return filepath.Join(g.slots, handle)
}

func (g *gvisorRuntime) removeSlots(handle string) error {
	root := g.stageDir(handle)
	if err := unmountStagedMounts(root); err != nil {
		return err
	}
	items, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var kept []string
	for _, entry := range items {
		path := filepath.Join(root, entry.Name())
		if entry.Name() == tmpDirName && entry.IsDir() {
			if err := os.RemoveAll(path); err != nil {
				return err
			}
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if _, err := strconv.Atoi(entry.Name()); err != nil || (!info.IsDir() && (!info.Mode().IsRegular() || info.Size() != 0)) {
			kept = append(kept, path)
			continue
		}
		if err := os.Remove(path); errors.Is(err, unix.ENOTEMPTY) || errors.Is(err, unix.EEXIST) {
			kept = append(kept, path)
		} else if err != nil {
			return err
		}
	}
	if len(kept) != 0 {
		slog.Warn("gVisor reap: inert staging files retained", "paths", kept)
		return nil
	}
	return os.Remove(root)
}

const (
	tmpDirName = "tmp"
	guestTmp   = "/tmp"
)

// prepareTmp makes the turn's /tmp, empty and root-owned 1777 as in any distro.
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

func bindPinnedMount(src, dst *os.File, flags uintptr) error {
	return unix.Mount(fdPath(src), fdPath(dst), "", unix.MS_BIND|flags, "")
}

func fdPath(f *os.File) string { return "/proc/self/fd/" + strconv.Itoa(int(f.Fd())) }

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
			err := unix.Unmount(m, 0)
			if errors.Is(err, unix.EINVAL) {
				continue
			}
			if err != nil {
				// Lazy is the fallback, not the first try: a MNT_DETACH nobody
				// re-checks leaves the bind alive under a dir the removal
				// would then delete THROUGH.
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

// mountedUnder returns every mount point at or under dir, deepest first, from a
// mountinfo stream.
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
