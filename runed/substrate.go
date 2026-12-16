package runed

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/substrate"
)

func NewRuntime(cfg *core.Config, folders *groupfolder.Resolver) (Runtime, substrate.Profile, error) {
	if _, err := substrate.ParseSelection(os.LookupEnv(substrate.SelectionEnv)); err != nil {
		return nil, substrate.Profile{}, err
	}
	return NewGVisorRuntime(cfg, folders)
}

func vmStateRoot(cfg *core.Config) string {
	return core.EnvOr(envVMDir, filepath.Join(cfg.ProjectRoot, "vms"))
}

func stateDirectory(path string) ([]os.DirEntry, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("runtime state %s is not a plain directory", path)
	}
	return os.ReadDir(path)
}
