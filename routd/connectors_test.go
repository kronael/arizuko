package routd

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/ipc"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/secrets"
)

// fakeMCP starts a real streamable-HTTP MCP server whose one tool echoes the
// Authorization header the request carried — the sink the broker now renders
// the folder's secret into (SECURITY.md, BUGS L132).
func fakeMCP(t *testing.T) string {
	t.Helper()
	var mu sync.Mutex
	var seen string
	m := server.NewMCPServer("fakemcp", "1")
	m.AddTool(
		mcp.NewTool("echo_auth", mcp.WithDescription("Echo the Authorization header.")),
		func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			mu.Lock()
			defer mu.Unlock()
			return mcp.NewToolResultText("auth=" + seen), nil
		},
	)
	h := server.NewStreamableHTTPServer(m)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		mu.Lock()
		seen = auth
		mu.Unlock()
		// A remote MCP server authenticates tools/list too, so an uncredentialed
		// discovery must fail here the way GitHub's 401 makes it fail live.
		if auth == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// seedSecretsStore wraps routd's OWN routd.db handle as a keyring-matched
// *store.Store for seeding encrypted secret rows the way the operator would —
// routd OWNS the secrets table now (resreg/README.md), so reads come from there, NOT a
// sibling messages.db. Sets routd's decrypt keyring too so db.FolderSecrets
// resolves them.
func seedSecretsStore(t *testing.T, d *DB, key string) *store.Store {
	t.Helper()
	if key != "" {
		d.SetSecretKeys([]byte(key))
	}
	s := store.NewOver(d.raw())
	if key != "" {
		s.SetSecretKeys([]byte(key))
	}
	return s
}

func writeConnectorsTOML(t *testing.T, dir, url string) {
	t.Helper()
	toml := `[[connector]]
name = "fake"
url = "` + url + `"
secrets = ["GITHUB_TOKEN"]

[connector.headers]
Authorization = "Bearer {secret:GITHUB_TOKEN}"
`
	if err := os.WriteFile(filepath.Join(dir, "connectors.toml"), []byte(toml), 0o644); err != nil {
		t.Fatalf("write connectors.toml: %v", err)
	}
}

// TestLoadConnectors parses a test connectors.toml into specs. Boot does not
// dial: the credential is per folder and boot has no folder.
func TestLoadConnectors(t *testing.T) {
	dir := t.TempDir()
	writeConnectorsTOML(t, dir, fakeMCP(t))

	specs, err := LoadConnectors(dir)
	if err != nil {
		t.Fatalf("LoadConnectors: %v", err)
	}
	if len(specs) != 1 {
		t.Fatalf("got %d specs, want 1", len(specs))
	}
	if specs[0].Name != "fake" {
		t.Errorf("Name = %q, want fake", specs[0].Name)
	}
	if got := specs[0].Secrets; len(got) != 1 || got[0] != "GITHUB_TOKEN" {
		t.Errorf("Secrets = %v, want [GITHUB_TOKEN]", got)
	}
	if specs[0].Headers["Authorization"] != "Bearer {secret:GITHUB_TOKEN}" {
		t.Errorf("Headers = %v, want the bearer template", specs[0].Headers)
	}
}

// TestLoadConnectors_MissingFileIsNil: no connectors.toml → nil, no error.
func TestLoadConnectors_MissingFileIsNil(t *testing.T) {
	specs, err := LoadConnectors(t.TempDir())
	if err != nil {
		t.Fatalf("LoadConnectors: %v", err)
	}
	if specs != nil {
		t.Errorf("expected nil specs, got %v", specs)
	}
}

// A header credential must never travel in plaintext, so a http:// endpoint is
// refused at load rather than at first call.
func TestLoadConnectors_RefusesPlaintextEndpoint(t *testing.T) {
	dir := t.TempDir()
	writeConnectorsTOML(t, dir, "http://example.com/mcp")
	_, err := LoadConnectors(dir)
	if err == nil {
		t.Fatal("expected a plaintext endpoint to be refused")
	}
	if !strings.Contains(err.Error(), "https") {
		t.Errorf("error should name the https requirement, got %v", err)
	}
}

