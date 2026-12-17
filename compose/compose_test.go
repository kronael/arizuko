package compose

import (
	"encoding/base64"
	"encoding/pem"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/kronael/arizuko/objstore/dynstore"
	"github.com/kronael/arizuko/store/ingress"
	"github.com/kronael/arizuko/store/schema"
)

// seed writes a data dir with the given .env body and an empty services/.
func seed(t *testing.T, env string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "services"), 0o755); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	defaults := "AWS_REGION=us-east-1\nDYNAMODB_URL=https://store.example.com\nSTORE_CA=" + base64.StdEncoding.EncodeToString(ca) + "\n"
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(defaults+env), 0o600); err != nil {
		t.Fatal(err)
	}
	for daemon, owners := range schema.StoreReach {
		if len(owners) == 0 {
			continue
		}
		if daemon == "cmd/arizuko" {
			daemon = "operator"
		}
		write(t, dir, "env/"+daemon+".env", dynstore.EnvKeyID+"=key\n"+dynstore.EnvSecret+"=secret\n")
	}
	return dir
}

func write(t *testing.T, dir, rel, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, rel)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, rel), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if fragment, ok := strings.CutPrefix(rel, "services/"); ok && strings.HasSuffix(fragment, ".yml") {
		name := strings.TrimSuffix(fragment, ".yml")
		path := filepath.Join(dir, "packages", name, "arizuko.yml")
		if _, err := os.Stat(path); os.IsNotExist(err) {
			write(t, dir, "packages/"+name+"/arizuko.yml", "name: "+name+"\n")
		}
	}
}

func read(t *testing.T, dir, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, rel))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(b)
}

func gen(t *testing.T, dir string) string {
	t.Helper()
	out, _, err := Generate(dir, "test")
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// genRoutes is gen for the other half of Generate's output: the proxyd route
// table the run decided on, which the CLI writes into proxyd_routes.
func genRoutes(t *testing.T, dir string) []ProxydRoute {
	t.Helper()
	_, routes, err := Generate(dir, "test")
	if err != nil {
		t.Fatal(err)
	}
	return routes
}

func hasRoute(routes []ProxydRoute, path string) bool {
	return slices.ContainsFunc(routes, func(r ProxydRoute) bool { return r.Path == path })
}

func TestGenerateRequiresStoreRegion(t *testing.T) {
	dir := seed(t, "DYNAMODB_URL=https://store.example.com\nAWS_REGION=\n")
	_, _, err := Generate(dir, "test")
	if err == nil || !strings.Contains(err.Error(), "AWS_REGION") {
		t.Fatalf("missing region: got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "app-src")); !os.IsNotExist(err) {
		t.Fatalf("generation wrote runtime files: %v", err)
	}
}

// The split plane (authd/routd/runed) is the only topology: emitted in every
// generate, carrying no profile, and gated appears nowhere.
func TestGenerateBaseDaemons(t *testing.T) {
	dir := seed(t, "ASSISTANT_NAME=test\nAPI_PORT=8080\n")
	out := gen(t, dir)

	if strings.Contains(out, "  gated:\n") || strings.Contains(out, "gated:8080") {
		t.Error("gated must not appear (removed)")
	}
	for _, svc := range []string{"authd", "routd", "runed"} {
		blk := serviceBlock(out, svc)
		if blk == "" {
			t.Fatalf("missing service %q", svc)
		}
		if strings.Contains(blk, "profiles:") {
			t.Errorf("%s must not be profile-gated (core plane)", svc)
		}
		if !strings.Contains(blk, "entrypoint: ['"+svc+"']") {
			t.Errorf("%s missing entrypoint ['%s']", svc, svc)
		}
		if !strings.Contains(blk, "/health") {
			t.Errorf("%s missing /health healthcheck", svc)
		}
		// runed is the exception and it is root: virtiofsd carries guest
		// credentials to host files and the staging tree's binds are made in its
		// own mount namespace (spec 8/41 §"The runed deploy topology").
		if svc == "runed" {
			continue
		}
		if !strings.Contains(blk, "user: '1000:1000'") {
			t.Errorf("%s missing user 1000 — would create root-owned files in the data dir", svc)
		}
	}
	// NO daemon mounts the docker socket: the turn is a KVM guest, so runed holds
	// device nodes instead (spec 8/41 step 4 deleted the container substrate).
	for _, svc := range []string{"runed", "routd", "authd"} {
		if strings.Contains(serviceBlock(out, svc), "docker.sock") {
			t.Errorf("%s must NOT mount docker.sock", svc)
		}
	}
	// routd publishes API_PORT:8080 on loopback so the host CLI reaches
	// /v1/channels and nothing off the host does.
	if !strings.Contains(serviceBlock(out, "routd"), "'127.0.0.1:8080:8080'") {
		t.Errorf("routd must publish API_PORT:8080 on loopback; got:\n%s", serviceBlock(out, "routd"))
	}
	// authd resolves login/refresh scopes against routd's ACL owner.
	if !strings.Contains(serviceBlock(out, "authd"), "GRANTS_URL: 'http://routd:8080'") {
		t.Error("authd missing GRANTS_URL=http://routd:8080")
	}
}

// Every optional daemon is ALWAYS emitted and carries a compose profile —
// COMPOSE_PROFILES is the only gate. No Go conditional decides emission.
func TestOptionalDaemonsCarryProfiles(t *testing.T) {
	dir := seed(t, "API_PORT=8080\n")
	out := gen(t, dir)

	want := map[string]string{
		"webd": "web", "proxyd": "web", "dashd": "web",
		"onbod": "onbod", "davd": "davd",
	}
	for svc, profile := range want {
		blk := serviceBlock(out, svc)
		if blk == "" {
			t.Errorf("service %q must be emitted even when its profile is inactive", svc)
			continue
		}
		if !strings.Contains(blk, "profiles: ['"+profile+"']") {
			t.Errorf("%s must carry profiles: ['%s']; got:\n%s", svc, profile, blk)
		}
	}
	// proxyd's depends_on may only point at services sharing its profile —
	// docker rejects a depends_on into an inactive profile.
	if !strings.Contains(serviceBlock(out, "proxyd"), "depends_on: [routd, dashd, webd]") {
		t.Errorf("proxyd depends_on must be [routd, dashd, webd]; got:\n%s", serviceBlock(out, "proxyd"))
	}
}

// COMPOSE_PROFILES is derived from the feature flags and written into the data
// dir's .env, along with the identity vars the fragments interpolate.
func TestManagedEnvBlock(t *testing.T) {
	cases := []struct {
		name     string
		env      string
		profiles string
	}{
		{"bare", "API_PORT=8080\n", ""},
		{"web", "WEB_PORT=8095\n", "davd,web"},
		{"web no dav", "WEB_PORT=8095\nWEBDAV_ENABLED=false\n", "web"},
		{"onboarding", "WEB_PORT=8095\nONBOARDING_ENABLED=true\n", "davd,onbod,web"},
		{"egress", "EGRESS_IMAGE=arizuko-egress:latest\n", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := seed(t, tc.env)
			gen(t, dir)
			got := read(t, dir, ".env")
			if !strings.Contains(got, "COMPOSE_PROFILES="+tc.profiles+"\n") {
				t.Errorf("want COMPOSE_PROFILES=%s; .env:\n%s", tc.profiles, got)
			}
			for _, want := range []string{"APP=", "FLAVOR=", "DATA_DIR=" + dir} {
				if !strings.Contains(got, want) {
					t.Errorf("managed block missing %q; .env:\n%s", want, got)
				}
			}
		})
	}
}

// Regenerate rewrites the managed block in place: operator lines survive and
// the block is not duplicated.
func TestManagedEnvBlockIdempotent(t *testing.T) {
	dir := seed(t, "ASSISTANT_NAME=test\nTELEGRAM_BOT_TOKEN=tok\n")
	gen(t, dir)
	gen(t, dir)
	got := read(t, dir, ".env")
	if n := strings.Count(got, managedBegin); n != 1 {
		t.Errorf("managed block written %d times, want 1; .env:\n%s", n, got)
	}
	if !strings.Contains(got, "TELEGRAM_BOT_TOKEN=tok") || !strings.Contains(got, "ASSISTANT_NAME=test") {
		t.Errorf("operator .env lines must survive regenerate; got:\n%s", got)
	}
	if st, err := os.Stat(filepath.Join(dir, ".env")); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf(".env must stay 0600 (holds AUTH_SECRET); got %v %v", st.Mode().Perm(), err)
	}
}

