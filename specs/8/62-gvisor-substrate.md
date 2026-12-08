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
The manager, hold executor, agent protocol, routd authorization and store
schema stay unchanged. The selector is static instance infrastructure.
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
  job: Construct the selected runtime and reject foreign live state.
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
- path: runed/gvisorbundle.go (new)
  job: Map staged artifacts into a private OCI bundle.
  names: ['config.json']
  never: Open original tenant paths or serialize Stdin.
- path: runed/vmtree.go (changed)
  job: Own safe staging for both transports.
  names: ['Turn.Mounts']
  never: Derive guest mounts from directory contents.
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
  job: Supply the common per-link filter and proxy launch policy.
  names: ['Turn.Egress']
  never: Derive grants or use host-mode networking.
- path: runed/qemu.go (changed)
  job: Use the common link policy and turn log.
  names: ['NewQemuRuntime']
  never: Construct a runsc sandbox.
- path: runed/gvisorstate.go (new)
  job: Record owned resources and reconcile them through one reap.
  names: ['Turn.Handle', 'RUNED_VM_DIR']
  never: Signal a PID without proving ownership.
- path: runed/gvisorcgroup.go (new)
  job: Enforce and sample the sandbox resource budget.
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

The daemon image contains one release-pinned, checksum-verified `runsc`
and its matching sidecars. It runs with `--platform=systrap` and no
platform selector. Ptrace carries higher syscall interception costs. The
gVisor KVM platform requires the device this mode exists to avoid.
[gVisor platform guidance][platform] [gVisor installation][install]

Before HTTP readiness, gVisor checks the binary and required options,
rootfs and its image environment, safe bind and ownership clamp, private
namespaces, IPv6 seal and firewall, proxy executable, and delegated cgroup
controllers. It verifies all configured link slots and the memory budget
at the concurrency limit. A bounded disposable sandbox probes the actual
service confinement, cgroup placement, mounted-file write ownership,
bridge and proxy readiness. A missing capability, failed probe or incomplete
reap is a startup error that names the failed requirement. QEMU retains its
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

Use the existing host staging and cleanup boundary (`runed/vmtree.go:216-294`).
Resolve sources below tenant-writable roots and all staging targets with
`safefs.Pin` (no symlink in any component). Pin both ends before binding.
Each OCI bind uses a separate root-owned staging slot, keyed by mount order.
The host path to that slot never traverses an earlier writable bind. runsc
mounts those in guest-path order. It may not follow a symlink to a nested
destination or look up the original tenant path after pinning. Apply
read-only at the host bind and OCI
mount. No writable submount, special device, suid or shared propagation
may cross a read-only family. Trusted operator roots keep their existing
mount admission rules.

