# runed

runed implements the execution plane of an arizuko instance, and routd calls it over REST to run each turn. It admits a turn from routd, starts one sandbox on the instance's selected substrate, and ends it at the run deadline.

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

runed never appends a message, because routd is the only appender. runed never signs or brokers a token. routd hosts each turn's MCP socket and checks the host UID of its peer. QEMU binds the vsock peer CID to the turn. gVisor uses one private Docker attach and an unprivileged relay that holds the pinned routd socket. The section "The peer credential" describes the bridge.

runed does these jobs:

- It serves `POST /v1/runs`, the contract between routd and runed: claim, spawn, return.
- It serves `POST /v1/holds`. A hold claims the run slot of a folder for an external job that needs the folder alone. Examples are a filesystem restore, a vacuum and a migration. No agent turn starts in that folder until the hold ends.
- In QEMU mode it runs the lifecycle of each KVM guest: one `qemu-system-x86_64` process, its virtio-fs shares, its tap and its egress proxy. A ctl frame over vsock carries the stop. A kill reaps every pid that the record of the turn names. The section "The guest's turn, step by step" describes the steps.
- It enforces `RUNED_RUN_TIMEOUT` per run. An hourly timer deletes only expiry keys older than seven days. Create and teardown maintain expiry and live pointers atomically. Startup migrates these pointers once before orphan recovery.
- On SIGTERM it stops accepting `POST /v1/runs` and drains the running handlers for `RUNED_SHUTDOWN_GRACE`. The run context is the context of the request, so when routd drops the request, runed stops the guest. A deploy that stops routd therefore ends the turn, and routd feeds the batch again: a turn is delivered at least once across a deploy. A guest cannot outlive routd, because the MCP socket of the turn lives in the routd process. Disk records support startup reaping.

## Entities runed owns

A live run of the same folder and topic, or a live hold of the folder, returns
`busy=true`; routd retains the batch for refeed after the active run ends, then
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
| `RUNED_KERNEL_DIR`                                                                                 | `required`                  | Directory containing bzImage and initrd.gz.                                                                       |
| `RUNED_ROOTFS_DIR`                                                                                 | `required`                  | Exported release rootfs tree.                                                                                     |
| `RUNED_GUEST_MEM`                                                                                  | `1G`                        | Memory per guest; host preflight multiplies by concurrency cap; exactly 2 GiB is refused.                         |
| `LISTEN_ADDR`                                                                                      | `:8080`                     | HTTP listener.                                                                                                    |
| `AUTHD_URL`                                                                                        | unset                       | JWKS source; unset opens local development API and dashboard gates.                                               |
| `RUNED_RUN_TIMEOUT`                                                                                | `40m`                       | Run ceiling; ant checkpoints at half this duration.                                                               |
| `RUNED_SHUTDOWN_GRACE`                                                                             | run timeout                 | Drain time for active HTTP handlers.                                                                              |
| `MAX_CONCURRENT_AGENTS`                                                                            | `5`                         | Live guest limit and host memory preflight multiplier.                                                            |
| `DATA_DIR`                                                                                         | working directory           | Instance root; groups, ipc, web, store-path label, and VM default.                                                |
| `HOST_APP_DIR`                                                                                     | executable directory        | Host source path and asset fallback.                                                                              |
| `HOST_CODEX_DIR`                                                                                   | unset                       | Host Codex login tree staged per turn in direct mode; runed must write it.                                        |
| `MOUNT_ALLOWED_ROOTS`                                                                              | empty                       | CSV roots permitted for extra host mounts.                                                                        |
| `ARIZUKO_DEV`                                                                                      | false                       | Boolean parsed by strconv.ParseBool; enables development mount handling.                                          |
| `ARIZUKO_BACKEND`                                                                                  | unset                       | Instance harness backend default sent to ant.                                                                     |
| `ARIZUKO_DEFAULT_MODEL`                                                                            | unset                       | Instance model default sent as ARIZUKO_MODEL.                                                                     |
| `ARIZUKO_DEFAULT_EFFORT`                                                                           | unset                       | Instance effort default sent as ARIZUKO_EFFORT.                                                                   |
| `MODEL_GATEWAY_URL`                                                                                | unset                       | Gateway base; withholds operator model credentials and host login.                                                |
| `MODEL_GATEWAY_KEY`                                                                                | unset                       | Parsed by shared config; runed supplies the per-turn request key to the guest.                                    |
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

Set `RUNED_SUBSTRATE=qemu` or `RUNED_SUBSTRATE=gvisor` in the instance's
`.env`. An absent key selects QEMU. An empty or unknown value fails.
The setting applies at startup. The `substrate` log line and
`/dash/runed/` report the selected backend after preflight.

Startup reconciles the selected backend before opening HTTP. It refuses to
reap foreign state. Stop and drain the old backend before switching and keep
`RUNED_VM_DIR` unchanged. Proven inert files are reported and do not hold
slots.

