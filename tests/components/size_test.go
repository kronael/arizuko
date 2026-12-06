package components

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoPackageOverProductionCap fails any package whose production files
// (every *.go in its directory except *_test.go) exceed 15,000 lines.
func TestNoPackageOverProductionCap(t *testing.T) {
	const limit = 15000
	cmd := exec.Command("go", "list", "-f", "{{.ImportPath}}\t{{.Dir}}", "./...")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	pkgs, total, largest := 0, 0, 0
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		path, dir, _ := strings.Cut(line, "\t")
		if strings.HasPrefix(path, modulePath+"third_party/") {
			continue
		}
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			n += bytes.Count(b, []byte("\n"))
		}
		pkgs, total, largest = pkgs+1, total+n, max(largest, n)
		if n > limit {
			t.Errorf("%s has %d production lines; the limit is %d. Split it by entity or by concern.", path, n, limit)
		}
	}
	// A guard that reads nothing cannot fail.
	if pkgs < 50 || total < 50000 || largest < 5000 {
		t.Fatalf("read %d packages, %d lines, largest %d: the count is broken", pkgs, total, largest)
	}
}
