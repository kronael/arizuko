---
status: draft
---

# gVisor turn substrate

gVisor runs one arizuko turn in one Linux sandbox without hardware virtualization.
This proposal awaits owner sign-off.

## Hosts without KVM need a turn substrate

Hetzner Cloud [does not expose nested virtualization][hetzner]. runed
constructs the QEMU runtime at startup and refuses a host where it cannot
open `/dev/kvm` (`runed/cmd/runed/main.go:57-69`,
`runed/qemuhost.go:125-136`). The same instance layout and turn inputs
need to work there without switching to an ordinary Linux container.

## Where it fits

```text
                          ┌──► QEMU ──────────────────┐
Manager ── Turn ──► Runtime                          ├──► egress proxy
                     │    └──► runsc / Systrap (new) ─┘
                     │                    │
         startup selection (new)    MCP bridge (new)
                                          │
                                        routd
```

The [QEMU spec](41-qemu-substrate.md) §"The seam" owns the port. Both
production types implement the same `Run(ctx, Turn) RunResult` and
`Kill(handle) error` (`runed/runtime.go:31-56`). No method, field or wire
change needs approval. `renderTurn` still renders the whole envelope once.
The manager coordinates cancellation across rendering and launch. The hold
executor, agent protocol, routd authorization and store schema stay unchanged.
The selector is static instance infrastructure.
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
  job: Select before readiness and dispatch the host bridge re-exec.
  names: ['NewRuntime', 'GVisorBridgeMain']
  never: Render a turn or fall back.
- path: runed/gvisorhost.go (new)
  job: Qualify the selected daemon environment before serving.
  names: ['NewGVisorRuntime(cfg, folders) (Runtime, substrate.Profile, error)']
  never: Substitute a flag check for the sandbox probe.
- path: runed/qemuhost.go (changed)
  job: Share the memory-size grammar and image environment reader.
  names: ['RUNED_GUEST_MEM', 'RUNED_ROOTFS_DIR']
  never: Apply QEMU's 2 GiB initrd exclusion to runsc.
- path: runed/gvisor.go (new)
  job: Drive the OCI sandbox lifecycle.
  names: ['Run(ctx, Turn) RunResult', 'Kill(handle string) error']
  never: Render policy or use the Docker API.
- path: runed/manager.go (changed)
  job: Bind cancellation to the admitted handle before rendering.
  names: ['Manager.Run', 'Manager.Kill']
  never: Interpret substrate state.
- path: runed/gvisorbundle.go (new)
  job: Map staged artifacts into a private OCI bundle.
  names: ['config.json']
  never: Open original tenant paths or serialize Stdin.
- path: runed/vmtree.go (changed)
  job: Own safe staging for both transports.
  names: ['Turn.Mounts']
  never: Derive guest mounts from directory contents.
- path: runed/vmrecord.go (changed)
  job: Distinguish missing, unreadable and corrupt QEMU state.
  names: ['RUNED_VM_DIR']
  never: Report unverified state as empty.
- path: runed/gvisormcp.go (new)
  job: Bind the donated FD to one host socket.
  names: ['GVisorBridgeMain']
  never: Accept guest addresses or principals.
- path: runed/cmd/turn-init/main.go (new)
  job: Serve the guest MCP socket and supervise the agent.
  names: ['/usr/local/libexec/turn-init', '/run/ipc/gated.sock']
  never: Open host sockets or change MCP payloads.
- path: go.mod (changed)
  job: Pin OCI types and the Yamux multiplexer.
  names:
    ['github.com/opencontainers/runtime-spec', 'github.com/hashicorp/yamux']
  never: Embed runsc.
- path: go.sum (changed)
  job: Verify those module versions.
  names: []
  never: Own runtime configuration.
- path: runed/gvisornet.go (new)
  job: Own the private veth and sandbox network namespace.
  names: ['RUNED_TAP_SUBNET', 'RUNED_PROXY_PORT']
  never: Route to another interface.
