package runed

import (
	"bufio"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	docker "github.com/docker/docker/api/types/container"
	"github.com/docker/docker/client"
	"github.com/kronael/arizuko/container"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/safefs"
	"github.com/kronael/arizuko/substrate"
	"golang.org/x/sys/unix"
)

const (
	dockerHost        = "unix://" + dockerSocket
	dockerSocket      = "/var/run/docker.sock"
	dockerAPIVersion  = "1.41"
	gvisorRuntimeName = "runsc"
	gvisorImage       = "arizuko-ant:latest"
	gvisorSlots       = "gvisor-slots"
)

const runscBinDir = "/usr/bin"

//go:embed runsc-release-20261012.sha256
var runscReleaseManifest string

var gvisorProfile = substrate.Profile{
	Backend: substrate.GVisor, Persistence: substrate.MountedHome, Egress: substrate.EgressDomain,
}

// NewGVisorRuntime requires the qualified host runtime, then reconciles its state.
func NewGVisorRuntime(cfg *core.Config, folders *groupfolder.Resolver) (Runtime, substrate.Profile, error) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" || os.Geteuid() != 0 {
		return nil, substrate.Profile{}, fmt.Errorf("gVisor needs root on Linux x86-64")
	}
	if err := verifyRunscHost(); err != nil {
		return nil, substrate.Profile{}, err
	}
	if err := checkDockerSocket(dockerSocket); err != nil {
		return nil, substrate.Profile{}, err
	}
	engine, err := client.NewClientWithOpts(client.WithHost(dockerHost), client.WithVersion(dockerAPIVersion))
	if err != nil {
		return nil, substrate.Profile{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), gvisorCleanupTimeout)
	defer cancel()
	rt, err := openGVisor(ctx, engine, cfg, folders)
	if err == nil {
		probe, stopProbe := context.WithTimeout(context.Background(), gvisorCleanupTimeout)
		defer stopProbe()
		if probeErr := rt.probeStartup(probe); probeErr != nil {
			err = fmt.Errorf("gVisor startup probe: %w", probeErr)
		}
	}
	if err != nil {
		_ = engine.Close()
		return nil, substrate.Profile{}, err
	}
	return rt, gvisorProfile, nil
}

func openGVisor(ctx context.Context, engine *client.Client, cfg *core.Config, folders *groupfolder.Resolver) (*gvisorRuntime, error) {
	instance := os.Getenv("ARIZUKO_INSTANCE")
	if instance == "" || strings.TrimSpace(instance) != instance {
		return nil, fmt.Errorf("gVisor needs ARIZUKO_INSTANCE")
	}
	if !filepath.IsAbs(cfg.ProjectRoot) || !filepath.IsAbs(cfg.HostProjectRoot) {
		return nil, fmt.Errorf("gVisor needs absolute local and host data roots")
	}
	info, err := engine.Info(ctx)
	if err != nil {
		return nil, fmt.Errorf("docker info: %w", err)
	}
	spec, ok := info.Runtimes[gvisorRuntimeName]
	required := []string{"--directfs=false", "--overlay2=root:memory,size=64m", "--gvisor-marker-file=true"}
	if !ok || spec.Path != filepath.Join(runscBinDir, "runsc") || spec.Type != "" || len(spec.Options) != 0 ||
		!slices.Equal(sortedArgs(spec.Args), sortedArgs(required)) {
		return nil, fmt.Errorf("docker runsc registration does not match the qualified path and arguments")
	}
	if info.CgroupVersion != "2" || !info.MemoryLimit || !info.SwapLimit || !info.CPUCfsQuota || !info.PidsLimit {
		return nil, fmt.Errorf("docker does not offer cgroup v2 memory, swap, CPU and pids limits")
	}
	mem, err := parseTurnMemory(core.EnvOr(envGuestMem, guestMemDefault))
	if err != nil {
		return nil, err
	}
	cpus, err := gvisorCPUs()
	if err != nil {
		return nil, err
	}
	const reserve = 256 << 20
	if info.MemTotal <= reserve || mem > (info.MemTotal-reserve)/int64(maxAgents(cfg)) {
		return nil, fmt.Errorf("docker host memory does not fit %s for %d agents plus runed reserve", envGuestMem, maxAgents(cfg))
	}
	image, _, err := engine.ImageInspectWithRaw(ctx, gvisorImage)
	if err != nil {
		return nil, fmt.Errorf("inspect loaded %s: %w", gvisorImage, err)
	}
	if !strings.HasPrefix(image.ID, "sha256:") || !dockerID.MatchString(strings.TrimPrefix(image.ID, "sha256:")) {
		return nil, fmt.Errorf("loaded %s has no immutable image ID", gvisorImage)
	}
	records := filepath.Join(vmStateRoot(cfg), gvisorStateDir)
	slots := filepath.Join(cfg.ProjectRoot, gvisorSlots)
	if _, err := stateDirectory(records); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(records, 0o700); err != nil {
		return nil, err
	}
	if err := requireSharedSlots(slots); err != nil {
		return nil, err
	}
	rt := &gvisorRuntime{
		instance: instance, scratchUID: gvisorScratchUID, cfg: cfg, folders: folders, docker: engine, records: records, slots: slots,
		hostSlots: filepath.Join(cfg.HostProjectRoot, gvisorSlots), imageID: image.ID,
		memory: mem, cpus: int64(cpus) * 1_000_000_000, grace: 5 * time.Second, reapTimeout: gvisorCleanupTimeout, reapRetry: time.Minute, listMounts: stagingMounts,
		live: make(map[string]*gvisorRun),
	}
	if err := rt.reconcile(ctx); err != nil {
		return nil, err
	}
	return rt, nil
}

