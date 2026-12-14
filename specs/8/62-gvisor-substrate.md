---
status: planned
---

# gVisor turn substrate

gVisor runs one arizuko turn in one Linux sandbox without hardware virtualization.
The host Docker daemon launches and limits each sandbox.

## Hosts without KVM need a turn substrate

Hetzner Cloud [does not expose nested virtualization][hetzner]. runed
constructs the QEMU runtime at startup and refuses a host where it cannot
open `/dev/kvm` (`runed/cmd/runed/main.go:57-69`,
`runed/qemuhost.go:125-136`). The same instance layout and turn inputs
need to work there without switching to an ordinary Linux container.

## Where it fits

```text
Manager ── Turn ──► Runtime ──► QEMU
                       │
                       └──► host Docker (new) ──► runsc / Systrap (new)
                                                        │
                                                private attach (new)
                                                        │
                                          routd ◄── turn relay ──► egress proxy
```

The [QEMU spec](41-qemu-substrate.md) §"The seam" owns the port. Both
production types implement the same `Run(ctx, Turn) RunResult` and
`Kill(handle) error` (`runed/runtime.go:31-56`). The port and `Turn` stay
unchanged. `renderTurn` renders the whole envelope once. The manager coordinates
cancellation across rendering and launch. The hold executor, agent protocol,
routd authorization and store schema stay unchanged. The selector is static
instance infrastructure.
Execution and MCP are hot-tier. There is no new managed resource,
dashboard control, API, grant or credential tier.

## Module map

