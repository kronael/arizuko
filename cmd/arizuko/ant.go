package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"
	"golang.org/x/term"

	"github.com/kronael/arizuko/container"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/ipc"
	apiv1 "github.com/kronael/arizuko/routd/api/v1"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/safefs"
	"github.com/kronael/arizuko/store/schema"
)

const maxFrame = 16 << 20

func cmdAnt(args []string) {
	fs := flag.NewFlagSet("ant", flag.ContinueOnError)
	var topic, harness string
	fs.StringVar(&topic, "topic", "", "topic")
	fs.StringVar(&topic, "T", "", "topic")
	fs.StringVar(&harness, "harness", "", "claude, codex or pi; opens a fresh session")
	if err := flexParse(fs, args); err != nil || fs.NArg() != 2 {
		usage(err, "arizuko ant [-i instance] <folder> [--topic|-T <topic>] [--harness <claude|codex|pi>]")
	}
	instance, folder := fs.Arg(0), fs.Arg(1)
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		die("Failed: stdin is not a terminal")
	}

	dataDir := mustInstanceDir(instance)
	cfg, err := core.LoadConfigFrom(dataDir)
	if err != nil {
		die("Failed: load config: %v", err)
	}
	ipcDir, err := (&groupfolder.Resolver{GroupsDir: cfg.GroupsDir, IpcDir: cfg.IpcDir}).IpcPath(folder)
	if err != nil {
		die("Failed: %v", err)
	}
	token, _, err := mintBearer(folder, "user:cli", "", []string{"runs:run"}, time.Minute)
	if err != nil {
		die("Failed: mint bearer: %v", err)
	}
	base := routdURL(dataDir)
	st := mustOpen(schema.OwnerRoutd)
	auditCLI(st, "ant", []string{folder, topic, harness})
	// the audit row is written; nothing left to flush
	_ = st.Close()

	sizes, err := watchSize(fd)
	if err != nil {
		die("Failed: window size: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGHUP, syscall.SIGTERM)
	defer stop()
	tty := terminal{fd: fd, in: os.Stdin, out: os.Stdout, sizes: sizes, raw: &rawMode{fd: fd}}
	turnID := uuid.NewString()
	uid, _ := container.RunUID()
	err = runAnt(ctx, base, token, apiv1.InteractiveRunRequest{Folder: folder, Topic: topic, Harness: harness, TurnID: turnID},
		cfg.IpcDir, groupfolder.TurnIpcDir(ipcDir, turnID), uid, tty)
	if err != nil {
		die("Failed: %v", err)
	}
}

type winsize struct{ Rows, Cols uint16 }

type terminal struct {
	fd    int // -1 in tests
	in    io.Reader
	out   io.Writer
	sizes <-chan winsize
	raw   *rawMode
}

// rawMode is the terminal's raw state. The bridge enters it, and runAnt leaves
// it at once on cancellation, while the bridge may be blocked in a write to a
// stalled stdout; leave is final, so a late enter does nothing.
type rawMode struct {
	fd    int
	mu    sync.Mutex
	state *term.State
	left  bool
}

func (r *rawMode) enter() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.left {
		return
	}
	// a failure leaves the terminal cooked, which the bridge still serves
	if state, err := term.MakeRaw(r.fd); err == nil {
		r.state = state
	}
}

func (r *rawMode) leave() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.left = true
	if r.state != nil {
		_ = term.Restore(r.fd, r.state)
		r.state = nil
	}
}

func watchSize(fd int) (<-chan winsize, error) {
	size := func() (winsize, error) {
		cols, rows, err := term.GetSize(fd)
		return winsize{uint16(rows), uint16(cols)}, err
	}
	first, err := size()
	if err != nil {
		return nil, err
	}
	sizes := make(chan winsize, 1)
	sizes <- first
	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	go func() {
		for range winch {
			if s, err := size(); err == nil {
				sizes <- s
			}
		}
	}()
	return sizes, nil
}

func runAnt(ctx context.Context, base, token string, req apiv1.InteractiveRunRequest,
	ipcRoot, turnDir string, uid int, tty terminal) error {
	dir, err := safefs.MkdirAllPin(ipcRoot, turnDir, 0o755, uid)
	if err != nil {
		return err
	}
	defer dir.Close() //nolint:errcheck // O_PATH fd holds no data
	defer removeTurnDir(ipcRoot, turnDir)
	ln, err := bindTurnSocket(dir, uid)
	if err != nil {
		return err
	}

	runEnded := make(chan struct{})
	attached := make(chan struct{})
	go func() {
		defer close(attached)
		attach(ln, uid, tty, runEnded)
	}()
	err = postRun(ctx, base, token, req)
	_ = ln.Close()
	// A run that ended lets the bridge drain to the relay's EOF for a grace; a
	// cancelled one does not wait, since a stalled stdout holds the bridge.
	grace := drainGrace
	if ctx.Err() != nil {
		grace = 0
	}
	select {
	case <-attached:
	case <-time.After(grace):
	case <-ctx.Done():
	}
	close(runEnded)
	tty.raw.leave()
	return err
}

// drainGrace bounds how long a finished run waits for the terminal to take the
// frames already in the socket.
const drainGrace = 3 * time.Second

// removeTurnDir removes the empty turn dir through a pinned parent. A dir the
// run left non-empty stays until runed's sweep of ownerless turn dirs.
func removeTurnDir(ipcRoot, turnDir string) {
	parent, err := safefs.Pin(ipcRoot, filepath.Dir(turnDir))
	if err != nil {
		return
	}
	defer parent.Close() //nolint:errcheck // O_PATH fd holds no data
	// a non-empty dir refuses the removal, which is the intent
	_ = unix.Unlinkat(int(parent.Fd()), filepath.Base(turnDir), unix.AT_REMOVEDIR)
}