// reconcile sweeps leftovers and then requires the slots to hold no mount
// except those of a leftover still being reaped in the background.
func (g *gvisorRuntime) reconcile(ctx context.Context) error {
	if err := g.sweepGVisor(ctx); err != nil {
		return fmt.Errorf("reconcile gVisor turns: %w", err)
	}
	if _, err := stateDirectory(g.slots); err != nil {
		return fmt.Errorf("reconcile gVisor staging: %w", err)
	}
	mounts, err := g.listMounts(g.slots)
	if err != nil {
		return fmt.Errorf("reconcile gVisor staging: %w", err)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, mount := range mounts {
		if mount == g.slots {
			continue
		}
		handle, _, _ := strings.Cut(strings.TrimPrefix(mount, g.slots+"/"), "/")
		if !g.wedged[handle] {
			return fmt.Errorf("reconcile gVisor staging: unreconciled mount %s", mount)
		}
	}
	return nil
}

func gvisorCPUs() (int, error) {
	cpus, err := strconv.Atoi(core.EnvOr(envGuestSMP, "2"))
	if err != nil || cpus <= 0 || int64(cpus) > (1<<63-1)/1_000_000_000 {
		return 0, fmt.Errorf("invalid %s", envGuestSMP)
	}
	return cpus, nil
}

func sortedArgs(args []string) []string {
	copy := slices.Clone(args)
	slices.Sort(copy)
	return copy
}

func requireSharedSlots(path string) error {
	if err := checkSlotAncestors(path); err != nil {
		return err
	}
	b, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return err
	}
	for line := range strings.SplitSeq(string(b), "\n") {
		fields := strings.Fields(strings.SplitN(line, " - ", 2)[0])
		if len(fields) >= 7 && unescapeMountinfo(fields[4]) == path {
			for _, option := range fields[6:] {
				if strings.HasPrefix(option, "shared:") {
					return nil
				}
			}
		}
	}
	return fmt.Errorf("gVisor staging directory %s must be a shared mount", path)
}

func checkSlotAncestors(path string) error {
	for dir := filepath.Clean(path); ; dir = filepath.Dir(dir) {
		info, err := os.Lstat(dir)
		if err != nil {
			return err
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok || !info.IsDir() || st.Uid != 0 || info.Mode().Perm()&0o022 != 0 {
			return fmt.Errorf("unsafe gVisor staging directory %s: must be root-owned and not group- or world-writable", dir)
		}
		if dir == filepath.Dir(dir) {
			return nil
		}
	}
}

func checkDockerSocket(path string) error {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	uid, _ := container.RunUID()
	if !ok || fi.Mode()&os.ModeSocket == 0 || st.Uid != 0 || fi.Mode().Perm()&0o007 != 0 ||
		(int(st.Gid) == uid && fi.Mode().Perm()&0o070 != 0) {
		return fmt.Errorf("docker socket permits an untrusted UID or GID")
	}
	return nil
}

func verifyRunscHost() error {
	if err := verifyRunscRelease(runscBinDir, runscReleaseManifest, 0); err != nil {
		return fmt.Errorf("qualified runsc release-20261012.0: %w", err)
	}
	sidecars := filepath.Join(runscBinDir, "gvisor-bin")
	info, err := os.Lstat(sidecars)
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() || st.Uid != 0 || info.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("untrusted sidecar directory %s", sidecars)
	}
	for _, name := range []string{"runsc", "gvisor-bin"} {
		path := filepath.Join(runscBinDir, name)
		var fs unix.Statfs_t
		if err := unix.Statfs(path, &fs); err != nil {
			return fmt.Errorf("read-only runsc mount %s: %w", path, err)
		}
		if fs.Flags&unix.ST_RDONLY == 0 {
			return fmt.Errorf("runsc input %s is not mounted read-only", path)
		}
	}
	return nil
}