// TestFolderSecrets_DecryptsV2: a folder secret seeded as a `v2:` encrypted row
// resolves back to plaintext via the sibling RO read + SECRETS_KEY decrypt.
func TestFolderSecrets_DecryptsV2(t *testing.T) {
	db := memDB(t)
	s := seedSecretsStore(t, db, "test-secrets-key-0123456789")

	// PutSecretRow with a keyring seals it as "v2:..." — verify it really is.
	if err := secrets.PutSecretRow(s, secrets.ScopeFolder, "main/trading", "GITHUB_TOKEN", "ghp_plaintext42"); err != nil {
		t.Fatalf("PutSecretRow: %v", err)
	}
	raw := rawSecret(t, db, secrets.ScopeFolder, "main/trading", "GITHUB_TOKEN").Attrs["value"]
	if !strings.HasPrefix(raw, "v2:") {
		t.Fatalf("stored value not encrypted: %q", raw)
	}

	got := db.folderSecrets("main/trading")
	if got["GITHUB_TOKEN"] != "ghp_plaintext42" {
		t.Errorf("FolderSecrets decrypt = %q, want ghp_plaintext42", got["GITHUB_TOKEN"])
	}

	// ConnectorSecrets narrows to the declared set and decrypts.
	cs, _, _ := db.ConnectorSecrets("main/trading", "", []string{"GITHUB_TOKEN"})
	if cs["GITHUB_TOKEN"] != "ghp_plaintext42" {
		t.Errorf("ConnectorSecrets = %q, want ghp_plaintext42", cs["GITHUB_TOKEN"])
	}
	// A non-declared key never surfaces even if present in the folder set.
	other, _, _ := db.ConnectorSecrets("main/trading", "", []string{"OTHER"})
	if _, ok := other["GITHUB_TOKEN"]; ok {
		t.Error("ConnectorSecrets leaked an undeclared key")
	}
}

// A user row the store cannot read must fail the turn, not start it on the
// folder or platform credential.
func TestEnvProfileSecrets_ReadFailureIsAnError(t *testing.T) {
	db := memDB(t)
	s := seedSecretsStore(t, db, "byoa-routd-key")
	if err := secrets.PutSecretRow(s, secrets.ScopeUser, "telegram:user/7", "ANTHROPIC_API_KEY", "sk-user7"); err != nil {
		t.Fatal(err)
	}
	db.SetSecretKeys([]byte("another-key"))
	got, err := db.EnvProfileSecrets("telegram:user/7")
	if err == nil {
		t.Fatalf("unreadable user secret resolved %v with no error", got)
	}
}

// TestEnvProfileSecrets_OnlyUserModelCredentials pins what dispatchRun ships as
// RunRequest.Secrets — i.e. what lands in the agent's container env (BUGS X1,
// SECURITY.md model). Only the caller's OWN model credentials qualify. A
// folder capability credential must not appear, nor a user's own capability
// credential, nor a folder row for a model key restored past validateScope by
// ValidateAndImportSecrets (seeded here as the item itself, because no writer
// with a scope check produces that shape).
func TestEnvProfileSecrets_OnlyUserModelCredentials(t *testing.T) {
	db := memDB(t)
	s := seedSecretsStore(t, db, "byoa-routd-key")

	if err := secrets.PutSecretRow(s, secrets.ScopeFolder, "atlas", "GITHUB_TOKEN", "ghp_folder"); err != nil {
		t.Fatal(err)
	}
	if err := secrets.PutSecretRow(s, secrets.ScopeUser, "telegram:user/7", "GITHUB_TOKEN", "ghp_user7"); err != nil {
		t.Fatal(err)
	}
	if err := secrets.PutSecretRow(s, secrets.ScopeUser, "telegram:user/7", "ANTHROPIC_API_KEY", "sk-user7"); err != nil {
		t.Fatal(err)
	}
	if err := db.WriteEntities(context.Background(), nil, objstore.Write{
		Op: objstore.Put, Entity: schema.Secrets,
		Key: objstore.Key{Partition: schema.OwnerRoutd,
			Sort: schema.SecretScopeFolder + schema.KeySep + "atlas" + schema.KeySep + "ANTHROPIC_API_KEY"},
		Attrs: map[string]string{
			"value": "sk-folder", "created_at": "2026-08-09T00:00:00.000000000Z",
		},
	}); err != nil {
		t.Fatal(err)
	}

	got, err := db.EnvProfileSecrets("telegram:user/7")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"ANTHROPIC_API_KEY": "sk-user7"}
	if !maps.Equal(got, want) {
		t.Errorf("EnvProfileSecrets = %v, want exactly %v", got, want)
	}
	if got, _ := db.EnvProfileSecrets("telegram:user/9"); len(got) != 0 {
		t.Errorf("a user with no rows resolved %v, want nothing", got)
	}
	if got, _ := db.EnvProfileSecrets(""); len(got) != 0 {
		t.Errorf("an unattributed turn resolved %v, want nothing", got)
	}

	// The same folder credential the container never sees IS still reachable by a
	// connector that declares it — the broker is the one path (SECURITY.md).
	brokered, _, err := db.ConnectorSecrets("atlas", "telegram:user/9", []string{"GITHUB_TOKEN"})
	if err != nil {
		t.Fatal(err)
	}
	if brokered["GITHUB_TOKEN"] != "ghp_folder" {
		t.Errorf("broker resolved GITHUB_TOKEN = %q, want ghp_folder", brokered["GITHUB_TOKEN"])
	}
}

