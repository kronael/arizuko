package runed

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/docker/docker/api/types/mount"
	"github.com/docker/docker/client"
	"github.com/hashicorp/yamux"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/runed/internal/turnwire"
	"github.com/kronael/arizuko/safefs"
)

func fakeEngine(t *testing.T, handler http.HandlerFunc) *gvisorRuntime {
	t.Helper()
	root := t.TempDir()
	path := filepath.Join(root, "d.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: handler}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	engine, err := client.NewClientWithOpts(client.WithHost("unix://"+path), client.WithVersion(dockerAPIVersion))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = engine.Close() })
	records, slots := filepath.Join(root, "records"), filepath.Join(root, "slots")
	for _, dir := range []string{records, slots} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return &gvisorRuntime{
		instance: "test-instance", cfg: &core.Config{Name: "arizuko"}, docker: engine, records: records, slots: slots, hostSlots: slots,
		live: make(map[string]*gvisorRun), imageID: "sha256:" + fakeDockerID, memory: 2 << 30, cpus: 1e9, reapTimeout: gvisorCleanupTimeout, reapRetry: 50 * time.Millisecond, listMounts: func(string) ([]string, error) { return nil, nil },
	}
}

const fakeDockerID = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func writeInspect(w http.ResponseWriter, id, instance, name string, running bool) {
	status := "exited"
	if running {
		status = "running"
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"Id": id, "Name": "/" + name,
		"Config": map[string]any{"Labels": map[string]string{instanceLabel: instance, runLabel: name}},
		"State":  map[string]any{"Status": status, "Running": running, "ExitCode": 0},
	})
}

func TestGVisorWaitRequiresConfirmedIdentityAndStatus(t *testing.T) {
	for _, tc := range []struct {
		name, wait, id, instance string
		running, ok              bool
	}{
		{"confirmed", `{"StatusCode":0}`, fakeDockerID, "test-instance", false, true},
		{"absent", `{}`, fakeDockerID, "test-instance", false, false},
		{"null", `{"StatusCode":null}`, fakeDockerID, "test-instance", false, false},
		{"string", `{"StatusCode":"0"}`, fakeDockerID, "test-instance", false, false},
		{"float", `{"StatusCode":0.0}`, fakeDockerID, "test-instance", false, false},
		{"range", `{"StatusCode":256}`, fakeDockerID, "test-instance", false, false},
		{"error", `{"StatusCode":0,"Error":{"Message":"lost"}}`, fakeDockerID, "test-instance", false, false},
		{"trailing", `{"StatusCode":0}{}`, fakeDockerID, "test-instance", false, false},
		{"foreign-id", `{"StatusCode":0}`, strings.Repeat("a", 64), "test-instance", false, false},
		{"foreign-instance", `{"StatusCode":0}`, fakeDockerID, "other-instance", false, false},
		{"not-exited", `{"StatusCode":0}`, fakeDockerID, "test-instance", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := fakeEngine(t, func(w http.ResponseWriter, req *http.Request) {
				switch req.URL.Path {
				case "/v1.41/containers/" + fakeDockerID + "/wait":
					_, _ = io.WriteString(w, tc.wait)
				case "/v1.41/containers/" + fakeDockerID + "/json":
					writeInspect(w, tc.id, tc.instance, "test-turn", tc.running)
				default:
					t.Errorf("unexpected request %s", req.URL.Path)
					http.NotFound(w, req)
				}
			})
			if _, oom, err := g.waitDocker(t.Context(), fakeDockerID, "test-turn"); (err == nil) != tc.ok || oom {
				t.Fatalf("wait result: oom=%v err=%v, want success=%v oom=false", oom, err, tc.ok)
			}
		})
	}
}