- path: runed/vmnet.go (changed)
  job: Supply the common filter and wait for the proxy that owns the listener.
  names: ['Turn.Egress']
  never: Derive grants or use host-mode networking.
- path: egress/cmd/egress/main.go (changed)
  job: Confirm readiness on the inherited turn channel after starting the listener.
  names: ['egress']
  never: Change the proxy policy or its public health check.
- path: runed/qemu.go (changed)
  job: Use the common link policy and turn log.
  names: ['NewQemuRuntime']
  never: Construct a runsc sandbox.
- path: runed/gvisorstate.go (new)
  job: Record owned resources and reconcile them through one reap.
  names: ['Turn.Handle', 'RUNED_VM_DIR']
  never: Signal a PID without proving ownership.
- path: runed/gvisorcgroup.go (new)
  job: Delegate controllers and verify runsc's placement and resource limits.
  names: ['RUNED_GUEST_MEM', 'MAX_CONCURRENT_AGENTS']
  never: Write outside runed's delegated subtree.
- path: runed/turnlog.go (changed)
  job: Label both runtimes' diagnostics and memory in one writer.
  names: ['container-*.log', 'Host memory (PSS)', 'sandboxPeakKiB']
  never: Treat an unconfirmed exit as success.
- path: runed/turnlog_test.go (changed)
  job: Check the common log writer and backend-specific memory labels.
  names: ['TestTurnLog']
  never: Use real secrets.
- path: Dockerfile (changed)
  job: Install verified runsc and the static turn launcher.
  names: ['runsc', 'gvisor-bin/', 'turn-init']
  never: Register a Docker runtime or download at daemon startup.
- path: NOTICE (changed)
  job: Record the packaged runtime and linked dependency attribution.
  names: ['gVisor', 'Yamux']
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
  names: ['hostPssKiB', 'sandboxPeakKiB']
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
`/dev/kvm`, `/dev/vhost-vsock`,
`/dev/net/tun` and its kernel path. No Docker socket, host-wide privileged
mode, host PID/network namespace, or automatic fallback. Initial gVisor
support targets Linux x86-64, rootful Docker Engine 28 or later without
daemon user-namespace remapping, and cgroup v2. Compose gives only runed
`cgroup: private` with `security_opt: [writable-cgroups=true]` in gVisor
mode. Helm remains QEMU-only. [Docker Engine release notes][docker]

The daemon image contains checksum-verified `runsc release-20261012.0`
and its matching sidecars. Startup rejects any other runsc version. Use
`--platform=systrap` with no operator platform selector. Another release
must pass qualification before use. [Pinned runsc source][runsc]
[gVisor platform guidance][platform] [gVisor installation][install]

Before HTTP readiness, gVisor checks the binary and required options,
rootfs and image environment, private namespaces, IPv6 seal, firewall,
proxy executable and delegated controllers. It verifies the link slots and
memory budget at the concurrency limit. A bounded disposable sandbox probes the
service confinement, cgroup placement, safe bind and ownership clamp,
launcher and MCP bridge, and proxy readiness. A missing capability, failed
probe or unresolved isolation resource blocks startup. QEMU retains its
device, kernel, virtiofsd clamp, TUN and memory checks.

## The turn envelope has the same meaning on both substrates

```text
Turn.Mounts ──► pinned staging binds ──► OCI mounts (new) ──► agent
Turn.Env / Stdin ──► OCI launcher / stdin (new) ────────────► agent
```

