package runed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
)

func TestStartupSweepAfterRuntimeSIGKILL(t *testing.T) {
	if testing.Short() || os.Geteuid() != 0 {
		t.Skip("needs root and an isolated KVM environment")
	}
	for _, key := range []string{
		"RUNED_BENCH_ID", "RUNED_BENCH_OUTPUT_DIR", envKernelDir,
		envRootfsDir, envCIDBase, envVsockBase, envTapSubnet,
	} {
		if os.Getenv(key) == "" {
			t.Skipf("%s is not set", key)
		}
	}
	for _, path := range []string{
		"/dev/kvm", "/dev/vhost-vsock", filepath.Join(os.Getenv(envKernelDir), kernelImage),
		filepath.Join(os.Getenv(envKernelDir), kernelInitrd), os.Getenv(envRootfsDir),
	} {
		if _, err := os.Stat(path); err != nil {
			t.Skipf("%s unavailable: %v", path, err)
		}
	}
	if root := os.Getenv("RUNED_CRASH_PROOF_ROOT"); root != "" {
		if os.Getenv("RUNED_CRASH_PROOF_SWEEP") == "1" {
			cfg := crashProofConfig(root)
			if _, _, err := NewQemuRuntime(cfg, resolverFor(cfg)); err != nil {
				t.Fatal(err)
			}
			return
		}
		crashProofRun(t, root)
		return
	}
	root, err := os.MkdirTemp(os.Getenv("RUNED_BENCH_OUTPUT_DIR"), "sweep-proof-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		f, err := os.Open("/proc/self/mountinfo")
		if err != nil {
			t.Errorf("inspect mounts before cleanup: %v", err)
			return
		}
		left := mustReadMounts(t, f, root)
		_ = f.Close()
		if len(left) != 0 {
			t.Errorf("test mounts remain: %v", left)
			return
		}
		if err := os.RemoveAll(root); err != nil {
			t.Errorf("remove test directory: %v", err)
		}
	})
	if err := os.Chmod(root, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"app", "home", "groups/solo/inbox", "ipc/solo/inbox"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chown(filepath.Join(root, "home"), 1000, 1000); err != nil {
		t.Fatal(err)
	}
	entry := "#!/bin/sh\nprintf ready > /home/node/ready\nwhile :; do sleep 1; done\n"
	if err := os.WriteFile(filepath.Join(root, "app", "entrypoint.sh"), []byte(entry), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestStartupSweepAfterRuntimeSIGKILL$")
	cmd.Env = append(os.Environ(), "RUNED_CRASH_PROOF_ROOT="+root)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waited := false
	t.Cleanup(func() {
		if !waited {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
		rec, err := loadVMRecord(filepath.Join(root, "vms", "crash-proof"))
		if err != nil {
			return
		}
		cfg := crashProofConfig(root)
		paths, err := qemuPreconditions(cfg)
		if err != nil {
			t.Errorf("cleanup preconditions: %v", err)
			return
		}
		q := &qemuRuntime{cfg: cfg, paths: paths, procs: hostProcs{}}
		if err := reapVM(rec, q.procs, q.paths.Grace, reapPollInterval, treeFor(rec.TurnDir), q); err != nil {
			t.Errorf("cleanup crash fixture: %v", err)
		}
	})
	deadline := time.Now().Add(30 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(root, "home", "ready")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("guest did not become ready")
		}
		time.Sleep(50 * time.Millisecond)
	}
	rec, err := loadVMRecord(filepath.Join(root, "vms", "crash-proof"))
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.VirtiofsdPids) != 2 {
		t.Fatalf("virtiofsd pids = %v", rec.VirtiofsdPids)
	}
	targets := rec.reapTargets()
	for _, target := range targets {
		if target.pid <= 0 || !(hostProcs{}).alive(target.pid) {
			t.Fatalf("%s pid %d is not running", target.what, target.pid)
		}
	}
	if _, err := net.InterfaceByName(rec.Tap); err != nil {
		t.Fatalf("tap before crash: %v", err)
	}
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		t.Fatal(err)
	}
	mounts := mustReadMounts(t, f, rec.TurnDir)
	_ = f.Close()
	if len(mounts) == 0 {
		t.Fatal("turn has no staging mounts")
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	err = cmd.Wait()
	waited = true
	if exit, ok := err.(*exec.ExitError); !ok || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatalf("runtime exit = %v, want SIGKILL", err)
	}
	restart := exec.Command(os.Args[0], "-test.run=^TestStartupSweepAfterRuntimeSIGKILL$")
	restart.Env = append(os.Environ(), "RUNED_CRASH_PROOF_ROOT="+root, "RUNED_CRASH_PROOF_SWEEP=1")
	if output, err := restart.CombinedOutput(); err != nil {
		t.Fatalf("restart runtime: %v\n%s", err, output)
	}
	for _, target := range targets {
		if (hostProcs{}).alive(target.pid) {
			t.Errorf("%s pid %d survived startup", target.what, target.pid)
		}
	}
	if _, err := net.InterfaceByName(rec.Tap); err == nil {
		t.Errorf("tap %s survived startup", rec.Tap)
	}
	f, err = os.Open("/proc/self/mountinfo")
	if err != nil {
		t.Fatal(err)
	}
	mounts = mustReadMounts(t, f, rec.TurnDir)
	_ = f.Close()
	if len(mounts) != 0 {
		t.Errorf("mounts survived startup: %v", mounts)
	}
	if _, err := os.Stat(rec.TurnDir); !os.IsNotExist(err) {
		t.Errorf("staging directory survived startup: %v", err)
	}
}

