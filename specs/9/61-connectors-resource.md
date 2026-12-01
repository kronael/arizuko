---
status: draft
---

# specs/9/61 — connectors are rows of a routd resource

A connector is an outside HTTP endpoint whose tools the agent calls through
routd's broker: an MCP server, or a REST API with a declared tool list. This
spec moves the connector definitions from the file `connectors.toml` into a
resreg resource `connectors` that routd owns. The operator writes rows over
REST, MCP, `arizuko apply` or the dashboard, and a package declares rows in
its `arizuko.yml` like any other resource rows. Discovery, the broker, the
grants and the secret handling do not change.

**This spec changes a contract.** It adds the resource name `connectors`, the
REST path `/v1/connectors` and its MCP tools. It deletes the file
`<data_dir>/connectors.toml` and the env key `CONNECTORS_TOML`. It lets a
package manifest carry `connectors:` rows.

**Build when** a package must install a connector without a hand edit. The
first case is the `github` package.

## A package cannot ship the connector it needs

Connectors are the one operator-managed definition that is still a file.
routd reads `<data_dir>/connectors.toml` once at boot
(`routd/connectors.go:47-97`, `routd/ext.go:120-158`), so a change is an
edit and a restart, and a bad block stops routd. `EXTENDING.md:565-567` says
it plainly: "No `mcp_connectors` resource exists".

The package system cannot reach the file:

- `container/blend.go:202` refuses a package's `mcpServers` and tells the
  author to write `connectors.toml` instead.
- `EXTENDING.md:351-352` tells the author to "Configure connectors … through their
  owning resources", and no such resource exists.
- The `github` package needs a GitHub connector
  (`packages/github/arizuko.yml:9-10`). The operator must copy
  `template/connectors/github.toml` into the file and restart routd
  (`gitd/README.md:105`).

This is the case `CLAUDE.md` § Conventions names: what a package can install
is dynamic, so it belongs in the owning daemon's store, not in a file read at
start. Measured 2026-11-30: `connectors.toml` on krons and sloth is 27 bytes
with zero `[[connector]]` blocks, so no instance carries a definition to
convert.

## Where it fits

```
┌─────────────────────────┐ connectors: rows (new) ┌──────────────────────────────────┐
│ package arizuko.yml     ├───────────────────────►│ routd resource connectors (new)  │
└─────────────────────────┘                        │ /v1/connectors + MCP, one handler│
┌─────────────────────────┐ REST, apply (new)      │ writes need a grant on ** (new)  │
│ operator, dashd (new)   ├───────────────────────►└────────────────┬─────────────────┘
└─────────────────────────┘                                         │ rows, read per turn (changed)
┌─────────────────────────┐ read once at boot (removed)             ▼
│ connectors.toml         ├─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─►┌──────────────────────────────┐
│ (removed)               │                                │ per-turn MCP socket          │
└─────────────────────────┘                                │ discovery, broker, scrub     │
┌─────────────────────────┐ embedded, shadowed by name     └──────────────────────────────┘
│ routd/extproviders/*.toml├────────────────────────────────────────▲
└─────────────────────────┘
```

The per-turn socket, `discoverConnector`, the secret broker, the
`mcp:<connector>_<tool>` and `ext:` grant names and the rule that an
unreachable connector registers no tools all stay as they are. The built-in
REST providers in `routd/extproviders/` stay embedded in routd; a row with
the same `<connector>_<tool>` name replaces a built-in, as an operator block
does today.

