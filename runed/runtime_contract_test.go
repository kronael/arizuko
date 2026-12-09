package runed

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/container"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/ipc"
	"github.com/kronael/arizuko/routd"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/runed/runstore"
	"github.com/kronael/arizuko/safefs"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/substrate"
)

//go:embed testdata/runtime-contract-agent.sh
var contractAgent []byte

const (
	contractOptIn  = "ARIZUKO_RUNTIME_CONTRACT"
	contractWorker = "ARIZUKO_RUNTIME_CONTRACT_WORKER"
	contractFolder = "contract"
	contractSecret = "contract-only-secret-7538"
)

type contractAdapter struct {
	name        string
	memoryLabel string
	runtime     Runtime
	profile     substrate.Profile
	restart     func(*testing.T) Runtime
	observe     func(*testing.T, string) contractResources
	blockProxy  func(*testing.T, bool) Runtime
	checkPins   func(*testing.T)
}

type contractResources struct {
	oomEvents    func(*testing.T) contractOOM
	address      string
	lostLauncher func(*testing.T)
	gone         func(*testing.T)
}

type contractTurn struct {
	turn   Turn
	home   string
	socket string
}

type contractFixture struct {
	root     string
	cfg      *core.Config
	folders  *groupfolder.Resolver
	agent    string
	address  string
	address6 string
	port     string
	gvisor   bool
}

func TestRuntimeContract(t *testing.T) {
	if testing.Short() || os.Getenv(contractOptIn) != "1" {
		t.Skip("set " + contractOptIn + "=1 on an isolated runner")
	}
	t.Run("qemu", func(t *testing.T) {
		t.Setenv(substrate.SelectionEnv, "qemu")
		if worker := os.Getenv(contractWorker); worker != "" {
			runContractQemuWorker(t, worker)
			return
		}
		fixture := newContractFixture(t)
		checkRuntimeContract(t, fixture, newContractQemu(t, fixture))
	})
	t.Run("gvisor", func(t *testing.T) {
		t.Setenv(substrate.SelectionEnv, "gvisor")
		if worker := os.Getenv(contractWorker); worker != "" {
			runContractGVisorWorker(t, worker)
			return
		}
		fixture := newContractFixture(t)
		fixture.gvisor = true
		checkRuntimeContract(t, fixture, newContractGVisor(t, fixture))
	})
}

func newContractFixture(t *testing.T) contractFixture {
	t.Helper()
	dataDir := os.Getenv("DATA_DIR")
	if dataDir == "" {
		t.Fatal("DATA_DIR must be a writable scratch mount")
	}
	root, err := os.MkdirTemp(dataDir, "runtime-contract-")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := &core.Config{
		Name: "runtime-contract-" + randHex(8), ProjectRoot: root, HostAppDir: root,
		GroupsDir: filepath.Join(root, "groups"), IpcDir: filepath.Join(root, "ipc"),
		WebDir: filepath.Join(root, "web"), MaxAgents: 2, Timezone: "UTC",
	}
	initializeRenderCore(t, cfg)
	agent := filepath.Join(root, "runtime-contract-agent")
	writeContractFile(t, agent, contractAgent, 0o755)
	address, err := turnProofAddress()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp4", net.JoinHostPort(address, "0"))
	if err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "contract fixture")
	})}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	address6 := os.Getenv("CONTRACT_CONTROL_IPV6")
	if ip := net.ParseIP(address6); ip == nil || ip.To4() != nil || ip.IsLoopback() || !ip.IsGlobalUnicast() {
		t.Fatal("CONTRACT_CONTROL_IPV6 must name the runner's non-loopback IPv6 control address")
	}
	endpoint6 := net.JoinHostPort(address6, port)
	listener6, err := net.Listen("tcp6", endpoint6)
	if err != nil {
		t.Fatalf("bind live IPv6 control: %v", err)
	}
	go func() { _ = server.Serve(listener6) }()
	control, err := net.DialTimeout("tcp6", endpoint6, time.Second)
	if err != nil {
		t.Fatalf("reach live IPv6 control from the runner: %v", err)
	}
	_ = control.Close()
	udp, err := net.ListenPacket("udp4", net.JoinHostPort(address, port))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = udp.Close() })
	go func() {
		var buf [1024]byte
		for {
			n, peer, err := udp.ReadFrom(buf[:])
			if err != nil {
				return
			}
			if n >= 12 {
				buf[2], buf[3] = 0x81, 0x83
				_, _ = udp.WriteTo(buf[:n], peer)
			}
		}
	}()
	for _, name := range []string{"contract-http", "contract-private", "contract-gateway"} {
		ips, err := net.LookupIP(name)
		if err != nil || !containsContractIP(ips, address) {
			t.Fatalf("%s must resolve to the fixture %s (got %v, %v)", name, address, ips, err)
		}
	}
	cfg.ModelGatewayURL = "http://contract-gateway:" + port
	return contractFixture{root: root, cfg: cfg, folders: resolverFor(cfg), agent: agent, address: address, address6: address6, port: port}
}