| Field (`runed/runtime.go:41-56`) | gVisor delivery                                                                                                                                                                                                               |
| -------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `Handle`                         | Run ID keys the private OCI ID, record, cgroup and teardown. No container identity enters the port.                                                                                                                           |
| `Folder`                         | Resolve the existing group log path. It does not choose a grant, UID or MCP identity.                                                                                                                                         |
| `Mounts`                         | One OCI bind for each staged file or directory at its rendered guest path, with the same `RO` value and parent-before-child layering. `/run/ipc` denotes the private socket described below.                                  |
| `Env`                            | Start with the same rootfs image environment. Overlay `Turn.Env` without mutating it. Add only the per-turn proxy variables and existing Node proxy shim. Launch the same validated `ARIZUKO_AGENT` entrypoint as guest-init. |
| `Stdin`                          | Pipe the exact bytes then EOF. Keep the payload out of the bundle, argv and raw runtime logs.                                                                                                                                 |
| `Egress`                         | Start the same proxy with the rendered names, model-gateway allowance and wildcard/private-address policy. It never consults grants.                                                                                          |

Share the source pinning and cleanup boundary (`runed/vmtree.go:216-294`).
Use `safefs.Pin` below tenant-writable roots and for staging targets. Each
OCI source is a root-owned staging slot bound from pinned descriptors, with
no lookup through an earlier writable bind. That pins the source only.
Install mounts parent before child. Reject any symlink in a nested destination
and keep the final attachment bound to the pinned destination through
installation. A path check before runsc's own symlink resolution does not
qualify. If the pinned mount no longer serves the rendered path, fail
preparation. [Runsc mount setup][runsc-mount]

Stage gVisor mounts as non-recursive, private binds so only rendered mounts
cross the boundary. Set `ro,nodev,nosuid` on read-only host binds and their
OCI mounts. A recursive bind with a top-only read-only remount cannot
enforce that rule. A separately rendered writable mount keeps its own
mode, including `/home/node/.codex/auth.json` (`runed/mounts.go:162-176`).
Pi uses the exact file mount and the `ro` flags in guest mountinfo
(`ant/src/pi.ts:235-252`). Trusted roots keep their mount admission rules.

Use the same unpacked release rootfs as a host-read-only lower layer.
`--overlay2=root:memory,size=64m` covers the root, not persistent mounts.
Set `--directfs=false` so the Gofer, not the Sentry, serves writable binds.
`/tmp` is fresh disk-backed scratch with shared writable `mmap`.
`/dev/shm` is 128 MiB and PTY allocation works. There is no separate
`/run` tmpfs in the agent root. QEMU's 64 MiB `/run` belongs to the
initramfs (`kernel/guest-init/main.go:321-326`, `kernel/guest-init/main.go:476-504`).

The OCI process runs as UID/GID 1000 with no capabilities, extra groups
or privilege gain. QEMU serves the writable share as host
`RunUID():RunUID()` (`runed/qemu.go:709-723`). The gVisor file server
must serve writable shares with that effective and filesystem UID/GID
and no capability that bypasses host file permissions or assigns host
root or foreign ownership. In a user namespace started by rootful runsc,
stock Gofer starts as namespace UID/GID 0 with file capabilities. It creates
a file before applying the requested owner. A map or final host stat alone
does not establish the clamp. [Gofer launch][gofer] [Gofer capabilities][gofer-caps]
[Gofer creation][gofer-create] [gVisor filesystem][filesystem]

## MCP has one socket and no routable endpoint

```text
agent ── /run/ipc/gated.sock ──► guest relay (new)
                                       │
                         donated socketpair FD (new)
                                       │
routd ◄── fixed turn socket ◄── host UID bridge (new)
```

QEMU pins the vhost-assigned CID before its bridge will dial
(`runed/vmctl.go:276-307`). With gVisor the binding is the other end of a
private Unix stream socketpair given to exactly one sandbox with
`runsc create --pass-fd`. Neither end listens on the host. Bind the daemon
image's static `/usr/local/libexec/turn-init` into the guest at the same path,
read-only. The rootfs comes from the separate agent image (`Makefile:307-327`).
The launcher serves the socket on a private 16 MiB `/run/ipc` tmpfs owned
by UID/GID 1000 with mode `0700`. It opens one bounded Yamux stream
for each MCP connection over the donated FD. The host bridge dials
only the socket fixed by the rendered IPC mount, and accepts no guest path,
handle or principal. A stream offers no host FD passing.