func crashProofConfig(root string) *core.Config {
	return &core.Config{
		Name: os.Getenv("RUNED_BENCH_ID"), ProjectRoot: root,
		GroupsDir: filepath.Join(root, "groups"), IpcDir: filepath.Join(root, "ipc"),
		MaxAgents: 1,
	}
}

func crashProofRun(t *testing.T, root string) {
	t.Helper()
	cfg := crashProofConfig(root)
	runtime, _, err := NewQemuRuntime(cfg, resolverFor(cfg))
	if err != nil {
		t.Fatal(err)
	}
	turn := Turn{
		Handle: "crash-proof", Folder: "solo/inbox",
		Mounts: []core.Mount{
			{Host: filepath.Join(root, "home"), Container: core.ContainerHome},
			{Host: filepath.Join(root, "app", "entrypoint.sh"), Container: "/app/entrypoint.sh", RO: true},
		},
		Env: map[string]string{"HOME": core.ContainerHome},
	}
	result := runtime.Run(context.Background(), turn)
	t.Fatalf("turn ended before SIGKILL: %+v", result)
}

// fakeProcs is a pid table the test owns, so the reap's order, its bounded grace
// and its confirm-gone rule are checked without starting a process.
type fakeProcs struct {
	live     map[int]bool
	cmds     map[int]string
	immortal map[int]bool
	sent     []string
}

func (f *fakeProcs) signal(pid int, sig syscall.Signal) error {
	f.sent = append(f.sent, fmt.Sprintf("%d:%v", pid, sig))
	if f.immortal[pid] {
		return nil
	}
	delete(f.live, pid)
	return nil
}

func (f *fakeProcs) alive(pid int) bool { return f.live[pid] }

// fakeNet records the tap teardown into the same log as the signals, so the
// ORDER of the two halves is what the test reads.
type fakeNet struct{ p *fakeProcs }

func (f fakeNet) rulesDown(rec *vmRecord)     { f.p.sent = append(f.p.sent, "rules-down:"+rec.Tap) }
func (f fakeNet) tapDown(tap string)          { f.p.sent = append(f.p.sent, "tap-down:"+tap) }
func (f fakeNet) networkGone(*vmRecord) error { return nil }

func (f *fakeProcs) cmdline(pid int) (string, error) {
	c, ok := f.cmds[pid]
	if !ok {
		return "", os.ErrNotExist
	}
	return c, nil
}

// fullRecord is a turn with every process it starts, in a temp turn dir.
func fullRecord(t *testing.T) (*vmRecord, *fakeProcs) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "arizuko-test-g1")
	rec := &vmRecord{
		Handle: "arizuko-test-g1", Folder: "solo/inbox",
		CID: 3, CtlPort: 5555, McpPort: 5556,
		Tap: "arz-ab12-t00", GuestIP: "10.97.0.1", HostIP: "10.97.0.2", ProxyPort: 3128,
		QemuPid: 101, VirtiofsdPids: []int{102, 103}, EgressPid: 104, BridgePid: 105,
		TurnDir: dir,
	}
	if err := rec.save(); err != nil {
		t.Fatalf("save record: %v", err)
	}
	p := &fakeProcs{
		live: map[int]bool{101: true, 102: true, 103: true, 104: true, 105: true},
		cmds: map[int]string{
			101: "qemu-system-x86_64\x00-chardev\x00" + dir + "/root.sock",
			102: "virtiofsd\x00--shared-dir=" + dir + "/tree",
			103: "virtiofsd\x00--shared-dir=" + dir + "/tree",
			104: "egress\x00--client\x0010.97.0.1",
			105: "runed\x00" + mcpBridgeFlag + "\x003\x00/i/gated.sock",
		},
		immortal: map[int]bool{},
	}
	return rec, p
}