gVisor runs one Docker container per turn from the loaded `arizuko-ant:latest`
image ID. Runed verifies stock `release-20261012.0` and its sidecars and probes
the selected image, mounts, host ownership, relay and live memory limit.
Writable slots use an ID map. A create as 1000 stays owned by 1000, and a
create as mapped root can leave a file owned by 59999, the host ID the
constant `gvisorScratchUID` reserves.
Runed refuses writable binds without the ID map and destinations below a
persistent writable bind. See the [host requirements](../INSTALL.md#check-the-host-before-you-install).

gVisor reaps its own Docker labels and records. Only gVisor runed gets the
Docker socket. The pids limit of a turn is 4096. It counts the host threads of
the sandbox, not the agent's processes: the sentry and gofer use about six
threads per bind mount, so 130 mounts take about 820 (measured 2026-12-11 on
runsc `release-20261012.0`, 4 CPUs). Runed reports sampled Docker cgroup memory as
`sandboxSampledPeakKiB`, not guest RSS. QEMU records host memory as
`hostPssKiB`. Both substrates log `booting guest` at the start of a turn and
`guest exited` with `code`, `duration` and `timedOut` at its end; a gVisor
launch failure logs `gVisor runtime error` with the same fields instead.

#### QEMU host preflight

runed refuses to start unless every precondition below holds. The refusal names all failed preconditions at once, because an input that is missing only at turn time gives a fleet that looks healthy and answers nothing.

- runed runs as root, and `/dev/kvm`, `/dev/vhost-vsock` and `/dev/net/tun` open.
- `qemu-system-x86_64` runs `-version`.
- `RUNED_KERNEL_DIR` holds `bzImage` and `initrd.gz` from `make kernel`.
- `RUNED_ROOTFS_DIR` names the release rootfs. Set `DATA_DIR` when you run `make image` to export it.
- `/usr/libexec/virtiofsd` advertises `--uid-map` and `--gid-map`. Alpine installs the Rust daemon at this path. runed does not send those flags. It uses them to tell the Rust build from the C build of QEMU. The C build needs real root, and runed refuses it.
- `egress`, `iptables` and `ip` are executable.
- `RUNED_GUEST_MEM` times `MAX_CONCURRENT_AGENTS` fits the `MemTotal` of the host. The default guest size is `1G`: a turn targets 0.8 GiB or less of host memory (PSS). The guest size and the cap are one setting.
- `RUNED_GUEST_MEM` is not exactly 2 GiB. At that size QEMU loads the initrd over the guest's ACPI tables, and the guest can stop before its first console line.
- `RUNED_TAP_SUBNET` holds one `/30` for every slot that the cap allows.

**The clamp is the uid of the daemon.** A child that runs as the uid of the agent exports the writable share. So the daemon cannot create a host file owned by anyone else, whatever uid the guest states. Without the clamp, a guest as uid 0 writes files owned by host root into the folder, and they outlive the turn. An id map cannot replace the clamp here. It is legal only under `--sandbox namespace`, and docker refuses the `/proc` mount of that sandbox.

The boot timeout is 30 seconds; the reap grace is 5 seconds.

Tunables, with their defaults:

| Variable                | Default              | Meaning                                      |
| ----------------------- | -------------------- | -------------------------------------------- |
| `RUNED_GUEST_SMP`       | 2                    | CPUs per guest                               |
| `RUNED_VSOCK_PORT_BASE` | 5555                 | first host vsock port; a slot uses two ports |
| `RUNED_VSOCK_CID_BASE`  | 3                    | first guest CID                              |
| `RUNED_TAP_SUBNET`      | `10.97.0.0/24`       | subnet for the taps                          |
| `RUNED_PROXY_PORT`      | 3128                 | port of the egress proxy on the tap          |
| `RUNED_VM_DIR`          | `<project root>/vms` | directory of the VM records                  |

The CID space and the vsock port space belong to the host, not to the instance. Two instances on one host that both start at CID 3 and port 5555 ask for the same values. The second turn then fails with "address already in use". So each instance needs its own `RUNED_VSOCK_CID_BASE` and `RUNED_VSOCK_PORT_BASE`.

The machine is an ACPI microvm with modern virtio-MMIO transports and a shared memfd bound through `memory-backend=mem`. A `virtio-balloon-device` with `free-page-reporting=on` gives pages that the guest frees back to the host during the turn. Page cache is not free memory, so `guest-init` writes `1` to `/proc/sys/vm/drop_caches` every 30 seconds during the turn; the kernel then frees the clean page cache and the balloon returns those pages. Tmpfs content, dirty pages and mapped pages stay. The pinned kernel must set `CONFIG_VIRTIO_BALLOON` and `CONFIG_PAGE_REPORTING`; `kernel/arizuko.fragment` names both. ACPI supplies device discovery and poweroff. The kernel command line uses `loglevel=5`, which keeps warnings and errors. The pinned kernel uses LZ4 compression.

PID 1 is the static Go binary `guest-init` in the initrd. The release rootfs supplies the Debian and Node userspace and the agent tools. Each turn uses that rootfs read-only with a temporary writable overlay.

### Boot timing measures the first ready frame

`guest ready` logs `boot_ms` from QEMU start to the first decoded ready frame.
The frame precedes root assembly and agent startup; it does not measure model response latency.
`make bench-boot` exercises the production renderer, guest control, mount behavior, egress policy, and cleanup.
[Boot tests](qemu_boot_test.go), [turn proof](qemu_turn_boot_test.go), and [control tests](vmctl_test.go) hold the assertions.
Local documentation checks do not execute those KVM tests or reproduce a performance result.
`BENCH_MODE=kernel` boots two kernel builds in alternating pairs: `KERNEL_DIR` holds the runed artifact plus `base/bzImage` and `candidate/bzImage`, and `kernel-trace` adds the console and QEMU trace timings.
Measured 2026-12-03 on the 2-vCPU sloth/krons host at load average 3-4, 10 pairs: the Firecracker-based kernel (bzImage 9.1 MB) p50 1591 ms, p90 1771 ms; the allnoconfig kernel (bzImage 3.8 MB) p50 1050 ms, p90 1164 ms.
At load average 10-13 the same pair measured p50 3394 ms against 2216 ms, before struct page init was deferred.
Two integration limits remain: a live guest-observable smoke test and recovery after an abrupt daemon crash.

## Health signal

`GET /health` returns 200 once the process is up. It does not test the store, capacity, model, or guest prerequisites again.
Inspect a stalled run through `/v1/runs/{run_id}`, its turn log, and its VM record.

## Observability

runed emits these metrics when `METRICS_ENABLED=true`:

- `arizuko_container_spawns_total` counts spawn attempts, by folder and outcome.
- `arizuko_container_active` is a gauge of running guests.
- `arizuko_container_duration_seconds` is the guest run time, by folder and outcome.

runed also emits the two HTTP metrics that every daemon emits (`obs/README.md`). Its spans are `container_spawn` and `cross_daemon`.

### Audit trail

runed writes `audit_log` rows into its own tables. Each daemon owns its audit trail, and `turn_id` correlates the trails. runed records two actions, with category `agent` and surface `rest`:

- `run.hold`: `POST /v1/holds` claimed, or was refused, the run slot of a folder.
- `run.kill`: `DELETE /v1/runs/{run_id}` or `POST /v1/runs/stop`.

Both rows name the caller. `actor` is the JWT sub of the bearer, and `actor_sub` is the bare principal. **A turn dispatch writes no audit row.** The `spawns` row already carries kind, state, outcome and timings, and dashd renders it. A row per turn would duplicate it at turn volume. `spawns` never records who asked, and a busy hold or a kill that found nothing live writes no `spawns` row at all. The renderer is in `runed/audit.go`.

## The turn envelope

The run request's `agent` field names the handler. `turnEnv` passes a nonempty
name as `ARIZUKO_AGENT`. Guest init executes `/usr/local/bin/<name>`;
an absent value selects `/usr/local/bin/ant`, the Bun executable.
The group's `agent` setting selects this name; see
[EXTENDING.md](../EXTENDING.md#swapping-the-agent-harness).
The command gets the same stdin frame, environment, mounts and MCP socket as
ant, whatever its name.

The stdin frame of the guest carries model credentials only. They come from two sources. The first is the operator anchors in the host `.env`, the keys of `secrets.EnvProfileKeys`: `ANTHROPIC_API_KEY`, `CLAUDE_CODE_OAUTH_TOKEN`, `ANTHROPIC_OAUTH_TOKEN`, `OPENAI_API_KEY` and `CODEX_API_KEY`. The second is the own rows of the triggering user for the same keys, which let a user bring an own account (`routd.DB.EnvProfileSecrets`). The user rows overlay the anchors.

When `MODEL_GATEWAY_URL` configures a model gateway, `spawnSecrets` withholds those keys from both sources. The guest then holds only `MODEL_GATEWAY_KEY`, the virtual key of the gateway. A run that arrives with no `ModelGatewayKey` on such an instance is refused before anything starts, because the guest would reach no model and the 401 answers would look like a harness fault. Only a routd that did not mint can send such a run. routd resolves capability credentials for a folder or user through the broker on the host at tool-call time. These credentials enter the guest only through an explicit `shell:env:<KEY>` grant.

The agent model and the query timeout travel in the process environment as `ARIZUKO_MODEL` and `ARIZUKO_QUERY_TIMEOUT_MS`. ant reads them at module load in `index.ts` and `claude.ts`. `turnEnv` is the one place that decides the environment, and a key that it omits is silently dead in the guest.

### The port carries one rendered turn

routd sends the effective egress allowlist and the group's mounts with each run.

`renderTurn` (`render.go`) is the one renderer. A wire request goes in and one `Turn` comes out: the mount table, the process environment, the stdin frame and the egress allowlist. The substrate delivers those bytes and names, and it reads no grant, persona or session id. A new per-turn fact therefore changes the renderer and never the port.

The port is `Runtime` (`runtime.go`), and it has two methods: `Run` and `Kill`. The run id is `Turn.Handle`. The own state of the substrate hangs off that handle: the CID, the tap and the pids. So `Kill(handle)` finds all of it.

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
| a live spawn row of the same topic, or a hold | `busy`                                     | re-feeds the batch later, no cursor advance |
| cap `MAX_CONCURRENT_AGENTS` full              | `busy`                                     | the same                                    |
| topic idle, under the cap                     | a `spawns` row in `queued`, then the guest | waits for the outcome                       |

- Admission uses store records; per-guest process and network state lives in VM records on disk. Every admission decision reads live spawn pointers under one mutex for check and claim. A map in memory would lie after a restart: a folder would stay wedged, or the cap would reset. At boot, `ExpireOrphans` ends every row that a dead runed left live, as `exited` with outcome `error` and never `killed` (`runstore/spawns.go`).
- `StartSpawn` takes the claim with a condition on `state='queued'`. When a `DELETE` kills the run, the run request returns its ID without an outcome or a busy signal, whether the runtime started or not. A `killed` row makes the folder read free, so a launch without this guard would put two guests on one mount.
- routd owns session lineage. It mints the id and sends it on the request. runed mints an id only for a request that carries none, which is an isolated task. `spawns.session_id` is an echo.
- A hold reuses admission and adds no lock. `Manager.Hold` and `Manager.Run` call one `admit`, so a message that arrives during a hold gets `busy` and routd keeps the batch. `RUNED_RUN_TIMEOUT` ends a hold that nobody releases. A hold counts against no `MAX_CONCURRENT_AGENTS` slot, opens no `session_log` row and starts no guest.
- Readiness is spawn success. There is no `/readyz` probe, because a probe on the spawn path adds a failure mode. `Manager.spawn` arms the one deadline from `RUNED_RUN_TIMEOUT`. The substrate keeps no timer. ant sends one checkpoint note at half the ceiling.

### The guest's turn, step by step

`qemuRuntime.spawn` (`qemu.go`) runs these steps in order. Every step appends its pid to the VM record on disk when it starts the process. So a runed that dies at any step leaves a record that names what it started.

1. Allocate the CID, the slot of the turn, its two vsock ports `ctl` and `mcp`, its tap and its `/30`, and write the record (`allocate`).
2. Build the staging tree and start two `virtiofsd` processes. `root` serves the release rootfs through a read-only bind. `turn` serves the staging tree and runs as the uid of the agent. The section "Mounts" describes both shares.
3. Bring up the tap and its rule set. Then start the `egress` proxy of this turn on the host side of the tap (`vmnet.go`).
4. Bind both vsock listeners before QEMU starts. A bind error fails the turn, and runed never picks another port. A port that a squatter already holds then fails with no guest in existence. A silent retry on another port would turn that denial into a guest that talks to whoever answered.
5. Fork the MCP bridge as the uid of the agent. The bridge holds the `mcp` listener.
6. Start QEMU as an ACPI microvm with the kernel and initrd from `make kernel`. Give it two `vhost-user-fs` devices, one `vhost-vsock` device with the CID, one `virtio-net` device on the tap, and `-no-reboot`.
7. Accept `ctl` only from the CID of this guest. A peer with another CID is closed and accepting goes on until the boot deadline. Then send the `turn` frame, which holds the environment and the stdin payload.
8. `guest-init` (`kernel/guest-init/main.go`) is PID 1 in the initrd. It sends `ready`, assembles the root, starts `socat UNIX-LISTEN:/run/ipc/gated.sock` toward `VSOCK-CONNECT:2:<mcp>`, and runs ant as uid 1000. The stderr of ant comes back as `log` frames, and the last frame of the guest is one `exit`. Before the `exit` frame, `guest-init` sends one `log` line `guest-init: meminfo kB MemTotal=<n> MemFree=<n> Cached=<n> Shmem=<n> AnonPages=<n> SReclaimable=<n>` from `/proc/meminfo`, so the turn log records what the guest still holds after ant exits: `Shmem` is the tmpfs content and shared memory, `Cached` the page cache, which includes `Shmem`. `AnonPages` excludes ant, because ant has exited.

The kernel console goes to `groups/<folder>/logs/container-<ts>-<cid>.console.log`, beside the turn log `container-<ts>-<cid>.log`. The CID keeps two turns of one folder that start in the same second apart.

The turn log header carries `Host memory (PSS): <n> MiB`, the proportional set size of QEMU and both `virtiofsd` processes read from `/proc/<pid>/smaps_rollup` when the guest exits (the line `guest exited` carries it as `hostPssKiB`). All three map the guest memory file, so their RSS counts the same pages more than once and PSS counts each once. It is the cost of the turn to the host; `unknown` means no process could be read. The header also carries `Peak guest memory: <n> MiB`, the peak resident set of the QEMU process of this turn (`Rusage.Maxrss`; the touched pages of the guest memory count). The line `guest exited` carries the same value as `peakGuestKiB`. The value counts each guest page one time. Each `virtiofsd` maps the same guest memfd, so its RSS shows those pages again: the sum of the RSS of QEMU and the two daemons is up to three times the cost of the turn. To read the host cost of a live turn, add the `Pss` values of the three processes from `/proc/<pid>/smaps_rollup`. Measured on sloth 2026-11-24: summed RSS 2.9 GB, summed PSS 1.84 GB, QEMU RSS 1.7 GB. It reads `unknown` (and logs 0) when QEMU did not exit within 5 seconds after its SIGTERM. The value includes the guest page cache, so it says what the turn cost the host and not how close the guest came to its limit.

The `exit` frame carries a `probe` from inside the guest, and the line `guest exited` logs it as `probe`: `mem_peak_used_kib` is the highest `MemTotal - MemAvailable` that `guest-init` sampled every 30 s and at the exit of ant, page cache excluded, and `mem_some_total_us` and `mem_full_total_us` are the `total=` values of `/proc/pressure/memory`, the microseconds in which some task or every task waited for memory. The guest command line carries `psi=1`, because the pinned kernel disables PSI by default. A `full` total that grows from turn to turn of a folder says its guest is too small. Use these to set `RUNED_GUEST_MEM`: `grep 'guest exited' <runed log>`. The values are in the logs only; `Runtime` and `RunResult` do not carry them.

### The peer credential

```
guest                                     │ host
ant ──► /run/ipc/gated.sock ──► socat ──► │ vsock port <mcp>
                                          ▼
                    MCP bridge: the agent's uid, accepts one CID
                                          │
                                          ▼
                    routd: ipc/<folder>/t-<hash>/gated.sock, SO_PEERCRED check
```

The host assigns the CID of the guest, and the vhost driver of the host drops every packet whose source is not that CID. A guest cannot claim the CID of another guest. The bridge accepts a connection only from the CID of its own turn, and it dials one path, the folder socket of that turn. The check in routd stays the `SO_PEERCRED` uid check that it runs on any socket peer.

To reach the tools of folder B, an agent in folder A would need the CID of B. Or the bridge of A would have to dial the socket of B. The host kernel refuses the first, and the bridge holds one path, which refuses the second. A unix socket does not cross virtio-fs, so the socket of the guest lives on a tmpfs inside the guest and never on the share.

### Deadline warning and stop

A follow-up for a topic with a live guest is refused with `busy`; routd keeps the batch and feeds it again after the run ends. Checkpoint completion and ceiling expiry queue a continuation in routd after the guest returns. `RunOutcome.timed_out` identifies a ceiling expiry without changing the Runtime port.

The run deadline sends `stop`. `guest-init` sends SIGTERM to the agent and powers off after 10 seconds. runed waits 5 seconds for the `exit` frame. Then it sends SIGKILL to the QEMU pid and confirms that the process is gone, because a guest power-off does not prove that QEMU exited. `DELETE /v1/runs/{run_id}` reaps the same way, from the record on disk.

### How a turn ends

| How the guest ended                                          | Outcome routd reads                                                                  |
| ------------------------------------------------------------ | ------------------------------------------------------------------------------------ |
| `exit` frame, code 0                                         | `ok`; the reply already went out over MCP                                            |
| `exit` frame, code 78 (`EX_CONFIG`, the agent's own verdict) | `error`, `terminal`                                                                  |
| `exit` frame, any other code                                 | `error`, retryable                                                                   |
| QEMU ended with no `exit` frame                              | `error`, retryable: no frame is no result                                            |
| the deadline                                                 | `error`, `terminal`, "Guest timed out"                                               |
| Preparation or control failure                               | `error`, retryable; terminal only for an ended context or an explicit permanent fact |
| no renderer; a gateway and no key                            | `error`, `terminal`                                                                  |

runed decides whether a failure is terminal or retryable. The decision rides `RunOutcome.Terminal`, and its zero value is retryable. routd then skips the retry and shows a short cause from its own list. The raw exit code never leaves runed. If routd classified the prose of runed, it would need a second classification path on a format string. `guest-init` reports its own failures as 71 and never as 78, so it cannot impersonate the verdict of the agent.

### Reaping a turn

The VM record on disk names every process that the turn started: QEMU, two `virtiofsd`, the `egress` proxy and the MCP bridge, plus the tap. runed keeps no index of guests in memory. So `Kill`, the teardown of the turn and the boot sweep after a crash all reap from the same record (`reapVM` in `vmrecord.go`).

1. QEMU first, and alone. If runed removed the filter, the proxy or the share first, the running guest would keep a route or a write path that nobody watches.
2. The rule set of the tap, then the tap.
3. The proxy, the bridge and the two `virtiofsd` processes.
4. The staging tree: unmount, then remove. A tree that will not go is reported by path and kept for an operator.
5. The record, only once every pid that it names is confirmed gone. Then the turn's `/tmp`, deleted whole, and the sockets and pid files, by name.

runed signals a pid only when its `/proc/<pid>/cmdline` carries the token of the turn. A stale record may name a pid that the kernel has reused. `-no-reboot` on QEMU and `reboot=t` on the guest keep a power-off final. The reap still sends SIGKILL to QEMU after the grace, because a guest power-off does not prove that QEMU exited.

## Mounts

A guest sees its files through two virtio-fs shares. ACPI microvm allows eight MMIO devices and a turn uses four, so every mount family rides one share and not one device each.

<!-- twin:mounts -->

```
┌──────────────────────────────┐  ┌──────────────────────────────┐
│ release rootfs               │  │ host paths, as runed sees    │
│ <data>/images/rootfs-<hash>/ │  │ them: the mount table below  │
└──────────────┬───────────────┘  └──────────────┬───────────────┘
               │ read-only bind                  │ one bind per entry;
               │                                 │ RO is a host remount
               ▼                                 ▼
┌──────────────────────────────┐  ┌──────────────────────────────┐
│ <turn dir>/rootfs            │  │ <turn dir>/tree: guest paths,│
│                              │  │ plus mounts.json             │
└──────────────┬───────────────┘  └──────────────┬───────────────┘
               │ virtiofsd as root               │ virtiofsd as the
               │ share "root"                    │ agent's uid, share
               │                                 │ "turn"
  host ────────┼─────────────────────────────────┼──────────── guest
               ▼                                 ▼
┌──────────────────────────────┐  ┌──────────────────────────────┐
│ overlay: rootfs lower,       │  │ /turn, then one bind per     │
│ 64m tmpfs upper: the         │  │ manifest entry onto its      │
│ agent's /, gone at power-off │  │ guest path                   │
└──────────────────────────────┘  └──────────────────────────────┘
/run/ipc: a 16m guest tmpfs, never on a share; /dev/shm: 128m tmpfs
/tmp: a manifest entry from <turn dir>/tmp on disk, empty every turn
```

<!-- /twin -->

`buildMounts` (`mounts.go`) renders the table below. `treePlan` (`vmtree.go`) turns it into the staging tree, sorted by guest path so a parent comes before its children. The tree mirrors the guest paths, so the host and the guest share one naming scheme. `mounts.json` at the root of the tree tells `guest-init` what to bind, and the guest reads the same declaration that the host wrote.

- **Read-only is enforced on the host.** A read-only entry is a bind plus a remount with `MS_RDONLY` before `virtiofsd` starts. So every write that the daemon attempts fails with `EROFS`. The release rootfs gets the same bind, because `virtiofsd` 1.10.1 has no read-only export flag. A guest that mounts the rootfs writable would change the release that every later turn boots from.
- **The writable share runs as the uid of the agent.** So it cannot create a host file owned by anyone else, whatever uid the guest states. The clamp in "The turn substrate" describes this.
- **A directory that runed creates inside a group home belongs to the agent.** runed runs as root. `mkSlot` (`mounts.go`) gives a new group home, its `.codex`, the `share` of its world and the web slots to the run uid, and `stageTargets` (`vmtree.go`) does the same for each mount point it creates inside a home, such as `~/.claude/skills`. A root-owned one mounts and then refuses the agent's writes.
- **Sizes are explicit.** The overlay upper and each guest tmpfs live in guest RAM inside `RUNED_GUEST_MEM`: 64m for the upper, 16m per manifest tmpfs, and 128m for `/dev/shm`. The image ships Chromium, which keeps its renderer buffers in `/dev/shm`; 128m is twice Docker's 64m default, where a heavy page crashes it, and tmpfs pins only what is written. With `/run` at 64m the caps sum to under 300 MiB, inside the 1G guest. A write past a cap fails with `ENOSPC` in the guest and never causes memory pressure on the host.
- **Both virtiofsd shares run `--cache=always`.** `never` is direct I/O, and on the 6.1 guest kernel a direct-I/O FUSE file refuses every `MAP_SHARED` mapping, read-only ones too (`ENODEV`). The periodic `drop_caches` in `guest-init` frees the clean page cache instead.
- **`/tmp` is on disk, not in guest RAM.** `prepareTmp` (`vmtree.go`) makes `<turn dir>/tmp` empty, root-owned, mode 1777, and adds it to the table as one more read-write entry, so the guest binds it from the `turn` share like any family. The reap deletes it whole, and a stale one under the same turn dir is deleted before the turn starts. The upper cannot live on the share: overlayfs needs a DAC override on its workdir that the clamped `virtiofsd` does not have, so that mount fails with `EACCES` (measured 2026-11-25 on the 6.1 guest kernel). The host disk is the only bound on `/tmp`, as it is on `/home/node`.
- **`/run/ipc` is never shared.** A unix socket does not cross virtio-fs. So the socket directory of the agent is a guest tmpfs, and the socket is bridged over vsock. "The peer credential" describes the bridge.

Every host path is the path that runed itself sees. `virtiofsd` is a child of runed in the mount namespace of runed, so no source passes through `HOST_DATA_DIR`. runed does not read that variable, because it is a compose fact.

| Guest path                                        | Host path                                                                           | Mode                             | When                                                |
| ------------------------------------------------- | ----------------------------------------------------------------------------------- | -------------------------------- | --------------------------------------------------- |
| `/home/node`                                      | `<data>/groups/<folder>/`                                                           | RW                               | every turn                                          |
| `~/.codex`                                        | `<data>/groups/<folder>/.codex/`                                                    | RW                               | every turn: codex reads its rollouts here to resume |
| `~/.codex/auth.json`, `~/.codex/config.toml`      | per-turn copy of `HOST_CODEX_DIR/<file>` in the ipc dir, run uid owns it, 0600/0400 | `auth.json` RW, `config.toml` RO | `HOST_CODEX_DIR` set, no model gateway              |
| `/opt/arizuko/ant`                                | `<data>/packages/core/`                                                             | RO                               | every turn                                          |
| `/opt/arizuko/packages/<name>`                    | `<data>/packages/<name>/`                                                           | RO                               | selected package                                    |
| `~/.claude/skills/<name>`                         | effective selected skill                                                            | RO                               | no local `.disabled` marker                         |
| `~/.claude/hooks/<name>`                          | selected `hooks/<name>`                                                             | RO                               | package supplies it                                 |
| `/usr/local/bin/<name>`                           | selected `bin/<name>`                                                               | RO                               | package supplies it; guest PATH already includes it |
| `~/.claude/CLAUDE.md`                             | combined selected manuals in folder IPC scratch                                     | RO                               | every turn                                          |
| `/etc/codex/config.toml`, `/etc/codex/hooks.json` | selected native hook configuration in folder IPC scratch                            | RO                               | every turn, including an empty hook map             |
| `/var/lib/share`                                  | `<data>/groups/<world>/share/`; `groups/share/` for an elevated turn                | RW                               | every turn                                          |
| `/run/ipc`                                        | none: a guest tmpfs                                                                 | RW                               | every turn                                          |
| `/tmp`                                            | `<turn dir>/tmp`, empty at turn start, deleted at the reap                          | RW                               | every turn                                          |
| `/var/lib/www/arizuko`                            | `<data>/web/pub/arizuko/`                                                           | RO                               | no `web:publish` grant                              |
| `/var/lib/www`                                    | `<data>/web/pub/`                                                                   | RO                               | `web:publish`                                       |
| `~/public_html`                                   | `<data>/web/pub/<folder>/`, served at `/pub/<folder>/`                              | RW                               | `web:publish`                                       |
| `~/private_html`                                  | `<data>/web/priv/<folder>/`, served at `/priv/<folder>/` behind login               | RW                               | `web:publish`                                       |
| `/var/lib/groups`                                 | `<data>/groups/`                                                                    | RW                               | elevated `/root` turn                               |
| `/mnt/<name>`                                     | an operator extra in the group's `container_config`                                 | RO                               | the path lies under `MOUNT_ALLOWED_ROOTS`           |
| `/app/src`                                        | `HOST_APP_DIR/ant/src`                                                              | RW                               | `ARIZUKO_DEV` set                                   |

Core, system packages and exact-folder packages form an ordered skill overlay.
The later provider of a skill wins. A `.disabled` marker suppresses that skill's
mount. Custom skills and the group runbook stay writable.

The table gives QEMU's paths. gVisor keeps the writable group home at
`/home/node` and places independent harness mounts under
`/run/arizuko/.claude` and `/run/arizuko/.codex`. Claude projects and Codex
rollouts there use the same persistent group directories. Pi reads the
staged login at `$CODEX_HOME/auth.json` only when the file is a mount of its
own. The writable web slots are `/var/lib/public_html` and
`/var/lib/private_html` under gVisor. A nested bind is rejected before
Docker create because the parent could expose a symlink from a prior turn.

The renderer combines package manuals once and preserves native imports.
It adds selected Claude hooks to the native settings while retaining platform
auth, MCP and sandbox settings. Codex loads selected hooks from its system
configuration layer alongside the harness policy hooks in `$CODEX_HOME`.

**The web view is narrow for a reason.** The tree `/var/lib/www` holds the published content of every group. A group may gate part of its own content with an `auth` or `deny` `web_routes` row. proxyd applies that row at the edge, and a bind mount cannot apply it, so the whole tree stays a grant for publishers. `pub/arizuko` is the platform doc site and not content of a group. Every folder ships a skill that reads it, so every folder sees that one subtree. The two slots are views into the canonical web tree: a write appears at the home path and at the URL path at once. A nested folder mounts a subpath of its parent's slot: `atlas/support` mounts `web/pub/atlas/support/` and serves at `/pub/atlas/support/`. Without a grant the guest has no writable web surface.

**Operator extras pass `mountsec`.** `ValidateAdditionalMounts` (`mountsec/mountsec.go`) refuses every extra when `MOUNT_ALLOWED_ROOTS` is empty. It refuses a relative path and a path outside an allowed root, and it puts the guest path under `/mnt/`. An extra is read-only. A read-write extra needs an elevated turn and a root that allows RW, and the roots that `MOUNT_ALLOWED_ROOTS` names never do. `ValidateFilePath` is the other half. It guards a path that an MCP tool receives against a symlink escape and a blocklist: `.ssh`, `.gnupg`, `.aws`, `.env`, `credentials`, private keys and similar names.

The substrate adds `HTTP_PROXY` and its five companion variables to the environment, because their value is the address of the substrate itself.

## Files

- `cmd/runed/main.go` wires the daemon: verifier bootstrap and shutdown.
- `server.go` is the HTTP surface and the bearer and scope gate.
- `audit.go` renders the run-slot audit rows: what runed records, and why it does not record turns.
- `manager.go` is the Manager: run lifecycle, folder exclusion and concurrency.
- `runtime.go` is the port: the `Runtime` interface (`Run`, `Kill`) and the `Turn` that it carries.
- `render.go` is the one renderer: a wire request in, one `Turn` out. It works with `mounts.go` for the mount table, `settings.go` for `settings.json`, and `secrets.go` for the credential that a guest receives.
- `testutil/testutil.go` holds `FakeRuntime`, the test seam.
- `substrate.go` selects and checks the other backend's state without reaping it.
- `gvisorhost.go` verifies the host runtime and probes a sandbox. `gvisor.go` delivers and reaps each Docker turn.
- `qemu.go` is the KVM substrate. `NewQemuRuntime` builds it, checks its preconditions and reaps the guests of a previous runed. The file also holds the argument list, the turn and the reap.
- `qemuhost.go` states what the host can run. It checks every precondition once at start, including the uid clamp and the guest memory against the concurrency cap.
- `vmrecord.go` holds the VM record on disk, which names every pid the turn starts, and the disk scan that reaps what a dead runed left.
- `vmtree.go` builds the staging tree: one share that mirrors the guest paths.
- `vmctl.go` holds the `ctl` frame protocol, the vsock listeners and the MCP bridge for uid 1000 (`runed --mcp-bridge`).
- `vmnet.go` sets up the tap of the turn, its proxy-only rule set and the `egress` process on the host side of the tap.
- `turnlog.go` writes the per-turn log beside the files of the group, with secrets removed.
- `hold.go` serves `POST /v1/holds`, the claim on the run slot of a folder.
- `dash.go` serves `/dash/runed/` and its kill form.
- `db.go` persists spawns and sessions, and it holds the boot that dials the store endpoint.
- `runstore/` holds execution entities and their derived indexes, with no SQL.

## HTTP route and resource map

| Method and path                                             | Caller and behavior                                               |
| ----------------------------------------------------------- | ----------------------------------------------------------------- |
| `POST /v1/runs`                                             | service:routd with runs:run; synchronous turn execution.          |
| `POST /v1/holds`                                            | runs:run; exclusive folder hold without a guest.                  |
| `POST /v1/runs/stop`                                        | runs:kill; stop by folder.                                        |
| `GET /v1/runs/{run_id}`, `DELETE /v1/runs/{run_id}`         | Run status or runs:kill; folder-bound where the caller is scoped. |
| `GET /v1/spawn_sessions/recent`                             | sessions:read; local spawn history and federation reads.          |
| `GET /v1/audit`                                             | audit:read; resreg resource audit, no local MCP socket.           |
| `GET /dash/runed/`, `POST /dash/runed/kill`                 | Proxyd-attested operator page and kill form.                      |
| `GET /health`, `GET /openapi.json`, optional `GET /metrics` | Public liveness, mounted API, and metrics.                        |

routd dispatches runs; dashd reads history/audit and stops runs; the CLI can claim holds and stop folders.
runed fetches authd keys and bridges MCP to routd's Unix socket. It exchanges no service token.
The catalog audit action is `query_audit`; runed hosts no agent MCP server or derived run-management tools.
The guest sees `/run/ipc/gated.sock`; the bridge ends at routd's per-turn host socket.

## Persistent files and recovery

`StoreReach["runed"]` reaches only `runed`.
`runed.spawns` holds claims and outcomes, `runed.session_log` holds session attempts, and `runed.audit_log` holds operator mutations.
`PrepareOwner` also creates `resreg_scopes` for owner versioning.
The hourly spawn sweep selects `state_index` expiry keys for records created more than seven days ago, in every state. `session_log` has no retention sweep.
Startup reaps the selected runtime's resources and expires orphan spawn rows before accepting work.

QEMU records and staging trees live under `RUNED_VM_DIR` (default `DATA_DIR/vms`). gVisor records use its `gvisor/` subdirectory. Docker bind slots live under `DATA_DIR/gvisor-slots`.
The rootfs uses `RUNED_ROOTFS_DIR`; the kernel directory holds `bzImage` and `initrd.gz`.
Group homes and `.claude/settings.json` persist under `DATA_DIR/groups`.
Per-group turn logs live in `groups/<folder>/logs`; guest overlay changes outside shared mounts are transient, and `/tmp` lives in the turn dir until the reap.
Store failure can prevent a run claim or completion record; no local run queue takes over.
A routd request cancellation ends the run context. A guest cannot keep using MCP after routd exits.
Authd availability matters for key discovery; verification uses the cached public keyset.
The boot-ready timeout is 30 s, reap grace is 5 s, and the guest stop path allows 10 s before poweroff.
Grep `substrate`, `open runed's store`, `guest ready`, `expire orphan spawns`,
`runed: sweep aged spawns`, and `group home not writable`.
`/health` is process liveness; it does not rerun host preflight or establish model/provider readiness.

Host memory preflight considers this instance rather than all instances ([BUGS L513](../BUGS.md)).
Without a model gateway, model credentials enter the guest ([BUGS L131](../BUGS.md)).
Stopping routd and runed can end a live turn ([BUGS L161](../BUGS.md)).

Sources: [entry point](cmd/runed/main.go), [HTTP gates](server.go), [renderer](render.go),
[host configuration](qemuhost.go), [VM records](vmrecord.go), [owner reach](../store/schema/owner_reach.go).

JWKS keys load lazily during verification through auth.FetchKeys; there is no fixed background JWKS ticker.

## QEMU runtime contract

Use a scratch data directory under `tmp/`. Build the release image and its
agent export, and build the kernel with the current guest-init.

```sh
data="$PWD/tmp/qemu-contract"
mkdir -p "$data"
sudo make image DATA_DIR="$data" ROOTFS_DIR="$data/rootfs"
sudo make kernel DATA_DIR="$data" KERNEL_DIR="$data/kernel"
make runtime-contract-qemu DATA_DIR="$data" KERNEL_DIR="$data/kernel" ROOTFS_DIR="$data/rootfs"
```

The runner uses the release image with runed's devices and capabilities, a
private network, and a disposable test store. It keeps the JSON test events
and turn diagnostics in the scratch directory. The gate requires a pass
event for `TestRuntimeContract/qemu`.
