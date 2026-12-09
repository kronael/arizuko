package runed

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/docker/docker/errdefs"
	"github.com/kronael/arizuko/core"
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
		restart:   func(t *testing.T) Runtime { return newRuntime(t) },
		checkPins: func(t *testing.T) { checkContractHostPins(t, f.root) },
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
			if !item.State.Running || item.HostConfig == nil || item.HostConfig.NetworkMode != "none" ||
				item.HostConfig.Runtime != "runsc" || item.HostConfig.Memory != g.memory ||
				item.HostConfig.MemorySwap != g.memory || item.HostConfig.NanoCPUs != g.cpus ||
				item.HostConfig.PidsLimit == nil || *item.HostConfig.PidsLimit != 512 {
				t.Fatalf("Docker inspect did not confirm the requested sandbox and cgroup settings")
			}
			return contractResources{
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