The bridge runs at the same host UID/GID as the QEMU bridge. routd still
checks host `SO_PEERCRED`. The specific routd listener, not the shared
bridge UID, selects the turn's authorization context and attested sender
(`routd/mcp.go:764-802`, `ipc/ipc.go:390-405`).
The dedicated FD binds the sandbox, not an individual guest process.
Host Unix socket passthrough is off (`--host-uds=none`), so another
turn's endpoint or a host daemon cannot be reached through a staged share.
The launcher closes the transport FD in the agent child. Teardown closes
all streams. A missing socket or bridge fails preparation. [runsc create][pass-fd]

## The proxy is the only IP path

```text
runsc netstack (new) ── private veth (new) ──► filtered host endpoint
                                                       │
                                             per-turn egress proxy
```

Use `runsc --network=sandbox` with a dedicated network namespace, one
point-to-point veth, and no bridge, default route, NAT, DNS server or host
network passthrough. Reuse the QEMU proxy arguments and host filter
policy (`runed/vmnet.go:82-104`, `runed/vmnet.go:234-291`).
Before either peer comes up, seal IPv6 on both ends and disable it in the
sandbox. Install the interface-scoped IPv4 default drop with an exception
for the pinned source IP to the host proxy IP and TCP port, plus its
replies. Drop forwarding unconditionally on this link. The launched proxy must
confirm over an inherited FD that it owns the listener and is ready to
serve. Wait under the turn context and fail on child exit, bind failure or
cancellation before agent start. An HTTP 200 from the endpoint does not
identify the child (`container/egress.go:72-92`, `egress/proxy.go:151-165`).
Only the proxy resolves names using runed's network. Loopback remains
private for agent tools. [gVisor networking][network]

## One deadline and one cleanup path

```text
record ─► binds + link + proxy + MCP ─► sandbox (new) ─► outcome + log
  ▲                                              │
  └──────────── same reap ◄── exit, Kill, timeout, restart
```

Bind the manager's turn cancellation to the run handle at admission,
before `StartSpawn` and rendering (`runed/manager.go:187-201`,
`runed/manager.go:288-319`). `Kill` cancels that context even before a
runtime record exists. Serialize runtime registration and start with
`Kill(handle)` so a successful kill cannot be followed by an agent
start. Keep the manager's killed outcome and the existing port.

Use the manager's deadline for preparation and execution. Signal the agent
process group on deadline, then forcibly remove all sandbox processes after
the bounded stop grace. Deadline expiry stays terminal even if the agent
then exits zero. `turn-init` runs as PID 1 and propagates the status of the
agent it reaps. Launcher failure without an agent status never returns
success. Require a successful `runsc wait` and one JSON result with the
expected OCI ID and an explicit integer `exitStatus` from 0 to 255.
The wait command's own zero status is not the turn result. Missing or
invalid results fail the turn. Agent exit 78 is terminal and ordinary
nonzero exits retain the existing retry behavior.
[Runsc wait][runsc-wait]

Move runed into a daemon leaf, then delegate `cpu`, `memory` and `pids`
under its private cgroup v2 root. Supply the turn path and resource limits
in OCI `linux.cgroupsPath` and `linux.resources`. runsc alone creates and
limits the sandbox leaf and places Sentry and Gofer in it. A pre-created
leaf skips runsc's general limit setup on the pinned release. runed verifies
effective placement and limits before agent start and reads `memory.peak`
before teardown. [Runsc placement][runsc-placement] [Runsc limits][runsc-limits]
[Linux cgroup v2][cgroup]