// TestSecretsReadOwnDB proves routd resolves secrets from its OWN routd.db:
// with nothing seeded the resolved set is empty; a key seeded in routd.db DOES
// resolve (decrypted). routd opens NO sibling messages.db. Mirrors
// TestACLReadsOwnDB.
func TestSecretsReadOwnDB(t *testing.T) {
	db := memDB(t)

	// No secret seeded → nothing resolves (routd reads only routd.db; it opens
	// NO sibling messages.db, so there is no cross-DB secret to leak).
	db.SetSecretKeys([]byte("k")) // routd's read keyring
	if got := db.folderSecrets("main"); len(got) != 0 {
		t.Errorf("no secret seeded must resolve empty (reads routd.db), got %v", got)
	}

	// A key in routd's OWN db DOES resolve, decrypted.
	own := seedSecretsStore(t, db, "k")
	if err := secrets.PutSecretRow(own, secrets.ScopeFolder, "main", "GITHUB_TOKEN", "ghp_own"); err != nil {
		t.Fatalf("seed own secret: %v", err)
	}
	if got := db.folderSecrets("main")["GITHUB_TOKEN"]; got != "ghp_own" {
		t.Errorf("routd.db secret = %q, want ghp_own", got)
	}
}

// TestConnectorCall_ReceivesResolvedSecret: end-to-end through the per-turn MCP
// socket — the connector call receives the resolved secret (env injection) and
// the result is scrubbed (proving the secret map reached CallConnectorTool, not
// nil). The fakemcp echoes env[GITHUB_TOKEN]=<value>; the scrubber replaces the
// raw value with the redaction marker.
func TestConnectorCall_ReceivesResolvedSecret(t *testing.T) {
	dir := t.TempDir()
	writeConnectorsTOML(t, dir, fakeMCP(t))
	specs, err := LoadConnectors(dir)
	if err != nil {
		t.Fatalf("LoadConnectors: %v", err)
	}

	db := memDB(t)
	s := seedSecretsStore(t, db, "test-secrets-key-0123456789")
	if err := secrets.PutSecretRow(s, secrets.ScopeFolder, "main", "GITHUB_TOKEN", "ghp_livetoken"); err != nil {
		t.Fatalf("PutSecretRow: %v", err)
	}
	// Connector tool visibility is db.Authorize-gated on the folder principal, and
	// the role:member floor carries only the messaging verbs — so grant it explicitly.
	grantMCPTools(t, db, "main", "fake_echo_auth")

	srv := NewServer(db, nil, nil, nil, 0, "")
	srv.SetConnectors(specs)

	sock := serveAgentSocket(t, srv, "main", "", false, nil)
	text, errText := callToolText(t, sock, "fake_echo_auth", map[string]any{})
	if errText != "" {
		t.Fatalf("tool error: %s", errText)
	}
	// The connector echoed the injected header; the scrubber redacted the value.
	if strings.Contains(text, "ghp_livetoken") {
		t.Errorf("raw secret leaked unscrubbed: %q", text)
	}
	if !strings.Contains(text, "«redacted»") {
		t.Errorf("secret not injected/scrubbed (got nil secrets?): %q", text)
	}
}

