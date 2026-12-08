package main

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

const (
	sysOpenat2        = 437
	oPath             = 0x200000
	resolveNoSymlinks = 0x04
	resolveBeneath    = 0x08
)

type openHow struct {
	flags   uint64
	mode    uint64
	resolve uint64
}

func mountFDPath(file *os.File) string {
	return "/proc/self/fd/" + strconv.FormatUint(uint64(file.Fd()), 10)
}

func pinMountAt(dir *os.File, name string, flags int) (*os.File, error) {
	if name == "" || name == "." || name == ".." || strings.Contains(name, "/") {
		return nil, syscall.EINVAL
	}
	path, err := syscall.BytePtrFromString(name)
	if err != nil {
		return nil, err
	}
	how := openHow{flags: uint64(oPath | syscall.O_CLOEXEC | flags), resolve: resolveBeneath | resolveNoSymlinks}
	fd, _, errno := syscall.Syscall6(sysOpenat2, dir.Fd(), uintptr(unsafe.Pointer(path)),
		uintptr(unsafe.Pointer(&how)), unsafe.Sizeof(how), 0, 0)
	if errno != 0 {
		return nil, errno
	}
	return os.NewFile(fd, name), nil
}

func pinMountParent(root, rel string) (*os.File, error) {
	dir, err := os.OpenFile(root, oPath|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil || rel == "." {
		return dir, err
	}
	for _, name := range strings.Split(rel, "/") {
		next, err := pinMountAt(dir, name, syscall.O_DIRECTORY)
		if errors.Is(err, syscall.ENOENT) {
			err = mkdirMountAt(dir, name)
			if err == nil {
				next, err = pinMountAt(dir, name, syscall.O_DIRECTORY)
			}
		}
		_ = dir.Close()
		if err != nil {
			return nil, err
		}
		dir = next
	}
	return dir, nil
}

func mkdirMountAt(dir *os.File, name string) error {
	err := createOnShare("mount point "+name, func() error {
		return syscall.Mkdirat(int(dir.Fd()), name, 0o755)
	})
	if errors.Is(err, syscall.EEXIST) {
		return nil
	}
	return err
}

func pinMountTarget(parent *os.File, name string, op mountOp) (*os.File, error) {
	dst, err := pinMountAt(parent, name, 0)
	if !errors.Is(err, syscall.ENOENT) || op.Flags&syscall.MS_REMOUNT != 0 {
		return dst, err
	}
	fi, sourceErr := os.Stat(op.Source)
	if op.FS == "" && sourceErr == nil && !fi.IsDir() {
		err = createOnShare("mount point "+name, func() error {
			fd, err := syscall.Openat(int(parent.Fd()), name, syscall.O_CREAT|syscall.O_EXCL|syscall.O_CLOEXEC|syscall.O_WRONLY, 0o644)
			if err != nil {
				return err
			}
			return syscall.Close(fd)
		})
		if errors.Is(err, syscall.EEXIST) {
			err = nil
		}
	} else {
		err = mkdirMountAt(parent, name)
	}
	if err != nil {
		return nil, err
	}
	return pinMountAt(parent, name, 0)
}
