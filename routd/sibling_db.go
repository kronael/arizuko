package routd

import (
	"log/slog"
	"os"
	"time"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/ipc"
	"github.com/kronael/arizuko/store"
)

// sibling_db.go is the federation surface: routd owns acl/acl_membership,
// secrets/secret_use_log (it holds SECRETS_KEY), scheduled_tasks/task_run_logs
// and pane_sessions (serving slakd); authd owns identity and
// runed owns session_log, both federated over HTTP.

// Tasks reads scheduled_tasks for the tasks.json spawn snapshot: a root group
// sees every task; a child sees only its own.
func (d *DB) Tasks(folder string, isRoot bool) []core.Task {
	return d.ListTasks(folder, isRoot)
}

// PaneContextJID returns (contextJID, true) when a Slack assistant pane exists
// for the DM channelID.
func (d *DB) PaneContextJID(channelID string) (string, bool) {
	p, ok := d.PaneInChannel(channelID)
	if !ok {
		return "", false
	}
	return p.ContextJID, true
}

// SetPaneContext upserts the workspace-channel context for the pane keyed by
// channelID (behind POST /v1/pane).
func (d *DB) SetPaneContext(channelID, contextJID string) error {
	return d.SetPaneContextByChannel(channelID, contextJID)
}

// UpsertPane creates/refreshes the pane row keyed by (team, user, thread)
// (behind POST /v1/pane op=open).
func (d *DB) UpsertPane(teamID, userID, threadTS, channelID string) error {
	return d.OpenPane(teamID, userID, threadTS, channelID)
}

// SetPaneContextByTriple updates the pane's workspace-channel context keyed by
// (team, user, thread); empty contextJID clears it.
func (d *DB) SetPaneContextByTriple(teamID, userID, threadTS, contextJID string) error {
	return d.Store.SetPaneContext(teamID, userID, threadTS, contextJID)
}

// EnvProfileSecrets resolves the caller's OWN user-scoped model credentials
// (BYOA) for the container env: those keys are spent by the SDK subprocess, not
// a tool call, so they have no broker path (SECURITY.md model). The
// narrowing lives HERE, not at the dispatch call site: an exported bulk reader
// is what a later one-liner re-opens the hole with, and this reader never asks
// for a folder at all.
func (d *DB) EnvProfileSecrets(userSub string) map[string]string {
	out := map[string]string{}
	if userSub == "" {
		return out
	}
	rows, err := d.ListSecrets(store.ScopeUser, userSub)
	if err != nil {
		return out
	}
	for _, r := range rows {
		if _, ok := store.EnvProfileKeys[r.Key]; ok {
			out[r.Key] = r.Value
		}
	}
	return out
}

// ShellEnvSecrets resolves the folder credentials an explicit `shell:env:<KEY>`
// grant marks readable from the agent's own shell — ONLY granted keys, never
// the whole set, the EnvProfileSecrets discipline. Env-profile keys are dropped
// even when granted: they already have a path, and the store rejects folder
// scope for them. A store.SharedShellKeys key is only the `.env` value its daemon
// uses; a user or folder row of that name is ignored. policy is the folder's
// own, from FolderPolicy.
func (d *DB) ShellEnvSecrets(policy auth.Policy, folder, userSub string) (map[string]string, error) {
	out := map[string]string{}
	if folder == "" {
		return out, nil
	}
	vals, _, err := d.FolderSecretsResolvedForUser(folder, userSub)
	if err != nil {
		return nil, err
	}
	for _, k := range store.SharedShellKeys {
		delete(vals, k)
		if v := os.Getenv(k); v != "" {
			vals[k] = v
		}
	}
	keys := make([]string, 0, len(vals))
	for k := range vals {
		if _, ok := store.EnvProfileKeys[k]; ok {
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

// SetSecret seals + upserts one folder/user secret (behind POST /v1/secrets).
func (d *DB) SetSecret(scope store.SecretScope, scopeID, key, value string) error {
	return d.Store.SetSecret(scope, scopeID, key, value)
}

// DeleteSecret removes one folder/user secret (behind DELETE /v1/secrets/{key});
// ErrSecretNotFound when no row matched.
func (d *DB) DeleteSecret(scope store.SecretScope, scopeID, key string) error {
	return d.Store.DeleteSecret(scope, scopeID, key)
}

// ConnectorSecrets narrows the resolved secrets to the `required` names a
// connector declares; callerSub overlays the user's own secrets on the folder
// defaults (BYOA). A user-scoped surrogate-OAuth row (SECURITY.md) is refreshed
// in place near expiry: a DEFINITIVE rejection nulls the row, drops the key and
// returns a "reconnect" error; a transient failure keeps the stale token. The
// scopes are taken AFTER the refresh, so a dropped key reads as missing, not
// as a credential that was spent.
func (d *DB) ConnectorSecrets(folder, callerSub string, required []string) (map[string]string, map[string]store.SecretScope, error) {
	return d.connectorSecrets(folder, callerSub, required, false)
}

// RefreshConnectorSecrets FORCES the surrogate refresh: the reactive half of
// SECURITY.md, called once behind a 401, because an optimistic `expires_in`
// leaves expires_at looking healthy. No secret_use_log row: a retry of the
// SAME call, already audited by the ConnectorSecrets that opened it.
func (d *DB) RefreshConnectorSecrets(folder, callerSub string, required []string) (map[string]string, error) {
	out, _, err := d.connectorSecrets(folder, callerSub, required, true)
	return out, err
}

func (d *DB) connectorSecrets(folder, callerSub string, required []string, force bool) (map[string]string, map[string]store.SecretScope, error) {
	if len(required) == 0 {
		return map[string]string{}, map[string]store.SecretScope{}, nil
	}
	all, allScopes, err := d.FolderSecretsResolvedForUser(folder, callerSub)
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
	scopes := make(map[string]store.SecretScope, len(required))
	for _, k := range required {
		if _, ok := out[k]; !ok {
			scopes[k] = store.ScopeMissing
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
	return sub != "" && auth.Authorize(d.Store, auth.Caller{Principal: sub}, "admin", "**", nil)
}

// DueTasks atomically claims + returns the tasks ready to fire for the scheduler.
func (d *DB) DueTasks(now time.Time) ([]core.Task, error) { return d.Store.DueTasks(now) }

// RecoverFiringTasks re-arms tasks stranded in 'firing' by a crash mid-fire.
func (d *DB) RecoverFiringTasks() (int64, error) { return d.Store.RecoverFiringTasks() }

// RecordTaskRun appends one task_run_logs row for the scheduler.
func (d *DB) RecordTaskRun(l store.TaskRunLog) error { return d.Store.RecordTaskRun(l) }

// TaskRunLogs reads a task's run history, translated to ipc.TaskRunLog.
func (d *DB) TaskRunLogs(taskID string, limit int) []ipc.TaskRunLog {
	return toTaskRunLogs(d.Store.TaskRunLogs(taskID, limit))
}

// AllRunLogs returns recent task_run_logs rows across all tasks (GET /v1/tasks/runs).
func (d *DB) AllRunLogs(limit int) []ipc.TaskRunLog {
	return toTaskRunLogs(d.Store.AllRunLogs(limit))
}

func toTaskRunLogs(rows []store.TaskRunLog) []ipc.TaskRunLog {
	out := make([]ipc.TaskRunLog, len(rows))
	for i, r := range rows {
		out[i] = ipc.TaskRunLog(r)
	}
	return out
}
