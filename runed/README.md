# runed

runed implements the execution plane of an arizuko instance, and routd calls it over REST to run each turn. It admits a turn from routd, starts one gVisor sandbox, and ends it at the run deadline.

## What runed does

runed carries the opaque group harness document as `ARIZUKO_HARNESS`.
`RunRequest.Harness` carries raw JSON through the HTTP encoder into `Turn.Env`;
runed emits its compacted text without interpreting fields. Absence omits the
env key. Compose sends the instance defaults to runed, and `Config.AgentEnv`
maps `ARIZUKO_DEFAULT_MODEL` and `ARIZUKO_DEFAULT_EFFORT` to
`ARIZUKO_MODEL` and `ARIZUKO_EFFORT`. [ant](../ant/README.md#the-harness) owns
selection and validation. Settings affect the next run. Before switching backends, end
active runs and use `/new` on affected topics.

Model API keys use the env-profile policy. Direct mode also stages the
operator's `HOST_CODEX_DIR` login for each turn, without a capability
grant: `config.toml` read-only, `auth.json` as a writable per-turn copy that
replaces the operator's file when the turn ends and holds a newer, usable login.
Gateway mode withholds both real model keys and the host login.
Backend selection confers no network access; configure egress separately.

runed never appends a message, because routd is the only appender. runed never signs or brokers a token. routd hosts each turn's MCP socket and checks the host UID of its peer. runed uses one private Docker attach and an unprivileged relay that holds the pinned routd socket. The section "The peer credential" describes the bridge.

runed does these jobs:

- It serves `POST /v1/runs`, the contract between routd and runed: claim, spawn, return.
- It serves `POST /v1/holds`. A hold claims the run slot of a folder for an external job that needs the folder alone. Examples are a filesystem restore, a vacuum and a migration. No agent turn starts in that folder until the hold ends.
- It runs the lifecycle of each sandbox: one Docker container on the `runsc` runtime, its staged mounts and its egress relay. A kill stops the container and reaps its record. The section "The sandbox's turn, step by step" describes the steps.
- It enforces `RUNED_RUN_TIMEOUT` per run. An hourly timer deletes only expiry keys older than seven days. Create and teardown maintain expiry and live pointers atomically. Startup migrates these pointers once before orphan recovery.
- On SIGTERM it stops accepting `POST /v1/runs` and drains the running handlers for `RUNED_SHUTDOWN_GRACE`. The run context is the context of the request, so when routd drops the request, runed stops the sandbox. A deploy that stops routd therefore ends the turn, and routd feeds the batch again: a turn is delivered at least once across a deploy. A sandbox cannot outlive routd, because the MCP socket of the turn lives in the routd process. Disk records support startup reaping.

## Entities runed owns

A live run of the same folder and topic, or a live hold or interactive run of
the folder, returns `busy=true`; routd retains the batch for refeed after the active run ends, then
dispatches it with its own turn identity. Two topics of one folder run at once.

The `runed` owner is separate from routd. It owns `spawns`, `session_log` and `audit_log`. These tables hold runtime state that has no home in routd. They are not configuration that a manifest addresses, so `/openapi.json` exposes only the read path of `audit`.

Each table is an objstore entity, declared beside the code that reads it: `runed/runstore` for the first two and `audit` for the third. The driver that the opener holds creates the tables, so a second engine is a second driver and no handler changes. The `runed` package holds no SQL statement, and `runstore` holds none either.

The file of each entity states its own coordinate and what that choice costs.

- `spawns` takes one partition and the run id as sort key. Six operations address a spawn by run id with no folder in hand, and three of them are guarded transitions.
- `session_log` takes the folder and a time key, because every read asks for the n newest rows of one folder and nothing sweeps the table.

| Entity        | Coordinate                                                          | Attributes                                                                             |
| ------------- | ------------------------------------------------------------------- | -------------------------------------------------------------------------------------- |
| `spawns`      | one constant partition, then the run id                             | folder, topic, `session_id`, kind, state, outcome, created, started and ended instants |
| `session_log` | the folder, then the start instant at `core.TS` width plus a suffix | `session_id`, ended instant, result, error, message count                              |

## Endpoints

The binary is `runed/cmd/runed/main.go`. It listens on `LISTEN_ADDR`, default `:8080`. The routes are in `server.go`, and the scope in brackets is the one that the route requires.

- `POST /v1/runs` starts an agent run [`service:routd` with `runs:run`].
- `POST /v1/holds` claims the run slot of a folder and returns the handle at once [`runs:run`]. `DELETE /v1/runs/{run_id}` releases it.
- `POST /v1/runs/stop` is the operator kill by folder: every live run of the folder, or with `turn_id` only that turn's run [`runs:kill`].
- `GET /v1/runs/{run_id}` returns the status of a run. `DELETE /v1/runs/{run_id}` kills it [`runs:kill`].
- `POST /v1/logins` runs one vendor CLI's sign-in and streams its events as NDJSON: `started` with the id, `challenge` with the link and perhaps a code, then `done` with the credential or `failed` [`service:dashd` with `logins:run`]. It ends after 15 minutes or when the caller drops the request. `POST /v1/logins/{id}/code` hands the CLI the code that the person pasted. The guest is `ant-login` (`ant/src/login.ts`), in a sandbox with the ipc mount alone. A service is one row of `secrets.Logins`, one adapter in `ant/src/login-adapters.ts` and, when its CLI reads a file, one row of `loginFiles` (`logins.go`).
- `GET /v1/spawn_sessions/recent` returns the n newest `session_log` rows with all fields [`sessions:read`]. routd uses it as a federation read.
- `GET /v1/audit` returns the `audit_log` of runed [`audit:read`, bound to a folder]. It is the only surface that answers "who killed that run". A kill leaves a `spawns` row that looks like a clean stop, and a busy hold leaves no row. `/dash/audit/` federates this path.
- `GET /dash/runed/` and `POST /dash/runed/kill` are the operator page of runed: active runs with a kill button per folder, and recent spawns. The identity that proxyd stamps for the operator gates them, and a bearer does not.
- `GET /openapi.json` and `GET /health` are public. With `METRICS_ENABLED=true`, `GET /metrics` serves the metrics.

A kill is the one revoke that runed has, because runed mints nothing. `Manager.Kill` (`manager.go`) is idempotent. A kill on a run that already exited answers 200 and changes no row. The state of a killed run is `killed`. It carries no `error` outcome, because a deliberate stop is not a failure.

## Dependencies

- `auth` verifies tokens offline against the authd JWKS.
- `container` reads package assets and holds the egress rules. The other packages are `core`, `groupfolder`, `obs`, `resreg` and `types`.
- At run time runed depends on `authd` for the JWKS. It depends on `routd`, which hosts the per-turn agent MCP socket.

## Configuration

| Variable                                                                                           | Default                     | Meaning                                                                                                           |
| -------------------------------------------------------------------------------------------------- | --------------------------- | ----------------------------------------------------------------------------------------------------------------- |
| `RUNED_SUBSTRATE`                                                                                  | `gvisor`                    | The turn substrate. `gvisor` is the only value; an empty or any other value fails at start.                       |
| `RUNED_GUEST_MEM`                                                                                  | `1G`                        | Memory per sandbox (`512M`, `1G`; a bare number is MiB); host preflight multiplies by concurrency cap.            |
| `RUNED_GUEST_SMP`                                                                                  | `2`                         | CPUs per sandbox.                                                                                                 |
| `RUNED_VM_DIR`                                                                                     | `<project root>/vms`        | Directory of the turn records; they live in its `gvisor/` subdirectory.                                          |
| `LISTEN_ADDR`                                                                                      | `:8080`                     | HTTP listener.                                                                                                    |
| `AUTHD_URL`                                                                                        | unset                       | JWKS source; unset opens local development API and dashboard gates.                                               |
| `RUNED_RUN_TIMEOUT`                                                                                | `40m`                       | Run ceiling; ant checkpoints at half this duration.                                                               |
| `RUNED_SHUTDOWN_GRACE`                                                                             | run timeout                 | Drain time for active HTTP handlers.                                                                              |
| `MAX_CONCURRENT_AGENTS`                                                                            | `5`                         | Live sandbox limit and host memory preflight multiplier.                                                            |
| `DATA_DIR`                                                                                         | working directory           | Instance root; groups, ipc, web, store-path label, and the default of `RUNED_VM_DIR`.                                                |
| `HOST_APP_DIR`                                                                                     | executable directory        | Host source path and asset fallback.                                                                              |
| `HOST_CODEX_DIR`                                                                                   | unset                       | Host Codex login tree staged per turn in direct mode; runed must write it.                                        |
| `MOUNT_ALLOWED_ROOTS`                                                                              | empty                       | CSV roots permitted for extra host mounts.                                                                        |
| `ARIZUKO_DEV`                                                                                      | false                       | Boolean parsed by strconv.ParseBool; enables development mount handling.                                          |
| `ARIZUKO_BACKEND`                                                                                  | unset                       | Instance harness backend default sent to ant.                                                                     |
| `ARIZUKO_DEFAULT_MODEL`                                                                            | unset                       | Instance model default sent as ARIZUKO_MODEL.                                                                     |
| `ARIZUKO_DEFAULT_EFFORT`                                                                           | unset                       | Instance effort default sent as ARIZUKO_EFFORT.                                                                   |
| `MODEL_GATEWAY_URL`                                                                                | unset                       | Gateway base; withholds operator model credentials and host login.                                                |
| `MODEL_GATEWAY_KEY`                                                                                | unset                       | Parsed by shared config; runed supplies the per-turn request key to the sandbox.                                    |
| `ANTHROPIC_API_KEY, CLAUDE_CODE_OAUTH_TOKEN, ANTHROPIC_OAUTH_TOKEN, OPENAI_API_KEY, CODEX_API_KEY` | unset                       | Operator model anchors read by spawnSecrets; triggering-user profile values overlay them.                         |
| `TZ`                                                                                               | `UTC` when unset or invalid | Timezone from core.Timezone.                                                                                      |
| `ASSISTANT_NAME`                                                                                   | `arizuko`                   | Instance display name in the rendered payload.                                                                    |
| `WEB_HOST`                                                                                         | unset                       | Public web origin in agent settings.                                                                              |
| `DYNAMODB_URL`                                                                                     | required                    | Store endpoint.                                                                                                   |
| `AWS_REGION`                                                                                       | `us-east-1`                 | Store signing region.                                                                                             |
| `AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY`                                                         | required                    | Daemon store identity.                                                                                            |
| `STORE_CA`                                                                                         | unset                       | Base64 PEM certificate; unset uses system trust.                                                                  |
| `ARIZUKO_INSTANCE`                                                                                 | unset                       | Audit and observability instance label.                                                                           |
| `LOG_LEVEL`                                                                                        | `info`                      | JSON stderr verbosity, including turn logs.                                                                       |
| `OTEL_EXPORTER_OTLP_ENDPOINT`                                                                      | unset                       | Optional OTLP logs.                                                                                               |
| `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`                                                               | unset                       | Optional OTLP trace export; independent of the log endpoint.                                                      |
| `MAX_CONCURRENT_CONTAINERS`                                                                        | absent                      | Shared config rejects this variable whenever it is present; configure MAX_CONCURRENT_AGENTS for execution limits. |
| `METRICS_ENABLED`                                                                                  | `false`                     | Literal true mounts public GET /metrics.                                                                          |

`core.LoadConfig` also parses the shared instance fields in [core/config.go](../core/config.go).
The table lists runed inputs that affect execution or its process surfaces.

### The turn substrate

gVisor is the only substrate. `RUNED_SUBSTRATE` is `gvisor` or absent. An empty
or any other value fails at start. The `substrate` log line
and `/dash/runed/` report the backend after preflight.

Startup reconciles runed's own Docker labels and records before opening HTTP.
It refuses to start on state it cannot verify. Proven inert files are
reported and do not hold slots.

gVisor runs one Docker container per turn from the loaded `arizuko-ant:latest`
image ID. Runed verifies stock `release-20261012.0` and its sidecars and probes
the selected image, mounts, host ownership, relay and live memory limit.
Writable slots use an ID map. A create as 1000 stays owned by 1000, and a
create as mapped root can leave a file owned by 59999, the host ID the
constant `gvisorScratchUID` reserves.
Runed refuses writable binds without the ID map and destinations below a
persistent writable bind. See the [host requirements](../INSTALL.md#check-the-host-before-you-install).

runed reaps its Docker labels and records. Only runed gets the Docker
socket. The pids limit of a turn is 4096. It counts the host threads of
the sandbox, not the agent's processes: the sentry and gofer use about six
threads per bind mount, so 130 mounts take about 820 (measured 2026-12-11 on
runsc `release-20261012.0`, 4 CPUs). Runed reports sampled Docker cgroup memory as
`sandboxSampledPeakKiB`, not guest RSS. runed logs `booting guest` at the start
of a turn and `guest exited` with `code`, `duration` and `timedOut` at its end;
a launch failure logs `gVisor runtime error` with the same fields instead.

Each sandbox gets `--network none`, no capability, `no-new-privileges`,
`--memory` and `--memory-swap` from `RUNED_GUEST_MEM`, `--cpus` from
`RUNED_GUEST_SMP`, and a pids limit. Startup checks that `RUNED_GUEST_MEM` times
`MAX_CONCURRENT_AGENTS`, plus a reserve for runed and its relays, fits the
memory of the Docker host.

## Health signal

`GET /health` returns 200 once the process is up. It does not test the store, capacity, model, or sandbox prerequisites again.
Inspect a stalled run through `/v1/runs/{run_id}`, its turn log, and its record under `RUNED_VM_DIR`.

## Observability

runed emits these metrics when `METRICS_ENABLED=true`:

- `arizuko_container_spawns_total` counts spawn attempts, by folder and outcome.
- `arizuko_container_active` is a gauge of running sandboxes.
- `arizuko_container_duration_seconds` is the sandbox run time, by folder and outcome.

runed also emits the two HTTP metrics that every daemon emits (`obs/README.md`). Its spans are `container_spawn` and `cross_daemon`.

### Audit trail

runed writes `audit_log` rows into its own tables. Each daemon owns its audit trail, and `turn_id` correlates the trails. runed records two actions, with category `agent` and surface `rest`:

- `run.hold`: `POST /v1/holds` claimed, or was refused, the run slot of a folder.
- `run.kill`: `DELETE /v1/runs/{run_id}` or `POST /v1/runs/stop`.

Both rows name the caller. `actor` is the JWT sub of the bearer, and `actor_sub` is the bare principal. **A turn dispatch writes no audit row.** The `spawns` row already carries kind, state, outcome and timings, and dashd renders it. A row per turn would duplicate it at turn volume. `spawns` never records who asked, and a busy hold or a kill that found nothing live writes no `spawns` row at all. The renderer is in `runed/audit.go`.

## The turn envelope

The run request's `agent` field names the handler. `turnEnv` passes a nonempty
name as `ARIZUKO_AGENT`. The turn launcher (`turn-init`) executes `/usr/local/bin/<name>`;
an absent value selects `/usr/local/bin/ant`, the Bun executable.
The group's `agent` setting selects this name; see
[EXTENDING.md](../EXTENDING.md#swapping-the-agent-harness).
The command gets the same stdin frame, environment, mounts and MCP socket as
ant, whatever its name.

The stdin frame of the sandbox carries model credentials only. They come from two sources. The first is the operator anchors in the host `.env`, the keys of `secrets.EnvProfileKeys`: `ANTHROPIC_API_KEY`, `CLAUDE_CODE_OAUTH_TOKEN`, `ANTHROPIC_OAUTH_TOKEN`, `OPENAI_API_KEY` and `CODEX_API_KEY`. The second is the own rows of the triggering user for the same keys, which let a user bring an own account (`routd.DB.EnvProfileSecrets`). The user rows overlay the anchors.

When `MODEL_GATEWAY_URL` configures a model gateway, `spawnSecrets` withholds those keys from both sources. The sandbox then holds only `MODEL_GATEWAY_KEY`, the virtual key of the gateway. A run that arrives with no `ModelGatewayKey` on such an instance is refused before anything starts, because the sandbox would reach no model and the 401 answers would look like a harness fault. Only a routd that did not mint can send such a run. routd resolves capability credentials for a folder or user through the broker on the host at tool-call time. These credentials enter the sandbox only through an explicit `shell:env:<KEY>` grant.

The agent model and the query timeout travel in the process environment as `ARIZUKO_MODEL` and `ARIZUKO_QUERY_TIMEOUT_MS`. ant reads them at module load in `index.ts` and `claude.ts`. `turnEnv` is the one place that decides the environment, and a key that it omits is silently dead in the sandbox.

### The port carries one rendered turn

routd sends the effective egress allowlist and the group's mounts with each run.

`renderTurn` (`render.go`) is the one renderer. A wire request goes in and one `Turn` comes out: the mount table, the process environment, the stdin frame and the egress allowlist. The substrate delivers those bytes and names, and it reads no grant, persona or session id. A new per-turn fact therefore changes the renderer and never the port.

The port is `Runtime` (`runtime.go`), and it has two methods: `Run` and `Kill`. The run id is `Turn.Handle`. The own state of the substrate hangs off that handle: the Docker container, its staging slots and its record. So `Kill(handle)` finds all of it.

`Turn` is the envelope, and the substrate delivers every field and interprets none:

| Field    | Holds                                                                  |
| -------- | ---------------------------------------------------------------------- |
| `Handle` | The run id. The substrate starts and kills by it.                      |
| `Folder` | The one path the substrate resolves: the `logs/` dir of the turn log.  |
| `Mounts` | The mount table's right-hand side; `Container` is the sandbox path.    |
| `Env`    | The agent's process environment.                                       |
| `Stdin`  | The agent payload, `ContainerInput` in `ant/src/index.ts`.             |
| `Egress` | The proxy allowlist, grants applied.                                   |

The deadline is `ctx`. `Manager.spawn` arms it from `RUNED_RUN_TIMEOUT`, and a
substrate with a timer of its own reads `ctx.Deadline()`. A run that reaches the
deadline returns `RunResult.Terminal`. The substrate adds the proxy variables
(`HTTP_PROXY` and its five companions), because their value is its own address.
A substrate cannot read a grant, a persona or a session id: it holds names, rows
and bytes. A third method on `Runtime`, or a `Turn` field a substrate must
interpret, needs an approved plan first.

The renderer also writes the per-turn files that the mounts point at:

- `.claude/settings.json` with the `arizuko` MCP server (`socat STDIO UNIX-CONNECT:/run/ipc/gated.sock`, in `settings.go`)
- the gateway caps file
- the context layers that `preparePayload` puts before the prompt: the episodes, the newest 14 diary entries, `work.md`, the `<user>` pointer, `PERSONA.md` and `SYSTEM.md`

routd supplies selected package names from system and exact-folder DB rows.
The renderer reads their installed directories; runed opens no package database.
Core is required. Package selection is an input to the renderer, outside the
`Runtime.Run` / `Kill` port. Startup and turns run no package build commands.

### Admission is claim or reject

`Manager.Run` (`manager.go`) answers in one of two ways and keeps no queue. A second queue inside runed would drift from the queue of routd, which already holds the batch.

| Folder state                                  | Answer                                     | routd then                                  |
| --------------------------------------------- | ------------------------------------------ | ------------------------------------------- |
| a live spawn row of the same topic, a hold or an interactive run | `busy`                                     | re-feeds the batch later, no cursor advance |
| cap `MAX_CONCURRENT_AGENTS` full              | `busy`                                     | the same                                    |
| topic idle, under the cap                     | a `spawns` row in `queued`, then the sandbox | waits for the outcome                       |

- Admission uses store records; per-sandbox Docker and staging state lives in records on disk. Every admission decision reads live spawn pointers under one mutex for check and claim. A map in memory would lie after a restart: a folder would stay wedged, or the cap would reset. At boot, `ExpireOrphans` ends every row that a dead runed left live, as `exited` with outcome `error` and never `killed`, and first closes that spawn's open session history rows with result `error` (`runstore/spawns.go`). When the store refuses the write that ends a returned run, runed keeps it in memory and each admission retries it; until the store accepts it, that row holds no folder and counts against no cap.
- `StartSpawn` takes the claim with a condition on `state='queued'`. When a `DELETE` kills the run, the run request returns its ID without an outcome or a busy signal, whether the runtime started or not. A `killed` row makes the folder read free, so a launch without this guard would put two sandboxes on one mount.
- routd owns session lineage. It mints the id and sends it on the request. runed mints an id only for an agent request that carries none, which is an isolated task. `spawns.session_id` is an echo.
- A hold reuses admission and adds no lock. `Manager.Hold` and `Manager.Run` call one `admit`, so a message that arrives during a hold gets `busy` and routd keeps the batch. `RUNED_RUN_TIMEOUT` ends a hold that nobody releases. A hold counts against no `MAX_CONCURRENT_AGENTS` slot, opens no `session_log` row and starts no sandbox.
- An interactive run, a request with `interactive: true`, is the terminal session of `arizuko ant`. It claims the whole folder, as a hold does: runed refuses it while any spawn of the folder is live, and refuses every request for the folder while it is live. It counts against `MAX_CONCURRENT_AGENTS`, runs on the agent executor and gets a rendered frame, as an agent turn does. Unlike an agent turn, it opens no `session_log` row and gets no minted session id. Unlike a hold, it keeps its request context, so the folder frees when the caller goes.
- Readiness is spawn success. There is no `/readyz` probe, because a probe on the spawn path adds a failure mode. `Manager.spawn` arms the one deadline from `RUNED_RUN_TIMEOUT`. The substrate keeps no timer. ant sends one checkpoint note at half the ceiling.

### The sandbox's turn, step by step

`gvisorRuntime.Run` (`gvisor.go`) runs these steps in order. Every step that
creates something saves the turn's record first, so a runed that dies at any
step leaves a record that names what it started.

1. Claim the handle and a launch slot. A handle that is already live, or a cap that is full, fails the turn.
2. Stage every mount into a slot under `<data>/gvisor-slots/<handle>/` (`gvisormounts.go`). The section "Mounts" describes the slots.
3. Pin the turn's MCP socket in the ipc dir, and read the egress rules from `Turn.Egress`.
4. Create the container: the `runsc` runtime, `--network none`, user 1000, all capabilities dropped, `no-new-privileges`, the release image environment plus `Turn.Env`, the staged binds, and a 16 MiB `/run/ipc` tmpfs.
5. Start the relay, an unprivileged child of runed that holds the pinned routd socket and the egress policy. Attach to the container with Docker's attach stream, then start it.
6. `turn-init` (`runed/cmd/turn-init/main.go`) is PID 1 in the container. It serves `/run/ipc/gated.sock` and a loopback HTTP proxy over the attach stream, checks its mounts and sends `ready`.
7. runed sends the `start` frame with the stdin payload. `turn-init` runs ant, or the handler named by `ARIZUKO_AGENT`, as uid 1000 and reports the exit status it reaps.
8. runed samples the Docker cgroup memory while the container lives, waits for the exit, and reaps the container, the relay and the slots.

The turn log is `groups/<folder>/logs/container-<handle>.log`. Its header carries
`sandboxSampledPeakKiB`, the highest sampled Docker cgroup memory, or `unknown` when no sample was taken.

### The peer credential

```
sandbox                                   │ host
ant ──► /run/ipc/gated.sock ──► turn-init │
                                          │ Docker attach stream
                                          ▼
                    relay: unprivileged uid, one pinned socket path
                                          │
                                          ▼
                    routd: ipc/<folder>/t-<hash>/gated.sock, SO_PEERCRED check
```

The relay is the only host process that touches the turn's MCP socket. It dials
one path, the folder socket of that turn, and it accepts no path, handle or
principal from the sandbox. No host Unix socket or file descriptor travels into
the sandbox. The check in routd stays the `SO_PEERCRED` uid check that it runs
on any socket peer.

To reach the tools of folder B, an agent in folder A would need the relay of B,
which no sandbox can name. The attach stream binds one sandbox to one relay.

### Deadline warning and stop

A follow-up for a topic with a live sandbox is refused with `busy`; routd keeps the batch and feeds it again after the run ends. Checkpoint completion and ceiling expiry queue a continuation in routd after the sandbox returns. `RunOutcome.timed_out` identifies a ceiling expiry without changing the Runtime port.

The run deadline marks the turn timed out, then runed signals `turn-init` with
SIGTERM, which forwards it to the agent's process group. After a 5 second grace
runed kills the container. A zero exit during the grace does not clear the
timeout. `DELETE /v1/runs/{run_id}` ends the same way, from the record on disk.

### How a turn ends

| How the sandbox ended                                        | Outcome routd reads                                                                  |
| ------------------------------------------------------------ | ------------------------------------------------------------------------------------ |
| confirmed exit, code 0                                       | `ok`; the reply already went out over MCP                                            |
| confirmed exit, code 78 (`EX_CONFIG`, the agent's own verdict) | `error`, `terminal`                                                                |
| confirmed exit, any other code                               | `error`, retryable                                                                   |
| an exit Docker or the launcher did not confirm               | `error`, retryable: an unconfirmed exit is no result                                 |
| the deadline                                                 | `error`, `terminal`, "Guest timed out"                                               |
| Preparation or control failure                               | `error`, retryable; terminal only for an ended context or an explicit permanent fact |
| no renderer; a gateway and no key                            | `error`, `terminal`                                                                  |

runed decides whether a failure is terminal or retryable. The decision rides `RunOutcome.Terminal`, and its zero value is retryable. routd then skips the retry and shows a short cause from its own list. The raw exit code never leaves runed. If routd classified the prose of runed, it would need a second classification path on a format string. `turn-init` exits 78 itself only for a handler that is invalid, missing or not executable.

### Reaping a turn

The record under `RUNED_VM_DIR/gvisor/` names the container by its Docker labels
(`arizuko.instance` and `arizuko.run`) and its slots. runed keeps no index of
sandboxes in memory. So `Kill`, the teardown of the turn and the boot sweep
after a crash all reap from the same record and the same labels.

1. Stop and remove the container, and end the relay.
2. Unmount the slots, then remove them. A tree that will not go is reported by path and kept for an operator.
3. Delete the turn's `/tmp`, whole, and then the record, only once the container is confirmed gone.

A turn whose container cannot be confirmed gone is quarantined. It holds its
launch slot until a later reap succeeds, and it is never signaled by host pid.

## Mounts

A sandbox sees its files through Docker binds of staged slots. `buildMounts` (`mounts.go`) renders the table below, and `stageMounts` (`gvisormounts.go`) publishes each entry at `<data>/gvisor-slots/<handle>/<n>`, sorted by sandbox path so a parent comes before its children.

<!-- twin:mounts -->

```
┌──────────────────────────────┐
│ host paths, as runed sees    │
│ them: the mount table below  │
└──────────────┬───────────────┘
               │ one slot per entry; a writable slot is an
               │ ID-mapped bind, a read-only slot is a bind
               │ plus an MS_RDONLY remount on the host
               ▼
┌──────────────────────────────┐
│ <data>/gvisor-slots/<handle>/│
│ <n>, pinned by file handle   │
└──────────────┬───────────────┘
               │ Docker bind, one per entry
  host ────────┼────────────────────────────── sandbox
               ▼
┌──────────────────────────────┐
│ the release image's /, a 64m │
│ memory overlay gone at exit, │
│ and the binds on top         │
└──────────────────────────────┘
/run/ipc: a 16m tmpfs, never a bind; /dev/shm: 128m
/tmp: a slot of <data>/gvisor-slots/<handle>/tmp on disk, empty every turn
```

<!-- /twin -->

- **Read-only is enforced on the host.** A read-only entry is a bind plus a remount with `MS_RDONLY`, `MS_NODEV` and `MS_NOSUID`, so every write that the sandbox attempts fails with `EROFS`.
- **Both ends are pinned.** The source and the slot are opened with no symlink on the walk and bound through `/proc/self/fd`, so what was checked is what is mounted: a link that an agent plants in its home cannot send a bind to another tenant's tree. A nested bind is rejected before Docker create.
- **Writable slots use an ID map.** A create as 1000 stays owned by 1000, and a create as mapped root can leave a file owned by 59999. "The turn substrate" describes the constraint.
- **A directory that runed creates inside a group home belongs to the agent.** runed runs as root. `mkSlot` (`mounts.go`) gives a new group home, the Claude and Codex state directories, the `share` of its world and the web slots to the run uid. On startup, `HealWebSlots` gives the root-owned entries in the web folders of the groups to the run uid and logs the counts.
- **Sizes are explicit.** The root overlay is 64m of memory, `/run/ipc` is 16m and `/dev/shm` is 128m. The image ships Chromium, which keeps its renderer buffers in `/dev/shm`; 128m is twice Docker's 64m default, where a heavy page crashes it. The memory cap is `RUNED_GUEST_MEM` for the whole container. A write past a cap fails with `ENOSPC` in the sandbox.
- **`/tmp` is on disk.** `prepareTmp` (`gvisormounts.go`) makes `<handle>/tmp` empty, mode 1777, owned by the run uid, and adds it to the table as one more read-write entry. The reap deletes it whole, and a stale one under the same handle is deleted before the turn starts. The host disk is the only bound on `/tmp`, as it is on `/home/node`.
- **`/run/ipc` is never a bind.** A host socket does not travel into the sandbox. The agent's socket directory is a sandbox tmpfs, and the socket is relayed over the attach stream. "The peer credential" describes the relay.

Every host path is the path that runed itself sees. runed stages the binds in its own mount namespace, so no source passes through `HOST_DATA_DIR`. runed does not read that variable, because it is a compose fact.

| Sandbox path                                      | Host path                                                                           | Mode                             | When                                                |
| ------------------------------------------------- | ----------------------------------------------------------------------------------- | -------------------------------- | --------------------------------------------------- |
| `/home/node`                                      | `<data>/groups/<folder>/`                                                           | RW                               | every turn                                          |
| `/run/arizuko/.claude/projects`                   | `<data>/groups/<folder>/.claude/projects/`                                          | RW                               | every turn: Claude sessions persist                 |
| `/run/arizuko/.codex/sessions`, `/run/arizuko/.codex/archived_sessions` | `<data>/groups/<folder>/.codex/sessions/`, `.../archived_sessions/`     | RW                               | every turn: codex reads its rollouts here to resume |
| `/run/arizuko/.claude/settings.json`              | `<data>/groups/<folder>/.claude/settings.json`                                      | RO                               | every turn                                          |
| `/run/arizuko/.codex/auth.json`, `/run/arizuko/.codex/config.toml` | per-turn copy of `HOST_CODEX_DIR/<file>` in the ipc dir, run uid owns it, 0600/0400 | `auth.json` RW, `config.toml` RO | `HOST_CODEX_DIR` set, no model gateway; `config.toml` is not mounted for an interactive run |
| `/opt/arizuko/ant`                                | `<data>/packages/core/`                                                             | RO                               | every turn                                          |
| `/opt/arizuko/packages/<name>`                    | `<data>/packages/<name>/`                                                           | RO                               | selected package                                    |
| `/run/arizuko/.claude/skills/<name>`              | effective selected skill                                                            | RO                               | no local `.disabled` marker                         |
| `/run/arizuko/.claude/hooks/<name>`               | selected `hooks/<name>`                                                             | RO                               | package supplies it                                 |
| `/usr/local/bin/<name>`                           | selected `bin/<name>`                                                               | RO                               | package supplies it; the sandbox PATH already includes it |
| `/run/arizuko/.claude/CLAUDE.md`                  | combined selected manuals in folder IPC scratch                                     | RO                               | every turn                                          |
| `/etc/codex/config.toml`, `/etc/codex/hooks.json` | selected native hook configuration in folder IPC scratch                            | RO                               | every turn, including an empty hook map             |
| `/var/lib/share`                                  | `<data>/groups/<world>/share/`; `groups/share/` for an elevated turn                | RW                               | every turn                                          |
| `/run/ipc`                                        | none: a sandbox tmpfs                                                               | RW                               | every turn                                          |
| `/tmp`                                            | `<data>/gvisor-slots/<handle>/tmp`, empty at turn start, deleted at the reap        | RW                               | every turn                                          |
| `/var/lib/www/arizuko`                            | `<data>/web/pub/arizuko/`                                                           | RO                               | no `web:publish` grant                              |
| `/var/lib/www`                                    | `<data>/web/pub/`                                                                   | RO                               | `web:publish`                                       |
| `/var/lib/public_html`                            | `<data>/web/pub/<folder>/`, served at `/pub/<folder>/`                              | RW                               | `web:publish`                                       |
| `/var/lib/private_html`                           | `<data>/web/priv/<folder>/`, served at `/priv/<folder>/` behind login               | RW                               | `web:publish`                                       |
| `/var/lib/groups`                                 | `<data>/groups/`                                                                    | RW                               | elevated `/root` turn                               |
| `/mnt/<name>`                                     | an operator extra in the group's `container_config`                                 | RO                               | the path lies under `MOUNT_ALLOWED_ROOTS`           |
| `/app/src`                                        | `HOST_APP_DIR/ant/src`                                                              | RW                               | `ARIZUKO_DEV` set                                   |

The harness mounts sit under `/run/arizuko/.claude` and `/run/arizuko/.codex`,
and the turn environment sets `CLAUDE_CONFIG_DIR` and `CODEX_HOME` to them.
Claude projects and Codex rollouts use the persistent group directories. A
group's own skill directories under `~/.claude/skills` mount beside the selected
ones. Pi reads the staged login at `$CODEX_HOME/auth.json` only when the file is
a mount of its own.

Core, system packages and exact-folder packages form an ordered skill overlay.
The later provider of a skill wins. A `.disabled` marker suppresses that skill's
mount. Custom skills and the group runbook stay writable.

The renderer combines package manuals once and preserves native imports.
It adds selected Claude hooks to the native settings while retaining platform
auth, MCP and sandbox settings. Codex loads selected hooks from its system
configuration layer alongside the harness policy hooks in `$CODEX_HOME`.

**The web view is narrow for a reason.** The tree `/var/lib/www` holds the published content of every group. A group may gate part of its own content with an `auth` or `deny` `web_routes` row. proxyd applies that row at the edge, and a bind mount cannot apply it, so the whole tree stays a grant for publishers. `pub/arizuko` is the platform doc site and not content of a group. Every folder ships a skill that reads it, so every folder sees that one subtree. The two slots are views into the canonical web tree: a write appears at the home path and at the URL path at once. A nested folder mounts a subpath of its parent's slot: `atlas/support` mounts `web/pub/atlas/support/` and serves at `/pub/atlas/support/`. Without a grant the sandbox has no writable web surface.

**Operator extras pass `mountsec`.** `ValidateAdditionalMounts` (`mountsec/mountsec.go`) refuses every extra when `MOUNT_ALLOWED_ROOTS` is empty. It refuses a relative path and a path outside an allowed root, and it puts the guest path under `/mnt/`. An extra is read-only. A read-write extra needs an elevated turn and a root that allows RW, and the roots that `MOUNT_ALLOWED_ROOTS` names never do. `ValidateFilePath` is the other half. It guards a path that an MCP tool receives against a symlink escape and a blocklist: `.ssh`, `.gnupg`, `.aws`, `.env`, `credentials`, private keys and similar names.

The substrate adds `HTTP_PROXY` and its five companion variables to the environment, because their value is the address of the sandbox's loopback proxy.

## Files

- `cmd/runed/main.go` wires the daemon: verifier bootstrap and shutdown.
- `server.go` is the HTTP surface and the bearer and scope gate.
- `audit.go` renders the run-slot audit rows: what runed records, and why it does not record turns.
- `manager.go` is the Manager: run lifecycle, folder exclusion and concurrency.
- `runtime.go` is the port: the `Runtime` interface (`Run`, `Kill`) and the `Turn` that it carries.
- `render.go` is the one renderer: a wire request in, one `Turn` out. It works with `mounts.go` for the mount table, `settings.go` for `settings.json`, and `secrets.go` for the credential that a sandbox receives.
- `testutil/testutil.go` holds `FakeRuntime`, the test seam.
- `substrate.go` constructs the gVisor runtime.
- `gvisorhost.go` verifies the host runtime and probes a sandbox. `gvisor.go` delivers and reaps each Docker turn.
- `gvisormounts.go` stages the mount table into pinned slots and unmounts them at the reap. `gvisorlayout.go` lays out the harness mounts under `/run/arizuko`. `gvisoridmap.go` builds the ID map of writable slots.
- `gvisorrelay.go` is the unprivileged relay that carries MCP and egress traffic over the attach stream. `gvisorstate.go` reconciles Docker labels, records and slots at start.
- `cmd/turn-init/main.go` is PID 1 in the sandbox: it serves the MCP socket and the loopback proxy and runs the agent.
- `turnlog.go` writes the per-turn log beside the files of the group, with secrets removed.
- `hold.go` serves `POST /v1/holds`, the claim on the run slot of a folder.
- `dash.go` serves `/dash/runed/` and its kill form.
- `db.go` persists spawns and sessions, and it holds the boot that dials the store endpoint.
- `runstore/` holds execution entities and their derived indexes, with no SQL.

## HTTP route and resource map

| Method and path                                             | Caller and behavior                                               |
| ----------------------------------------------------------- | ----------------------------------------------------------------- |
| `POST /v1/runs`                                             | service:routd with runs:run; synchronous turn execution.          |
| `POST /v1/holds`                                            | runs:run; exclusive folder hold without a sandbox.                  |
| `POST /v1/runs/stop`                                        | runs:kill; stop by folder.                                        |
| `GET /v1/runs/{run_id}`, `DELETE /v1/runs/{run_id}`         | Run status or runs:kill; folder-bound where the caller is scoped. |
| `POST /v1/logins`, `POST /v1/logins/{id}/code`              | service:dashd with logins:run; one model sign-in, streamed.       |
| `GET /v1/spawn_sessions/recent`                             | sessions:read; local spawn history and federation reads.          |
| `GET /v1/audit`                                             | audit:read; resreg resource audit, no local MCP socket.           |
| `GET /dash/runed/`, `POST /dash/runed/kill`                 | Proxyd-attested operator page and kill form.                      |
| `GET /health`, `GET /openapi.json`, optional `GET /metrics` | Public liveness, mounted API, and metrics.                        |

routd dispatches runs; dashd reads history/audit and stops runs; the CLI can claim holds and stop folders.
runed fetches authd keys and relays MCP to routd's Unix socket. It exchanges no service token.
The catalog audit action is `query_audit`; runed hosts no agent MCP server or derived run-management tools.
The sandbox sees `/run/ipc/gated.sock`; the relay ends at routd's per-turn host socket.

## Persistent files and recovery

`StoreReach["runed"]` reaches only `runed`.
`runed.spawns` holds claims and outcomes, `runed.session_log` holds session attempts, and `runed.audit_log` holds operator mutations.
`PrepareOwner` also creates `resreg_scopes` for owner versioning.
The hourly spawn sweep selects `state_index` expiry keys for records created more than seven days ago. Only a record in a terminal state carries an expiry key, so the sweep never deletes a live hold. `session_log` has no retention sweep.
Startup reaps the selected runtime's resources and expires orphan spawn rows before accepting work.

Turn records live under `RUNED_VM_DIR` (default `DATA_DIR/vms`), in its `gvisor/` subdirectory. Docker bind slots live under `DATA_DIR/gvisor-slots`.
Group homes and `.claude/settings.json` persist under `DATA_DIR/groups`.
Per-group turn logs live in `groups/<folder>/logs`; overlay changes outside shared mounts are transient, and `/tmp` lives in the turn's slot dir until the reap.
Store failure can prevent a run claim or completion record; no local run queue takes over.
A routd request cancellation ends the run context. A sandbox cannot keep using MCP after routd exits.
Authd availability matters for key discovery; verification uses the cached public keyset.
The launch timeout is 30 s, the stop grace is 5 s, and the cleanup timeout is 30 s.
Grep `substrate`, `open runed's store`, `expire orphan spawns`,
`runed: sweep aged spawns`, and `group home not writable`.
`/health` is process liveness; it does not rerun host preflight or establish model/provider readiness.

Host memory preflight considers this instance rather than all instances ([BUGS L513](../BUGS.md)).
Without a model gateway, model credentials enter the sandbox ([BUGS L131](../BUGS.md)).
Stopping routd and runed can end a live turn ([BUGS L161](../BUGS.md)).

Sources: [entry point](cmd/runed/main.go), [HTTP gates](server.go), [renderer](render.go),
[host configuration](gvisorhost.go), [records and reaping](gvisorstate.go), [owner reach](../store/schema/owner_reach.go).

JWKS keys load lazily during verification through auth.FetchKeys; there is no fixed background JWKS ticker.

## gVisor runtime contract

Use a scratch data directory under `tmp/` on a qualified gVisor host. Prepare
`gvisor-slots` in it as a shared mount, and load the release image.

```sh
data="$PWD/tmp/gvisor-contract"
mkdir -p "$data/gvisor-slots"
sudo mount --bind "$data/gvisor-slots" "$data/gvisor-slots"
sudo mount --make-rshared "$data/gvisor-slots"
sudo make image
make runtime-contract-gvisor DATA_DIR="$data"
```

The runner uses the release image with runed's capabilities and the runsc
binaries, a private network, and a disposable test store. It keeps the JSON test
events and turn diagnostics in the scratch directory. The gate requires a pass
event for `TestRuntimeContract/gvisor`.