// bindTurnSocket never unlinks: an existing path fails the bind. It binds
// through the pinned turn dir, so the path stays short and a rename of the dir
// cannot move the bind. The umask makes the socket 0600 from birth, and the
// no-follow chown refuses a link planted in the uid's dir.
func bindTurnSocket(dir *os.File, uid int) (*net.UnixListener, error) {
	fd := int(dir.Fd())
	path := groupfolder.IpcSocket(fmt.Sprintf("/proc/self/fd/%d", fd))
	prev := syscall.Umask(0o177)
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	syscall.Umask(prev)
	if err != nil {
		return nil, err
	}
	if err := unix.Fchownat(fd, filepath.Base(path), uid, uid, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("chown the socket to uid %d (run as root): %w", uid, err)
	}
	return ln, nil
}

func postRun(ctx context.Context, base, token string, req apiv1.InteractiveRunRequest) error {
	// a plain struct of strings always marshals
	body, _ := json.Marshal(req)
	hreq, err := http.NewRequestWithContext(ctx, "POST", base+"/v1/interactive_runs", bytes.NewReader(body))
	if err != nil {
		return err
	}
	hreq.Header.Set("Authorization", "Bearer "+token)
	hreq.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(hreq)
	if err != nil {
		return err
	}
	defer resp.Body.Close() //nolint:errcheck // body read below; close error unactionable
	if resp.StatusCode != http.StatusOK {
		var e apiv1.Err
		// a body that is not JSON leaves the message empty; the status says enough
		_ = json.NewDecoder(resp.Body).Decode(&e)
		return fmt.Errorf("%s: %s", resp.Status, e.Message)
	}
	var outcome runedv1.RunOutcome
	if err := json.NewDecoder(resp.Body).Decode(&outcome); err != nil {
		return err
	}
	if outcome.Outcome != runedv1.OutcomeOK {
		return fmt.Errorf("run failed: %s", cmp.Or(outcome.Error, outcome.Outcome, "killed"))
	}
	return nil
}

// The first connection is the relay's empty start-up dial, taken by position:
// ant sends nothing before the CLI's size frame, so no content tells them
// apart. A peer of another uid and every peer after the bridged one is closed,
// and the bridged one closes when runAnt ends the run.
func attach(ln *net.UnixListener, uid int, tty terminal, runEnded <-chan struct{}) {
	peers := make(chan *net.UnixConn)
	go func() {
		defer close(peers)
		for i := 0; ; i++ {
			c, err := ln.AcceptUnix()
			if err != nil {
				return
			}
			if cred, err := ipc.PeerCred(c); i == 0 || err != nil || int(cred.Uid) != uid {
				_ = c.Close()
				continue
			}
			peers <- c
		}
	}()
	peer, ok := <-peers
	if !ok {
		return
	}
	go func() {
		for c := range peers {
			_ = c.Close()
		}
	}()
	// a run that ended or was cancelled ends the bridge, whatever the relay holds open
	go func() {
		<-runEnded
		_ = peer.Close()
	}()
	tty.raw.enter()
	defer tty.raw.leave()
	bridge(peer, tty)
}

// bridge ends when the peer closes, and a terminal that closes ends the peer.
func bridge(peer net.Conn, tty terminal) {
	defer peer.Close() //nolint:errcheck // the bridge is over
	var mu sync.Mutex
	send := func(kind byte, body []byte) error {
		mu.Lock()
		defer mu.Unlock()
		return writeFrame(peer, kind, body)
	}
	sendSize := func(s winsize) error {
		body, _ := binary.Append(nil, binary.BigEndian, s)
		return send('w', body)
	}
	if sendSize(<-tty.sizes) != nil {
		return
	}
	go func() {
		for s := range tty.sizes {
			if sendSize(s) != nil {
				return
			}
		}
	}()
	go func() {
		defer peer.Close() //nolint:errcheck // the terminal is gone
		buf := make([]byte, 32<<10)
		for {
			n, err := tty.in.Read(buf)
			if n > 0 && send('d', buf[:n]) != nil {
				return
			}
			if err != nil {
				return
			}
		}
	}()
	r := bufio.NewReader(peer)
	for {
		kind, body, err := readFrame(r)
		if err != nil {
			return
		}
		if kind == 'd' {
			if _, err := tty.out.Write(body); err != nil {
				return
			}
		}
	}
}

func writeFrame(w io.Writer, kind byte, body []byte) error {
	wire := []byte{kind}
	if kind == 'd' {
		wire = binary.BigEndian.AppendUint32(wire, uint32(len(body)))
	}
	_, err := w.Write(append(wire, body...))
	return err
}

func readFrame(r io.Reader) (byte, []byte, error) {
	var kind [1]byte
	if _, err := io.ReadFull(r, kind[:]); err != nil {
		return 0, nil, err
	}
	var size uint32
	switch kind[0] {
	case 'd':
		var n [4]byte
		if _, err := io.ReadFull(r, n[:]); err != nil {
			return 0, nil, midFrame(err)
		}
		size = binary.BigEndian.Uint32(n[:])
		if size > maxFrame {
			return 0, nil, fmt.Errorf("frame of %d bytes exceeds %d", size, maxFrame)
		}
	case 'w':
		size = 4
	default:
		return 0, nil, fmt.Errorf("unknown frame kind 0x%02x", kind[0])
	}
	body := make([]byte, size)
	if _, err := io.ReadFull(r, body); err != nil {
		return 0, nil, midFrame(err)
	}
	return kind[0], body, nil
}

// only an EOF between frames is a clean end
func midFrame(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}
