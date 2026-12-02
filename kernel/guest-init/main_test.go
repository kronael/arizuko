package main

// What can be tested without a guest, is. A hypervisor is needed for the mounts
// themselves and for a real agent, so everything that DECIDES those — the host's
// manifest, the mount plan it produces, the frame codec and the exit code — is a pure function or takes an io.Writer, and each test names the
// values it expects rather than deriving them from the code under test.
//
// Standard library only: guest-init is its own module with no go.sum, and it
// stays that way (see the AF_VSOCK comment in main.go).

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("stderr failed") }

func TestStreamLongLineAndReadError(t *testing.T) {
	line := strings.Repeat("a", 4095) + "€" + strings.Repeat("b", maxFrame)
	var wire bytes.Buffer
	reader := io.MultiReader(strings.NewReader(line+"\nfinal error\n"), failingReader{})
	<-stream(&ctl{w: &wire}, reader)
	frames := decodeAll(t, bytes.NewReader(wire.Bytes()))
	var content strings.Builder
	for _, f := range frames {
		if f.Kind != kindLog || len(f.Line) >= maxFrame {
			t.Fatalf("invalid log frame: kind=%s length=%d", f.Kind, len(f.Line))
		}
		content.WriteString(f.Line)
	}
	want := line + "final error" + "guest-init: stderr read: stderr failed"
	if content.String() != want {
		t.Fatalf("stream content length = %d, want %d", content.Len(), len(want))
	}
}

// The two ports come off the kernel command line, and a missing one is an error
// rather than a default: the host allocates a pair per CID, so a guest that
// guessed would dial another guest's control channel.
func TestBootPortsReadsTheKernelCommandLine(t *testing.T) {
	// The string runed renders (runed/qemu.go qemuArgs -append), for the second
	// live guest: CID 4 takes the base + 2.
	const cmdline = "console=ttyS0 reboot=t panic=-1 ARIZUKO_CTL=5557 ARIZUKO_MCP=5558\n"
	ctl, mcp, err := bootPorts(cmdline)
	if err != nil {
		t.Fatalf("bootPorts: %v", err)
	}
	if ctl != 5557 || mcp != 5558 {
		t.Errorf("read ctl=%d mcp=%d, want 5557 and 5558", ctl, mcp)
	}
	for _, tc := range []struct{ name, cmdline, want string }{
		{"no ctl key", "console=ttyS0 ARIZUKO_MCP=5558", "no ARIZUKO_CTL"},
		{"no mcp key", "console=ttyS0 ARIZUKO_CTL=5557", "no ARIZUKO_MCP"},
		{"not a port", "ARIZUKO_CTL=five ARIZUKO_MCP=5558", `ARIZUKO_CTL="five"`},
		// A key the kernel would have discarded as a module parameter. The
		// undotted form is the whole reason the host writes it undotted.
		{"dotted key", "arizuko.ctl=5557 arizuko.mcp=5558", "no ARIZUKO_CTL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := bootPorts(tc.cmdline); err == nil {
				t.Fatal("a command line without both ports must be an error")
			} else if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not name %q", err, tc.want)
			}
		})
	}
}

