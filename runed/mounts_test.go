package runed

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kronael/arizuko/container"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/runed/runstore"
	"github.com/kronael/arizuko/types"
)

// fhsConfig is the shared fixture for the mount-layout tests: a data dir with
// the FHS directories the renderer expects, and its resolver.
func fhsConfig(t *testing.T) (*core.Config, *groupfolder.Resolver) {
	t.Helper()
	tmp := t.TempDir()
	cfg := &core.Config{
		GroupsDir:   filepath.Join(tmp, "groups"),
		IpcDir:      filepath.Join(tmp, "ipc"),
		HostAppDir:  filepath.Join(tmp, "app"),
		WebDir:      filepath.Join(tmp, "web"),
		ProjectRoot: tmp,
	}
	initializeRenderCore(t, cfg)
	os.MkdirAll(cfg.GroupsDir, 0o755)
	os.MkdirAll(cfg.IpcDir, 0o755)
	os.MkdirAll(filepath.Join(cfg.WebDir, "pub"), 0o755)
	return cfg, &groupfolder.Resolver{GroupsDir: cfg.GroupsDir, IpcDir: cfg.IpcDir}
}

// findMount returns the mount whose guest path matches, or nil.
func findMount(mounts []core.Mount, guest string) *core.Mount {
	for i, m := range mounts {
		if m.Container == guest {
			return &mounts[i]
		}
	}
	return nil
}

// indexOfMount returns the position of the first mount with the matching
// container path, or -1.
func indexOfMount(mounts []core.Mount, guest string) int {
	for i, m := range mounts {
		if m.Container == guest {
			return i
		}
	}
	return -1
}

// TestBuildMounts_FHSPaths verifies the v0.45.11 FHS rename: platform
// mounts land at canonical paths and per-group web slots are bind-mounted
// from the unified web tree.
func TestBuildMounts_FHSPaths(t *testing.T) {
	cfg, folders := fhsConfig(t)

	req := runedv1.RunRequest{Packages: []string{"core"}, Folder: "atlas/support", WebPublish: true}
	groupDir := filepath.Join(cfg.GroupsDir, string(req.Folder))
	os.MkdirAll(groupDir, 0o755)
	mounts := mustBuildMounts(t, cfg, folders, req, core.GroupConfig{}, groupDir)

	cases := []struct {
		container string
		wantRO    bool
		wantHost  string
	}{
		{"/opt/arizuko/ant", true, filepath.Join(cfg.ProjectRoot, "packages", "core")},
		{"/run/ipc", false, ""},                           // host varies
		{webRoot, true, filepath.Join(cfg.WebDir, "pub")}, // RO whole pub tree
		{"/var/lib/public_html", false, ""},               // ~/public_html bind
		{"/var/lib/private_html", false, ""},              // ~/private_html bind
		{core.ContainerHome, false, groupDir},             // group home
	}
	for _, c := range cases {
		m := findMount(mounts, c.container)
		if m == nil {
			t.Errorf("missing mount %q", c.container)
			continue
		}
		if m.RO != c.wantRO {
			t.Errorf("mount %q: RO=%v want %v", c.container, m.RO, c.wantRO)
		}
		if c.wantHost != "" && m.Host != c.wantHost {
			t.Errorf("mount %q: Host=%q want %q", c.container, m.Host, c.wantHost)
		}
	}
}

// TestBuildMounts_NoLegacyWorkspace ensures no /workspace/* paths remain
// in the mount table. Regression guard for the v0.45.11 FHS rename.
func TestBuildMounts_NoLegacyWorkspace(t *testing.T) {
	tmp := t.TempDir()
	cfg := &core.Config{
		GroupsDir:   filepath.Join(tmp, "groups"),
		IpcDir:      filepath.Join(tmp, "ipc"),
		HostAppDir:  filepath.Join(tmp, "app"),
		WebDir:      filepath.Join(tmp, "web"),
		ProjectRoot: tmp,
	}
	os.MkdirAll(cfg.GroupsDir, 0o755)
	os.MkdirAll(cfg.IpcDir, 0o755)
	os.MkdirAll(filepath.Join(cfg.WebDir, "pub"), 0o755)
	folders := &groupfolder.Resolver{GroupsDir: cfg.GroupsDir, IpcDir: cfg.IpcDir}

	for _, folder := range []string{"main", "atlas", "atlas/support"} {
		req := runedv1.RunRequest{Packages: []string{"core"}, Folder: types.Folder(folder), Elevated: folder == "main"}
		groupDir := filepath.Join(cfg.GroupsDir, folder)
		os.MkdirAll(groupDir, 0o755)
		mounts := mustBuildMounts(t, cfg, folders, req, core.GroupConfig{}, groupDir)
		for _, m := range mounts {
			if strings.HasPrefix(m.Container, "/workspace/") {
				t.Errorf("folder %q: legacy /workspace/ mount %q", folder, m.Container)
			}
		}
	}
}