func TestGVisorOOMKillReportsOutOfMemory(t *testing.T) {
	oomHandler := func(waitGate <-chan struct{}, inspected chan<- struct{}) http.HandlerFunc {
		return func(w http.ResponseWriter, req *http.Request) {
			switch req.URL.Path {
			case "/v1.41/containers/" + fakeDockerID + "/wait":
				if waitGate != nil {
					<-waitGate
				}
				_, _ = io.WriteString(w, `{"StatusCode":137}`)
			case "/v1.41/containers/" + fakeDockerID + "/json":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"Id": fakeDockerID, "Name": "/test-turn",
					"Config": map[string]any{"Labels": map[string]string{instanceLabel: "test-instance", runLabel: "test-turn"}},
					"State":  map[string]any{"Status": "exited", "Running": false, "ExitCode": 137, "OOMKilled": true},
				})
				if inspected != nil {
					close(inspected)
				}
			default:
				t.Errorf("unexpected request %s", req.URL.Path)
				http.NotFound(w, req)
			}
		}
	}

	g := fakeEngine(t, oomHandler(nil, nil))
	code, oom, err := g.waitDocker(t.Context(), fakeDockerID, "test-turn")
	if err != nil || code != 137 || !oom {
		t.Fatalf("waitDocker = (%d, %v, %v), want (137, true, nil)", code, oom, err)
	}

	// Launcher control pipe hits EOF before Docker /wait returns.
	waitGate := make(chan struct{})
	g = fakeEngine(t, oomHandler(waitGate, nil))
	g.grace = time.Second
	control, launcher := net.Pipe()
	t.Cleanup(func() { _ = control.Close() })
	_ = launcher.Close()
	go func() {
		time.Sleep(20 * time.Millisecond)
		close(waitGate)
	}()

	exit := g.awaitGVisor(t.Context(), &gvisorRun{
		record: gvisorRecord{Handle: "test-turn", ID: fakeDockerID},
		relay:  &gvisorRelay{control: control},
	})
	if !exit.oomKilled || exit.code != 137 {
		t.Fatalf("awaitGVisor (EOF first) = %+v, want oomKilled=true code=137", exit)
	}
	got := gvisorResult(t.Context(), exit, time.Second, "")
	if !got.Terminal || got.Error != "Guest killed: out of memory (exit code 137)" {
		t.Fatalf("oom result = %+v, want terminal out-of-memory error", got)
	}

	// Docker /wait confirms OOM before launcher control pipe hits EOF.
	inspected := make(chan struct{})
	g = fakeEngine(t, oomHandler(nil, inspected))
	g.grace = time.Second
	control2, launcher2 := net.Pipe()
	t.Cleanup(func() { _ = control2.Close() })
	go func() {
		<-inspected
		_ = launcher2.Close()
	}()
	exit2 := g.awaitGVisor(t.Context(), &gvisorRun{
		record: gvisorRecord{Handle: "test-turn", ID: fakeDockerID},
		relay:  &gvisorRelay{control: control2},
	})
	if !exit2.oomKilled || exit2.code != 137 {
		t.Fatalf("awaitGVisor (wait first) = %+v, want oomKilled=true code=137", exit2)
	}
}

func TestGVisorDockerConfigOwnsIsolationAndLimits(t *testing.T) {
	g := &gvisorRuntime{instance: "instance", cfg: &core.Config{Name: "arizuko"}, imageID: "sha256:" + fakeDockerID, memory: 2 << 30, cpus: 1e9}
	input := Turn{Handle: "test-turn", Env: map[string]string{"HTTP_PROXY": "fixture-value"}, Stdin: []byte("opaque")}
	binds := []mount.Mount{{Type: mount.TypeBind, Source: "/test/staged/0", Target: "/home/node", BindOptions: &mount.BindOptions{NonRecursive: true, Propagation: mount.PropagationRPrivate}}}
	cfg, host := g.dockerConfig(input, binds)
	if cfg.Image != g.imageID || cfg.User != "1000:1000" || cfg.Tty || !cfg.OpenStdin || !cfg.AttachStdin ||
		!cfg.AttachStdout || !cfg.AttachStderr || cfg.StdinOnce ||
		(len(cfg.Entrypoint) != 1 || cfg.Entrypoint[0] != turnwire.Launcher) ||
		!reflect.DeepEqual(cfg.Labels, map[string]string{runLabel: "test-turn", instanceLabel: "instance"}) {
		t.Fatalf("wrong Docker config: %+v", cfg)
	}
	if host.Init == nil || *host.Init || host.Runtime != "runsc" || host.NetworkMode != "none" || host.Privileged || host.AutoRemove ||
		host.RestartPolicy.Name != "" || host.LogConfig.Type != "none" ||
		len(host.PortBindings) != 0 || (len(host.CapDrop) != 1 || host.CapDrop[0] != "ALL") ||
		!reflect.DeepEqual(host.SecurityOpt, []string{"no-new-privileges"}) ||
		host.Memory != 2<<30 || host.MemorySwap != host.Memory || host.NanoCPUs != 1e9 || host.PidsLimit == nil || *host.PidsLimit != gvisorPidsLimit {
		t.Fatalf("wrong Docker host config: %+v", host)
	}
	wire, err := json.Marshal(cfg)
	if err != nil || bytes.Contains(wire, input.Stdin) || input.Env["HTTP_PROXY"] != "fixture-value" ||
		!bytes.Contains(wire, []byte("HTTP_PROXY=http://127.0.0.1:3128")) {
		t.Fatalf("turn badly encoded: %s (%v)", wire, err)
	}
}

