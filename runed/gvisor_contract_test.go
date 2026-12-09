package runed

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/docker/docker/errdefs"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/safefs"
)

func newContractGVisor(t *testing.T, f contractFixture) contractAdapter {
	t.Helper()
	data, host := os.Getenv("DATA_DIR"), os.Getenv("HOST_DATA_DIR")
	if data == "" || host == "" {
		t.Fatal("gVisor needs the scratch DATA_DIR and its HOST_DATA_DIR")
	}
	cfg := *f.cfg
	cfg.ProjectRoot, cfg.HostProjectRoot = data, host
	t.Setenv("ARIZUKO_INSTANCE", cfg.Name)
	t.Setenv(envVMDir, filepath.Join(f.root, "vms"))
	newRuntime := func(t *testing.T) *gvisorRuntime {
		t.Helper()
		rt, _, err := NewGVisorRuntime(&cfg, f.folders)
		if err != nil {
			t.Fatal(err)
		}
		return rt.(*gvisorRuntime)
	}
	g := newRuntime(t)
	return contractAdapter{
		name: "gvisor", memoryLabel: "sandboxSampledPeakKiB", profile: gvisorProfile, runtime: g,
		restart: func(t *testing.T) Runtime { return newRuntime(t) },
		checkPins: func(t *testing.T) {
			checkContractHostPins(t, f.root)
			checkGVisorPublishedPin(t, g, f.root)
		},
		observe: func(t *testing.T, handle string) contractResources {
			t.Helper()
			record, err := g.loadRecord(handle)
			if err != nil {
				t.Fatal(err)
			}
			item, err := g.inspectOwned(t.Context(), record.ID, handle)
			if err != nil {
				t.Fatal(err)
			}
			if !item.State.Running || item.State.Pid <= 1 {
				t.Fatal("Docker did not report a live Sentry PID")
			}
			relative, err := dockerTurnCgroup("/proc", item.State.Pid, record.ID)
			if err != nil {
				t.Fatal(err)
			}
			cgroup := filepath.Join(dockerContractRoot(t), "sys/fs/cgroup", relative)
			if err := verifyDockerCgroup(cgroup, "/proc", record.ID, item.State.Pid, g.memory, g.cpus); err != nil {
				t.Fatal(err)
			}
			var peak atomic.Uint64
			statsCtx, stopStats := context.WithTimeout(t.Context(), 5*time.Second)
			defer stopStats()
			g.readMemory(statsCtx, record.ID, &peak)
			if peak.Load() == 0 {
				t.Fatal("Docker stats did not report live cgroup memory usage")
			}
			return contractResources{
				oomEvents: func(t *testing.T) contractOOM {
					t.Helper()
					result, err := readContractOOM(filepath.Join(cgroup, "memory.events"))
					if err != nil {
						t.Fatal(err)
					}
					return result
				},
				lostLauncher: func(t *testing.T) {
					t.Helper()
					if err := g.docker.ContainerKill(t.Context(), record.ID, "KILL"); err != nil {
						t.Fatal(err)
					}
				},
				gone: func(t *testing.T) {
					t.Helper()
					if _, err := g.docker.ContainerInspect(t.Context(), record.ID); !errdefs.IsNotFound(err) {
						t.Errorf("container %s not confirmed absent: %v", record.ID, err)
					}
					noContractFile(t, g.records, handle+".json")
					noContractFile(t, g.stageDir(handle), tmpDirName)
					mounts, err := os.Open("/proc/self/mountinfo")
					if err != nil {
						t.Fatal(err)
					}
					defer func() { _ = mounts.Close() }()
					if left := mustReadMounts(t, mounts, g.stageDir(handle)); len(left) != 0 {
						t.Errorf("remaining stage mounts: %v", left)
					}
				},
			}
		},
		blockProxy: func(t *testing.T, pending bool) Runtime {
			t.Helper()
			path := filepath.Join(f.root, "launcher-occupied")
			program := `#!/usr/bin/env python3
import http.server, os
server = http.server.HTTPServer(("127.0.0.1",3128), type("Healthy",(http.server.SimpleHTTPRequestHandler,),{
    "do_GET": lambda self: (self.send_response(200), self.end_headers(), self.wfile.write(b"ok"))
}))
if os.fork() == 0:
    server.serve_forever()
os.execv("/usr/local/libexec/turn-init", ["/usr/local/libexec/turn-init"])
`
			if pending {
				path = filepath.Join(f.root, "launcher-pending")
				program = "#!/bin/sh\nexec sleep 30\n"
			}
			writeContractFile(t, path, []byte(program), 0o755)
			rt := &gvisorRuntime{
				instance: g.instance, cfg: g.cfg, folders: g.folders, docker: g.docker, records: g.records, slots: g.slots, hostSlots: g.hostSlots,
				imageID: g.imageID, memory: g.memory, cpus: g.cpus, grace: time.Second,
				live: make(map[string]*gvisorRun), launcher: "/usr/local/bin/contract-prelude",
			}
			return gvisorBlockedLauncher{runtime: rt, path: path}
		},
	}
}