`RUNED_GUEST_MEM` keeps the MiB/`M`/`G` syntax and caps Sentry, Gofer,
workload and charged tmpfs together. Set OCI memory-plus-swap equal to the
memory limit so `memory.swap.max` is zero. Refuse a host or effective
service limit below memory × `MAX_CONCURRENT_AGENTS` plus the reserve
for runed and its helpers. `RUNED_GUEST_SMP` sets a CPU quota in core units.
Unlike QEMU's `-smp`, quota does not set the exact guest CPU count. On the
pinned release a one-core quota exposes two CPUs when at least two are
available. [Runsc CPU count][runsc-cpu]

Measure whether a tool OOM leaves the harness alive to report the kill, as
QEMU does (`specs/8/41-qemu-substrate.md:711-719`). Losing the turn blocks
release unless the owner accepts that difference.

Use the existing redacted group turn log, capped stderr and last-line
failure reason. Discard agent stdout. Log a runsc diagnostic separately
from agent stderr, and record timeout, duration, exit source, substrate and
handle under the same spawn/exit audit and metrics. Report host PSS from
live sandbox processes, sampled before teardown, and label absent samples
unknown. Label the cgroup peak separately from PSS and QEMU guest memory.
QEMU retains its console and guest memory probes. Agent answers
still cross MCP only.

Persist the handle and deterministic resource names in an atomic private
record before acquisition. Use an instance-private runsc state root.
Launch the proxy, bridge and other host helpers in one recorded per-turn
helper cgroup, separate from the runsc-owned leaf. Each belongs to it from
process birth, before any PID can be saved. Never signal on a bare PID.
Normal exit, start failure, cancellation, `Kill(handle)` and startup use
one idempotent teardown. Revoke traffic, stop the sandbox and helpers,
verify both cgroups empty, then remove the OCI state, link, rules and
staged binds. Keep the record for live or unverifiable isolation resources.
After proving those gone, release the record and slot. Preserve and report
any files that cannot be safely removed. The manager still expires orphan
rows separately.

Changing the selection is a stopped-instance operation. Drain and stop
runed, empty the selected backend's runtime state, change the key, regenerate
and restart. Before HTTP opens, check both backends' state, including
existing QEMU records. A missing root or record differs from an unreadable
root or an unreadable or corrupt record. The QEMU sweep's log alone does
not prove cleanup (`runed/vmrecord.go:144-176`, `runed/qemu.go:847-859`).
Reconcile the selected backend's records, cgroups and runtime state,
including interrupted creation. Refuse readiness on live foreign state or
unverifiable isolation resources and tell the operator which state to reap
under its own backend. Proven inert files do not block readiness or occupy
a slot. No hot switch or second runtime in the same process.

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

1. **Qualify the pinned runsc without KVM.** Use a disposable service with
   the intended Compose confinement. Stop if any check fails or needs
   host-root file serving, host networking, host cgroups or privileged mode.

   - Verify the Gofer clamp at the file server. Inspect its host effective
     and filesystem UID/GID, UID/GID maps and effective and retained
     capabilities. Verify ownership at creation before any chown. Create,
     reopen and rename in a `0700` home and read/write an existing `0600`
     staged credential without changing modes. Require create and chown for
     host root or a foreign owner/group to reach the Gofer and fail there.
     Guest-side denial alone does not count.
   - Under a writable parent mount, first prove nested file and directory binds
     land at their rendered paths. Require a symlink component to fail preparation.
     Replace a checked path before final installation and verify the
     attachment still uses the intended pinned destination or aborts without
     mounting at the replacement. Check the actual mount, not the precheck.
   - Put a writable child mount under a read-only source fixture. Verify its
     mount is not inherited, the host backing bind is private and
     `ro,nodev,nosuid`, and the guest sees `ro` in mountinfo. Verify a write to
     an otherwise writable file fails with `EROFS` through both host and guest
     binds. Verify the separately rendered `0600` `auth.json` is its own
     writable mount and changes its staged file.
   - Under the intended service settings, verify both sandbox processes'
     placement, `memory.max`, zero `memory.swap.max`, and a one-core
     `cpu.max` with `RUNED_GUEST_SMP=1`. Read a nonzero `memory.peak` from
     the sandbox leaf before teardown. Observe the guest reports two CPUs
     on a runner with at least two available CPUs. Make an undersized Compose
     service memory limit fail preflight for that limit.
   - Use the production exported rootfs and the daemon's bound launcher.
     Verify PID 1 runs as UID/GID 1000 and serves the first MCP connection
     over the donated FD. Verify the veth filter and IPv6 seal.