// The record is the label: a turn starts four host processes and none of them
// carries one, so a pid the record does not name is a process the disk scan
// cannot reap after a runed crash.
//
// The expected set is DERIVED from the record's own pid fields rather than
// listed, so a fifth process added to the record without being added to the reap
// fails here instead of leaking silently.
func TestReapTargetsCoverEveryPidTheRecordNames(t *testing.T) {
	rec, _ := fullRecord(t)
	var declared []int
	v := reflect.ValueOf(*rec)
	for i := range v.NumField() {
		name := v.Type().Field(i).Name
		switch {
		case strings.HasSuffix(name, "Pids"):
			declared = append(declared, v.Field(i).Interface().([]int)...)
		case strings.HasSuffix(name, "Pid"):
			declared = append(declared, int(v.Field(i).Int()))
		}
	}
	if len(declared) < 5 {
		t.Fatalf("the fixture must set every pid field; found %d", len(declared))
	}
	var reaped []int
	for _, tg := range rec.reapTargets() {
		reaped = append(reaped, tg.pid)
		if tg.token == "" {
			t.Errorf("%s pid %d has no cmdline token, so the reap cannot tell it from a recycled pid", tg.what, tg.pid)
		}
	}
	for _, pid := range declared {
		if !slices.Contains(reaped, pid) {
			t.Errorf("pid %d is in the record and not in the reap: it would survive a runed crash", pid)
		}
	}
}

// QEMU goes first: nothing else may be taken away while a guest can still write
// through the share or send through the tap.
func TestReapEndsQemuFirstAndTheSharesLast(t *testing.T) {
	rec, p := fullRecord(t)
	if err := reapVM(rec, p, 50*time.Millisecond, time.Millisecond, nil, fakeNet{p}); err != nil {
		t.Fatalf("reap: %v", err)
	}
	// QEMU, then the rule set and the tap, then the processes that served the
	// guest, then the two shares. A rule dropped while the guest still runs
	// leaves it on an unfiltered tap; a share taken before it stops leaves a
	// live guest writing into a half-torn tree.
	want := []string{
		"101:terminated",
		"rules-down:arz-ab12-t00", "tap-down:arz-ab12-t00",
		"104:terminated", "105:terminated",
		"102:terminated", "103:terminated",
	}
	if !slices.Equal(p.sent, want) {
		t.Errorf("reap order\ngot:  %v\nwant: %v", p.sent, want)
	}
	if _, err := os.Stat(filepath.Join(rec.TurnDir, vmRecordName)); !os.IsNotExist(err) {
		t.Errorf("a fully reaped turn must leave no record: %v", err)
	}
}

// A record removed over a live QEMU is a guest nothing reaps. So a pid that
// survives SIGKILL keeps the record, and the error says which pid it was.
func TestReapKeepsTheRecordWhenAPidSurvivesSIGKILL(t *testing.T) {
	rec, p := fullRecord(t)
	rootfs := filepath.Join(rec.TurnDir, rootfsDirName)
	if err := os.Mkdir(rootfs, 0o755); err != nil {
		t.Fatal(err)
	}
	p.immortal[101] = true
	err := reapVM(rec, p, 20*time.Millisecond, time.Millisecond, nil, nil)
	if err == nil {
		t.Fatal("a QEMU that survives SIGKILL must be an error, not a silent teardown")
	}
	if !strings.Contains(err.Error(), "qemu pid 101") {
		t.Errorf("the error must name the surviving process: %v", err)
	}
	if _, serr := os.Stat(filepath.Join(rec.TurnDir, vmRecordName)); serr != nil {
		t.Errorf("the record must stay for the next disk scan: %v", serr)
	}
	if _, err := os.Stat(rootfs); err != nil {
		t.Fatalf("live guest rootfs removed: %v", err)
	}
	// SIGTERM then SIGKILL, in that order, both to the same pid.
	if !slices.Contains(p.sent, "101:terminated") || !slices.Contains(p.sent, "101:killed") {
		t.Errorf("a live pid gets its grace and then SIGKILL, got %v", p.sent)
	}
}