```yaml
- path: substrate/substrate.go (changed)
  job: Parse the instance selection and name the reported backend.
  names:
    [
      'RUNED_SUBSTRATE',
      'ParseSelection(value string, present bool) (Backend, error)',
      'KVM',
      'GVisor',
    ]
  never: Construct runtimes or carry policy.
- path: runed/substrate.go (new)
  job: Construct the selected runtime only after reconciling runtime state.
  names: ['NewRuntime(cfg, folders) (Runtime, substrate.Profile, error)']
  never: Select per turn or start two runtimes.
- path: runed/runtime.go (changed)
  job: Document one port with two implementations.
  names: ['Runtime', 'Turn', 'RunResult']
  never: Carry backend state.
- path: runed/cmd/runed/main.go (changed)
  job: Select before readiness and dispatch the turn relay re-exec.
  names: ['NewRuntime', 'GVisorRelayMain']
  never: Render a turn or fall back.
- path: runed/gvisorhost.go (new)
  job: Qualify the selected daemon environment before serving.
  names: ['NewGVisorRuntime(cfg, folders) (Runtime, substrate.Profile, error)']
  never: Substitute a flag check for the sandbox probe.
- path: runed/qemuhost.go (changed)
  job: Share the memory-size grammar.
  names: ['RUNED_GUEST_MEM']
  never: Apply QEMU's 2 GiB initrd exclusion to gVisor.
- path: runed/gvisor.go (new)
  job: Drive the turn container through the host Docker API.
  names: ['Run(ctx, Turn) RunResult', 'Kill(handle string) error']
  never: Render policy or invoke runsc.
- path: runed/manager.go (changed)
  job: Bind cancellation to the admitted handle before rendering.
  names: ['Manager.Run', 'Manager.Kill']
  never: Interpret substrate state.
- path: runed/gvisormounts.go (new)
  job: Publish pinned sources at host-visible slots and map writable slot owners.
  names: ['Turn.Mounts']
  never: Pass an original tenant path to Docker.
- path: runed/vmtree.go (changed)
  job: Own safe staging for both transports.
  names: ['Turn.Mounts']
  never: Derive guest mounts from directory contents.
- path: runed/vmrecord.go (changed)
  job: Distinguish missing, unreadable and corrupt QEMU state.
  names: ['RUNED_VM_DIR']
  never: Report unverified state as empty.
- path: runed/gvisorrelay.go (new)
  job: Relay MCP and filtered egress over one private attach stream.
  names: ['GVisorRelayMain']
  never: Accept guest-selected endpoints or hold Docker authority.
- path: runed/cmd/turn-init/main.go (new)
  job: Serve the guest MCP socket and loopback proxy and supervise the agent.
  names: ['/usr/local/libexec/turn-init', '/run/ipc/gated.sock']
  never: Open host sockets or change MCP payloads.
- path: go.mod (changed)
  job: Pin the Docker client and Yamux.
  names: []
  never: Embed runsc.
- path: go.sum (changed)
  job: Verify those module versions.
  names: []
  never: Own runtime configuration.
- path: runed/gvisorstate.go (new)
  job: Reconcile Docker labels and staged mounts through one reap.
  names: ['Turn.Handle', 'RUNED_VM_DIR']
  never: Signal a host PID during orphan reaping.
- path: runed/turnlog.go (changed)
  job: Label both runtimes' diagnostics and memory in one writer.
  names: ['container-*.log', 'Host memory (PSS)', 'sandboxSampledPeakKiB']
  never: Treat an unconfirmed exit as success.
- path: runed/turnlog_test.go (changed)
  job: Check the common log writer and backend-specific memory labels.
  names: ['TestTurnLog']
  never: Use real secrets.
- path: ant/Dockerfile (changed)
  job: Install the static launcher in the release agent image.
  names: ['turn-init']
  never: Install runsc in the turn image.
- path: NOTICE (changed)
  job: Record linked dependency attribution.
  names: ['Yamux']
  never: Select a runtime.
- path: compose/compose.go (changed)
  job: Render selected runed service permissions and environment.
  names: ['Generate', 'RUNED_SUBSTRATE']
  never: Pass KVM devices to gVisor or infer selection from installed devices.
- path: compose/compose_test.go (changed)
  job: Assert selector delivery and per-mode permissions.
  names: ['TestRunedSubstrate']
  never: Call a rendered stanza sandbox evidence.
- path: cmd/arizuko/images.go (changed)
  job: Protect artifacts used by the selected backend.
  names: ['arizuko images --prune']
  never: Prune a live mount.
- path: cmd/arizuko/images_test.go (changed)
  job: Verify backend-aware prune refusal and protection.
  names: ['TestImagesSubstrate']
  never: Touch real instance data.
- path: template/env.example (changed)
  job: Show the instance selector.
  names: ['RUNED_SUBSTRATE']
  never: Enable gVisor by default.
- path: runed/runtime_contract_test.go (new)
  job: Run one observable contract against both real runtimes.
  names: ['TestRuntimeContract/qemu', 'TestRuntimeContract/gvisor']
  never: Substitute a fake or silently skip a requested backend.
- path: runed/testdata/runtime-contract-agent.sh (new)
  job: Drive both substrates with one guest fixture.
  names: []
  never: Choose a backend.
- path: specs/8/41-qemu-substrate.md (changed)
  job: Keep the seam wording about one selection per instance.
  names: ['The seam']
  never: Carry gVisor-specific mechanics.
- path: README.md (changed)
  job: State the host choice.
  names: ['QEMU', 'gVisor']
  never: Duplicate install instructions.
- path: INSTALL.md (changed)
  job: Document prerequisites and a stopped mode change.
  names: ['RUNED_SUBSTRATE']
  never: Promise parity before qualification.
- path: ARCHITECTURE.md (changed)
  job: Place both implementations behind the one port.
  names: ['Runtime']
  never: Restate operator setup.
- path: SECURITY.md (changed)
  job: Contrast the two isolation boundaries.
  names: ['Systrap']
  never: Claim hardware isolation for gVisor.
- path: runed/README.md (changed)
  job: Describe startup, turn state, teardown, and diagnostics.
  names: ['hostPssKiB', 'sandboxSampledPeakKiB']
  never: Equate guest RSS with cgroup peak.
- path: cmd/arizuko/README.md (changed)
  job: Document image-prune inputs by backend.
  names: ['arizuko images']
  never: Tell operators to prune before draining.
- path: template/web/pub/arizuko/reference/env.html (changed)
  job: Describe the operator key and settings by backend.
  names: ['RUNED_SUBSTRATE']
  never: Expose a live mode switch.
- path: template/web/pub/arizuko/security/index.html (changed)
  job: Explain the two trust boundaries to operators.
  names: ['QEMU', 'gVisor']
  never: Equate the boundaries.
- path: CHANGELOG.md (changed)
  job: Announce the approved option on release.
  names: []
  never: Announce a draft as shipped.
```

