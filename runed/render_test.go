package runed

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/secrets"
	"github.com/kronael/arizuko/types"
)

// goldenCfg is one instance as runed sees it on a host: the release staged at
// app-src, an operator ~/.codex, a published web tree, one allowed mount root,
// and HOST_PROJECT_ROOT set, which is the deployment where runed itself runs in
// a container and every bind source must be rewritten to the host's path.
func goldenCfg(t *testing.T, root string) *core.Config {
	t.Helper()
	appSrc := filepath.Join(root, "app-src-image")
	write(t, filepath.Join(appSrc, "ant", "skills", "self", "SKILL.md"), "self\n")
	write(t, filepath.Join(root, "codexhost", "auth.json"), "{}\n")
	write(t, filepath.Join(root, "codexhost", "config.toml"), "x=1\n")
	write(t, filepath.Join(root, "web", "pub", "arizuko", "index.html"), "docs\n")
	if err := os.MkdirAll(filepath.Join(root, "extra"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := &core.Config{
		Name:              "krons",
		AgentEnv:          map[string]string{"ARIZUKO_BACKEND": "claude", "ARIZUKO_MODEL": "opus", "ARIZUKO_EFFORT": "xhigh"},
		Timezone:          "Europe/Prague",
		WebHost:           "krons.fiu.wtf",
		ProjectRoot:       root,
		HostProjectRoot:   "/srv/data/arizuko_krons",
		HostAppDir:        filepath.Join(root, "hostapp"),
		AppSrcDir:         appSrc,
		GroupsDir:         filepath.Join(root, "groups"),
		IpcDir:            filepath.Join(root, "ipc"),
		WebDir:            filepath.Join(root, "web"),
		HostCodexDir:      filepath.Join(root, "codexhost"),
		MountAllowedRoots: []string{filepath.Join(root, "extra")},
	}
	initializeRenderCore(t, cfg)
	return cfg
}

func write(t *testing.T, p, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// noHostSecrets empties every env-profile key on the host, so a golden is not
// at the mercy of the developer's own shell (readSecrets reads them all).
func noHostSecrets(t *testing.T) {
	t.Helper()
	for k := range secrets.EnvProfileKeys {
		t.Setenv(k, "")
	}
}

// mountLines renders the mount table the way a turn log does, so a golden reads
// as the table it pins.
func mountLines(mounts []core.Mount) []string {
	out := make([]string, 0, len(mounts))
	for _, m := range mounts {
		ro := ""
		if m.RO {
			ro = " ro"
		}
		out = append(out, m.Host+" -> "+m.Container+ro)
	}
	return out
}

func TestRenderGVisorUsesFreshHarnessMountParents(t *testing.T) {
	root := t.TempDir()
	cfg := goldenCfg(t, root)
	group := filepath.Join(cfg.GroupsDir, "atlas/support")
	write(t, filepath.Join(group, ".claude/skills/local/SKILL.md"), "local\n")
	turn, err := renderTurn(cfg, resolverFor(cfg), runedv1.RunRequest{
		Folder: "atlas/support", Packages: []string{"core"}, WebPublish: true,
	}, "gvisor-layout", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := validateGVisorTargets(turn.Mounts); err != nil {
		t.Fatal(err)
	}
	claude, codex := turn.Env["CLAUDE_CONFIG_DIR"], turn.Env["CODEX_HOME"]
	if claude != "/run/arizuko/.claude" || codex != "/run/arizuko/.codex" {
		t.Fatalf("harness config roots = %q and %q", claude, codex)
	}
	targets := make(map[string]core.Mount)
	for _, mount := range turn.Mounts {
		targets[mount.Container] = mount
	}
	for _, want := range []core.Mount{
		{Host: group, Container: "/home/node"},
		{Host: filepath.Join(group, ".claude/projects"), Container: claude + "/projects"},
		{Host: filepath.Join(group, ".claude/skills/local"), Container: claude + "/skills/local"},
		{Host: filepath.Join(group, ".codex/sessions"), Container: codex + "/sessions"},
		{Host: filepath.Join(cfg.WebDir, "pub/atlas/support"), Container: "/var/lib/public_html"},
		{Host: filepath.Join(cfg.WebDir, "priv/atlas/support"), Container: "/var/lib/private_html"},
	} {
		if got := targets[want.Container]; got != want {
			t.Errorf("mount %s = %+v, want %+v", want.Container, got, want)
		}
	}
	for _, target := range []string{claude + "/CLAUDE.md", claude + "/skills/base", claude + "/settings.json"} {
		if m := targets[target]; m.Host == "" || !m.RO {
			t.Errorf("%s is not a read-only mount: %+v", target, m)
		}
	}
	if auth := targets[codex+"/auth.json"]; auth.RO || !strings.HasSuffix(auth.Host, "/codex-cred-auth.json") {
		t.Errorf("auth.json is not the independent writable file mount: %+v", auth)
	}
}

// TestRenderTurnGolden is the behaviour-preservation gate: one representative
// wire request, and every byte the guest would receive named as a literal — the
// mount table in order, the process environment, the stdin frame and the egress
// allowlist. The expectations were read off the `container.Run` path before the
// renderer moved out of it, so a change here is a change the agent can see.
func TestRenderTurnGolden(t *testing.T) {
	noHostSecrets(t)
	root := t.TempDir()
	cfg := goldenCfg(t, root)
	folders := resolverFor(cfg)
	groupDir := filepath.Join(cfg.GroupsDir, "atlas/support")
	write(t, filepath.Join(groupDir, "PERSONA.md"), "You are Ada.\n")
	write(t, filepath.Join(groupDir, "SYSTEM.md"), "House rules.\n")
	write(t, filepath.Join(groupDir, "work.md"), "the work in flight\n")

	turn, err := renderTurn(cfg, folders, runedv1.RunRequest{Packages: []string{"core"}, Folder: "atlas/support", Topic: "t-42", ChatJID: "slack:T1/channel/C9", SessionID: "11111111-2222-3333-4444-555555555555",
		MessageBatch: "hello world", TriggerSender: "u1",
		TurnID:     "turn-7",
		Mounts:     []core.Mount{{Host: filepath.Join(root, "extra"), Container: "extra", RO: false}},
		WebPublish: true, GHWrite: true, Progress: true,
		EgressAllowlist: []string{"github.com", "*"},
		Secrets:         map[string]string{"ANTHROPIC_API_KEY": "sk-user"}}, "arizuko-krons-atlas-support-1700000000000", 20*time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	if turn.Handle != "arizuko-krons-atlas-support-1700000000000" {
		t.Errorf("Handle=%q", turn.Handle)
	}
	if turn.Folder != "atlas/support" {
		t.Errorf("Folder=%q", turn.Folder)
	}

	// Every source is the path RUNED sees, and cfg carries HOST_DATA_DIR
	// (`/srv/data/arizuko_krons`) on purpose: the renderer must IGNORE it. It used
	// to translate every line through it, for the Docker substrate that handed the
	// path to the docker daemon on the host. runed stages the paths itself, so a
	// translated path is a path that does not exist — which failed every turn on
	// krons (BUGS `L368`). A `/srv/data/` prefix in this list is that bug.
	wantMounts := []string{
		root + "/groups/atlas/support -> /home/node",
		selectedCore(t, cfg) + " -> /opt/arizuko/ant ro",
		selectedCore(t, cfg) + " -> /opt/arizuko/packages/core ro",
		selectedCore(t, cfg) + "/skills/base -> /run/arizuko/.claude/skills/base ro",
		root + "/ipc/atlas/support/t-c8196fb128b8/codex-config.toml -> /etc/codex/config.toml ro",
		root + "/ipc/atlas/support/t-c8196fb128b8/codex-hooks.json -> /etc/codex/hooks.json ro",
		root + "/ipc/atlas/support/t-c8196fb128b8/package-CLAUDE.md -> /run/arizuko/.claude/CLAUDE.md ro",
		root + "/groups/atlas/share -> /var/lib/share",
		root + "/ipc/atlas/support/t-c8196fb128b8 -> /run/ipc",
		root + "/groups/atlas/support/.claude/projects -> /run/arizuko/.claude/projects",
		root + "/groups/atlas/support/.codex/sessions -> /run/arizuko/.codex/sessions",
		root + "/groups/atlas/support/.codex/archived_sessions -> /run/arizuko/.codex/archived_sessions",
		root + "/groups/atlas/support/.claude/settings.json -> /run/arizuko/.claude/settings.json ro",
		root + "/ipc/atlas/support/t-c8196fb128b8/codex-cred-auth.json -> /run/arizuko/.codex/auth.json",
		root + "/ipc/atlas/support/t-c8196fb128b8/codex-cred-config.toml -> /run/arizuko/.codex/config.toml ro",
		root + "/extra -> /mnt/extra ro",
		root + "/web/pub -> /var/lib/www ro",
		root + "/web/pub/atlas/support -> /var/lib/public_html",
		root + "/web/priv/atlas/support -> /var/lib/private_html",
	}
	for _, line := range wantMounts {
		if strings.HasPrefix(line, "/srv/data/") {
			t.Fatalf("this list asserts a translated host path (%q): the substrate cannot "+
				"reach it (BUGS L368)", line)
		}
	}
	if got := mountLines(turn.Mounts); strings.Join(got, "\n") != strings.Join(wantMounts, "\n") {
		t.Errorf("mount table\n got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(wantMounts, "\n"))
	}

	wantEnv := map[string]string{
		"TZ":                       "Europe/Prague",
		"ARIZUKO_MODEL":            "opus",
		"ARIZUKO_EFFORT":           "xhigh",
		"ARIZUKO_QUERY_TIMEOUT_MS": "1200000",
		"ARIZUKO_BACKEND":          "claude",
		"ARIZUKO_IS_ROOT":          "",
		"ARIZUKO_ASSISTANT_NAME":   "krons",
		"ARIZUKO_GROUP_FOLDER":     "atlas/support",
		"ARIZUKO_GROUP_NAME":       "support",
		"ARIZUKO_WORLD":            "atlas",
		"WEB_HOST":                 "krons.fiu.wtf",
		"ARIZUKO_GH_WRITE":         "1",
		"ARIZUKO_PROGRESS":         "1",
		"CLAUDE_CONFIG_DIR":        gvisorClaudeDir,
		"CODEX_HOME":               gvisorCodexDir,
	}
	if len(turn.Env) != len(wantEnv) {
		t.Errorf("env has %d keys, want %d: %v", len(turn.Env), len(wantEnv), turn.Env)
	}
	for k, want := range wantEnv {
		if turn.Env[k] != want {
			t.Errorf("env[%s]=%q want %q", k, turn.Env[k], want)
		}
	}

	wantStdin := `{"prompt":"Topic session: t-42\n\u003cuser id=\"u1\" /\u003e\n\nhello world","sessionId":"11111111-2222-3333-4444-555555555555","chatJid":"slack:T1/channel/C9","groupFolder":"atlas/support","secrets":{"ANTHROPIC_API_KEY":"sk-user"},"messageId":"turn-7","persona":"You are Ada.","systemMd":"House rules."}`
	if string(turn.Stdin) != wantStdin {
		t.Errorf("stdin frame\n got: %s\nwant: %s", turn.Stdin, wantStdin)
	}

	if strings.Join(turn.Egress, ",") != "github.com,*" {
		t.Errorf("Egress=%v want [github.com *]", turn.Egress)
	}

	wantSettings := `{
  "cleanupPeriodDays": 3650000,
  "env": {
    "ARIZUKO_ASSISTANT_NAME": "krons",
    "ARIZUKO_GROUP_FOLDER": "atlas/support",
    "ARIZUKO_GROUP_NAME": "support",
    "ARIZUKO_IS_ROOT": "",
    "ARIZUKO_QUERY_TIMEOUT_MS": "1200000",
    "ARIZUKO_WORLD": "atlas",
    "CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD": "1",
    "CLAUDE_CODE_DISABLE_AUTO_MEMORY": "0",
    "WEB_HOST": "krons.fiu.wtf"
  },
  "hooks": {},
  "mcpServers": {
    "arizuko": {
      "args": [
        "STDIO",
        "UNIX-CONNECT:/run/ipc/gated.sock"
      ],
      "command": "socat"
    }
  },
  "permissions": {
    "defaultMode": "bypassPermissions"
  },
  "sandbox": {
    "enabled": false
  }
}
`
	got, err := os.ReadFile(filepath.Join(groupDir, ".claude", "settings.json"))
	if err != nil {
		t.Fatalf("settings.json not rendered: %v", err)
	}
	if string(got) != wantSettings {
		t.Errorf("settings.json\n got:\n%s\nwant:\n%s", got, wantSettings)
	}
}

// TestRenderTurnGoldenElevated is the same gate for an operator /root turn on a
// gateway instance: every group's files mounted, the world shared instance-wide
// and writable, the docs subtree only (no web grant), the model credential
// withheld in favour of this turn's virtual key, and no ceiling.
// The turn's own settings.json carries the deny rules for the folder's managed
// files, and only for that folder's.
func TestRenderTurnDeniesManagedFiles(t *testing.T) {
	noHostSecrets(t)
	root := t.TempDir()
	cfg := goldenCfg(t, root)
	folders := resolverFor(cfg)
	for folder, managed := range map[string][]string{
		"atlas": {"PERSONA.md", "facts/sla.md"},
		"other": nil,
	} {
		if _, err := renderTurn(cfg, folders, runedv1.RunRequest{Packages: []string{"core"}, Folder: types.Folder(folder),
			ManagedFiles: managed, MessageBatch: "hi"}, "h-"+folder, time.Minute); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(cfg.GroupsDir, folder, ".claude", "settings.json"))
		if err != nil {
			t.Fatal(err)
		}
		var settings struct {
			Permissions struct {
				Deny []string `json:"deny"`
			} `json:"permissions"`
		}
		if err := json.Unmarshal(data, &settings); err != nil {
			t.Fatal(err)
		}
		var want []string
		for _, rel := range managed {
			want = append(want, "Edit(~/"+rel+")")
		}
		if !slices.Equal(settings.Permissions.Deny, want) {
			t.Errorf("%s: deny = %v, want %v", folder, settings.Permissions.Deny, want)
		}
	}
}

func TestRenderTurnGoldenElevated(t *testing.T) {
	noHostSecrets(t)
	root := t.TempDir()
	cfg := goldenCfg(t, root)
	cfg.ModelGatewayURL = "http://litellm:4000"
	folders := resolverFor(cfg)

	turn, err := renderTurn(cfg, folders, runedv1.RunRequest{Packages: []string{"core"}, Folder: "main", ChatJID: "telegram:user/42", MessageBatch: "do the thing", TurnID: "turn-9", Elevated: true,
		Secrets:         map[string]string{"ANTHROPIC_API_KEY": "sk-user", "GH_TOKEN": "ghp"},
		ModelGatewayKey: "sk-virtual-turn"}, "arizuko-krons-main-1700000000000", 0)
	if err != nil {
		t.Fatal(err)
	}

	wantMounts := []string{
		root + "/groups/main -> /home/node",
		selectedCore(t, cfg) + " -> /opt/arizuko/ant ro",
		selectedCore(t, cfg) + " -> /opt/arizuko/packages/core ro",
		selectedCore(t, cfg) + "/skills/base -> /run/arizuko/.claude/skills/base ro",
		root + "/ipc/main/t-a10898595e1a/codex-config.toml -> /etc/codex/config.toml ro",
		root + "/ipc/main/t-a10898595e1a/codex-hooks.json -> /etc/codex/hooks.json ro",
		root + "/ipc/main/t-a10898595e1a/package-CLAUDE.md -> /run/arizuko/.claude/CLAUDE.md ro",
		root + "/groups/share -> /var/lib/share",
		root + "/ipc/main/t-a10898595e1a -> /run/ipc",
		root + "/groups/main/.claude/projects -> /run/arizuko/.claude/projects",
		root + "/groups/main/.codex/sessions -> /run/arizuko/.codex/sessions",
		root + "/groups/main/.codex/archived_sessions -> /run/arizuko/.codex/archived_sessions",
		root + "/groups/main/.claude/settings.json -> /run/arizuko/.claude/settings.json ro",
		root + "/web/pub/arizuko -> /var/lib/www/arizuko ro",
		root + "/groups -> /var/lib/groups",
	}
	if got := mountLines(turn.Mounts); strings.Join(got, "\n") != strings.Join(wantMounts, "\n") {
		t.Errorf("mount table\n got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(wantMounts, "\n"))
	}

	wantEnv := map[string]string{
		"TZ":                     "Europe/Prague",
		"ARIZUKO_BACKEND":        "claude",
		"ARIZUKO_MODEL":          "opus",
		"ARIZUKO_EFFORT":         "xhigh",
		"MODEL_GATEWAY_URL":      "http://litellm:4000",
		"MODEL_GATEWAY_KEY":      "sk-virtual-turn",
		"ARIZUKO_ASSISTANT_NAME": "krons",
		"ARIZUKO_GROUP_FOLDER":   "main",
		"ARIZUKO_GROUP_NAME":     "main",
		"ARIZUKO_WORLD":          "",
		"WEB_HOST":               "krons.fiu.wtf",
		"ARIZUKO_IS_ROOT":        "1",
		"ARIZUKO_GH_WRITE":       "",
		"ARIZUKO_PROGRESS":       "",
		"CLAUDE_CONFIG_DIR":      gvisorClaudeDir,
		"CODEX_HOME":             gvisorCodexDir,
	}
	if len(turn.Env) != len(wantEnv) {
		t.Errorf("env has %d keys, want %d: %v", len(turn.Env), len(wantEnv), turn.Env)
	}
	for k, want := range wantEnv {
		if turn.Env[k] != want {
			t.Errorf("env[%s]=%q want %q", k, turn.Env[k], want)
		}
	}

	wantStdin := `{"prompt":"do the thing","chatJid":"telegram:user/42","groupFolder":"main","secrets":{"GH_TOKEN":"ghp"},"messageId":"turn-9"}`
	if string(turn.Stdin) != wantStdin {
		t.Errorf("stdin frame\n got: %s\nwant: %s", turn.Stdin, wantStdin)
	}
	if turn.Egress != nil {
		t.Errorf("Egress=%v want nil (no allowlist, no grant)", turn.Egress)
	}
}

// TestPayloadCarriesOnlyTheAgentsKeys: the stdin frame is ant's ContainerInput
// and nothing else. A key the renderer adds here reaches every harness; a key it
// drops silently loses a context layer.
func TestPayloadCarriesOnlyTheAgentsKeys(t *testing.T) {
	noHostSecrets(t)
	root := t.TempDir()
	cfg := goldenCfg(t, root)
	turn, err := renderTurn(cfg, resolverFor(cfg), runedv1.RunRequest{Packages: []string{"core"}, Folder: "solo/inbox", ChatJID: "web:solo/inbox", SessionID: "s1", MessageBatch: "hi", TriggerSender: "user:u1",
		TurnID: "m-1", Topic: "t", Secrets: map[string]string{"GH_TOKEN": "x"}}, "h", 0)
	if err != nil {
		t.Fatal(err)
	}

	var frame map[string]any
	if err := json.Unmarshal(turn.Stdin, &frame); err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(frame))
	for k := range frame {
		got = append(got, k)
	}
	sort.Strings(got)
	want := []string{
		"chatJid", "groupFolder", "messageId", "prompt", "secrets", "sessionId",
	}
	sort.Strings(want)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("frame keys\n got: %v\nwant: %v", got, want)
	}
}

// TestPreparePayloadLeavesHomeFilesToTheHook: the platform prefixes its own
// facts (topic, sender id) and nothing it reads off the group dir. Episodes,
// diary, work.md and the user file reach the agent through the core package's
// prompt_context hook.
func TestPreparePayloadLeavesHomeFilesToTheHook(t *testing.T) {
	root := t.TempDir()
	cfg := goldenCfg(t, root)
	groupDir := filepath.Join(cfg.GroupsDir, "atlas")
	write(t, filepath.Join(groupDir, "work.md"), "## Current task\nfixing bug")
	write(t, filepath.Join(groupDir, "episodes", "2026-W44.md"), "---\ntype: week\nsummary: shipped\n---\n")
	write(t, filepath.Join(groupDir, "diary", "20261102.md"), "---\nsummary: did x\n---\n")
	write(t, filepath.Join(groupDir, "users", "tg-9.md"), "name: Ada\n")

	p := preparePayload(cfg, runedv1.RunRequest{Packages: []string{"core"}, Folder: "atlas", Topic: "inc-1", TriggerSender: "telegram:9", MessageBatch: "hello world"}, groupDir)

	want := "Topic session: inc-1\n<user id=\"tg-9\" />\n\nhello world"
	if p.Prompt != want {
		t.Errorf("prompt\n got: %q\nwant: %q", p.Prompt, want)
	}
}

// A group with no extra layers gets the batch and nothing else — an empty
// annotation must not appear as a blank layer.
func TestPreparePayloadWithoutLayers(t *testing.T) {
	root := t.TempDir()
	cfg := goldenCfg(t, root)
	groupDir := filepath.Join(cfg.GroupsDir, "atlas")

	p := preparePayload(cfg, runedv1.RunRequest{Packages: []string{"core"}, Folder: "atlas", MessageBatch: "hi"}, groupDir)
	want := "hi"
	if p.Prompt != want {
		t.Errorf("prompt=%q want %q", p.Prompt, want)
	}
	if p.Persona != "" || p.SystemMd != "" {
		t.Errorf("a group with no PERSONA.md/SYSTEM.md must send neither: %+v", p)
	}
}

// PERSONA.md and SYSTEM.md are read verbatim (trimmed) off the group dir.
func TestPreparePayloadReadsThePersonaLayers(t *testing.T) {
	root := t.TempDir()
	cfg := goldenCfg(t, root)
	groupDir := filepath.Join(cfg.GroupsDir, "atlas")
	write(t, filepath.Join(groupDir, "PERSONA.md"), "  warm and friendly\n")
	write(t, filepath.Join(groupDir, "SOUL.md"), "ignored\n")
	write(t, filepath.Join(groupDir, "SYSTEM.md"), "custom system prompt\n")

	p := preparePayload(cfg, runedv1.RunRequest{Packages: []string{"core"}, Folder: "atlas"}, groupDir)
	if p.Persona != "warm and friendly" {
		t.Errorf("persona=%q want the trimmed PERSONA.md content", p.Persona)
	}
	if p.SystemMd != "custom system prompt" {
		t.Errorf("systemMd=%q", p.SystemMd)
	}
	if err := os.Remove(filepath.Join(groupDir, "PERSONA.md")); err != nil {
		t.Fatal(err)
	}
	if got := preparePayload(cfg, runedv1.RunRequest{Folder: "atlas"}, groupDir).Persona; got != "" {
		t.Errorf("SOUL.md must not supply a persona: %q", got)
	}
	if _, err := os.Stat(filepath.Join(groupDir, "SOUL.md")); err != nil {
		t.Errorf("SOUL.md must remain untouched: %v", err)
	}
}

func TestReadOptional(t *testing.T) {
	d := t.TempDir()
	if got := readOptional(d, filepath.Join(d, "nonexistent.md")); got != "" {
		t.Errorf("missing file returned %q, want empty", got)
	}
	p := filepath.Join(d, "PERSONA.md")
	write(t, p, "  be kind\n")
	if got := readOptional(d, p); got != "be kind" {
		t.Errorf("readOptional=%q want the trimmed content", got)
	}
}

// TestTurnEnvEmissions pins each conditional emission, in both directions: a key
// gated on an unset config value looks exactly like a key nothing emits, which
// is how ARIZUKO_BACKEND, ARIZUKO_MODEL and ARIZUKO_QUERY_TIMEOUT_MS each died
// silently (BUGS L60, routd/README.md).
func TestTurnEnvEmissions(t *testing.T) {
	full := &core.Config{
		Timezone: "UTC", AgentEnv: map[string]string{"ARIZUKO_BACKEND": "codex", "ARIZUKO_MODEL": "opus", "ARIZUKO_EFFORT": "xhigh"}, ModelGatewayURL: "http://gw:4000",
	}
	got := turnEnv(full, runedv1.RunRequest{Packages: []string{"core"}, ModelGatewayKey: "sk-virtual",
		Elevated: true, GHWrite: true, Progress: true, Agent: "echo"}, 900000)
	want := map[string]string{
		"TZ":                       "UTC",
		"ARIZUKO_AGENT":            "echo",
		"ARIZUKO_MODEL":            "opus",
		"ARIZUKO_EFFORT":           "xhigh",
		"ARIZUKO_QUERY_TIMEOUT_MS": "900000",
		"ARIZUKO_BACKEND":          "codex",
		"MODEL_GATEWAY_URL":        "http://gw:4000",
		"MODEL_GATEWAY_KEY":        "sk-virtual",
		"ARIZUKO_IS_ROOT":          "1",
		"ARIZUKO_GH_WRITE":         "1",
		"ARIZUKO_PROGRESS":         "1",
	}
	for key, value := range identityEnv(full, runedv1.RunRequest{Elevated: true}) {
		want[key] = value
	}
	if len(got) != len(want) {
		t.Errorf("env has %d keys, want %d: %v", len(got), len(want), got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("env[%s]=%q want %q", k, got[k], v)
		}
	}

	bare := turnEnv(&core.Config{Timezone: "UTC"}, runedv1.RunRequest{Packages: []string{"core"}}, 0)
	wantBare := map[string]string{
		"TZ": "UTC",
		// Always emitted, "1" or "", so each gate reads present-and-false.
		"ARIZUKO_IS_ROOT":  "",
		"ARIZUKO_GH_WRITE": "",
		"ARIZUKO_PROGRESS": "",
	}
	for key, value := range identityEnv(&core.Config{}, runedv1.RunRequest{}) {
		wantBare[key] = value
	}
	if len(bare) != len(wantBare) {
		t.Errorf("bare env has %d keys, want %d: %v", len(bare), len(wantBare), bare)
	}
	for k, v := range wantBare {
		if bare[k] != v {
			t.Errorf("bare env[%s]=%q want %q", k, bare[k], v)
		}
	}
}

// The guest receives the run ceiling without a separate floor or grace timeout.
func TestQueryTimeoutMs(t *testing.T) {
	cases := []struct {
		ttl  time.Duration
		want int64
	}{
		{0, 0},
		{40 * time.Minute, 40 * 60_000},
		{20 * time.Minute, 20 * 60_000},
		{70 * time.Second, 70_000},
		{30 * time.Second, 30_000},
	}
	for _, c := range cases {
		if got := queryTimeoutMs(c.ttl); got != c.want {
			t.Errorf("queryTimeoutMs(%s)=%d want %d", c.ttl, got, c.want)
		}
	}
}