// Each services/<name>.yml is included verbatim by docker compose — sorted, one
// include per fragment, and no `include:` key at all when there are none.
func TestIncludeFragments(t *testing.T) {
	dir := seed(t, "API_PORT=8080\n")
	if out := gen(t, dir); strings.Contains(out, "include:") {
		t.Errorf("no fragments → no include key; got:\n%s", out)
	}
	write(t, dir, "services/teled.yml", "services:\n  teled:\n    image: arizuko:latest\n")
	write(t, dir, "services/discd.yml", "services:\n  discd:\n    image: arizuko:latest\n")
	write(t, dir, "services/notes.txt", "ignored")
	out := gen(t, dir)
	if !strings.Contains(out, "include:\n  - path: ./services/discd.yml\n    required: false\n  - path: ./services/teled.yml\n    required: false\n") {
		t.Errorf("fragments must be included in sorted order; got:\n%s", out)
	}
	if strings.Contains(out, "notes") {
		t.Error("non-.yml files must be ignored")
	}
	// The fragment defines the service; compose must not also emit it inline.
	if strings.Contains(out, "  teled:\n") {
		t.Error("adapter service must come from the fragment, not an inline stanza")
	}
}

func TestFragmentFilenameValidated(t *testing.T) {
	dir := seed(t, "")
	write(t, dir, "services/bad name.yml", "services: {}\n")
	if _, _, err := Generate(dir, "test"); err == nil {
		t.Error("expected error for invalid fragment filename")
	}
}

func TestGenerateNoServicesDir(t *testing.T) {
	if _, _, err := Generate(t.TempDir(), "test"); err == nil {
		t.Error("expected error for missing services dir")
	}
}

// Generate returns the route table: core routes plus each fragment's sibling
// routes file, gated_by filtered. The CLI writes it into proxyd_routes — it is
// NOT config on the compose file. A `PROXYD_ROUTES_JSON` env var was read once,
// on the first boot of an empty table, and ignored for the life of the instance
// after that (BUGS L45), so proxyd's block must carry no route config at all.
func TestProxydRoutesAssembled(t *testing.T) {
	dir := seed(t, "WEB_PORT=8095\nAPI_PORT=8080\nSLACK_BOT_TOKEN=tok\n")
	write(t, dir, "services/slakd.yml", "services:\n  slakd:\n    image: arizuko:latest\n")
	write(t, dir, "packages/slakd/arizuko.yml",
		"proxyd_routes:\n  - path: /slack/\n    backend: http://slakd:8080\n    auth: public\n    gated_by: SLACK_BOT_TOKEN\n")
	out, routes, err := Generate(dir, "test")
	if err != nil {
		t.Fatal(err)
	}
	if proxyd := serviceBlock(out, "proxyd"); strings.Contains(proxyd, "PROXYD_ROUTES_JSON") {
		t.Errorf("proxyd still carries PROXYD_ROUTES_JSON; got:\n%s", proxyd)
	}
	want := map[string]ProxydRoute{
		// A package's route carries the third owner value; a core route's stays
		// unset so SyncProxydRoutes defaults it to arizuko (BUGS L46).
		"/slack/": {Path: "/slack/", Backend: "http://slakd:8080", Auth: "public",
			GatedBy: "SLACK_BOT_TOKEN", Owner: ingress.RouteOwnerPackage("slakd")},
		// `optional`, not `public`: proxyd identifies a caller who offers a
		// bearer so webd can attribute the message, and forwards everyone else
		// anonymously with the transit proof (proxyd/README.md).
		"/chat/": {Path: "/chat/", Backend: "http://webd:8080", Auth: "optional"},
		"/dash/": {Path: "/dash/", Backend: "http://dashd:8080", Auth: "user"},
		// Pairing (SECURITY.md): auth `user` so an anonymous visitor is bounced
		// through OAuth before the confirm page renders.
		"/pair/": {Path: "/pair/", Backend: "http://webd:8080", Auth: "user"},
	}
	got := map[string]ProxydRoute{}
	for _, r := range routes {
		got[r.Path] = r
	}
	for path, w := range want {
		if !reflect.DeepEqual(got[path], w) {
			t.Errorf("route %s = %+v, want %+v", path, got[path], w)
		}
	}
	if !hasRoute(routes, "/dav/") {
		t.Error("/dav/ missing (WEBDAV_ENABLED defaults on)")
	}
	// ONBOARDING_ENABLED unset → onbod routes dropped.
	if hasRoute(routes, "/invite/") {
		t.Error("/invite/ route must be dropped when ONBOARDING_ENABLED is unset")
	}
}

// The /me user portal (webd/me.go, 13 handlers) shipped unreachable: proxyd/README.md
// lists /me among the globally-served reserved prefixes, but coreProxydRoutes
// never declared it, so proxyd's MatchRoute missed and the final catch-all
// turned every /me/* request into a /pub/me/* redirect. Assert the exact
// routes — path, backend and auth in one shape — and that no gate can drop
// them: a portal that only appears when some env var is set is the same dead
// surface again.
func TestProxydRoutesUserPortal(t *testing.T) {
	// Onboarding/WebDAV off, no service fragments: the barest instance still
	// serves /me.
	routes := genRoutes(t, seed(t, "WEB_PORT=8095\nWEBDAV_ENABLED=false\n"))
	for _, want := range []ProxydRoute{
		{Path: "/me", Backend: "http://webd:8080", Auth: "user"},
		{Path: "/me/", Backend: "http://webd:8080", Auth: "user"},
	} {
		if !slices.ContainsFunc(routes, func(r ProxydRoute) bool { return reflect.DeepEqual(r, want) }) {
			t.Errorf("routes missing %+v; got:\n%+v", want, routes)
		}
	}
}

func TestProxydRoutesGating(t *testing.T) {
	routesYAML := "proxyd_routes:\n  - path: /slack/\n    backend: http://slakd:8080\n    auth: public\n    gated_by: SLACK_BOT_TOKEN\n"
	for _, tc := range []struct {
		name, env string
		want      bool
	}{
		{"gate unset", "WEB_PORT=8095\n", false},
		{"gate set", "WEB_PORT=8095\nSLACK_BOT_TOKEN=tok\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := seed(t, tc.env)
			write(t, dir, "services/slakd.yml", "services:\n  slakd:\n    image: arizuko:latest\n")
			write(t, dir, "packages/slakd/arizuko.yml", routesYAML)
			if got := hasRoute(genRoutes(t, dir), "/slack/"); got != tc.want {
				t.Errorf("route present=%v, want %v", got, tc.want)
			}
		})
	}
}

func TestProxydRoutesOnboardingAndWebDAVGates(t *testing.T) {
	on := genRoutes(t, seed(t, "WEB_PORT=8095\nONBOARDING_ENABLED=true\n"))
	if !hasRoute(on, "/invite/") {
		t.Error("/invite/ route missing when ONBOARDING_ENABLED=true")
	}
	off := genRoutes(t, seed(t, "WEB_PORT=8095\nWEBDAV_ENABLED=false\n"))
	if hasRoute(off, "/dav/") {
		t.Error("/dav/ route must be dropped when WEBDAV_ENABLED=false")
	}
}

func TestProxydPortAliases(t *testing.T) {
	out := gen(t, seed(t, "WEB_PORT=49165\nWEB_PORT_ALIASES=49177\n"))
	proxyd := serviceBlock(out, "proxyd")
	if !strings.Contains(proxyd, "'49165:8080'") || !strings.Contains(proxyd, "'49177:8080'") {
		t.Errorf("proxyd must publish WEB_PORT + aliases; got:\n%s", proxyd)
	}
}

// proxyd is the one entry point from off the host. Every other published port
// is for the host itself — the CLI, the operator's browser through proxyd — so
// it binds loopback: sloth's routd sat on 0.0.0.0:8080 for months (BUGS L392).
func TestInternalPortsBindLoopback(t *testing.T) {
	out := gen(t, seed(t, "WEB_PORT=49165\nAPI_PORT=49201\nDASH_PORT=49204\nDAV_PORT=49208\n"))
	for svc, want := range map[string]string{
		"routd": "'127.0.0.1:49201:8080'",
		"dashd": "'127.0.0.1:49204:8080'",
		"davd":  "'127.0.0.1:49208:8080'",
	} {
		block := serviceBlock(out, svc)
		if !strings.Contains(block, want) {
			t.Errorf("%s must publish %s; got:\n%s", svc, want, block)
		}
		if strings.Contains(block, "- '49") {
			t.Errorf("%s publishes on every interface:\n%s", svc, block)
		}
	}
	if proxyd := serviceBlock(out, "proxyd"); strings.Contains(proxyd, "127.0.0.1:49165") {
		t.Errorf("proxyd is the public entry point and must not bind loopback:\n%s", proxyd)
	}
}