## Startup selects one runtime per instance

```text
.env ── RUNED_SUBSTRATE (new) ──► compose (changed) ──► one runed
                                                          │
                                              preflight and reap (changed)
                                                          │
                                                      serve HTTP
```

`runed/cmd/runed/main.go:64` selects the constructor.

```go
runtime, sub, err := runed.NewQemuRuntime(cfg, folders)
```

Proposed startup call

```go
runtime, sub, err := runed.NewRuntime(cfg, folders)
```

`RUNED_SUBSTRATE=qemu|gvisor` is read once. An unset key means `qemu`.
An explicit empty or unknown value fails generation and startup. Compose
uses the same parser as runed and emits the effective value and matching
service configuration. The profile reports `kvm` or `gvisor` and the same
mounted-home persistence and domain egress enforcement. Only QEMU receives
`/dev/kvm`, `/dev/vhost-vsock`, `/dev/net/tun` and its kernel path. Helm
remains QEMU-only. The gVisor target is Linux x86-64 Compose with rootful
Debian `docker.io` on cgroup v2. Qualify trixie's 26.1.5 and hel1v5's 20.10
with the Engine API v1.41 surface. Runed never launches a nested daemon.
[Debian package][debian] [Engine API v1.41][docker-api]

Only gVisor runed gets `/var/run/docker.sock`. The rootful socket grants
host-root-equivalent control of Docker, including host mounts and other
containers. A read-only socket bind does not restrict API calls. Treat runed
as trusted host code. Build Docker requests from platform-owned settings and
the rendered envelope. No turn input chooses the runtime, image, Docker
endpoint, flags, labels or privileges. Neither the turn, relay nor any other
service can connect to the socket. Do not mount it into an allowed source
root or expose Docker over TCP. Compose uses a private service namespace and
grants only the capability needed to stage bind mounts. No privileged mode,
host PID/network namespace, or automatic fallback.

Morha's `common` role registers `"runtimes": {"runsc": {"path": "/usr/bin/runsc"}}`
in `/etc/docker/daemon.json`, with no extra arguments. Keep that runtime name
and path. For a qualified host, set `runtimeArgs` to `--directfs=false`,
`--overlay2=root:memory,size=64m` and `--gvisor-marker-file=true`. Keep the
pinned defaults `--platform=systrap`, `--network=sandbox`, `--host-uds=none`,
cgroup handling on and flag overrides off. Docker supplies the loopback-only
namespace. The argument-free registration alone does not qualify. Pin stock
`runsc` and every bundled sidecar from the official `release-20261012.0`.
Stop runed for changes to the runtime or its registration. No platform selector.
[Pinned runsc flags][runsc-flags] [Docker runtime registration][install]

Before HTTP readiness, runed queries Engine `Info` for `runsc`, verifies the
registered path and arguments, and checks the cgroup version, controllers and
host budget. It checks host binaries against release checksums through
read-only mounts. It reaps its owned state and starts a bounded probe through
the turn's Docker path. Require `/proc/gvisor/kernel_is_gvisor`, the selected
image, live cgroup stats and expected memory limit, correct mounts and a write
under the expected host identity, loopback-only networking, and a working
relay. Qualification checks the live Docker cgroup and the backing filesystem
owners through the actual published slots. A missing or wrong runtime or a failed probe blocks
readiness and names the failed check. A leftover container that cannot be
reaped does not: runed logs it, serves, and keeps reaping it in the
background, holding one launch slot until the reap lands. QEMU keeps its device, kernel, virtiofsd,
TUN and memory checks.

## Docker delivers the rendered turn

```text
Turn.Mounts ──► pinned host slots (new) ──► Docker bind mounts (new) ──► agent
Turn.Env ────────────────────────────────► Docker environment (new) ───► agent
Turn.Stdin ──► attach (new) ──► turn-init (new) ───────────────────────► agent
```