func containsContractIP(ips []net.IP, address string) bool {
	for _, ip := range ips {
		if ip.String() == address {
			return true
		}
	}
	return false
}

func (f contractFixture) turn(t *testing.T, mode string) contractTurn {
	t.Helper()
	handle := "contract-" + randHex(8)
	home := filepath.Join(f.cfg.GroupsDir, contractFolder, handle)
	source := filepath.Join(f.root, "fixtures", handle)
	ipcDir := filepath.Join(f.cfg.IpcDir, handle)
	for _, dir := range []string{home, filepath.Join(home, "nested"), source, filepath.Join(source, "dir"), ipcDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	uid, _ := container.RunUID()
	for _, dir := range []string{home, filepath.Join(home, "nested")} {
		if err := os.Chown(dir, uid, uid); err != nil {
			t.Fatal(err)
		}
	}
	for path, body := range map[string]string{"file": "nested file", "dir/marker": "nested directory"} {
		target := filepath.Join(source, path)
		writeContractFile(t, target, []byte(body), 0o666)
		if err := os.Chmod(target, 0o666); err != nil {
			t.Fatal(err)
		}
	}
	auth := filepath.Join(source, "auth.json")
	writeContractFile(t, auth, []byte("contract credential"), 0o600)
	if err := os.Chown(auth, uid, uid); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(home, ".codex"), 0o755); err != nil {
		t.Fatal(err)
	}
	socket := groupfolder.IpcSocket(ipcDir)
	if mode != "allowed" && mode != "wildcard" {
		stop, err := ipc.ServeMCP(socket, ipc.RoutdFns{}, ipc.StoreFns{}, contractFolder, false, uid, "folder:"+contractFolder)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(stop)
	}
	nested, codex := "/home/node/nested", "/home/node/.codex"
	if f.gvisor {
		nested, codex = "/run/arizuko-contract/nested", gvisorCodexDir
	}
	return contractTurn{Turn{
		Handle: handle, Folder: contractFolder, Stdin: []byte("opaque\x00turn\xff\nlast"),
		Env: map[string]string{
			"ARIZUKO_AGENT": "runtime-contract-agent", "CONTRACT_MODE": mode,
			"CONTRACT_CONTROL_IPV6": f.address6,
			"CONTRACT_NESTED":       nested,
			"CODEX_HOME":            codex,
			"CONTRACT_CPUS":         core.EnvOr(envGuestSMP, "2"),
			"CONTRACT_ENV":          "spaces and unicode λ\n", "CONTRACT_IP": f.address, "CONTRACT_PORT": f.port,
		},
		Egress: []string{"contract-http"},
		Mounts: []core.Mount{
			{Host: home, Container: "/home/node"},
			{Host: filepath.Join(source, "file"), Container: nested + "/file", RO: true},
			{Host: filepath.Join(source, "dir"), Container: nested + "/dir", RO: true},
			{Host: f.agent, Container: "/usr/local/bin/runtime-contract-agent", RO: true},
			{Host: ipcDir, Container: ipcMount},
			{Host: auth, Container: codex + "/auth.json"},
		},
	}, home, socket}
}

func writeContractFile(t *testing.T, path string, body []byte, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, body, mode); err != nil {
		t.Fatal(err)
	}
}

