package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/hashicorp/yamux"
	"github.com/kronael/arizuko/runed/internal/turnwire"
	"github.com/kronael/arizuko/safefs"
	"golang.org/x/sys/unix"
)

var agentName = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$`)

type attach struct {
	in, out *os.File
}

func (a attach) Read(p []byte) (int, error)  { return a.in.Read(p) }
func (a attach) Write(p []byte) (int, error) { return a.out.Write(p) }
func (a attach) Close() error                { return errors.Join(a.in.Close(), a.out.Close()) }

func openAttachFile(file *os.File) (*os.File, error) {
	fd, err := unix.FcntlInt(file.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	if err := unix.SetNonblock(fd, true); err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	return os.NewFile(uintptr(fd), file.Name()), nil
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer cancel()
	code, err := launch(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "turn-init:", err)
	}
	os.Exit(code)
}

func launch(ctx context.Context) (int, error) {
	if os.Getpid() != 1 {
		return 1, errors.New("turn-init must be PID 1")
	}
	if _, err := os.Stat("/proc/gvisor/kernel_is_gvisor"); err != nil {
		return 1, fmt.Errorf("gVisor kernel marker: %w", err)
	}
	if err := checkLoopback(); err != nil {
		return 1, err
	}
	if err := unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0); err != nil {
		return 1, err
	}
	in, err := openAttachFile(os.Stdin)
	if err != nil {
		return 1, err
	}
	defer func() { _ = in.Close() }()
	out, err := openAttachFile(os.Stdout)
	if err != nil {
		return 1, err
	}
	defer func() { _ = out.Close() }()
	session, err := yamux.Server(attach{in, out}, turnwire.Config())
	if err != nil {
		return 1, err
	}
	defer func() { _ = session.Close() }()
	stop := context.AfterFunc(ctx, func() {
		_ = in.Close()
	})
	defer stop()
	control, err := session.AcceptStreamWithContext(ctx)
	if err != nil {
		return 1, err
	}
	defer func() { _ = control.Close() }()
	kind, err := turnwire.Kind(control)
	if err != nil || kind != turnwire.Control {
		return 1, errors.New("expected launcher control stream")
	}
	var mounted turnwire.Frame
	if err := turnwire.Read(control, &mounted); err != nil || mounted.Kind != "mounts" {
		return 1, errors.New("launcher did not get mount expectations")
	}
	if err := checkMounts(mounted.Mounts); err != nil {
		_ = turnwire.Write(control, turnwire.Frame{Kind: "error", Error: err.Error()})
		return 1, err
	}

	socket, err := net.Listen("unix", turnwire.Socket)
	if err != nil {
		_ = turnwire.Write(control, turnwire.Frame{Kind: "error", Error: err.Error()})
		return 1, err
	}
	defer func() { _ = socket.Close() }()
	proxy, err := net.Listen("tcp4", turnwire.ProxyAddress)
	if err != nil {
		_ = turnwire.Write(control, turnwire.Frame{Kind: "error", Error: err.Error()})
		return 1, err
	}
	defer func() { _ = proxy.Close() }()

	// Keep Docker stdin open through TERM so the launcher can report the agent's exit.
	stop()
	proxyStreams := make(chan struct{}, turnwire.MaxStreams)
	go forward(session, socket, turnwire.MCP, proxyStreams)
	go forward(session, proxy, turnwire.Proxy, proxyStreams)
	if err := turnwire.Write(control, turnwire.Frame{Kind: "ready"}); err != nil {
		return 1, err
	}
	started := make(chan error, 1)
	var start turnwire.Frame
	go func() { started <- turnwire.Read(control, &start) }()
	select {
	case err := <-started:
		if err != nil || start.Kind != "start" {
			return 1, errors.New("launcher did not get start permission")
		}
	case <-ctx.Done():
		return 1, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return 1, err
	}
	code, err := runAgent(ctx, session.CloseChan(), start.Stdin)
	if sendErr := turnwire.Write(control, turnwire.Frame{Kind: "exit", Code: &code}); sendErr != nil {
		return 1, sendErr
	}
	return code, err
}

func forward(session *yamux.Session, listener net.Listener, kind byte, slots chan struct{}) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		select {
		case slots <- struct{}{}:
		default:
			_ = conn.Close()
			continue
		}
		go func() {
			defer func() { <-slots }()
			defer func() { _ = conn.Close() }()
			stream, err := turnwire.Open(session, kind)
			if err == nil {
				turnwire.Bridge(conn, stream)
			}
		}()
	}
}

func runAgent(ctx context.Context, disconnected <-chan struct{}, input []byte) (int, error) {
	name, configured := os.LookupEnv("ARIZUKO_AGENT")
	if !configured {
		name = "ant"
	}
	if !agentName.MatchString(name) {
		return 78, fmt.Errorf("invalid agent handler %q", name)
	}
	in, feed, err := os.Pipe()
	if err != nil {
		return 1, err
	}
	defer func() { _ = feed.Close() }()
	cmd := exec.Command(filepath.Join("/usr/local/bin", name))
	cmd.Dir = "/"
	cmd.Stdin = in
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	err = cmd.Start()
	_ = in.Close()
	if err != nil {
		return 78, err
	}
	defer func() { _ = cmd.Process.Release() }()
	fed := make(chan struct{})
	go func() {
		defer close(fed)
		_, _ = io.Copy(feed, bytes.NewReader(input))
		_ = feed.Close()
	}()
	defer func() {
		_ = feed.Close()
		<-fed
	}()
	pid := cmd.Process.Pid
	done := make(chan agentExit, 1)
	go func() { done <- waitAgent(pid) }()
	var result agentExit
	select {
	case result = <-done:
	case <-ctx.Done():
		_ = syscall.Kill(-pid, syscall.SIGTERM)
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		select {
		case result = <-done:
		case <-timer.C:
			_ = syscall.Kill(-pid, syscall.SIGKILL)
			result = <-done
		case <-disconnected:
			_ = syscall.Kill(-pid, syscall.SIGKILL)
			result = <-done
		}
	case <-disconnected:
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		result = <-done
	}
	return result.code, result.err
}

type agentExit struct {
	code int
	err  error
}

// PID 1 owns all child waits, including those for orphans adopted mid-turn.
func waitAgent(agent int) agentExit {
	for {
		var status syscall.WaitStatus
		pid, err := syscall.Wait4(-1, &status, 0, nil)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return agentExit{1, err}
		}
		if pid != agent {
			continue
		}
		_ = syscall.Kill(-agent, syscall.SIGKILL)
		for {
			pid, err := syscall.Wait4(-1, nil, syscall.WNOHANG, nil)
			if err != syscall.EINTR && pid <= 0 {
				break
			}
		}
		if status.Signaled() {
			return agentExit{code: 128 + int(status.Signal())}
		}
		return agentExit{code: status.ExitStatus()}
	}
}

func checkMounts(mounts []turnwire.Mount) error {
	table, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return err
	}
	for _, m := range mounts {
		file, err := safefs.Pin("/", m.Path)
		if err != nil {
			return err
		}
		info, err := os.ReadFile(fmt.Sprintf("/proc/self/fdinfo/%d", file.Fd()))
		_ = file.Close()
		if err != nil {
			return err
		}
		var id string
		for line := range strings.SplitSeq(string(info), "\n") {
			if found, ok := strings.CutPrefix(line, "mnt_id:"); ok {
				id = strings.TrimSpace(found)
				break
			}
		}
		path := strings.NewReplacer("\\", "\\134", " ", "\\040", "\t", "\\011", "\n", "\\012").Replace(m.Path)
		found := false
		for line := range strings.SplitSeq(string(table), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 6 || fields[0] != id || fields[4] != path {
				continue
			}
			if err := checkMountFlags(m, fields[5]); err != nil {
				return err
			}
			found = true
			break
		}
		if !found {
			return fmt.Errorf("no installed mount at %s", m.Path)
		}
	}
	return nil
}

// checkMountFlags reads the sandbox's mountinfo options. The Sentry reports a
// Docker bind as plain ro or rw: Docker has no nodev or nosuid for binds, and
// the Sentry honors neither a setuid bit nor a host device node (allow-suid is
// off; only emulated devices open). The host slot carries ro,nodev,nosuid.
func checkMountFlags(m turnwire.Mount, options string) error {
	flags := "," + options + ","
	if m.ReadOnly && !strings.Contains(flags, ",ro,") {
		return fmt.Errorf("mount %s is not read-only", m.Path)
	}
	if !m.ReadOnly && !strings.Contains(flags, ",rw,") {
		return fmt.Errorf("mount %s is not writable", m.Path)
	}
	return nil
}
