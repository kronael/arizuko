package runed

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPssOfReadsThePssLine(t *testing.T) {
	const rollup = "55d0-7ffd ---p 00000000 00:00 0 [rollup]\nRss:              900 kB\nPss:              321 kB\nPss_Anon:         100 kB\n"
	if got := pssOf(bufio.NewScanner(strings.NewReader(rollup))); got != 321 {
		t.Errorf("pss = %d, want 321 (not Rss, not Pss_Anon)", got)
	}
	if got := pssOf(bufio.NewScanner(strings.NewReader("Rss: 5 kB\n"))); got != 0 {
		t.Errorf("no Pss line: got %d, want 0", got)
	}
}

// A live process has a PSS; a pid that is gone adds nothing, so the sum is the
// live ones and an all-gone list is 0 (unknown).
func TestHostPssSumsLiveProcessesAndSkipsGoneOnes(t *testing.T) {
	one := hostPssKiB([]int{os.Getpid()})
	if one <= 0 {
		t.Skipf("no readable smaps_rollup here: %d", one)
	}
	if two := hostPssKiB([]int{os.Getpid(), 1 << 30, os.Getpid()}); two < one {
		t.Errorf("sum %d under a single process's %d", two, one)
	}
	if got := hostPssKiB([]int{1 << 30}); got != 0 {
		t.Errorf("gone pid: %d, want 0", got)
	}
}

func TestTurnLogNamesTheHostPSS(t *testing.T) {
	for _, c := range []struct {
		pss  int64
		want string
	}{{819_200, "Host memory (PSS): 800 MiB\n"}, {0, "Host memory (PSS): unknown\n"}} {
		path := t.TempDir() + "/c.log"
		writeLog(filepath.Dir(path), path, Turn{Folder: "f", Handle: "h"}, turnDiagnostics{
			confirmed: true, memory: []turnMemory{{label: "Host memory (PSS)", kib: c.pss}},
		})
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), c.want) {
			t.Errorf("pss %d: want %q in:\n%s", c.pss, c.want, b)
		}
	}
}