func TestGVisorRestartFindsLabeledContainerAfterLostCreate(t *testing.T) {
	exists := true
	running := true
	var calls []string
	var mu sync.Mutex
	g := fakeEngine(t, func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		path := strings.TrimPrefix(req.URL.Path, "/v1.41")
		calls = append(calls, req.Method+" "+path)
		switch path {
		case "/containers/json":
			if req.URL.Query().Get("all") != "1" || !strings.Contains(req.URL.Query().Get("filters"), instanceLabel+"=test-instance") {
				t.Errorf("not listing all owned Docker objects: %s", req.URL.RawQuery)
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"Id": fakeDockerID, "Labels": map[string]string{instanceLabel: "test-instance", runLabel: "test-turn"}},
				{"Id": strings.Repeat("f", 64), "Labels": map[string]string{instanceLabel: "other-instance", runLabel: "foreign-turn"}},
			})
		case "/containers/" + fakeDockerID + "/json":
			if !exists {
				http.NotFound(w, req)
				return
			}
			writeInspect(w, fakeDockerID, "test-instance", "test-turn", running)
		case "/containers/" + fakeDockerID + "/kill":
			if req.URL.Query().Get("signal") != "KILL" {
				t.Errorf("wrong signal: %s", req.URL.RawQuery)
			}
			running = false
			w.WriteHeader(http.StatusNoContent)
		case "/containers/" + fakeDockerID:
			if running || !exists {
				t.Error("removed an unconfirmed live container")
			}
			exists = false
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request %s", req.URL.Path)
			http.NotFound(w, req)
		}
	})
	g.cfg.Name = "same-assistant-on-both-instances"
	record := gvisorRecord{Instance: "test-instance", Handle: "test-turn", Creating: true}
	if err := g.saveRecord(record); err != nil {
		t.Fatal(err)
	}
	dir := g.stageDir(record.Handle)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := g.sweepGVisor(t.Context()); err != nil {
		t.Fatal(err)
	}
	noContractFile(t, g.records, record.Handle+".json")
	noContractFile(t, g.slots, record.Handle)
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 5 {
		t.Errorf("reap requests: %v", calls)
	}
}

func TestGVisorKillDuringCreateRetainsAmbiguousStaging(t *testing.T) {
	started := make(chan struct{})
	g := fakeEngine(t, func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/v1.41/containers/create":
			close(started)
			<-req.Context().Done()
		case "/v1.41/containers/test-turn/json":
			http.NotFound(w, req)
		default:
			t.Errorf("unexpected request %s", req.URL.Path)
			http.NotFound(w, req)
		}
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	run := &gvisorRun{record: gvisorRecord{Instance: g.instance, Handle: "test-turn"}, cancel: cancel, persisted: true}
	g.live["test-turn"] = run
	if err := os.Mkdir(g.stageDir(run.record.Handle), 0o700); err != nil {
		t.Fatal(err)
	}
	errs := make(chan error, 1)
	go func() {
		run.mu.Lock()
		defer run.mu.Unlock()
		_, err := g.createGVisor(ctx, run, Turn{Handle: "test-turn"}, nil)
		errs <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("Docker create did not start")
	}
	if err := g.Kill("test-turn"); err == nil || !strings.Contains(err.Error(), "unconfirmed Docker create") {
		t.Fatalf("kill accepted ambiguous removal: %v", err)
	}
	if err := <-errs; !errors.Is(err, context.Canceled) {
		t.Fatalf("create error = %v", err)
	}
	info, err := g.loadRecord("test-turn")
	if err != nil || !info.Creating {
		t.Fatalf("ambiguous create record = %+v, %v", info, err)
	}
	if _, err := os.Stat(g.stageDir("test-turn")); err != nil {
		t.Fatal(err)
	}
}

func TestGVisorRelayClosesWhenParentControlCloses(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "mcp.sock")
	mcp, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mcp.Close() })
	parent, relayControl := net.Pipe()
	guest, relayData := net.Pipe()
	t.Cleanup(func() { _ = parent.Close(); _ = guest.Close() })
	done := make(chan error, 1)
	pin, err := safefs.Pin(filepath.Dir(socket), socket)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pin.Close() }()
	go func() { done <- relayTurn(relayData, relayControl, pin) }()
	deadline := time.Now().Add(5 * time.Second)
	_ = parent.SetDeadline(deadline)
	_ = guest.SetDeadline(deadline)
	if err := turnwire.Write(parent, relayConfig{}); err != nil {
		t.Fatal(err)
	}
	session, err := yamux.Server(guest, turnwire.Config())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	ctx, cancel := context.WithDeadline(t.Context(), deadline)
	defer cancel()
	ctl, err := session.AcceptStreamWithContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if kind, err := turnwire.Kind(ctl); kind != turnwire.Control || err != nil {
		t.Fatalf("control stream = %d, %v", kind, err)
	}
	var mounts turnwire.Frame
	if err := turnwire.Read(ctl, &mounts); err != nil || mounts.Kind != "mounts" {
		t.Fatalf("mounts = %+v, %v", mounts, err)
	}
	if err := turnwire.Write(ctl, turnwire.Frame{Kind: "ready"}); err != nil {
		t.Fatal(err)
	}
	var ready turnwire.Frame
	if err := turnwire.Read(parent, &ready); err != nil || ready.Kind != "ready" {
		t.Fatalf("ready = %+v, %v", ready, err)
	}
	payload := []byte{0, 255, 1, 2}
	if err := turnwire.Write(parent, turnwire.Frame{Kind: "start", Stdin: payload}); err != nil {
		t.Fatal(err)
	}
	var start turnwire.Frame
	if err := turnwire.Read(ctl, &start); err != nil || start.Kind != "start" || !bytes.Equal(start.Stdin, payload) {
		t.Fatalf("start = %+v, %v", start, err)
	}
	// The readiness connection and later streams must reach the same socket.
	if err := mcp.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	readyPeer, err := mcp.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	_ = readyPeer.Close()
	if err := os.Rename(socket, socket+".original"); err != nil {
		t.Fatal(err)
	}
	replacement, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = replacement.Close() }()
	stream, err := turnwire.Open(session, turnwire.MCP)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Close() }()
	peer, err := mcp.AcceptUnix()
	if err != nil {
		t.Fatalf("MCP stream did not reach the original socket: %v", err)
	}
	_ = peer.Close()
	if err := parent.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("relay stayed alive when runed closed the control FD")
	}
}

