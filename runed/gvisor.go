package runed

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	docker "github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/mount"
	"github.com/docker/docker/client"
	"github.com/docker/docker/errdefs"
	"github.com/docker/docker/pkg/stdcopy"
	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/container"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/obs"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/runed/internal/turnwire"
	"github.com/kronael/arizuko/safefs"
)

type gvisorRuntime struct {
	scratchUID  int
	instance    string
	cfg         *core.Config
	folders     *groupfolder.Resolver
	docker      *client.Client
	records     string
	slots       string
	hostSlots   string
	imageID     string
	launcher    string
	memory      int64
	cpus        int64
	grace       time.Duration
	reapTimeout time.Duration
	reapRetry   time.Duration
	listMounts  func(root string) ([]string, error)

	mu     sync.Mutex
	live   map[string]*gvisorRun
	wedged map[string]bool
}

type gvisorRun struct {
	mu        sync.Mutex
	cancel    context.CancelFunc
	record    gvisorRecord
	relay     *gvisorRelay
	persisted bool
	finished  bool
	attach    *dockerAttach
}

const gvisorPidsLimit = 4096

type gvisorExit struct {
	code      int
	confirmed bool
	oomKilled bool
	timedOut  bool
	err       error
}

func (g *gvisorRuntime) Run(ctx context.Context, turn Turn) RunResult {
	if len(turn.Handle) < 2 || !dockerName.MatchString(turn.Handle) || dockerID.MatchString(turn.Handle) {
		return runFailure(ctx, errors.New("invalid Docker turn handle"))
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	run := &gvisorRun{cancel: cancel, record: gvisorRecord{Instance: g.instance, Handle: turn.Handle}}
	g.mu.Lock()
	if g.live[turn.Handle] != nil {
		g.mu.Unlock()
		return runFailure(ctx, errors.New("turn handle already active"))
	}
	if len(g.live) >= maxAgents(g.cfg) {
		g.mu.Unlock()
		return runFailure(ctx, errors.New("gVisor launch capacity held by active or unreaped turns"))
	}
	g.live[turn.Handle] = run
	g.mu.Unlock()

	_, endSpan := obs.StartSpan(ctx, "container_spawn", "folder", turn.Folder, "image", g.imageID)
	obs.ContainerActiveInc()
	defer obs.ContainerActiveDec()
	start := time.Now()
	slog.Info("booting guest", "folder", turn.Folder, "handle", turn.Handle, "mounts", len(turn.Mounts))

	stderr := &lineBuffer{}
	launchCtx, finishLaunch := context.WithTimeout(ctx, 30*time.Second)
	run.mu.Lock()
	err := g.launchGVisor(launchCtx, run, turn, stderr)
	run.mu.Unlock()
	finishLaunch()

	exit := gvisorExit{err: err}
	var peak atomic.Uint64
	if err == nil {
		probeCtx, stopProbe := context.WithCancel(context.Background())
		probeDone := make(chan struct{})
		go func() {
			defer close(probeDone)
			g.sampleMemory(probeCtx, run.record.ID, &peak)
		}()
		g.emitGVisor(turn, "container.spawn", audit.OutcomeOK, "", 0, gvisorExit{})
		exit = g.awaitGVisor(ctx, run)
		stopProbe()
		<-probeDone
	}
	exit.timedOut = exit.timedOut || errors.Is(ctx.Err(), context.DeadlineExceeded)
	elapsed := time.Since(start)
	cleanup, stopCleanup := context.WithTimeout(context.Background(), gvisorCleanupTimeout)
	defer stopCleanup()
	run.mu.Lock()
	run.finished = true
	reapErr := g.reapRun(cleanup, run)
	if reapErr != nil {
		g.quarantine(run.record)
	}
	exit.err = errors.Join(exit.err, reapErr)
	run.mu.Unlock()

	out := gvisorResult(ctx, exit, elapsed, stderr.reason())
	g.logGVisor(turn, elapsed, exit, int64(peak.Load()/1024), stderr.String())
	auditOutcome := audit.OutcomeOK
	if out.Outcome == runedv1.OutcomeError {
		auditOutcome = audit.OutcomeError
	}
	g.emitGVisor(turn, "container.exit", auditOutcome, out.Error, elapsed, exit)
	endSpan(exit.err)
	obs.RecordContainerSpawn(turn.Folder, out.Outcome, elapsed.Seconds())
	return out
}

func gvisorResult(ctx context.Context, exit gvisorExit, elapsed time.Duration, tail string) RunResult {
	if exit.oomKilled {
		return RunResult{
			Outcome:  runedv1.OutcomeError,
			Error:    fmt.Sprintf("Guest killed: out of memory (exit code %d)", exit.code),
			Terminal: true,
		}
	}
	if !exit.confirmed && !exit.timedOut && exit.err == nil {
		exit.err = errors.New("unconfirmed Docker turn exit")
	}
	return guestResult(ctx, exit.code, elapsed, exit.timedOut, exit.err, tail)
}

func (g *gvisorRuntime) launchGVisor(ctx context.Context, run *gvisorRun, turn Turn, stderr io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validateGVisorTargets(turn.Mounts); err != nil {
		return err
	}
	if _, err := g.loadRecord(turn.Handle); !os.IsNotExist(err) {
		return fmt.Errorf("unreaped or unreadable turn record %q: %v", turn.Handle, err)
	}
	if err := g.saveRecord(run.record); err != nil {
		return err
	}
	run.persisted = true
	mounts, err := g.stageMounts(ctx, turn)
	if err != nil {
		return err
	}
	socket := turnSocket(turn)
	pin, err := safefs.Pin(g.cfg.IpcDir, socket)
	if err != nil {
		return fmt.Errorf("turn IPC socket: %w", err)
	}
	defer func() { _ = pin.Close() }()
	fi, err := pin.Stat()
	if err != nil || fi.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("turn IPC path is not a socket: %s", socket)
	}
	names, all := container.EgressRules(turn.Egress, g.cfg.ModelGatewayURL)

	id, err := g.createGVisor(ctx, run, turn, mounts)
	if err != nil {
		return err
	}
	var expected []turnwire.Mount
	for _, m := range mounts {
		expected = append(expected, turnwire.Mount{Path: m.Target, ReadOnly: m.ReadOnly})
	}
	relay, err := startGVisorRelay(ctx, pin, relayConfig{Mounts: expected, Allow: names, AllowAll: all})
	if err != nil {
		return err
	}
	run.relay = relay
	conn, output, err := g.dialAttach(ctx, id)
	if err != nil {
		return fmt.Errorf("docker attach: %w", err)
	}
	run.attach = attachRelay(relay, conn, output, stderr)
	if err := g.docker.ContainerStart(ctx, id, docker.StartOptions{}); err != nil {
		return fmt.Errorf("docker start: %w", err)
	}

	unblock := context.AfterFunc(ctx, func() { _ = relay.control.SetDeadline(time.Now()) })
	defer func() {
		if unblock() {
			_ = relay.control.SetDeadline(time.Time{})
		}
	}()
	var ready turnwire.Frame
	if err := turnwire.Read(relay.control, &ready); err != nil {
		return fmt.Errorf("launcher/proxy not ready: %w", errors.Join(err, ctx.Err()))
	}
	if ready.Kind != "ready" {
		return fmt.Errorf("launcher/proxy not ready: %s", ready.Error)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := turnwire.Write(relay.control, turnwire.Frame{Kind: "start", Stdin: turn.Stdin}); err != nil {
		return fmt.Errorf("send start permission: %w", err)
	}
	return nil
}

func (g *gvisorRuntime) createGVisor(ctx context.Context, run *gvisorRun, turn Turn, mounts []mount.Mount) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	run.record.Creating = true
	if err := g.saveRecord(run.record); err != nil {
		run.record.Creating = false
		return "", err
	}
	cfg, host := g.dockerConfig(turn, mounts)
	created, err := g.docker.ContainerCreate(ctx, cfg, host, nil, nil, turn.Handle)
	if err != nil {
		createErr := fmt.Errorf("docker create: %w", err)
		// These responses reject the request before Docker creates an object.
		if errdefs.IsInvalidParameter(err) || errdefs.IsNotFound(err) || errdefs.IsConflict(err) {
			run.record.Creating = false
			return "", errors.Join(createErr, g.saveRecord(run.record))
		}
		return "", createErr
	}
	if !dockerID.MatchString(created.ID) {
		return "", errors.New("docker create did not return an immutable ID")
	}
	run.record.ID, run.record.Creating = created.ID, false
	if err := g.saveRecord(run.record); err != nil {
		return "", err
	}
	if _, err := g.inspectOwned(ctx, created.ID, turn.Handle); err != nil {
		return "", err
	}
	return created.ID, nil
}