// In the split, routd OWNS secrets and dashd writes user secrets into routd.db
// directly, so both env files carry SECRETS_KEY. routd REFUSES to start without
// it and every store write path refuses to seal without it, so a daemon that
// misses it here cannot write a secret at all (BUGS S2).
//
// runed must NOT carry it (BUGS X3): it receives already-decrypted model
// credentials in RunRequest.Secrets and opens no secrets table, so the key had
// no reader there — just the fleet's decryption key sitting on the one daemon
// holding docker.sock.
func TestSplitScopesSecretsKey(t *testing.T) {
	dir := seed(t, "AUTH_SECRET=s\nSECRETS_KEY=deadbeef\n")
	gen(t, dir)
	for _, d := range []string{"routd", "dashd"} {
		if !strings.Contains(read(t, dir, "env/"+d+".env"), "SECRETS_KEY=deadbeef") {
			t.Errorf("env/%s.env must carry SECRETS_KEY", d)
		}
	}
	if strings.Contains(read(t, dir, "env/runed.env"), "SECRETS_KEY=") {
		t.Error("env/runed.env must not carry SECRETS_KEY: runed reads it nowhere")
	}
}

func TestGitHubAppBrokerEnv(t *testing.T) {
	dir := seed(t, "GITHUB_APP_ID=123\nGITHUB_APP_PRIVATE_KEY=encoded-key\n")
	gen(t, dir)
	for _, daemon := range []string{"routd", "gitd"} {
		env := read(t, dir, "env/"+daemon+".env")
		for _, key := range []string{"GITHUB_APP_ID=123", "GITHUB_APP_PRIVATE_KEY=encoded-key"} {
			if !strings.Contains(env, key) {
				t.Errorf("%s missing %s", daemon, key)
			}
		}
	}
	if strings.Contains(read(t, dir, "env/runed.env"), "GITHUB_APP_PRIVATE_KEY=") {
		t.Fatal("execution daemon received the App private key")
	}
}

// A daemon's env file carries a credential only if the daemon's code reads it.
// authd owns OAuth (a56202d4), so onbod's provider block was pure exposure
// surface; webd reads neither AUTH_SECRET nor AUTH_BASE_URL, proxyd reads only
// AUTH_SECRET (its auth-enabled flag). dashd DOES read AUTH_SECRET, via
// os.Getenv, and is asserted here so a reader search does not drop it (BUGS L7).
func TestAuthKeysScopedToReaders(t *testing.T) {
	dir := seed(t, "AUTH_SECRET=s\nAUTH_BASE_URL=https://x\nGOOGLE_CLIENT_ID=g\n"+
		"GOOGLE_CLIENT_SECRET=gs\nGOOGLE_ALLOWED_EMAILS=*@x\nGITHUB_CLIENT_ID=h\n"+
		"GITHUB_CLIENT_SECRET=hs\nGITHUB_ALLOWED_ORG=o\nDISCORD_CLIENT_ID=d\n"+
		"DISCORD_CLIENT_SECRET=ds\nONBOARDING_ENABLED=true\n")
	gen(t, dir)

	unread := map[string][]string{
		"onbod": {"AUTH_SECRET", "GITHUB_CLIENT_ID", "GITHUB_CLIENT_SECRET",
			"GITHUB_ALLOWED_ORG", "DISCORD_CLIENT_ID", "DISCORD_CLIENT_SECRET",
			"GOOGLE_CLIENT_ID", "GOOGLE_CLIENT_SECRET", "GOOGLE_ALLOWED_EMAILS"},
		"webd":   {"AUTH_SECRET", "AUTH_BASE_URL"},
		"proxyd": {"AUTH_BASE_URL"},
	}
	for daemon, keys := range unread {
		got := read(t, dir, "env/"+daemon+".env")
		for _, key := range keys {
			if strings.Contains(got, key+"=") {
				t.Errorf("env/%s.env must not carry %s: %s reads it nowhere", daemon, key, daemon)
			}
		}
	}

	readers := map[string][]string{
		"authd":  {"AUTH_SECRET", "AUTH_BASE_URL", "GOOGLE_CLIENT_ID"},
		"dashd":  {"AUTH_SECRET"},
		"proxyd": {"AUTH_SECRET"},
		"onbod":  {"AUTH_BASE_URL"},
	}
	for daemon, keys := range readers {
		got := read(t, dir, "env/"+daemon+".env")
		for _, key := range keys {
			if !strings.Contains(got, key+"=") {
				t.Errorf("env/%s.env must carry %s: %s reads it", daemon, key, daemon)
			}
		}
	}
}

// The harness occupant is chosen by env, and runed is the only reader: it
// resolves ARIZUKO_BACKEND into cfg.AgentBackend and re-emits it as container
// env. Left out of runed's allowlist, the documented certification procedure
// (set it in the instance .env, restart, run anteval) is a silent no-op —
// measured on krons 2026-08-27, where the value never reached env/runed.env.
func TestRunedReceivesTheBackendSelector(t *testing.T) {
	dir := seed(t, "ARIZUKO_BACKEND=codex\n")
	gen(t, dir)
	if runed := read(t, dir, "env/runed.env"); !strings.Contains(runed, "ARIZUKO_BACKEND=codex") {
		t.Error("env/runed.env must carry ARIZUKO_BACKEND: runed is the only daemon that reads it")
	}
}

func TestModelCredentialsScopedToRuned(t *testing.T) {
	const credentials = "ANTHROPIC_API_KEY=anthropic\n" +
		"CLAUDE_CODE_OAUTH_TOKEN=claude\n" +
		"OPENAI_API_KEY=openai\n" +
		"CODEX_API_KEY=codex\n"
	dir := seed(t, credentials)
	gen(t, dir)

	runed := read(t, dir, "env/runed.env")
	for credential := range strings.FieldsSeq(credentials) {
		if !strings.Contains(runed, credential) {
			key, _, _ := strings.Cut(credential, "=")
			t.Errorf("env/runed.env must carry %s", key)
		}
	}
	for daemon := range daemonKeys {
		if daemon == "runed" {
			continue
		}
		got := read(t, dir, "env/"+daemon+".env")
		for credential := range strings.FieldsSeq(credentials) {
			key, _, _ := strings.Cut(credential, "=")
			if strings.Contains(got, key+"=") {
				t.Errorf("env/%s.env must not carry %s", daemon, key)
			}
		}
	}
}

// Surrogate OAuth creds (EXTENDING.md) reach BOTH consumers: dashd runs the
// Connect-GitHub dance, routd's broker refreshes near-expiry tokens.
func TestSurrogateKeysScopedToDashdAndRoutd(t *testing.T) {
	dir := seed(t, "SURROGATE_GITHUB_CLIENT_ID=cid\nSURROGATE_GITHUB_CLIENT_SECRET=csec\n")
	gen(t, dir)
	for _, d := range []string{"dashd", "routd"} {
		env := read(t, dir, "env/"+d+".env")
		for _, kv := range []string{"SURROGATE_GITHUB_CLIENT_ID=cid", "SURROGATE_GITHUB_CLIENT_SECRET=csec"} {
			if !strings.Contains(env, kv) {
				t.Errorf("env/%s.env must carry %s", d, kv)
			}
		}
	}
}

// A present channel adapter is wired as a service principal (authd/README.md); a
// non-adapter package is not.
func TestServiceKeyWiring(t *testing.T) {
	dir := seed(t, "AUTH_SECRET=s\nONBOARDING_ENABLED=true\n")
	write(t, dir, "services/slakd.yml", "services:\n  slakd:\n    image: arizuko:latest\n")
	write(t, dir, "services/kokoro.yml", "services:\n  kokoro:\n    image: kokoro:latest\n")
	gen(t, dir)

	slakd := read(t, dir, "env/slakd.env")
	for _, want := range []string{"AUTHD_SERVICE_KEY=", "AUTHD_SERVICE_NAME=slakd", "AUTHD_URL="} {
		if !strings.Contains(slakd, want) {
			t.Errorf("env/slakd.env must carry %s; got:\n%s", want, slakd)
		}
	}
	authd := read(t, dir, "env/authd.env")
	for _, want := range []string{"service:slakd=", "service:onbod=", "service:routd="} {
		if !strings.Contains(authd, want) {
			t.Errorf("AUTHD_SERVICE_KEYS must register %q; got:\n%s", want, authd)
		}
	}
	runed := read(t, dir, "env/runed.env")
	if strings.Contains(runed, "AUTHD_SERVICE_KEY=") || strings.Contains(runed, "AUTHD_SERVICE_NAME=") || strings.Contains(authd, "service:runed=") || !strings.Contains(runed, "AUTHD_URL=") {
		t.Error("runed must verify tokens without a service identity")
	}
	// kokoro never posts inbound — no message principal.
	if strings.Contains(authd, "service:kokoro=") {
		t.Errorf("kokoro must not be wired as a message principal; got:\n%s", authd)
	}
	// authd holds the list, never a bare key of its own peers.
	if strings.Contains(authd, "\nAUTHD_SERVICE_KEY=") {
		t.Errorf("authd env must not carry a bare AUTHD_SERVICE_KEY; got:\n%s", authd)
	}
}