Use the same unpacked release rootfs as a host-read-only lower layer.
`--overlay2=root:memory,size=64m` covers the root, not persistent mounts.
Set `--directfs=false` so the Gofer, not the Sentry, serves writable binds.
`/tmp` is fresh disk-backed scratch, `/run` is 64 MiB, `/run/ipc` 16 MiB,
`/dev/shm` 128 MiB, and the root's temporary writable layer 64 MiB. The
OCI process runs as agent UID/GID 1000 with no capabilities, no extra
groups, and no privilege gain. Persistent writes must use the existing
unprivileged host identity (`container/runner.go:101-114)) and honor
host per-file permissions. The Gofer must have no host-root identity
or capabilities that bypass this clamp. A request to create or
chown as host root or an unrelated owner must fail.

The OCI user namespace is the proposed clamp. A single mapping for UID
1000 will not start the rootful Gofer, which starts as namespace UID 0.
Qualify a separate unprivileged mapping for the Gofer and a mapping from
agent UID 1000 to the host file owner. Neither may map host UID 0 or permit
Gofer-owned writes into the persistent share. Preflight must prove the
effective credentials and write behavior for the pinned release. If they
cannot be proven, stop at the qualification gate. Guest-only UID checks
and a root Gofer are not substitutes.
[Gofer launch][gofer] [gVisor filesystem][filesystem]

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
`runsc create --pass-fd`. Neither end listens on the host. A guest launcher
serves the same in-sandbox Unix socket. It opens one bounded Yamux stream
for each MCP connection over the donated FD. The host bridge dials
only the socket fixed by the rendered IPC mount, and accepts no guest path,
handle or principal. A stream offers no host FD passing.

The bridge runs at the same host UID/GID as the QEMU bridge. routd still
checks host `SO_PEERCRED` and selects the turn's folder and sender from its
own bound context (`routd/mcp.go:764-802`, `ipc/ipc.go:651-663`).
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
replies. Drop forwarding unconditionally on this link. Verify the proxy is
ready within the turn context before starting the agent. Its policy is
unchanged even on `*`. Only the proxy resolves names using runed's network.
Loopback remains private
for agent tools. [gVisor networking][network]

## One deadline and one cleanup path

```text
record ─► binds + link + proxy + MCP ─► sandbox (new) ─► outcome + log
  ▲                                              │
  └──────────── same reap ◄── exit, Kill, timeout, restart
```

Use the manager's context deadline (`runed/manager.go:215-226`) for
preparation and execution. There is no second run timer. Signal the agent
process group on deadline so it can finish within the bounded stop grace,
then forcibly remove all sandbox processes. The
confirmed agent exit is authoritative, not the runsc launcher status.
Exit 78 and deadline expiry remain terminal. Clean exit, retryable failures,
cancellation and operator kill retain the same manager-visible behavior.

`RUNED_GUEST_MEM` keeps the MiB/`M`/`G` syntax. For gVisor it is the hard
cgroup v2 memory budget per sandbox,
including Sentry, Gofer, workload and charged tmpfs. Set swap limit to zero.
Move runed into a daemon leaf before enabling the memory and process
controllers at its private cgroup root. Create one turn leaf and set the
limits before launching anything in it. runsc children must remain in that
leaf. Refuse a host or service limit that cannot cover memory ×
`MAX_CONCURRENT_AGENTS` and reserve for runed and the host-side helpers.
Use `RUNED_GUEST_SMP` as a CPU quota in core units. The VM's guest-kernel
OOM order and balloon reports are not available. Read cgroup peak before
cleanup. Report it as cgroup memory, not as the QEMU guest peak or as PSS.
[Linux cgroup v2][cgroup]

Use the existing redacted group turn log, capped stderr and last-line
failure reason. Discard agent stdout. Log a runsc diagnostic separately
from agent stderr, and record timeout, duration, exit source, substrate and
handle under the same spawn/exit audit and metrics. Report host PSS from
live sandbox processes, sampled before teardown, and label absent samples
unknown. QEMU retains its console and guest memory probes. Agent answers
still cross MCP only.

Persist the handle and all deterministic resource names in an atomic
private record before acquiring any resource. Use an instance-private
runsc state root. Stamp any process identities with PID and start time or
reap through the owned cgroup. Never signal on a bare PID. Normal exit,
start failure, cancellation, `Kill(handle)` and startup use the same
idempotent teardown. Serialize start and kill for the handle. Revoke traffic
first, stop the sandbox and helpers, verify the cgroup empty, then remove
the OCI state, link/rules, staged binds and scratch. Keep the record if any
resource remains. Startup reconciles OCI state and cgroups as well as the
records, including death during create. It must not serve with an
unreconciled turn. The manager still expires orphan rows separately.

Changing the selection is a stopped-instance operation. Drain and stop
runed, empty the selected backend's runtime state, change the key, regenerate
and restart. A foreign-backend record is a startup refusal with instructions
to reap under its own backend. No hot switch and no recovery via a second
runtime in the same process.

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
   the intended Compose confinement. Gate on effective Gofer credentials,
   owner-only create, reopen, rename and chown, refusal of foreign ownership,
   enforced cgroup limits with Sentry and Gofer in the turn leaf, sealed
   veth and IPv6, and a working donated Unix stream. Stop if the probe
   needs host-root writes, host networking, host cgroups or privileged mode.
2. **Freeze the QEMU baseline and share the host inputs.** Add the one
   contract below with QEMU as its first adapter. Share staged binds, proxy
   policy and the turn log writer. Gate on the QEMU contract and
   `go test ./runed -short`. Keep QEMU-specific boot and vsock tests.
3. **Deliver and reap one OCI turn.** Add bundle, MCP relay, link, cgroup
   and lifecycle behind the unchanged port. Gate on both contract cases,
   including timeout during create and restart with an orphan. Keep gVisor
   unavailable to operators until this gate passes.
4. **Wire selection, preflight and deployment.** Make generation, startup
   and image pruning agree. Gate on `go test ./compose ./cmd/arizuko -short`
   and both contract cases under generated service settings. Require
   wrong-mode, missing prerequisite and foreign-state startup refusals
   before HTTP opens. Confirm the gVisor case has no KVM devices.
5. **Close the operator surface.** Update repository and operator docs.
   Gate on `make build && make lint && go test ./... -short`, both contract
   cases, and an agent smoke test in a throwaway instance on each backend.
   Record startup latency, host memory, and which harness and browser
   checks pass. Publish operator reference changes at release closeout.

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
  sources and targets, and pinning across source replacement. Check fresh
  scratch on the next turn and the overlay, tmpfs, shm and memory bounds.
- Run two concurrent turns. Each sees only its own MCP socket and sender
  binding. Complete overlapping MCP sessions. Assert the real host peer
  UID and reject the other turn, a wrong peer UID and a staged host socket.
  The backend-specific CID and FD probes support these common assertions.
- Check allowed HTTP and CONNECT, a denied name, a wildcard private-address
  refusal and an explicitly allowed model gateway. Remove proxy variables.
  Direct IPv4, DNS/UDP, host services, other turns and IPv6 must still
  fail. A failed proxy readiness check must not launch the agent.
- Check success, ordinary error, terminal exit, missing completion signal,
  deadline and repeated `Kill`. Assert capped and redacted logs, a
  substrate-tagged exit and distinct host memory labels. Kill runed during
  preparation and while a turn is live. Restart and check that no turn
  processes, listeners, network rules, binds, scratch or handle survive.
  A stale identity must not kill an unrelated process.

[hetzner]: https://docs.hetzner.com/cloud/servers/faq/
[docker]: https://docs.docker.com/engine/release-notes/28/
[platform]: https://gvisor.dev/docs/user_guide/production/
[install]: https://gvisor.dev/docs/user_guide/install/
[gofer]: https://github.com/google/gvisor/blob/master/runsc/container/container.go
[filesystem]: https://gvisor.dev/docs/user_guide/filesystem/
[pass-fd]: https://github.com/google/gvisor/blob/master/runsc/cmd/create.go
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
3. If the Gofer cannot pass the ownership gate with the pinned runsc, do we
   stop the feature or plan a different file transport? Recommend stopping
   and bringing back that result. The host ownership clamp is part of the
   QEMU contract (`runed/qemu.go:709-754`).