func (g *gvisorRuntime) dockerConfig(t Turn, mounts []mount.Mount) (*docker.Config, *docker.HostConfig) {
	env := maps.Clone(t.Env)
	if env == nil {
		env = make(map[string]string)
	}
	container.ProxyEnv(env, "http://"+turnwire.ProxyAddress)
	keys := slices.Sorted(maps.Keys(env))
	encoded := make([]string, 0, len(keys))
	for _, k := range keys {
		encoded = append(encoded, k+"="+env[k])
	}
	launcher := g.launcher
	if launcher == "" {
		launcher = turnwire.Launcher
	}
	pids := int64(gvisorPidsLimit)
	return &docker.Config{
		Image: g.imageID, Entrypoint: []string{launcher}, Env: encoded,
		User: "1000:1000", WorkingDir: "/", AttachStdin: true, AttachStdout: true, AttachStderr: true,
		OpenStdin: true, Labels: map[string]string{instanceLabel: g.instance, runLabel: t.Handle},
	}, &docker.HostConfig{
		Runtime: gvisorRuntimeName, NetworkMode: "none", Init: new(false), ShmSize: 128 << 20,
		CapDrop: []string{"ALL"}, SecurityOpt: []string{"no-new-privileges"},
		LogConfig: docker.LogConfig{Type: "none"},
		Mounts:    mounts, Tmpfs: map[string]string{ipcMount: "rw,noexec,nodev,nosuid,size=16m,mode=0700,uid=1000,gid=1000"},
		Resources: docker.Resources{Memory: g.memory, MemorySwap: g.memory, NanoCPUs: g.cpus, PidsLimit: &pids},
	}
}