func newContractQemu(t *testing.T, f contractFixture) contractAdapter {
	t.Helper()
	for _, key := range []string{envKernelDir, envRootfsDir, envCIDBase, envVsockBase, envTapSubnet} {
		if os.Getenv(key) == "" {
			t.Fatalf("%s is required on the isolated QEMU runner", key)
		}
	}
	if help, err := exec.Command("egress", "--help").CombinedOutput(); err != nil || !bytes.Contains(help, []byte("health-token")) {
		t.Fatalf("release image must include egress with --health-token: %v", err)
	}
	t.Setenv(envVMDir, filepath.Join(f.root, "vms"))
	newRuntime := func(t *testing.T) (Runtime, substrate.Profile) {
		t.Helper()
		rt, profile, err := NewRuntime(f.cfg, f.folders)
		if err != nil {
			t.Fatal(err)
		}
		return rt, profile
	}
	rt, profile := newRuntime(t)
	q := rt.(*qemuRuntime)
	return contractAdapter{
		name: "qemu", memoryLabel: "Host memory (PSS)", runtime: rt, profile: profile,
		restart: func(t *testing.T) Runtime { rt, _ := newRuntime(t); return rt },
		observe: func(t *testing.T, handle string) contractResources {
			t.Helper()
			dir, err := vmDir(q.paths.VMRoot, handle)
			if err != nil {
				t.Fatal(err)
			}
			rec, err := loadVMRecord(dir)
			if err != nil {
				t.Fatal(err)
			}
			for _, jump := range tapJumps(rec) {
				if err := exec.Command(q.paths.Firewall, append([]string{"-C", jump[0]}, jump[1:]...)...).Run(); err != nil {
					t.Fatalf("QEMU filter jump %v: %v", jump[0], err)
				}
			}
			return contractResources{
				address: net.JoinHostPort(rec.GuestIP, strconv.Itoa(rec.ProxyPort)),
				lostLauncher: func(t *testing.T) {
					if err := syscall.Kill(rec.QemuPid, syscall.SIGKILL); err != nil {
						t.Fatal(err)
					}
				},
				gone: func(t *testing.T) {
					t.Helper()
					for _, pid := range append([]int{rec.QemuPid, rec.BridgePid, rec.EgressPid}, rec.VirtiofsdPids...) {
						if pid > 0 && !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
							t.Errorf("turn %s still has pid %d", handle, pid)
						}
					}
					if _, err := net.InterfaceByName(rec.Tap); err == nil {
						t.Errorf("turn %s still has tap %s", handle, rec.Tap)
					}
					if err := exec.Command(q.paths.Firewall, "-S", rec.Tap).Run(); err == nil {
						t.Errorf("turn %s still has firewall chain %s", handle, rec.Tap)
					}
					for _, port := range []uint32{rec.CtlPort, rec.McpPort} {
						fd, err := vsockListen(port)
						if err != nil {
							t.Errorf("turn %s still has vsock port %d: %v", handle, port, err)
						} else {
							_ = fd.Close()
						}
					}
					assertContractReaped(t, dir)
				},
			}
		},
		blockProxy: func(t *testing.T, pending bool) Runtime {
			t.Helper()
			if pending {
				binary := filepath.Join(f.root, "pending-egress")
				writeContractFile(t, binary, []byte("#!/bin/sh\nexec sleep 30\n"), 0o755)
				paths := q.paths
				paths.Egress = binary
				return &qemuRuntime{cfg: q.cfg, folders: q.folders, paths: paths, procs: hostProcs{}}
			}
			listener, err := net.Listen("tcp4", net.JoinHostPort("0.0.0.0", strconv.Itoa(q.paths.ProxyPort)))
			if err != nil {
				t.Fatal(err)
			}
			server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, `{"status":"ok"}`)
			})}
			go func() { _ = server.Serve(listener) }()
			t.Cleanup(func() { _ = server.Close() })
			return q
		},
		checkPins: func(t *testing.T) { checkContractHostPins(t, f.root) },
	}
}

func assertContractReaped(t *testing.T, dir string) {
	t.Helper()
	mountInfo, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		t.Fatal(err)
	}
	defer mountInfo.Close()
	if left := mustReadMounts(t, mountInfo, dir); len(left) != 0 {
		t.Errorf("mounts remain under %s: %v", dir, left)
	}
	if _, err := os.Stat(filepath.Join(dir, vmRecordName)); !os.IsNotExist(err) {
		t.Errorf("slot record remains under %s: %v", dir, err)
	}
	noContractFile(t, dir, tmpDirName)
}