| Field (`runed/runtime.go:41-56`) | gVisor delivery                                                                                                                                                                                                      |
| -------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `Handle`                         | The run ID is the Docker container name and the staging record key.                                                                                                                                                  |
| `Folder`                         | Resolve the existing group log path. It does not choose a grant, UID or MCP identity.                                                                                                                                |
| `Mounts`                         | Bind each pinned source with its `RO` value at a safe destination. `/run/ipc` selects the turn socket below.                                                                                                         |
| `Env`                            | Start with the release agent image environment. Overlay `Turn.Env` without mutating it. Add only the per-turn proxy variables and existing Node proxy shim. Invoke the same validated `ARIZUKO_AGENT` as guest-init. |
| `Stdin`                          | Give the agent the exact bytes then EOF. Keep the payload out of Docker config, argv and logs.                                                                                                                       |
| `Egress`                         | Configure the existing proxy with the rendered names, model gateway and wildcard/private-address policy. It never consults grants.                                                                                   |

Use the loaded release `arizuko-ant` image by immutable ID, without pulling at
turn start. QEMU's export comes from that same image (`Makefile:307-327`).
The Docker image is the read-only lower layer. Only the root overlay has a
64 MiB limit. Persistent mounts are outside it. Give the agent fresh
disk-backed `/tmp`, mode `01777`, with shared writable `mmap`. Keep 128 MiB
`/dev/shm` and working PTYs. Do not add a separate `/run` tmpfs. The launcher and agent run as
UID/GID 1000 with no capabilities, extra groups or privilege gain.

Docker resolves bind sources on the host. Compose maps a dedicated,
operator-created shared mount under the instance state directory into runed.
All other data mounts stay private. Runed uses `safefs.Pin` and non-recursive,
FD-to-FD binds to publish each rendered source into its own slot under the
shared mount. The slot path and ancestors are platform-owned and cannot be
renamed or replaced by a tenant. A slot never sits below another turn bind.
The staging root uses `rshared` to publish the slot mount to the host. Docker
receives the host path to that slot, not a path from `Turn.Mounts` or runed's
`/proc/self/fd`. Disable source auto-creation and recursive bind. Use `rprivate`
for Docker's bind into the sandbox. Keep the slots mounted until Docker has
removed the turn container. From the host, verify the mounted source identity
in dockerd's namespace, not just the presence of the slot. Reuse the safe pin and
cleanup boundary in `runed/vmtree.go:216-294`. [Docker bind sources][docker-bind]

A bind destination must not be beneath a persistent writable bind. A tenant
can plant a symlink in that bind before the next turn. Stock runsc installs
the bind before the launcher can check where it landed. Keep independent
mounts under fresh rootfs paths, including the mounted `auth.json` that Pi
checks. Relocate a known harness input together with its reader. Refuse an
unsupported nested destination before Docker create. The launcher still
resolves every installed destination without symlinks and checks its mount
and mode before allowing the agent to start. A read-only view of writable
tenant data does not make it safe to install a mount below it.
[Gofer mount setup][runsc-mount]

Set `ro,nodev,nosuid` on the host staging binds and verify that the sandbox
mounts are `ro`: Docker cannot pass nodev or nosuid, and the Sentry honors
neither a setuid bit nor a host device node. Never copy a source's submounts. Trusted roots keep their
admission rules.

With directfs off, stock Gofer remains host root. Use an ID-mapped mount for
every writable slot, including scratch and staged writable credentials.
Clone the pinned source nonrecursively with `open_tree(OPEN_TREE_CLONE)`,
apply `MOUNT_ATTR_IDMAP` to the detached mount, and publish it with
`move_mount`. No writable slot may fall back to an ordinary bind. Runed
needs `CAP_SYS_ADMIN` in the host user namespace and every writable source
must be on a filesystem that supports ID-mapped mounts. Ext4 on Linux 6.1
supports this. Tmpfs needs Linux 6.3 or later.

Map on-disk UID/GID 1000 to 1000 and a dedicated unused host UID/GID X to 0.
X is the runed constant 59999, and the host reserves it. X cannot be 0 or 1000
and must not own unrelated files, run a host service, or belong to a real
account. A create as mapped root is owned by X on disk. A create as 1000 is
owned by 1000. The host rejects ownership changes to other IDs and denies
access to unmapped root- or foreign-owned `0600` files through the writable
slot. The guest can see success for a chown that the host refused. Check the
backing inode, not that return value. X-owned files can persist in the
group's home. This is weaker than QEMU's unprivileged virtiofsd. Do not
enable `--host-uds=open`, which grants Gofer host credential-changing
capabilities. [Linux mount ID maps][idmaps] [Gofer capabilities][gofer-caps]