// The mount plan, from the manifest the host actually writes.
//
// The JSON below is byte for byte what runed emits: json.MarshalIndent of its own
// treeManifest with a trailing newline (runed/vmtree.go stageTargets). The two
// declarations are separate modules, so this test is the only thing on the guest
// side that reads the writer's real shape — a renamed field lands here as an
// empty plan.
func TestRootPlanMirrorsTheHostsManifest(t *testing.T) {
	const manifest = `{
  "mounts": [
    {
      "path": "/home/node",
      "ro": false
    },
    {
      "path": "/home/node/.codex/auth.json",
      "ro": true
    },
    {
      "path": "/opt/arizuko",
      "ro": true
    },
    {
      "path": "/tmp",
      "ro": false
    }
  ],
  "tmpfs": [
    "/run/ipc"
  ]
}
`
	var m treeManifest
	if err := json.Unmarshal([]byte(manifest), &m); err != nil {
		t.Fatalf("decode the host's manifest: %v", err)
	}
	wantManifest := treeManifest{
		Mounts: []treeEntry{
			{Path: "/home/node", RO: false},
			{Path: "/home/node/.codex/auth.json", RO: true},
			{Path: "/opt/arizuko", RO: true},
			{Path: "/tmp", RO: false},
		},
		Tmpfs: []string{"/run/ipc"},
	}
	if !reflect.DeepEqual(m, wantManifest) {
		t.Fatalf("parsed %+v, want %+v", m, wantManifest)
	}

	// Every source, target, filesystem and option the guest mounts, named. The
	// bind sources are the share plus the guest path because the host stages each
	// family at the path the guest sees it; the targets are inside the assembled
	// root because that is the only / the agent has.
	want := []mountOp{
		{Source: "root", Target: "/lower", FS: "virtiofs", Flags: syscall.MS_RDONLY},
		{Source: "tmpfs", Target: "/overlay", FS: "tmpfs", Data: "size=128m"},
		{Source: "overlay", Target: "/newroot", FS: "overlay",
			Data:  "lowerdir=/lower,upperdir=/overlay/upper,workdir=/overlay/work",
			Needs: []string{"/overlay/upper", "/overlay/work"}},
		{Source: "proc", Target: "/newroot/proc", FS: "proc"},
		{Source: "sysfs", Target: "/newroot/sys", FS: "sysfs"},
		{Source: "/dev", Target: "/newroot/dev", Flags: syscall.MS_BIND | syscall.MS_REC},
		// A pty needs /dev/ptmx AND the numbered slave under /dev/pts; without the
		// mount the second open is ENOENT. The kernel has CONFIG_UNIX98_PTYS=y.
		{Source: "devpts", Target: "/newroot/dev/pts", FS: "devpts",
			Data: "gid=5,mode=620,ptmxmode=666", Needs: []string{"/newroot/dev/pts"}},
		{Source: "/turn/home/node", Target: "/newroot/home/node",
			Flags: syscall.MS_BIND | syscall.MS_REC},
		{Source: "/turn/home/node/.codex/auth.json", Target: "/newroot/home/node/.codex/auth.json",
			Flags: syscall.MS_BIND | syscall.MS_REC},
		// A read-only family is remounted read-only in the guest too: ant's pi
		// trusts a native login only on a mount its mountinfo lists as `ro`.
		{Target: "/newroot/home/node/.codex/auth.json",
			Flags: syscall.MS_REMOUNT | syscall.MS_BIND | syscall.MS_RDONLY},
		{Source: "/turn/opt/arizuko", Target: "/newroot/opt/arizuko",
			Flags: syscall.MS_BIND | syscall.MS_REC},
		{Target: "/newroot/opt/arizuko",
			Flags: syscall.MS_REMOUNT | syscall.MS_BIND | syscall.MS_RDONLY},
		// /tmp is a family like any other: the host's per-turn dir on disk,
		// bound writable, so the agent's scratch is not guest RAM.
		{Source: "/turn/tmp", Target: "/newroot/tmp",
			Flags: syscall.MS_BIND | syscall.MS_REC},
		{Source: "tmpfs", Target: "/newroot/run/ipc", FS: "tmpfs", Data: "size=16m", Own: true},
	}
	got := rootPlan(m)
	if len(got) != len(want) {
		t.Fatalf("the plan has %d mounts, want %d:\n%+v", len(got), len(want), got)
	}
	for i := range want {
		if !reflect.DeepEqual(got[i], want[i]) {
			t.Errorf("mount %d is\n  %+v\nwant\n  %+v", i, got[i], want[i])
		}
	}
	// The release rootfs is the overlay's LOWER and read-only: a virtio-fs share
	// does not work as an upper, and the agent's writes must die with the guest.
	if got[0].Flags&syscall.MS_RDONLY == 0 {
		t.Error("the root share is not mounted read-only")
	}
	if !strings.HasPrefix(got[2].Data, "lowerdir="+got[0].Target+",") {
		t.Errorf("the overlay's lowerdir is %q, not the root share's mount point %q",
			got[2].Data, got[0].Target)
	}
}