func TestGVisorDeadlineStaysTerminalAfterGraceExit(t *testing.T) {
	term := make(chan struct{})
	g := fakeEngine(t, func(w http.ResponseWriter, req *http.Request) {
		switch {
		case strings.HasSuffix(req.URL.Path, "/wait"):
			select {
			case <-term:
				_, _ = io.WriteString(w, `{"StatusCode":0}`)
			case <-req.Context().Done():
			}
		case strings.HasSuffix(req.URL.Path, "/kill") && req.URL.Query().Get("signal") == "TERM":
			close(term)
			w.WriteHeader(http.StatusNoContent)
		case strings.HasSuffix(req.URL.Path, "/json"):
			writeInspect(w, fakeDockerID, "test-instance", "test-turn", false)
		default:
			t.Errorf("unexpected Docker request %s %s", req.Method, req.URL)
			http.NotFound(w, req)
		}
	})
	g.grace = time.Second
	control, launcher := net.Pipe()
	t.Cleanup(func() { _ = control.Close(); _ = launcher.Close() })
	go func() {
		<-term
		code := 0
		_ = turnwire.Write(launcher, turnwire.Frame{Kind: "exit", Code: &code})
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	exit := g.awaitGVisor(ctx, &gvisorRun{
		record: gvisorRecord{Handle: "test-turn", ID: fakeDockerID},
		relay:  &gvisorRelay{control: control},
	})
	if !exit.timedOut || !errors.Is(exit.err, context.DeadlineExceeded) {
		t.Fatalf("zero during grace cleared timeout: %+v", exit)
	}
	select {
	case <-term:
	default:
		t.Fatal("TERM was not sent")
	}
}

func TestGVisorKillLeavesForeignContainerUntouched(t *testing.T) {
	g := fakeEngine(t, func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet || req.URL.Path != "/v1.41/containers/test-turn/json" {
			t.Errorf("unexpected action on foreign container: %s %s", req.Method, req.URL)
			http.NotFound(w, req)
			return
		}
		writeInspect(w, fakeDockerID, "another-instance", "test-turn", true)
	})
	if err := g.Kill("test-turn"); err == nil || !strings.Contains(err.Error(), "owned identity") {
		t.Fatalf("foreign run result: %v", err)
	}
}

func TestGVisorSweepRetainsConflictingHandle(t *testing.T) {
	g := fakeEngine(t, func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/v1.41/containers/json" {
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"Id": strings.Repeat("b", 64), "Labels": map[string]string{instanceLabel: "test-instance", runLabel: "conflict"}},
				{"Id": fakeDockerID, "Labels": map[string]string{instanceLabel: "test-instance", runLabel: "conflict"}},
			})
			return
		}
		t.Errorf("conflicted handle must not be reaped: %s %s", req.Method, req.URL.Path)
		http.NotFound(w, req)
	})
	record := gvisorRecord{Instance: g.instance, Handle: "conflict", ID: fakeDockerID}
	if err := g.saveRecord(record); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(g.stageDir(record.Handle), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := g.sweepGVisor(t.Context()); err == nil || !strings.Contains(err.Error(), "collision") {
		t.Fatalf("sweep did not report the collision: %v", err)
	}
	for _, path := range []string{g.stageDir(record.Handle), g.recordPath(record.Handle)} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("did not preserve %s: %v", path, err)
		}
	}
}

func TestGVisorAttachCancellationClosesHandshake(t *testing.T) {
	request := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	g := fakeEngine(t, func(w http.ResponseWriter, req *http.Request) {
		close(request)
		<-release
		http.NotFound(w, req)
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		conn, _, err := g.dialAttach(ctx, fakeDockerID)
		if conn != nil {
			_ = conn.Close()
		}
		done <- err
	}()
	select {
	case <-request:
	case <-time.After(2 * time.Second):
		t.Fatal("Docker did not receive attach")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("attach error = %v, want cancellation", err)
		}
	case <-time.After(250 * time.Millisecond):
		t.Fatal("attach did not release a stalled handshake after cancellation")
	}
}

