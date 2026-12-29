// Package v1 is runed's published contract: the wire types plus a thin HTTP client
// for /v1/*. It imports only types/ — no arizuko-internal domain packages — so
// routd can call runed without dragging in core (ARCHITECTURE.md § Daemon
// conventions). The POST /v1/runs shapes are PINNED to the peer rendering in
// routd/README.md and runed/README.md; any drift between this package and routd's call
// site is a contract break.
package v1

import (
	"encoding/json"

	"github.com/kronael/arizuko/types"
)

// RunRequest is the body of POST /v1/runs: routd decided a batch routes
// to Folder and rendered the prompt; runed runs it. message_batch is the
// rendered prompt STRING (sysMsgs+autocalls+persona+<observed>+feed), not
// an array — routd renders, runed runs.
type RunRequest struct {
	Packages []string `json:"packages"`
	Agent    string   `json:"agent,omitempty"`
	// ManagedFiles are the group-home paths package sync rewrites; the
	// renderer denies the agent's file tools on them (advisory, not a boundary).
	ManagedFiles  []string        `json:"managed_files,omitempty"`
	Folder        types.Folder    `json:"folder"`
	Topic         string          `json:"topic"`
	ChatJID       string          `json:"chat_jid"`
	SessionID     string          `json:"session_id"`     // empty = fresh; runed resumes if non-empty
	MessageBatch  string          `json:"message_batch"`  // rendered prompt STRING
	TriggerSender string          `json:"trigger_sender"` // engagement-skip policy only; NOT token identity
	TurnID        string          `json:"turn_id"`        // triggering inbound id; echoed on callbacks
	Harness       json.RawMessage `json:"harness,omitempty"`
	// Command is a scheduled task's shell command. The agent runtime runs it
	// before the prompt and calls the model only when its outcome differs from
	// CommandSeen.
	Command     string        `json:"command,omitempty"`
	CommandSeen string        `json:"command_seen,omitempty"`
	Mounts      []types.Mount `json:"mounts,omitempty"`
	Interactive bool          `json:"interactive,omitempty"` // a terminal on the session: holds the whole folder until the TUI ends
	Isolated    bool          `json:"isolated"`              // timed-isolated:* runs: one-off container, no session persist
	// Elevated is the operator /root elevation signal: routd sets it true ONLY
	// for a turn an operator raised via /root (steer.go cmdRoot). The renderer
	// turns it into tier 0: the /var/lib/groups mount and ARIZUKO_IS_ROOT=1. A
	// normal spawn is never root; folder shape does not grant it.
	Elevated bool `json:"elevated,omitempty"`
	// Progress is routd's decision that a progress line can show for this turn: a
	// person is owed an answer and the reply chat edits and deletes. The
	// renderer turns it into ARIZUKO_PROGRESS=1 for fallback status text.
	Progress bool `json:"progress,omitempty"`
	// WebPublish enables the guest publishing surfaces.
	WebPublish bool `json:"web_publish,omitempty"`
	// GHWrite lets the agent make the GitHub writes ant's gh gate refuses by
	// default — approving, merging, opening a pull request, cutting a release.
	// The gate is defence in depth either way: the token's own scope is the lock.
	GHWrite         bool     `json:"gh_write,omitempty"`
	EgressAllowlist []string `json:"egress_allowlist,omitempty"`
	// Secrets is the trigger user's own MODEL credentials (secrets.EnvProfileKeys),
	// resolved + DECRYPTED by routd (it holds SECRETS_KEY; runed has no store).
	// runed injects them as container env at spawn so the agent's own LLM calls use
	// the user's key. A capability credential rides along ONLY when an explicit
	// `shell:env:<KEY>` grant names it (SECURITY.md model), because a CLI the
	// agent drives itself has no tool call to broker; every other one is brokered
	// per tool call and never enters the container. Empty =
	// inject nothing. Plaintext on this hop: routd→runed is the trusted compose
	// network, same boundary the brokered agent token already crosses.
	Secrets map[string]string `json:"secrets,omitempty"`
	// ModelGatewayKey is THIS turn's virtual key at the model gateway, minted
	// by routd against the master key it alone holds, carrying the folder's
	// remaining daily budget and the run ceiling as a TTL (routd/README.md). runed
	// injects it as the container's MODEL_GATEWAY_KEY and never sees the key
	// that made it. Empty means the instance runs no gateway, and the container
	// then carries the model credential in Secrets as before.
	ModelGatewayKey string `json:"model_gateway_key,omitempty"`
}