func verifyRunscRelease(dir, manifest string, uid uint32) error {
	pins := make(map[string]string)
	for line := range strings.SplitSeq(manifest, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 || !dockerID.MatchString(fields[0]) ||
			(fields[1] != "runsc" && fields[1] != "gvisor-bin/"+filepath.Base(fields[1])) ||
			fields[1] != filepath.Clean(fields[1]) || pins[fields[1]] != "" {
			return fmt.Errorf("invalid release checksum entry %q", line)
		}
		pins[fields[1]] = fields[0]
	}
	if pins["runsc"] == "" || len(pins) < 2 {
		return fmt.Errorf("no approved checksums for runsc and its sidecars")
	}
	for name, want := range pins {
		if err := checkRunscDigest(dir, name, want, uid); err != nil {
			return err
		}
	}
	sidecars, err := os.ReadDir(filepath.Join(dir, "gvisor-bin"))
	if err != nil {
		return err
	}
	for _, entry := range sidecars {
		if pins[filepath.Join("gvisor-bin", entry.Name())] == "" {
			return fmt.Errorf("unpinned gVisor sidecar %q", entry.Name())
		}
	}
	return nil
}

func checkRunscDigest(dir, name, want string, uid uint32) error {
	path := filepath.Join(dir, name)
	file, err := safefs.OpenFile(dir, path, unix.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer file.Close() //nolint:errcheck // read-only input
	info, err := file.Stat()
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uid || !info.Mode().IsRegular() || info.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 ||
		info.Mode().Perm()&0o022 != 0 || info.Mode().Perm()&0o111 == 0 {
		return fmt.Errorf("untrusted executable %s", name)
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return fmt.Errorf("read %s: %w", name, err)
	}
	if fmt.Sprintf("%x", hash.Sum(nil)) != want {
		return fmt.Errorf("%s checksum does not match the qualified build", name)
	}
	return nil
}

const gvisorProbeAgent = `#!/bin/sh
set -eu
exec python3 -c '
import errno, os, socket, sys
from pathlib import Path
assert os.getuid() == os.geteuid() == os.getgid() == os.getegid() == 1000
assert sys.stdin.buffer.read() == b"runed-preflight\n"
home = Path("/home/node")
inputs = Path("/run/arizuko-probe")
ro = inputs / "readonly"
assert ro.read_text() == "readonly"
try:
    ro.open("ab").close()
except OSError as err:
    assert err.errno == errno.EROFS, err
else:
    raise AssertionError("read-only bind allowed writes")
codex = Path(os.environ["CODEX_HOME"])
auth = codex / "auth.json"
assert auth.stat().st_mode & 0o777 == 0o600
assert auth.read_text() == "probe credential"
auth.write_text("updated")
for dir in (codex, Path(os.environ["CLAUDE_CONFIG_DIR"])):
    (dir / "preflight").touch(exist_ok=False)
created = home / "created"
with created.open("x") as f:
    f.write("runed-preflight\n")
assert created.read_text() == "runed-preflight\n"
with socket.create_connection(("127.0.0.1", 3128), timeout=3) as proxy:
    proxy.sendall(b"GET http://probe.invalid/ HTTP/1.1\r\nHost: probe.invalid\r\nConnection: close\r\n\r\n")
    assert proxy.makefile("rb").readline().split()[1] == b"403"
with socket.socket(socket.AF_UNIX) as mcp:
    mcp.settimeout(15)
    mcp.connect("/run/ipc/gated.sock")
    mcp.sendall(b"runed-preflight\n")
    assert mcp.makefile("rb").readline() == b"runed-preflight\n"
'
`

const gvisorProbeMessage = "runed-preflight\n"

func (g *gvisorRuntime) probeStartup(ctx context.Context) (err error) {
	if err := os.MkdirAll(g.cfg.IpcDir, 0o755); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(g.cfg.IpcDir, "gvisor-preflight-")
	if err != nil {
		return err
	}
	handle := "gvisor-preflight-" + randHex(12)
	run := &gvisorRun{record: gvisorRecord{Instance: g.instance, Handle: handle}}
	stderr := &lineBuffer{}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), gvisorCleanupTimeout)
		defer cancel()
		reapErr := g.reapRun(cleanup, run)
		err = errors.Join(err, reapErr)
		if reapErr == nil {
			removeProbeFiles(dir)
		}
		if reason := stderr.reason(); err != nil && reason != "" {
			err = fmt.Errorf("%w (%s)", err, reason)
		}
	}()

	uid, _ := container.RunUID()
	home := filepath.Join(dir, "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		return err
	}
	if err := os.Chown(home, uid, uid); err != nil {
		return err
	}
	auth, readonly, agent := filepath.Join(dir, "auth.json"), filepath.Join(dir, "readonly"), filepath.Join(dir, "probe")
	for _, f := range []struct {
		path, body string
		mode       os.FileMode
	}{
		{auth, "probe credential", 0o600},
		{readonly, "readonly", 0o666},
		{agent, gvisorProbeAgent, 0o755},
	} {
		if err := os.WriteFile(f.path, []byte(f.body), f.mode); err != nil {
			return err
		}
	}
	if err := os.Chmod(readonly, 0o666); err != nil {
		return err
	}
	if err := os.Chown(auth, uid, uid); err != nil {
		return err
	}
	socket := groupfolder.IpcSocket(dir)
	peer, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return err
	}
	defer peer.Close() //nolint:errcheck // listener is private to the probe
	if err := os.Chown(socket, uid, uid); err != nil {
		return err
	}
	if err := os.Chmod(socket, 0o600); err != nil {
		return err
	}
	turn := Turn{
		Handle: handle, Stdin: []byte(gvisorProbeMessage),
		Env: map[string]string{
			"ARIZUKO_AGENT": "arizuko-startup-probe", "CODEX_HOME": gvisorCodexDir, "CLAUDE_CONFIG_DIR": gvisorClaudeDir,
		},
		Mounts: []core.Mount{
			{Host: dir, Container: ipcMount},
			{Host: home, Container: "/home/node"},
			{Host: auth, Container: gvisorCodexDir + "/auth.json"},
			{Host: readonly, Container: "/run/arizuko-probe/readonly", RO: true},
			{Host: agent, Container: "/usr/local/bin/arizuko-startup-probe", RO: true},
		},
	}
	if err := g.launchGVisor(ctx, run, turn, stderr); err != nil {
		return err
	}
	conn, err := acceptProbeMCP(ctx, peer, uint32(uid))
	if err != nil {
		return err
	}
	defer conn.Close() //nolint:errcheck // bounded probe exchange
	if err := g.checkProbeContainer(ctx, run.record.ID, handle); err != nil {
		return err
	}
	if err := checkProbeWrite(dir, "auth.json", "updated", uid, 0o600); err != nil {
		return err
	}
	if err := checkProbeWrite(dir, "home/created", gvisorProbeMessage, uid, 0); err != nil {
		return err
	}
	if _, err := io.WriteString(conn, gvisorProbeMessage); err != nil {
		return fmt.Errorf("probe MCP reply: %w", err)
	}
	exit := g.awaitGVisor(ctx, run)
	if exit.err != nil {
		return exit.err
	}
	if !exit.confirmed || exit.code != 0 {
		return fmt.Errorf("probe agent did not confirm clean exit (code %d)", exit.code)
	}
	return nil
}

