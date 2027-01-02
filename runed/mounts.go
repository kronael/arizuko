package runed

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/kronael/arizuko/container"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/mountsec"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/safefs"
)

const (
	// Where the public web tree appears in the guest, and the one subtree under
	// it that is the platform's rather than a group's (buildMounts states why).
	// Declared here because the mount, its test and
	// `ant/skills/arizuko/SKILL.md` must spell the same path.
	webRoot    = "/var/lib/www"
	webDocsDir = "arizuko"
	// ipcMount is where the agent's ipc dir appears in the guest. Declared here
	// because two readers need the same path: this renderer mounts it, and the
	// gVisor runtime reads the turn socket from it.
	ipcMount        = "/run/ipc"
	gvisorRunDir    = "/run/arizuko"
	gvisorClaudeDir = gvisorRunDir + "/.claude"
	gvisorCodexDir  = gvisorRunDir + "/.codex"
)

// buildMounts renders the mount table's right-hand side: the guest paths of
// runed/README.md § Mounts and the host paths that back them.
// It creates the host side where a missing directory would otherwise be
// materialized by the substrate as root.
func buildMounts(
	cfg *core.Config, folders *groupfolder.Resolver,
	req runedv1.RunRequest, gc core.GroupConfig, groupDir string,
) ([]core.Mount, error) {
	folder := string(req.Folder)
	elevated := req.Elevated
	var m []core.Mount
	inventory, err := container.ReadPackageInventory(cfg.ProjectRoot, req.Packages)
	if err != nil {
		return nil, err
	}

	// EVERY Host path here is the path RUNED sees, never a translated host path.
	// The substrate resolves these itself, in runed's own mount namespace. `hp()` used to map each one through
	// HOST_DATA_DIR because the Docker substrate handed the path to the docker
	// DAEMON, a process on the host — and after the flip that made every turn
	// fail to stage its tree, on every folder, while the fleet reported healthy
	// (BUGS `L368`). HOST_DATA_DIR remains a compose fact; runed does not read it.

	m = append(m, core.Mount{
		Host:      groupDir,
		Container: core.ContainerHome,
	})
	mkSlot(cfg.GroupsDir, groupDir)
	media := filepath.Join(groupDir, "media")
	mkMountSource(media)

	m = append(m, core.Mount{
		Host:      inventory.Core,
		Container: "/opt/arizuko/ant",
		RO:        true,
	})
	for _, product := range inventory.Packages {
		m = append(m, core.Mount{Host: product.Dir, Container: "/opt/arizuko/packages/" + product.Name, RO: true})
	}
	claudeDir, codexDir := gvisorClaudeDir, gvisorCodexDir
	destinations := map[string]string{"skills": claudeDir + "/skills/",
		"hooks": claudeDir + "/hooks/", "bin": "/usr/local/bin/"}
	for _, asset := range inventory.Assets {
		kind, name, _ := strings.Cut(asset.Path, "/")
		if _, err := os.Stat(filepath.Join(groupDir, ".claude", "skills", name, ".disabled")); kind == "skills" && err == nil {
			continue
		}
		m = append(m, core.Mount{Host: filepath.Join(cfg.ProjectRoot, "packages", asset.Package, asset.Path),
			Container: destinations[kind] + name, RO: true})
	}
	var manual []byte
	for _, product := range inventory.Packages {
		data, err := os.ReadFile(filepath.Join(product.Dir, "CLAUDE.md"))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		manual = append(append(manual, data...), '\n')
	}
	ipcDir, err := turnIpcDir(folders, req)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(ipcDir, 0o755); err != nil {
		return nil, err
	}
	manualFile := filepath.Join(ipcDir, "package-CLAUDE.md")
	if err := os.WriteFile(manualFile, manual, 0o644); err != nil {
		return nil, err
	}
	hooks, err := readPackageHooks(cfg.ProjectRoot, req.Packages, ".codex/hooks.json")
	if err != nil {
		return nil, err
	}
	hookData, err := json.Marshal(map[string]any{"hooks": hooks})
	if err != nil {
		return nil, err
	}
	for _, file := range []struct {
		name string
		data []byte
	}{
		// apps and plugins would add tools of the ChatGPT account that no grant
		// covers (BUGS L1140). ant switches them off for its own turn, this for
		// a codex that the agent starts.
		{"config.toml", []byte("[features]\nhooks = true\napps = false\nplugins = false\n")},
		{"hooks.json", hookData},
	} {
		source := filepath.Join(ipcDir, "codex-"+file.name)
		if err := os.WriteFile(source, file.data, 0o644); err != nil {
			return nil, err
		}
		m = append(m, core.Mount{Host: source, Container: "/etc/codex/" + file.name, RO: true})
	}
	m = append(m, core.Mount{Host: manualFile,
		Container: claudeDir + "/CLAUDE.md", RO: true})

	// Every guest gets the world's shared dir at /var/lib/share (writable):
	// a per-world scratch/handoff space all its groups see. Elevated turns
	// (world == "") share the instance-wide groups/share.
	world := worldOf(folder, elevated)
	share := filepath.Join(cfg.GroupsDir, world, "share")
	mkSlot(cfg.GroupsDir, share)
	m = append(m, core.Mount{
		Host:      share,
		Container: "/var/lib/share",
	})

	mkMountSource(filepath.Join(groupDir, ".claude"))

	m = append(m, core.Mount{
		Host:      ipcDir,
		Container: ipcMount,
	})

	// ARIZUKO_DEV is documented as bool ("true" or "1") — parse it as one
	// rather than pinning a single literal spelling (BUGS F74: this compared
	// only "1" while every test and the dashd-playwright README use "true").
	if devMode, _ := strconv.ParseBool(os.Getenv("ARIZUKO_DEV")); devMode {
		m = append(m, core.Mount{Host: filepath.Join(cfg.HostAppDir, "retry"), Container: "/retry", RO: true})
		runnerSrc := filepath.Join(cfg.HostAppDir, "ant", "src")
		if _, err := os.Stat(runnerSrc); err == nil {
			m = append(m, core.Mount{
				Host:      runnerSrc,
				Container: "/app/src",
			})
		}
	}

	// Layered codex mount: per-group writable dir first, then file overmounts for
	// shared creds (auth.json writable, the rest RO). Order matters for volume
	// layering. No os.Stat — HOST paths are resolved by the substrate at spawn time.
	//
	// The group dir mounts UNCONDITIONALLY: it holds the rollouts `codex exec resume`
	// reads (runed/README.md § Mounts). Gating it on HostCodexDir
	// silently broke resume for anyone authenticating with OPENAI_API_KEY —
	// codex wrote its rollout to a guest-local path and every resume
	// afterwards found nothing.
	m, err = appendGVisorHarnessMounts(cfg.GroupsDir, groupDir, m)
	if err != nil {
		return nil, err
	}
	if cfg.HostCodexDir != "" && cfg.ModelGatewayURL == "" {
		m = append(m, stageCodexCreds(cfg.HostCodexDir, ipcDir, codexDir, req)...)
	}
	if cfg.ModelGatewayURL == "" {
		logins, err := stageLogins(ipcDir, req.Secrets)
		if err != nil {
			return nil, err
		}
		m = append(m, logins...)
	}

	if len(gc.Mounts) > 0 {
		add := make([]mountsec.AdditionalMount, len(gc.Mounts))
		for i, cm := range gc.Mounts {
			ro := cm.RO
			add[i] = mountsec.AdditionalMount{HostPath: cm.Host, ContainerPath: cm.Container, Readonly: &ro}
		}
		al := mountsec.Allowlist{NonMainReadOnly: true}
		for _, p := range cfg.MountAllowedRoots {
			al.AllowedRoots = append(al.AllowedRoots, mountsec.AllowedRoot{Path: p})
		}
		for _, v := range mountsec.ValidateAdditionalMounts(add, folder, elevated, al) {
			m = append(m, core.Mount{Host: v.HostPath, Container: v.ContainerPath, RO: v.Readonly})
		}
	}

	// runed/README.md: a folder with the `web:publish` grant (resolved by
	// routd, 5/33-paths-roles) gets RO access to the whole public web tree at /var/lib/www, plus
	// per-group bind-mount slots for the writable web surfaces (~/public_html and
	// ~/private_html). No grant → no writable web surface.
	//
	// The grant decides HOW WIDE the read-only view is, not whether there is one.
	// The whole tree stays a publisher privilege because it is every group's
	// published content, and a group may gate part of its own with an `auth`/`deny`
	// web_routes row that proxyd applies at the edge (proxyd.matchWebRoute) and a
	// bind mount does not — ungating the whole tree would hand every folder a read
	// path around those rows. `pub/arizuko` is not a group's content: it is the doc
	// site `arizuko generate` installs from the image's
	// `template/web/pub/arizuko/` into the instance on every start, and every
	// folder gets a skill whose whole job is to read it (`seedSkills` seeds
	// `ant/skills/arizuko`). So a non-publisher sees that subtree and only it.
	// Gating it too left the skill naming a directory 53 of krons' 59 folders did
	// not have, with no other copy in the guest.
	webHost := filepath.Join(cfg.WebDir, "pub", webDocsDir)
	webTarget := filepath.Join(webRoot, webDocsDir)
	if req.WebPublish {
		webHost, webTarget = filepath.Join(cfg.WebDir, "pub"), webRoot
	}
	if fi, err := os.Stat(webHost); err == nil && fi.IsDir() {
		m = append(m, core.Mount{
			Host:      webHost,
			Container: webTarget,
			RO:        true,
		})
	}

	if req.WebPublish {
		webHome := "/var/lib"
		// ~/public_html: served at /pub/<folder>/ (no auth).
		pubGroupHost := filepath.Join(cfg.WebDir, "pub", folder)
		mkSlot(filepath.Join(cfg.WebDir, "pub"), pubGroupHost)
		m = append(m, core.Mount{
			Host:      pubGroupHost,
			Container: filepath.Join(webHome, "public_html"),
		})

		// ~/private_html: served at /priv/<folder>/ (OAuth/JWT).
		privGroupHost := filepath.Join(cfg.WebDir, "priv", folder)
		mkSlot(filepath.Join(cfg.WebDir, "priv"), privGroupHost)
		m = append(m, core.Mount{
			Host:      privGroupHost,
			Container: filepath.Join(webHome, "private_html"),
		})
	}

	// The all-groups RW mount is an operator-elevation privilege, NOT a folder
	// shape: only an elevated /root turn sees every group's files (spec: root
	// elimination). A normal top-level spawn is a tenant, confined to its own home.
	if elevated {
		m = append(m, core.Mount{
			Host:      cfg.GroupsDir,
			Container: "/var/lib/groups",
		})
	}

	return m, nil
}

