package runed

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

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
	if !ok || spec.Path != filepath.Join(runscBinDir, "runsc") || !slices.Equal(sortedArgs(spec.Args), sortedArgs(required)) {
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
		instance: instance, cfg: cfg, folders: folders, docker: engine, records: records, slots: slots,
		hostSlots: filepath.Join(cfg.HostProjectRoot, gvisorSlots), imageID: image.ID,
		memory: mem, cpus: int64(cpus) * 1_000_000_000, grace: 5 * time.Second,
		live: make(map[string]*gvisorRun),
	}
	if err := rt.sweepGVisor(ctx); err != nil {
		return nil, fmt.Errorf("reconcile gVisor turns: %w", err)
	}
	if err := requireInertState(slots, ""); err != nil {
		return nil, fmt.Errorf("reconcile gVisor staging: %w", err)
	}
	return rt, nil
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
	if !ok || st.Uid != uid || !info.Mode().IsRegular() || info.Mode().Perm()&0o022 != 0 || info.Mode().Perm()&0o111 == 0 {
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
