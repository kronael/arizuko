package runed

import (
	"encoding/json"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/kronael/arizuko/container"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/router"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/safefs"
)

// payload is the agent's stdin frame — ant/src/index.ts ContainerInput. The
// field ORDER is the wire order, so a reordering here reorders the JSON the
// agent parses; keep it beside the tags it names.
type payload struct {
	Prompt      string            `json:"prompt"`
	SessionID   string            `json:"sessionId,omitempty"`
	ChatJID     string            `json:"chatJid"`
	Folder      string            `json:"groupFolder"`
	Secrets     map[string]string `json:"secrets,omitempty"`
	MessageID   string            `json:"messageId,omitempty"`
	Persona     string            `json:"persona,omitempty"`
	SystemMd    string            `json:"systemMd,omitempty"`
	Interactive bool              `json:"interactive,omitempty"`
	Command     string            `json:"command,omitempty"`
	CommandSeen string            `json:"commandSeen,omitempty"`
}

// renderTurn is the ONE renderer: the wire request in, one Turn out. Every fact
// a sandbox receives is decided here — the mount table, the process environment,
// the stdin frame and the egress allowlist — so a substrate delivers bytes and
// names and reads no grant, persona or session id (runed/README.md § "The port carries one rendered turn").
// ttl is the run ceiling the caller armed ctx with; 0 means no ceiling.
func renderTurn(
	cfg *core.Config, folders *groupfolder.Resolver,
	req runedv1.RunRequest, handle string, ttl time.Duration,
) (Turn, error) {
	folder := string(req.Folder)
	gc := core.GroupConfig{Mounts: req.Mounts}
	groupDir, err := folders.GroupPath(folder)
	if err != nil {
		return Turn{}, err
	}

	queryTimeout := queryTimeoutMs(ttl)
	mounts, err := buildMounts(cfg, folders, req, gc, groupDir)
	if err != nil {
		return Turn{}, err
	}
	container.WriteGatewayCaps(groupDir, cfg)
	if err := seedSettings(filepath.Join(groupDir, ".claude"), cfg, req, queryTimeout); err != nil {
		return Turn{}, err
	}

	p := preparePayload(cfg, req, groupDir)
	// The payload carries MODEL CREDENTIALS ONLY: the operator anchors from the
	// host .env (secrets.EnvProfileKeys) as the base, with the trigger user's own
	// env-profile keys overlaid, so a web-chat user's BYOA key shadows the anchor
	// for that spawn. Anchors stay as the floor so a user without one still
	// reaches the LLM.
	//
	// A capability credential arrives here only when a `shell:env:<KEY>` grant
	// names it — routd resolves that per key and adds nothing without a row.
	// Every other secret is broker-resolved per tool call inside
	// ipc.CallConnectorTool, so it lives in the connector subprocess's env on the
	// host (SECURITY.md model).
	p.Secrets = spawnSecrets(cfg, req.Secrets)
	stdin, _ := json.Marshal(p)

	env := turnEnv(cfg, req, queryTimeout)
	env["CLAUDE_CONFIG_DIR"] = gvisorClaudeDir
	env["CODEX_HOME"] = gvisorCodexDir
	return Turn{
		Handle: handle,
		Folder: folder,
		Mounts: mounts,
		Env:    env,
		Stdin:  stdin,
		Egress: req.EgressAllowlist,
	}, nil
}

func turnEnv(cfg *core.Config, req runedv1.RunRequest, queryTimeout int64) map[string]string {
	env := map[string]string{"TZ": cfg.Timezone}
	if len(req.Harness) > 0 {
		env["ARIZUKO_HARNESS"] = string(req.Harness)
	}
	for key, value := range cfg.AgentEnv {
		if value != "" {
			env[key] = value
		}
	}
	if req.Agent != "" {
		env["ARIZUKO_AGENT"] = req.Agent
	}
	if queryTimeout > 0 {
		env["ARIZUKO_QUERY_TIMEOUT_MS"] = strconv.FormatInt(queryTimeout, 10)
	}
	// The URL is instance config; the key is this ONE turn's, minted by routd
	// and dead when the turn ends (routd/README.md), so it arrives with the request
	// and is never read from cfg.
	if cfg.ModelGatewayURL != "" {
		env["MODEL_GATEWAY_URL"] = cfg.ModelGatewayURL
		env["MODEL_GATEWAY_KEY"] = req.ModelGatewayKey
	}
	// Always emitted, "1" or "", so each gate reads present-and-false rather
	// than absent-and-ambiguous.
	maps.Copy(env, identityEnv(cfg, req))
	env["ARIZUKO_GH_WRITE"] = flag(req.GHWrite)
	env["ARIZUKO_PROGRESS"] = flag(req.Progress)
	return env
}

// flag renders a capability decision as the "1"-or-empty pair the guest reads.
func flag(on bool) string {
	if on {
		return "1"
	}
	return ""
}

func queryTimeoutMs(ttl time.Duration) int64 {
	if ttl <= 0 {
		return 0
	}
	return ttl.Milliseconds()
}

// preparePayload builds the stdin frame: the platform facts of this turn
// (topic, sender id) prefixed onto the rendered prompt.
func preparePayload(cfg *core.Config, req runedv1.RunRequest, groupDir string) payload {
	p := payload{
		Prompt:      req.MessageBatch,
		SessionID:   req.SessionID,
		ChatJID:     req.ChatJID,
		Folder:      string(req.Folder),
		MessageID:   req.TurnID,
		Interactive: req.Interactive,
		Command:     req.Command,
		CommandSeen: req.CommandSeen,
	}
	var ann []string
	if req.Topic != "" {
		ann = append(ann, "Topic session: "+req.Topic)
	}
	if ut := router.UserTag(req.TriggerSender); ut != "" {
		ann = append(ann, ut)
	}

	p.Persona = readOptional(cfg.GroupsDir, filepath.Join(groupDir, "PERSONA.md"))
	p.SystemMd = readOptional(cfg.GroupsDir, filepath.Join(groupDir, "SYSTEM.md"))

	if len(ann) > 0 {
		p.Prompt = strings.Join(ann, "\n") + "\n\n" + p.Prompt
	}
	return p
}

// maxGroupFile caps a group file read into the prompt.
const maxGroupFile = 1 << 20

// readOptional reads a group's own file, a regular file with no symlink on the
// path under root. Anything else is the file being absent, and is logged.
func readOptional(root, path string) string {
	data, err := safefs.ReadFile(root, path, maxGroupFile)
	if err != nil {
		if !os.IsNotExist(err) {
			slog.Warn("group file not read", "path", path, "err", err)
		}
		return ""
	}
	return strings.TrimSpace(string(data))
}