// worldOf returns the folder's world (top segment). An elevated (operator
// /root) turn spans all worlds, so it resolves to the instance-wide "".
func worldOf(folder string, elevated bool) string {
	if elevated {
		return ""
	}
	if before, _, ok := strings.Cut(folder, "/"); ok {
		return before
	}
	return folder
}

// HealWebSlots gives the run uid the root-owned entries of the groups under
// webDir's pub and priv, which no agent can write, and logs how many. An agent can swap a directory
// for a symlink during the walk, so each tree is opened as a root of its own.
func HealWebSlots(webDir string) {
	uid, _ := container.RunUID()
	count, failed := 0, 0
	var first error
	keep := func(err error) {
		if !errors.Is(err, fs.ErrNotExist) {
			failed++
			first = cmp.Or(first, err)
		}
	}
	for _, name := range []string{"pub", "priv"} {
		root, err := os.OpenRoot(filepath.Join(webDir, name))
		if err != nil {
			keep(err)
			continue
		}
		// the callback records every error and never stops the walk
		_ = fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				keep(err)
				return nil
			}
			if name == "pub" && path == webDocsDir {
				return fs.SkipDir
			}
			if path == "." {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				keep(err)
				return nil
			}
			if st, ok := info.Sys().(*syscall.Stat_t); !ok || st.Uid != 0 {
				return nil
			}
			if err := root.Lchown(path, uid, uid); err != nil {
				keep(err)
				return nil
			}
			count++
			return nil
		})
		_ = root.Close()
	}
	slog.Info("root-owned web entries given to the agent uid",
		"uid", uid, "count", count, "failed", failed, "err", first)
}

