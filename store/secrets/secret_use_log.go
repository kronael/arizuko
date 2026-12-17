package secrets

// secret_use_log.go records every secret a tool call resolved, one audit_log row
// (`secret.read`) per (tool call × resolved key), written by the broker
// middleware (SECURITY.md). The `secret_use_log` entity is no longer written: it
// had no reader, an operator reads the audit row, and its rows stay until BUGS
// L13 drops the table.

import (
	"context"
	"fmt"
	"time"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/store"
)

// SecretUseRow is one use as the broker middleware reports it (SECURITY.md). It
// persists as one audit_log row (category=secret, action=secret.read) per call.
type SecretUseRow struct {
	TS        time.Time
	SpawnID   string
	CallerSub string
	Folder    string
	Tool      string
	Key       string
	Scope     string // "user" | "folder" | "missing"
	Status    string // "ok" | "err" | "timeout"
	LatencyMS int64
}

// LogSecretUse records one resolved secret as its audit_log row. A refusal is a
// FAULT rather than a race: a secret read that silently recorded nothing is the
// one outcome SECURITY.md exists to prevent.
func LogSecretUse(s *store.Store, r SecretUseRow) error {
	if r.TS.IsZero() {
		r.TS = time.Now().UTC()
	}
	out := audit.OutcomeOK
	errMsg := ""
	switch r.Status {
	case "err", "timeout":
		out = audit.OutcomeError
		errMsg = r.Status
	}
	ev := audit.Event{
		Category: audit.CategorySecret,
		Action:   "secret.read",
		Actor:    r.CallerSub,
		ActorSub: r.CallerSub,
		// The one production writer is routd's MCP broker middleware, so the
		// surface is `mcp`.
		Surface:    audit.SurfaceMCP,
		Resource:   "secrets/" + r.Scope + "/" + r.Folder + "/" + r.Key,
		Scope:      r.Scope,
		Folder:     r.Folder,
		Outcome:    out,
		ErrorMsg:   errMsg,
		DurationMS: r.LatencyMS,
		ParamsSummary: map[string]any{
			"tool":     r.Tool,
			"spawn_id": r.SpawnID,
		},
	}
	_, record := audit.WriteFor(ev)
	if err := s.WriteEntities(context.Background(), nil, record); err != nil {
		return fmt.Errorf("record the use of %s: %w", r.Key, err)
	}
	return nil
}