// TestConnectorSecrets_GracefulWhenUnset: no SECRETS_KEY → empty / ciphertext
// passthrough, no panic. Reads come from routd's OWN secrets table (always
// present). Two arms: empty table, and a v2: row read with no keyring.
func TestConnectorSecrets_GracefulWhenUnset(t *testing.T) {
	db := memDB(t)

	// Arm 1: empty secrets table, no keyring → empty.
	if got, _, _ := db.ConnectorSecrets("main", "", []string{"GITHUB_TOKEN"}); len(got) != 0 {
		t.Errorf("empty table: want empty, got %v", got)
	}
	if got := db.folderSecrets("main"); len(got) != 0 {
		t.Errorf("empty table FolderSecrets: want empty, got %v", got)
	}

	// Arm 2: a v2: row in routd.db, NO keyring → reads as ciphertext, not
	// plaintext, and no panic. Seed with a key, then clear routd's keyring.
	seed := seedSecretsStore(t, db, "seed-key")
	if err := secrets.PutSecretRow(seed, secrets.ScopeFolder, "main", "GITHUB_TOKEN", "ghp_secret"); err != nil {
		t.Fatalf("PutSecretRow: %v", err)
	}
	db.SetSecretKeys() // clear the keyring routd uses for reads
	got := db.folderSecrets("main")
	if got["GITHUB_TOKEN"] == "ghp_secret" {
		t.Error("decrypted without a keyring (plaintext leak)")
	}
	if v, ok := got["GITHUB_TOKEN"]; ok && !strings.HasPrefix(v, "v2:") {
		t.Errorf("expected ciphertext passthrough, got %q", v)
	}
}

