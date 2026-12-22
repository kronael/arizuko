// Package safefs opens files that a tenant can rearrange (a group's home, its
// share, its web slots) from a process that is root. Every path is resolved
// beneath a trusted root with openat2 RESOLVE_BENEATH|RESOLVE_NO_SYMLINKS: a
// symlink anywhere on the walk, below the root, fails the open instead of
// pointing it at another tenant's tree or the instance's own files.
//
// The root is the one path the caller trusts (the groups dir, the web dir).
// The path is the full path under it, so a symlink planted in an ancestor
// group's home is refused like one planted in the leaf.
package safefs

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

var (
	// ErrNotRegular is a FIFO, device, socket or directory where a file was asked.
	ErrNotRegular = errors.New("not a regular file")
	// ErrTooLarge is a file over the read cap.
	ErrTooLarge = errors.New("file over the size cap")
)

// Under reports path relative to root, and false when path is not inside it.
func Under(root, path string) (string, bool) {
	if root == "" {
		return "", false
	}
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(path))
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return "", false
	}
	return rel, true
}

// open resolves path beneath root and opens it with flags.
func open(root, path string, flags int, mode os.FileMode) (*os.File, error) {
	rel, ok := Under(root, path)
	if !ok {
		return nil, &os.PathError{Op: "safefs", Path: path, Err: fmt.Errorf("outside %s", root)}
	}
	rootFd, err := unix.Open(root, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: root, Err: err}
	}
	defer unix.Close(rootFd) //nolint:errcheck // O_PATH fd holds no data
	return openAt(rootFd, rel, path, flags, mode)
}

func openAt(dirFd int, rel, path string, flags int, mode os.FileMode) (*os.File, error) {
	how := unix.OpenHow{
		Flags:   uint64(flags | unix.O_CLOEXEC),
		Mode:    uint64(mode.Perm()),
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS,
	}
	for {
		fd, err := unix.Openat2(dirFd, rel, &how)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return nil, &os.PathError{Op: "openat2", Path: path, Err: err}
		}
		return os.NewFile(uintptr(fd), path), nil
	}
}

// Pin opens path as an O_PATH handle, a file or a directory, with no symlink
// on the walk. A bind mount from /proc/self/fd/<fd> then binds exactly what was
// checked.
func Pin(root, path string) (*os.File, error) {
	return open(root, path, unix.O_PATH, 0)
}

// OpenFile opens path for flag (os.O_* values), never following a symlink at
// any component; the final component is refused if it is one.
func OpenFile(root, path string, flag int, mode os.FileMode) (*os.File, error) {
	return open(root, path, flag, mode)
}

// ReadFile reads a regular file of at most max bytes. A missing file satisfies
// os.IsNotExist. O_NONBLOCK keeps a FIFO from blocking the open; the fstat
// then refuses it.
func ReadFile(root, path string, max int64) ([]byte, error) {
	f, err := open(root, path, unix.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close() //nolint:errcheck // read-only
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, &os.PathError{Op: "read", Path: path, Err: ErrNotRegular}
	}
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, &os.PathError{Op: "read", Path: path, Err: ErrTooLarge}
	}
	return data, nil
}

// WriteFile writes data to path through a sibling temp file and renameat, so a
// symlink at path is replaced, never written through.
func WriteFile(root, path string, data []byte, perm os.FileMode) error {
	dir, err := open(root, filepath.Dir(path), unix.O_PATH|unix.O_DIRECTORY, 0)
	if err != nil {
		return err
	}
	defer dir.Close() //nolint:errcheck // O_PATH fd holds no data
	fd := int(dir.Fd())
	name := filepath.Base(path)
	tmp := "." + name + ".tmp-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	tf, err := openAt(fd, tmp, filepath.Join(filepath.Dir(path), tmp),
		unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL, perm)
	if err != nil {
		return err
	}
	_, werr := tf.Write(data)
	if cerr := tf.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = unix.Renameat(fd, tmp, fd, name)
	}
	if werr != nil {
		_ = unix.Unlinkat(fd, tmp, 0)
		return &os.PathError{Op: "write", Path: path, Err: werr}
	}
	return nil
}

// MkdirAll creates path and its missing parents beneath root, each by mkdirat
// and a no-follow descent. owner >= 0 chowns each directory it creates.
func MkdirAll(root, path string, perm os.FileMode, owner int) error {
	dir, err := MkdirAllPin(root, path, perm, owner)
	if err != nil {
		return err
	}
	return dir.Close()
}

// MkdirAllPin is MkdirAll that returns path as an O_PATH handle, held from the
// mkdirat that made it: the caller's later operations on it by /proc/self/fd/<fd>
// or by *at calls cannot be redirected by a rename or a link in a parent.
func MkdirAllPin(root, path string, perm os.FileMode, owner int) (*os.File, error) {
	rel, ok := Under(root, path)
	if !ok {
		return nil, &os.PathError{Op: "safefs", Path: path, Err: fmt.Errorf("outside %s", root)}
	}
	cur, err := os.OpenFile(root, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	if rel == "." {
		return cur, nil
	}
	for _, part := range strings.Split(rel, "/") {
		if part == ".." {
			_ = cur.Close()
			return nil, &os.PathError{Op: "safefs", Path: path, Err: errors.New("dotdot")}
		}
		fd := int(cur.Fd())
		err := unix.Mkdirat(fd, part, uint32(perm.Perm()))
		made := err == nil
		if err == unix.EEXIST {
			err = nil
		}
		if made && owner >= 0 {
			err = unix.Fchownat(fd, part, owner, owner, unix.AT_SYMLINK_NOFOLLOW)
		}
		var next *os.File
		if err == nil {
			next, err = openAt(fd, part, path, unix.O_PATH|unix.O_DIRECTORY, 0)
		}
		_ = cur.Close()
		if err != nil {
			return nil, &os.PathError{Op: "mkdir", Path: path, Err: unwrap(err)}
		}
		cur = next
	}
	return cur, nil
}

func unwrap(err error) error {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}