## One attached turn carries MCP and proxy traffic

```text
agent ── Unix socket ──► turn-init (new) ── attach ──► relay (new) ──► routd socket
agent ── loopback TCP ─► turn-init (new) ── attach ──► relay (new) ──► egress proxy
```

Create the container with `--network none`, no published ports, no TTY and
`--log-driver=none`. Keep Docker stdin open and attach stdin, stdout and stderr
before start. Docker's non-TTY framing keeps stderr separate. Run one bounded
Yamux session over the attached byte stream with fixed stream types for
control, MCP and proxy traffic. The launcher opens the agent's Unix socket at
`/run/ipc/gated.sock` on a private 16 MiB `/run/ipc` tmpfs, mode `0700`. It
opens the local HTTP proxy endpoint on `127.0.0.1`. It gives the child a fresh
stdin pipe and no transport FDs.
Discard the agent's stdout and keep only capped stderr. [Docker attach][docker-api]

Runed alone opens the Docker connection. It forwards only the attached data
through a private socketpair to one unprivileged relay per turn. The relay
runs as the QEMU bridge's host UID/GID with no Docker group, capabilities,
Docker FD or daemon credentials. Each MCP stream dials only the routd socket
selected by the rendered IPC mount in the trusted turn IPC directory. The
relay accepts no path, handle or principal from the guest. The listener binds
the folder, topic and attested sender. routd checks the relay's host `SO_PEERCRED`
(`routd/mcp.go:764-802`, `ipc/ipc.go:390-405`). Attach binds the sandbox, not an
individual process. No host Unix socket or FD travels into the sandbox.

The relay serves proxy streams with the same `egress.Proxy` policy as QEMU
and resolves names in runed's network. Neither Docker nor runsc gives the
sandbox an uplink, gateway, DNS forwarder, host link or IPv6 route. No service
on the host or another turn is reachable directly, even with proxy variables
removed. No host TCP listener opens for MCP or the proxy. The relay and
launcher acknowledge their own readiness over the attach channel. A bind
failure, missing routd socket, relay exit or timeout gives zero agent starts.
The launcher waits for runed's start permission after those checks. A closed
attach or relay control stream closes all streams and active proxy connections.

## Docker owns the turn limits and exit status

```text
Turn.Handle ──► Docker name (new) ──► Docker cgroup (new) ──► limits and stats
                                    │
                                    └──► wait and inspect ──► outcome and log
```

Use the Engine equivalent of `docker run --runtime=runsc --network none`.
Set `--memory` (`-m`) from `RUNED_GUEST_MEM`, keeping its MiB/`M`/`G` grammar.
Set `--memory-swap` to the same byte count to disable swap. Set `--cpus` from
`RUNED_GUEST_SMP` and `--pids-limit=512`. The PID cap applies to host tasks,
not the count of processes emulated by the Sentry. Docker sets up and owns
the turn cgroup via its runtime stack. The kernel enforces the limits for
Sentry, Gofer, workload and charged tmpfs together. Runed never writes a
cgroup. Check host capacity for memory times `MAX_CONCURRENT_AGENTS` plus a
reserve for runed and its relays. The turn cgroups are not children of the
runed service's memory limit. A one-core quota can expose two guest CPUs.
[Docker limits][docker-limits] [Linux cgroup v2][cgroup] [Runsc CPU count][runsc-cpu]

Use the manager's context for preparation and execution. Mark a missed
deadline terminal before signaling PID 1 with `docker kill --signal=TERM`.
The launcher forwards the signal to the agent process group. After the bounded
grace, use `docker kill` to end the container. A zero exit during grace does not
clear the timeout. The launcher runs as PID 1 and reports the agent status
it reaps. Require an integer status from 0 to 255 from Docker wait for the
captured container ID. Inspect the same ID and match its name, ownership
labels and terminal status. Require the
launcher's completion status to match for a clean exit. A successful API
call, absent or malformed status, wrong identity, or missing launcher
completion does not establish a successful turn. Agent exit 78 is terminal.
Other nonzero agent exits keep current retry behavior.

