package runed

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/docker/docker/client"
	"github.com/kronael/arizuko/container"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/substrate"
)

const (
	dockerHost        = "unix://" + dockerSocket
	dockerSocket      = "/var/run/docker.sock"
	dockerAPIVersion  = "1.41"
	gvisorRuntimeName = "runsc"
	gvisorImage       = "arizuko-ant:latest"
	gvisorSlots       = "gvisor-slots"
)

var gvisorProfile = substrate.Profile{
	Backend: substrate.GVisor, Persistence: substrate.MountedHome, Egress: substrate.EgressDomain,
}

// NewGVisorRuntime prepares the unselected OCI runtime and reconciles its own
// state. Operator selection and full host qualification are separate.
func NewGVisorRuntime(cfg *core.Config, folders *groupfolder.Resolver) (Runtime, substrate.Profile, error) {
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
	if !ok || spec.Path != "/usr/bin/runsc" || !slices.Equal(sortedArgs(spec.Args), sortedArgs(required)) {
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
