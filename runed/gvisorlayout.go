package runed

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/kronael/arizuko/container"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/safefs"
)

func appendGVisorHarnessMounts(groups, home string, mounts []core.Mount) ([]core.Mount, error) {
	uid, _ := container.RunUID()
	for _, state := range []core.Mount{
		{Host: ".claude/projects", Container: gvisorClaudeDir + "/projects"},
		{Host: ".codex/sessions", Container: gvisorCodexDir + "/sessions"},
		{Host: ".codex/archived_sessions", Container: gvisorCodexDir + "/archived_sessions"},
	} {
		state.Host = filepath.Join(home, state.Host)
		if err := safefs.MkdirAll(groups, state.Host, 0o755, uid); err != nil {
			return nil, err
		}
		mounts = append(mounts, state)
	}
	mounts = append(mounts, core.Mount{
		Host: filepath.Join(home, ".claude/settings.json"), Container: gvisorClaudeDir + "/settings.json", RO: true,
	})
	selected := make(map[string]bool, len(mounts))
	for _, mount := range mounts {
		selected[mount.Container] = true
	}
	dir := filepath.Join(home, ".claude/skills")
	skills, err := safefs.OpenFile(groups, dir, os.O_RDONLY, 0)
	if os.IsNotExist(err) {
		return mounts, nil
	}
	if err != nil {
		return nil, err
	}
	defer skills.Close() //nolint:errcheck // source enumeration holds no writes
	entries, err := skills.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		target := filepath.Join(gvisorClaudeDir, "skills", entry.Name())
		if entry.IsDir() && !selected[target] {
			mounts = append(mounts, core.Mount{Host: filepath.Join(dir, entry.Name()), Container: target})
		}
	}
	return mounts, nil
}

// Docker must never resolve a bind destination through another bind's source.
// Even a read-only bind can alias tenant files writable from a different view.
func validateGVisorTargets(mounts []core.Mount) error {
	targets := map[string]bool{guestTmp: true}
	for _, m := range mounts {
		p := m.Container
		if !filepath.IsAbs(p) || filepath.Clean(p) != p || p == "/" || targets[p] {
			return fmt.Errorf("invalid or duplicate gVisor mount destination %q", p)
		}
		targets[p] = true
	}
	targets[ipcMount] = true
	for target := range targets {
		for p := filepath.Dir(target); p != "/"; p = filepath.Dir(p) {
			if targets[p] {
				return fmt.Errorf("gVisor mount destination %q is nested under %q", target, p)
			}
		}
	}
	return nil
}