2. **Freeze the QEMU baseline and share the host inputs.** Add the one
   contract below with QEMU as its first adapter. Share safe pinning and
   cleanup, proxy policy and the turn log writer. Gate on the QEMU contract and
   `go test ./runed -short`. Keep QEMU-specific boot and vsock tests.

3. **Deliver and reap one OCI turn.** Add bundle, MCP relay, link, cgroup
   and lifecycle behind the unchanged port. Gate on both contract cases,
   including timeout during create. For each gVisor host helper, confirm
   it is alive immediately after launch before a PID can be recorded.
   Kill only the runed process and confirm the helper is still alive before
   restarting runed in the same service namespaces. Require startup to
   remove the helper and its turn resources while preserving a known-live
   unrelated process. Repeat recovery with a live turn. Keep gVisor
   unavailable to operators until qualification and the contract pass.

4. **Wire selection, preflight and deployment.** Make generation, startup
   and image pruning agree. Gate on `go test ./compose ./cmd/arizuko -short`
   and both contract cases under generated service settings. Repeat the
   cgroup checks, including undersized service memory, with generated Compose.
   Require no HTTP listener for wrong-mode, missing prerequisites, unreadable
   or corrupt state including QEMU records, a live foreign resource, or a
   selected resource that cannot be reaped. With isolation resources gone,
   require readiness, a free slot, and preserved and reported inert files.
   Confirm gVisor has no KVM devices.

5. **Close the operator surface.** Update repository and operator docs.
   Gate on `make build && make lint && go test ./... -short`, both contract
   cases, and throwaway-instance tests on each substrate. Claude, Codex
   and Pi must each start the selected harness, make a real MCP tool call
   and deliver the expected reply. The packaged `agent-browser` must launch
   Chromium with the shipped settings, load a fixture page, read its marker
   and produce a screenshot (`ant/Dockerfile:169-174`). Any failed or
   skipped check blocks release.
   Record startup latency and host memory.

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
  parity, EOF, handler dispatch, and nested read-only file and directory
  binds. Check persistent writes and their owner, rejection of symlink
  sources and targets, and pinning across source replacement. From the
  agent root, check the overlay, `/run/ipc` and `/dev/shm` bounds and that
  no separate `/run` tmpfs is visible. Open both ends of a PTY and verify a
  shared writable `mmap` writes through disk-backed `/tmp`. The next turn sees
  fresh scratch. Trigger an actual tool OOM and require the harness to
  report it and finish the turn, subject to owner acceptance above.
- Run two concurrent turns in the same folder with different topics and
  attested senders. Use overlapping calls whose grants make one succeed
  and the other return an authorization denial. Assert the host peer UID
  and confirm a wrong-UID connection reaches routd's peer check and fails
  there. A staged host socket is not reachable.
- Check allowed HTTP and CONNECT, a denied name, a wildcard private-address
  refusal and an explicitly allowed model gateway. Remove proxy variables.
  Direct IPv4, DNS/UDP, other turns and IPv6 must still fail. Require the
  link filter to drop a direct connection to a known-live service on the
  on-link host IP at a different port. Independently exercise and observe
  the forwarding drop with a routable test fixture. Occupy the proxy
  address with a healthy responder and require bind failure with zero
  agent starts. Also require zero starts if readiness is still pending
  when the turn context ends. With the proper proxy, the positive cases
  must still pass.
- Pause a manager-admitted turn after `StartSpawn` and before runtime
  registration. Complete `Manager.Kill`, resume rendering and require a
  killed row and zero agent starts. Also check repeated kill after launch.