func checkContractHostPins(t *testing.T, root string) {
	t.Helper()
	parent, err := os.MkdirTemp(root, "pins-")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"source", "target"} {
		if err := os.Mkdir(filepath.Join(parent, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeContractFile(t, filepath.Join(parent, "source", "marker"), []byte("pinned"), 0o644)
	src, err := pinMountSource([]string{parent}, filepath.Join(parent, "source"))
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	dst, err := safefs.Pin(parent, filepath.Join(parent, "target"))
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	for _, name := range []string{"source", "target"} {
		path := filepath.Join(parent, name)
		if err := os.Rename(path, path+"-old"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := bindPinnedMount(src, dst, 0); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := unmountStagedMounts(parent); err != nil {
			t.Error(err)
		}
	}()
	wantContractFile(t, parent, "target-old/marker", []byte("pinned"))
	noContractFile(t, parent, "target/marker")
}

func checkRuntimeContract(t *testing.T, f contractFixture, adapter contractAdapter) {
	t.Helper()
	routed, err := routd.OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = routed.Close() })
	db := openTestDB(t)
	audit.Init(db.obj, f.cfg.Name)
	t.Cleanup(func() { audit.Init(nil, "") })
	t.Run("delivery", func(t *testing.T) {
		allowed, denied := f.turn(t, "allowed"), f.turn(t, "wildcard")
		denied.turn.Egress = []string{"*"}
		if err := acl.PutACLRow(routed.Store, core.ACLRow{
			Principal: "user:contract-allow", Scope: contractFolder, Action: "mcp:pin_message", Effect: "allow",
		}); err != nil {
			t.Fatal(err)
		}
		bindContractMCP(t, routed, allowed, "topic-allow", "user:contract-allow")
		bindContractMCP(t, routed, denied, "topic-deny", "user:contract-deny")
		assertContractPeerGate(t, allowed.socket)
		staged, err := net.Listen("unix", filepath.Join(allowed.home, "staged.sock"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = staged.Close() })
		if err := os.Chmod(staged.Addr().String(), 0o666); err != nil {
			t.Fatal(err)
		}
		first := startContractTurn(t, t.Context(), adapter.runtime, allowed.turn)
		first.ready(t, allowed.home)
		second := startContractTurn(t, t.Context(), adapter.runtime, denied.turn)
		second.ready(t, denied.home)
		cleanFirst := adapter.observe(t, allowed.turn.Handle)
		cleanSecond := adapter.observe(t, denied.turn.Handle)
		for _, turn := range []contractTurn{allowed, denied} {
			writeContractFile(t, filepath.Join(turn.home, "mcp-go"), nil, 0o644)
		}
		requireContractResult(t, first.wait(t), runedv1.OutcomeOK, false, "")
		requireContractResult(t, second.wait(t), runedv1.OutcomeOK, false, "")
		cleanFirst.gone(t)
		cleanSecond.gone(t)
		for _, turn := range []contractTurn{allowed, denied} {
			wantContractFile(t, turn.home, "input", turn.turn.Stdin)
			wantContractFile(t, turn.home, "env", []byte(turn.turn.Env["CONTRACT_ENV"]))
			wantContractFile(t, turn.home, "persistent", []byte("guest write"))
			wantContractFile(t, filepath.Join(f.root, "fixtures", turn.turn.Handle), "auth.json", []byte("updated credential"))
			info, err := os.Stat(filepath.Join(turn.home, "persistent"))
			if err != nil {
				t.Fatal(err)
			}
			uid, _ := container.RunUID()
			st := info.Sys().(*syscall.Stat_t)
			if int(st.Uid) != uid || int(st.Gid) != uid {
				t.Errorf("persistent owner %d:%d, want %d:%d", st.Uid, st.Gid, uid, uid)
			}
		}
		if got := readContractFile(t, allowed.home, "reply"); !bytes.Contains(got, []byte(`"text":"ok"`)) {
			t.Errorf("allowed topic reply: %s", got)
		}
		if got := readContractFile(t, denied.home, "reply"); !bytes.Contains(got, []byte("pin_message: not permitted")) {
			t.Errorf("denied topic reply: %s", got)
		}
		next := allowed.turn
		next.Handle = "contract-" + randHex(8)
		next.Env = maps.Clone(next.Env)
		next.Env["CONTRACT_MODE"] = "scratch"
		requireContractResult(t, startContractTurn(t, t.Context(), adapter.runtime, next).wait(t), runedv1.OutcomeOK, false, "")
		rows, err := audit.Query(t.Context(), db.obj, audit.Filter{Folder: contractFolder, Category: audit.CategoryAgent})
		if err != nil {
			t.Fatal(err)
		}
		for _, turn := range []contractTurn{allowed, denied} {
			assertContractAudit(t, rows, turn.turn.Handle, string(adapter.profile.Backend))
		}
	})
	t.Run("mounts", func(t *testing.T) {
		adapter.checkPins(t)
		for _, side := range []string{"source", "target"} {
			t.Run(side+"-symlink", func(t *testing.T) {
				turn := f.turn(t, "scratch")
				target := filepath.Join(turn.home, "nested", "file")
				want := "symbolic link"
				if side == "source" {
					target = filepath.Join(turn.home, "linked")
					turn.turn.Mounts[1].Host = target
				} else if f.gvisor {
					turn.turn.Mounts[1].Container = "/home/node/nested/file"
					want = "is nested under"
				}
				if err := os.Symlink(f.agent, target); err != nil {
					t.Fatal(err)
				}
				got := startContractTurn(t, t.Context(), adapter.runtime, turn.turn).wait(t)
				requireContractResult(t, got, runedv1.OutcomeError, false, want)
				noContractFile(t, turn.home, "started")
			})
		}
	})
	t.Run("proxy-readiness", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			pending bool
			err     string
		}{
			{"occupied", false, "not ready"},
			{"deadline", true, "context deadline exceeded"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rt := adapter.blockProxy(t, tc.pending)
				turn := f.turn(t, "scratch")
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				got := startContractTurn(t, ctx, rt, turn.turn).wait(t)
				requireContractResult(t, got, runedv1.OutcomeError, tc.pending, tc.err)
				if !strings.Contains(got.Error, "not ready") {
					t.Errorf("did not fail during proxy readiness: %v", got)
				}
				noContractFile(t, turn.home, "started")
			})
		}
	})
	t.Run("isolated-peers", func(t *testing.T) {
		peer, probe := f.turn(t, "hold"), f.turn(t, "peer")
		peer.turn.Env["CONTRACT_PEER_LISTEN"] = "1"
		p := startContractTurn(t, t.Context(), adapter.runtime, peer.turn)
		p.ready(t, peer.home)
		live := adapter.observe(t, peer.turn.Handle)
		q := startContractTurn(t, t.Context(), adapter.runtime, probe.turn)
		q.ready(t, probe.home)
		peerAddress := live.address
		if peerAddress == "" {
			peerAddress = string(readContractFile(t, peer.home, "peer-listen"))
		}
		writeContractFile(t, filepath.Join(probe.home, "peer"), []byte(peerAddress), 0o644)
		q.marker(t, probe.home, "isolated")
		writeContractFile(t, filepath.Join(probe.home, "finish"), nil, 0o644)
		writeContractFile(t, filepath.Join(peer.home, "finish"), nil, 0o644)
		requireContractResult(t, q.wait(t), runedv1.OutcomeOK, false, "")
		requireContractResult(t, p.wait(t), runedv1.OutcomeOK, false, "")
		live.gone(t)
	})
	t.Run("manager-kill", func(t *testing.T) {
		checkContractManagerKill(t, f, adapter, db)
	})
	t.Run("exit", func(t *testing.T) {
		for _, tc := range []struct {
			mode     string
			outcome  string
			terminal bool
			err      string
		}{
			{"error", runedv1.OutcomeError, false, "code 7"},
			{"terminal", runedv1.OutcomeError, true, "code 78"},
			{"oom", runedv1.OutcomeOK, false, ""},
			{"log", runedv1.OutcomeError, false, "contract log tail"},
		} {
			t.Run(tc.mode, func(t *testing.T) {
				turn := f.turn(t, tc.mode)
				if tc.mode == "log" {
					turn.turn.Stdin = []byte(`{"prompt":"contract log","secrets":{"TEST":"` + contractSecret + `"}}`)
				}
				run := startContractTurn(t, t.Context(), adapter.runtime, turn.turn)
				if tc.mode == "oom" {
					run.ready(t, turn.home)
					resources := adapter.observe(t, turn.turn.Handle)
					var before contractOOM
					if resources.oomEvents != nil {
						before = resources.oomEvents(t)
					}
					writeContractFile(t, filepath.Join(turn.home, "oom-go"), nil, 0o644)
					run.marker(t, turn.home, "oom")
					if resources.oomEvents != nil {
						after := resources.oomEvents(t)
						if after.oom <= before.oom || after.kill <= before.kill {
							t.Fatalf("no cgroup OOM kill during the tool run: before %+v, after %+v", before, after)
						}
					}
					writeContractFile(t, filepath.Join(turn.home, "finish"), nil, 0o644)
				}
				requireContractResult(t, run.wait(t), tc.outcome, tc.terminal, tc.err)
				switch tc.mode {
				case "oom":
					wantContractFile(t, turn.home, "oom", []byte("tool killed by OOM; harness survived"))
				case "log":
					entries, err := filepath.Glob(filepath.Join(f.cfg.GroupsDir, contractFolder, "logs", "container-*.log"))
					if err != nil {
						t.Fatal(err)
					}
					var found bool
					for _, path := range entries {
						b, err := os.ReadFile(path)
						if err != nil {
							t.Fatal(err)
						}
						if !bytes.Contains(b, []byte("Container: "+turn.turn.Handle+"\n")) {
							continue
						}
						found = true
						if bytes.Contains(b, []byte(contractSecret)) || !bytes.Contains(b, []byte("dropped")) ||
							len(b) > maxOutputSize+4096 || !bytes.Contains(b, []byte(adapter.memoryLabel+":")) {
							t.Errorf("unexpected capped/redacted log for %s (%d bytes)", turn.turn.Handle, len(b))
						}
					}
					if !found {
						t.Error("turn log missing")
					}
				}
			})
		}
		t.Run("missing-completion", func(t *testing.T) {
			turn := f.turn(t, "hold")
			run := startContractTurn(t, t.Context(), adapter.runtime, turn.turn)
			run.ready(t, turn.home)
			resources := adapter.observe(t, turn.turn.Handle)
			resources.lostLauncher(t)
			requireContractResult(t, run.wait(t), runedv1.OutcomeError, false, "")
			resources.gone(t)
		})
		t.Run("deadline", func(t *testing.T) {
			turn := f.turn(t, "grace")
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			run := startContractTurn(t, ctx, adapter.runtime, turn.turn)
			run.ready(t, turn.home)
			resources := adapter.observe(t, turn.turn.Handle)
			requireContractResult(t, run.wait(t), runedv1.OutcomeError, true, "timed out")
			wantContractFile(t, turn.home, "terminated", nil)
			resources.gone(t)
		})
	})
	t.Run("restart-reaps", func(t *testing.T) {
		checkContractRestart(t, f, adapter)
	})
}