// The SDK does not interrupt an upgrade response read after the dial.
func (g *gvisorRuntime) dialAttach(ctx context.Context, id string) (net.Conn, io.Reader, error) {
	if !dockerID.MatchString(id) {
		return nil, nil, errors.New("invalid Docker attach ID")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://docker/v"+dockerAPIVersion+
		"/containers/"+id+"/attach?stream=1&stdin=1&stdout=1&stderr=1", nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "tcp")
	conn, err := g.docker.Dialer()(ctx)
	if err != nil {
		return nil, nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	reader := bufio.NewReader(conn)
	if err = req.Write(conn); err == nil {
		var reply *http.Response
		reply, err = http.ReadResponse(reader, req)
		if err == nil && reply.StatusCode != http.StatusSwitchingProtocols {
			err = fmt.Errorf("docker attach upgrade returned %s", reply.Status)
		}
	}
	if !stop() || ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	return conn, reader, nil
}

type relayStdout struct{ io.Writer }

func (w relayStdout) Write(p []byte) (int, error) {
	_, _ = w.Writer.Write(p)
	return len(p), nil
}

type dockerAttach struct {
	remote io.Closer
	data   io.Closer
	done   <-chan struct{}
}

func (a *dockerAttach) close() {
	_ = a.remote.Close()
	_ = a.data.Close()
	<-a.done
}

func attachRelay(relay *gvisorRelay, remote io.ReadWriteCloser, output io.Reader, stderr io.Writer) *dockerAttach {
	done := make(chan struct{})
	inputDone := make(chan struct{})
	go func() {
		defer close(inputDone)
		_, _ = io.Copy(remote, relay.data)
		if half, ok := remote.(interface{ CloseWrite() error }); ok {
			_ = half.CloseWrite()
		} else {
			_ = remote.Close()
		}
	}()
	go func() {
		_, _ = stdcopy.StdCopy(relayStdout{relay.data}, stderr, output)
		_ = remote.Close()
		_ = relay.data.Close()
		<-inputDone
		close(done)
	}()
	return &dockerAttach{remote: remote, data: relay.data, done: done}
}

func (g *gvisorRuntime) awaitGVisor(ctx context.Context, run *gvisorRun) gvisorExit {
	waitCtx, stopWait := context.WithCancel(context.Background())
	defer stopWait()
	wait := make(chan gvisorExit, 1)
	completion := make(chan gvisorExit, 1)
	go func() {
		code, oomKilled, err := g.waitDocker(waitCtx, run.record.ID, run.record.Handle)
		wait <- gvisorExit{code: code, oomKilled: oomKilled, err: err, confirmed: err == nil}
	}()
	go func() {
		var frame turnwire.Frame
		err := turnwire.Read(run.relay.control, &frame)
		if err == nil && (frame.Kind != "exit" || frame.Code == nil || *frame.Code < 0 || *frame.Code > 255) {
			err = errors.New("invalid launcher completion")
		}
		if err != nil {
			completion <- gvisorExit{err: fmt.Errorf("launcher completion: %w", err)}
			return
		}
		completion <- gvisorExit{code: *frame.Code}
	}()

	var imageExit, launcherExit gvisorExit
	for wait != nil || completion != nil {
		select {
		case <-ctx.Done():
			timed := errors.Is(ctx.Err(), context.DeadlineExceeded)
			if timed {
				g.stopWithGrace(run.record.ID, wait)
			}
			return gvisorExit{timedOut: timed, err: ctx.Err()}
		case imageExit = <-wait:
			if imageExit.err != nil {
				return imageExit
			}
			wait = nil
		case launcherExit = <-completion:
			if launcherExit.err != nil {
				if imageExit.oomKilled {
					return imageExit
				}
				if wait != nil {
					timer := time.NewTimer(g.grace)
					select {
					case imageExit = <-wait:
						timer.Stop()
						if imageExit.oomKilled {
							return imageExit
						}
					case <-timer.C:
					case <-ctx.Done():
						timer.Stop()
					}
				}
				return launcherExit
			}
			completion = nil
		}
	}
	if err := ctx.Err(); err != nil {
		return gvisorExit{timedOut: errors.Is(err, context.DeadlineExceeded), err: err}
	}
	if imageExit.code != launcherExit.code {
		return gvisorExit{code: imageExit.code, err: errors.New("launcher and Docker reported different exit codes")}
	}
	if run.attach != nil {
		timer := time.NewTimer(g.grace)
		defer timer.Stop()
		select {
		case <-run.attach.done:
		case <-ctx.Done():
			return gvisorExit{timedOut: errors.Is(ctx.Err(), context.DeadlineExceeded), err: ctx.Err()}
		case <-timer.C:
			return gvisorExit{err: errors.New("docker attach did not drain after exit")}
		}
	}

	return imageExit
}

func (g *gvisorRuntime) stopWithGrace(id string, wait <-chan gvisorExit) {
	ctx, cancel := context.WithTimeout(context.Background(), g.grace)
	defer cancel()
	if err := g.docker.ContainerKill(ctx, id, "TERM"); err != nil && !errdefs.IsConflict(err) && !errdefs.IsNotFound(err) {
		slog.Warn("Docker TERM failed", "id", id, "err", err)
	}
	if wait != nil {
		select {
		case <-wait:
		case <-ctx.Done():
		}
	}
}

func (g *gvisorRuntime) waitDocker(ctx context.Context, id, name string) (int, bool, error) {
	if !dockerID.MatchString(id) {
		return 0, false, errors.New("invalid Docker wait ID")
	}
	// The SDK's wait response decodes an absent StatusCode as zero.
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://docker/v"+dockerAPIVersion+"/containers/"+id+"/wait?condition=not-running", nil)
	if err != nil {
		return 0, false, err
	}
	resp, err := g.docker.HTTPClient().Do(req)
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = resp.Body.Close() }()
	var result struct {
		StatusCode *int
		Error      *struct{ Message string }
	}
	dec := json.NewDecoder(io.LimitReader(resp.Body, 8192))
	if resp.StatusCode != http.StatusOK || dec.Decode(&result) != nil ||
		result.Error != nil || result.StatusCode == nil || *result.StatusCode < 0 || *result.StatusCode > 255 {
		return 0, false, fmt.Errorf("invalid Docker wait status for %s (HTTP %d)", id, resp.StatusCode)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return 0, false, errors.New("docker wait response contains trailing data")
	}
	item, err := g.inspectOwned(ctx, id, name)
	if err != nil {
		return *result.StatusCode, false, err
	}
	if item.State.Running || item.State.Status != "exited" || item.State.ExitCode != *result.StatusCode {
		return *result.StatusCode, false, fmt.Errorf("docker inspect did not confirm exit of %s", id)
	}
	return *result.StatusCode, item.State.OOMKilled, nil
}

