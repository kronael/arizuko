package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/kronael/arizuko/groupfolder"
	apiv1 "github.com/kronael/arizuko/routd/api/v1"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/safefs"
)

// A d header whose length needs more than 16 bits is a frame cut mid-body.
func TestReadFrameWideLengthWithoutBody(t *testing.T) {
	kind, _, err := readFrame(bytes.NewReader([]byte{0x64, 0x00, 0x01, 0x18, 0x00}))
	if err != io.ErrUnexpectedEOF {
		t.Fatalf("readFrame = kind %c err %v, want a mid-frame error", kind, err)
	}
}

func TestFrameCodecFixture(t *testing.T) {
	raw, err := os.ReadFile("../../ant/testdata/tty-frames.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture []struct{ Kind, Body, Wire string }
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	for _, f := range fixture {
		body, _ := hex.DecodeString(f.Body)
		wire, _ := hex.DecodeString(f.Wire)
		var got bytes.Buffer
		if err := writeFrame(&got, f.Kind[0], body); err != nil || !bytes.Equal(got.Bytes(), wire) {
			t.Errorf("writeFrame %s %.16s: err=%v wire=%x", f.Kind, f.Body, err, got.Bytes())
		}
		rd := bytes.NewReader(wire)
		kind, back, err := readFrame(rd)
		if err != nil || kind != f.Kind[0] || !bytes.Equal(back, body) || rd.Len() != 0 {
			t.Errorf("readFrame %s %.16s: err=%v kind=%c", f.Kind, f.Body, err, kind)
		}
		if _, _, err := readFrame(bytes.NewReader(wire[:len(wire)-1])); err != io.ErrUnexpectedEOF {
			t.Errorf("readFrame of a cut %s frame: err=%v", f.Kind, err)
		}
	}
	if _, _, err := readFrame(strings.NewReader("x")); err == nil {
		t.Error("an unknown kind was accepted")
	}
}

func TestRunAntCancelledBeforeAttach(t *testing.T) {
	root := t.TempDir()
	turnDir := filepath.Join(root, "f", "t-1")
	ctx, cancel := context.WithCancel(t.Context())
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		cancel()
		<-r.Context().Done()
	}))
	defer server.Close()
	sizes := make(chan winsize, 1)
	sizes <- winsize{24, 80}
	err := runAnt(ctx, server.URL, "tok", apiv1.InteractiveRunRequest{Folder: "f"}, root, turnDir, os.Getuid(),
		testTTY(strings.NewReader(""), io.Discard, sizes))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(turnDir); !os.IsNotExist(err) {
		t.Errorf("turn dir left behind: %v", err)
	}
}

func TestRefusedRunLeavesNoRootDir(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root to see the owner")
	}
	root := t.TempDir()
	turnDir := filepath.Join(root, "newfolder", "t-1")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(409)
		_ = json.NewEncoder(w).Encode(apiv1.Err{Error: "conflict", Message: "send a message first"})
	}))
	defer server.Close()
	sizes := make(chan winsize, 1)
	sizes <- winsize{24, 80}
	_ = runAnt(t.Context(), server.URL, "tok", apiv1.InteractiveRunRequest{Folder: "newfolder"}, root, turnDir, 1000,
		testTTY(strings.NewReader(""), io.Discard, sizes))
	info, err := os.Stat(filepath.Join(root, "newfolder"))
	if err != nil {
		t.Fatal(err)
	}
	if uid := info.Sys().(*syscall.Stat_t).Uid; uid != 1000 {
		t.Errorf("ipc/<folder> owned by uid %d, want 1000", uid)
	}
}

func testTTY(in io.Reader, out io.Writer, sizes <-chan winsize) terminal {
	return terminal{fd: -1, in: in, out: out, sizes: sizes, raw: &rawMode{fd: -1}}
}

