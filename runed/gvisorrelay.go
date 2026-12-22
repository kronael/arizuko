package runed

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/hashicorp/yamux"
	"github.com/kronael/arizuko/container"
	"github.com/kronael/arizuko/egress"
	"github.com/kronael/arizuko/obs"
	"github.com/kronael/arizuko/runed/internal/turnwire"
	"golang.org/x/sys/unix"
)

const gvisorRelayFlag = "--turn-relay"

type relayConfig struct {
	Mounts   []turnwire.Mount
	Allow    []string
	AllowAll bool
}

type gvisorRelay struct {
	data    net.Conn
	control net.Conn
	done    chan struct{}
}

func (r *gvisorRelay) close() {
	_ = r.control.Close()
	_ = r.data.Close()
}

func relayPair() (net.Conn, *os.File, error) {
	fd, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	host := os.NewFile(uintptr(fd[0]), "turn-host")
	child := os.NewFile(uintptr(fd[1]), "turn-relay")
	conn, err := net.FileConn(host)
	_ = host.Close()
	if err != nil {
		_ = child.Close()
		return nil, nil, err
	}
	return conn, child, nil
}

func startGVisorRelay(ctx context.Context, socket *os.File, cfg relayConfig) (*gvisorRelay, error) {
	data, childData, err := relayPair()
	if err != nil {
		return nil, err
	}
	defer func() { _ = childData.Close() }()
	control, childControl, err := relayPair()
	if err != nil {
		_ = data.Close()
		return nil, err
	}
	defer func() { _ = childControl.Close() }()
	relay := &gvisorRelay{data: data, control: control, done: make(chan struct{})}
	self, err := os.Executable()
	if err != nil {
		relay.close()
		return nil, err
	}
	cmd := exec.Command(self, gvisorRelayFlag)
	cmd.ExtraFiles = []*os.File{childData, childControl, socket}
	cmd.Env = []string{"LOG_LEVEL=" + os.Getenv("LOG_LEVEL")}
	cmd.Stderr = os.Stderr
	uid, _ := container.RunUID()
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(uid), Groups: []uint32{}},
	}
	if err := cmd.Start(); err != nil {
		relay.close()
		return nil, err
	}
	go func() {
		_ = cmd.Wait()
		close(relay.done)
	}()
	if deadline, ok := ctx.Deadline(); ok {
		_ = control.SetWriteDeadline(deadline)
	}
	if err := turnwire.Write(control, cfg); err != nil {
		relay.close()
		return nil, err
	}
	_ = control.SetWriteDeadline(time.Time{})
	return relay, nil
}

// GVisorRelayMain handles gVisor re-execs before daemon setup.
func GVisorRelayMain() (int, bool) {
	if len(os.Args) == 2 && os.Args[1] == gvisorIDMapFlag {
		if err := sendGVisorIDMap(); err != nil {
			fmt.Fprintln(os.Stderr, "turn idmap:", err)
			return 1, true
		}
		return 0, true
	}
	if len(os.Args) != 2 || os.Args[1] != gvisorRelayFlag {
		return 0, false
	}
	defer obs.Setup("runed", os.Getenv("ARIZUKO_INSTANCE"))()
	if os.Geteuid() == 0 {
		slog.Error("turn relay refuses root")
		return 1, true
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		slog.Error("turn relay", "err", err)
		return 1, true
	}
	data, err := inheritedRelayConn(3, "turn-data")
	if err != nil {
		slog.Error("turn relay", "err", err)
		return 1, true
	}
	defer func() { _ = data.Close() }()
	control, err := inheritedRelayConn(4, "turn-control")
	if err != nil {
		slog.Error("turn relay", "err", err)
		return 1, true
	}
	defer func() { _ = control.Close() }()

	socket := os.NewFile(5, "turn-mcp")
	defer func() { _ = socket.Close() }()
	if err := relayTurn(data, control, socket); err != nil {
		slog.Error("turn relay", "err", err)
		return 1, true
	}
	return 0, true
}

func inheritedRelayConn(fd uintptr, name string) (net.Conn, error) {
	file := os.NewFile(fd, name)
	defer func() { _ = file.Close() }()
	return net.FileConn(file)
}