func assertContractAudit(t *testing.T, rows []audit.Row, handle, backend string) {
	t.Helper()
	for _, row := range rows {
		if row.Resource != "containers/"+handle || row.Action != "container.exit" {
			continue
		}
		var fields map[string]any
		if err := json.Unmarshal([]byte(row.ParamsSummary), &fields); err != nil || fields["substrate"] != backend {
			t.Errorf("exit substrate for %s: %v (%v)", handle, fields, err)
		}
		return
	}
	t.Errorf("exit audit missing for %s", handle)
}

func bindContractMCP(t *testing.T, db *routd.DB, turn contractTurn, topic, sender string) {
	t.Helper()
	uid, _ := container.RunUID()
	stop, err := ipc.ServeMCP(turn.socket, ipc.RoutdFns{
		Pin: func(jid, target string) error {
			if jid != "web:contract" || target != "fixture" {
				return errors.New("unexpected fixture target")
			}
			return nil
		},
	}, ipc.StoreFns{
		CurrentTopic: topic, CurrentTriggerSender: sender,
		Authorize: func(folder, action string, params map[string]string) bool {
			return db.AuthorizeTurn(sender, contractFolder, folder, action, params)
		},
	}, contractFolder, false, uid, "folder:"+contractFolder)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
}

type contractPeerLog struct {
	slog.Handler
	refused *atomic.Bool
}

