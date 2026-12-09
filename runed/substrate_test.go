package runed

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/substrate"
)

func TestForeignRuntimeStateFailsClosed(t *testing.T) {
	root := t.TempDir()
	cfg := &core.Config{ProjectRoot: root}
	t.Setenv(envVMDir, filepath.Join(root, "vms"))
	for _, backend := range []substrate.Backend{substrate.KVM, substrate.GVisor} {
		if err := checkForeignRuntimeState(cfg, backend); err != nil {
			t.Fatalf("absent state blocks %s: %v", backend, err)
		}
	}
	qemuDir := filepath.Join(root, "vms", "turn")
	gvisorDir := filepath.Join(root, "vms", "gvisor")
	for _, dir := range []string{qemuDir, gvisorDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeContractFile(t, qemuDir+"/inert-file", []byte("keep"), 0o600)
	for _, tc := range []struct {
		selected              substrate.Backend
		foreign, record, body string
	}{
		{substrate.KVM, "gvisor", gvisorDir + "/turn.json", `{"Instance":"test","Handle":"turn","Creating":true}`},
		{substrate.KVM, "gvisor", gvisorDir + "/turn.json", "not JSON"},
		{substrate.GVisor, "qemu", qemuDir + "/record.json", `{"handle":"turn","cid":3,"ctl_port":5555,"mcp_port":5556,"qemu_pid":200}`},
		{substrate.GVisor, "qemu", qemuDir + "/record.json", "not JSON"},
	} {
		writeContractFile(t, tc.record, []byte(tc.body), 0o600)
		if err := checkForeignRuntimeState(cfg, tc.selected); err == nil || !strings.Contains(err.Error(), tc.foreign) {
			t.Errorf("%s accepted foreign state %s: %v", tc.selected, tc.record, err)
		}
		wantContractFile(t, filepath.Dir(tc.record), filepath.Base(tc.record), []byte(tc.body))
		if err := os.Remove(tc.record); err != nil {
			t.Fatal(err)
		}
		if err := checkForeignRuntimeState(cfg, tc.selected); err != nil {
			t.Errorf("inert state blocks %s: %v", tc.selected, err)
		}
	}
	wantContractFile(t, qemuDir, "inert-file", []byte("keep"))
}