func TestGVisorAttachTeardownJoinsBothDirections(t *testing.T) {
	remote, daemon := net.Pipe()
	defer func() { _ = daemon.Close() }()
	data, relay := net.Pipe()
	defer func() { _ = relay.Close() }()
	a := attachRelay(&gvisorRelay{data: data}, remote, remote, io.Discard)
	done := make(chan struct{})
	go func() {
		a.close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("stalled attach survived teardown")
	}
}

func TestGVisorRejectedCreateCanReap(t *testing.T) {
	g := fakeEngine(t, func(w http.ResponseWriter, req *http.Request) {
		switch {
		case strings.HasSuffix(req.URL.Path, "/create"):
			http.Error(w, `{"message":"image not found"}`, http.StatusNotFound)
		case strings.HasSuffix(req.URL.Path, "/test-turn/json"):
			http.NotFound(w, req)
		default:
			t.Errorf("unexpected request %s", req.URL.Path)
			http.NotFound(w, req)
		}
	})
	run := &gvisorRun{record: gvisorRecord{Instance: g.instance, Handle: "test-turn"}}
	if err := os.Mkdir(g.stageDir(run.record.Handle), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := g.createGVisor(t.Context(), run, Turn{Handle: run.record.Handle}, nil); err == nil {
		t.Fatal("expected create rejection")
	}
	record, err := g.loadRecord(run.record.Handle)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.reap(t.Context(), record, nil); err != nil {
		t.Fatalf("rejected create cannot reap: %v", err)
	}
	noContractFile(t, g.slots, record.Handle)
}

func TestGVisorFailedReapRetainsCapacity(t *testing.T) {
	rejectReap := true
	var mu sync.Mutex
	g := fakeEngine(t, func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if req.URL.Path != "/v1.41/containers/first-turn/json" {
			t.Errorf("unexpected Docker request %s", req.URL.Path)
		}
		if rejectReap {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		http.NotFound(w, req)
	})
	g.cfg.MaxAgents = 1
	g.folders = resolverFor(g.cfg)
	if err := os.Mkdir(g.stageDir("first-turn"), 0o700); err != nil {
		t.Fatal(err)
	}
	g.Run(t.Context(), Turn{Handle: "first-turn"})
	g.mu.Lock()
	queued := g.wedged["first-turn"]
	g.mu.Unlock()
	if !queued {
		t.Fatal("Run did not hand its unreapable container to the background reap")
	}
	if result := g.Run(t.Context(), Turn{Handle: "second-turn"}); !strings.Contains(result.Error, "capacity") {
		t.Fatalf("an incomplete reap did not hold the launch slot: %+v", result)
	}
	mu.Lock()
	rejectReap = false
	mu.Unlock()
	if err := g.Kill("first-turn"); err != nil {
		t.Fatal(err)
	}
	if len(g.live) != 0 {
		t.Fatal("successful reap did not release its slot")
	}
}

func TestGVisorRejectsSymlinkInExtraRoot(t *testing.T) {
	root := t.TempDir()
	extra, outside := filepath.Join(root, "extra"), filepath.Join(root, "outside")
	for _, dir := range []string{extra, outside} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	src := filepath.Join(extra, "source")
	if err := os.Symlink(outside, src); err != nil {
		t.Fatal(err)
	}
	g := &gvisorRuntime{cfg: &core.Config{MountAllowedRoots: []string{extra}}}
	stage := t.TempDir()
	if err := g.stageSlot(stage, "0", core.Mount{Host: src, Container: "/extra"}, nil); err == nil {
		t.Fatal("staged a symlink outside its admitted root")
	}
	if _, err := os.Stat(filepath.Join(stage, "0")); !os.IsNotExist(err) {
		t.Fatalf("unsafe source survived the pin check: %v", err)
	}
}

func TestGVisorRefusesNestedDestinationsBeforeStaging(t *testing.T) {
	for _, tc := range []struct {
		child, parent string
		ro            bool
	}{
		{"/home/node/.codex/auth.json", "/home/node", false},
		{"/mnt/data/child", "/mnt/data", true}, // A read-only view can alias a writable source.
		{"/tmp/child", "/mnt/data", false},
		{"/run", "/mnt/data", true},
	} {
		t.Run(tc.child, func(t *testing.T) {
			turn := Turn{Handle: "no-stage", Mounts: []core.Mount{
				{Container: tc.child, RO: true}, {Container: tc.parent, RO: tc.ro},
			}}
			g := &gvisorRuntime{records: t.TempDir(), slots: t.TempDir()}
			run := &gvisorRun{record: gvisorRecord{Handle: turn.Handle}}
			if err := g.launchGVisor(t.Context(), run, turn, io.Discard); err == nil ||
				!strings.Contains(err.Error(), "gVisor mount destination") || !strings.Contains(err.Error(), tc.child) {
				t.Fatalf("nested mount refusal: %v", err)
			}
			if run.persisted {
				t.Fatal("invalid layout reached staging")
			}
		})
	}
	if err := validateGVisorTargets([]core.Mount{{Container: "/mnt/data"}, {Container: "/mnt/database"}}); err != nil {
		t.Fatalf("sibling paths overlap: %v", err)
	}
}

func TestGVisorRejectsWritableSlotAncestor(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, "parent")
	slots := filepath.Join(parent, "slots")
	if err := os.MkdirAll(slots, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := checkSlotAncestors(slots); err == nil {
		t.Fatal("accepted a replaceable staging directory")
	}
}

func TestGVisorReadinessTimeoutKeepsCause(t *testing.T) {
	exit := gvisorExit{timedOut: true, err: fmt.Errorf("launcher/proxy not ready: %w", context.DeadlineExceeded)}
	got := gvisorResult(t.Context(), exit, time.Second, "")
	if !got.Terminal || !strings.Contains(got.Error, "not ready") || !strings.Contains(got.Error, context.DeadlineExceeded.Error()) {
		t.Fatalf("readiness timeout lost its cause: %+v", got)
	}
}

func TestTurnDiagnosticSurvivesLogCap(t *testing.T) {
	var stderr lineBuffer
	_, _ = stderr.Write([]byte(strings.Repeat("x\n", maxOutputSize/2)))
	_, _ = stderr.Write([]byte("actual "))
	_, _ = stderr.Write([]byte("failure\n\n"))
	got := gvisorResult(t.Context(), gvisorExit{confirmed: true, code: 7}, time.Second, stderr.reason())
	if got.Error != "Guest exited with code 7: actual failure" {
		t.Fatalf("error diagnostic = %q", got.Error)
	}
}

func TestGVisorRejectsMalformedSMP(t *testing.T) {
	t.Setenv(envGuestSMP, "one")
	if cpus, err := gvisorCPUs(); err == nil {
		t.Fatalf("malformed %s silently selected %d CPUs", envGuestSMP, cpus)
	}
	t.Setenv(envGuestSMP, "1")
	if cpus, err := gvisorCPUs(); err != nil || cpus != 1 {
		t.Fatalf("one-CPU configuration = %d, %v", cpus, err)
	}
}

func TestGVisorAttachRejectsHTTPWithoutUpgrade(t *testing.T) {
	g := fakeEngine(t, func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPost || req.Header.Get("Upgrade") != "tcp" {
			t.Errorf("missing Docker attach upgrade request: %s %s", req.Method, req.URL)
		}
		w.WriteHeader(http.StatusOK)
	})
	conn, _, err := g.dialAttach(t.Context(), fakeDockerID)
	if conn != nil {
		_ = conn.Close()
		t.Fatal("returned an attach stream without a protocol upgrade")
	}
	if err == nil || !strings.Contains(err.Error(), "docker attach upgrade returned 200") {
		t.Fatalf("unexpected attach error: %v", err)
	}
}

