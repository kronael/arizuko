package main

import (
	"testing"
	"time"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/objstore/dynstore/dyntest"
	"github.com/kronael/arizuko/routd"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/secrets"
	"github.com/kronael/arizuko/store/tasks"
)

func TestMain(m *testing.M) { dyntest.Main(m) }

func testPolicy(t *testing.T, h objstore.Store, sub string) auth.Policy {
	t.Helper()
	p, _, err := auth.ReadPolicy(store.NewOver(h), auth.Caller{Principal: sub})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Test fixtures for the two owner stores dashd reads. They go through the
// DAEMONS' OWN openers — a fixture built from routd.OpenMem/runed.OpenMem
// cannot drift, because there is no second statement of the schema to drift
// from.
//
// The hand-written CREATE TABLEs these replace had drifted twice with the whole
// suite green (BUGS F44): runedDB's `spawns` was missing `kind` AND still
// carried `mcp_token_jti`, so every runed-page test passed against a schema the
// daemon has not had for weeks — wrong in both directions at once. Adding one
// `kind` read to the page query turned every one of them red.

// routdDB is an empty routd store. Every table dashd's admin and page handlers
// read — groups, messages, routes, scheduled_tasks, task_run_logs, sessions,
// acl, secrets, audit_log, installed_packages, user_profiles,
// pending_actions — comes from routd's own opener.
func routdDB(t *testing.T) objstore.Store {
	t.Helper()
	d, err := routd.OpenMem()
	if err != nil {
		t.Fatalf("routd.OpenMem: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	seedOperators(t, d.Obj())
	return d.Obj()
}

// seedOperators holds the subs the fixtures stamp as operators (asOperator,
// the invites tests) in the policy, so the evaluator agrees with the signed
// `**` the request carries (BUGS L659).
func seedOperators(t *testing.T, h objstore.Store) {
	t.Helper()
	for _, sub := range []string{"op@x", "github:operator"} {
		seedGrant(t, h, core.ACLRow{Principal: sub, Action: "*", Scope: "**",
			Effect: "allow", GrantOption: true})
	}
}

// The seeds below land routd's rows through the writers routd itself uses.
// That is strictly better than addressing the items directly: a fixture that
// goes in through the same door production writes with cannot agree with a bug
// in that door. Each one picks the AUDIT-FREE twin, because the handler under
// test is what has to emit the audit row — a fixture that emitted one would let
// an audit-free handler pass.

// seedGrant grants one acl row.
func seedGrant(t *testing.T, h objstore.Store, row core.ACLRow) {
	t.Helper()
	if err := acl.PutACLRow(store.NewOver(h), row); err != nil {
		t.Fatalf("seed grant %s %s on %s: %v", row.Principal, row.Action, row.Scope, err)
	}
}

// seedAdmin grants one principal `admin` on one scope — the row requireAdmin
// consults.
func seedAdmin(t *testing.T, h objstore.Store, principal, scope string) {
	t.Helper()
	seedGrant(t, h, core.ACLRow{
		Principal: principal, Action: "admin", Scope: scope, Effect: "allow", GrantOption: true,
	})
}

// seedFolder creates one group, with the member edge PutGroupRow writes beside
// the row — the floor every folder is born holding.
func seedFolder(t *testing.T, h objstore.Store, folder string) {
	t.Helper()
	if err := groups.PutGroupRow(store.NewOver(h), core.Group{
		Folder: folder, AddedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("seed group %s: %v", folder, err)
	}
}

// seedScheduledTask creates one scheduled task. A caller-chosen id that is
// already taken is refused, so a fixture cannot silently replace one it seeded
// earlier in the same test.
func seedScheduledTask(t *testing.T, h objstore.Store, task core.Task) {
	t.Helper()
	if task.Created.IsZero() {
		task.Created = time.Now().UTC()
	}
	if err := tasks.CreateTask(store.NewOver(h), task); err != nil {
		t.Fatalf("seed task %s: %v", task.ID, err)
	}
}

// seedRoute writes one routing rule and answers the id the mint handed it —
// the handle every route handler is addressed by.
func seedRoute(t *testing.T, h objstore.Store, r core.Route) int64 {
	t.Helper()
	id, err := routes.PutRouteRow(store.NewOver(h), r)
	if err != nil {
		t.Fatalf("seed route %d %s -> %s: %v", r.Seq, r.Match, r.Target, err)
	}
	return id
}

// seedRouteToken mints one delivery credential for a jid. The raw bearer is
// derived from the jid so two tokens in one test never collide on the digest
// that IS their coordinate.
func seedRouteToken(t *testing.T, h objstore.Store, tok routes.RouteToken) {
	t.Helper()
	if tok.CreatedAt.IsZero() {
		tok.CreatedAt = time.Now().UTC()
	}
	if err := routes.InsertRouteToken(store.NewOver(h), "raw-"+tok.JID, tok); err != nil {
		t.Fatalf("seed route token %s: %v", tok.JID, err)
	}
}

// countGrants counts the grants one principal holds for one action.
func countGrants(t *testing.T, h objstore.Store, principal, action string) int {
	t.Helper()
	rows, err := acl.ListACL(store.NewOver(h), principal)
	if err != nil {
		t.Fatalf("read the grants of %s: %v", principal, err)
	}
	n := 0
	for _, r := range rows {
		if r.Action == action {
			n++
		}
	}
	return n
}

// countRoutes counts the rules matching a predicate, read through the table the
// router resolves.
func countRoutes(t *testing.T, h objstore.Store, match func(core.Route) bool) int {
	t.Helper()
	routes, err := routes.RouteTable(store.NewOver(h))
	if err != nil {
		t.Fatalf("read the route table: %v", err)
	}
	n := 0
	for _, r := range routes {
		if match(r) {
			n++
		}
	}
	return n
}

// countTasks counts the scheduled tasks matching a predicate, over every owner.
func countTasks(t *testing.T, h objstore.Store, match func(core.Task) bool) int {
	t.Helper()
	n := 0
	for _, task := range tasks.ListTasks(store.NewOver(h), "", true) {
		if match(task) {
			n++
		}
	}
	return n
}

// countRouteTokens counts one folder's delivery credentials whose jid matches.
func countRouteTokens(t *testing.T, h objstore.Store, folder string, match func(routes.RouteToken) bool) int {
	t.Helper()
	n := 0
	for _, tok := range routes.ListRouteTokens(store.NewOver(h), folder) {
		if match(tok) {
			n++
		}
	}
	return n
}

// hasFolder reports whether one group exists.
func hasFolder(t *testing.T, h objstore.Store, folder string) bool {
	t.Helper()
	_, ok := groups.GroupByFolder(store.NewOver(h), folder)
	return ok
}

// secretRows is every stored secret, with its blob AS IT IS AT REST — the
// projection `arizuko dump` reads, and the only one that carries the sealed
// text, because every other reader decrypts.
func secretRows(t *testing.T, h objstore.Store) []secrets.ArchiveSecretRow {
	t.Helper()
	rows, err := secrets.ExportSecretRows(t.Context(), store.NewOver(h))
	if err != nil {
		t.Fatalf("read the stored secrets: %v", err)
	}
	return rows
}

// rawSecretValue is one secret's blob at rest.
func rawSecretValue(t *testing.T, h objstore.Store, scope secrets.SecretScope, scopeID, key string) string {
	t.Helper()
	for _, r := range secretRows(t, h) {
		if r.ScopeKind == string(scope) && r.ScopeID == scopeID && r.Key == key {
			return r.Value
		}
	}
	t.Fatalf("no secret stored at %s/%s/%s", scope, scopeID, key)
	return ""
}

// countSecrets counts the stored secrets a predicate selects.
func countSecrets(t *testing.T, h objstore.Store, match func(secrets.ArchiveSecretRow) bool) int {
	t.Helper()
	n := 0
	for _, r := range secretRows(t, h) {
		if match == nil || match(r) {
			n++
		}
	}
	return n
}
