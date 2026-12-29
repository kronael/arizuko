package runed

import (
	"log/slog"
	"maps"
	"os"
	"sort"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store/secrets"
)

// readSecrets is the operator platform fallback: every env-profile model
// key set in the host .env is passed through to the guest. Iterating
// secrets.EnvProfileKeys (the canonical set) instead of a local literal keeps
// it from drifting — the list previously carried only 2 of the 4 keys, so a
// platform OPENAI_API_KEY / CODEX_API_KEY in .env never reached the agent.
func readSecrets() map[string]string {
	var s map[string]string
	for k := range secrets.EnvProfileKeys {
		if v := os.Getenv(k); v != "" {
			if s == nil {
				s = make(map[string]string, len(secrets.EnvProfileKeys))
			}
			s[k] = v
		}
	}
	return s
}

// spawnSecrets is the one secret map a guest receives: the operator anchors
// under the trigger user's own env-profile rows. A configured model gateway
// holds the real credential and the turn presents MODEL_GATEWAY_KEY instead
// (turnEnv), so the model keys are withheld from BOTH sources — a filter on
// readSecrets alone would still hand the user's own row to the guest
// (SECURITY.md). Every other key, a `shell:env:<KEY>` grant, passes
// through unchanged; with no gateway the map is exactly the merge.
func spawnSecrets(cfg *core.Config, override map[string]string) map[string]string {
	s := mergeSecrets(readSecrets(), override)
	for key := range loginFiles {
		delete(s, key) // stageLogins mounts it
	}
	if cfg.ModelGatewayURL == "" {
		return s
	}
	var dropped []string
	for k := range secrets.EnvProfileKeys {
		if _, held := s[k]; held {
			dropped = append(dropped, k)
		}
		delete(s, k)
	}
	// Saying so is the whole of BUGS `L404`. A BYOC row does not resolve into a
	// gateway virtual key (SECURITY.md): nothing builds that translation, so
	// the key is DROPPED. A person who set their own credential and gets the
	// operator's gateway instead has no way to learn it from any surface — the turn
	// just bills somebody else. One line per spawn is not the feature, it is the
	// refusal to discard a choice in silence.
	if len(dropped) > 0 {
		sort.Strings(dropped)
		slog.Warn("byoc credential dropped: the model gateway holds the credential and "+
			"nothing translates an env-profile row into a gateway key (SECURITY.md, BUGS L404)",
			"keys", dropped, "gateway", cfg.ModelGatewayURL)
	}
	return s
}

// SpawnHoldsModelCredential reports whether every spawn from this
// configuration carries the operator model credential in the guest's env: no
// gateway to withhold it (spawnSecrets) and an anchor set. runed logs it once
// at start. Agent shells inherit these credentials for nested model CLIs.
// Every process in the guest shares one uid, and /proc/<pid>/environ is readable
// across siblings. Only the model gateway withholds the raw credential.
func SpawnHoldsModelCredential(cfg *core.Config) bool {
	return cfg.ModelGatewayURL == "" && readSecrets() != nil
}

// mergeSecrets overlays override onto base (override wins per key) and returns
// the combined env map. base is the operator anchors (floor); override is the
// trigger user's own env-profile keys (BYOA) — so a user's own ANTHROPIC_API_KEY
// shadows the operator anchor, while a user with no BYOA key keeps the anchor.
// A login takes the operator keys it replaces out of base.
// Both sides hold secrets.EnvProfileKeys only; capability credentials are brokered.
func mergeSecrets(base, override map[string]string) map[string]string {
	if base == nil {
		base = make(map[string]string, len(override))
	}
	for _, login := range secrets.Logins {
		if override[login.Key] == "" {
			continue
		}
		for _, key := range login.Replaces {
			delete(base, key)
		}
	}
	maps.Copy(base, override)
	return base
}