- Check clean exit, retryable error, exit 78 as terminal, and loss of the
  launcher or missing completion as a failed turn. For gVisor reject
  missing, malformed or wrong-ID wait results even with CLI status zero.
  Expire the deadline, let the agent exit zero during grace, and require a
  terminal timeout. Assert capped and redacted logs, a substrate-tagged
  exit and distinct memory labels. On restart check that no turn processes,
  listeners, network rules, binds or slot remain. Check scratch cleanup
  except for proven inert files retained and reported by safe cleanup.

[hetzner]: https://docs.hetzner.com/cloud/servers/faq/
[docker]: https://docs.docker.com/engine/release-notes/28/
[platform]: https://gvisor.dev/docs/user_guide/production/
[install]: https://gvisor.dev/docs/user_guide/install/
[runsc]: https://github.com/google/gvisor/tree/60faa657ca99f3398e04c8dbc580a848df20f2f2
[gofer]: https://github.com/google/gvisor/blob/60faa657ca99f3398e04c8dbc580a848df20f2f2/runsc/container/container.go#L1745-L1756
[gofer-caps]: https://github.com/google/gvisor/blob/60faa657ca99f3398e04c8dbc580a848df20f2f2/runsc/cmd/gofer.go#L45-L67
[gofer-create]: https://github.com/google/gvisor/blob/60faa657ca99f3398e04c8dbc580a848df20f2f2/runsc/fsgofer/lisafs.go#L613-L636
[runsc-mount]: https://github.com/google/gvisor/blob/60faa657ca99f3398e04c8dbc580a848df20f2f2/runsc/cmd/sandboxsetup/gofer_mount.go#L364-L420
[runsc-placement]: https://github.com/google/gvisor/blob/60faa657ca99f3398e04c8dbc580a848df20f2f2/runsc/container/container.go#L393-L433
[runsc-limits]: https://github.com/google/gvisor/blob/60faa657ca99f3398e04c8dbc580a848df20f2f2/runsc/cgroup/cgroup_v2.go#L130-L152
[runsc-cpu]: https://github.com/google/gvisor/blob/60faa657ca99f3398e04c8dbc580a848df20f2f2/runsc/sandbox/sandbox.go#L1526-L1559
[runsc-wait]: https://github.com/google/gvisor/blob/60faa657ca99f3398e04c8dbc580a848df20f2f2/runsc/cmd/wait.go#L168-L190
[filesystem]: https://gvisor.dev/docs/user_guide/filesystem/
[pass-fd]: https://github.com/google/gvisor/blob/60faa657ca99f3398e04c8dbc580a848df20f2f2/runsc/cmd/create.go#L92
[network]: https://gvisor.dev/docs/user_guide/networking/
[cgroup]: https://docs.kernel.org/admin-guide/cgroup-v2.html
[security]: https://gvisor.dev/docs/architecture_guide/security/
[compat]: https://gvisor.dev/docs/user_guide/compatibility/

## Open questions

1. Is a sandbox without the KVM boundary acceptable on Hetzner Cloud?
   Recommend explicit opt-in and keeping QEMU as the default. The port
   stays unchanged either way (`runed/runtime.go:31-56`).
2. Is Linux x86-64 Compose on a cgroup v2 host sufficient for the first
   release? Recommend deferring Helm and other platforms until the no-KVM
   Compose deployment passes the same contract as QEMU
   (`compose/compose.go:1158-1212`).
3. Is a one-core CPU quota sufficient if `RUNED_GUEST_SMP=1` exposes two
   CPUs on gVisor? Recommend accepting the documented quota semantics
   because the host budget remains one core. [Runsc CPU count][runsc-cpu]
4. If a tool OOM kills the entire gVisor turn, is that acceptable?
   Recommend blocking release because QEMU lets the harness survive and
   report the tool's failure (`specs/8/41-qemu-substrate.md:711-719`).
