# cmd/arizuko

cmd/arizuko builds the `arizuko` binary, the command line of the operator. It creates an instance and generates its compose file. It also administers groups, grants, secrets, routes, packages and cold-tier config.

## Where the CLI runs

The CLI runs on the host of the instance. Every command except `talk` and `probe` takes `-i/--instance NAME` anywhere before `--`; without it the command uses the configured default. `-h/--help` after a command prints its usage to stdout and exits 0; `arizuko -h` prints the usage of all commands. `instanceDir` resolves the data directory `/srv/data/arizuko_<name>`, or `$ARIZUKO_DATA_DIR/arizuko_<name>`, or `$PREFIX/data/arizuko_<name>`. It then loads the `.env` of the instance into its own environment. A command that reads or writes rows opens the store of the owner directly through `DYNAMODB_URL`. So the store server must run, and the owner daemon must have booted once. Most commands call no daemon. These commands need more:

- `run`, `pair` and `status` call `docker compose`.
- `apply` of a dump tar claims the run slot of each folder at runed, unless you pass `--stopped`.
- `ant` runs as root and calls routd.

## Commands

The binary is `cmd/arizuko/main.go`, and the argument grammar of each command is in its source file.

Instance:

- `arizuko create [-i NAME] [--product|-p <source>]` seeds the data directory and writes its `.env` from its own key set: `ASSISTANT_NAME`, `API_PORT`, a generated `AUTH_SECRET` and `SECRETS_KEY`, and `ARIZUKO_DEFAULT_PRODUCT`. It does not read `template/env.example`, which is the reference of the operator for the other variables. `create` writes files without contacting the external store. Configure `DYNAMODB_URL`, `STORE_CA` and `AWS_REGION`, then run `store enroll` as the instance owner. Boot the owners before the first package operation; [INSTALL.md](../../INSTALL.md) gives the sequence. `-p/--product` takes a package source, as `package add` does, reads its `arizuko.yml`, declares the package name as `ARIZUKO_DEFAULT_PRODUCT` and prints its `env` list and the `arizuko package add -g main <source>` that selects it. It copies no workspace file. At its first boot routd writes the `main` group row with that product name: `routd.Open` calls `folders.SeedDefaultGroup` for this.
- `arizuko generate [-i NAME]` requires a valid external HTTPS URL, PEM CA, explicit region and complete installed-daemon/operator key pairs before runtime output. It writes `docker-compose.yml` and the compose-managed block of `.env`. It reads each installed fragment as `package sync` wrote it and its manifest from `<data_dir>/packages/<name>/arizuko.yml`. It also syncs the release's proxyd routes into `proxyd_routes` and deletes the rows it wrote for `/panel/`, `/x/` and `/static/`, paths outside the release's route set; it recognises them by owner `arizuko`, so an operator's row on such a path stays. See the "Packages" section of `compose/README.md`.
- `arizuko run [-i NAME]` requires enrollment, runs `generate`, then `docker compose up --remove-orphans --no-color`.
- `arizuko rm -i NAME` removes an instance after its systemd unit stops. It removes its Compose project, store account and data directory.
- `arizuko status [-i NAME]` shows the compose services and the channels that the router reports. It fails when the router answers the channel read with a non-200 status.
- `arizuko pair [-i NAME] <service> [-- container args...]` runs `docker compose run --rm <service>`. Container arguments follow `--`.
- `arizuko proxy-config [-i NAME] [--listen :8080] [--forward-auth <host:port>]` renders the live route table as a Caddyfile. Without `--forward-auth`, every authenticated route renders as a 503 and never as an open hop.
- `arizuko probe <base-url> [--token|-t T] [--foreign-folder F]` checks a deployed component against the component environment. `ARCHITECTURE.md` section "Decided, and why" describes that environment. Go tests read the source, and this command reads the instance. A daemon can pass every test and still ship with `openapi.json` behind auth, or with a gate unwired. The command detects paths that the document advertises and the mux does not serve, and never the reverse. proxyd answers every path from a `/` catch-all, so "it responded" never proves that a resource is mounted there.