type gvisorBlockedLauncher struct {
	runtime *gvisorRuntime
	path    string
}

func (r gvisorBlockedLauncher) Run(ctx context.Context, turn Turn) RunResult {
	turn.Mounts = append(append([]core.Mount(nil), turn.Mounts...), core.Mount{
		Host: r.path, Container: r.runtime.launcher, RO: true,
	})
	return r.runtime.Run(ctx, turn)
}
func (r gvisorBlockedLauncher) Kill(handle string) error { return r.runtime.Kill(handle) }

func runContractGVisorWorker(t *testing.T, path string) {
	t.Helper()
	var req contractWorkerRequest
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &req); err != nil {
		t.Fatal(err)
	}
	req.Config.ProjectRoot = os.Getenv("DATA_DIR")
	req.Config.HostProjectRoot = os.Getenv("HOST_DATA_DIR")
	rt, _, err := NewGVisorRuntime(&req.Config, resolverFor(&req.Config))
	if err != nil {
		t.Fatal(err)
	}
	got := rt.Run(t.Context(), req.Turn)
	t.Fatalf("orphan turn ended before its worker died: %+v", got)
}

func dockerContractRoot(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("/run/docker-host.pid")
	if err != nil {
		t.Fatalf("host Docker PID (runtime-contract-gvisor runner): %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 1 {
		t.Fatalf("invalid host Docker PID: %q", data)
	}
	proc := filepath.Join("/proc", strconv.Itoa(pid))
	name, err := os.ReadFile(filepath.Join(proc, "comm"))
	if err != nil || strings.TrimSpace(string(name)) != "dockerd" {
		t.Fatalf("host process %d is not dockerd: %q (%v)", pid, name, err)
	}
	return filepath.Join(proc, "root")
}

func checkGVisorPublishedPin(t *testing.T, g *gvisorRuntime, scratch string) {
	t.Helper()
	handle := "pin-" + randHex(8)
	stage := g.stageDir(handle)
	if err := os.Mkdir(stage, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := g.removeSlots(handle); err != nil {
			t.Error(err)
		}
	})
	src, err := os.MkdirTemp(scratch, "pinned-source-")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.stageSlot(stage, "0", core.Mount{Host: src, Container: "/contract-source"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(src, src+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(src, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := verifyPublishedPin(dockerContractRoot(t), filepath.Join(g.hostSlots, handle, "0"), want); err != nil {
		t.Fatal(err)
	}
}

func verifyPublishedPin(daemonRoot, hostPath string, want os.FileInfo) error {
	path := filepath.Join(daemonRoot, hostPath)
	fd, err := safefs.Pin(daemonRoot, path)
	if err != nil {
		return fmt.Errorf("pin Docker-visible slot %s: %w", hostPath, err)
	}
	defer func() { _ = fd.Close() }()
	actual, err := fd.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(want, actual) {
		return fmt.Errorf("Docker-visible slot %s differs from the pinned source", hostPath)
	}
	return nil
}

func TestGVisorPublishedPinRejectsDifferentInode(t *testing.T) {
	root := t.TempDir()
	stage := filepath.Join(root, "slot")
	if err := os.WriteFile(stage, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	want, err := os.Stat(stage)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyPublishedPin(root, "/slot", want); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(stage, stage+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stage, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := verifyPublishedPin(root, "/slot", want); err == nil {
		t.Fatal("accepted a different Docker-visible slot inode")
	}
}