Use the existing redacted group log, capped stderr and last-line failure
reason. Report daemon and runtime errors separately from agent stderr. Keep
timeout, duration, exit source, substrate and handle in the spawn/exit audit
and metrics. Read raw memory usage from Docker stats for the turn cgroup while
it lives. Log the highest observed sample as `sandboxSampledPeakKiB`, or
unknown without a sample. Do not call it `memory.peak`, PSS or QEMU guest
memory. QEMU keeps its existing console and memory probes. Agent answers
still go through MCP only.

## One reap handles exit, Kill and restart

```text
record ──► staging and relay (new) ──► named Docker turn (new)
  ▲                                             │
  └──────── same reap ◄── exit, Kill, timeout, restart
```

Bind cancellation to the admitted handle before `StartSpawn` and rendering
(`runed/manager.go:187-201`, `runed/manager.go:288-319`). `Kill` cancels even
before runtime registration. Serialize create, attach and start permission
with kill for that handle. A successful kill cannot be followed by an agent
start. Keep the manager's killed outcome.

Persist an atomic private record before the first acquisition. Use
`Turn.Handle` as the container name. On create, label the container with
`arizuko.instance` and `arizuko.run` for the configured instance and run ID.
Never derive the instance identity from a path or take it from an agent.
After create, address Docker calls by the immutable container ID. To kill by
handle, look up the name and verify ownership labels before `docker kill`.
An absent or already stopped owned container is a no-op. API failures and
foreign name collisions are errors. Never kill the Docker client as a
substitute for killing the container. Keep stopped containers until exit is
collected. Do not use `--rm` or a restart policy.

Use one idempotent reap on normal exit, start failure, cancellation, Kill and
startup. Revoke the relay first. Its private control FD closes if runed dies,
so the relay shuts down without saving or reusing its PID. Stop any live owned
container, remove it through Docker, and confirm absence before unmounting
staging slots. Retain the record and slot if ownership, removal or unmount
cannot be verified. A lost create reply is not proof of absence: that record stays quarantined,
holding its slot, until its staging is gone. Preserve and
report proven inert files that cannot be safely removed. At startup list all
containers, including stopped ones, for the configured instance with a run
label. Reap owned containers even if runed died before saving the Docker ID.
Preserve unrelated containers and state. The manager expires orphan rows
separately.

Changing selection is a stopped-instance operation. Drain runed and prove the
old backend empty, including Docker label inventory when leaving gVisor.
Then change the setting, regenerate and restart. Keep both backends' records
under instance state visible to either selected mode. A runtime never reaps
foreign records. Reject live or unverifiable foreign state before listening
and name the backend the operator must use to reap it. QEMU needs no Docker
socket for that check. A missing root or record differs from an unreadable or
corrupt one. A sweep log alone does not prove cleanup
(`runed/vmrecord.go:144-176`, `runed/qemu.go:847-859`). Proven inert files do
not block readiness or occupy a slot.

## Equivalent in operation does not mean equivalent in isolation

Systrap runs a user-space Linux kernel (the Sentry) and a file-serving
Gofer. It does not boot an independent guest kernel behind KVM. Its host
kernel and Sentry/Gofer form a different trust boundary, with no
hardware-enforced VM boundary between the turn and the host. Keep QEMU
for deployments that require that boundary. [gVisor security model][security]

The Sentry implements a subset of the Linux ABI. Matching mount and turn
behavior does not promise every syscall, ioctl, nested namespace, browser
sandbox or device works. Admit tools on tested behavior. Neither startup
latency nor syscall, file and network overhead is a parity promise.
Measure those on the same release and workload. No hardware-device
passthrough or QEMU guest-kernel diagnostics are available in this mode.
[gVisor application compatibility][compat]

## Implementation plan and gates