func removeProbeFiles(dir string) {
	for _, path := range []string{"home/created", "home", "auth.json", "readonly", "probe", ""} {
		path = filepath.Join(dir, path)
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			slog.Warn("inert gVisor probe input retained", "path", path, "err", err)
		}
	}
}

func acceptProbeMCP(ctx context.Context, listener *net.UnixListener, uid uint32) (*net.UnixConn, error) {
	deadline, ok := ctx.Deadline()
	if !ok {
		return nil, fmt.Errorf("probe requires a deadline")
	}
	if err := listener.SetDeadline(deadline); err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stop()
	for range 2 {
		conn, err := listener.AcceptUnix()
		if err != nil {
			return nil, fmt.Errorf("probe MCP relay: %w", err)
		}
		line, err := readProbeMCP(conn, deadline, uid)
		if line == gvisorProbeMessage && err == nil {
			return conn, nil
		}
		_ = conn.Close()
		if line != "" || !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("unexpected probe MCP exchange: %q (%v)", line, err)
		}
	}
	return nil, fmt.Errorf("probe MCP relay sent no challenge")
}

func readProbeMCP(conn *net.UnixConn, deadline time.Time, uid uint32) (string, error) {
	if err := conn.SetDeadline(deadline); err != nil {
		return "", err
	}
	raw, err := conn.SyscallConn()
	if err != nil {
		return "", err
	}
	var cred *unix.Ucred
	var sockErr error
	if err := raw.Control(func(fd uintptr) {
		cred, sockErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil {
		return "", err
	}
	if sockErr != nil || cred.Uid != uid || cred.Gid != uid {
		return "", fmt.Errorf("probe MCP peer is not the host run UID/GID %d (%v)", uid, sockErr)
	}
	return bufio.NewReader(io.LimitReader(conn, int64(len(gvisorProbeMessage)+1))).ReadString('\n')
}

func checkProbeWrite(root, name, want string, uid int, perm os.FileMode) error {
	file, err := safefs.OpenFile(root, filepath.Join(root, name), unix.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer file.Close() //nolint:errcheck // verified read-only probe file
	info, err := file.Stat()
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || int(st.Uid) != uid || int(st.Gid) != uid ||
		(perm != 0 && info.Mode().Perm() != perm) {
		return fmt.Errorf("probe write %s has unexpected host owner or mode", name)
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(len(want)+1)))
	if err != nil || string(data) != want {
		return fmt.Errorf("probe write %s did not reach its pinned source (%v)", name, err)
	}
	return nil
}

func (g *gvisorRuntime) checkProbeContainer(ctx context.Context, id, handle string) error {
	item, err := g.inspectOwned(ctx, id, handle)
	if err != nil {
		return err
	}
	if !item.State.Running || item.Image != g.imageID {
		return fmt.Errorf("probe container is not running the selected release image")
	}
	stats, err := g.docker.ContainerStatsOneShot(ctx, id)
	if err != nil {
		return fmt.Errorf("probe live cgroup stats: %w", err)
	}
	defer stats.Body.Close() //nolint:errcheck // read-only stats
	var sample docker.StatsResponse
	if err := json.NewDecoder(io.LimitReader(stats.Body, 1<<20)).Decode(&sample); err != nil {
		return fmt.Errorf("decode probe live cgroup stats: %w", err)
	}
	// runsc's stats report the Sentry's own limit, below the cgroup's (960946176
	// of a 1 GiB cgroup, a fixed cap above 1 GiB). Docker applies the cgroup.
	if item.HostConfig == nil || item.HostConfig.Memory != g.memory || item.HostConfig.MemorySwap != g.memory {
		return fmt.Errorf("probe container does not carry the %d byte memory and swap limit", g.memory)
	}
	if sample.MemoryStats.Usage == 0 || sample.MemoryStats.Limit == 0 || sample.MemoryStats.Limit > uint64(g.memory) {
		return fmt.Errorf("probe cgroup memory usage=%d limit=%d, expected live usage and a limit within %d",
			sample.MemoryStats.Usage, sample.MemoryStats.Limit, g.memory)
	}
	return nil
}

const (
	envGuestMem = "RUNED_GUEST_MEM"
	envGuestSMP = "RUNED_GUEST_SMP"
	envVMDir    = "RUNED_VM_DIR"
)

const guestMemDefault = "1G"

const gvisorStateDir = "gvisor"

func parseTurnMemory(mem string) (int64, error) {
	s := strings.TrimSpace(mem)
	if s == "" {
		return 0, fmt.Errorf("%s is empty", envGuestMem)
	}
	mult := int64(1) << 20
	switch s[len(s)-1] {
	case 'M', 'm':
		s = s[:len(s)-1]
	case 'G', 'g':
		s = s[:len(s)-1]
		mult = int64(1) << 30
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 || n > (1<<63-1)/mult {
		return 0, fmt.Errorf("%s=%q is not a memory size (e.g. 1G or 1024M)", envGuestMem, mem)
	}
	return n * mult, nil
}