func pinned(t *testing.T, dir string) *os.File {
	t.Helper()
	f, err := safefs.Pin(dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func listen(t *testing.T) (*net.UnixListener, string) {
	t.Helper()
	dir := t.TempDir()
	ln, err := bindTurnSocket(pinned(t, dir), os.Getuid())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln, groupfolder.IpcSocket(dir)
}

func TestAttach(t *testing.T) {
	ln, sock := listen(t)
	inR, inW := io.Pipe()
	sizes := make(chan winsize, 2)
	sizes <- winsize{24, 80}
	var out lockedBuffer
	done := make(chan struct{})
	go func() { attach(ln, os.Getuid(), testTTY(inR, &out, sizes), nil); close(done) }()

	relay, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	_ = relay.Close()
	ant, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	if kind, body, err := readFrame(ant); err != nil || kind != 'w' || !bytes.Equal(body, []byte{0, 24, 0, 80}) {
		t.Fatalf("first frame %c %v %v", kind, body, err)
	}
	third, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	_ = third.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := third.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("a later peer was not closed: %v", err)
	}

	sizes <- winsize{50, 132}
	if kind, body, err := readFrame(ant); err != nil || kind != 'w' || !bytes.Equal(body, []byte{0, 50, 0, 132}) {
		t.Fatalf("resize frame %c %v %v", kind, body, err)
	}
	go func() { _, _ = inW.Write([]byte("ls\n")) }()
	if kind, body, err := readFrame(ant); err != nil || kind != 'd' || string(body) != "ls\n" {
		t.Fatalf("input frame %c %q %v", kind, body, err)
	}
	if err := writeFrame(ant, 'd', []byte("hello")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return out.String() == "hello" })
	_ = ant.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("attach did not return on the peer's EOF")
	}
}

func TestAttachRefusesOtherUID(t *testing.T) {
	ln, sock := listen(t)
	sizes := make(chan winsize, 1)
	sizes <- winsize{24, 80}
	done := make(chan struct{})
	go func() { attach(ln, os.Getuid()+1, testTTY(strings.NewReader(""), io.Discard, sizes), nil); close(done) }()

	for range 2 {
		c, err := net.Dial("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
		if _, err := c.Read(make([]byte, 1)); err != io.EOF {
			t.Fatalf("a peer of another uid was bridged: %v", err)
		}
	}
	_ = ln.Close()
	<-done
}

func TestBindRefusesExistingSocket(t *testing.T) {
	dir := t.TempDir()
	first, err := bindTurnSocket(pinned(t, dir), os.Getuid())
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close() //nolint:errcheck // test cleanup
	info, err := os.Stat(groupfolder.IpcSocket(dir))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode: %v %v", info, err)
	}
	if _, err := bindTurnSocket(pinned(t, dir), os.Getuid()); err == nil {
		t.Fatal("bound over an existing socket")
	}
	if _, err := os.Stat(groupfolder.IpcSocket(dir)); err != nil {
		t.Fatalf("the first socket was unlinked: %v", err)
	}
}

// A relay that keeps its connection open after the operator cancels must not
// keep the CLI, and so the raw terminal, alive.
func TestRunAntCancelAfterAttachClosesPeer(t *testing.T) {
	turnDir := filepath.Join(t.TempDir(), "t-1")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	attachedPeer := make(chan net.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		relay, _ := net.Dial("unix", groupfolder.IpcSocket(turnDir))
		_ = relay.Close()
		ant, err := net.Dial("unix", groupfolder.IpcSocket(turnDir))
		if err != nil {
			t.Error(err)
			return
		}
		attachedPeer <- ant
		<-r.Context().Done()
	}))
	defer server.Close()
	in, writer := io.Pipe()
	defer writer.Close() //nolint:errcheck // test cleanup
	sizes := make(chan winsize, 1)
	sizes <- winsize{24, 80}
	returned := make(chan error, 1)
	go func() {
		returned <- runAnt(ctx, server.URL, "tok", apiv1.InteractiveRunRequest{Folder: "f"}, filepath.Dir(turnDir), turnDir, os.Getuid(),
			testTTY(in, io.Discard, sizes))
	}()
	ant := <-attachedPeer
	defer ant.Close() //nolint:errcheck // test cleanup
	if kind, _, err := readFrame(ant); err != nil || kind != 'w' {
		t.Fatalf("first frame %c %v", kind, err)
	}
	cancel()
	select {
	case err := <-returned:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("runAnt waits for a peer the relay keeps open")
	}
}