func TestRunscReleaseRequiresEveryPinnedBinary(t *testing.T) {
	root := t.TempDir()
	sidecars := filepath.Join(root, "gvisor-bin")
	if err := os.Mkdir(sidecars, 0o755); err != nil {
		t.Fatal(err)
	}
	names := []string{"runsc", "gvisor-bin/gvisor-sentry"}
	var manifest strings.Builder
	for _, name := range names {
		writeContractFile(t, filepath.Join(root, name), []byte(name), 0o755)
		fmt.Fprintf(&manifest, "%x  %s\n", sha256.Sum256([]byte(name)), name)
	}
	uid := uint32(os.Geteuid())
	if err := verifyRunscRelease(root, manifest.String(), uid); err != nil {
		t.Fatal(err)
	}
	if err := verifyRunscRelease(root, "", uid); err == nil {
		t.Error("accepted a host without a qualified release manifest")
	}
	writeContractFile(t, filepath.Join(root, names[1]), []byte("different binary"), 0o755)
	if err := verifyRunscRelease(root, manifest.String(), uid); err == nil {
		t.Error("accepted a wrong sidecar")
	}
	writeContractFile(t, filepath.Join(root, names[1]), []byte(names[1]), 0o755)
	writeContractFile(t, filepath.Join(sidecars, "unexpected"), []byte("extra"), 0o755)
	if err := verifyRunscRelease(root, manifest.String(), uid); err == nil {
		t.Error("accepted an unpinned sidecar")
	}
}