func (h contractPeerLog) Handle(ctx context.Context, r slog.Record) error {
	if strings.HasPrefix(r.Message, "mcp peer uid mismatch") {
		h.refused.Store(true)
	}
	return h.Handler.Handle(ctx, r)
}

func assertContractPeerGate(t *testing.T, socket string) {
	t.Helper()
	var refused atomic.Bool
	logger := slog.Default()
	slog.SetDefault(slog.New(contractPeerLog{logger.Handler(), &refused}))
	defer slog.SetDefault(logger)
	conn, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatalf("wrong-UID peer must reach the socket: %v", err)
	}
	defer conn.Close()
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var b [1]byte
	n, err := conn.Read(b[:])
	if n != 0 || err == nil || !refused.Load() {
		t.Fatalf("wrong-UID peer was not rejected by SO_PEERCRED: read=%d error=%v logged=%v", n, err, refused.Load())
	}
}

type contractRun struct {
	done   chan struct{}
	result RunResult
}

func startContractTurn(t *testing.T, ctx context.Context, runtime Runtime, turn Turn) *contractRun {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	run := &contractRun{done: make(chan struct{})}
	go func() {
		defer close(run.done)
		run.result = runtime.Run(ctx, turn)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-run.done:
		case <-time.After(15 * time.Second):
			if err := runtime.Kill(turn.Handle); err != nil {
				t.Errorf("cleanup turn %s: %v", turn.Handle, err)
			}
		}
	})
	return run
}