1. **Qualify the host Docker path without KVM.** Use disposable hosts with
   the intended Compose settings on the target Engine versions. Require the
   pinned stock release, effective ID maps, and no privileged mode or host
   networking.

   - Verify the backing inode owner after both a UID/GID 1000 create and a
     mapped-root create through an actual writable slot. Require 1000 and X
     respectively. Reopen and rename in a `0700` home. Read and write the
     staged `0600` credential without changing its mode. Keep a root-owned
     and a foreign-owned `0600` file unreadable through the mapped mount.
     Attempt an unmapped chown and require the host inode to keep its owner
     even if the guest reports success. Do not infer the result from guest
     UID or Gofer credentials.
   - Inspect the mounts dockerd and the sandbox actually use. Replace an
     original source after pinning but before Docker starts the container.
     Require the original pinned inode or an abort. Require a destination
     below a persistent writable bind to be relocated or refused before
     Docker create, including when a tenant plants a symlink. Verify that
     the launcher refuses a bad final destination before starting the agent.
     An `inspect` result that echoes the request is not evidence.
   - Put a writable submount under a read-only source fixture. Verify that
     Docker does not import it, that the staged and sandbox binds are private
     toward the guest, `ro,nodev,nosuid` on the staged side and `ro` in the sandbox, and that a write to an otherwise
     writable file fails with `EROFS` through both. The separately rendered
     `0600` `auth.json` must keep its own writable mount and change its source.
   - Inspect the Docker-owned cgroup from the host. Require Sentry and Gofer
     placement, requested `memory.max` and `pids.max`, zero `memory.swap.max`,
     and a one-core `cpu.max` with `RUNED_GUEST_SMP=1`. Require a nonzero live
     memory sample from Docker stats and two guest CPUs on a runner with at
     least two available CPUs. Test a host budget below the configured total.
   - Use the release image. Verify PID 1's UID/GID, the private attach stream,
     socket identity and loopback-only network. Require the relay and turn to
     fail to connect to Docker. Require no readiness with a missing runtime,
     `runc` registered as `runsc`, a wrong binary or arguments, or a failed
     sandbox probe.

2. **Freeze the QEMU baseline and share the host inputs.** Add the one
   contract below with QEMU as its first adapter. Share safe pinning and
   cleanup, proxy policy and the turn log writer. Gate on the QEMU contract
   and `go test ./runed -short`. Keep QEMU-specific boot and vsock tests.

3. **Deliver and reap one Docker turn.** Add Docker create, attach, start,
   wait and kill behind the unchanged port. Gate on both contract cases,
   including cancellation during create. Kill only runed after Docker creates
   the container but before runed saves its Docker ID. Repeat with a live turn
   and a running relay, and with an exited container. Require the relay to
   exit when runed's control FD closes. Require startup to find the labeled
   container, clear staging and preserve a known-live unrelated container.
   Keep gVisor unavailable until qualification and the contract pass.

4. **Wire selection, preflight and deployment.** Make generation, startup
   and image pruning agree. Protect the selected backend's release image or
   export and refuse to prune an artifact in use. Gate on
   `go test ./compose ./cmd/arizuko -short` and both contract cases under
   generated service settings. Repeat the runtime, mount and limit gates
   under generated Compose. Require no HTTP listener for wrong-mode, missing
   prerequisites, unreadable or corrupt state including QEMU records, or a live
   foreign resource. A resource that cannot be reaped does
   not block readiness; it holds a launch slot. With
   isolation resources gone, require readiness, a free slot, and preserved
   and reported inert files. Confirm only gVisor runed gets the Docker socket
   and gVisor gets no KVM devices.

5. **Close the operator surface.** Update repository and operator docs.
   Gate on `make build && make lint && go test ./... -short`, both contract
   cases, and throwaway-instance tests on each substrate. Claude, Codex
   and Pi must each start the selected harness, make a real MCP tool call
   and deliver the expected reply. The packaged `agent-browser` must launch
   Chromium with the shipped settings, load a fixture page, read its marker
   and produce a screenshot (`ant/Dockerfile:169-174`). Any failed or skipped
   check blocks release. Record startup latency and host memory.

### One contract exercises both real runtimes

`TestRuntimeContract` uses one guest fixture and assertion body. Only
setup, constructor and backend resource inspection differ. On an isolated
KVM runner use
`ARIZUKO_RUNTIME_CONTRACT=1 go test -json ./runed -count=1 -run '^TestRuntimeContract$/^qemu$'`.
On an isolated Linux VM with no `/dev/kvm`, run the same command with
`^gvisor$` as the subtest filter. Each gate requires a pass event for its
named subtest. Missing prerequisites are failures in this mode. A skip in
the short suite or a privileged benchmark is not deployment evidence.