// A record outlives its processes by definition, and a crashed runed's pid may
// have been handed to something else by the time the scan runs. Signalling a
// stranger because a stale record named its number is the one failure a reaper
// must not have.
func TestReapWillNotSignalARecycledPid(t *testing.T) {
	rec, p := fullRecord(t)
	p.cmds[101] = "postgres\x00-D\x00/var/lib/postgresql"
	p.immortal[101] = true
	if err := reapVM(rec, p, 20*time.Millisecond, time.Millisecond, nil, nil); err != nil {
		t.Fatalf("a recycled pid is not this turn's process, so the reap completes: %v", err)
	}
	for _, s := range p.sent {
		if strings.HasPrefix(s, "101:") {
			t.Errorf("a pid whose cmdline names another program must not be signalled: %v", p.sent)
		}
	}
	if !p.live[101] {
		t.Error("the unrelated process must still be running")
	}
}

func TestCmdlineHasMatchesOneArgumentAndInsideOne(t *testing.T) {
	const raw = "virtiofsd\x00--shared-dir=/srv/vms/h1/tree\x00--cache=always"
	if !cmdlineHas(raw, "/srv/vms/h1") {
		t.Error("a token inside one argument must match: the turn dir sits in a flag's value")
	}
	if !cmdlineHas(raw, "--cache=always") {
		t.Error("a whole argument must match")
	}
	if cmdlineHas(raw, "/srv/vms/h2") {
		t.Error("another turn's dir must not match")
	}
	if cmdlineHas(raw, "") {
		t.Error("an empty token must never match, or every pid looks like this turn's")
	}
}

// The handle comes from the Manager, but it becomes a path here: a separator in
// it would put the staging tree — and the teardown's removals — somewhere else.
func TestVMDirRefusesAHandleThatIsAPath(t *testing.T) {
	for _, bad := range []string{"", ".", "..", "../../etc", "a/b"} {
		if _, err := vmDir("/srv/vms", bad); err == nil {
			t.Errorf("handle %q must be refused as a record name", bad)
		}
	}
	got, err := vmDir("/srv/vms", "arizuko-krons-solo-1")
	if err != nil || got != "/srv/vms/arizuko-krons-solo-1" {
		t.Errorf("vmDir = %q, %v", got, err)
	}
}

func TestRecordRoundTripsThroughDisk(t *testing.T) {
	rec, _ := fullRecord(t)
	got, err := loadVMRecord(rec.TurnDir)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !reflect.DeepEqual(rec, got) {
		t.Errorf("record changed across the disk\ngot:  %+v\nwant: %+v", got, rec)
	}
	records, broken := listVMRecords(filepath.Dir(rec.TurnDir))
	if len(records) != 1 || broken != nil {
		t.Fatalf("listVMRecords found %d records and error %v", len(records), broken)
	}
	if cids := liveCIDs(records); !cids[3] {
		t.Errorf("a record on disk must hold its CID against the allocator: %v", cids)
	}
}

// A turn dir whose record cannot be read is reported, never skipped: it is a
// turn whose processes nothing can name, which is the state the record exists to
// prevent.
func TestListVMRecordsReportsAnUnreadableDir(t *testing.T) {
	root := t.TempDir()
	bad := filepath.Join(root, "arizuko-test-broken")
	if err := os.MkdirAll(bad, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bad, vmRecordName), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	records, broken := listVMRecords(root)
	if len(records) != 0 || broken == nil || !strings.Contains(broken.Error(), bad) {
		t.Errorf("an undecodable record must be reported: records=%d broken=%v", len(records), broken)
	}
}