Groups and access:

The CLI has no verb for a group's backend, model and effort. They are one
`harness` document in the group's settings: write it on the dashboard settings
page or with `PATCH /v1/groups/{folder}`, and `apply` of a rows file carries it
in `config`. A group without one uses the instance defaults in `.env`. End
active runs before changing a backend.

- `arizuko group [-i NAME] list | add <jid> <folder> [-p|--product <source>] | rm <folder> | grant | ungrant | grants | rename`. `add` creates the group with its default tasks and a git repository in its directory, and also writes the first route for the JID. A folder that already exists keeps its row and gets the route only. With `-p`, `add` reads the `arizuko.yml` of the package source and writes one `installed_packages` selection row for the folder with that source. The files arrive on the next `arizuko package sync`. A Discord guild channel gets a `verb=mention` rule and a catch-all `?observe` rule, so that messages without a mention only add context.
- `arizuko chat [-i NAME] thread-replies <jid> [on|off|default]` reads or changes the chat's thread reply setting. Reset enables threads for group chats and disables them for direct messages.
- `arizuko group [-i NAME] rm [-f|--force] <folder>` removes the group and every group under it, then stops the live run of each removed folder at runed (`POST /v1/runs/stop`). After every stop succeeds, it deletes their `groups/`, `web/pub/` and `web/priv/` directories and prints each deleted path. It refuses invalid paths and symlinks that escape these roots before it removes any row or file. It reads `RUNED_URL` (default `http://runed:8080`) and `RUNED_TOKEN` from the instance `.env`, as `apply` of a dump does, and probes `GET /health` before it removes anything. When runed is unreachable, the command removes nothing and exits non-zero. `-f` removes the rows and directories without stopping any run, and without contacting runed: use it only when no run is live. This is the only purge: the dashboard delete page removes nothing and shows this command.
- `arizuko group [-i NAME] grant|ungrant <sub> <pattern> [action] [--effect allow|deny] [--params <matcher>]` writes or removes one stored ACL row by its full coordinate. The key includes principal, action, scope, params, predicate and effect. A revoke with different fields addresses a different row. `--effect deny` on `hold:mcp:<tool>` writes a skip-approval rule. `--params` narrows the argument matcher. An omitted action defaults to `admin`, except for the operator shortcut. `<sub> **` selects operator membership only with an omitted action, empty params and predicate, and an allow effect. An explicit `admin` writes a normal ACL row. The CLI uses host authority without `CheckGrant`. `grants` lists stored rows and memberships, without the defaults in `auth/defaults.go`.
- `arizuko gate [-i NAME] list | add | rm | enable | disable` manages the onboarding gates.
- `arizuko invite [-i NAME] create <target_glob> [--max-uses|-n N] [--expires|-e DURATION]`, `invite [-i NAME] list [--issued-by|-b SUB]` and `invite [-i NAME] revoke <ref>` manage invites.
- `arizuko network [-i NAME] allow|deny <folder> <target> | list [<folder>] | resolve <folder>` manages the egress rules of a folder.
- `arizuko budget [-i NAME] set folder|user <name> --daily|-d N` and `show folder|user <name>` set
  and show the daily spend cap in cents, where 0 means uncapped. The caps live in the tables of
  routd. Before each turn's key mint routd pushes both caps to the model gateway, which meters the
  spend and refuses a model call that exceeds either cap. `show` prints the caps and no spend,
  because spend belongs to the gateway and the CLI holds no master key.
- `arizuko usage [-i NAME] [--since|-s YYYY-MM-DD] [--by|-b folder|day]` sums the per-turn usage routd stores: turns, metered turns, input, cache reads and writes, output, cost in cents and codex credits. Cost counts unmetered turns only, because a metered turn's cost is the gateway's number. Credits are each turn's balance drop on the codex account, so turns that overlap count the same spend more than once.