```yaml
- path: resreg/resources/connectors.go (new)
  job: the catalog declaration of the connectors resource
  names:
    - 'ConnectorsName = "connectors" in names.go'
    - 'ConnectorsRow{Name, Transport, URL, Secrets, Headers, Query, Body, Tools, CreatedAt, CreatedBy}'
    - 'ConnectorTool{Name, Description, Scope, Method, Path, Params}'
    - 'Endpoints: list, get, create, update, delete'
  never: holds a secret value; Secrets names broker keys only
- path: routd/connectors_resource.go (new)
  job: the one handler for both faces, and the row validation
  names:
    - 'Hooks.BeforeInsert: transport is mcp or rest; https url except localhost; a rest row declares tools; an mcp row declares none'
    - 'Gate: create, update and delete authorize against target **'
  never: dials the endpoint; discovery stays per folder and per turn
- path: routd/connectors.go (changed)
  job: projects rows onto ipc.ConnectorSpec
  names:
    - 'LoadConnectors(dataDir) (removed)'
    - 'connectorSpecs(rows []ConnectorsRow) []ipc.ConnectorSpec'
  never: reads a file
- path: routd/ext.go (changed)
  job: the REST tool catalogue
  names:
    - 'extSources: embedded providers, then rows (the connectors.toml source removed)'
  never: refuses boot because of a row
- path: routd/mcp.go (changed)
  job: builds the turn's MCP deps
  names:
    - 'Connectors and ExtTools read from the connectors rows when the turn starts'
  never: caches rows between turns
- path: routd/server.go, routd/cmd/routd/main.go (changed)
  job: SetConnectors, SetExtTools and the boot load (removed)
- path: container/blend.go (changed)
  job: the mcpServers refusal names the connectors rows in arizuko.yml
- path: dashd (changed)
  job: a connectors page that lists rows and writes them through /v1/connectors
- path: packages/github/arizuko.yml (changed)
  job: declares the github connector row, moved from template/connectors/github.toml
- path: template/connectors/*.toml (removed)
  job: github moves into its package; buildkite and google become rows files for arizuko apply
```

## A connector is a row

The row has the fields of today's block, so nothing an operator can declare
changes. The TOML block type is the source:

```go
// routd/ext.go:22-35 — current
type connectorConfig struct {
	Name      string `toml:"name"`
	Transport string `toml:"transport"`
	URL       string `toml:"url"`
	// Secrets names the keys the broker resolves for this connector.
	Secrets []string `toml:"secrets"`
	// Headers, Query and Body carry "{secret:KEY}" placeholders, rendered per
	// call. Three sinks, one vocabulary.
	Headers map[string]string `toml:"headers"`
	Query   map[string]string `toml:"query"`
	Body    map[string]string `toml:"body"`
	// Tools is the rest transport's catalogue; an mcp connector leaves it empty.
	Tools []extToolConfig `toml:"tool"`
}
```

Proposed, in `resreg/resources/connectors.go`:

```go
type ConnectorsRow struct {
	Name      string            `db:"name"         yaml:"name"         json:"name"`
	Transport string            `db:"transport"    yaml:"transport"    json:"transport"` // mcp | rest
	URL       string            `db:"url"          yaml:"url"          json:"url"`
	Secrets   []string          `db:"secrets,json" yaml:"secrets,omitempty" json:"secrets,omitempty"`
	Headers   map[string]string `db:"headers,json" yaml:"headers,omitempty" json:"headers,omitempty"`
	Query     map[string]string `db:"query,json"   yaml:"query,omitempty"   json:"query,omitempty"`
	Body      map[string]string `db:"body,json"    yaml:"body,omitempty"    json:"body,omitempty"`
	Tools     []ConnectorTool   `db:"tools,json"   yaml:"tools,omitempty"   json:"tools,omitempty"`
	CreatedAt string            `db:"created_at"   yaml:"created_at,omitempty" json:"created_at,omitempty"`
	CreatedBy string            `db:"created_by"   yaml:"created_by,omitempty" json:"created_by,omitempty"`
}
```

`Name` is the key and the tool prefix. A row holds header templates such as
`Bearer {secret:GITHUB_TOKEN}` and the names of broker keys, never a value,
so `arizuko dump`, `get` and `apply` carry it as an ordinary config row. The
JSON columns follow `InstalledPackagesRow`
(`resreg/resources/installed_packages.go:21-22`).