// RunOutcome is the synchronous response of POST /v1/runs, returned when the run
// completes. Frames arrive out-of-band during the run via the callbacks.
//
// Outcome ∈ ok|error. Busy=true means "this is NOT a turn-boundary
// outcome — do not treat Outcome as authoritative": nothing ran, either because
// runed did not admit the run or because a DELETE killed it before launch. routd
// MUST NOT advance the cursor and MUST NOT consume the input.
//
// Terminal=true qualifies Outcome=error and forbids automatic retry, including
// after a run timeout. routd uses this decision without parsing Error.
type RunOutcome struct {
	RunID    string `json:"run_id"`
	Outcome  string `json:"outcome"` // ok|error
	Error    string `json:"error"`
	Busy     bool   `json:"busy"`
	Terminal bool   `json:"terminal,omitempty"`
	TimedOut bool   `json:"timed_out,omitempty"`
	// Logins are the credentials of RunRequest.Secrets the guest refreshed.
	Logins map[string]string `json:"logins,omitempty"`
}

// LoginRequest is the body of POST /v1/logins: Service is a secrets.Login's.
type LoginRequest struct {
	Service string `json:"service"`
}

// LoginEvent is one line of POST /v1/logins' response, an NDJSON stream that
// ends with done or failed. started carries ID, the handle for a pasted code;
// challenge carries URL and, when the vendor's page asks for one, Code.
type LoginEvent struct {
	Kind       string `json:"kind"`
	ID         string `json:"id,omitempty"`
	URL        string `json:"url,omitempty"`
	Code       string `json:"code,omitempty"`
	Credential string `json:"credential,omitempty"`
	Error      string `json:"error,omitempty"`
}

const (
	LoginStarted   = "started"
	LoginChallenge = "challenge"
	LoginDone      = "done"
	LoginFailed    = "failed"
)

// LoginCodeRequest is the body of POST /v1/logins/{id}/code.
type LoginCodeRequest struct {
	Code string `json:"code"`
}

// Outcome values (the contract routd keys on).
const (
	OutcomeOK    = "ok"
	OutcomeError = "error"
)

// RunStatus is GET /v1/runs/{run_id}. session_id is the runtime echo read
// from spawns.session_id (envelope step 4) — runed never consults routd's
// lineage-authoritative sessions for this.
type RunStatus struct {
	RunID     string `json:"run_id"`
	Folder    string `json:"folder"`
	Topic     string `json:"topic"`
	State     string `json:"state"`
	Outcome   string `json:"outcome"`
	SessionID string `json:"session_id"`
	CreatedAt string `json:"created_at"`
	StartedAt string `json:"started_at"`
	EndedAt   string `json:"ended_at"`
}

// HoldRequest is the body of POST /v1/holds: claim Folder's run slot for an
// external, folder-exclusive job (runed/README.md). While the hold stands no agent turn
// can start in that folder; routd's dispatch gets Busy and re-feeds. Reason is
// recorded on the spawn row so an operator sees WHY the folder is held — a hold is
// a spawns row like any other run.
type HoldRequest struct {
	Folder types.Folder `json:"folder"`
	Reason string       `json:"reason"`
}

// HoldOutcome is POST /v1/holds' response, returned as soon as the slot is claimed.
// That is why holds are their own endpoint rather than a Kind on POST /v1/runs:
// RunOutcome's pinned contract returns at the turn boundary, and a hold's whole
// point is to hand the caller a handle while the run is still open.
//
// RunID is that handle — release with DELETE /v1/runs/{run_id}. Busy=true means
// the folder already had a live run and NOTHING was claimed. A holder that dies
// without releasing does not wedge the folder: RunTTL expires the hold.
type HoldOutcome struct {
	RunID string `json:"run_id"`
	Busy  bool   `json:"busy"`
}

// StopRunRequest is the body of POST /v1/runs/stop: the operator-kill path
// (routd's /stop command). runed kills every live spawn of the folder, or with
// TurnID only the spawn of that turn. By folder and turn, not run_id, because
// routd learns a run's run_id only when the run returns.
type StopRunRequest struct {
	Folder string `json:"folder"`
	TurnID string `json:"turn_id,omitempty"`
}

// StopRunResponse reports whether a live spawn was found + killed. killed=false
// is the no-active-container case (routd renders gated's exact /stop text).
type StopRunResponse struct {
	Killed bool `json:"killed"`
}

// RecentSessionRecord is one GET /v1/spawn_sessions/recent entry: the full
// session_log row routd needs for the new_session continuity hint and the
// inspect_session tool. It round-trips a core.SessionRecord losslessly.
type RecentSessionRecord struct {
	ID           string `json:"id"`
	GroupFolder  string `json:"group_folder"`
	SessionID    string `json:"session_id"`
	StartedAt    string `json:"started_at"`
	EndedAt      string `json:"ended_at"`
	Result       string `json:"result"`
	Error        string `json:"error"`
	MessageCount int    `json:"message_count"`
}

// RecentSessionsResponse is GET /v1/spawn_sessions/recent — the n newest session_log
// rows for a folder, newest first.
type RecentSessionsResponse struct {
	Sessions []RecentSessionRecord `json:"sessions"`
}

// Err is the uniform JSON error envelope across the /v1/* surface.
type Err struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}
