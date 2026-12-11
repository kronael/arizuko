package runed

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func dockerTurnCgroup(proc string, pid int, id string) (string, error) {
	file := filepath.Join(proc, strconv.Itoa(pid), "cgroup")
	data, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		path, ok := strings.CutPrefix(line, "0::")
		if !ok || !filepath.IsAbs(path) || filepath.Clean(path) != path {
			continue
		}
		for dir := path; dir != "/"; dir = filepath.Dir(dir) {
			if base := filepath.Base(dir); base == id || base == "docker-"+id+".scope" {
				return dir, nil
			}
		}
	}
	return "", fmt.Errorf("PID %d has no Docker cgroup for %s", pid, id)
}

func verifyDockerCgroup(cgroup, proc, id string, sentry int, memory, cpus int64) error {
	for name, want := range map[string]string{
		"memory.max": strconv.FormatInt(memory, 10), "memory.swap.max": "0", "pids.max": strconv.Itoa(gvisorPidsLimit),
	} {
		data, err := os.ReadFile(filepath.Join(cgroup, name))
		if err != nil || strings.TrimSpace(string(data)) != want {
			return fmt.Errorf("%s = %q (%v), want %s", filepath.Join(cgroup, name), data, err, want)
		}
	}
	data, err := os.ReadFile(filepath.Join(cgroup, "cpu.max"))
	if err != nil {
		return err
	}
	fields := strings.Fields(string(data))
	if len(fields) != 2 {
		return fmt.Errorf("invalid cpu.max %q", data)
	}
	quota, quotaErr := strconv.ParseInt(fields[0], 10, 64)
	period, periodErr := strconv.ParseInt(fields[1], 10, 64)
	if quotaErr != nil || periodErr != nil || period <= 0 || period > 1_000_000 ||
		quota != period*(cpus/1_000_000_000) {
		return fmt.Errorf("effective cpu.max %q does not enforce %d NanoCPUs", data, cpus)
	}
	var hasSentry, hasGofer bool
	err = filepath.WalkDir(cgroup, func(dir string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.IsDir() {
			return err
		}
		pids, err := os.ReadFile(filepath.Join(dir, "cgroup.procs"))
		if err != nil {
			return err
		}
		for _, pid := range strings.Fields(string(pids)) {
			cmdline, err := os.ReadFile(filepath.Join(proc, pid, "cmdline"))
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return err
			}
			args := strings.Split(strings.TrimSuffix(string(cmdline), "\x00"), "\x00")
			if len(args) < 2 || args[len(args)-1] != id {
				continue
			}
			switch args[0] {
			case "runsc-sandbox":
				hasSentry = hasSentry || pid == strconv.Itoa(sentry)
			case "runsc-gofer":
				hasGofer = true
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !hasSentry || !hasGofer {
		return fmt.Errorf("%s does not contain both Sentry and Gofer (Sentry %v, Gofer %v)", cgroup, hasSentry, hasGofer)
	}
	return nil
}

type contractOOM struct {
	oom, kill uint64
}

func readContractOOM(path string) (contractOOM, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return contractOOM{}, err
	}
	counts := map[string]uint64{}
	for line := range strings.SplitSeq(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 || (f[0] != "oom" && f[0] != "oom_kill") {
			continue
		}
		n, err := strconv.ParseUint(f[1], 10, 64)
		if err != nil {
			return contractOOM{}, err
		}
		counts[f[0]] = n
	}
	if len(counts) != 2 {
		return contractOOM{}, fmt.Errorf("missing oom and oom_kill evidence in %s", path)
	}
	return contractOOM{counts["oom"], counts["oom_kill"]}, nil
}

func TestGVisorLiveCgroupRejectsMissingLimitsAndMembers(t *testing.T) {
	id := fakeDockerID
	root := t.TempDir()
	cgroup := filepath.Join(root, "docker-"+id+".scope")
	proc := filepath.Join(root, "proc")
	for _, dir := range []string{cgroup, filepath.Join(proc, "21"), filepath.Join(proc, "22")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		"memory.max": "2147483648", "memory.swap.max": "0", "pids.max": strconv.Itoa(gvisorPidsLimit),
		"cpu.max": "100000 100000", "cgroup.procs": "21\n22\n",
	}
	for key, value := range files {
		writeContractFile(t, filepath.Join(cgroup, key), []byte(value), 0o600)
	}
	for pid, role := range map[string]string{"21": "runsc-sandbox", "22": "runsc-gofer"} {
		writeContractFile(t, filepath.Join(proc, pid, "cmdline"), []byte(role+"\x00"+id+"\x00"), 0o600)
	}
	check := func() error { return verifyDockerCgroup(cgroup, proc, id, 21, 2<<30, 1_000_000_000) }
	if err := check(); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{
		"memory.max": "max", "memory.swap.max": "1", "pids.max": "max",
		"cpu.max": "max 100000", "cgroup.procs": "21\n",
	} {
		t.Run(key, func(t *testing.T) {
			writeContractFile(t, filepath.Join(cgroup, key), []byte(value), 0o600)
			defer writeContractFile(t, filepath.Join(cgroup, key), []byte(files[key]), 0o600)
			if err := check(); err == nil {
				t.Fatalf("accepted ineffective %s", key)
			}
		})
	}
}
