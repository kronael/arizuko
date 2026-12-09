package runed

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/substrate"
)

func vmStateRoot(cfg *core.Config) string {
	return core.EnvOr(envVMDir, filepath.Join(cfg.ProjectRoot, "vms"))
}

func checkForeignRuntimeState(cfg *core.Config, selected substrate.Backend) error {
	root := vmStateRoot(cfg)
	switch selected {
	case substrate.GVisor:
		records, err := listVMRecords(root)
		if err != nil {
			return fmt.Errorf("unverified QEMU state; restart in qemu mode to reconcile it: %w", err)
		}
		if len(records) != 0 {
			return fmt.Errorf("QEMU record remains at %s; restart in qemu mode to reap it", records[0].TurnDir)
		}
		if err := requireInertState(root, gvisorStateDir); err != nil {
			return fmt.Errorf("unverified QEMU state; restart in qemu mode to reconcile it: %w", err)
		}
	case substrate.KVM:
		if err := checkForeignGVisor(root, filepath.Join(cfg.ProjectRoot, gvisorSlots)); err != nil {
			return fmt.Errorf("unverified gvisor state; restart in gvisor mode to reconcile it: %w", err)
		}
	}
	return nil
}

func checkForeignGVisor(root, slots string) error {
	if _, err := stateDirectory(root); err != nil {
		return err
	}
	records := filepath.Join(root, gvisorStateDir)
	entries, err := stateDirectory(records)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) == ".json" || !entry.Type().IsRegular() {
			return fmt.Errorf("unreaped record or unknown state at %s", filepath.Join(records, entry.Name()))
		}
	}
	if err := requireInertState(records, ""); err != nil {
		return err
	}
	return requireInertState(slots, "")
}

func stateDirectory(path string) ([]os.DirEntry, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a state directory", path)
	}
	return os.ReadDir(path)
}

// No record is not proof that no bind remains. A verified empty mount
// inventory lets us preserve regular leftovers without charging a turn slot.
func requireInertState(root, skip string) error {
	entries, err := stateDirectory(root)
	if err != nil {
		return err
	}
	mounts, err := stagingMounts(root)
	if err != nil {
		return err
	}
	for _, mount := range mounts {
		if mount != root {
			return fmt.Errorf("unreconciled mount %s", mount)
		}
	}
	for _, entry := range entries {
		if entry.Name() != skip {
			slog.Warn("inert runtime state retained", "path", filepath.Join(root, entry.Name()))
		}
	}
	return nil
}