// A path too long for a socket address binds through the pinned dir.
func TestRunAntBindsALongPath(t *testing.T) {
	root := t.TempDir()
	turnDir := filepath.Join(root, strings.Repeat("x", 120), "t-1")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(runedv1.RunOutcome{Outcome: runedv1.OutcomeOK})
	}))
	defer server.Close()
	sizes := make(chan winsize, 1)
	sizes <- winsize{24, 80}
	if err := runAnt(t.Context(), server.URL, "tok", apiv1.InteractiveRunRequest{Folder: "f"}, root, turnDir, os.Getuid(),
		testTTY(strings.NewReader(""), io.Discard, sizes)); err != nil {
		t.Fatalf("long path: %v", err)
	}
	if _, err := os.Stat(turnDir); !os.IsNotExist(err) {
		t.Errorf("turn dir left behind: %v", err)
	}
}

// slowWriter takes each write after a pause; with release set it blocks until
// the channel closes.
type slowWriter struct {
	out     lockedBuffer
	pause   time.Duration
	stalled chan struct{}
	release chan struct{}
}

func (w *slowWriter) Write(p []byte) (int, error) {
	if w.release != nil {
		select {
		case w.stalled <- struct{}{}:
		default:
		}
		<-w.release
	}
	time.Sleep(w.pause)
	return w.out.Write(p)
}

// dialRelayAndAnt plays the relay's empty start-up dial, then ant's connection.
func dialRelayAndAnt(t *testing.T, turnDir string) net.Conn {
	t.Helper()
	relay, err := net.Dial("unix", groupfolder.IpcSocket(turnDir))
	if err != nil {
		t.Fatal(err)
	}
	_ = relay.Close()
	ant, err := net.Dial("unix", groupfolder.IpcSocket(turnDir))
	if err != nil {
		t.Fatal(err)
	}
	return ant
}

// A run that ends while stdout is stalled still delivers every frame the relay
// sent: the trailing frames arrive only after the first stdout write blocks.
func TestRunAntSuccessDrainsFramesToASlowTerminal(t *testing.T) {
	turnDir := filepath.Join(t.TempDir(), "t-1")
	out := &slowWriter{stalled: make(chan struct{}, 1), release: make(chan struct{})}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		ant := dialRelayAndAnt(t, turnDir)
		// the size frame shows the CLI is bridging
		if kind, _, err := readFrame(ant); err != nil || kind != 'w' {
			t.Errorf("first frame %c %v", kind, err)
		}
		_ = writeFrame(ant, 'd', []byte("one\n"))
		<-out.stalled
		for _, line := range []string{"two\n", "three\n", "four\n"} {
			if err := writeFrame(ant, 'd', []byte(line)); err != nil {
				t.Error(err)
			}
		}
		_ = ant.Close()
		_ = json.NewEncoder(w).Encode(runedv1.RunOutcome{Outcome: runedv1.OutcomeOK})
		time.AfterFunc(200*time.Millisecond, func() { close(out.release) })
	}))
	defer server.Close()
	sizes := make(chan winsize, 1)
	sizes <- winsize{24, 80}
	// an open stdin: a closed one ends the bridge itself
	in, stdin := io.Pipe()
	defer stdin.Close() //nolint:errcheck // test cleanup
	if err := runAnt(t.Context(), server.URL, "tok", apiv1.InteractiveRunRequest{Folder: "f"}, filepath.Dir(turnDir), turnDir, os.Getuid(),
		testTTY(in, out, sizes)); err != nil {
		t.Fatal(err)
	}
	if got := out.out.String(); got != "one\ntwo\nthree\nfour\n" {
		t.Fatalf("output = %q, want every frame", got)
	}
}

// openPty returns a pty's master and slave; the slave is the terminal ant runs on.
func openPty(t *testing.T) (master, slave *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no pty: %v", err)
	}
	if err := unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	slave, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = slave.Close(); _ = master.Close() })
	return master, slave
}

func isCanonical(t *testing.T, tty *os.File) bool {
	t.Helper()
	termios, err := unix.IoctlGetTermios(int(tty.Fd()), unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}
	return termios.Lflag&unix.ICANON != 0
}