// AUTHD_URL reaches every consumer; each daemon's key is distinct and survives
// a redeploy (otherwise in-flight tokens are invalidated on every restart).
func TestServiceKeysDistinctAndStable(t *testing.T) {
	dir := seed(t, "AUTH_SECRET=s\nWEB_PORT=8095\nONBOARDING_ENABLED=true\n")
	gen(t, dir)
	seen := map[string]string{}
	for _, d := range []string{"routd", "proxyd", "webd", "onbod"} {
		env := read(t, dir, "env/"+d+".env")
		if !strings.Contains(env, "AUTHD_URL=http://authd:8080") {
			t.Errorf("%s env missing AUTHD_URL", d)
		}
		key := readEnvFileKey(filepath.Join(dir, "env", d+".env"), "AUTHD_SERVICE_KEY")
		if key == "" {
			t.Fatalf("%s has no AUTHD_SERVICE_KEY", d)
		}
		if other, dup := seen[key]; dup {
			t.Errorf("%s reuses %s's service key", d, other)
		}
		seen[key] = d
	}
	before := readEnvFileKey(filepath.Join(dir, "env", "routd.env"), "AUTHD_SERVICE_KEY")
	gen(t, dir)
	if after := readEnvFileKey(filepath.Join(dir, "env", "routd.env"), "AUTHD_SERVICE_KEY"); after != before {
		t.Errorf("service key must persist across regenerate: %q -> %q", before, after)
	}
}

func TestRouterWiring(t *testing.T) {
	dir := seed(t, "AUTH_SECRET=s\n")
	out := gen(t, dir)
	for _, daemon := range []string{"onbod", "webd"} {
		if !strings.Contains(serviceBlock(out, daemon), `ROUTER_URL: "http://routd:8080"`) {
			t.Errorf("%s ROUTER_URL must be routd", daemon)
		}
	}
}

func TestEgressDeclaresNoNetworks(t *testing.T) {
	dir := seed(t, "")
	out := gen(t, dir)
	if strings.Contains(out, "\nnetworks:\n") {
		t.Error("compose must not declare networks — the guest's tap is per turn")
	}
	for _, svc := range []string{"runed", "routd", "authd"} {
		env := read(t, dir, "env/"+svc+".env")
		if strings.Contains(env, "EGRESS_IMAGE") || strings.Contains(env, "EGRESS_NETWORK_PREFIX") {
			t.Errorf("%s env still carries a docker-substrate egress var:\n%s", svc, env)
		}
	}
}

const kokoroManifest = "env:\n  TTS_ENABLED: {default: 'true'}\n  TTS_BASE_URL: {default: 'http://kokoro:8880'}\n"

// A package's `default` env needs reach the daemons that read them on every
// generate, without touching .env; an explicit .env value wins; and nothing is
// derived for a package that is not installed.
func TestPackageEnvDefaultsReachRoutd(t *testing.T) {
	dir := seed(t, "API_PORT=8080\n")
	write(t, dir, "services/kokoro.yml", "services:\n  kokoro:\n    image: kokoro:latest\n")
	write(t, dir, "packages/kokoro/arizuko.yml", kokoroManifest)
	gen(t, dir)
	routd := read(t, dir, "env/routd.env")
	if !strings.Contains(routd, "TTS_ENABLED=true") || !strings.Contains(routd, "TTS_BASE_URL=http://kokoro:8880") {
		t.Errorf("kokoro package must enable TTS on routd; got:\n%s", routd)
	}
	if strings.Contains(read(t, dir, "env/runed.env"), "TTS_") {
		t.Error("runed must not receive TTS settings")
	}
	if strings.Contains(read(t, dir, ".env"), "TTS_") {
		t.Error("a default is derived per generate, never written to .env")
	}

	off := seed(t, "API_PORT=8080\n")
	gen(t, off)
	if strings.Contains(read(t, off, "env/routd.env"), "TTS_ENABLED") {
		t.Error("TTS must stay off without the kokoro package")
	}

	override := seed(t, "TTS_BASE_URL=https://api.openai.com\n")
	write(t, override, "services/kokoro.yml", "services:\n  kokoro:\n    image: kokoro:latest\n")
	write(t, override, "packages/kokoro/arizuko.yml", kokoroManifest)
	gen(t, override)
	if !strings.Contains(read(t, override, "env/routd.env"), "TTS_BASE_URL=https://api.openai.com") {
		t.Error("explicit TTS_BASE_URL must win over the package default")
	}
}

const gatewayManifest = "env:\n  MODEL_GATEWAY_KEY: {generate: true}\n  MODEL_GATEWAY_URL: {default: 'http://litellm:4000'}\n"

// A `generate` need is minted once into .env above the managed block — where
// docker interpolates the fragment from and the operator edits — and the same
// run hands it to runed. A second generate keeps the value; an operator value
// set afterwards wins over the minted one.
func TestPackageEnvGenerateMintsOnceIntoDotEnv(t *testing.T) {
	dir := seed(t, "API_PORT=8080\n")
	write(t, dir, "services/litellm.yml", "services:\n  litellm:\n    image: x\n")
	write(t, dir, "packages/litellm/arizuko.yml", gatewayManifest)
	gen(t, dir)

	dotenv := read(t, dir, ".env")
	key := envLine(t, dotenv, "MODEL_GATEWAY_KEY")
	if len(key) != 64 {
		t.Fatalf("MODEL_GATEWAY_KEY = %q, want a 32-byte hex token", key)
	}
	if strings.Index(dotenv, "MODEL_GATEWAY_KEY=") > strings.Index(dotenv, managedBegin) {
		t.Errorf("minted key must sit above the managed block:\n%s", dotenv)
	}
	if strings.Contains(dotenv, "MODEL_GATEWAY_URL=") {
		t.Error("a default is never written to .env")
	}
	if routd := read(t, dir, "env/routd.env"); !strings.Contains(routd, "MODEL_GATEWAY_KEY="+key) {
		t.Errorf("routd must receive the minted master key; it mints each turn's virtual key with it:\n%s", routd)
	}
	if runed := read(t, dir, "env/runed.env"); !strings.Contains(runed, "MODEL_GATEWAY_URL=http://litellm:4000") {
		t.Errorf("runed must receive the default URL:\n%s", runed)
	}

	gen(t, dir)
	if again := envLine(t, read(t, dir, ".env"), "MODEL_GATEWAY_KEY"); again != key {
		t.Errorf("second generate re-minted the key: %q → %q", key, again)
	}
	if st, err := os.Stat(filepath.Join(dir, ".env")); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf(".env must stay 0600; got %v %v", st.Mode().Perm(), err)
	}

	mine := seed(t, "MODEL_GATEWAY_KEY=operators-own\n")
	write(t, mine, "services/litellm.yml", "services:\n  litellm:\n    image: x\n")
	write(t, mine, "packages/litellm/arizuko.yml", gatewayManifest)
	gen(t, mine)
	if strings.Count(read(t, mine, ".env"), "MODEL_GATEWAY_KEY=") != 1 ||
		!strings.Contains(read(t, mine, "env/routd.env"), "MODEL_GATEWAY_KEY=operators-own") {
		t.Error("an operator-set key must win and never be duplicated")
	}
}

// envLine returns KEY's value from a KEY=VALUE file body, failing when absent.
func envLine(t *testing.T, body, key string) string {
	t.Helper()
	for line := range strings.SplitSeq(body, "\n") {
		if v, ok := strings.CutPrefix(line, key+"="); ok {
			return v
		}
	}
	t.Fatalf("%s missing from:\n%s", key, body)
	return ""
}

