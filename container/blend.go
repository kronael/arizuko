package container

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/kronael/arizuko/safefs"
	"golang.org/x/sys/unix"
)

type Product struct {
	Name string
	Dir  string
}

type Blended struct {
	Name     string
	Manifest map[string][]string
}

const settingsRel = ".claude/settings.json"

// ManifestGroupFiles is the receipt kind that lists the group/ files a
// package wrote into a group folder.
const ManifestGroupFiles = "group_seed"

// keepListFile is the group's own list of paths a blend leaves alone. The
// group writes it, so it is read capped and through safefs.
const (
	keepListFile = ".package-keep"
	maxKeepList  = 64 << 10
)

// A write that replaces a group file's different bytes first copies them to
// <group>/.package-backup/<run>/<rel>, so the operator can carry a local edit
// back into the package. A run directory stays backupKeep, then the next
// blend reaps it.
const (
	backupDir  = ".package-backup"
	backupKeep = 30 * 24 * time.Hour
	backupTime = "20060102T150405"
)

func reapBackups(groupsDir, groupDir string) {
	dir, err := safefs.Pin(groupsDir, filepath.Join(groupDir, backupDir))
	if err != nil {
		if !os.IsNotExist(err) {
			slog.Warn("package backups not read", "group", groupDir, "err", err)
		}
		return
	}
	defer dir.Close() //nolint:errcheck // O_PATH fd holds no data
	pinned := fmt.Sprintf("/proc/self/fd/%d", dir.Fd())
	runs, _ := os.ReadDir(pinned)
	for _, run := range runs {
		if at, err := time.Parse(backupTime, run.Name()); err == nil && time.Since(at) > backupKeep {
			if err := os.RemoveAll(filepath.Join(pinned, run.Name())); err != nil {
				slog.Warn("old package backup not removed", "run", run.Name(), "err", err)
			}
		}
	}
}

func productFiles(dir string) ([]string, error) {
	dir = filepath.Join(dir, "group")
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return nil, nil
	}
	var rels []string
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == filepath.Join(dir, ManifestFile) {
			return nil
		}
		if d.IsDir() || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		rel, rerr := filepath.Rel(dir, p)
		if rerr != nil {
			return rerr
		}
		rels = append(rels, filepath.ToSlash(rel))
		return nil
	})
	sort.Strings(rels)
	return rels, err
}

type plan struct {
	settings  []int
	verbatim  map[string]int
	overrides []string
}

func buildPlan(mix []Product) (*plan, error) {
	p := &plan{verbatim: map[string]int{}}
	for i, prod := range mix {
		if _, err := ReadProductManifest(prod.Dir); err != nil {
			return nil, err
		}
		rels, err := productFiles(prod.Dir)
		if err != nil {
			return nil, fmt.Errorf("read product %s: %w", prod.Name, err)
		}
		for _, rel := range rels {
			switch {
			case rel == settingsRel:
				p.settings = append(p.settings, i)
			case strings.HasPrefix(rel, "migrations/"):
				return nil, fmt.Errorf("%s: %s ships it, and nothing runs a product's migrations/ — "+
					"put the instructions in the product's CLAUDE.md or a skill, which the agent reads (container/README.md)", rel, prod.Name)
			case rel == "tasks.toml":
				return nil, fmt.Errorf("%s: %s ships it, and nothing reads a product's tasks.toml — "+
					"a scheduled task is a scheduled_tasks row, so create it with schedule_task, the dashboard "+
					"or POST /v1/tasks, or have the product's CLAUDE.md tell the agent to (container/README.md)", rel, prod.Name)
			default:
				if owner, taken := p.verbatim[rel]; taken {
					p.overrides = append(p.overrides, fmt.Sprintf("%s overrides %s on group/%s", prod.Name, mix[owner].Name, rel))
				}
				p.verbatim[rel] = i
			}
		}
	}
	return p, nil
}

// readKeepList reads <groupDir>/.package-keep: one group-relative path per
// line, `#` starts a comment line. The group writes the list, so one that cannot
// be read keeps nothing and does not stop the sync of the other groups.
func readKeepList(groupsDir, groupDir string) map[string]bool {
	path := filepath.Join(groupDir, keepListFile)
	b, err := safefs.ReadFile(groupsDir, path, maxKeepList)
	if err != nil {
		if !os.IsNotExist(err) {
			slog.Warn("keep list not read; the packages write every file", "path", path, "err", err)
		}
		return nil
	}
	keep := map[string]bool{}
	for line := range strings.SplitSeq(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		keep[filepath.ToSlash(filepath.Clean(line))] = true
	}
	return keep
}

// UnmanagedPaths lists the existing group files the mix would write that the
// previous blend did not: managed lists what that blend wrote. A path the
// group keeps is not listed.
func UnmanagedPaths(groupsDir, groupDir string, mix []Product, managed []string) ([]string, error) {
	p, err := buildPlan(mix)
	if err != nil {
		return nil, err
	}
	keep := readKeepList(groupsDir, groupDir)
	var paths []string
	for _, rel := range slices.Sorted(maps.Keys(p.verbatim)) {
		if keep[rel] || slices.Contains(managed, rel) {
			continue
		}
		if _, err := os.Lstat(filepath.Join(groupDir, filepath.FromSlash(rel))); err == nil {
			paths = append(paths, rel)
		}
	}
	return paths, nil
}

