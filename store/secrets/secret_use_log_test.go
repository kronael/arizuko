package secrets

import (
	"context"
	"strings"
	"testing"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/store/storetest"
)

// A broker secret read happens on the MCP surface — routd's
// ResolveConnectorSecrets is the one production caller, so a surface query
// for `mcp` finds these rows.
func TestSecretUseLogStampsTheMCPSurface(t *testing.T) {
	s := storetest.OpenMem(t)
	if err := LogSecretUse(s, SecretUseRow{
		Tool: "t", Key: "K", Scope: "folder", Folder: "eng",
		CallerSub: "github:bob", Status: "ok",
	}); err != nil {
		t.Fatalf("LogSecretUse: %v", err)
	}
	rows, err := audit.Query(context.Background(), s.Obj(), audit.Filter{Limit: 10})
	if err != nil {
		t.Fatalf("audit.Query: %v", err)
	}
	found := false
	for _, r := range rows {
		if r.Action == "secret.read" {
			found = true
			if r.Surface != audit.SurfaceMCP {
				t.Errorf("surface = %q, want %q", r.Surface, audit.SurfaceMCP)
			}
		}
	}
	if !found {
		t.Fatal("no secret.read audit row; this test checks nothing")
	}
}

// The `audit_log` row is the ONLY record a secret use has: the answer to "who
// used which secret, with which tool" is served from it on both faces,
// `GET /v1/audit?category=secret` and `query_audit` (BUGS L13).
//
// So every field of SecretUseRow must survive into that row. Dropping one from
// the event loses a forensic answer with nothing failing: the write still
// succeeds, the row still appears, and only the missing column says so. Each
// field is pinned here by name.
func TestSecretUseLogAuditTwinCarriesEveryField(t *testing.T) {
	s := storetest.OpenMem(t)
	use := SecretUseRow{
		SpawnID: "spawn-7", CallerSub: "github:bob", Folder: "eng/sre",
		Tool: "gh_search", Key: "GH_TOKEN", Scope: "folder",
		Status: "ok", LatencyMS: 42,
	}
	if err := LogSecretUse(s, use); err != nil {
		t.Fatalf("LogSecretUse: %v", err)
	}

	rows, err := audit.Query(context.Background(), s.Obj(), audit.Filter{Limit: 10})
	if err != nil {
		t.Fatalf("audit.Query: %v", err)
	}
	var row audit.Row
	for _, r := range rows {
		if r.Action == "secret.read" {
			row = r
			break
		}
	}
	if row.Action == "" {
		t.Fatal("no secret.read audit row; this test checks nothing")
	}

	// Key and Scope ride the resource coordinate; the rest are columns.
	for _, c := range []struct{ field, got, want string }{
		{"category", row.Category, audit.CategorySecret},
		{"actor", row.Actor, use.CallerSub},
		{"actor_sub", row.ActorSub, use.CallerSub},
		{"folder", row.Folder, use.Folder},
		{"scope", row.Scope, use.Scope},
		{"resource (key)", row.Resource, "secrets/folder/eng/sre/GH_TOKEN"},
		{"outcome", row.Outcome, audit.OutcomeOK},
		{"surface", row.Surface, audit.SurfaceMCP},
	} {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.field, c.got, c.want)
		}
	}
	if row.DurationMS != use.LatencyMS {
		t.Errorf("duration_ms = %d, want %d", row.DurationMS, use.LatencyMS)
	}
	if row.ID == "" {
		t.Error("id is empty: the row carries no instant, so no window can page it")
	}
	// Tool and SpawnID are the two that live in params_summary, which is where
	// a dropped field is least visible.
	for _, want := range []string{use.Tool, use.SpawnID} {
		if !strings.Contains(row.ParamsSummary, want) {
			t.Errorf("params_summary = %q, missing %q", row.ParamsSummary, want)
		}
	}
}
