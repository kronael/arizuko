package runed

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestTurnLogWritesTheStderrWhenTheGuestSentNoExitFrame pins BUGS L375. A turn
// whose guest never sent an exit frame carries the launcher's own status, which was 0
// while the agent had exited 1 — so the log recorded a clean turn and dropped the
// stderr, for the one failure that needed reading.
//
// The absent frame is the error condition, not the number beside it.
func TestTurnLogWritesTheStderrWhenTheGuestSentNoExitFrame(t *testing.T) {
	const agentSaid = "guest-init: agent wait: exit status 1"
	path := filepath.Join(t.TempDir(), "container.log")

	writeLog(filepath.Dir(path), path, Turn{Folder: "krons/content", Handle: "h1"},
		turnDiagnostics{duration: time.Minute, unconfirmedExit: "the guest sent no exit frame", stderr: agentSaid})

	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	for _, want := range []string{"=== Stderr ===", agentSaid, "the guest sent no exit frame"} {
		if !strings.Contains(got, want) {
			t.Errorf("the log must carry %q:\n%s", want, got)
		}
	}
}

// The dual: a turn that DID report, and reported success, keeps its short form.
// Writing every agent's stderr to disk on every green turn is what the summary
// form exists to avoid.
func TestTurnLogStaysShortWhenTheGuestReportedSuccess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "container.log")

	writeLog(filepath.Dir(path), path, Turn{Folder: "krons/content", Handle: "h1"},
		turnDiagnostics{duration: time.Minute, confirmed: true, stderr: "chatty but harmless",
			memory: []turnMemory{{label: "Peak guest memory", kib: 2048}, {label: "Host memory (PSS)", kib: 0}}})

	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	if strings.Contains(got, "=== Stderr ===") || strings.Contains(got, "chatty but harmless") {
		t.Errorf("a reported, successful turn keeps the summary form:\n%s", got)
	}
	if strings.Contains(got, "the guest sent no exit frame") {
		t.Errorf("the exit code IS the agent's here, so it must not be qualified:\n%s", got)
	}
	if !strings.Contains(got, "=== Input Summary ===") {
		t.Errorf("the summary form is what it should have written:\n%s", got)
	}
	if !strings.Contains(got, "Peak guest memory: 2 MiB\nHost memory (PSS): unknown\n") {
		t.Errorf("missing backend memory labels:\n%s", got)
	}
}

// TestLineBufferSaysWhatItDropped pins BUGS `L385`. The guest's log is capped at
// 10 MB, and past the cap `add` wrote nothing and said nothing — so the turn whose
// log is worth reading, the one that produced 10 MB of stderr, ended mid-line and
// read as a guest that stopped talking.
//
// This is the same silence `L375` cost a day to: an absent tail must name itself.
func TestLineBufferSaysWhatItDropped(t *testing.T) {
	var l lineBuffer

	l.add("the first line")
	if got := l.String(); got != "the first line\n" {
		t.Errorf("under the cap the buffer is the lines alone, got %q", got)
	}

	// One line over the cap, then three more.
	l.add(strings.Repeat("x", maxOutputSize))
	for range 3 {
		l.add("dropped")
	}
	got := l.String()
	if strings.Contains(got, "dropped\n") {
		t.Error("past the cap the buffer must stop writing")
	}
	for _, want := range []string{"4 more line(s) dropped", "10 MB cap"} {
		if !strings.Contains(got, want) {
			t.Errorf("the buffer must name what it dropped, %q absent from the tail:\n%s",
				want, got[max(0, len(got)-200):])
		}
	}
}

func TestLineBufferDoesNotExceedTheByteCap(t *testing.T) {
	var l lineBuffer
	l.add(strings.Repeat("x", maxOutputSize-8))
	l.add("line that would exceed the cap")
	const notice = "... 1 more line(s) dropped:"
	if got := l.String(); !strings.Contains(got, notice) || strings.Contains(got, "would exceed") {
		t.Errorf("log size=%d, want the overflow line dropped", len(got))
	}
}

func TestTurnLogSeparatesDockerMemoryFromPSS(t *testing.T) {
	path := t.TempDir() + "/container.log"
	writeLog(filepath.Dir(path), path, Turn{Handle: "gvisor-turn"}, turnDiagnostics{
		confirmed: true, memory: []turnMemory{{label: "sandboxSampledPeakKiB", kib: 1025, unit: "KiB"}},
	})
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if text := string(content); !strings.Contains(text, "sandboxSampledPeakKiB: 1025 KiB") || strings.Contains(text, "Host memory (PSS)") {
		t.Fatalf("incorrect Docker memory field: %s", text)
	}
}

func TestTurnLogStaysBeneathGroupsDir(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	for _, name := range []string{"group", "logs", "file"} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(root, name, "logs")
			path := filepath.Join(dir, "turn.log")
			link := map[string]string{"group": filepath.Dir(dir), "logs": dir, "file": path}[name]
			if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
				t.Fatal(err)
			}
			target := outside
			switch name {
			case "group":
				if err := os.Mkdir(filepath.Join(outside, "logs"), 0o755); err != nil {
					t.Fatal(err)
				}
			case "file":
				target = filepath.Join(outside, "file.log")
			}
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			if file, err := openConsoleLog(root, path); err == nil {
				_ = file.Close()
				t.Fatal("console opened an unsafe path")
			}
			writeLog(root, path, Turn{}, turnDiagnostics{})
			for _, target := range []string{"file.log", "turn.log", "logs/turn.log"} {
				if _, err := os.Stat(filepath.Join(outside, target)); !os.IsNotExist(err) {
					t.Fatalf("wrote outside groups directory: %s (%v)", target, err)
				}
			}
		})
	}
}

// TestTurnLogNamesThePeakGuestMemory pins plan-memory step 4: the log carries one
// number per turn, which RUNED_GUEST_MEM is then set against. An unread peak says
// so, because "0 MiB" would read as a guest that touched nothing.
func TestTurnLogNamesThePeakGuestMemory(t *testing.T) {
	for _, c := range []struct {
		peakKiB int64
		want    string
	}{
		{573_440, "Peak guest memory: 560 MiB\n"},
		{0, "Peak guest memory: unknown\n"},
	} {
		path := filepath.Join(t.TempDir(), "container.log")
		writeLog(filepath.Dir(path), path, Turn{Folder: "krons/content", Handle: "h1"},
			turnDiagnostics{duration: time.Minute, confirmed: true, memory: []turnMemory{{label: "Peak guest memory", kib: c.peakKiB}}})
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), c.want) {
			t.Errorf("peak %d KiB: want %q in:\n%s", c.peakKiB, c.want, b)
		}
	}
}