func TestGVisorProbeConfirmsImageAndLiveMemory(t *testing.T) {
	for _, tc := range []struct {
		name, image, stats string
		wantError          bool
		cgroup             int64
	}{
		{"ready", "sha256:" + fakeDockerID, `{"memory_stats":{"usage":4096,"limit":2147483648}}`, false, 0},
		{"sentry limit below the cgroup", "sha256:" + fakeDockerID, `{"memory_stats":{"usage":4096,"limit":2000000000}}`, false, 0},
		{"unlimited cgroup", "sha256:" + fakeDockerID, `{"memory_stats":{"usage":4096,"limit":2147483648}}`, true, 1 << 40},
		{"wrong image", "sha256:" + strings.Repeat("a", 64), `{"memory_stats":{"usage":4096,"limit":2147483648}}`, true, 0},
		{"wrong limit", "sha256:" + fakeDockerID, `{"memory_stats":{"usage":4096,"limit":4294967296}}`, true, 0},
		{"no sample", "sha256:" + fakeDockerID, `{"memory_stats":{"usage":0,"limit":2147483648}}`, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cgroup := cmp.Or(tc.cgroup, 2<<30)
			g := fakeEngine(t, func(w http.ResponseWriter, req *http.Request) {
				switch path := req.URL.Path; {
				case strings.HasSuffix(path, "/json"):
					_ = json.NewEncoder(w).Encode(map[string]any{
						"Id": fakeDockerID, "Image": tc.image, "Name": "/test-probe",
						"Config":     map[string]any{"Labels": map[string]string{instanceLabel: "test-instance", runLabel: "test-probe"}},
						"State":      map[string]any{"Status": "running", "Running": true},
						"HostConfig": map[string]any{"Memory": cgroup, "MemorySwap": cgroup},
					})
				case strings.HasSuffix(path, "/stats"):
					_, _ = io.WriteString(w, tc.stats)
				default:
					t.Errorf("unexpected Docker probe request: %s", path)
					http.NotFound(w, req)
				}
			})
			if err := g.checkProbeContainer(t.Context(), fakeDockerID, "test-probe"); (err != nil) != tc.wantError {
				t.Fatalf("check = %v, want error %v", err, tc.wantError)
			}
		})
	}
}

func TestGVisorRefusesUnqualifiedRuntimeRegistration(t *testing.T) {
	t.Setenv("ARIZUKO_INSTANCE", "fake-instance")
	args := []string{"--directfs=false", "--overlay2=root:memory,size=64m", "--gvisor-marker-file=true"}
	for _, tc := range []struct {
		name, path, shim string
		args             []string
	}{
		{name: "missing"},
		{name: "runc", path: "/usr/bin/runc", args: args},
		{name: "stock-registration", path: "/usr/bin/runsc"},
		{name: "shim-override", path: "/usr/bin/runsc", shim: "io.containerd.runc.v2", args: args},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := fakeEngine(t, func(w http.ResponseWriter, req *http.Request) {
				if req.URL.Path != "/v1.41/info" {
					t.Errorf("queried Docker beyond the runtime gate: %s", req.URL.Path)
					http.NotFound(w, req)
					return
				}
				registry := map[string]any{}
				if tc.path != "" {
					registry["runsc"] = map[string]any{"path": tc.path, "runtimeArgs": tc.args, "runtimeType": tc.shim}
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"Runtimes": registry})
			})
			root := t.TempDir()
			cfg := &core.Config{ProjectRoot: root, HostProjectRoot: root}
			if _, err := openGVisor(t.Context(), g.docker, cfg, resolverFor(cfg)); err == nil || !strings.Contains(err.Error(), "registration") {
				t.Fatalf("unqualified registration accepted: %v", err)
			}
		})
	}
}

func TestGVisorWritableIDMapReservesOnlyTheTwoOwners(t *testing.T) {
	scratch := gvisorScratchUID
	if scratch == 0 || scratch == 1000 {
		t.Fatalf("scratch UID %d is an owner the map keeps", scratch)
	}
	want := []syscall.SysProcIDMap{{ContainerID: scratch, HostID: 0, Size: 1}, {ContainerID: 1000, HostID: 1000, Size: 1}}
	if got := gvisorIDMappings(scratch); !reflect.DeepEqual(got, want) {
		t.Fatalf("disk-to-mount map = %+v, want %+v", got, want)
	}
}

func TestGVisorSweepServesPastAWedgedLeftoverAndReapsItWhenDockerRecovers(t *testing.T) {
	wedged := strings.Repeat("b", 64)
	var mu sync.Mutex
	removed, unwedged, wedgedGone := false, false, false
	g := fakeEngine(t, func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/v1.41/containers/json":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"Id": wedged, "Labels": map[string]string{instanceLabel: "test-instance", runLabel: "wedged-turn"}},
				{"Id": fakeDockerID, "Labels": map[string]string{instanceLabel: "test-instance", runLabel: "test-turn"}},
			})
		case "/v1.41/containers/" + wedged + "/json":
			mu.Lock()
			up, gone := unwedged, wedgedGone
			mu.Unlock()
			if gone {
				http.NotFound(w, req)
				return
			}
			if !up {
				<-req.Context().Done()
				return
			}
			writeInspect(w, wedged, "test-instance", "wedged-turn", false)
		case "/v1.41/containers/" + wedged:
			mu.Lock()
			wedgedGone = true
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case "/v1.41/containers/" + fakeDockerID + "/json":
			mu.Lock()
			gone := removed
			mu.Unlock()
			if gone {
				http.NotFound(w, req)
				return
			}
			writeInspect(w, fakeDockerID, "test-instance", "test-turn", false)
		case "/v1.41/containers/" + fakeDockerID:
			mu.Lock()
			removed = true
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request %s", req.URL.Path)
			http.NotFound(w, req)
		}
	})
	g.reapTimeout = 100 * time.Millisecond
	g.reapRetry = 20 * time.Millisecond
	if err := g.sweepGVisor(t.Context()); err != nil {
		t.Fatalf("a wedged leftover stopped the sweep: %v", err)
	}
	mu.Lock()
	if !removed {
		t.Error("the wedged container starved the healthy one of its reap")
	}
	unwedged = true
	mu.Unlock()
	deadline := time.Now().Add(5 * time.Second)
	for {
		g.mu.Lock()
		pending := len(g.wedged)
		g.mu.Unlock()
		mu.Lock()
		gone := wedgedGone
		mu.Unlock()
		if gone && pending == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("wedged container not reaped after docker recovered (removed=%v, pending=%d)", gone, pending)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(g.recordPath("wedged-turn")); !os.IsNotExist(err) {
		t.Errorf("record of the reaped container remains: %v", err)
	}
}