// A `required` need with no operator value fails generate, naming the key and
// the file, rather than emitting a compose whose service will not start; and a
// key that is present but empty refuses too, since the platform never edits an
// operator line.
func TestPackageEnvRequiredRefusesLoud(t *testing.T) {
	dir := seed(t, "API_PORT=8080\n")
	write(t, dir, "services/tok.yml", "services:\n  tok:\n    image: x\n")
	write(t, dir, "packages/tok/arizuko.yml", "env:\n  TOK_TOKEN: {required: true}\n")
	before := tree(t, dir)
	_, _, err := Generate(dir, "test")
	if err == nil || !strings.Contains(err.Error(), "TOK_TOKEN") || !strings.Contains(err.Error(), ".env") {
		t.Fatalf("Generate = %v, want a refusal naming TOK_TOKEN and .env", err)
	}
	if !reflect.DeepEqual(tree(t, dir), before) {
		t.Fatal("files changed on package refusal")
	}
	write(t, dir, ".env", read(t, dir, ".env")+"TOK_TOKEN=abc\n")
	gen(t, dir)

	empty := seed(t, "MODEL_GATEWAY_KEY=\n")
	write(t, empty, "services/litellm.yml", "services:\n  litellm:\n    image: x\n")
	write(t, empty, "packages/litellm/arizuko.yml", gatewayManifest)
	if _, _, err := Generate(empty, "test"); err == nil || !strings.Contains(err.Error(), "present but empty") {
		t.Fatalf("Generate = %v, want a refusal on the empty operator line", err)
	}
}

// routd's checkMigrationVersion reads ant/skills/self/MIGRATION_VERSION from
// APP_SRC_DIR. dashd's stock-
// skills picker reads the same tree (BUGS F54: it used to read the HOST path
// HOST_APP_DIR from inside the container and got nothing). Pointed at the
// wrong tree, /migrate is never enqueued and agents freeze at an old version.
//
// The default must be the copy baked into the image, EVEN WHEN HOST_APP_DIR is
// set — it is set on every real instance, and honouring it there is what put an
// uncommitted working tree in front of krons' live agents (BUGS M1).
func TestAppSrcDefaultsToTheBakedCopy(t *testing.T) {
	out := gen(t, seed(t, "HOST_APP_DIR=/home/op/app/arizuko\n"))
	for _, name := range []string{"routd", "dashd"} {
		s := serviceBlock(out, name)
		if !strings.Contains(s, `APP_SRC_DIR: "/opt/arizuko"`) {
			t.Errorf("%s must read ant/ from the image, got:\n%s", name, s)
		}
		if strings.Contains(s, "/srv/app/arizuko:ro") {
			t.Errorf("%s bind-mounted the host checkout without APP_SRC_DEV, got:\n%s", name, s)
		}
	}
}

func TestRunedOmitsUnusedEnvironment(t *testing.T) {
	dir := seed(t, "API_PORT=8080\nHOST_DATA_DIR=/tmp/host\nHOST_APP_DIR=/tmp/app\nAPP_SRC_DEV=1\n")
	out := gen(t, dir)
	env := read(t, dir, "env/runed.env")
	for _, key := range []string{"API_PORT=", "HOST_DATA_DIR=", "APP_SRC_DIR="} {
		if strings.Contains(env, key) {
			t.Errorf("runed env contains %s", key)
		}
	}
	svc := serviceBlock(out, "runed")
	if strings.Contains(svc, "APP_SRC_DIR:") || strings.Contains(svc, "/tmp/app:/srv/app/arizuko:ro") {
		t.Error("runed must not receive the source tree")
	}
	if !strings.Contains(read(t, dir, "env/routd.env"), "API_PORT=8080") {
		t.Error("routd must retain API_PORT")
	}
}

// The dev loop stays reachable, but only when the operator asks for it by name.
func TestAppSrcDevMountsTheHostCheckout(t *testing.T) {
	out := gen(t, seed(t, "HOST_APP_DIR=/home/op/app/arizuko\nAPP_SRC_DEV=1\n"))
	for _, name := range []string{"routd", "dashd"} {
		s := serviceBlock(out, name)
		if !strings.Contains(s, "- /home/op/app/arizuko:/srv/app/arizuko:ro\n") {
			t.Errorf("%s missing read-only source mount, got:\n%s", name, s)
		}
		if !strings.Contains(s, `APP_SRC_DIR: "/srv/app/arizuko"`) {
			t.Errorf("%s must point APP_SRC_DIR at the mount, got:\n%s", name, s)
		}
	}
	// APP_SRC_DEV alone cannot mount anything — there is no path to mount.
	out = gen(t, seed(t, "APP_SRC_DEV=1\n"))
	for _, name := range []string{"routd", "dashd"} {
		s := serviceBlock(out, name)
		if strings.Contains(s, "/srv/app/arizuko:ro") {
			t.Errorf("%s mounted a source with no HOST_APP_DIR, got:\n%s", name, s)
		}
		if !strings.Contains(s, `APP_SRC_DIR: "/opt/arizuko"`) {
			t.Errorf("%s must fall back to the baked copy, got:\n%s", name, s)
		}
	}
}

// The per-daemon data mount table. A daemon gets the subpaths it actually
// opens and nothing else — mount topology, not convention, is what keeps one
// daemon out of another's DB and out of the live agent sockets under ipc/
// (compose/README.md, BUGS A1). Each entry is justified at its emitter in compose.go;
// widening one here means the daemon really did grow a new path, so state why
// in the emitter comment too.
//
// routd/runed take the whole tree on purpose, and only they: routd reads
// store/ + groups/ + ipc/ + web/ + tts/ + surrogate/ + connectors.toml AND
// creates audit-*.jl at the data-dir root, and runed drives the spawn path
// (groups/ + ipc/ + docker.sock). dashd was a third until it was scoped
// (BUGS F51) — the operator console needs three owner DBs, groups/ and
// surrogate/, not .env and the live agent sockets.
//
// store/ is per-owner (compose/README.md): a daemon is bound to store/<owner>
// for each database it opens, never to store/ itself.
var wantDataMounts = map[string][]string{
	"proxyd": {"/web:/srv/app/home/web:ro"},
	"onbod": {
		"/groups:/srv/app/home/groups",
		"/web:/srv/app/home/web",
	},
	"dashd": {
		"/groups:/srv/app/home/groups",
		"/surrogate:/srv/app/home/surrogate",
	},
	"routd": {":/srv/app/home"},
	"runed": {":/srv/app/home"},
}

// noDataMount names the daemons that reach only the store server. A daemon that
// reads no file of the instance has no reason to see the tree, and mounting one
// hands it every other owner's data and every live MCP socket (BUGS F51, A1).
var noDataMount = []string{"authd", "webd"}

func TestDataMountsAreScopedPerDaemon(t *testing.T) {
	dir := seed(t, "API_PORT=8080\n")
	out := gen(t, dir)
	for svc, want := range wantDataMounts {
		s := serviceBlock(out, svc)
		if s == "" {
			t.Errorf("%s not emitted", svc)
			continue
		}
		for _, w := range want {
			if !strings.Contains(s, "- "+dir+w+"\n") {
				t.Errorf("%s missing mount %q; got:\n%s", svc, dir+w, s)
			}
		}
		// The whole-tree mount is exactly `<dataDir>:/srv/app/home`. A scoped
		// daemon must never carry it — that is the boundary this test defends.
		if want[0] != ":/srv/app/home" && strings.Contains(s, "- "+dir+":"+ContainerDataMount+"\n") {
			t.Errorf("%s mounts the whole data dir; it is scoped to %v:\n%s", svc, want, s)
		}
	}
	for _, svc := range noDataMount {
		s := serviceBlock(out, svc)
		if s == "" {
			t.Errorf("%s not emitted", svc)
			continue
		}
		if strings.Contains(s, "- "+dir) {
			t.Errorf("%s mounts part of the data dir; it reads only the store server:\n%s", svc, s)
		}
	}
}

// routd reads and writes four paths at the DATA-DIR ROOT, none of which is a
// subdirectory a narrowed mount could name:
//
//	connectors.toml   routd/connectors.go:35, routd/ext.go:132
//	surrogate/*.toml  auth/surrogate/registry.go:65
//	tts/              routd/cmd/routd/main.go:231
//	audit-*.jl        audit/audit.go:302-310 (routd CREATES these)
//
// Every one of them degrades SILENTLY when absent — connectors.go:39 logs Info
// and disables the connector path, registry.go:67 returns nil on ErrNotExist —
// so a routd narrowed without them looks perfectly healthy while the broker,
// surrogate OAuth, voice and the .jl audit stream are all off. That is why
// routd keeps the whole tree, and this test is the reason written down: narrow
// routd and it fails here, pointing at the four readers first.
func TestRoutdKeepsTheWholeTreeForItsRootPathReaders(t *testing.T) {
	dir := seed(t, "API_PORT=8080\n")
	routd := serviceBlock(gen(t, dir), "routd")
	if !strings.Contains(routd, "- "+dir+":"+ContainerDataMount+"\n") {
		t.Errorf("routd lost the whole-tree mount; connectors.toml, surrogate/, tts/ "+
			"and audit-*.jl all sit at the data-dir root and all fail SILENTLY when "+
			"unmounted:\n%s", routd)
	}
}