// A guest holds a WRITABLE export by design, so any guest can leave a file in the
// staging tree and `remove` then refuses the tree — step 0's own uid-clamp probe
// does exactly that. Before BUGS L362 the refusal kept the RECORD, and the record
// is the only thing that marks a CID used, so five such turns left `allocateCID`
// with nothing to return and no live guest anywhere. The record's job is to name
// the processes a dead runed must reap; once every pid is gone it has done it.
func TestReapReleasesTheCIDWhenOnlyTheTreeIsStuck(t *testing.T) {
	rec, p := fullRecord(t)
	tree := &turnTree{dir: filepath.Join(rec.TurnDir, "tree")}
	if err := os.MkdirAll(tree.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// 17 bytes, the size of guest-init's own probe write.
	if err := os.WriteFile(filepath.Join(tree.dir, "from-guest.txt"),
		[]byte("written-as-uid-0\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := reapVM(rec, p, 20*time.Millisecond, time.Millisecond, tree, nil); err != nil {
		t.Fatalf("every pid was reaped, so the turn is reaped: %v", err)
	}
	// The record goes, which is what frees the CID.
	if _, err := os.Stat(filepath.Join(rec.TurnDir, vmRecordName)); !os.IsNotExist(err) {
		t.Fatalf("the record must go once every pid is gone, else its CID never comes back: %v", err)
	}
	// And the CID is free again for the next turn, which is the claim that matters.
	records, bad := listVMRecords(filepath.Dir(rec.TurnDir))
	if bad != nil {
		t.Fatalf("unreadable records: %v", bad)
	}
	if used := liveCIDs(records); used[rec.CID] {
		t.Errorf("CID %d is still marked live with no guest and no record", rec.CID)
	}
	// The tree itself stays, because removing it could delete the group's files.
	if _, err := os.Stat(filepath.Join(tree.dir, "from-guest.txt")); err != nil {
		t.Errorf("the guest's file must NOT be deleted: %v", err)
	}
}

// TestReapRemovesTheDaemonsOwnPidFiles pins BUGS L376. virtiofsd writes
// `<socket>.pid` beside its socket, which the teardown's name list did not carry —
// so every turn left three files and its directory behind, 250 of them in one
// evening on krons, and said only "directory not empty".
func TestReapRemovesTheDaemonsOwnPidFiles(t *testing.T) {
	rec, p := fullRecord(t)
	if err := os.Mkdir(filepath.Join(rec.TurnDir, rootfsDirName), 0o755); err != nil {
		t.Fatal(err)
	}
	// Exactly what a finished turn leaves: the two sockets, a pid file beside each,
	// and QEMU's own.
	for _, name := range []string{
		qemuPidName,
		rootSockName, rootSockName + pidSuffix,
		turnSockName, turnSockName + pidSuffix,
	} {
		if err := os.WriteFile(filepath.Join(rec.TurnDir, name), []byte("7\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := reapVM(rec, p, time.Millisecond, time.Millisecond, nil, nil); err != nil {
		t.Fatalf("reap: %v", err)
	}
	if _, err := os.Stat(rec.TurnDir); !os.IsNotExist(err) {
		left, _ := os.ReadDir(rec.TurnDir)
		names := make([]string, 0, len(left))
		for _, e := range left {
			names = append(names, e.Name())
		}
		t.Fatalf("the turn dir survived, holding %v: a name the teardown does not know "+
			"is a directory that leaks once per turn", names)
	}
}

// A turn that failed after its /tmp was made still reaps, and the reap takes the
// /tmp whole, whatever the guest wrote. A symlink the guest left pointing out of
// it is removed as a link: its target outside the turn dir stays.
func TestReapDeletesTheTurnTmpAfterAFailedTurn(t *testing.T) {
	rec, p := fullRecord(t)
	tmp, err := prepareTmp(rec.TurnDir)
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "keep")
	if err := os.WriteFile(outside, []byte("keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tmp.Host, "claude-1000", "deep"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp.Host, "claude-1000", "deep", "out.txt"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(tmp.Host, "link")); err != nil {
		t.Fatal(err)
	}

	if err := reapVM(rec, p, time.Millisecond, time.Millisecond, nil, nil); err != nil {
		t.Fatalf("reap: %v", err)
	}
	if _, err := os.Stat(rec.TurnDir); !os.IsNotExist(err) {
		left, _ := os.ReadDir(rec.TurnDir)
		t.Fatalf("the turn dir survived the reap holding %v: a /tmp the reap leaves "+
			"is a directory that leaks once per turn", left)
	}
	if b, err := os.ReadFile(outside); err != nil || string(b) != "keep\n" {
		t.Fatalf("the reap followed the guest's symlink out of /tmp: %q, %v", b, err)
	}
}

// The tree binds a family declared under /tmp at tree/tmp/<x>, and the turn's
// /tmp is that bind's parent on the host. The reap's delete walks the turn dir's
// own path, so even with the tree's teardown skipped it cannot reach into the
// family: the mount point is busy and the family's files stay.
func TestReapTmpDeleteDoesNotEnterAFamilyBoundUnderTmp(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires mount privilege; run in a private mount namespace")
	}
	rec, p := fullRecord(t)
	tmp, err := prepareTmp(rec.TurnDir)
	if err != nil {
		t.Fatal(err)
	}
	family := t.TempDir()
	if err := os.WriteFile(filepath.Join(family, "keep"), []byte("keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tree := filepath.Join(rec.TurnDir, treeDirName, "tmp")
	if err := os.MkdirAll(tree, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(tmp.Host, "fam"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mount(tmp.Host, tree, "", syscall.MS_BIND, ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Unmount(tree, syscall.MNT_DETACH) })
	if err := syscall.Mount(family, filepath.Join(tree, "fam"), "", syscall.MS_BIND, ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Unmount(filepath.Join(tree, "fam"), syscall.MNT_DETACH) })

	if err := reapVM(rec, p, time.Millisecond, time.Millisecond, nil, nil); err != nil {
		t.Fatalf("reap: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(family, "keep")); err != nil || string(b) != "keep\n" {
		t.Fatalf("the /tmp delete reached a family bound under /tmp: %q, %v", b, err)
	}
}

func TestReapKeepsRootfsFile(t *testing.T) {
	rec, p := fullRecord(t)
	rootfs := filepath.Join(rec.TurnDir, rootfsDirName)
	if err := os.WriteFile(rootfs, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := reapVM(rec, p, time.Millisecond, time.Millisecond, nil, nil); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(rootfs)
	if err != nil || string(content) != "keep" {
		t.Fatalf("rootfs file changed: %q, %v", content, err)
	}
}

func TestReapKeepsNonemptyRootfs(t *testing.T) {
	rec, p := fullRecord(t)
	rootfs := filepath.Join(rec.TurnDir, rootfsDirName)
	if err := os.Mkdir(rootfs, 0o755); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(rootfs, "foreign.txt")
	if err := os.WriteFile(foreign, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := reapVM(rec, p, time.Millisecond, time.Millisecond, nil, nil); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(foreign)
	if err != nil || string(content) != "keep" {
		t.Fatalf("nonempty rootfs contents changed: %q, %v", content, err)
	}
	if _, err := os.Stat(filepath.Join(rec.TurnDir, vmRecordName)); !os.IsNotExist(err) {
		t.Fatalf("reaped processes retained their record: %v", err)
	}
}

func TestReapKeepsMountedRootfs(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires mount privilege; run in a private mount namespace")
	}
	rec, p := fullRecord(t)
	rootfs := filepath.Join(rec.TurnDir, rootfsDirName)
	if err := os.Mkdir(rootfs, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mount("tmpfs", rootfs, "tmpfs", 0, "size=4096"); err != nil {
		if err == syscall.EPERM {
			t.Skip("mount privilege unavailable")
		}
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := syscall.Unmount(rootfs, 0); err != nil {
			t.Errorf("unmount test rootfs: %v", err)
		}
	})
	if err := reapVM(rec, p, time.Millisecond, time.Millisecond, nil, nil); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		t.Fatal(err)
	}
	mounts := mustReadMounts(t, f, rootfs)
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if len(mounts) != 1 || mounts[0] != rootfs {
		t.Fatalf("cleanup changed live mount: %v", mounts)
	}
	if _, err := os.Stat(rec.TurnDir); err != nil {
		t.Fatalf("mounted turn directory disappeared: %v", err)
	}
}

func TestReapChecksBridgeCIDAndReadableIdentity(t *testing.T) {
	rec, p := fullRecord(t)
	p.cmds[105] = "runed\x00--mcp-bridge\x0030\x00/socket\x00"
	if err := endProcess(p, rec.reapTargets()[2], 0, time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if len(p.sent) != 0 {
		t.Fatalf("signaled another bridge: %v", p.sent)
	}
	delete(p.cmds, 101)
	if err := endProcess(p, rec.reapTargets()[0], 0, time.Millisecond); err == nil {
		t.Fatal("unreadable identity accepted")
	}
	if len(p.sent) != 0 {
		t.Fatalf("signaled unreadable process: %v", p.sent)
	}
}

func TestReapRetainsDependenciesWhenQemuSurvives(t *testing.T) {
	rec, p := fullRecord(t)
	p.immortal[rec.QemuPid] = true
	if err := reapVM(rec, p, 0, time.Millisecond, nil, fakeNet{p}); err == nil {
		t.Fatal("surviving QEMU accepted")
	}
	if len(p.sent) != 2 {
		t.Fatalf("removed dependencies: %v", p.sent)
	}
}

func TestSweepReapsLegacyNamedRecord(t *testing.T) {
	rec, procs := fullRecord(t)
	rec.Tap = ""
	if err := rec.save(); err != nil {
		t.Fatal(err)
	}
	q := &qemuRuntime{paths: qemuPaths{VMRoot: filepath.Dir(rec.TurnDir)}, procs: procs}
	if err := q.sweep(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(rec.TurnDir, vmRecordName)); !os.IsNotExist(err) {
		t.Fatalf("record remains: %v", err)
	}
	if procs.alive(rec.QemuPid) {
		t.Fatal("QEMU remains alive")
	}
}

func TestRecordOmitsPathsAndReadsLegacyFields(t *testing.T) {
	rec, _ := fullRecord(t)
	path := filepath.Join(rec.TurnDir, vmRecordName)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(b, &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"turn_dir", "created_at"} {
		if _, ok := fields[key]; ok {
			t.Fatalf("record contains %s", key)
		}
	}
	fields["turn_dir"] = "/wrong/path"
	fields["created_at"] = "2026-09-24T12:00:00Z"
	b, err = json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := loadVMRecord(rec.TurnDir)
	if err != nil || got.TurnDir != rec.TurnDir || got.QemuPid != rec.QemuPid {
		t.Fatalf("record=%+v err=%v", got, err)
	}
}

func TestQemuStartupSweepRejectsUnverifiedState(t *testing.T) {
	t.Run("bad root", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "not-a-directory")
		if err := os.WriteFile(root, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		q := &qemuRuntime{paths: qemuPaths{VMRoot: root}}
		if err := q.sweep(); err == nil {
			t.Fatal("startup accepted an unreadable record root")
		}
	})
	t.Run("corrupt record", func(t *testing.T) {
		rec, p := fullRecord(t)
		if err := os.WriteFile(filepath.Join(rec.TurnDir, vmRecordName), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		q := &qemuRuntime{paths: qemuPaths{VMRoot: filepath.Dir(rec.TurnDir)}, procs: p}
		if err := q.sweep(); err == nil || !p.alive(rec.QemuPid) || len(p.sent) != 0 {
			t.Fatalf("startup accepted corrupt ownership or reaped from it: %v, %v", err, p.sent)
		}
	})
	t.Run("live resource", func(t *testing.T) {
		rec, p := fullRecord(t)
		p.immortal[rec.QemuPid] = true
		q := &qemuRuntime{paths: qemuPaths{VMRoot: filepath.Dir(rec.TurnDir)}, procs: p}
		if err := q.sweep(); err == nil {
			t.Fatal("startup accepted incomplete reap")
		}
	})
}

func TestQemuReapRetainsRecordWhenNetworkRemovalIsUnverified(t *testing.T) {
	rec, p := fullRecord(t)
	err := reapVM(rec, p, 0, time.Millisecond, nil, stuckVMNetwork{fakeNet{p}})
	if err == nil || !strings.Contains(err.Error(), "unverified tap") {
		t.Fatalf("reap accepted an unverified tap: %v", err)
	}
	if _, err := os.Stat(filepath.Join(rec.TurnDir, vmRecordName)); err != nil {
		t.Fatalf("record not retained: %v", err)
	}
}

type stuckVMNetwork struct{ fakeNet }

func (stuckVMNetwork) networkGone(*vmRecord) error {
	return errors.New("unverified tap")
}

func TestRecordAcceptsConfiguredVsockPorts(t *testing.T) {
	rec, _ := fullRecord(t)
	rec.CtlPort, rec.McpPort = 1000, 1001
	if err := rec.save(); err != nil {
		t.Fatal(err)
	}
	if _, err := loadVMRecord(rec.TurnDir); err != nil {
		t.Fatalf("rejected the configured vsock port pair: %v", err)
	}
}