Secrets and tokens:

- `arizuko secret [-i NAME] set <folder> KEY --value|-v V | list <folder> | delete <folder> KEY | seal-legacy [--dry-run]` manages folder-scoped secrets. `list` prints key names and creation times, never values. Shell access also needs an explicit grant, see [Secret injection](../../SECURITY.md#secret-injection). `seal-legacy` encrypts every row that is still unsealed, in place. Rehearse it with `--dry-run`, because it rewrites the attribute that every credential lives in.
- `arizuko store [-i NAME] enroll [SNAPSHOT]` gives the instance its identity on a store server. It makes the account `arizuko_<NAME>`. For every row of `StoreReach` that needs a key, also a daemon that is not installed, it makes the IAM user, puts the policy `tables`, mints one access key and writes it to `env/<daemon>.env` with mode `0600` (`env/operator.env` and the user `operator` for `cmd/arizuko`). It uses the management API of ExtendDB, signed in as `admin` with `EXTENDDB_PASSWORD`, at the `DYNAMODB_URL` of the host view: `.env` with `env/operator.env` over it. It reads `.env` and writes `env/`, so on a deployed instance it runs as root: `sudo --preserve-env=EXTENDDB_PASSWORD`. The output has one line per row: the user, its prefixes, the key id and `kept` or `minted`, then `replaced <key id>` when the file held a key id that no user on the server holds. It prints no account line and never a secret. A second run keeps every valid key and mints nothing. It then retires every user of the account that no row of `StoreReach` enrolls: it deletes the policy `tables` and every access key of that user and prints `<user> - <key id> retired` for each key. The user stays. A daemon that leaves `StoreReach` thus loses its reach on the next run. A file with half a pair, or a key of another account or user, or an inactive key, stops the run before it writes. Each pair goes to its file immediately after the mint, so an interrupted run can leave one key that no file holds; the command does not report it, and `extenddb manage list-access-keys` finds it. With `SNAPSHOT`, the directory that holds the old `.env` and `env/`, it first lists and describes every table of the old account with the operator key of the snapshot, then enrols, then copies every table into the new account with one conditional put per item and prints `<table> <count> equal`. That key needs `ListTables`, `DescribeTable` and `Scan` on every table, which its policy `tables` does not give. The copy never replaces an item, but it puts back an item that was deleted in the new account, so a run with `SNAPSHOT` is safe to repeat only until the instance writes to the new account. It stops before any write on a table with an index or a stream, and on a table whose prefix no row owns. It exits non-zero when a count is not equal. `INSTALL.md` § Move an instance onto the shared store server gives the procedure.
- `arizuko user-secret [-i NAME] set <user_sub> KEY --value|-v V | list <user_sub> | delete <user_sub> KEY` manages user-scoped secrets.
- `arizuko token [-i NAME] issue chat <folder> [<suffix>] [--context|-c TEXT]` and `issue webhook <folder> <label> [<suffix>] [--context|-c TEXT]` mint capability URLs. `token <instance> list <folder>` lists `route_tokens`. `token <instance> revoke <jid> [<owner_folder>]` revokes one.
- `arizuko token [-i NAME] issue bearer <folder> --scope|-s s1,s2 [--ttl 1h] [--sub SUB] [--aud AUD]` mints an ES256 access JWT for a folder, signed with the active key of authd. A token minted with `--aud` is refused by every arizuko daemon and is meant for the named receiver. The command reads the key from the `signing_keys` of authd and is for operators only. Example: `--scope messages:write,messages:read` serves the inject and inspect steps of anteval.
- `arizuko github [-i NAME] add <repo|org|app> <name> <folder> | list [<folder>] | rm <kind>/<name> <folder>` manages `github_sources`, the webhook sources of gitd. `add` prints the delivery URL and the secret once, and it seeds the route rows that deliver the events of the source to `<folder>`.
- `arizuko gdrive [-i NAME] add <file_id> <folder> | list [<folder>] | rm <file_id>` manages `gdrive_files`, the bindings of googd. `add` binds one Drive file and seeds the route rows that deliver its comments to `<folder>`. Share the file with the service account of googd first.

Routing and packages:

- `arizuko task run [-i NAME] <task-id>` schedules an active task for the next routd tick without a token.
- `arizuko route [-i NAME] list | add <match> <target> [--seq N] | rm <id>` manages the message-routing table. Writes go through the audited `AddRoute` and `DeleteRoute`, so the route and its audit row commit together. `AsCLI` attributes the row to the invoking operator, because the CLI has no `X-User-*` header to learn a sub from.
- `arizuko package [-i NAME] add [-g|--group <folder>] [-f|--force] <source>` installs one package and records its selection in the `installed_packages` resource. The source is `github.com/<owner>/<repo>[/<dir>][@<ref>]`, an absolute path, a `.tgz`, or the name of a service package this release ships (`teled`). Without `-g` the selection covers the whole instance. With `-g` it covers that group only.
- `arizuko package [-i NAME] rm [-g|--group <folder>] <name>` withdraws one selection with its rows and services. It deletes the package's `services/*.yml` and regenerates `docker-compose.yml`, so it is the way to remove a service fragment; never delete one by hand. The generated `include:` marks each fragment `required: false`, so a fragment deleted by hand does not stop `docker compose down` or `up`. The `core` package cannot be withdrawn.
- `arizuko package [-i NAME] sync` installs every selected package again from its source, writes the `group/` payload of each group, prints one line for each override, and generates compose. `sync` takes neither `-g` nor a source.
- `-f/--force` replaces only a destination that no package owns: a service file or a `group/` file that exists and that no package installed. Without `-f`, the command stops and names the file.
- The order is core first, then the order of `add`. A later package overrides an earlier one on the same skill, hook, `bin/` or `group/` path. To move a package later, run `rm` and then `add`. `arizuko.yml` in a package source only defines that package; it never selects one. The group `arizuko.yml` files are not read. [EXTENDING.md](../../EXTENDING.md#installing-packages) defines source layout, native assets, order and `group/` files.

Config and backup:

- `arizuko dump [-i NAME] [file] [--quiesced]` makes a full dump of the instance in one tar: the config documents, secret values, message history, pending onboarding admissions and every `groups/<folder>/` tree. A failed write to stdout exits 1 without the export report.
- `arizuko apply [-i NAME] <dump.tar> [--force|-f] [--stopped]` restores a full dump. It claims the run slot of each folder at runed before it touches the tree of that folder, so an unreachable runed is fatal. `--stopped` asserts instead that the instance is down. The credential-bearing documents `route_tokens`, `invites` and `onboarding` restore only with `--force`, onto a target that is proven empty.
- `arizuko apply [-i NAME] <rows.yml>` writes only the rows in the file, in the document format of `routd.yaml` and `onbod.yaml` in a dump. A row in the file replaces the whole stored row with the same key. A row the file does not name stays, and a resource the file does not mention stays. The command never deletes a row. The checksum in the file is not used. `--force` and `--stopped` apply to a dump only. Use `get` to read the full row first.
- `arizuko plan [-i NAME] <rows.yml>` shows what `apply` of the same file would add or change, without a write. It also reports the missing-group refusal.
- `arizuko get [-i NAME] <resource>` emits the live rows of one resource as a YAML fragment, which `apply` takes as a rows file and which round-trips to a no-op. `get turn_control` is computed from the routd store: the breaker and the turns waiting for a retry. It is read-only, and `apply` and `plan` refuse it.

Talking to an agent:

- `arizuko send [-i NAME] <folder> [<message>] [--wait|-w | --stream|-S] [--stdin] [--from <sender>] [--topic|-T <topic>] [--token|-t <raw>]` injects a message into the queue of a folder. The topic keeps the conversation continuous. The default is operator-direct injection: it needs no chat token and posts the inbound to routd's `POST /v1/messages` on `web:<folder>` at `localhost:API_PORT`, with a `messages:write` bearer signed by authd's key, as `token issue bearer` mints. routd stores the row and runs the agent, and `--wait` or `--stream` prints its reply. With `--token` or `ARIZUKO_CHAT_TOKEN` set, the command posts to the public `/chat/<token>` endpoint as a caller who is not an operator.
- `arizuko talk [@name] [-g|--group <folder>] [--thread <name>] [--prompt [text]] [--url U] [-t|--token T]` holds a conversation with the agent from a terminal. It takes no instance argument and opens no store. It posts to `<url>/mcp` (`list_groups` and `send`) and reads the round from `<url>/me/chats/<folder>/<thread>/sse`, both through the public proxyd URL, so it runs from a second machine. The config is `~/.config/arizuko/talk.toml`, and the command refuses it unless the mode is `0600`. At the top level, `url`, `token` and the optional `group` are the one chat, and a `[work]` section is `@work`. The precedence is the flag, then `@name`, then the top level, then `ARIZUKO_CHAT_URL` with `ARIZUKO_CHAT_TOKEN`, then an error that prints the file to write. `/quit` and `/exit` end the REPL; `--prompt` runs one turn, with the prompt inline or on stdin, sends the text literally, and is one iteration of the REPL loop and never a second send path. `--thread` defaults to the fixed literal `talk`. `-t` is the token in `talk`, as in `send` and `probe`. The token is an authd bearer and not a route token: a route token pins one JID and carries no identity, so `list_groups` could not list the destinations. proxyd stamps the identity of the bearer, and the folder grant decides the destination.
- `sudo arizuko ant [-i NAME] <folder> [--topic|-T <topic>] [--harness <claude|codex|pi>]` opens the folder's harness in its terminal UI, inside the gVisor sandbox a chat turn gets, with cwd `/home/node`, resumed on the topic's stored session. The default topic is the main topic. A topic with no stored session is refused: one `arizuko send` creates it. `--harness` opens a fresh session of that harness and leaves the topic's session alone. While the UI is open, the folder runs no turn. A chat message of the attached topic waits in routd; one of another topic of the folder is refused as busy and spends its retry budget. The UI has no arizuko tools. stdin must be a terminal. The command posts to routd's `POST /v1/interactive_runs` with a `runs:run` bearer for `user:cli`, signed by authd's key. It exits 0 when the run ends `ok`, else 1 with runed's error or routd's refusal. [ARCHITECTURE.md](../../ARCHITECTURE.md#a-terminal-session-runs-in-a-turns-sandbox-and-holds-the-folder) draws the flow.

**`send` and `talk` are two ways to reach an agent, and they are not interchangeable.**

- `send` is operator-direct injection. It opens the store of the instance and writes the inbound row itself. It needs the data directory, runs on the host, and uses the own authority of the operator.
- `talk` is a thin token client with no store. It uses two HTTP surfaces and an authd bearer, and it is the only one of the two that works from a machine that is not the host.

### Rows files and the dump

- **The store holds live rows.** `arizuko package add`, `rm` and `sync` change the package selection in `installed_packages`. `get` reads live rows; `apply` of a rows file changes the rows it names; `plan` previews that apply without writing. Package membership and owned keys remain visible through the `installed_packages` resource.
- **The dump is one tar.** It holds `archive.yaml` (`format_version` and the `consistency` stamp, `live` or `quiesced`), `routd.yaml`, `onbod.yaml`, `routd.secrets.yaml`, `routd.messages.jl` and `groups.tar`. `routd.secrets.yaml` holds the values of secrets, route tokens, invites and pending onboarding, apart from the other documents so that a rows file never carries one. The stores of authd and runed are not in the dump. `apply` of a dump refuses a `format_version` newer than the binary.
- **A restore reads config before it writes it.** `apply` of a dump holds `routd.yaml` and `onbod.yaml` in memory until the first other entry arrives. It then runs the missing-group check on both and applies them through the same path as `package sync`. When one subsystem fails, the CLI restores the others from their pre-images. A write per document as it streams past would commit `routd` before `onbod.yaml` is read, and neither the check nor the rollback could work.
- **Messages travel whole.** `routd.messages.jl` is the full history, and the import is an idempotent append. No window or flag cuts it, because a partial backup by default would fail the one property a backup has. The format is JSONL, because the row engine loads every row of a resource into memory and a message table has no bound. The dump holds no `chats` rows: routing state and sticky bindings are not history. The import derives the `agent_cursor` of each chat from its newest message, because without it the restored poller would treat all history as unseen. Secret values travel sealed, and `SECRETS_KEY` never travels. The command checks every secret row against the keyring of the target before any write.
- **A restore never scaffolds over a restored folder.** A folder with an entry in `groups.tar` is extracted. `container.SetupGroup` runs only for a folder that has no tar entry and an empty directory, so the defaults never overwrite a restored `PERSONA.md` or skill. A folder whose directory is not empty is skipped unless `--force`.
- **Chat identities travel as written.** The restore rewrites no JID and no folder path, so a restored `chat_jid` stays bound to the channel account of the source instance.

## Dependencies

`store`, `core`, `groupfolder`, `auth`, `routd` for the installed-package record, `resreg`, `container`, `compose`, `audit`, `objstore`, `proxycfg` and `ipc`. The CLI also opens the store layers of authd, runed, emaid and chanlib.

## Files

- `main.go` dispatches the commands and holds `create`, `generate`, `run`, `status`, `pair`, `group`, `gate`, `invite` and `chat thread-replies`.
- `route.go` is the audited CLI for the message-routing table.
- `routes.go` renders `proxy-config`, the Caddyfile.
- `probe.go` runs `probe`, the contract check for a deployed component.
- `flags.go` holds the shared flag parser.
- `apply.go` holds `apply`, `plan`, `get`, the missing-group preflight and the cross-subsystem rollback shared by sync, a rows file and a dump restore.
- `archive.go` holds `dump` and the restore of a dump tar.
- `budget.go` and `network.go` hold the spend caps and the egress rules.
- `sync.go` holds `package add`, `package rm` and `package sync`: one reconcile of every selection in `installed_packages`.
- `packages.go` holds package source, asset, environment and scope helpers used by `package`.
- `products.go` resolves a package source: the name of a service package the binary carries (`template/services/<name>`), `github.com/<owner>/<repo>[/<dir>][@<ref>]` fetched shallow at the ref with `<dir>` as the package root and the commit as the revision, an absolute path, or a `.tgz` archive (absolute path or http(s)). `package sync` resolves the recorded source through the same function. `resreg` owns the shared YAML schema.
- `secret.go` holds `secret` and `user-secret`.
- `ant.go` holds `ant`: the turn socket, the POST and the terminal bridge.
- `send.go` holds `send` and the SSE reader (`openSSE`, `readSSE`, `handleSSEFrame`) that `talk` shares.
- `talk.go` and `talk_config.go` hold the argument grammar of `talk`, its MCP and SSE turn, and the reader for `~/.config/arizuko/talk.toml`.
- `store.go` holds `store enroll`, and `extenddb.go` holds its calls to the management API of ExtendDB.
- `token.go` manages route tokens.
- `github.go` manages the webhook sources of gitd.
- `gdrive.go` manages the file bindings of googd.
- `group_rename.go`, `group_rename_files.go` and `group_rename_rows.go` implement the offline `group rename`.
- `grant_canonical.go` holds the identity reader that the CLI uses where routd would federate to authd.

## Verification limits

Tests cover parsing, package resolution, planning, wire contracts, and stubbed MCP/SSE conversations.
Local documentation checks do not exercise destructive CLI entry points, store enrollment, paid turns, or Docker deployment.
The complete CLI/store suites need Docker and can exceed the default Go test timeout ([BUGS L398](../../BUGS.md)).

## Related docs

- The top-level `README.md`
- `ARCHITECTURE.md`

### Offline group rename

Stop all instance writers, ingress, guests and writable staging mounts. Keep only the database service running. Take a complete database backup and keep the mutable files and keys. A config archive omits runtime state.

```bash
arizuko group -i sloth rename main sloth --map main/main=sloth/discord \
  --inventory /private/rename-inventory.json \
  --endpoint https://127.0.0.1:18444 --dry-run
arizuko group -i sloth rename main sloth --map main/main=sloth/discord \
  --inventory /private/rename-inventory.json \
  --endpoint https://127.0.0.1:18444 --stopped --yes \
  --journal /private/sloth-rename
```

The inventory is a private `0600` JSON document, taken from the complete table catalog of the stopped database. The key `owners` maps each owner to every table, then each partition of a table to its exact item count. Include empty tables as `{}`. This evidence supplies the partition enumeration, and the CLI reads and writes through the object store. The inventory also carries `instance`, `endpoint`, `configured_endpoint`, `ca_sha256` and `key_ids_sha256`, which maps each owner to a credential-ID hash. Hash the decoded `STORE_CA` bytes and each `AWS_ACCESS_KEY_ID` with SHA-256. `configured_endpoint` equals the generated `DYNAMODB_URL`. `endpoint` equals the operator URL that you pass on the command line. Every `env/<owner>.env` must identify the selected instance through `ARIZUKO_INSTANCE`. The credentials come from those files, and no process-environment value overrides them.

The preflight checks table coverage, counts, destination collisions, active records, mounts, sockets and unsupported references. A more specific mapping uses original coordinates. These items keep their bytes: platform JIDs, including `local:` feeds, opaque IDs, ciphertext, cursor positions, historical prose and audit evidence. Directories merge only without leaf collisions, and unrelated destination files remain intact. Workspace files move with their directory. The CLI updates symlink targets, operational web URLs, absolute workspace paths and declared agent settings. It refuses unclassified folder settings. Unqualified route `room` operands keep the platform room names, and only explicit `platform=web` or `platform=hook` room operands move. Hook JIDs and explicit hook rooms keep their source labels. Coordinate operands in ACL Params and Predicate require exact values. Globs fail the preflight, including on ACL rows that do not change. When a token JID changes, the preflight compares its parsed folder with its recorded target. If the target is set and differs, the preflight rejects the ambiguous alias.

Execution creates a private `0700` journal outside the instance directory. `plan.json` holds the complete before and after item images, package selections and changed file bytes. `progress.jl` records the durable batch boundaries. Work across owners is not one transaction. If execution stops, keep the instance fenced and repeat the exact command with `--resume` or `--rollback`. Keep the inventory and the original mapping unchanged. Rollback refuses drift. Verify routing, permissions, feeds, secrets, sessions and files before you restart. A signed JWT claim needs a fresh login if the claim carries an old folder.

Rename moves package membership with each registered folder's rows. Package
payloads stay under their shared names. Dry run writes nothing. Group deletion
purges membership rows with the group; installed payload directories remain.

## Daemon settings

`arizuko config [-i instance] list [service]` shows the available settings.
Use `get <service> <KEY>`, `set <service> <KEY> [VALUE]` and
`unset <service> <KEY>` after the same command prefix. The store must run.
A secret comes from stdin and the CLI shows only whether it is set. EOF
without a value stores an empty secret and masks the `.env` value. Unset
removes the override and restores the fallback. The daemon applies saved
values at startup and restarts when its saved revision changes.

## Environment and process state

```text
operator ──► arizuko ──► instance .env and env/operator.env
                 │
                 ├──► owner-prefixed store rows and local instance files
                 ├──► Docker compose for lifecycle commands
                 └──► daemon HTTP or MCP/SSE for remote commands
```

| Variable                                     | Default                           | Meaning                                                                             |
| -------------------------------------------- | --------------------------------- | ----------------------------------------------------------------------------------- |
| `DATA_DIR`                                   | unset                             | Direct instance directory when no instance name is supplied.                        |
| `ARIZUKO_INSTANCE`                           | unset                             | Default instance selection when DATA_DIR is absent.                                 |
| `FLAVOR`                                     | unset                             | Fallback default instance selection.                                                |
| `ARIZUKO_DATA_DIR`                           | `/srv/data`                       | Parent of arizuko_<instance>; takes priority over PREFIX.                           |
| `PREFIX`                                     | unset                             | Alternative parent is PREFIX/data.                                                  |
| `USER`                                       | process user                      | CLI audit actor and attribution on direct store writes.                             |
| `XDG_CONFIG_HOME`                            | HOME/.config                      | Parent of arizuko/talk.toml.                                                        |
| `ARIZUKO_CHAT_URL`                           | unset                             | talk fallback public instance URL.                                                  |
| `ARIZUKO_CHAT_TOKEN`                         | unset                             | talk fallback bearer or send route token; these commands use different token types. |
| `ARIZUKO_CHAT_GROUP`                         | unset                             | talk fallback folder selection.                                                     |
| `EXTENDDB_PASSWORD`                          | required for enrollment           | Store management admin password; never written to generated daemon env.             |
| `DYNAMODB_URL`                               | required for store commands       | Instance store endpoint.                                                            |
| `AWS_REGION`                                 | driver default us-east-1          | Store signing region; generate requires an explicit region.                         |
| `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` | required                          | Operator store identity from env/operator.env.                                      |
| `STORE_CA`                                   | unset in driver                   | Base64 PEM trust; generate validates external store configuration.                  |
| `SECRETS_KEY`                                | required for secret writes/import | Instance keyring; first key seals, remaining keys decrypt.                          |
| `RUNED_URL`, `RUNED_TOKEN`                   | http://runed:8080, empty          | Instance-file settings used by stop/hold operations.                                |
| `WEB_HOST`, `AUTH_BASE_URL`                  | unset                             | Instance-file origins for public URLs and login links.                              |

The CLI also parses command-specific instance configuration through core, compose, and package manifests.
[core/config.go](../../core/config.go) and [compose](../../compose/README.md) declare those deployment inputs.
The process loads `.env`, then overlays `env/operator.env`. Do not switch instances within one process ([BUGS L50](../../BUGS.md)).
`StoreReach["cmd/arizuko"]` grants authd, onbod, and routd reach. Offline archive and rename paths can open explicitly selected owner handles.
Authd keys are sensitive operator reads; ordinary runtime daemons do not receive the operator store key.
The CLI owns no HTTP server, resreg resource, health/metrics endpoint, or persistent queue.
It uses the owners' shared schema and handlers. It writes CLI audit events to the selected owner's audit log.

## Waiting and failure behavior

Direct `send --wait` reads replies every 1 s, waits up to 120 s for the first reply, and stops after 15 s of quiet. Progress status rows print but neither count as the first reply nor restart the quiet timer.
Route-token `send --wait` and `--stream` use the same replaying SSE stream with no total body deadline. The send POST uses 30 s; talk MCP calls use 60 s.
`probe` uses a 10 s client timeout.
A successful direct inject means queued input, not proof that runed started or that an answer reached a platform.
Store failure returns a nonzero status; no local fallback database holds the write.
Remote HTTP refusal or SSE failure reports the daemon error to the terminal.
Interrupted file/store reconciliation can leave partial state; rerun only according to that command's atomicity and conflict rules.
Grep the terminal for `Failed: inject`, `Failed: poll`, `round failed`, and the failing command's named path.
The CLI has no daemon poll loop or automatic restart policy.

Sources: [dispatch and paths](main.go), [instance arguments](instance_args.go), [send timers](send.go),
[talk config](talk_config.go), [store enrollment](extenddb.go),
[owner reach](../../store/schema/owner_reach.go).
