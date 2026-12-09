package runed

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/substrate"
)

// isoTree is a groups dir with the tenant home a, another tenant b, and the
// instance secret outside both.
func isoTree(t *testing.T) (groups, home, victim, secret string) {
	t.Helper()
	top := t.TempDir()
	groups = filepath.Join(top, "groups")
	home = filepath.Join(groups, "a")
	victim = filepath.Join(groups, "b")
	for _, d := range []string{home, victim} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	secret = filepath.Join(top, ".env")
	if err := os.WriteFile(secret, []byte("TOKEN=hunter2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return groups, home, victim, secret
}

// A turn that links its own SYSTEM.md or PERSONA.md at the instance .env must
// not receive it as its prompt (BUGS L1004).
func TestPreparePayloadRefusesLinkedPromptFiles(t *testing.T) {
	groups, home, victim, secret := isoTree(t)
	if err := os.WriteFile(filepath.Join(victim, "SYSTEM.md"), []byte("victim prompt"), 0o644); err != nil {
		t.Fatal(err)
	}
	// SYSTEM.md leaves the groups dir; PERSONA.md reaches another tenant's file.
	if err := os.Symlink(secret, filepath.Join(home, "SYSTEM.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../b/SYSTEM.md", filepath.Join(home, "PERSONA.md")); err != nil {
		t.Fatal(err)
	}
	p := preparePayload(&core.Config{GroupsDir: groups}, runedv1.RunRequest{}, home)
	if p.SystemMd != "" || p.Persona != "" {
		t.Errorf("prompt files read through a symlink: system=%q persona=%q", p.SystemMd, p.Persona)
	}
}

// A FIFO at SYSTEM.md must not hang the render.
func TestPreparePayloadSurvivesAFIFO(t *testing.T) {
	groups, home, _, _ := isoTree(t)
	if err := syscall.Mkfifo(filepath.Join(home, "SYSTEM.md"), 0o644); err != nil {
		t.Fatal(err)
	}
	done := make(chan payload, 1)
	go func() {
		done <- preparePayload(&core.Config{GroupsDir: groups}, runedv1.RunRequest{}, home)
	}()
	select {
	case p := <-done:
		if p.SystemMd != "" {
			t.Errorf("system = %q", p.SystemMd)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("preparePayload hung on a FIFO")
	}
}

// A linked ancestor (another group's home planted a link to a victim) is
// refused as well as a linked leaf.
func TestPreparePayloadRefusesALinkedHome(t *testing.T) {
	groups, _, victim, _ := isoTree(t)
	if err := os.WriteFile(filepath.Join(victim, "SYSTEM.md"), []byte("victim prompt"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(groups, "c")
	if err := os.Symlink(victim, link); err != nil {
		t.Fatal(err)
	}
	if p := preparePayload(&core.Config{GroupsDir: groups}, runedv1.RunRequest{}, link); p.SystemMd != "" {
		t.Errorf("read the victim's SYSTEM.md through a linked home: %q", p.SystemMd)
	}
}

// settings.json linked at a victim file is neither read nor written through.
func TestSeedSettingsRefusesALinkedSettingsFile(t *testing.T) {
	groups, home, victim, _ := isoTree(t)
	claude := filepath.Join(home, ".claude")
	if err := os.MkdirAll(claude, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(victim, "important")
	if err := os.WriteFile(target, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(claude, "settings.json")); err != nil {
		t.Fatal(err)
	}
	cfg := &core.Config{GroupsDir: groups, HostAppDir: t.TempDir()}
	if err := seedSettings(claude, cfg, runedv1.RunRequest{Folder: "a"}, 0, substrate.KVM); err == nil {
		t.Error("seedSettings accepted a linked settings.json")
	}
	if data, _ := os.ReadFile(target); string(data) != "keep" {
		t.Errorf("victim file rewritten: %q", data)
	}
}

// A share linked at another tenant's home is not a mount source, at staging
// and at bind time.
func TestMountSourceRefusesALinkedShare(t *testing.T) {
	groups, home, _, _ := isoTree(t)
	share := filepath.Join(groups, "a", "share")
	if err := os.Symlink("../b", share); err != nil {
		t.Fatal(err)
	}
	tree := treeFor(t.TempDir())
	tree.guard = []string{groups}
	plan := treePlan([]core.Mount{
		{Host: home, Container: "/home/node"},
		{Host: share, Container: "/var/lib/share"},
	})
	if err := tree.stageTargets(plan); !errors.Is(err, syscall.ELOOP) {
		t.Errorf("stageTargets on a linked share = %v, want ELOOP", err)
	}
	// Alone in the plan, so nothing before it mounts: the refusal is the pin.
	bindOnly := treePlan([]core.Mount{{Host: share, Container: "/var/lib/share"}})
	if err := tree.bindAll(bindOnly); !errors.Is(err, syscall.ELOOP) {
		t.Errorf("bindAll on a linked share = %v, want ELOOP", err)
	}
}

// A mount point inside the home is made beneath the home: a linked .claude
// does not send the staging into another tenant's tree.
func TestStageTargetsRefusesALinkedMountPointParent(t *testing.T) {
	groups, home, victim, _ := isoTree(t)
	if err := os.Symlink("../b", filepath.Join(home, ".claude")); err != nil {
		t.Fatal(err)
	}
	skill := filepath.Join(groups, "skill")
	if err := os.Mkdir(skill, 0o755); err != nil {
		t.Fatal(err)
	}
	tree := treeFor(t.TempDir())
	tree.guard = []string{groups}
	plan := treePlan([]core.Mount{
		{Host: home, Container: "/home/node"},
		{Host: skill, Container: "/home/node/.claude/skills/x", RO: true},
	})
	if err := tree.stageTargets(plan); !errors.Is(err, syscall.ELOOP) {
		t.Errorf("stageTargets through a linked .claude = %v, want ELOOP", err)
	}
	if _, err := os.Stat(filepath.Join(victim, "skills")); err == nil {
		t.Error("a directory was created in the victim's tree")
	}
}
