package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"github.com/kronael/arizuko/runed/internal/turnwire"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestWaitAgentReapsAnOrphanBeforeAgentExits(t *testing.T) {
	const reexec = "TURN_INIT_REAPER_TEST"
	if os.Getenv(reexec) == "" {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWaitAgentReapsAnOrphanBeforeAgentExits$")
		cmd.Env = append(os.Environ(), reexec+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("reaper subprocess: %v\n%s", err, out)
		}
		return
	}
	if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	gate := filepath.Join(t.TempDir(), "gate")
	if err := unix.Mkfifo(gate, 0o600); err != nil {
		t.Fatal(err)
	}
	agent := exec.Command("/bin/sh", "-c", `sh -c '(read line < "$1") & echo "$!"' sh "$1"; read line; exit 78`, "sh", gate)
	agent.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	in, err := agent.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = in.Close() }()
	out, err := agent.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = out.Close() }()
	if err := agent.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = agent.Process.Release() }()
	defer func() { _ = syscall.Kill(-agent.Process.Pid, syscall.SIGKILL) }()
	done := make(chan agentExit, 1)
	go func() { done <- waitAgent(agent.Process.Pid) }()
	scanner := bufio.NewScanner(out)
	if !scanner.Scan() {
		t.Fatalf("child did not start: %v", scanner.Err())
	}
	orphan, err := strconv.Atoi(scanner.Text())
	if err != nil || orphan <= 1 {
		t.Fatalf("invalid orphan PID %q", scanner.Text())
	}
	writer, err := os.OpenFile(gate, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_ = writer.Close()
	deadline := time.After(time.Second)
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for !os.IsNotExist(procStat(orphan)) {
		select {
		case <-deadline:
			t.Fatal("adopted child was not reaped while the agent was alive")
		case <-ticker.C:
		}
	}
	_ = in.Close()
	if result := <-done; result.code != 78 || result.err != nil {
		t.Fatalf("agent status = %+v, want exit 78", result)
	}
}

func procStat(pid int) error {
	_, err := os.Stat(filepath.Join("/proc", strconv.Itoa(pid)))
	return err
}

func TestRenderedWritableMountMustBeWritable(t *testing.T) {
	m := turnwire.Mount{Path: "/home/node/.codex/auth.json"}
	if err := checkMountFlags(m, "ro,nodev,nosuid"); err == nil {
		t.Fatal("accepted a read-only mount for writable auth.json")
	}
	if err := checkMountFlags(m, "rw,nodev,nosuid"); err != nil {
		t.Fatal(err)
	}
}

func TestReadOnlyMountNeedsOnlyRo(t *testing.T) {
	m := turnwire.Mount{Path: "/run/arizuko-probe/readonly", ReadOnly: true}
	// the mountinfo options runsc reports for a read-only Docker bind
	if err := checkMountFlags(m, "ro"); err != nil {
		t.Fatal(err)
	}
	if err := checkMountFlags(m, "rw"); err == nil {
		t.Fatal("accepted a writable mount for a read-only path")
	}
}

func TestLoopbackRejectsAnUplinkRoute(t *testing.T) {
	route := syscall.NetlinkMessage{
		Header: syscall.NlMsghdr{Type: syscall.RTM_NEWROUTE},
		Data:   make([]byte, syscall.SizeofRtMsg+8),
	}
	route.Data[0] = syscall.AF_INET6
	route.Data[1] = 128
	route.Data[7] = syscall.RTN_UNICAST
	attr := route.Data[syscall.SizeofRtMsg:]
	binary.NativeEndian.PutUint16(attr, 8)
	binary.NativeEndian.PutUint16(attr[2:], syscall.RTA_OIF)
	binary.NativeEndian.PutUint32(attr[4:], 1)
	if err := checkLoopbackRoutes([]syscall.NetlinkMessage{route}, 1); err != nil {
		t.Fatal(err)
	}
	binary.NativeEndian.PutUint32(attr[4:], 2)
	if err := checkLoopbackRoutes([]syscall.NetlinkMessage{route}, 1); err == nil {
		t.Fatal("accepted IPv6 route over an uplink")
	}
}