func relayTurn(data, control io.ReadWriteCloser, socket *os.File) error {
	var cfg relayConfig
	if err := turnwire.Read(control, &cfg); err != nil {
		return err
	}
	proxy, err := egress.New(cfg.Allow, nil, "")
	if err != nil {
		return err
	}
	proxy.SetAllowAll(cfg.AllowAll)
	proxy.SetDenyPrivate(cfg.AllowAll)
	proxy.SetReady(true)
	peer, err := net.DialTimeout("unix", fdPath(socket), 3*time.Second)
	if err != nil {
		return fmt.Errorf("routd socket: %w", err)
	}
	_ = peer.Close()
	session, err := yamux.Client(data, turnwire.Config())
	if err != nil {
		return err
	}
	defer func() { _ = session.Close() }()
	fromGuest, err := turnwire.Open(session, turnwire.Control)
	if err != nil {
		return err
	}
	defer func() { _ = fromGuest.Close() }()

	ctrl := make(chan turnwire.Frame, 1)
	go func() {
		defer close(ctrl)
		var start turnwire.Frame
		if turnwire.Read(control, &start) != nil || start.Kind != "start" {
			_ = session.Close()
			return
		}
		ctrl <- start
		_, _ = io.Copy(io.Discard, control)
		_ = session.Close()
	}()
	if err := turnwire.Write(fromGuest, turnwire.Frame{Kind: "mounts", Mounts: cfg.Mounts}); err != nil {
		return err
	}

	var ready turnwire.Frame
	if err := turnwire.Read(fromGuest, &ready); err != nil {
		return err
	}
	if err := turnwire.Write(control, ready); err != nil || ready.Kind != "ready" {
		return err
	}
	listener := &relayListener{incoming: make(chan net.Conn), closed: make(chan struct{}), addr: fromGuest.LocalAddr()}
	defer func() { _ = listener.Close() }()
	server := proxy.Server("")
	defer func() { _ = server.Close() }()
	go func() { _ = server.Serve(listener) }()
	go serveRelayStreams(session, listener, fdPath(socket))
	var start turnwire.Frame
	select {
	case frame, ok := <-ctrl:
		if !ok {
			return errors.New("relay permission revoked")
		}
		start = frame
	case <-session.CloseChan():
		return errors.New("launcher disconnected before permission")
	}
	if err := turnwire.Write(fromGuest, start); err != nil {
		return err
	}
	var exit turnwire.Frame
	if err := turnwire.Read(fromGuest, &exit); err != nil {
		return err
	}
	return turnwire.Write(control, exit)
}

type relayListener struct {
	incoming chan net.Conn
	closed   chan struct{}
	addr     net.Addr
	once     sync.Once
}

func (l *relayListener) Accept() (net.Conn, error) {
	select {
	case <-l.closed:
		return nil, net.ErrClosed
	case conn := <-l.incoming:
		return conn, nil
	}
}
func (l *relayListener) Addr() net.Addr { return l.addr }
func (l *relayListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

type relayConn struct {
	net.Conn
	once    sync.Once
	release func()
}

func (c *relayConn) Close() error {
	c.once.Do(c.release)
	return c.Conn.Close()
}

func serveRelayStreams(session *yamux.Session, listener *relayListener, socket string) {
	slots := make(chan struct{}, turnwire.MaxStreams)
	for {
		stream, err := session.AcceptStream()
		if err != nil {
			return
		}
		select {
		case slots <- struct{}{}:
		default:
			_ = stream.Close()
			continue
		}
		go func() {
			handedOff := false
			defer func() {
				if !handedOff {
					<-slots
				}
			}()
			_ = stream.SetReadDeadline(time.Now().Add(5 * time.Second))
			kind, err := turnwire.Kind(stream)
			_ = stream.SetReadDeadline(time.Time{})
			if err != nil {
				_ = stream.Close()
				return
			}
			switch kind {
			case turnwire.MCP:
				peer, err := net.DialTimeout("unix", socket, 3*time.Second)
				if err != nil {
					_ = stream.Close()
					return
				}
				turnwire.Bridge(stream, peer)
			case turnwire.Proxy:
				select {
				case listener.incoming <- &relayConn{Conn: stream, release: func() { <-slots }}:
					handedOff = true
				case <-listener.closed:
					_ = stream.Close()
				case <-session.CloseChan():
					_ = stream.Close()
				}
			default:
				_ = stream.Close()
			}
		}()
	}
}

var _ net.Listener = (*relayListener)(nil)