// A cancelled run restores the terminal at once, though the bridge is blocked
// in a write to a stalled stdout.
func TestRunAntCancelRestoresTheTerminalWithStdoutBlocked(t *testing.T) {
	_, slave := openPty(t)
	turnDir := filepath.Join(t.TempDir(), "t-1")
	ctx, cancel := context.WithCancel(t.Context())
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		ant := dialRelayAndAnt(t, turnDir)
		defer ant.Close() //nolint:errcheck // test cleanup
		_ = writeFrame(ant, 'd', []byte("x"))
		<-r.Context().Done()
	}))
	defer server.Close()
	defer cancel() // before Close: the handler waits for the cancelled request
	sizes := make(chan winsize, 1)
	sizes <- winsize{24, 80}
	out := &slowWriter{stalled: make(chan struct{}, 1), release: make(chan struct{})}
	defer close(out.release)
	// an open stdin: a closed one ends the bridge before the first frame
	in, stdin := io.Pipe()
	defer stdin.Close() //nolint:errcheck // test cleanup
	tty := terminal{fd: int(slave.Fd()), in: in, out: out, sizes: sizes, raw: &rawMode{fd: int(slave.Fd())}}
	returned := make(chan error, 1)
	go func() {
		returned <- runAnt(ctx, server.URL, "tok", apiv1.InteractiveRunRequest{Folder: "f"}, filepath.Dir(turnDir), turnDir, os.Getuid(), tty)
	}()
	select {
	case <-out.stalled:
	case <-time.After(5 * time.Second):
		t.Fatal("the bridge never wrote")
	}
	if isCanonical(t, slave) {
		t.Fatal("the terminal was not raw while attached")
	}
	cancel()
	select {
	case <-returned:
	case <-time.After(300 * time.Millisecond):
		t.Fatal("runAnt still waits for the blocked stdout")
	}
	if !isCanonical(t, slave) {
		t.Fatal("the terminal is still raw after cancel")
	}
}

func TestRunAnt(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		reply   any
		attach  bool
		wantErr string
	}{
		{"ok", 200, runedv1.RunOutcome{Outcome: runedv1.OutcomeOK}, true, ""},
		{"error", 200, runedv1.RunOutcome{Outcome: runedv1.OutcomeError, Error: "gvisor exploded"}, true, "gvisor exploded"},
		{"killed", 200, runedv1.RunOutcome{RunID: "r1"}, true, "run failed: killed"},
		{"refused", 409, apiv1.Err{Error: "conflict", Message: "folder f is busy"}, false, "folder f is busy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			turnDir := filepath.Join(t.TempDir(), "t-1")
			var got apiv1.InteractiveRunRequest
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/interactive_runs" || r.Header.Get("Authorization") != "Bearer tok" {
					t.Errorf("request %s auth %q", r.URL.Path, r.Header.Get("Authorization"))
				}
				_ = json.NewDecoder(r.Body).Decode(&got)
				if tc.attach {
					relay, _ := net.Dial("unix", groupfolder.IpcSocket(turnDir))
					_ = relay.Close()
					ant, err := net.Dial("unix", groupfolder.IpcSocket(turnDir))
					if err != nil {
						t.Error(err)
					} else if kind, _, err := readFrame(ant); err != nil || kind != 'w' {
						t.Errorf("first frame %c %v", kind, err)
					} else {
						_ = ant.Close()
					}
				}
				w.WriteHeader(tc.status)
				_ = json.NewEncoder(w).Encode(tc.reply)
			}))
			defer server.Close()
			sizes := make(chan winsize, 1)
			sizes <- winsize{24, 80}
			req := apiv1.InteractiveRunRequest{Folder: "f", Topic: "t", Harness: "pi", TurnID: "u"}
			err := runAnt(t.Context(), server.URL, "tok", req, filepath.Dir(turnDir), turnDir, os.Getuid(), testTTY(strings.NewReader(""), io.Discard, sizes))
			if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("err = %v, want %q", err, tc.wantErr)
			}
			if got != req {
				t.Errorf("posted %+v", got)
			}
			if _, err := os.Stat(turnDir); !os.IsNotExist(err) {
				t.Errorf("turn dir left behind: %v", err)
			}
		})
	}
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("condition not reached")
}