// The half that makes the table above non-vacuous: asserting the mounts a
// daemon HAS says nothing about the ones it must NOT have. Ownership is only a
// boundary if the binds a daemon is missing are pinned too — before the
// store/<owner>/ split every one of these daemons could open every other
// owner's SQLite file through a shared store/ bind (compose/README.md).
func TestScopedDaemonsGetNoOtherOwnersDB(t *testing.T) {
	dir := seed(t, "API_PORT=8080\n")
	out := gen(t, dir)
	owners := []string{"authd", "onbod", "routd", "runed"}
	for svc, want := range wantDataMounts {
		if want[0] == ":/srv/app/home" {
			continue // routd/runed: whole tree by design, asserted above
		}
		s := serviceBlock(out, svc)
		// A bare store/ bind would re-hand every owner's DB in one line.
		if strings.Contains(s, "- "+dir+"/store:"+ContainerDataMount+"/store\n") {
			t.Errorf("%s mounts store/ wholesale; it must name owner subdirs:\n%s", svc, s)
		}
		for _, owner := range owners {
			mount := "/store/" + owner + ":"
			wanted := slices.Contains(want, "/store/"+owner+":"+ContainerDataMount+"/store/"+owner)
			got := strings.Contains(s, "- "+dir+mount)
			if got && !wanted {
				t.Errorf("%s reaches %s's database; it is scoped to %v:\n%s", svc, owner, want, s)
			}
			if !got && wanted {
				t.Errorf("%s lost its %s mount:\n%s", svc, owner, s)
			}
		}
	}
}

// Every mounted daemon still resolves DATA_DIR to the container mount point,
// scoped or not — the subpaths land under it, so the env stays identical.
func TestScopedDaemonsKeepDataDirEnv(t *testing.T) {
	out := gen(t, seed(t, "API_PORT=8080\n"))
	// runed renders its env through writeEnv (double quotes), the rest through
	// writeSvc's own line (single quotes) — assert the value, not the quoting.
	for svc := range wantDataMounts {
		s := serviceBlock(out, svc)
		if !strings.Contains(s, `DATA_DIR: "`+ContainerDataMount+`"`) &&
			!strings.Contains(s, `DATA_DIR: '`+ContainerDataMount+`'`) {
			t.Errorf("%s lost DATA_DIR; got:\n%s", svc, s)
		}
	}
}

func TestHostGatewayAlias(t *testing.T) {
	output := gen(t, seed(t, "WHISPER_BASE_URL=http://host.docker.internal:8178\n"))
	for _, name := range []string{"routd", "runed"} {
		block := serviceBlock(output, name)
		if !strings.Contains(block, "    extra_hosts:\n      - 'host.docker.internal:host-gateway'\n") {
			t.Errorf("%s missing host-gateway alias:\n%s", name, block)
		}
	}
}

func TestProxydWebMountIsReadOnly(t *testing.T) {
	output := gen(t, seed(t, "API_PORT=8080\n"))
	proxyd := serviceBlock(output, "proxyd")
	if !strings.Contains(proxyd, "/web:/srv/app/home/web:ro\n") || strings.Contains(output, "  vited:\n") {
		t.Errorf("proxyd must mount web read-only without vited; got:\n%s", proxyd)
	}
}

// serviceBlock returns the YAML text for one top-level service (from
// "  <name>:\n" up to the next "  <name>:\n" or EOF). Indented keys belong to
// the service; the next 2-space-indented "<word>:" line starts the next one.
func serviceBlock(out, name string) string {
	start := strings.Index(out, "  "+name+":\n")
	if start < 0 {
		return ""
	}
	rest := out[start+len("  "+name+":\n"):]
	for i := 0; i < len(rest); i++ {
		if i == 0 || rest[i-1] == '\n' {
			// next top-level service: exactly 2-space indent + ident + ":"
			if strings.HasPrefix(rest[i:], "  ") && !strings.HasPrefix(rest[i:], "   ") &&
				rest[i+2] != ' ' {
				if j := strings.IndexByte(rest[i+2:], ':'); j >= 0 && !strings.ContainsAny(rest[i+2:i+2+j], " \n") {
					return out[start : start+len("  "+name+":\n")+i]
				}
			}
		}
	}
	return out[start:]
}

// RUNED_RUN_TIMEOUT is read by runed (the kill), routd (its dispatch deadline
// must out-wait the kill, or the next poll runs the SAME turn twice) and every
// adapter (the typing backstop): a daemon that misses it uses a stale default.
// It is a common key so no daemon can miss it.
func TestRunTimeoutReachesEveryDaemon(t *testing.T) {
	if !slices.Contains(commonKeys, "RUNED_RUN_TIMEOUT") {
		t.Fatal("RUNED_RUN_TIMEOUT is not a common key")
	}
}

// The gateway pair splits by who uses which half (routd/README.md). routd mints each
// turn's virtual key with the master key and reads back what the gateway
// charged it, so both halves reach routd. runed gets the URL — it re-emits it
// as container env and allows the gateway host through the spawn's egress
// proxy — and never the master key, because the daemon holding docker.sock has
// no call to make that the gateway would honour.
func TestTheModelGatewayMasterKeyReachesRoutdAndNotRuned(t *testing.T) {
	dir := seed(t, "MODEL_GATEWAY_URL=http://gw:4000\nMODEL_GATEWAY_KEY=master-key-abc123\n")
	gen(t, dir)
	routd := read(t, dir, "env/routd.env")
	for _, want := range []string{"MODEL_GATEWAY_URL=http://gw:4000", "MODEL_GATEWAY_KEY=master-key-abc123"} {
		if !strings.Contains(routd, want) {
			t.Errorf("env/routd.env must carry %s: routd mints the per-turn key and books its spend", want)
		}
	}
	runed := read(t, dir, "env/runed.env")
	if !strings.Contains(runed, "MODEL_GATEWAY_URL=http://gw:4000") {
		t.Error("env/runed.env must carry MODEL_GATEWAY_URL: runed re-emits it as container env")
	}
	if strings.Contains(runed, "MODEL_GATEWAY_KEY=") {
		t.Errorf("env/runed.env carries the gateway MASTER key; runed injects only the "+
			"per-turn key routd hands it in the run request:\n%s", runed)
	}
}

// TestRunedHoldsTheDockerSocketOnlyUnderDocker and its qemu twin pin the two
// shapes of one service against each other. A substrate is chosen once, in the
// instance's configuration, and the privilege the service grants has to follow
// that choice or runed refuses to start (spec 8/41 §"The runed deploy topology").
// service cuts one service's block out of the compose document. Scoping matters
// and is not pedantry: the first cut of the test below asserted on the WHOLE
// file and failed, because every other daemon also runs as uid 1000, so an
// absence claim about runed read as an absence claim about the instance.
func service(t *testing.T, doc, name string) string {
	t.Helper()
	head := "  " + name + ":\n"
	i := strings.Index(doc, head)
	if i < 0 {
		t.Fatalf("no %q service in the generated compose document", name)
	}
	rest := doc[i+len(head):]
	// The next line at two-space indent that is not deeper is the next service.
	for off := 0; ; {
		nl := strings.Index(rest[off:], "\n  ")
		if nl < 0 {
			return rest
		}
		off += nl + 1
		if len(rest) > off+2 && rest[off+2] != ' ' && rest[off+2] != '-' {
			return rest[:off]
		}
	}
}

