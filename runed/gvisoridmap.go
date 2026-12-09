package runed

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

const (
	// gvisorScratchUID is the host UID and GID a writable gVisor slot gives a
	// file that a turn creates as root. The host reserves it as the account
	// gvisor-scratch, so no real user or service owns files under it.
	gvisorScratchUID = 59999
	gvisorIDMapFlag  = "--turn-idmap"
)

func gvisorIDMappings(scratchUID int) []syscall.SysProcIDMap {
	// The mount maps the on-disk ID (ContainerID) to the ID visible to the Gofer.
	return []syscall.SysProcIDMap{{ContainerID: scratchUID, HostID: 0, Size: 1}, {ContainerID: 1000, HostID: 1000, Size: 1}}
}

func openGVisorIDMap(ctx context.Context, scratchUID int) (*os.File, error) {
	if scratchUID <= 0 || scratchUID == 1000 {
		return nil, fmt.Errorf("writable gVisor slot: scratch UID %d is 0 or 1000", scratchUID)
	}
	parent, child, err := relayPair()
	if err != nil {
		return nil, err
	}
	defer parent.Close() //nolint:errcheck // private descriptor exchange
	defer child.Close()  //nolint:errcheck // parent copy of the helper endpoint
	mapping := gvisorIDMappings(scratchUID)
	cmd := exec.CommandContext(ctx, "/proc/self/exe", gvisorIDMapFlag)
	cmd.ExtraFiles = []*os.File{child}
	cmd.Env = []string{}
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags: unix.CLONE_NEWUSER, UidMappings: mapping, GidMappings: mapping,
	}
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("create writable-slot user namespace: %w", err)
	}
	if err := child.Close(); err != nil {
		return nil, err
	}
	var data [1]byte
	rights := make([]byte, unix.CmsgSpace(4))
	peer, ok := parent.(*net.UnixConn)
	if !ok {
		return nil, fmt.Errorf("writable-slot namespace helper needs a Unix socket")
	}
	n, size, flags, _, err := peer.ReadMsgUnix(data[:], rights)
	if err != nil {
		return nil, fmt.Errorf("receive writable-slot namespace: %w", err)
	}
	msgs, err := unix.ParseSocketControlMessage(rights[:size])
	if err != nil || len(msgs) != 1 {
		return nil, fmt.Errorf("invalid writable-slot namespace reply")
	}
	fds, err := unix.ParseUnixRights(&msgs[0])
	if err != nil || n != 1 || flags&unix.MSG_CTRUNC != 0 || len(fds) != 1 {
		for _, fd := range fds {
			_ = unix.Close(fd)
		}
		return nil, fmt.Errorf("invalid writable-slot namespace descriptor")
	}
	return os.NewFile(uintptr(fds[0]), "turn-idmap"), nil
}

func sendGVisorIDMap() error {
	fd, err := unix.Open("/proc/self/ns/user", unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd) //nolint:errcheck // namespace handle holds no data
	return unix.Sendmsg(3, []byte{1}, unix.UnixRights(fd), nil, 0)
}

func bindIDMappedSlot(src, dst, userns *os.File) error {
	if userns == nil {
		return fmt.Errorf("writable gVisor slot has no ID map")
	}
	mount, err := unix.OpenTree(int(src.Fd()), "", unix.OPEN_TREE_CLONE|unix.OPEN_TREE_CLOEXEC|unix.AT_EMPTY_PATH)
	if err != nil {
		return fmt.Errorf("clone pinned source: %w", err)
	}
	defer unix.Close(mount) //nolint:errcheck // detached mount handle
	attr := unix.MountAttr{
		Attr_set:  unix.MOUNT_ATTR_IDMAP | unix.MOUNT_ATTR_NODEV | unix.MOUNT_ATTR_NOSUID,
		Userns_fd: uint64(userns.Fd()),
	}
	if err := unix.MountSetattr(mount, "", unix.AT_EMPTY_PATH, &attr); err != nil {
		return fmt.Errorf("apply writable-slot ID map: %w", err)
	}
	if err := unix.MoveMount(mount, "", int(dst.Fd()), "", unix.MOVE_MOUNT_F_EMPTY_PATH|unix.MOVE_MOUNT_T_EMPTY_PATH); err != nil {
		return fmt.Errorf("publish ID-mapped slot: %w", err)
	}
	return nil
}
