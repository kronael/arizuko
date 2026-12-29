package routd

import (
	"fmt"
	"log/slog"
	"os"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/ingress"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/secrets"
)

// sibling_db.go is the federation surface: routd owns acl/acl_membership,
// secrets/secret_use_log (it holds SECRETS_KEY), scheduled_tasks/task_run_logs
// and pane_sessions (serving slakd); authd owns identity and
// runed owns session_log, both federated over HTTP.

// PaneContextJID returns (contextJID, true) when a Slack assistant pane exists
// for the DM channelID.
func (d *DB) PaneContextJID(channelID string) (string, bool) {
	p, ok := ingress.PaneInChannel(d.Store, channelID)
	if !ok {
		return "", false
	}
	return p.ContextJID, true
}

// AccountOf returns the account a sender is paired to, or the sender itself.
func (d *DB) AccountOf(sender string) (string, error) {
	edges, err := acl.ParentEdges(d.Store, sender)
	if err != nil {
		return "", err
	}
	for _, edge := range edges {
		if edge.AddedBy == schema.PairingAddedBy {
			return edge.Parent, nil
		}
	}
	return sender, nil
}

// EnvProfileSecrets resolves the caller's OWN user-scoped model credentials
// (BYOA) for the container env: those keys are spent by the SDK subprocess, not
// a tool call, so they have no broker path (SECURITY.md model). The
// narrowing lives HERE, not at the dispatch call site: an exported bulk reader
// is what a later one-liner re-opens the hole with, and this reader never asks
// for a folder at all.
func (d *DB) EnvProfileSecrets(userSub string) (map[string]string, error) {
	out := map[string]string{}
	if userSub == "" {
		return out, nil
	}
	rows, err := secrets.ListSecrets(d.Store, secrets.ScopeUser, userSub)
	if err != nil {
		return nil, fmt.Errorf("read the model credentials of %s: %w", userSub, err)
	}
	for _, r := range rows {
		if _, ok := secrets.EnvProfileKeys[r.Key]; ok {
			out[r.Key] = r.Value
		}
	}
	return out, nil
}

// ShellEnvSecrets resolves the folder credentials an explicit `shell:env:<KEY>`
// grant marks readable from the agent's own shell — ONLY granted keys, never
// the whole set, the EnvProfileSecrets discipline. Folder rows only: no user
// row enters the shell, whoever triggered the turn (5/33 §"Where the axis
// deliberately does NOT reach"). Env-profile keys are dropped
// even when granted: they already have a path, and the store rejects folder
// scope for them. A secrets.SharedShellKeys key is only the `.env` value its daemon
// uses; a user or folder row of that name is ignored. policy is the folder's
// own, from FolderPolicy.
func (d *DB) ShellEnvSecrets(policy auth.Policy, folder string) (map[string]string, error) {
	out := map[string]string{}
	if folder == "" {
		return out, nil
	}
	vals, err := secrets.FolderSecretsResolved(d.Store, folder)
	if err != nil {
		return nil, err
	}
	for _, k := range secrets.SharedShellKeys {
		delete(vals, k)
		if v := os.Getenv(k); v != "" {
			vals[k] = v
		}
	}
	keys := make([]string, 0, len(vals))
	for k := range vals {
		if _, ok := secrets.EnvProfileKeys[k]; ok {
			continue
		}
		keys = append(keys, k)
	}
	for _, k := range policy.ShellEnvKeys(folder, keys) {
		out[k] = vals[k]
	}
	return out, nil
}

// FolderPolicy reads the policy of a folder's own principal once, for a caller
// that asks it several questions. A failed read denies every one of them.
func (d *DB) FolderPolicy(folder string) auth.Policy {
	policy, _, err := auth.ReadPolicy(d.Store, auth.Caller{Principal: "folder:" + folder})
	if err != nil {
		slog.Error("folder policy read failed; denying", "folder", folder, "err", err)
		return auth.Policy{}
	}
	return policy
}