func (g *gvisorRuntime) sampleMemory(ctx context.Context, id string, peak *atomic.Uint64) {
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for ctx.Err() == nil {
		g.readMemory(ctx, id, peak)
		select {
		case <-ctx.Done():
		case <-tick.C:
		}
	}
}

func (g *gvisorRuntime) readMemory(ctx context.Context, id string, peak *atomic.Uint64) {
	stats, err := g.docker.ContainerStats(ctx, id, false)
	if err != nil {
		return
	}
	defer func() { _ = stats.Body.Close() }()
	var sample docker.StatsResponse
	if err := json.NewDecoder(stats.Body).Decode(&sample); err == nil {
		if usage := sample.MemoryStats.Usage; usage > peak.Load() {
			peak.Store(usage)
		}
	}
}

func (g *gvisorRuntime) logGVisor(t Turn, elapsed time.Duration, exit gvisorExit, peak int64, stderr string) {
	attrs := []any{"folder", t.Folder, "handle", t.Handle, "code", exit.code, "duration", elapsed, "timedOut", exit.timedOut, "sandboxSampledPeakKiB", peak}
	if exit.err != nil {
		slog.Error("gVisor runtime error", append(attrs, "err", exit.err)...)
	} else {
		slog.Info("guest exited", attrs...)
	}
	if t.Folder == "" {
		return
	}
	group, err := g.folders.GroupPath(t.Folder)
	if err != nil {
		slog.Warn("turn log folder", "folder", t.Folder, "err", err)
		return
	}
	logs := filepath.Join(group, "logs")
	writeLog(g.cfg.GroupsDir, filepath.Join(logs, "container-"+t.Handle+".log"), t, turnDiagnostics{
		duration: elapsed, code: exit.code, timedOut: exit.timedOut, confirmed: exit.confirmed && exit.err == nil,
		unconfirmedExit: "Docker or launcher exit was not confirmed",
		memory:          []turnMemory{{label: "sandboxSampledPeakKiB", kib: peak, unit: "KiB"}},
		stderr:          stderr,
	})
}