// The agent's /opt/arizuko must be the staged release, NEVER HOST_APP_DIR.
// Both paths existed and both were called /opt/arizuko: routd and runed read the
// image while the agent — the only path that rewrites a live group's skills —
// read the developer's checkout, so an uncommitted edit migrated the fleet
// (BUGS M1). A same-path assertion alone would not catch a regression here,
// because on a dev box the two directories hold the same bytes.
func TestBuildMounts_AgentSrcIsStagedNotHostCheckout(t *testing.T) {
	cfg, folders := fhsConfig(t)
	cfg.HostAppDir = "/home/dev/checkout"
	req := runedv1.RunRequest{Packages: []string{"core"}, Folder: "atlas/support"}
	groupDir := filepath.Join(cfg.GroupsDir, string(req.Folder))
	os.MkdirAll(groupDir, 0o755)

	m := findMount(mustBuildMounts(t, cfg, folders, req, core.GroupConfig{}, groupDir), "/opt/arizuko/ant")
	if m == nil {
		t.Fatal("no /opt/arizuko mount; an agent without it cannot migrate")
	}
	if m.Host == cfg.HostAppDir {
		t.Error("agent mounts HOST_APP_DIR — an uncommitted edit reaches every live group")
	}
	if want := filepath.Join(cfg.ProjectRoot, "packages", "core"); m.Host != want {
		t.Errorf("agent source = %q, want the staged copy %q", m.Host, want)
	}
	if !m.RO {
		t.Error("the staged release must be read-only; an agent may not rewrite it")
	}
}