// Every tmpfs the guest mounts before the turn is RAM inside -m, so each carries
// a size. /dev/shm held 1g of the 2G guest before /tmp left the overlay.
func TestBaseMountsSizeEveryTmpfs(t *testing.T) {
	want := map[string]string{"/run": "size=64m", "/dev/shm": "size=256m"}
	got := map[string]string{}
	for _, m := range baseMounts {
		if m.fs == "tmpfs" {
			got[m.dst] = m.opts
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("base tmpfs mounts are %v, want %v", got, want)
	}
}

// The turn's own mount table is refused when it is empty, rather than exec'ing
// the agent into a root with no home, no release and no share.
func TestAssembleRootRefusesAManifestWithNoMounts(t *testing.T) {
	var m treeManifest
	if err := json.Unmarshal([]byte(`{"mounts":[],"tmpfs":["/run/ipc"]}`), &m); err != nil {
		t.Fatal(err)
	}
	if len(m.Mounts) != 0 {
		t.Fatalf("the fixture is wrong: %+v", m)
	}
	// rootPlan still renders the root itself, which is what makes the emptiness
	// worth refusing above it: the plan alone would succeed and mount nothing of
	// the turn's.
	for _, op := range rootPlan(m) {
		if strings.HasPrefix(op.Source, shareDir+"/") {
			t.Fatalf("an empty manifest yielded a bind from the share: %+v", op)
		}
	}
}

// The codec, both directions, including a frame that arrives split across two
// reads — which is how a stream delivers one.
func TestFrameCodecRoundTripsBothDirections(t *testing.T) {
	// Host to guest.
	in := []frame{
		{Kind: kindTurn,
			Env:   map[string]string{"ARIZUKO_FOLDER": "solo/inbox"},
			Stdin: []byte(`{"message":"hi"}`)},
		{Kind: kindStop},
	}
	var wire bytes.Buffer
	for _, f := range in {
		if err := writeFrame(&wire, f); err != nil {
			t.Fatalf("writeFrame: %v", err)
		}
	}
	got := decodeAll(t, bytes.NewReader(wire.Bytes()))
	if !reflect.DeepEqual(got, in) {
		t.Errorf("round trip gave\n  %+v\nwant\n  %+v", got, in)
	}

	// Guest to host, on the wire. The host decodes by these names
	// (runed/vmctl.go ctlFrame), so the bytes are the contract, not the struct.
	for _, tc := range []struct {
		f    frame
		want string
	}{
		{frame{Kind: kindExit, Code: 42}, `{"kind":"exit","code":42}`},
		{frame{Kind: kindLog, Line: "a line"}, `{"kind":"log","line":"a line"}`},
	} {
		var b bytes.Buffer
		if err := writeFrame(&b, tc.f); err != nil {
			t.Fatalf("writeFrame: %v", err)
		}
		if b.String() != tc.want+"\n" {
			t.Errorf("wrote %q, want %q", b.String(), tc.want+"\n")
		}
	}

	// Split mid-frame, and mid-payload: the reader must join the halves rather
	// than treat the first as a short frame.
	whole := wire.Bytes()
	cut := len(whole) / 2
	got = decodeAll(t, &chunks{parts: [][]byte{whole[:cut], whole[cut:]}})
	if !reflect.DeepEqual(got, in) {
		t.Errorf("a split read gave\n  %+v\nwant\n  %+v", got, in)
	}
}

// The exit frame carries the agent's own code, whichever way the agent ended.
// RunResult.ExitCode IS this frame (spec 8/41 §"The turn"), and it decides
// whether routd retries, trips the breaker or does nothing.
func TestTheExitFrameCarriesTheAgentsOwnCode(t *testing.T) {
	for _, tc := range []struct {
		name   string
		script string
		want   int
	}{
		{"its exit status", "echo a line >&2; exit 42", 42},
		// A signalled process has no exit status of its own; a shell and docker
		// both report 128+signal, and -1 would read as a code the agent chose.
		{"the signal that ended it", "kill -TERM $$", 128 + int(syscall.SIGTERM)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var wire bytes.Buffer
			tn := &turn{c: &ctl{w: &wire}}
			run(tn, exec.Command("/bin/sh", "-c", tc.script))
			frames := decodeAll(t, bytes.NewReader(wire.Bytes()))
			if len(frames) == 0 {
				t.Fatal("the agent ended and the guest reported nothing")
			}
			last := frames[len(frames)-1]
			if last.Kind != kindExit {
				t.Fatalf("the last frame is %q, want %q: %+v", last.Kind, kindExit, frames)
			}
			if last.Code != tc.want {
				t.Errorf("reported code %d, want %d", last.Code, tc.want)
			}
		})
	}

	t.Run("its stderr precedes the exit frame", func(t *testing.T) {
		var wire bytes.Buffer
		tn := &turn{c: &ctl{w: &wire}}
		run(tn, exec.Command("/bin/sh", "-c", "echo first >&2; echo second >&2; exit 3"))
		var got []string
		for _, f := range decodeAll(t, bytes.NewReader(wire.Bytes())) {
			switch f.Kind {
			case kindLog:
				got = append(got, f.Line)
			case kindExit:
				got = append(got, "exit")
			}
		}
		// Ordered, and complete: Wait closes the stderr pipe, so a Wait that ran
		// before the last read would drop the agent's final lines. The wait's own
		// error follows them and precedes the exit frame — it is the one line that
		// names WHY a turn had no reply, and it used to reach the console only
		// (BUGS `L375`).
		want := []string{"first", "second", "guest-init: agent wait: exit status 3", "meminfo", "exit"}
		for i, line := range got {
			if strings.HasPrefix(line, "guest-init: meminfo kB MemTotal=") {
				got[i] = "meminfo"
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("the wire held %v, want %v", got, want)
		}
	})

	t.Run("an agent that is missing", func(t *testing.T) {
		var wire bytes.Buffer
		tn := &turn{c: &ctl{w: &wire}}
		run(tn, exec.Command(filepath.Join(t.TempDir(), "not-a-binary")))
		frames := decodeAll(t, bytes.NewReader(wire.Bytes()))
		last := frames[len(frames)-1]
		if last.Kind != kindExit || last.Code != handlerExit {
			t.Errorf("an agent that never ran reported %+v, want exit %d", last, handlerExit)
		}
	})

	t.Run("an agent that could not start for a passing reason", func(t *testing.T) {
		if got := startExit(&os.PathError{Op: "fork/exec", Path: "/usr/local/bin/ant", Err: syscall.EAGAIN}); got != initExit {
			t.Errorf("a fork that ran out of processes reported %d, want %d", got, initExit)
		}
	})
}

// The page cache is dropped and the memory sampled on every interval and not
// before the first one, and a write the kernel refuses ends the drops and not the
// samples.
func TestMemoryLoopDropsAndSamplesOnEveryInterval(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "drop_caches")
	meminfo := filepath.Join(dir, "meminfo")
	synctest.Test(t, func(t *testing.T) {
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		setMeminfo := func(availKB string) {
			if err := os.WriteFile(meminfo, []byte("MemTotal: 1000 kB\nMemAvailable: "+availKB+" kB\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		setMeminfo("900")
		var peak memPeak
		done := make(chan struct{})
		go func() {
			memoryLoop(path, meminfo, 30*time.Second, &peak)
			close(done)
		}()
		read := func() string {
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}
		time.Sleep(29 * time.Second)
		synctest.Wait()
		if got := read(); got != "" || peak.kib.Load() != 0 {
			t.Fatalf("worked before the first interval: drop %q, peak %d", got, peak.kib.Load())
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if got := read(); got != "1" {
			t.Fatalf("after one interval the file holds %q, want \"1\"", got)
		}
		if got := peak.kib.Load(); got != 100 {
			t.Fatalf("after one interval the peak is %d kB, want 100", got)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
		setMeminfo("400")
		time.Sleep(30 * time.Second)
		synctest.Wait()
		if got := peak.kib.Load(); got != 600 {
			t.Fatalf("after the refused drop the peak is %d kB, want 600", got)
		}
		setMeminfo("950")
		time.Sleep(30 * time.Second)
		synctest.Wait()
		if got := peak.kib.Load(); got != 600 {
			t.Fatalf("a lower sample moved the peak to %d kB, want 600", got)
		}
		if err := os.Remove(meminfo); err != nil {
			t.Fatal(err)
		}
		select {
		case <-done:
		case <-time.After(time.Hour):
			t.Fatal("a refused read after a refused write must end the loop")
		}
	})
}

// The exit frame carries the turn's memory: the peak and the two pressure
// totals, which is what the host-side peakGuestKiB cannot show (BUGS `L986`).
// A guest without PSI says why instead of reporting nothing.
func TestExitProbeCarriesThePeakAndThePressureTotals(t *testing.T) {
	const pressure = `some avg10=7.24 avg60=2.26 avg300=1.43 total=1611211664
full avg10=5.62 avg60=1.53 avg300=0.86 total=302348069
`
	want := map[string]string{
		"mem_peak_used_kib": "713356",
		"mem_some_total_us": "1611211664",
		"mem_full_total_us": "302348069",
	}
	if got := exitProbe(713356, []byte(pressure), nil); !reflect.DeepEqual(got, want) {
		t.Errorf("exitProbe\ngot:  %v\nwant: %v", got, want)
	}
	got := exitProbe(0, nil, errors.New("open /proc/pressure/memory: no such file or directory"))
	if got["mem_pressure_error"] == "" || got["mem_peak_used_kib"] != "0" {
		t.Errorf("a guest without PSI reported %v", got)
	}

	var wire bytes.Buffer
	run(&turn{c: &ctl{w: &wire}}, exec.Command("/bin/sh", "-c", "exit 0"))
	frames := decodeAll(t, bytes.NewReader(wire.Bytes()))
	last := frames[len(frames)-1]
	if last.Kind != kindExit || last.Probe["mem_peak_used_kib"] == "" {
		t.Errorf("the exit frame carries no memory probe: %+v", last)
	}
}

// The exit line carries the six fields RUNED_GUEST_MEM is sized from, in a fixed
// order and in kB, and a field the kernel did not print stays visible as empty.
func TestMeminfoLineCarriesTheSizingFields(t *testing.T) {
	const meminfo = `MemTotal:        2030092 kB
MemFree:         1501220 kB
MemAvailable:    1702040 kB
Buffers:               0 kB
Cached:           310404 kB
AnonPages:        120016 kB
Shmem:            204800 kB
SReclaimable:      21004 kB
SUnreclaim:        12000 kB
`
	want := "kB MemTotal=2030092 MemFree=1501220 Cached=310404 Shmem=204800 AnonPages=120016 SReclaimable=21004"
	if got := meminfoLine([]byte(meminfo)); got != want {
		t.Errorf("meminfoLine\ngot:  %s\nwant: %s", got, want)
	}
	if got := meminfoLine([]byte("MemTotal: 1 kB\n")); got != "kB MemTotal=1 MemFree= Cached= Shmem= AnonPages= SReclaimable=" {
		t.Errorf("a missing field must stay visible: %s", got)
	}
}

// The agent's process, as rendered. It runs inside the assembled root as the
// agent's uid, and its environment is the turn's — never this process's, which
// holds the kernel command line's own keys.
func TestAgentCmdRunsTheImagesEntrypointAsTheAgent(t *testing.T) {
	t.Setenv("ARIZUKO_CTL", "5557")
	cmd := agentCmd(map[string]string{"B": "2", "A": "1"}, []byte("payload"))
	if cmd.Path != "/usr/local/bin/ant" {
		t.Errorf("execs %q, want the image's entrypoint /usr/local/bin/ant", cmd.Path)
	}
	if !reflect.DeepEqual(cmd.Env, []string{"A=1", "B=2", "BASH_ENV=/etc/arizuko/tool-env.sh"}) {
		t.Errorf("environment %v, want the turn's, sorted, and then BASH_ENV", cmd.Env)
	}
	if cmd.SysProcAttr.Chroot != "/newroot" {
		t.Errorf("chroots to %q, want the assembled root /newroot", cmd.SysProcAttr.Chroot)
	}
	cred := cmd.SysProcAttr.Credential
	if cred == nil || cred.Uid != 1000 || cred.Gid != 1000 {
		t.Errorf("credential %+v, want uid and gid 1000", cred)
	}
	b, err := io.ReadAll(cmd.Stdin)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "payload" {
		t.Errorf("stdin is %q, want the turn's payload", b)
	}
}

// A tool the harness starts in bash ranks at the kernel default again, whatever
// oom_score_adj the agent passed it, so the OOM killer picks the tool and not
// the harness (BUGS `L985`). The agent's value here is +500, because lowering
// it below 0 needs CAP_SYS_RESOURCE; the reset is the same write either way.
func TestAToolsBashResetsTheAgentsOOMScoreAdj(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash on this host")
	}
	root := t.TempDir()
	if err := writeToolEnv(root); err != nil {
		t.Fatal(err)
	}
	var bashEnv string
	for _, kv := range agentCmd(nil, nil).Env {
		if v, ok := strings.CutPrefix(kv, "BASH_ENV="); ok {
			bashEnv = root + v
		}
	}
	if bashEnv == "" {
		t.Fatal("the agent's environment carries no BASH_ENV")
	}
	for _, tc := range []struct{ env, want string }{
		{"", "500"},
		{"BASH_ENV=" + bashEnv, "0"},
	} {
		tool := exec.Command("/bin/sh", "-c",
			`echo 500 >/proc/self/oom_score_adj && exec "$0" -c 'cat /proc/$$/oom_score_adj'`, bash)
		tool.Env = []string{tc.env}
		out, err := tool.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		if got := strings.TrimSpace(string(out)); got != tc.want {
			t.Errorf("with %q the tool runs at oom_score_adj %s, want %s", tc.env, got, tc.want)
		}
	}
}

func TestAgentHandler(t *testing.T) {
	for _, tc := range []struct {
		name  string
		file  bool
		mode  os.FileMode
		valid bool
	}{
		{name: "echo", file: true, mode: 0755, valid: true},
		{name: "../ant"},
		{name: "missing"},
		{name: "not-executable", file: true, mode: 0644},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := agentCmd(map[string]string{"ARIZUKO_AGENT": tc.name}, []byte("payload"))
			if tc.valid && cmd.Path != "/usr/local/bin/"+tc.name {
				t.Fatalf("handler path = %q", cmd.Path)
			}
			if tc.file || tc.name == "missing" {
				path := filepath.Join(t.TempDir(), tc.name)
				if tc.file {
					if err := os.WriteFile(path, []byte("#!/bin/sh\ncat >/dev/null\n"), tc.mode); err != nil {
						t.Fatal(err)
					}
				}
				cmd.Path = path
			}
			cmd.SysProcAttr = nil
			var wire bytes.Buffer
			run(&turn{c: &ctl{w: &wire}}, cmd)
			frames := decodeAll(t, bytes.NewReader(wire.Bytes()))
			last := frames[len(frames)-1]
			if last.Kind != kindExit || (tc.valid && last.Code != 0) || (!tc.valid && last.Code != handlerExit) {
				t.Fatalf("frames = %+v", frames)
			}
			if !tc.valid && (len(frames) < 2 || !strings.Contains(frames[0].Line, tc.name)) {
				t.Fatalf("handler missing from error: %+v", frames)
			}
		})
	}
}

// decodeAll reads every frame off a stream through the production reader.
func decodeAll(t *testing.T, r io.Reader) []frame {
	t.Helper()
	var out []frame
	if err := readFrames(r, func(f frame) error { out = append(out, f); return nil }); err != nil {
		t.Fatalf("readFrames: %v", err)
	}
	return out
}

// chunks hands out its parts one Read at a time, so a frame split across two
// reads is read the way a stream actually delivers one.
type chunks struct{ parts [][]byte }

func (c *chunks) Read(p []byte) (int, error) {
	for len(c.parts) > 0 && len(c.parts[0]) == 0 {
		c.parts = c.parts[1:]
	}
	if len(c.parts) == 0 {
		return 0, io.EOF
	}
	n := copy(p, c.parts[0])
	c.parts[0] = c.parts[0][n:]
	return n, nil
}