func TestGVisorQuarantineReleasesTheLaunchSlotWhenTheReapLands(t *testing.T) {
	var mu sync.Mutex
	gone := false
	g := fakeEngine(t, func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if gone {
			http.NotFound(w, req)
			return
		}
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	})
	run := &gvisorRun{record: gvisorRecord{Instance: g.instance, Handle: "run_wedged"}}
	g.live["run_wedged"] = run
	g.quarantine(run.record)
	g.quarantine(run.record)
	g.mu.Lock()
	if len(g.live) != 1 || len(g.wedged) != 1 {
		t.Fatalf("live=%d wedged=%d, want 1 and 1", len(g.live), len(g.wedged))
	}
	g.mu.Unlock()
	mu.Lock()
	gone = true
	mu.Unlock()
	deadline := time.Now().Add(5 * time.Second)
	for {
		g.mu.Lock()
		held := len(g.live) + len(g.wedged)
		g.mu.Unlock()
		if held == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("slot still held after the reap landed: %d", held)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestGVisorReconcileToleratesOnlyTheWedgedHandlesMounts(t *testing.T) {
	g := fakeEngine(t, func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/v1.41/containers/json":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"Id": fakeDockerID, "Labels": map[string]string{instanceLabel: "test-instance", runLabel: "run_wedged"}},
			})
		default:
			<-req.Context().Done()
		}
	})
	g.reapTimeout = 50 * time.Millisecond
	g.reapRetry = time.Hour
	mounts := []string{g.slots, filepath.Join(g.slots, "run_wedged", "0"), filepath.Join(g.slots, "run_wedged", "1")}
	g.listMounts = func(string) ([]string, error) { return mounts, nil }
	if err := g.reconcile(t.Context()); err != nil {
		t.Fatalf("startup refused a wedged leftover's staging mounts: %v", err)
	}
	mounts = append(mounts, filepath.Join(g.slots, "run_other", "0"))
	if err := g.reconcile(t.Context()); err == nil || !strings.Contains(err.Error(), "run_other") {
		t.Fatalf("a mount outside the wedged handles was tolerated: %v", err)
	}
}

func TestGVisorSweepQuarantineHoldsALaunchSlotUntilTheReapLands(t *testing.T) {
	var mu sync.Mutex
	gone := false
	g := fakeEngine(t, func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case req.URL.Path == "/v1.41/containers/json":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"Id": fakeDockerID, "Labels": map[string]string{instanceLabel: "test-instance", runLabel: "run_wedged"}},
			})
		case gone:
			http.NotFound(w, req)
		default:
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		}
	})
	g.reapRetry = 20 * time.Millisecond
	if err := g.sweepGVisor(t.Context()); err != nil {
		t.Fatal(err)
	}
	g.mu.Lock()
	held := len(g.live)
	g.mu.Unlock()
	if held != 1 {
		t.Fatalf("a sweep-quarantined container holds %d launch slots, want 1", held)
	}
	mu.Lock()
	gone = true
	mu.Unlock()
	deadline := time.Now().Add(5 * time.Second)
	for {
		g.mu.Lock()
		held = len(g.live) + len(g.wedged)
		g.mu.Unlock()
		if held == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("slot still held after the reap landed: %d", held)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestGVisorUnconfirmedCreateStaysQuarantined(t *testing.T) {
	g := fakeEngine(t, func(w http.ResponseWriter, req *http.Request) { http.NotFound(w, req) })
	g.reapRetry = 10 * time.Millisecond
	record := gvisorRecord{Instance: g.instance, Handle: "run_lost", Creating: true}
	g.quarantine(record)
	time.Sleep(200 * time.Millisecond)
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.wedged["run_lost"] || g.live["run_lost"] == nil {
		t.Fatalf("an unconfirmed create was given up: wedged=%v live=%d", g.wedged, len(g.live))
	}
}