// runed holds the VM's three device nodes and two capabilities, and no docker
// socket. There is nothing to select: the Docker substrate and RUNED_SUBSTRATE
// went at spec 8/41 step 4, so this is what every generated instance gets.
func TestRunedHoldsTheVMDevices(t *testing.T) {
	out := service(t, gen(t, seed(t, "")), "runed")
	// Every device and capability is named, not counted: a missing /dev/net/tun
	// fails the first tap and a missing SYS_ADMIN fails the first bind, and
	// neither is visible until a turn runs.
	for _, want := range []string{
		"user: '0:0'", "/dev/kvm", "/dev/vhost-vsock", "/dev/net/tun",
		"cap_add: [NET_ADMIN, SYS_ADMIN]",
		// SYS_ADMIN alone cannot make a bind mount: docker-default denies mount(2)
		// whatever the capabilities, so every turn failed to stage its tree
		// (BUGS `L371`, measured both ways).
		"security_opt: [apparmor=unconfined]",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the QEMU substrate must grant %q", want)
		}
	}
	// The socket is gone, and so is the gid that only existed to reach it.
	for _, unwanted := range []string{"/var/run/docker.sock", "group_add:", "user: '1000:1000'"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("runed must NOT hold %q", unwanted)
		}
	}
}

// TestRunedEnvKeysCoverEveryRunedVar derives the set from runed's own source
// instead of repeating it. A var the daemon reads and compose never emits is
// SILENTLY dead: it stops applying and the fleet looks healthy, which is the
// class that shipped three times (BUGS `ant_env_delivery`). A hand-listed guard
// stops covering what moves and stays green, so this one fails on an empty set
// too.
func TestRunedEnvKeysCoverEveryRunedVar(t *testing.T) {
	// WALK, never glob. `*.go` does not descend, so runed/cmd/runed/ - the daemon's
	// own main, where a daemon reads its environment - was never in this guard's
	// scope, and RUNED_SHUTDOWN_GRACE sat there undelivered while this test stayed
	// green (BUGS `L388`). A hand-named scope stops covering what moves.
	var sources []string
	werr := filepath.WalkDir(filepath.Join("..", "runed"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(path, ".go") {
			sources = append(sources, path)
		}
		return nil
	})
	if werr != nil || len(sources) == 0 {
		t.Fatalf("no runed sources found (%v): a guard that reads nothing cannot fail", werr)
	}
	declared := map[string]bool{}
	for _, k := range daemonKeys["runed"] {
		declared[k] = true
	}
	for _, key := range []string{"RUNED_QEMU", "RUNED_VIRTIOFSD", "RUNED_EGRESS_BIN", "RUNED_FIREWALL_BIN", "RUNED_IP_BIN", "RUNED_BOOT_TIMEOUT", "RUNED_REAP_GRACE"} {
		if declared[key] {
			t.Errorf("retired override %s is still delivered to runed", key)
		}
	}
	re := regexp.MustCompile(`"(RUNED_[A-Z_]+)"`)
	found := 0
	for _, src := range sources {
		if strings.HasSuffix(src, "_test.go") {
			continue
		}
		body, rerr := os.ReadFile(src)
		if rerr != nil {
			t.Fatalf("read %s: %v", src, rerr)
		}
		for _, m := range re.FindAllStringSubmatch(string(body), -1) {
			found++
			if !declared[m[1]] {
				t.Errorf("%s reads %s and daemonKeys[\"runed\"] does not carry it, "+
					"so compose never emits it and the value silently does not apply",
					filepath.Base(src), m[1])
			}
		}
	}
	if found == 0 {
		t.Fatal("no RUNED_ vars found in runed's sources — the pattern stopped matching")
	}
	t.Logf("checked %d RUNED_ references against %d declared keys", found, len(daemonKeys["runed"]))
}

// TestRunedSeesTheOperatorsHostPaths pins BUGS L370. virtiofsd is runed's own
// child, so a guest can be shown only what runed can open: a host path outside the
// data dir needs a mount in runed's own service or the staging tree refuses it and
// the turn fails. On krons that was HOST_CODEX_DIR, and every turn in a folder with
// codex credentials failed. Every view is read-only but HOST_CODEX_DIR (BUGS L902).
//
// Each path lands at the SAME absolute path, so the renderer's own string resolves
// and nothing reads a second spelling.
func TestRunedSeesTheOperatorsHostPaths(t *testing.T) {
	dir := seed(t, "HOST_CODEX_DIR=/home/op/.codex\nMOUNT_ALLOWED_ROOTS=/srv/shared,/mnt/data\n")
	out := service(t, gen(t, dir), "runed")
	for _, want := range []string{
		"- /srv/shared:/srv/shared:ro",
		"- /mnt/data:/mnt/data:ro",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("runed cannot open a path a turn will mount, so the turn fails: want %q in\n%s", want, out)
		}
	}

	// The Codex dir is the one writable view: the guest's refreshed login is
	// written back into it, by replacing auth.json, when the turn ends.
	if !strings.Contains(out, "\n      - /home/op/.codex:/home/op/.codex\n") {
		t.Errorf("runed must bind HOST_CODEX_DIR read-write so a refreshed login can be written back:\n%s", out)
	}
	if strings.Contains(out, "/home/op/.codex:/home/op/.codex:ro") {
		t.Errorf("HOST_CODEX_DIR bound read-only; a rotated token cannot reach auth.json:\n%s", out)
	}

	// A path nobody declared stays invisible, which is what MOUNT_ALLOWED_ROOTS is
	// for: the generator must not widen runed's view on its own.
	if strings.Contains(out, "/home/op/.ssh") {
		t.Error("the generator mounted a path no setting named")
	}
	bare := service(t, gen(t, seed(t, "")), "runed")
	if strings.Count(bare, ":ro\n") != 0 {
		t.Errorf("with neither setting, runed takes no read-only host mount:\n%s", bare)
	}
}

// TestRunedSeesSharedReleaseArtifacts pins the other half of the host-view rule: the
// guest kernel and the release rootfs are named by version and content hash, so ONE
// copy serves every instance on the host — two instances on the same arizuko-ant
// image produce byte-identical trees, and a second 7 GB export buys nothing. runed
// must be able to open them, and a value inside the data dir needs no mount because
// the data dir is mounted whole.
func TestRunedSeesSharedReleaseArtifacts(t *testing.T) {
	shared := service(t, gen(t, seed(t,
		"RUNED_KERNEL_DIR=/srv/data/arizuko_images/kernel-6.1.112-abc\n"+
			"RUNED_ROOTFS_DIR=/srv/data/arizuko_images/rootfs-def\n")), "runed")
	for _, want := range []string{
		"- /srv/data/arizuko_images/kernel-6.1.112-abc:/srv/data/arizuko_images/kernel-6.1.112-abc:ro",
		"- /srv/data/arizuko_images/rootfs-def:/srv/data/arizuko_images/rootfs-def:ro",
	} {
		if !strings.Contains(shared, want) {
			t.Errorf("runed cannot open a shared artifact, so the guest cannot boot: want %q in\n%s", want, shared)
		}
	}

	// Inside the data dir: no second mount, because the data dir is already there.
	own := service(t, gen(t, seed(t,
		"RUNED_KERNEL_DIR=/srv/app/home/images/kernel-6.1.112-abc\n")), "runed")
	if strings.Contains(own, "images/kernel-6.1.112-abc:/srv/app/home") {
		t.Errorf("a path under the data mount must not be mounted twice:\n%s", own)
	}
}

// TestMetricsEnabledReachesTheDaemons pins BUGS L380. Eight daemons mount
// `/metrics` behind obs.MetricsEnabled, and compose emitted the variable to none of
// them — so an operator who set it got nothing, and spec `6/44`'s gate sat armed
// over a counter no scrape could ever read.
//
// The guard is the same one every env key needs: a var a daemon READS and compose
// never EMITS is silently dead (BUGS reference `ant_env_delivery`).
func TestMetricsEnabledReachesTheDaemons(t *testing.T) {
	dir := seed(t, "METRICS_ENABLED=true\n")
	gen(t, dir)
	for _, d := range []string{"routd", "runed", "authd", "onbod", "webd", "dashd", "proxyd"} {
		env := read(t, dir, "env/"+d+".env")
		if !strings.Contains(env, "METRICS_ENABLED=true") {
			t.Errorf("%s reads METRICS_ENABLED and compose does not emit it, so the value "+
				"silently does not apply:\n%s", d, env)
		}
	}
}

func TestRoutdAndRunedReadOneRunCap(t *testing.T) {
	dir := seed(t, "MAX_CONCURRENT_AGENTS=2\n")
	gen(t, dir)
	for _, d := range []string{"routd", "runed"} {
		env := read(t, dir, "env/"+d+".env")
		if !strings.Contains(env, "MAX_CONCURRENT_AGENTS=2") {
			t.Errorf("%s reads MAX_CONCURRENT_AGENTS and compose does not emit it, "+
				"so its cap stays at the default 5 while the other daemon holds 2:\n%s", d, env)
		}
		if strings.Contains(env, "MAX_CONCURRENT_CONTAINERS") {
			t.Errorf("%s receives the retired cap key:\n%s", d, env)
		}
	}
}