// ARIZUKO_DEV is documented as bool ("true" or "1"); every test setup and the
// dashd-playwright README spell it "true", so the runner must honor that
// spelling, not just "1" (BUGS F74).
func TestBuildMounts_ArizukoDevAcceptsTrueSpelling(t *testing.T) {
	cfg, folders := fhsConfig(t)
	if err := os.MkdirAll(filepath.Join(cfg.HostAppDir, "ant", "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ARIZUKO_DEV", "true")

	req := runedv1.RunRequest{Packages: []string{"core"}, Folder: "atlas/support"}
	groupDir := filepath.Join(cfg.GroupsDir, string(req.Folder))
	os.MkdirAll(groupDir, 0o755)

	mounts := mustBuildMounts(t, cfg, folders, req, core.GroupConfig{}, groupDir)
	if m := findMount(mounts, "/retry"); m == nil || m.Host != filepath.Join(cfg.HostAppDir, "retry") || !m.RO {
		t.Errorf("ARIZUKO_DEV=true retry mount = %+v", m)
	}
	if m := findMount(mounts, "/app/src"); m == nil {
		t.Error("ARIZUKO_DEV=true did not mount ant/src; runner accepted only the literal \"1\"")
	}
}

func TestBuildMounts_RetrySourceIsDevOnly(t *testing.T) {
	cfg, folders := fhsConfig(t)
	req := runedv1.RunRequest{Packages: []string{"core"}, Folder: "atlas/support"}
	groupDir := filepath.Join(cfg.GroupsDir, string(req.Folder))
	os.MkdirAll(groupDir, 0o755)

	for _, dev := range []string{"1", "false"} {
		t.Run(dev, func(t *testing.T) {
			t.Setenv("ARIZUKO_DEV", dev)
			m := findMount(mustBuildMounts(t, cfg, folders, req, core.GroupConfig{}, groupDir), "/retry")
			if dev == "false" {
				if m != nil {
					t.Errorf("release retry mount = %+v, want none", m)
				}
				return
			}
			if m == nil || m.Host != filepath.Join(cfg.HostAppDir, "retry") || !m.RO {
				t.Errorf("dev retry mount = %+v, want read-only host retry source", m)
			}
		})
	}
}

// TestBuildMounts_WWWBeforeHomeSlot asserts the RO /var/lib/www mount
// appears in argv BEFORE the home-relative public_html/private_html
// mounts. Docker applies bind mounts in argv order; getting these
// reversed could shadow a slot under the RO whole-tree mount.
func TestBuildMounts_WWWBeforeHomeSlot(t *testing.T) {
	tmp := t.TempDir()
	cfg := &core.Config{
		GroupsDir:   filepath.Join(tmp, "groups"),
		IpcDir:      filepath.Join(tmp, "ipc"),
		HostAppDir:  filepath.Join(tmp, "app"),
		WebDir:      filepath.Join(tmp, "web"),
		ProjectRoot: tmp,
	}
	os.MkdirAll(cfg.GroupsDir, 0o755)
	os.MkdirAll(cfg.IpcDir, 0o755)
	os.MkdirAll(filepath.Join(cfg.WebDir, "pub"), 0o755)
	folders := &groupfolder.Resolver{GroupsDir: cfg.GroupsDir, IpcDir: cfg.IpcDir}

	req := runedv1.RunRequest{Packages: []string{"core"}, Folder: "atlas", WebPublish: true}
	groupDir := filepath.Join(cfg.GroupsDir, string(req.Folder))
	os.MkdirAll(groupDir, 0o755)
	mounts := mustBuildMounts(t, cfg, folders, req, core.GroupConfig{}, groupDir)

	wwwIdx := indexOfMount(mounts, webRoot)
	pubIdx := indexOfMount(mounts, "/var/lib/public_html")
	privIdx := indexOfMount(mounts, "/var/lib/private_html")
	if wwwIdx < 0 || pubIdx < 0 || privIdx < 0 {
		t.Fatalf("expected www + public_html + private_html mounts; got www=%d pub=%d priv=%d", wwwIdx, pubIdx, privIdx)
	}
	if wwwIdx > pubIdx || wwwIdx > privIdx {
		t.Errorf("/var/lib/www mount must precede home-slot mounts (www=%d pub=%d priv=%d)", wwwIdx, pubIdx, privIdx)
	}
}

// TestBuildMounts_HomeSlotsCreatesPerGroupDirs ensures the per-group
// web/pub/<folder>/ and web/priv/<folder>/ subdirs are created as a
// side-effect of buildMounts (defensive — onbod/SetupGroup also creates
// them, but the spawn path must not fail when they're missing).
func TestBuildMounts_HomeSlotsCreatesPerGroupDirs(t *testing.T) {
	tmp := t.TempDir()
	cfg := &core.Config{
		GroupsDir:   filepath.Join(tmp, "groups"),
		IpcDir:      filepath.Join(tmp, "ipc"),
		HostAppDir:  filepath.Join(tmp, "app"),
		WebDir:      filepath.Join(tmp, "web"),
		ProjectRoot: tmp,
	}
	os.MkdirAll(cfg.GroupsDir, 0o755)
	os.MkdirAll(cfg.IpcDir, 0o755)
	folders := &groupfolder.Resolver{GroupsDir: cfg.GroupsDir, IpcDir: cfg.IpcDir}

	req := runedv1.RunRequest{Packages: []string{"core"}, Folder: "newgroup", WebPublish: true}
	groupDir := filepath.Join(cfg.GroupsDir, string(req.Folder))
	os.MkdirAll(groupDir, 0o755)
	mustBuildMounts(t, cfg, folders, req, core.GroupConfig{}, groupDir)

	if _, err := os.Stat(filepath.Join(cfg.WebDir, "pub", "newgroup")); err != nil {
		t.Errorf("expected web/pub/newgroup created: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cfg.WebDir, "priv", "newgroup")); err != nil {
		t.Errorf("expected web/priv/newgroup created: %v", err)
	}
}

// TestBuildMounts_RootGroupsMount verifies tier 0 gets /var/lib/groups.
func TestBuildMounts_RootGroupsMount(t *testing.T) {
	tmp := t.TempDir()
	cfg := &core.Config{
		GroupsDir:   filepath.Join(tmp, "groups"),
		IpcDir:      filepath.Join(tmp, "ipc"),
		HostAppDir:  filepath.Join(tmp, "app"),
		WebDir:      filepath.Join(tmp, "web"),
		ProjectRoot: tmp,
	}
	os.MkdirAll(cfg.GroupsDir, 0o755)
	os.MkdirAll(cfg.IpcDir, 0o755)
	os.MkdirAll(filepath.Join(cfg.WebDir, "pub"), 0o755)
	folders := &groupfolder.Resolver{GroupsDir: cfg.GroupsDir, IpcDir: cfg.IpcDir}

	req := runedv1.RunRequest{Packages: []string{"core"}, Folder: "main", Elevated: true}
	groupDir := filepath.Join(cfg.GroupsDir, string(req.Folder))
	os.MkdirAll(groupDir, 0o755)
	mounts := mustBuildMounts(t, cfg, folders, req, core.GroupConfig{}, groupDir)

	if m := findMount(mounts, "/var/lib/groups"); m == nil {
		t.Errorf("tier 0 should get /var/lib/groups mount")
	}
}

// The spawn path owns the group's codex state dirs: buildMounts creates them
// before the sandbox starts, so no bind source is made by the substrate as root.
func TestBuildMountsOwnsTheGroupCodexDirBeforeTheSandboxSeesIt(t *testing.T) {
	cfg, folders := fhsConfig(t)
	cfg.HostCodexDir = t.TempDir()

	req := runedv1.RunRequest{Packages: []string{"core"}, Folder: "atlas/support"}
	groupDir := filepath.Join(cfg.GroupsDir, string(req.Folder))
	os.MkdirAll(groupDir, 0o755)

	sessions := filepath.Join(groupDir, ".codex", "sessions")
	if _, err := os.Stat(sessions); !os.IsNotExist(err) {
		t.Fatalf(".codex/sessions exists before the build; this test checks nothing (err=%v)", err)
	}

	mounts := mustBuildMounts(t, cfg, folders, req, core.GroupConfig{}, groupDir)

	fi, err := os.Stat(sessions)
	if err != nil || !fi.IsDir() {
		t.Fatalf("buildMounts did not create %s (err=%v)", sessions, err)
	}
	if findMount(mounts, gvisorCodexDir+"/sessions") == nil {
		t.Error("no codex sessions mount in the built list")
	}
}

// TestBuildMounts_DocsSubtreeWithoutWebPublish pins the split BUGS L309 asks
// for, in both directions. `seedSkills` gives every folder `ant/skills/arizuko`,
// whose whole job is to answer from `/var/lib/www/arizuko/`, so that subtree
// mounts read-only with no grant. Everything the grant ALSO carries must stay
// behind it: a non-publisher gets no whole-tree view of what other groups
// published — which a group may gate at the edge with an `auth`/`deny`
// web_routes row that a filesystem mount would bypass — and no writable slot.
func TestBuildMounts_DocsSubtreeWithoutWebPublish(t *testing.T) {
	cfg, folders := fhsConfig(t)
	pubHost := filepath.Join(cfg.WebDir, "pub")
	docsHost := filepath.Join(pubHost, webDocsDir)
	os.MkdirAll(docsHost, 0o755)
	// A sibling group's published tree: what the whole-tree mount carries and
	// the docs mount must not.
	os.MkdirAll(filepath.Join(pubHost, "atlas"), 0o755)

	req := runedv1.RunRequest{Packages: []string{"core"}, Folder: "nogrant"} // holds no web:publish
	groupDir := filepath.Join(cfg.GroupsDir, string(req.Folder))
	os.MkdirAll(groupDir, 0o755)
	mounts := mustBuildMounts(t, cfg, folders, req, core.GroupConfig{}, groupDir)

	// The grant half first, so a widening still reports when the docs half is
	// also broken.
	if indexOfMount(mounts, webRoot) >= 0 {
		t.Errorf("%s whole-tree mount without web:publish — the docs fix must not widen the grant", webRoot)
	}
	for _, m := range mounts {
		if strings.HasSuffix(m.Container, "/public_html") || strings.HasSuffix(m.Container, "/private_html") {
			t.Errorf("writable web slot %s without web:publish", m.Container)
		}
	}

	docs := filepath.Join(webRoot, webDocsDir)
	i := indexOfMount(mounts, docs)
	if i < 0 {
		t.Fatalf("no %s mount without web:publish; the arizuko skill names a directory that is not there", docs)
	}
	if !mounts[i].RO {
		t.Errorf("%s must be read-only; got a writable mount", docs)
	}
	if mounts[i].Host != docsHost {
		t.Errorf("%s binds %q, want the doc site %q", docs, mounts[i].Host, docsHost)
	}

	// With the grant the whole tree comes back, and the subtree does not mount
	// a second time underneath it.
	req.WebPublish = true
	mounts = mustBuildMounts(t, cfg, folders, req, core.GroupConfig{}, groupDir)
	if indexOfMount(mounts, webRoot) < 0 {
		t.Errorf("web:publish lost the %s whole-tree mount", webRoot)
	}
	if indexOfMount(mounts, docs) >= 0 {
		t.Errorf("%s mounted again under the whole tree it is already part of", docs)
	}
}

func TestBuildMountsCodexCredentials(t *testing.T) {
	cfg, folders := fhsConfig(t)
	cfg.HostCodexDir = t.TempDir()
	operatorTime := time.Now().Add(-time.Hour).Truncate(time.Second)
	for _, n := range container.CodexCredMounts {
		p := filepath.Join(cfg.HostCodexDir, n)
		if err := os.WriteFile(p, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, operatorTime, operatorTime); err != nil {
			t.Fatal(err)
		}
	}
	req := runedv1.RunRequest{Packages: []string{"core"}, Folder: "atlas/support"}
	groupDir := filepath.Join(cfg.GroupsDir, string(req.Folder))
	if err := os.MkdirAll(groupDir, 0o755); err != nil {
		t.Fatal(err)
	}

	mounts := mustBuildMounts(t, cfg, folders, req, core.GroupConfig{}, groupDir)
	if m := findMount(mounts, gvisorCodexDir+"/sessions"); m == nil || m.RO {
		t.Fatalf("group mount = %+v", m)
	}
	dir := indexOfMount(mounts, gvisorCodexDir+"/sessions")
	uid, _ := container.RunUID()
	for _, n := range container.CodexCredMounts {
		i := indexOfMount(mounts, gvisorCodexDir+"/"+n)
		if i < 0 {
			t.Fatalf("no overmount for %s", n)
		}
		// auth.json is the one writable file: codex and pi rotate the OAuth token in
		// place, and the turn's end writes the rotation back to the operator.
		writable := n == "auth.json"
		if mounts[i].RO == writable {
			t.Errorf("overmount %s RO = %v, want %v", n, mounts[i].RO, !writable)
		}
		if mounts[i].Host == filepath.Join(cfg.HostCodexDir, n) {
			t.Errorf("overmount %s binds the operator's own file", n)
		}
		fi, err := os.Stat(mounts[i].Host)
		if err != nil {
			t.Fatal(err)
		}
		if got := int(fi.Sys().(*syscall.Stat_t).Uid); got != uid {
			t.Errorf("staged %s owner = %d, want run uid %d", n, got, uid)
		}
		wantMode := os.FileMode(0o400)
		if writable {
			wantMode = 0o600
		}
		if fi.Mode().Perm() != wantMode {
			t.Errorf("staged %s mode = %v, want %v", n, fi.Mode().Perm(), wantMode)
		}
		if writable && !fi.ModTime().Equal(operatorTime) {
			t.Errorf("staged %s mtime = %v, want the operator file's %v", n, fi.ModTime(), operatorTime)
		}
		if dir > i {
			t.Errorf("the group .codex dir (%d) must precede the %s overmount (%d)", dir, n, i)
		}
	}

	cfg.ModelGatewayURL = "http://gateway"
	gatewayMounts := mustBuildMounts(t, cfg, folders, req, core.GroupConfig{}, groupDir)
	if findMount(gatewayMounts, gvisorCodexDir+"/sessions") == nil {
		t.Fatal("gateway lost rollouts")
	}
	for _, n := range container.CodexCredMounts {
		if findMount(gatewayMounts, gvisorCodexDir+"/"+n) != nil {
			t.Fatalf("gateway exposes %s", n)
		}
	}

	// The turn's end removes the copies; the operator's files stay.
	ipcDir, _ := turnIpcDir(folders, req)
	if ipc := findMount(gatewayMounts, ipcMount); ipc == nil || ipc.Host != ipcDir {
		t.Fatalf("ipc mount %+v, want the turn's own dir %s", ipc, ipcDir)
	}
	endCodexStage(cfg, ipcDir)
	for _, n := range renderedIpcFiles {
		if _, err := os.Stat(filepath.Join(ipcDir, n)); !os.IsNotExist(err) {
			t.Errorf("rendered %s survives the turn (err=%v)", n, err)
		}
	}
	for _, n := range container.CodexCredMounts {
		if _, err := os.Stat(filepath.Join(ipcDir, codexStagePrefix+n)); !os.IsNotExist(err) {
			t.Errorf("staged %s survives the turn (err=%v)", n, err)
		}
		if _, err := os.Stat(filepath.Join(cfg.HostCodexDir, n)); err != nil {
			t.Errorf("operator file %s gone: %v", n, err)
		}
	}
}

// The terminal UI reads $CODEX_HOME/config.toml and would start the MCP servers it
// names, so an interactive run stages the login and no config.
func TestBuildMountsInteractiveCodexStagesNoConfig(t *testing.T) {
	cfg, folders := fhsConfig(t)
	cfg.HostCodexDir = t.TempDir()
	for _, n := range container.CodexCredMounts {
		if err := os.WriteFile(filepath.Join(cfg.HostCodexDir, n), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	req := runedv1.RunRequest{Packages: []string{"core"}, Folder: "atlas/support", Interactive: true}
	groupDir := filepath.Join(cfg.GroupsDir, string(req.Folder))
	if err := os.MkdirAll(groupDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mounts := mustBuildMounts(t, cfg, folders, req, core.GroupConfig{}, groupDir)
	if findMount(mounts, gvisorCodexDir+"/auth.json") == nil {
		t.Error("the login was not staged")
	}
	if m := findMount(mounts, gvisorCodexDir+"/config.toml"); m != nil {
		t.Errorf("config.toml staged for an interactive run: %+v", m)
	}
}

// A turn dir the CLI could not remove while files were in it is gone once the
// run's own files are; a dir that still holds the socket stays.
func TestEndCodexStageRemovesAnEmptyTurnDir(t *testing.T) {
	cfg, ipcDir, _ := stagedLogin(t)
	endCodexStage(cfg, ipcDir)
	if _, err := os.Stat(ipcDir); !os.IsNotExist(err) {
		t.Fatalf("empty turn dir remains: %v", err)
	}

	cfg, ipcDir, _ = stagedLogin(t)
	sock := filepath.Join(ipcDir, "gated.sock")
	if err := os.WriteFile(sock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	endCodexStage(cfg, ipcDir)
	if _, err := os.Stat(sock); err != nil {
		t.Fatalf("a dir holding the socket was emptied: %v", err)
	}
}

func TestMkSlotGivesEveryCreatedDirToTheRunUID(t *testing.T) {
	pub := filepath.Join(t.TempDir(), "pub")
	if err := os.Mkdir(pub, 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(pub, "world", "child")
	mkSlot(pub, dir)
	mkSlot(pub, dir)
	want := []string{filepath.Join(pub, "world"), dir}
	uid, _ := container.RunUID()
	for _, path := range want {
		if got := ownerOf(t, path); got != uid {
			t.Errorf("%s owner = %d, want the run uid %d", path, got, uid)
		}
	}
}

func ownerOf(t *testing.T, path string) int {
	t.Helper()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return int(fi.Sys().(*syscall.Stat_t).Uid)
}

func TestHealWebSlotsReownsRootEntries(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root to make root-owned entries")
	}
	web, outside := t.TempDir(), filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	var old []string
	for _, root := range []string{"pub", "priv"} {
		dir := filepath.Join(web, root, "world")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		file, link := filepath.Join(dir, "index.html"), filepath.Join(dir, "link")
		if err := os.WriteFile(file, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, link); err != nil {
			t.Fatal(err)
		}
		old = append(old, dir, file, link)
	}
	other := filepath.Join(web, "pub", "other")
	if err := os.WriteFile(other, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(other, 4242, 4242); err != nil {
		t.Fatal(err)
	}
	docs := filepath.Join(web, "pub", webDocsDir, "index.html")
	if err := os.MkdirAll(filepath.Dir(docs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(docs, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	HealWebSlots(web)
	uid, _ := container.RunUID()
	for _, path := range old {
		if got := ownerOf(t, path); got != uid {
			t.Errorf("%s owner = %d, want the run uid %d", path, got, uid)
		}
	}
	for _, path := range []string{filepath.Join(web, "pub"), docs} {
		if got := ownerOf(t, path); got != 0 {
			t.Errorf("%s owner = %d, want it left to the platform", path, got)
		}
	}
	if got := ownerOf(t, outside); got != 0 {
		t.Errorf("link target owner = %d, want untouched", got)
	}
	if got := ownerOf(t, other); got != 4242 {
		t.Errorf("another uid's file owner = %d, want untouched", got)
	}
}

func TestBuildMountsNewGroupHomeWritable(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root to run as the guest uid")
	}
	cfg, folders := fhsConfig(t)
	for _, dir := range []string{filepath.Dir(cfg.ProjectRoot), cfg.ProjectRoot} {
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	req := runedv1.RunRequest{Packages: []string{"core"}, Folder: "eval/child"}
	groupDir := filepath.Join(cfg.GroupsDir, string(req.Folder))
	mustBuildMounts(t, cfg, folders, req, core.GroupConfig{}, groupDir)
	uid, _ := container.RunUID()
	// The codex home and the world share are writable mounts too: a root-owned
	// one stops a codex turn before it starts.
	for _, dir := range []string{groupDir, filepath.Join(groupDir, ".codex"), filepath.Join(cfg.GroupsDir, "eval", "share")} {
		cmd := exec.Command("/usr/bin/touch", filepath.Join(dir, "probe"))
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(uid)}}
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("run uid cannot write %s: %v: %s", dir, err, output)
		}
	}
	if err := os.Chown(groupDir, 0, 0); err != nil {
		t.Fatal(err)
	}
	mustBuildMounts(t, cfg, folders, req, core.GroupConfig{}, groupDir)
	info, err := os.Stat(groupDir)
	if err != nil {
		t.Fatal(err)
	}
	if owner := info.Sys().(*syscall.Stat_t).Uid; owner != 0 {
		t.Fatalf("existing group home owner = %d, want 0", owner)
	}
}

const (
	loginOld     = `{"tokens":{"refresh_token":"rt-old","access_token":"at-old"}}`
	loginRefresh = `{"tokens":{"refresh_token":"rt-new","access_token":"at-new"}}`
)

// stagedLogin stages the operator's login for one turn and returns the config,
// the ipc dir holding the copies and the operator's auth.json path. The
// operator file is 0640 with an old mtime, so a write-back that mints a new
// file shows in its mode, and "the guest wrote it" is a plain mtime compare.
func stagedLogin(t *testing.T) (cfg *core.Config, ipcDir, operator string) {
	t.Helper()
	cfg, folders := fhsConfig(t)
	cfg.HostCodexDir = t.TempDir()
	operator = filepath.Join(cfg.HostCodexDir, "auth.json")
	if err := os.WriteFile(operator, []byte(loginOld), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(operator, 0o640); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(operator, old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.HostCodexDir, "config.toml"), []byte("model = \"x\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	req := runedv1.RunRequest{Packages: []string{"core"}, Folder: "atlas/support"}
	groupDir := filepath.Join(cfg.GroupsDir, string(req.Folder))
	if err := os.MkdirAll(groupDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mustBuildMounts(t, cfg, folders, req, core.GroupConfig{}, groupDir)
	ipcDir, _ = turnIpcDir(folders, req)
	return cfg, ipcDir, operator
}

// captureLog routes slog to a buffer for the test and returns it.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

// guestWrites is the guest rewriting its staged auth.json in place: the file
// takes new bytes and a modification time of now. The chmod is a no-op while the
// stage is writable (mode 0600), which is the contract under test.
func guestWrites(t *testing.T, staged, content string) {
	t.Helper()
	if err := os.Chmod(staged, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(staged, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestCodexLoginSurvivesTheTurn is BUGS L902: codex and pi rotate the refresh
// token in the guest's copy, and the copy is deleted when the turn ends, so the
// next turn presented the invalidated token.
func TestCodexLoginSurvivesTheTurn(t *testing.T) {
	for name, refreshed := range map[string]string{
		"refresh token": loginRefresh,
		"api key":       `{"OPENAI_API_KEY":"sk-new"}`,
	} {
		t.Run(name, func(t *testing.T) {
			cfg, ipcDir, operator := stagedLogin(t)
			before, err := os.Stat(operator)
			if err != nil {
				t.Fatal(err)
			}
			staged := filepath.Join(ipcDir, codexStagePrefix+"auth.json")
			guestWrites(t, staged, refreshed)

			endCodexStage(cfg, ipcDir)

			if got := readFile(t, operator); got != refreshed {
				t.Fatalf("operator auth.json = %q, want the refreshed login %q", got, refreshed)
			}
			after, err := os.Stat(operator)
			if err != nil {
				t.Fatal(err)
			}
			if after.Mode().Perm() != before.Mode().Perm() {
				t.Errorf("mode = %v, want the operator's %v", after.Mode().Perm(), before.Mode().Perm())
			}
			bs, as := before.Sys().(*syscall.Stat_t), after.Sys().(*syscall.Stat_t)
			if as.Uid != bs.Uid || as.Gid != bs.Gid {
				t.Errorf("owner = %d:%d, want the operator's %d:%d", as.Uid, as.Gid, bs.Uid, bs.Gid)
			}
			entries, _ := os.ReadDir(cfg.HostCodexDir)
			var names []string
			for _, e := range entries {
				names = append(names, e.Name())
			}
			if strings.Join(names, ",") != "auth.json,config.toml" {
				t.Errorf("codex dir holds %v; a temporary file was left behind", names)
			}
			if _, err := os.Stat(staged); !os.IsNotExist(err) {
				t.Errorf("staged copy survives the turn (err=%v)", err)
			}
		})
	}
}

func TestCodexLoginUntouchedStageLeavesTheOperatorFile(t *testing.T) {
	t.Run("nothing changed", func(t *testing.T) {
		cfg, ipcDir, operator := stagedLogin(t)
		before, _ := os.Stat(operator)
		endCodexStage(cfg, ipcDir)
		after, _ := os.Stat(operator)
		if readFile(t, operator) != loginOld || !after.ModTime().Equal(before.ModTime()) {
			t.Error("an untouched staged copy rewrote the operator file")
		}
	})
	// The operator re-logged in while the turn ran and the guest wrote nothing:
	// the staged copy holds the older login and must not replace the newer one.
	t.Run("operator changed meanwhile", func(t *testing.T) {
		cfg, ipcDir, operator := stagedLogin(t)
		if err := os.WriteFile(operator, []byte(loginRefresh), 0o640); err != nil {
			t.Fatal(err)
		}
		endCodexStage(cfg, ipcDir)
		if got := readFile(t, operator); got != loginRefresh {
			t.Errorf("operator auth.json = %q; the stale staged copy overwrote the newer login", got)
		}
	})
}

func TestCodexLoginUnusableStageIsNeverWrittenBack(t *testing.T) {
	for name, junk := range map[string]string{
		"torn":                `{"tokens":{"refresh_token":"rt-n`,
		"empty":               ``,
		"not an object":       `["rt"]`,
		"no token":            `{}`,
		"empty refresh token": `{"tokens":{"refresh_token":""}}`,
		"refresh not string":  `{"tokens":{"refresh_token":5}}`,
		"empty api key":       `{"OPENAI_API_KEY":""}`,
	} {
		t.Run(name, func(t *testing.T) {
			cfg, ipcDir, operator := stagedLogin(t)
			staged := filepath.Join(ipcDir, codexStagePrefix+"auth.json")
			guestWrites(t, staged, junk)
			logs := captureLog(t)

			endCodexStage(cfg, ipcDir)

			if got := readFile(t, operator); got != loginOld {
				t.Errorf("operator auth.json = %q; an unusable staged copy was written back", got)
			}
			if out := logs.String(); !strings.Contains(out, "level=ERROR") || !strings.Contains(out, staged) {
				t.Errorf("want an ERROR naming %s, got %q", staged, out)
			}
		})
	}
}

func TestCodexLoginWriteBackFailureIsLoudAndNotFatal(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only directory")
	}
	cfg, ipcDir, operator := stagedLogin(t)
	guestWrites(t, filepath.Join(ipcDir, codexStagePrefix+"auth.json"), loginRefresh)
	if err := os.Chmod(cfg.HostCodexDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(cfg.HostCodexDir, 0o700) })
	logs := captureLog(t)

	endCodexStage(cfg, ipcDir)

	if got := readFile(t, operator); got != loginOld {
		t.Errorf("operator auth.json = %q after a failed write-back", got)
	}
	if out := logs.String(); !strings.Contains(out, "level=ERROR") || !strings.Contains(out, "next turn") {
		t.Errorf("want an ERROR saying the next turn presents the stale token, got %q", out)
	}
	if _, err := os.Stat(filepath.Join(ipcDir, codexStagePrefix+"auth.json")); !os.IsNotExist(err) {
		t.Errorf("staged copy survives a failed write-back (err=%v)", err)
	}
}

// A gateway instance withholds the host login from the guest, so nothing is
// staged and nothing may flow back to the operator's file.
func TestCodexLoginGatewayStagesAndWritesNothing(t *testing.T) {
	cfg, ipcDir, operator := stagedLogin(t)
	for _, n := range container.CodexCredMounts {
		os.Remove(filepath.Join(ipcDir, codexStagePrefix+n))
	}
	cfg.ModelGatewayURL = "http://gateway"
	req := runedv1.RunRequest{Packages: []string{"core"}, Folder: "atlas/support"}
	groupDir := filepath.Join(cfg.GroupsDir, string(req.Folder))
	mounts := mustBuildMounts(t, cfg, resolverFor(cfg), req, core.GroupConfig{}, groupDir)
	for _, n := range container.CodexCredMounts {
		if findMount(mounts, gvisorCodexDir+"/"+n) != nil {
			t.Errorf("gateway mode mounts %s", n)
		}
		if _, err := os.Stat(filepath.Join(ipcDir, codexStagePrefix+n)); !os.IsNotExist(err) {
			t.Errorf("gateway mode staged %s (err=%v)", n, err)
		}
	}

	// A copy that somehow exists is not written back either.
	planted := filepath.Join(ipcDir, codexStagePrefix+"auth.json")
	if err := os.WriteFile(planted, []byte(loginRefresh), 0o600); err != nil {
		t.Fatal(err)
	}
	endCodexStage(cfg, ipcDir)
	if got := readFile(t, operator); got != loginOld {
		t.Errorf("gateway mode wrote %q back to the operator file", got)
	}
}

// A turn killed with the daemons leaves its dir and the credential copies in it:
// the sweep removes that one, and keeps a live run's dir and a dir just made.
func TestSweepRemovesOnlyTheTurnDirNoLiveRunOwns(t *testing.T) {
	db, mgr := newMgr(t, FakeRuntime{}, 1)
	ctx := context.Background()
	if err := db.CreateSpawn(ctx, runstore.Spawn{
		RunID: "run-live", Folder: "acme/eng", TurnID: "turn-live", State: "running",
	}); err != nil {
		t.Fatal(err)
	}
	folderDir := filepath.Join(mgr.cfg.IpcDir, "acme", "eng")
	old := time.Now().Add(-2 * time.Hour)
	turnDir := func(turnID string, modified time.Time) string {
		dir := groupfolder.TurnIpcDir(folderDir, turnID)
		write(t, filepath.Join(dir, codexStagePrefix+codexLoginFile), "{}")
		write(t, groupfolder.IpcSocket(dir), "")
		if err := os.Chtimes(dir, modified, modified); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	orphan := turnDir("turn-killed", old)
	live := turnDir("turn-live", old)
	justMade := turnDir("turn-not-yet-claimed", time.Now())

	// a group may be named like a turn dir
	inGroup := groupfolder.TurnIpcDir(filepath.Join(mgr.cfg.IpcDir, "acme", "t-0123456789ab"), "turn-of-the-group")
	write(t, filepath.Join(inGroup, codexStagePrefix+codexLoginFile), "{}")
	if err := db.CreateSpawn(ctx, runstore.Spawn{
		RunID: "run-group", Folder: "acme/t-0123456789ab", TurnID: "turn-of-the-group", State: "running",
	}); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{inGroup, filepath.Dir(inGroup)} {
		if err := os.Chtimes(dir, old, old); err != nil {
			t.Fatal(err)
		}
	}

	removed, err := mgr.SweepTurnDirs(ctx, time.Now().Add(-time.Hour))
	if err != nil || removed != 1 {
		t.Fatalf("swept %d dirs, err %v; want 1", removed, err)
	}
	if _, err := os.Stat(orphan); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the killed turn's dir is still there: %v", err)
	}
	for _, dir := range []string{live, justMade, inGroup} {
		if _, err := os.Stat(filepath.Join(dir, codexStagePrefix+codexLoginFile)); err != nil {
			t.Errorf("an owned dir lost its files: %v", err)
		}
	}
}
