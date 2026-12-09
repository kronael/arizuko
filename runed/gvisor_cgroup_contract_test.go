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
		"memory.max": strconv.FormatInt(memory, 10), "memory.swap.max": "0", "pids.max": "512",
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
				if err := verifyGoferHostIDs(filepath.Join(proc, pid)); err != nil {
					return fmt.Errorf("Gofer pid %s: %w", pid, err)
				}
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

func verifyGoferHostIDs(proc string) error {
	data, err := os.ReadFile(filepath.Join(proc, "status"))
	if err != nil {
		return err
	}
	fields := map[string][]string{}
	for line := range strings.SplitSeq(string(data), "\n") {
		if key, val, ok := strings.Cut(line, ":"); ok {
			fields[key] = strings.Fields(val)
		}
	}
	for _, key := range []string{"Uid", "Gid"} {
		if strings.Join(fields[key], " ") != "1000 1000 1000 1000" {
			return fmt.Errorf("unexpected host %s values %v", key, fields[key])
		}
	}
	for _, key := range []string{"CapInh", "CapPrm", "CapEff", "CapAmb"} {
		val := strings.Join(fields[key], "")
		mask, err := strconv.ParseUint(val, 16, 64)
		if err != nil || mask != 0 {
			return fmt.Errorf("unexpected host %s %q", key, val)
		}
	}
	for _, name := range []string{"uid_map", "gid_map"} {
		data, err := os.ReadFile(filepath.Join(proc, name))
		if err != nil {
			return err
		}
		mapped := false
		for line := range strings.SplitSeq(string(data), "\n") {
			row := strings.Fields(line)
			if len(row) != 3 {
				continue
			}
			host, hostErr := strconv.ParseUint(row[1], 10, 32)
			count, countErr := strconv.ParseUint(row[2], 10, 32)
			if hostErr == nil && countErr == nil && host <= 1000 && 1000-host < count {
				mapped = true
			}
		}
		if !mapped {
			return fmt.Errorf("%s does not map host ID 1000", name)
		}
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
		"memory.max": "2147483648", "memory.swap.max": "0", "pids.max": "512",
		"cpu.max": "100000 100000", "cgroup.procs": "21\n22\n",
	}
	for key, value := range files {
		writeContractFile(t, filepath.Join(cgroup, key), []byte(value), 0o600)
	}
	for pid, role := range map[string]string{"21": "runsc-sandbox", "22": "runsc-gofer"} {
		writeContractFile(t, filepath.Join(proc, pid, "cmdline"), []byte(role+"\x00"+id+"\x00"), 0o600)
	}
	const clamped = "Uid:\t1000 1000 1000 1000\nGid:\t1000 1000 1000 1000\n" +
		"CapInh:\t0000000000000000\nCapPrm:\t0000000000000000\nCapEff:\t0000000000000000\nCapAmb:\t0000000000000000\n"
	status := filepath.Join(proc, "22", "status")
	writeContractFile(t, status, []byte(clamped), 0o600)
	for _, kind := range []string{"uid_map", "gid_map"} {
		writeContractFile(t, filepath.Join(proc, "22", kind), []byte("0 0 4294967295\n"), 0o600)
	}
	check := func() error { return verifyDockerCgroup(cgroup, proc, id, 21, 2<<30, 1_000_000_000) }
	if err := check(); err != nil {
		t.Fatal(err)
	}
	for _, replacement := range []string{
		strings.Replace(clamped, "Uid:\t1000 1000 1000 1000", "Uid:\t1000 1000 0 1000", 1),
		strings.Replace(clamped, "Gid:\t1000 1000 1000 1000", "Gid:\t1000 1000 1000 0", 1),
		strings.Replace(clamped, "CapPrm:\t0000000000000000", "CapPrm:\t0000000000000001", 1),
	} {
		writeContractFile(t, status, []byte(replacement), 0o600)
		if err := check(); err == nil {
			t.Errorf("Gofer credentials were not clamped: %s", replacement)
		}
	}
	writeContractFile(t, status, []byte(clamped), 0o600)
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