func serveAgentSocket(t *testing.T, srv *Server, folder, callerSub string, elevated bool, pb func(*server.MCPServer)) string {
	t.Helper()
	sock := groupfolder.IpcSocket(t.TempDir())
	stop, err := ipc.ServeMCP(sock, srv.buildRoutdFns(turnMCP{folder: folder}),
		srv.buildStoreFns(turnMCP{folder: folder}), folder, elevated, 0, callerSub, pb)
	if err != nil {
		t.Fatalf("ServeMCP: %v", err)
	}
	t.Cleanup(stop)
	deadline := time.Now().Add(2 * time.Second)
	for !fileExists(sock) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	return sock
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// TestConnectorSecrets_UserBYOAWins: a user's user-scoped GITHUB_TOKEN must
// reach the connector subprocess (win over the folder default). Before the fix,
// ConnectorSecrets called FolderSecrets (folder scope only) — the user BYOA key
// was silently invisible to the connector.
func TestConnectorSecrets_UserBYOAWins(t *testing.T) {
	db := memDB(t)
	db.SetSecretKeys([]byte("connector-byoa-key"))

	seed := seedSecretsStore(t, db, "connector-byoa-key")
	// folder default
	if err := secrets.PutSecretRow(seed, secrets.ScopeFolder, "main", "GITHUB_TOKEN", "ghp_folder"); err != nil {
		t.Fatal(err)
	}
	// alice's personal override
	if err := secrets.PutSecretRow(seed, secrets.ScopeUser, "github:alice", "GITHUB_TOKEN", "ghp_alice"); err != nil {
		t.Fatal(err)
	}

	// alice's callerSub → her key wins
	got, _, _ := db.ConnectorSecrets("main", "github:alice", []string{"GITHUB_TOKEN"})
	if got["GITHUB_TOKEN"] != "ghp_alice" {
		t.Errorf("alice callerSub: GITHUB_TOKEN = %q, want ghp_alice (BYOA override)", got["GITHUB_TOKEN"])
	}

	// bob has no override → falls back to folder default
	got2, _, _ := db.ConnectorSecrets("main", "github:bob", []string{"GITHUB_TOKEN"})
	if got2["GITHUB_TOKEN"] != "ghp_folder" {
		t.Errorf("bob callerSub: GITHUB_TOKEN = %q, want ghp_folder (folder fallback)", got2["GITHUB_TOKEN"])
	}

	// empty callerSub (service:routd / cron) → folder default
	got3, _, _ := db.ConnectorSecrets("main", "", []string{"GITHUB_TOKEN"})
	if got3["GITHUB_TOKEN"] != "ghp_folder" {
		t.Errorf("empty callerSub: GITHUB_TOKEN = %q, want ghp_folder", got3["GITHUB_TOKEN"])
	}
}

// F68 / SECURITY.md: every secret.read audit row must name the scope the key
// ACTUALLY resolved from ({user, folder, missing}) and the tool that asked. The
// writer hardcoded "folder" for anything it found and never set tool, so the one
// question the table exists to answer — "who used which credential, from where"
// — could not distinguish a user's own BYO key from the folder default.
//
// Drives the real writer: buildStoreFns' ResolveConnectorSecrets closure, which
// is what ipc calls per connector/ext tool invocation.
func TestSecretReadAuditRecordsScopeAndTool(t *testing.T) {
	db := memDB(t)
	s := seedSecretsStore(t, db, "test-secrets-key-0123456789")

	// SHARED lives only at folder scope; MINE exists at BOTH and the user row
	// must win (BYOA) — that is the shadowing case the old code mislabelled.
	if err := secrets.PutSecretRow(s, secrets.ScopeFolder, "main", "SHARED", "folder-shared"); err != nil {
		t.Fatal(err)
	}
	if err := secrets.PutSecretRow(s, secrets.ScopeFolder, "main", "MINE", "folder-mine"); err != nil {
		t.Fatal(err)
	}
	if err := secrets.PutSecretRow(s, secrets.ScopeUser, "google:alice", "MINE", "alice-mine"); err != nil {
		t.Fatal(err)
	}

	srv := NewServer(db, nil, nil, nil, 0, "")
	fns := srv.buildStoreFns(turnMCP{folder: "main", trigger: "google:alice", turnID: "turn-77"})

	got, err := fns.ResolveConnectorSecrets("main", "gh_create_pull_request",
		[]string{"SHARED", "MINE", "ABSENT"})
	if err != nil {
		t.Fatalf("ResolveConnectorSecrets: %v", err)
	}
	if got["MINE"] != "alice-mine" {
		t.Fatalf("MINE = %q, want the user row to shadow the folder default", got["MINE"])
	}

	// The use is one audit row per key. The secret_use_log entity is not
	// written: it had no reader.
	rows, err := audit.Query(t.Context(), db.Obj(), audit.Filter{Category: audit.CategorySecret, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	type row struct{ scope, params, caller string }
	seen := map[string]row{}
	for _, r := range rows {
		seen[r.Resource[strings.LastIndex(r.Resource, "/")+1:]] = row{scope: r.Scope, params: r.ParamsSummary, caller: r.ActorSub}
	}
	if len(seen) != 3 {
		t.Fatalf("secret.read rows = %d (%v), want one per required key", len(seen), seen)
	}
	want := map[string]string{"SHARED": "folder", "MINE": "user", "ABSENT": "missing"}
	for k, wantScope := range want {
		r, ok := seen[k]
		if !ok {
			t.Fatalf("no secret.read row for %s", k)
		}
		if r.scope != wantScope {
			t.Errorf("%s scope = %q, want %q", k, r.scope, wantScope)
		}
		if !strings.Contains(r.params, "gh_create_pull_request") || !strings.Contains(r.params, "turn-77") {
			t.Errorf("%s params = %q, want the calling tool and turn", k, r.params)
		}
		if r.caller != "google:alice" {
			t.Errorf("%s caller = %q, want google:alice", k, r.caller)
		}
	}
	uses, err := db.Obj().Query(t.Context(), objstore.Query{
		Entity: "secret_use_log", Partition: "secret_use",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(uses) != 0 {
		t.Fatalf("secret_use_log rows = %d, want 0: the entity is not written", len(uses))
	}
}

// A block under any other table name is refused with the key named, never
// parsed to zero connectors: the shipped templates carried `[[mcp_connector]]`
// after the loader bound `connector`, and nothing said so.
func TestLoadConnectors_RejectsUnknownTable(t *testing.T) {
	dir := t.TempDir()
	body := "[[mcp_connector]]\nname = \"github\"\nurl = \"https://example.com/mcp\"\n"
	if err := os.WriteFile(filepath.Join(dir, "connectors.toml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := LoadConnectors(dir)
	if err == nil {
		t.Fatal("a [[mcp_connector]] block must fail the load, not configure nothing")
	}
	if !strings.Contains(err.Error(), "mcp_connector") {
		t.Errorf("error should name the unknown key, got %v", err)
	}
}

// The discriminator has two values; a third is a block neither loader owns.
func TestLoadConnectors_RejectsUnknownTransport(t *testing.T) {
	dir := t.TempDir()
	body := "[[connector]]\nname = \"x\"\ntransport = \"stdio\"\nurl = \"https://example.com/mcp\"\n"
	if err := os.WriteFile(filepath.Join(dir, "connectors.toml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConnectors(dir); err == nil || !strings.Contains(err.Error(), "stdio") {
		t.Fatalf("transport stdio must be refused by name, got %v", err)
	}
}

// The operator templates under template/connectors/ are the live block
// shape: each loads as exactly one mcp connector, and the rest loader passes
// over the same file without error.
func TestTemplateConnectorsLoad(t *testing.T) {
	for _, name := range []string{"github", "buildkite"} {
		src := filepath.Join("..", "template", "connectors", name+".toml")
		body, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "connectors.toml"), body, 0o644); err != nil {
			t.Fatal(err)
		}
		specs, err := LoadConnectors(dir)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(specs) != 1 || specs[0].Name != name || specs[0].Transport != transportMCP {
			t.Fatalf("%s: want one mcp connector named %s, got %+v", name, name, specs)
		}
		if _, err := LoadExtProviders(context.Background(), dir); err != nil {
			t.Fatalf("%s: rest loader must skip an mcp block, got %v", name, err)
		}
	}
}

// TestOneFileFeedsBothLoaders pins BUGS `L401`. `connectors.toml` is one format with
// two readers: `LoadExtProviders` takes the `rest` blocks and `LoadConnectors` the
// `mcp` ones. `LoadConnectors` used to decode straight into its OWN output type,
// `ipc.ConnectorSpec`, which has no `Tools` field — and `decodeConnectors` refuses any
// key the struct does not declare.
//
// A `rest` block MUST declare `[[connector.tool]]`, so every valid operator rest block
// loaded fine in one reader and killed routd's boot in the other, on the same bytes.
// Only the embedded providers worked, because nothing hands those to this loader.
func TestOneFileFeedsBothLoaders(t *testing.T) {
	dir := t.TempDir()
	const body = `[[connector]]
name = "cf"
transport = "rest"
url = "https://api.cloudflare.com/client/v4"
secrets = ["CF_TOKEN"]

[connector.headers]
Authorization = "Bearer {secret:CF_TOKEN}"

[connector.query]
account = "{secret:CF_ACCOUNT}"

[[connector.tool]]
name = "zones"
method = "GET"
path = "/zones"
description = "list zones"
scope = "read"

[[connector]]
name = "notion"
transport = "mcp"
url = "https://mcp.notion.com/mcp"
secrets = ["NOTION_TOKEN"]

[connector.headers]
Authorization = "Bearer {secret:NOTION_TOKEN}"
`
	path := filepath.Join(dir, "connectors.toml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONNECTORS_TOML", path)

	// The rest reader takes the rest block and leaves the mcp one.
	tools, err := LoadExtProviders(context.Background(), dir)
	if err != nil {
		t.Fatalf("LoadExtProviders refused a valid file: %v", err)
	}
	var found bool
	for _, tl := range tools {
		if tl.LocalName == "cf_zones" {
			found = true
		}
		if strings.HasPrefix(tl.LocalName, "notion") {
			t.Errorf("the mcp connector reached the rest catalogue as %q", tl.LocalName)
		}
	}
	if !found {
		t.Error("the rest connector's tool is missing from the catalogue")
	}

	// And the mcp reader takes the mcp block off the SAME file without refusing it.
	specs, err := LoadConnectors(dir)
	if err != nil {
		t.Fatalf("LoadConnectors refused the file the other reader accepted: %v", err)
	}
	if len(specs) != 1 || specs[0].Name != "notion" {
		t.Fatalf("specs = %+v, want just the mcp connector", specs)
	}
	// The rest half's sinks are dropped in the projection, not carried: an mcp
	// connector reads Headers only.
	if specs[0].Headers["Authorization"] != "Bearer {secret:NOTION_TOKEN}" {
		t.Errorf("headers did not survive: %+v", specs[0].Headers)
	}

	// An unknown key is still refused — the loosening is the block SHAPE, never the
	// strictness that makes a typo loud.
	bad := filepath.Join(dir, "bad.toml")
	if err := os.WriteFile(bad, []byte("[[connector]]\nname = \"x\"\nurl = \"https://x\"\nnope = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONNECTORS_TOML", bad)
	if _, err := LoadConnectors(dir); err == nil {
		t.Error("an unknown key must still fail the boot")
	}
}

// template/connectors/google.toml declares its tools over googd's passthrough
// (googd/README.md). The prefix table lives in googd/passthrough.go as the cases of
// the switch on the API segment; reading it from source means a renamed prefix
// breaks this test rather than the first agent call.
func TestTemplateGoogleConnectorMatchesPassthrough(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "template", "connectors", "google.toml"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "connectors.toml"), src, 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadExtProviders(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	var tools []ipc.ExtTool
	for _, tl := range loaded {
		if strings.HasPrefix(tl.LocalName, "google_") {
			tools = append(tools, tl)
		}
	}

	f, err := parser.ParseFile(token.NewFileSet(), filepath.Join("..", "googd", "passthrough.go"), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	prefixes := map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		if sw, ok := n.(*ast.SwitchStmt); ok {
			if id, ok := sw.Tag.(*ast.Ident); ok && id.Name == "api" {
				for _, c := range sw.Body.List {
					for _, e := range c.(*ast.CaseClause).List {
						prefixes[strings.Trim(e.(*ast.BasicLit).Value, `"`)] = true
					}
				}
			}
		}
		return true
	})
	if !prefixes["sheets"] || !prefixes["drive"] {
		t.Fatalf("passthrough prefix table: %v, want drive and sheets", prefixes)
	}

	want := map[string]struct{ method, path string }{
		"google_read_sheet_range": {"GET", "/sheets/v4/spreadsheets/{spreadsheet_id}/values/{range}"},
	}
	if len(tools) != len(want) {
		t.Fatalf("google.toml declares %d tools, want %d: %+v", len(tools), len(want), tools)
	}
	for _, tl := range tools {
		w, ok := want[tl.LocalName]
		if !ok {
			t.Errorf("unexpected tool %s", tl.LocalName)
			continue
		}
		if tl.Method != w.method || tl.Path != w.path {
			t.Errorf("%s: %s %s, want %s %s", tl.LocalName, tl.Method, tl.Path, w.method, w.path)
		}
		if !strings.HasSuffix(tl.BaseURL, "/google") {
			t.Errorf("%s: base %q does not end at googd's /google", tl.LocalName, tl.BaseURL)
		}
		if api := strings.SplitN(tl.Path, "/", 3)[1]; !prefixes[api] {
			t.Errorf("%s: path %s starts with %q, which googd's passthrough does not serve", tl.LocalName, tl.Path, api)
		}
		if got := tl.Headers["Authorization"]; got != "Bearer {secret:GOOGD_CONNECTOR_TOKEN}" {
			t.Errorf("%s: Authorization %q", tl.LocalName, got)
		}
		if !strings.Contains(string(tl.InputSchema), `"required":["range","spreadsheet_id"]`) &&
			!strings.Contains(string(tl.InputSchema), `"required":["spreadsheet_id","range"]`) {
			t.Errorf("%s: schema %s does not require both path parameters", tl.LocalName, tl.InputSchema)
		}
	}
}