func (r *contractRun) wait(t *testing.T) RunResult {
	t.Helper()
	select {
	case <-r.done:
		return r.result
	case <-time.After(75 * time.Second):
		t.Fatal("turn did not finish")
		return RunResult{}
	}
}

func (r *contractRun) ready(t *testing.T, dir string) {
	t.Helper()
	r.marker(t, dir, "ready")
}

func (r *contractRun) marker(t *testing.T, dir, name string) {
	t.Helper()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(45 * time.Second)
	defer deadline.Stop()
	for {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return
		}
		select {
		case <-r.done:
			t.Fatalf("turn ended before %s: %+v", name, r.result)
		case <-deadline.C:
			t.Fatalf("turn did not write marker %s", name)
		case <-ticker.C:
		}
	}
}

func requireContractResult(t *testing.T, got RunResult, outcome string, terminal bool, msg string) {
	t.Helper()
	if got.Outcome != outcome || got.Terminal != terminal || !strings.Contains(got.Error, msg) {
		t.Fatalf("result = %+v, want outcome=%s terminal=%v message=%q", got, outcome, terminal, msg)
	}
}

func readContractFile(t *testing.T, dir, name string) []byte {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func wantContractFile(t *testing.T, dir, name string, want []byte) {
	t.Helper()
	if got := readContractFile(t, dir, name); !bytes.Equal(got, want) {
		t.Errorf("%s = %q, want %q", name, got, want)
	}
}

func noContractFile(t *testing.T, dir, name string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
		t.Errorf("%s exists or is inaccessible: %v", name, err)
	}
}

type contractManagerRuntime struct {
	Runtime
	starts  atomic.Int32
	fixture *Turn
}

func (r *contractManagerRuntime) Run(ctx context.Context, turn Turn) RunResult {
	r.starts.Add(1)
	if r.fixture != nil {
		handle := turn.Handle
		turn = *r.fixture
		turn.Handle = handle
	}
	return r.Runtime.Run(ctx, turn)
}

