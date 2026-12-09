package runed

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/docker/docker/api/types/mount"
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
	userns, err := openGVisorIDMap(ctx, g.scratchUID)
	if err != nil {
		return nil, err
	}
	defer userns.Close() //nolint:errcheck // namespace handle holds no data
	items := append(slices.Clone(t.Mounts), tmp)
	slices.SortFunc(items, func(a, b core.Mount) int { return strings.Compare(a.Container, b.Container) })
	var mounts []mount.Mount
	var prior string
	for i, item := range items {
		if item.Container == ipcMount {
			continue
		}
		if item.Container == prior || !filepath.IsAbs(item.Container) || filepath.Clean(item.Container) != item.Container ||
			item.Container == "/" || strings.HasPrefix(item.Container, ipcMount+"/") {
			return nil, fmt.Errorf("invalid or duplicate turn mount target %q", item.Container)
		}
		prior = item.Container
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