// ConnectorSecrets narrows the resolved secrets to the `required` names a
// connector declares; callerSub overlays the user's own secrets on the folder
// defaults (BYOA). A user-scoped surrogate-OAuth row (SECURITY.md) is refreshed
// in place near expiry: a DEFINITIVE rejection nulls the row, drops the key and
// returns a "reconnect" error; a transient failure keeps the stale token. The
// scopes are taken AFTER the refresh, so a dropped key reads as missing, not
// as a credential that was spent.
func (d *DB) ConnectorSecrets(folder, callerSub string, required []string) (map[string]string, map[string]secrets.SecretScope, error) {
	return d.connectorSecrets(folder, callerSub, required, false)
}

// RefreshConnectorSecrets FORCES the surrogate refresh: the reactive half of
// SECURITY.md, called once behind a 401, because an optimistic `expires_in`
// leaves expires_at looking healthy. No secret.read row: a retry of the
// SAME call, already audited by the ConnectorSecrets that opened it.
func (d *DB) RefreshConnectorSecrets(folder, callerSub string, required []string) (map[string]string, error) {
	out, _, err := d.connectorSecrets(folder, callerSub, required, true)
	return out, err
}

func (d *DB) connectorSecrets(folder, callerSub string, required []string, force bool) (map[string]string, map[string]secrets.SecretScope, error) {
	if len(required) == 0 {
		return map[string]string{}, map[string]secrets.SecretScope{}, nil
	}
	all, allScopes, err := secrets.FolderSecretsResolvedForUser(d.Store, folder, callerSub)
	if err != nil {
		return nil, nil, err
	}
	out := make(map[string]string, len(required))
	for _, k := range required {
		if v, ok := all[k]; ok {
			out[k] = v
		}
	}
	if d.surrogate != nil && callerSub != "" {
		err = d.refreshOAuth(callerSub, required, out, force)
	}
	scopes := make(map[string]secrets.SecretScope, len(required))
	for _, k := range required {
		if _, ok := out[k]; !ok {
			scopes[k] = secrets.ScopeMissing
			continue
		}
		scopes[k] = allScopes[k]
	}
	return out, scopes, err
}

// UserScopes returns the distinct allow-scopes a sub has, expanding membership
// transitively — the snapshot authd takes at login. A listing, never a verdict.
func (d *DB) UserScopes(sub string) ([]string, error) {
	return auth.UserScopes(d.Store, sub)
}

// Authorize is the per-call row-ACL check for a caller that IS its own
// principal — the operator REST/resreg face. A no-match denies. The agent turn
// uses AuthorizeTurn.
func (d *DB) Authorize(sub, folder, action string, params map[string]string) bool {
	caller := auth.Caller{Principal: sub}
	return auth.Authorize(d.Store, caller, action, folder, params)
}

// AuthorizeTurn is the agent tool-call check on the two axes of 5/33-paths-roles:
// turnFolder is the ROUTE and confers in full; senderSub is the attested sender
// and adds only inside that folder's subtree; scope is the ACTUAL target. Two
// fields, never one stacked string — that is how a confused deputy gets built.
func (d *DB) AuthorizeTurn(senderSub, turnFolder, scope, action string, params map[string]string) bool {
	caller := auth.Caller{Principal: senderSub, Route: turnFolder}
	if action == "admin" && scope == "**" {
		p, _, err := auth.ReadPolicy(d.Store, caller)
		return err == nil && p.IsOperator()
	}
	return auth.Authorize(d.Store, caller, action, scope, params)
}

// CheckHold asks whether this folder's call must wait for a human (template/web/pub/arizuko/reference/grants.html).
// Deliberately NOT routed through Authorize — see auth.CheckHold for why the
// operator's (*, **) row would otherwise hold every tool.
func (d *DB) CheckHold(sub, folder, tool string, params map[string]string) (bool, error) {
	return auth.CheckHold(d.Store, auth.Caller{Principal: sub}, tool, folder, params)
}

// IsOperator reports whether sub may administer the global scope.
func (d *DB) IsOperator(sub string) bool {
	return auth.IsOperatorSub(d.Store, sub)
}