func TestGenerateRefusesContainerCapKey(t *testing.T) {
	dir := seed(t, "MAX_CONCURRENT_CONTAINERS=2\n")
	if _, _, err := Generate(dir, "test"); err == nil || !strings.Contains(err.Error(), "MAX_CONCURRENT_AGENTS") {
		t.Fatalf("stale cap accepted: %v", err)
	}
}

func TestGenerateTakesIdentityFromTheName(t *testing.T) {
	source := seed(t, "ASSISTANT_NAME=test\n")
	dir := filepath.Join(t.TempDir(), "zzapp_zzflavor")
	if err := os.Rename(source, dir); err != nil {
		t.Fatal(err)
	}
	out, _, err := Generate(dir, "right")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"name: arizuko_right\n", "container_name: arizuko_runed_right\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("compose file lacks %q", want)
		}
	}
	for _, line := range strings.Split(out, "\n") {
		if (strings.HasPrefix(line, "name:") || strings.Contains(line, "container_name:")) && strings.Contains(line, "zz") {
			t.Errorf("identity line read from the data dir path: %q", line)
		}
	}
	if got := read(t, dir, "env/runed.env"); !strings.Contains(got, "ARIZUKO_INSTANCE=right\n") {
		t.Errorf("env/runed.env lacks ARIZUKO_INSTANCE=right:\n%s", got)
	}
	if got := read(t, dir, ".env"); !strings.Contains(got, "APP=arizuko\nFLAVOR=right\n") {
		t.Errorf(".env managed block lacks APP=arizuko FLAVOR=right:\n%s", got)
	}
	for _, name := range []string{"", "bad name", "-x"} {
		if _, _, err := Generate(dir, name); err == nil {
			t.Errorf("Generate accepted instance name %q", name)
		}
	}
}

func TestGoogdReceivesItsCredential(t *testing.T) {
	dir := seed(t, "GDRIVE_SA_KEY_JSON=key\nGDRIVE_IMPERSONATE=user\nGOOGD_CONNECTOR_TOKEN=token\n")
	write(t, dir, "services/googd.yml", "services:\n  googd:\n    image: arizuko:latest\n")
	gen(t, dir)
	env := read(t, dir, "env/googd.env")
	for _, line := range []string{"GDRIVE_SA_KEY_JSON=key", "GDRIVE_IMPERSONATE=user", "GOOGD_CONNECTOR_TOKEN=token"} {
		if !strings.Contains(env, line) {
			t.Errorf("googd environment lacks %s", line)
		}
	}
	if strings.Contains(env, "SECRETS_KEY=") {
		t.Error("googd must not receive SECRETS_KEY")
	}
}

// Every key googd reads that README.md documents as the operator's reaches the
// daemon through its env file. SHEETS_API_URL was read by googd and absent from
// the list, so the default applied whatever the instance's .env said (BUGS L905).
func TestGoogdReceivesEveryKeyItDocuments(t *testing.T) {
	keys := []string{"GDRIVE_SA_KEY_JSON", "GDRIVE_IMPERSONATE", "GDRIVE_API_URL",
		"SHEETS_API_URL", "GOOGD_CONNECTOR_TOKEN", "GDRIVE_POLL_INTERVAL"}
	var envFile strings.Builder
	for _, k := range keys {
		envFile.WriteString(k + "=" + strings.ToLower(k) + "\n")
	}
	dir := seed(t, envFile.String())
	write(t, dir, "services/googd.yml", "services:\n  googd:\n    image: arizuko:latest\n")
	gen(t, dir)
	env := read(t, dir, "env/googd.env")
	for _, k := range keys {
		if !strings.Contains(env, k+"="+strings.ToLower(k)+"\n") {
			t.Errorf("googd environment lacks %s", k)
		}
	}
}

func TestHarnessDefaultsReachRuned(t *testing.T) {
	dir := seed(t, "ARIZUKO_BACKEND=codex\nARIZUKO_DEFAULT_MODEL=model-id\nARIZUKO_DEFAULT_EFFORT=high\n")
	gen(t, dir)
	runed := read(t, dir, "env/runed.env")
	for _, line := range []string{"ARIZUKO_BACKEND=codex", "ARIZUKO_DEFAULT_MODEL=model-id", "ARIZUKO_DEFAULT_EFFORT=high"} {
		if !strings.Contains(runed, line) {
			t.Errorf("runed missing %s", line)
		}
	}
	routd := read(t, dir, "env/routd.env")
	if strings.Contains(routd, "ARIZUKO_DEFAULT_MODEL=") || strings.Contains(routd, "ARIZUKO_DEFAULT_EFFORT=") {
		t.Fatal("routd received harness defaults")
	}
}

func TestGenerateHasNoViteOrTimedDeployment(t *testing.T) {
	out := gen(t, seed(t, "API_PORT=8080\n"))
	if m := regexp.MustCompile(`(?i)\b(vited?|timed)\b`).FindStringIndex(out); m != nil {
		t.Errorf("generated deployment still names vite or timed:\n...%s", out[max(0, m[0]-80):min(len(out), m[1]+80)])
	}
}

func TestTraceEndpointReachesDaemon(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "env"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeEnvFile(dir, "runed", "runed", "", map[string]string{"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT": "http://collector:4318"}, nil); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "env", "runed.env"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=http://collector:4318") {
		t.Fatalf("trace endpoint missing: %s", got)
	}
}

func TestRunedSubstrate(t *testing.T) {
	for _, tc := range []struct {
		name, env, effective string
		docker               bool
	}{
		{name: "default", effective: "qemu"},
		{name: "qemu", env: "RUNED_SUBSTRATE=qemu\n", effective: "qemu"},
		{name: "gvisor", env: "RUNED_SUBSTRATE=gvisor\n", effective: "gvisor", docker: true},
		{name: "empty", env: "RUNED_SUBSTRATE=\n"},
		{name: "unknown", env: "RUNED_SUBSTRATE=kvm\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := seed(t, tc.env+"RUNED_KERNEL_DIR=/opt/kernel\nRUNED_ROOTFS_DIR=/opt/rootfs\n")
			out, _, err := Generate(dir, "test")
			if tc.effective == "" {
				if err == nil || !strings.Contains(err.Error(), "RUNED_SUBSTRATE") {
					t.Fatalf("invalid selector passed: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			block := serviceBlock(out, "runed")
			if !strings.Contains(block, `RUNED_SUBSTRATE: "`+tc.effective+`"`) {
				t.Errorf("missing effective selection:\n%s", block)
			}
			for _, value := range []string{"/dev/kvm", "/dev/vhost-vsock", "/dev/net/tun", "NET_ADMIN", "/opt/kernel:/opt/kernel:ro", "/opt/rootfs:/opt/rootfs:ro"} {
				if strings.Contains(block, value) == tc.docker {
					t.Errorf("wrong mode for %q:\n%s", value, block)
				}
			}
			if strings.Contains(block, "/var/run/docker.sock") != tc.docker || (tc.docker && strings.Count(out, "/var/run/docker.sock") != 2) || (!tc.docker && strings.Contains(out, "/var/run/docker.sock")) {
				t.Errorf("wrong Docker socket exposure:\n%s", block)
			}
			daemonEnv, err := os.ReadFile(filepath.Join(dir, "env", "runed.env"))
			if err != nil {
				t.Fatal(err)
			}
			for _, key := range []string{"RUNED_KERNEL_DIR", "RUNED_ROOTFS_DIR"} {
				if strings.Contains(string(daemonEnv), key+"=") == tc.docker {
					t.Errorf("wrong mode for %s in runed.env", key)
				}
			}
			if tc.docker {
				for _, value := range []string{"propagation: rshared", "create_host_path: false", `source: "/usr/bin/runsc"`, `source: "/usr/bin/gvisor-bin"`, `HOST_DATA_DIR: "` + dir + `"`} {
					if !strings.Contains(block, value) {
						t.Errorf("missing %q:\n%s", value, block)
					}
				}
			}
		})
	}
}

func TestGVisorRefusesDockerSocketInsideAllowedRoots(t *testing.T) {
	dir := seed(t, "RUNED_SUBSTRATE=gvisor\nMOUNT_ALLOWED_ROOTS=/run\n")
	if _, _, err := Generate(dir, "test"); err == nil || !strings.Contains(err.Error(), "Docker socket") {
		t.Fatalf("Docker socket was exposed to user mounts: %v", err)
	}
}
