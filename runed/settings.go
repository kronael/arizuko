package runed

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/safefs"
)

func seedSettings(
	claudeDir string, cfg *core.Config,
	req runedv1.RunRequest, queryTimeout int64,
) error {
	folder := string(req.Folder)
	fp := filepath.Join(claudeDir, "settings.json")
	var settings map[string]any
	data, err := safefs.ReadFile(cfg.GroupsDir, fp, maxGroupFile)
	if err == nil {
		if err := json.Unmarshal(data, &settings); err != nil {
			return fmt.Errorf("parse settings %s: %w", fp, err)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if settings == nil {
		settings = map[string]any{}
	}
	hooks, err := readPackageHooks(cfg.ProjectRoot, req.Packages, ".claude/settings.json")
	if err != nil {
		return err
	}
	for _, entries := range hooks {
		for i, entry := range entries {
			entries[i] = bytes.ReplaceAll(entry,
				[]byte(core.ContainerHome+"/.claude/hooks/"), []byte(gvisorClaudeDir+"/hooks/"))
		}
	}
	settings["hooks"] = hooks

	env, _ := settings["env"].(map[string]any)
	if env == nil {
		env = map[string]any{
			"CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD": "1",
			"CLAUDE_CODE_DISABLE_AUTO_MEMORY":              "0",
		}
	}

	delete(env, "WEB_PREFIX")
	delete(env, "ARIZUKO_GROUP_PARENT")
	for key, value := range identityEnv(cfg, req) {
		env[key] = value
	}
	if queryTimeout > 0 {
		env["ARIZUKO_QUERY_TIMEOUT_MS"] = strconv.FormatInt(queryTimeout, 10)
	}
	settings["env"] = env

	// Claude Code's permission + sandbox layer is asserted by the platform, not the
	// agent: arizuko isolates via the egress proxy, the substrate and the routd MCP
	// socket. Write both authoritatively every spawn, so a stray agent-added
	// permissions block cannot accumulate and a future SDK default cannot silently
	// re-enable the sandbox.
	// One Edit rule covers Write and MultiEdit. The deny rules advise the agent;
	// they are not a security boundary.
	permissions := map[string]any{"defaultMode": "bypassPermissions"}
	if deny := denyManaged(settings, req.ManagedFiles); len(deny) > 0 {
		permissions["deny"] = deny
	}
	settings["permissions"] = permissions
	settings["sandbox"] = map[string]any{"enabled": false}

	// routd's `sessions` table pins one transcript per chat and resumes it, and Claude
	// Code's default 30-day retention would prune that transcript out from under it →
	// "No conversation found" → silent context loss. There is NO disable value (0
	// fails validation, min is 1 day), so a ~10000-year number is the only way never
	// to prune.
	settings["cleanupPeriodDays"] = 3650000

	servers, _ := settings["mcpServers"].(map[string]any)
	if servers == nil {
		servers = map[string]any{}
	}
	servers["arizuko"] = map[string]any{
		"command": "socat",
		"args":    []string{"STDIO", "UNIX-CONNECT:/run/ipc/gated.sock"},
	}
	settings["mcpServers"] = servers

	data, _ = json.MarshalIndent(settings, "", "  ")
	if err := safefs.WriteFile(cfg.GroupsDir, fp, append(data, '\n'), 0o644); err != nil {
		// settings.json carries the mcpServers socket; without it
		// the agent spawns with no reply/send tools and silently returns 0
		// messages ("typing but no reply"). A permission-denied here means the
		// group home isn't owned by the run uid — a misconfigured (hand-mkdir'd,
		// root-owned) home. Fail LOUD with the folder so it's not invisible.
		slog.Error("group home not writable — agent will run config-less and not reply; chown the home to the run uid",
			"folder", folder, "path", fp, "err", err)
		return err
	}
	slog.Debug("settings seeded", "path", fp)
	return nil
}

func denyManaged(settings map[string]any, managed []string) []string {
	permissions, _ := settings["permissions"].(map[string]any)
	existing, _ := permissions["deny"].([]any)
	var deny []string
	for _, rule := range existing {
		if text, ok := rule.(string); ok {
			deny = append(deny, text)
		}
	}
	for _, rel := range managed {
		deny = append(deny, "Edit(~/"+rel+")")
	}
	return slices.Compact(slices.Sorted(slices.Values(deny)))
}

func readPackageHooks(dataDir string, names []string, rel string) (map[string][]json.RawMessage, error) {
	hooks := map[string][]json.RawMessage{}
	for _, name := range names {
		path := filepath.Join(dataDir, "packages", name, filepath.FromSlash(rel))
		data, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		var config struct {
			Hooks map[string][]json.RawMessage `json:"hooks"`
		}
		if err := json.Unmarshal(data, &config); err != nil {
			return nil, fmt.Errorf("package hooks %s: %w", path, err)
		}
		for event, entries := range config.Hooks {
			hooks[event] = append(hooks[event], entries...)
		}
	}
	return hooks, nil
}

// identityEnv tells the agent who and where it is. Its skills read these names
// in a shell. Claude Code gives its shell the settings file's env; codex and pi
// give theirs the environment of the turn.
func identityEnv(cfg *core.Config, req runedv1.RunRequest) map[string]string {
	folder := string(req.Folder)
	return map[string]string{
		"WEB_HOST":               cfg.WebHost,
		"ARIZUKO_ASSISTANT_NAME": cfg.Name,
		"ARIZUKO_IS_ROOT":        flag(req.Elevated),
		"ARIZUKO_GROUP_FOLDER":   folder,
		"ARIZUKO_GROUP_NAME":     groupfolder.NameOf(folder),
		"ARIZUKO_WORLD":          worldOf(folder, req.Elevated),
	}
}