// mkSlot creates a writable mount source and gives each directory it creates below
// root to the run uid.
func mkSlot(root, dir string) {
	if _, err := os.Stat(dir); err == nil {
		return
	}
	uid, _ := container.RunUID()
	err := os.MkdirAll(root, 0o755)
	if err == nil {
		err = safefs.MkdirAll(root, dir, 0o755, uid)
	}
	if err != nil {
		slog.Error("mount source not created for the agent uid", "path", dir, "uid", uid, "err", err)
	}
}

// turnIpcDir is the host side of the guest's /run/ipc: the turn's own dir, where
// routd binds this turn's MCP socket and this renderer writes the turn's files.
func turnIpcDir(folders *groupfolder.Resolver, req runedv1.RunRequest) (string, error) {
	ipcDir, err := folders.IpcPath(string(req.Folder))
	if err != nil {
		return "", err
	}
	return groupfolder.TurnIpcDir(ipcDir, req.TurnID), nil
}

// renderedIpcFiles are the files buildMounts writes into the turn's ipc dir;
// endCodexStage deletes them with the staged credentials.
var renderedIpcFiles = []string{"package-CLAUDE.md", "codex-config.toml", "codex-hooks.json"}

// codexStagePrefix names the per-turn copies of the host codex credentials in
// the turn's ipc dir. endCodexStage deletes them when the turn ends.
const codexStagePrefix = "codex-cred-"

