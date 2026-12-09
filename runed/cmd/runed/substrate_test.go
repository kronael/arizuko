package main

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testSubstrateStartup = "TEST_RUNED_SUBSTRATE_STARTUP"

func TestRunedRefusesBeforeListening(t *testing.T) {
	for _, tc := range []struct {
		name, mode, record, body, diagnostic string
	}{
		{name: "empty", diagnostic: "RUNED_SUBSTRATE"},
		{name: "unknown", mode: "bogus", diagnostic: "RUNED_SUBSTRATE"},
		{name: "gvisor record under QEMU", mode: "qemu", record: "gvisor/turn.json", body: "{}", diagnostic: "restart in gvisor mode"},
		{name: "corrupt QEMU record under gVisor", mode: "gvisor", record: "turn/record.json", body: "bad json", diagnostic: "restart in qemu mode"},
		{name: "live QEMU record under gVisor", mode: "gvisor", record: "turn/record.json", body: `{"handle":"turn","cid":3,"ctl_port":5555,"mcp_port":5556,"qemu_pid":200}`, diagnostic: "restart in qemu mode"},
		{name: "unreadable state root", mode: "gvisor", record: ".", diagnostic: "unverified QEMU state"},
		{name: "gVisor prerequisites", mode: "gvisor", diagnostic: "gVisor"},
		{name: "QEMU prerequisites", mode: "qemu", diagnostic: "QEMU"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			root := filepath.Join(dir, "vms")
			if tc.record != "" {
				path := filepath.Join(root, tc.record)
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			// A real listener held by the test makes any attempted HTTP start
			// observable without letting the child open a service endpoint.
			listener, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close() //nolint:errcheck // listener is test-only
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRunedRefusesBeforeListening$")
			cmd.Dir = dir
			cmd.Env = []string{
				testSubstrateStartup + "=1", "DATA_DIR=" + dir, "RUNED_VM_DIR=" + root,
				"RUNED_SUBSTRATE=" + tc.mode, "LISTEN_ADDR=" + listener.Addr().String(),
			}
			out, err := cmd.CombinedOutput()
			if err == nil || ctx.Err() != nil || !strings.Contains(string(out), tc.diagnostic) ||
				strings.Contains(string(out), "runed started") || strings.Contains(string(out), "address already in use") {
				t.Fatalf("preflight did not refuse with %q before serving: %v\n%s", tc.diagnostic, err, out)
			}
		})
	}
}