- Hand the fixture the same rendered env and opaque input. Check byte
  parity, EOF, handler dispatch and read-only file and directory binds.
  Check persistent writes and their owner. For gVisor check the UID/GID map
  at the published slot and refusal of unsafe nested destinations. For QEMU
  check nested binds and destination pinning across replacement. Both reject
  symlink sources and check final destination identity. From the
  agent root, check the overlay, `/run/ipc` and `/dev/shm` bounds and that no
  separate `/run` tmpfs is visible. Open both ends of a PTY and verify shared
  writable `mmap` on disk-backed `/tmp`. The next turn sees fresh scratch.
  Trigger an actual tool OOM. The harness must report it and finish the turn.
- Run two concurrent turns in the same folder with different topics and
  attested senders. Use overlapping calls whose grants make one succeed and
  the other return an authorization denial. Assert the host peer UID and
  confirm a wrong-UID connection reaches routd's peer check and fails there.
  A staged host socket is not reachable.
- Check allowed HTTP and CONNECT, a denied name, a wildcard private-address
  refusal and an explicitly allowed model gateway. Remove proxy variables.
  Direct IPv4, DNS/UDP, other turns and IPv6 must still fail. Probe a known-live
  service on the host and a routable fixture. QEMU must exercise its link and
  forwarding filters. gVisor must have no interface but loopback and no Docker
  DNS route. Occupy the proxy address with a healthy responder and require
  zero agent starts on bind failure. Also require zero starts if readiness is
  pending at deadline. With the proper proxy the positive cases must pass.
- Pause a manager-admitted turn after `StartSpawn` and before runtime
  registration. Complete `Manager.Kill`, resume rendering and require a
  killed row and zero agent starts. Also check repeated kill after launch.
- Check clean exit, retryable error, exit 78 as terminal, and loss of the
  launcher or missing completion as a failed turn. For gVisor reject an absent
  or malformed Docker wait status and a wait/inspect ID mismatch even with
  HTTP success. Expire the deadline, let the agent exit zero during grace, and
  require a terminal timeout. Assert capped and redacted logs, a
  substrate-tagged exit and distinct memory labels. Restart and check that
  no turn process, listener, network resource, bind or slot remains. Check
  scratch cleanup except for proven inert files retained and reported by safe
  cleanup.

[hetzner]: https://docs.hetzner.com/cloud/servers/faq/
[debian]: https://sources.debian.org/src/docker.io/26.1.5%2Bdfsg1-9/
[docker-api]: https://docs.docker.com/reference/api/engine/version/v1.41/
[docker-bind]: https://docs.docker.com/engine/storage/bind-mounts/
[docker-limits]: https://docs.docker.com/engine/containers/resource_constraints/
[install]: https://gvisor.dev/docs/user_guide/quick_start/docker/
[runsc-flags]: https://github.com/google/gvisor/blob/60faa657ca99f3398e04c8dbc580a848df20f2f2/runsc/config/flags.go
[gofer-caps]: https://github.com/google/gvisor/blob/60faa657ca99f3398e04c8dbc580a848df20f2f2/runsc/cmd/gofer.go#L45-L67
[runsc-mount]: https://github.com/google/gvisor/blob/60faa657ca99f3398e04c8dbc580a848df20f2f2/runsc/cmd/sandboxsetup/gofer_mount.go#L349-L389
[runsc-cpu]: https://github.com/google/gvisor/blob/60faa657ca99f3398e04c8dbc580a848df20f2f2/runsc/sandbox/sandbox.go#L1526-L1559
[idmaps]: https://docs.kernel.org/filesystems/idmappings.html
[cgroup]: https://docs.kernel.org/admin-guide/cgroup-v2.html
[security]: https://gvisor.dev/docs/architecture_guide/security/
[compat]: https://gvisor.dev/docs/user_guide/compatibility/

## Decisions

Owner, 2026-12-09: "fin" — build it, with the recommendation on each question.

1. gVisor is an explicit opt-in per instance; QEMU stays the default.
2. The first release supports Linux x86-64 Compose on a cgroup v2 host only.
3. A one-core CPU quota is accepted when the guest sees two CPUs.
4. A tool OOM that kills the whole gVisor turn blocks release: the harness must
   survive and report the tool's failure, as it does on QEMU.