// codexLoginFile is the one staged file the guest may write: codex and pi rotate
// the OAuth refresh token in place, and endCodexStage carries the rotation back.
const codexLoginFile = "auth.json"

// codexConfigFile is the operator's codex config: an interactive run stages
// none, because codex would load the MCP servers it names into the terminal UI.
const codexConfigFile = "config.toml"

// stageCodexCreds copies each host codex credential file into ipcDir, owned by
// the agent's uid, and returns the mounts over ~/.codex. auth.json is mode 0600,
// mounted read-write, and takes the operator file's modification time, so a later
// mtime on the copy means the guest wrote it; every other file is 0400 and
// read-only. The host files are an operator's own 0600 files; the guest uid
// cannot open them, and widening them would touch the operator's home. A file
// that is absent is skipped (codex reads what exists); one that cannot be staged
// is named in the log and left out, because a mount the uid cannot read reads as
// "not logged in". An interactive run gets no config.toml, and a turn that
// carries the user's own Codex login (stageLogins) no auth.json.
func stageCodexCreds(hostCodexDir, ipcDir, codexDir string, req runedv1.RunRequest) []core.Mount {
	uid, _ := container.RunUID()
	var out []core.Mount
	for _, name := range container.CodexCredMounts {
		if req.Interactive && name == codexConfigFile {
			continue
		}
		if name == codexLoginFile && req.Secrets["CODEX_AUTH_JSON"] != "" {
			continue
		}
		src := filepath.Join(hostCodexDir, name)
		data, err := os.ReadFile(src)
		if os.IsNotExist(err) {
			continue
		}
		writable := name == codexLoginFile
		mode := os.FileMode(0o400)
		if writable {
			mode = 0o600
		}
		dst := filepath.Join(ipcDir, codexStagePrefix+name)
		if err == nil {
			_ = os.Remove(dst)
			err = os.WriteFile(dst, data, mode)
		}
		if err == nil {
			err = os.Chmod(dst, mode)
		}
		if err == nil {
			err = os.Chown(dst, uid, uid)
		}
		if err == nil && writable {
			var fi os.FileInfo
			if fi, err = os.Stat(src); err == nil {
				err = os.Chtimes(dst, fi.ModTime(), fi.ModTime())
			}
		}
		if err != nil {
			_ = os.Remove(dst)
			slog.Error("codex credential not staged for the agent; codex in the guest will report 'not logged in'",
				"file", name, "uid", uid, "err", err)
			continue
		}
		out = append(out, core.Mount{
			Host:      dst,
			Container: filepath.Join(codexDir, name),
			RO:        !writable,
		})
	}
	return out
}

// endCodexStage closes one turn on the borrowed login: it carries the guest's
// refreshed auth.json back to the operator, then deletes the staged copies and
// the rendered files. The same conditions as buildMounts gate the write-back;
// with them unmet nothing was staged. routd removes the socket and the dir; the
// dir is removed here too when no socket is left in it, as after an interactive
// run whose CLI gave up first.
func endCodexStage(cfg *core.Config, ipcDir string) {
	if cfg.HostCodexDir != "" && cfg.ModelGatewayURL == "" {
		writeBackCodexLogin(cfg.HostCodexDir, ipcDir)
	}
	removeCodexStage(ipcDir)
	for _, name := range renderedIpcFiles {
		_ = os.Remove(filepath.Join(ipcDir, name))
	}
	// a dir with a socket in it refuses the removal, which is the intent
	_ = os.Remove(ipcDir)
}

// turnDirName is the shape groupfolder.TurnIpcDir gives a turn's dir.
var turnDirName = regexp.MustCompile(`^t-[0-9a-f]{12}$`)