func (g *gvisorRuntime) emitGVisor(t Turn, action, outcome, message string, elapsed time.Duration, exit gvisorExit) {
	from := "unconfirmed"
	if exit.confirmed {
		from = "docker+launcher"
	}
	audit.Emit(context.Background(), audit.Event{
		Category: audit.CategoryAgent, Action: action, Actor: "system", Surface: audit.SurfaceGateway,
		Folder: t.Folder, Resource: "containers/" + t.Handle, Outcome: outcome, ErrorMsg: message, DurationMS: elapsed.Milliseconds(),
		ParamsSummary: map[string]any{"substrate": "gvisor", "timed_out": exit.timedOut, "exit_code": exit.code, "exit_source": from},
	})
}

func (g *gvisorRuntime) Kill(handle string) error {
	if len(handle) < 2 || !dockerName.MatchString(handle) || dockerID.MatchString(handle) {
		return errors.New("invalid Docker turn handle")
	}
	g.mu.Lock()
	run := g.live[handle]
	g.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), gvisorCleanupTimeout)
	defer cancel()
	if run != nil {
		run.cancel()
		run.mu.Lock()
		defer run.mu.Unlock()
		return g.reapRun(ctx, run)
	}
	record, err := g.loadRecord(handle)
	if os.IsNotExist(err) {
		item, err := g.inspectOwned(ctx, handle, handle)
		if errdefs.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		record = gvisorRecord{Instance: g.instance, Handle: handle, ID: item.ID}
	} else if err != nil {
		return err
	}
	return g.reap(ctx, record, nil)
}

func turnSocket(t Turn) string {
	for _, mt := range t.Mounts {
		if mt.Container == ipcMount {
			return groupfolder.IpcSocket(mt.Host)
		}
	}
	slog.Error("turn has no ipc mount; the agent's tool calls will have nowhere to go",
		"folder", t.Folder, "handle", t.Handle)
	return ""
}