func checkContractManagerKill(t *testing.T, f contractFixture, adapter contractAdapter, db *DB) {
	t.Helper()
	cfg := ManagerConfig{Cfg: f.cfg, Folders: f.folders, RunTTL: time.Minute}
	req := runedv1.RunRequest{Folder: contractFolder, Packages: []string{"core"}, ModelGatewayKey: "test"}
	t.Run("before-runtime", func(t *testing.T) {
		store := &pausedStartStore{started: make(chan struct{}), resume: make(chan struct{})}
		rt := &contractManagerRuntime{Runtime: adapter.runtime}
		mgr := NewManager(OpenOver(store), rt, cfg)
		c, _, ok, err := mgr.admit(t.Context(), req, runstore.KindAgent)
		if err != nil || !ok {
			t.Fatalf("admit: ok=%v err=%v", ok, err)
		}
		done := make(chan runedv1.RunOutcome, 1)
		go func() { done <- mgr.spawn(req, c, runstore.KindAgent) }()
		select {
		case <-store.started:
		case <-time.After(10 * time.Second):
			t.Fatal("run did not reach post-StartSpawn barrier")
		}
		err = mgr.Kill(t.Context(), c.runID)
		close(store.resume)
		if out := <-done; err != nil || out != (runedv1.RunOutcome{RunID: c.runID}) || rt.starts.Load() != 0 {
			t.Fatalf("kill=%v, outcome=%+v, runtime starts=%d", err, out, rt.starts.Load())
		}
		row, err := mgr.db.SpawnByRunID(t.Context(), c.runID)
		if err != nil || row.State != "killed" || row.Outcome != "" {
			t.Fatalf("killed row = %+v, %v", row, err)
		}
	})
	t.Run("after-launch", func(t *testing.T) {
		turn := f.turn(t, "hold")
		rt := &contractManagerRuntime{Runtime: adapter.runtime, fixture: &turn.turn}
		mgr := NewManager(db, rt, cfg)
		c, _, ok, err := mgr.admit(t.Context(), req, runstore.KindAgent)
		if err != nil || !ok {
			t.Fatalf("admit: ok=%v err=%v", ok, err)
		}
		done := make(chan runedv1.RunOutcome, 1)
		run := &contractRun{done: make(chan struct{})}
		go func() {
			defer close(run.done)
			done <- mgr.spawn(req, c, runstore.KindAgent)
		}()
		run.ready(t, turn.home)
		res := adapter.observe(t, c.runID)
		for range 2 {
			if err := mgr.Kill(t.Context(), c.runID); err != nil {
				t.Fatal(err)
			}
		}
		if out := <-done; out != (runedv1.RunOutcome{RunID: c.runID}) || rt.starts.Load() != 1 {
			t.Errorf("killed run outcome=%+v starts=%d", out, rt.starts.Load())
		}
		row, err := db.SpawnByRunID(t.Context(), c.runID)
		if err != nil || row.State != "killed" || row.Outcome != "" {
			t.Errorf("killed row = %+v, %v", row, err)
		}
		res.gone(t)
	})
}

type contractWorkerRequest struct {
	Config core.Config
	Turn   Turn
}

func checkContractRestart(t *testing.T, f contractFixture, adapter contractAdapter) {
	t.Helper()
	turn := f.turn(t, "orphan")
	data, err := json.Marshal(contractWorkerRequest{Config: *f.cfg, Turn: turn.turn})
	if err != nil {
		t.Fatal(err)
	}
	spec := filepath.Join(f.root, "orphan.json")
	writeContractFile(t, spec, data, 0o600)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), self, "-test.run", "^TestRuntimeContract$/^"+adapter.name+"$")
	cmd.Env = append(os.Environ(), contractWorker+"="+spec)
	log, err := os.Create(filepath.Join(f.root, "orphan-worker.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	run := &contractRun{done: make(chan struct{})}
	go func() {
		defer close(run.done)
		if err := cmd.Wait(); err != nil {
			run.result.Error = err.Error()
		}
	}()
	defer func() {
		_ = cmd.Process.Kill()
		<-run.done
		_ = adapter.runtime.Kill(turn.turn.Handle)
	}()
	run.ready(t, turn.home)
	res := adapter.observe(t, turn.turn.Handle)
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-run.done
	_ = adapter.restart(t)
	res.gone(t)
}

func runContractQemuWorker(t *testing.T, path string) {
	t.Helper()
	var req contractWorkerRequest
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &req); err != nil {
		t.Fatal(err)
	}
	rt, _, err := NewRuntime(&req.Config, resolverFor(&req.Config))
	if err != nil {
		t.Fatal(err)
	}
	got := rt.Run(t.Context(), req.Turn)
	t.Fatalf("orphan turn ended before its worker was killed: %+v", got)
}