// SweepTurnDirs removes the turn dirs, untouched since before, that no live
// spawn of their folder owns, and answers how many. A turn killed with the
// daemons leaves its dir, credential copies included. before must leave routd
// and `arizuko ant` time to claim a run for a dir they have just made.
func (m *Manager) SweepTurnDirs(ctx context.Context, before time.Time) (int, error) {
	root := m.cfg.IpcDir
	removed := 0
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			// a turn dir can vanish under the walk as its own turn ends
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if !entry.IsDir() || !turnDirName.MatchString(entry.Name()) {
			return nil
		}
		// A turn dir holds files alone; a group can carry a name of this shape.
		if held, err := os.ReadDir(path); err != nil || slices.ContainsFunc(held, os.DirEntry.IsDir) {
			return err
		}
		info, err := entry.Info()
		if err != nil || !info.ModTime().Before(before) {
			return fs.SkipDir
		}
		folder, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return err
		}
		live, err := m.db.LiveSpawnsInFolder(ctx, folder)
		if err != nil {
			return err
		}
		for _, spawn := range live {
			if groupfolder.TurnIpcDir(filepath.Dir(path), spawn.TurnID) == path {
				return fs.SkipDir
			}
		}
		endCodexStage(m.cfg, path)
		if err := os.RemoveAll(path); err != nil {
			return err
		}
		removed++
		return fs.SkipDir
	})
	return removed, err
}

// writeBackCodexLogin replaces HOST_CODEX_DIR/auth.json with the staged copy when
// the guest rewrote it: the copy is newer than the operator file (stageCodexCreds
// gave it the operator's mtime, so an operator who changed the file during the
// turn is never overwritten by the older copy), its bytes differ, and it is a
// usable login. A copy that is not usable (a torn write from a killed guest) is
// named and dropped. The replace is a rename of a temporary file in the same
// directory, so a reader never sees half a file, and keeps the operator file's
// owner, group and mode. A failure is logged and does not fail the turn.
func writeBackCodexLogin(hostCodexDir, ipcDir string) {
	staged := filepath.Join(ipcDir, codexStagePrefix+codexLoginFile)
	stagedInfo, err := os.Stat(staged)
	if err != nil {
		return
	}
	operator := filepath.Join(hostCodexDir, codexLoginFile)
	operatorInfo, err := os.Stat(operator)
	if err != nil {
		slog.Error("codex login refreshed in the guest but not written back; the next turn will present the stale token",
			"file", operator, "err", err)
		return
	}
	if !stagedInfo.ModTime().After(operatorInfo.ModTime()) {
		return
	}
	data, err := os.ReadFile(staged)
	if err != nil {
		slog.Error("staged codex login unreadable; the next turn will present the stale token",
			"file", staged, "err", err)
		return
	}
	old, err := os.ReadFile(operator)
	if err == nil && bytes.Equal(data, old) {
		return
	}
	if !usableCodexLogin(data) {
		slog.Error("staged codex login is not a usable login (torn write?); not written back",
			"file", staged)
		return
	}
	if err := replaceFile(operator, data, operatorInfo); err != nil {
		slog.Error("codex login refreshed in the guest but not written back; the next turn will present the stale token",
			"file", operator, "err", err)
	}
}

// usableCodexLogin reports whether data is a JSON object carrying a non-empty
// refresh token (ChatGPT login) or a non-empty OPENAI_API_KEY.
func usableCodexLogin(data []byte) bool {
	var login struct {
		Tokens *struct {
			RefreshToken any `json:"refresh_token"`
		} `json:"tokens"`
		APIKey any `json:"OPENAI_API_KEY"`
	}
	if json.Unmarshal(data, &login) != nil {
		return false
	}
	if s, ok := login.APIKey.(string); ok && s != "" {
		return true
	}
	if login.Tokens != nil {
		s, ok := login.Tokens.RefreshToken.(string)
		return ok && s != ""
	}
	return false
}

// replaceFile atomically replaces path with data, giving the new file the
// owner, group and mode of the file it replaces (like).
func replaceFile(path string, data []byte, like os.FileInfo) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-")
	if err != nil {
		return err
	}
	// gone after a successful rename; otherwise it removes the leftover
	defer os.Remove(tmp.Name()) //nolint:errcheck
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Chmod(like.Mode().Perm())
	}
	if st, ok := like.Sys().(*syscall.Stat_t); ok && err == nil {
		err = tmp.Chown(int(st.Uid), int(st.Gid))
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// removeCodexStage deletes the staged credential copies of one turn.
func removeCodexStage(ipcDir string) {
	for _, name := range container.CodexCredMounts {
		_ = os.Remove(filepath.Join(ipcDir, codexStagePrefix+name))
	}
}

// mkMountSource creates a mount's host side. A failure is named and not fatal
// here: the mount still goes into the plan, and stageTargets refuses the turn by
// path, which is where the operator can see which one is missing (BUGS L368).
func mkMountSource(path string) {
	if err := os.MkdirAll(path, 0o755); err != nil {
		slog.Warn("mount source not created", "path", path, "err", err)
	}
}