## Only an instance admin writes a connector

A connector row decides where a folder's credential goes. A folder that
could write one could point its own `GITHUB_TOKEN` at a host it chose. So
create, update and delete authorize against the target `**`, and only a
grant that covers the whole instance passes. List and get follow the default
gate. On the agent socket no role holds `mcp:connectors_create`; an operator
grants it by hand.

`arizuko package add` runs as the operator (`EXTENDING.md:296-310`), so a
package's connector row is an operator write, and `package rm` withdraws it
with the package's other owned rows (`EXTENDING.md:312-321`). A package still
cannot declare `acl` rows, so installing a connector grants no folder its
tools; the operator grants `mcp:<connector>_<tool>` as today.

## Rows are read when a turn starts

```go
// routd/cmd/routd/main.go:279-294 — current
	if conns, cerr := routd.LoadConnectors(dataDir); cerr != nil {
		slog.Error("connectors: load failed", "err", cerr)
		os.Exit(1)
	} else if len(conns) > 0 {
		srv.SetConnectors(conns)
		slog.Info("connectors loaded", "connectors", len(conns))
	}
	// ...
	if extTools, eerr := routd.LoadExtProviders(ctx, dataDir); eerr != nil {
		slog.Error("ext providers: load failed", "err", eerr)
		os.Exit(1)
	} else if len(extTools) > 0 {
		srv.SetExtTools(extTools)
	}
```

```go
// routd/mcp.go:632-633 — current
		Connectors: s.connectors,
		ExtTools:   s.extTools,
```

Proposed: the boot block goes, and the two fields are filled from one read
of the `connectors` rows when routd builds the turn's deps. A row written
now applies from each folder's next turn; a running turn keeps the list it
started with, the rule `network_rules` already states
(`resreg/resources/network_rules.go:44`).

**Why the file goes and is not kept beside the rows.** Two sources for one
definition is the drift `CLAUDE.md` § "One declaration, many readers" names,
and the file's one property, a fixed allowlist, is kept by the `**` gate.
The caveat: a bad definition used to stop routd at boot, where the operator
saw it. After this spec the write refuses it with a 400, before it is
stored, which the operator sees sooner.

**Why not a gateway for outside MCP clients.** Docker MCP Gateway and IBM
ContextForge already front many MCP servers behind one authenticated
endpoint. arizuko's connectors exist so an agent turn reaches a tool with a
folder's credential and a grant, which those gateways do not model.

## Acceptance

1. `go test ./routd/ -run Connectors` creates an `mcp` row and a `rest`
   row over REST, and the next turn's socket lists `<name>_<tool>` for each.
   Deleting the row removes the tools from the following turn.
2. A row with an `http://` URL to a public host, a `rest` row with no tools
   and a `transport: stdio` row each answer 400, and the store holds none.
3. A caller whose grant covers only `atlas/**` gets 403 on create.
4. `arizuko package add` of a test package with a `connectors:` row creates
   the row; `package rm` removes it.
5. `arizuko get connectors` piped to `arizuko apply` is a no-op.
6. `git grep -n connectors.toml -- ':!BUGS.md' ':!CHANGELOG.md' ':!specs'`
   returns nothing.

## Estimate

Three to five days: the resource and its gate, the per-turn read, the
removal of the file loader, the dashd page, the github package row, the
docs (`EXTENDING.md`, `SECURITY.md`, `ipc/README.md`, `gitd/README.md`,
`routd/README.md`, `compose/README.md`, the web reference pages) and the
tests above.

## Open questions

1. **The built-in REST providers.** `routd/extproviders/*.toml`
   (cloudflare, gandi, namecheap, porkbun) stay embedded after this spec, so
   they remain the one connector definition that is not a row. Make them rows
   of the `core` package instead, so every connector is a row and the TOML
   decoder leaves routd? **Recommendation: not in this spec.** They ship with
   the release, never change at run time, and their move is a separate
   change with its own test of the shadow rule.