// BlendProducts writes a group's package payload: every group/ file of the
// mix, rewritten to the last provider's bytes on every call, and removes a
// managed file no package ships any more. A path the group keeps is neither
// written, removed nor listed. Each Blended lists the files its
// package won under ManifestGroupFiles; the strings name each path a later
// package took from an earlier one.
func BlendProducts(groupsDir, groupDir string, mix []Product, managed []string) ([]Blended, []string, error) {
	p, err := buildPlan(mix)
	if err != nil {
		return nil, nil, err
	}
	keep := readKeepList(groupsDir, groupDir)
	reapBackups(groupsDir, groupDir)
	runDir := filepath.Join(groupDir, backupDir, time.Now().UTC().Format(backupTime))
	out := make([]Blended, len(mix))
	for i := range mix {
		out[i] = Blended{Name: mix[i].Name, Manifest: map[string][]string{}}
	}
	for _, rel := range slices.Sorted(maps.Keys(p.verbatim)) {
		if keep[rel] {
			slog.Info("package file kept by the group", "group", groupDir, "path", rel)
			continue
		}
		i := p.verbatim[rel]
		b, err := os.ReadFile(filepath.Join(mix[i].Dir, "group", filepath.FromSlash(rel)))
		if err != nil {
			return nil, nil, err
		}
		if err := writeIfDifferent(groupsDir, groupDir, rel, b, runDir); err != nil {
			return nil, nil, err
		}
		out[i].Manifest[ManifestGroupFiles] = append(out[i].Manifest[ManifestGroupFiles], rel)
	}
	for _, rel := range managed {
		if _, shipped := p.verbatim[rel]; !shipped && !keep[rel] {
			if err := removeGroupFile(groupsDir, filepath.Join(groupDir, filepath.FromSlash(rel))); err != nil && !os.IsNotExist(err) {
				return nil, nil, err
			}
		}
	}
	err = blendSettings(groupsDir, groupDir, mix, p, out, runDir)
	if _, serr := os.Stat(runDir); serr == nil {
		p.overrides = append(p.overrides, "replaced local edits, copies in "+runDir)
	}
	return out, p.overrides, err
}

func blendSettings(groupsDir, groupDir string, mix []Product, p *plan, out []Blended, runDir string) error {
	if len(p.settings) == 0 {
		return nil
	}
	merged := map[string]any{}
	owner := map[string]string{}
	for _, i := range p.settings {
		b, err := os.ReadFile(filepath.Join(mix[i].Dir, "group", filepath.FromSlash(settingsRel)))
		if err != nil {
			return err
		}
		var s map[string]any
		if err := json.Unmarshal(b, &s); err != nil {
			return fmt.Errorf("%s %s: %w", mix[i].Name, settingsRel, err)
		}
		var names []string
		for k := range s {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, k := range names {
			if k == "hooks" {
				continue
			}

			if k == "mcpServers" {
				return fmt.Errorf("%s %s: mcpServers reaches nothing — a product's MCP server must register as an arizuko connector in connectors.toml (EXTENDING.md); remove the key", mix[i].Name, settingsRel)
			}
			if prev, dup := owner[k]; dup {
				return fmt.Errorf("settings.json %q: both %s and %s set it — a key collision refuses the mix", k, prev, mix[i].Name)
			}
			owner[k] = mix[i].Name
			merged[k] = s[k]
			out[i].Manifest["setting"] = append(out[i].Manifest["setting"], k)
		}
	}
	path := filepath.Join(groupDir, filepath.FromSlash(settingsRel))
	cur := map[string]any{}
	if b, err := readGroupFile(groupsDir, path); err == nil {
		if err := json.Unmarshal(b, &cur); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	for k, v := range merged {
		if _, taken := cur[k]; !taken {
			cur[k] = v
		}
	}
	b, err := json.MarshalIndent(cur, "", "  ")
	if err != nil {
		return err
	}
	return writeIfDifferent(groupsDir, groupDir, settingsRel, append(b, '\n'), runDir)
}

// maxGroupFile caps the read of a file that an agent can write.
const maxGroupFile = 16 << 20

// readGroupFile reads a file of a group folder. The agent can put a link, a pipe
// or a device there: that reads as no file, and the write then replaces it.
func readGroupFile(groupsDir, path string) ([]byte, error) {
	b, err := safefs.ReadFile(groupsDir, path, maxGroupFile)
	if errors.Is(err, unix.ELOOP) || errors.Is(err, safefs.ErrNotRegular) {
		slog.Warn("group file is no regular file; the package replaces it", "path", path, "err", err)
		return nil, fs.ErrNotExist
	}
	return b, err
}

func removeGroupFile(groupsDir, path string) error {
	dir, err := safefs.Pin(groupsDir, filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close() //nolint:errcheck // O_PATH fd holds no data
	return os.Remove(fmt.Sprintf("/proc/self/fd/%d/%s", dir.Fd(), filepath.Base(path)))
}

func writeGroupFile(groupsDir, path string, b []byte) error {
	if err := safefs.MkdirAll(groupsDir, filepath.Dir(path), 0o755, -1); err != nil {
		return err
	}
	return safefs.WriteFile(groupsDir, path, b, 0o644)
}

func writeIfDifferent(groupsDir, groupDir, rel string, b []byte, runDir string) error {
	path := filepath.Join(groupDir, filepath.FromSlash(rel))
	if cur, err := readGroupFile(groupsDir, path); err == nil {
		if bytes.Equal(cur, b) {
			return nil
		}
		if err := writeGroupFile(groupsDir, filepath.Join(runDir, filepath.FromSlash(rel)), cur); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	return writeGroupFile(groupsDir, path, b)
}
