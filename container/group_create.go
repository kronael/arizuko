package container

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/tasks"
)

// ErrGroupSetup marks the failure of the directory half of CreateGroup. The
// folder exists by then, and the next call for it finishes the setup.
var ErrGroupSetup = errors.New("group directory setup failed")

// CreateGroup is the one body of a group creation. The groups row, its default
// task rows, the member edge and `also` (the caller's own rows) commit in ONE
// batch; at is the marker version the caller's authority check read, or "".
//
// Only that batch is atomic. The directory and the git repository are made
// AFTER it, on every call, creator or not: both steps are idempotent, so a
// retry after a failed SetupGroup finishes what the first call left, and a
// caller that lost the race to create the folder runs them over the winner's
// directory without removing anything in it. created is false when the folder
// was already there.
func CreateGroup(ctx context.Context, s *store.Store, cfg *core.Config, g core.Group,
	at objstore.Version, also ...objstore.Write) (created bool, err error) {
	row, err := groups.GroupCreateWrite(g)
	if err != nil {
		return false, err
	}
	seeded, err := tasks.DefaultTaskWrites(g.Folder, g.Folder)
	if err != nil {
		return false, err
	}
	writes := append([]objstore.Write{row}, seeded...)
	created, err = acl.SeedMemberRole(ctx, s, g.Folder, at, append(writes, also...)...)
	if err != nil {
		return false, err
	}
	if err := SetupGroup(cfg, g.Folder); err != nil {
		return created, fmt.Errorf("%w for %s: %w", ErrGroupSetup, g.Folder, err)
	}
	ensureGroupGitRepo(filepath.Join(cfg.GroupsDir, g.Folder))
	return created, nil
}

// ensureGroupGitRepo git-inits groupDir + seeds a .gitignore when neither
// exists, then gives the new files to the group uid: a CLI run as root would
// leave a .git the agent cannot commit into. Non-fatal: a missing git binary or
// dir leaves the group untracked.
func ensureGroupGitRepo(groupDir string) {
	if _, err := os.Stat(filepath.Join(groupDir, ".git")); err == nil {
		return
	}
	if err := exec.Command("git", "init", groupDir).Run(); err != nil {
		return // git unavailable or dir missing — non-fatal
	}
	defer warnChown(groupDir)
	gitignore := filepath.Join(groupDir, ".gitignore")
	if _, err := os.Stat(gitignore); err == nil {
		return
	}
	lines := []string{"diary/", "episodes/", "users/", "logs/", "media/", "tmp/", "*.jl"}
	if err := os.WriteFile(gitignore, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		slog.Warn("group .gitignore not written; the agent's commits pick up its own runtime files",
			"path", gitignore, "err", err)
	}
}
