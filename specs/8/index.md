---
status: active
---

# specs/8 — enterprise hardening and agent compositions

The trust layer — the hardening that makes arizuko survive a regulated
buyer's security review. Phase 5 builds the surfaces; this phase makes them
defensible. Group compositions and the minimum runtime also belong to this phase,
and so do the gVisor substrate and the store server under them.
The installed package contract lives in [EXTENDING.md](../../EXTENDING.md#installing-packages).

| Spec                                                       | Status  | Summary                                                                                                                                                                                                                                                                                                                                                                        |
| ---------------------------------------------------------- | ------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| [40-groups-without-agents.md](40-groups-without-agents.md) | shipped | Every group runs a command: `agent` names it, `ant` by default; `0` is refused like any non-name.                                                                                                                                                                                                                                                                              |
| [42-dynamo-over-postgres.md](42-dynamo-over-postgres.md)   | partial | Driver, protocols, message search and SQL deletion are built; the store server is external. PostgreSQL-backed ExtendDB policy enforcement and race conformance pass, on SQLite and DynamoDB Local too. Remaining, all live: the soak, `make test` wall time, transaction latency and `EXPLAIN`, the opposite-order body on PostgreSQL-backed ExtendDB, the daemon image build. |
| [60-minimum-arizuko.md](60-minimum-arizuko.md)             | draft   | What a core-only instance must do: four acceptance checks, each owned by another spec.                                                                                                                                                                                                                                                                                         |
| [62-gvisor-substrate.md](62-gvisor-substrate.md)           | planned | The turn substrate: one gVisor sandbox per turn, without KVM.                                                                                                                                                                                                                                                                                              |

## Scope note

`D` is a channel-flavoured historical exception that bled in before the
phase `resreg/README.md` split was clean. Per-platform adapter behaviour belongs next to
the daemon (`slakd/README.md`), not in a phase-8 spec; future
channel-specific items go there.

## Deleted 2026-08-02

| was                          | why                                                                                                                                                                                                                                          |
| ---------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `00-finalise-plan.md`        | a pre-split meta-plan to carve `gated` into `routerd`/`agent-runnerd`/`mcp-hostd`. `gated` was deleted outright at v0.50.0; the specs it sequenced now live in `5/`.                                                                         |
| `F-audit-stream.md`          | proposed `ipc_audit`. Migration `0066` consolidated `ipc_audit` + `cli_audit` into the per-daemon **`audit_log`**, specced in `audit/README.md`. Superseded.                                                                                 |
| `G-slack-multi-workspace.md` | unbuilt Slack OAuth multi-workspace, and channel-specific by the scope note above — belongs in `slakd/README.md` if it revives.                                                                                                              |
| `H-per-daemon-secrets.md`    | claimed `<DAEMON>_CHANNEL_SECRET` had shipped. It never existed (zero code hits), and `CHANNEL_SECRET` itself is retired — adapters now exchange an ES256 service token via `AUTHD_SERVICE_KEY`.                                             |
| `Z-egred-mitm.md`            | 593 lines proposing HTTPS-MITM on an `egred` daemon that was never built, premised on `gated`. Its own opening quoted `EXTENDING.md` _rejecting_ MITM, then reintroduced it. The per-turn `egress` proxy (`egress/README.md`) is the answer. |

There is no secret-broker spec in this phase: the broker is specced in
`EXTENDING.md`.

## Deleted 2026-11-07

| was                        | why                                                                                                            |
| -------------------------- | -------------------------------------------------------------------------------------------------------------- |
| `39-programmable-turns.md` | A workflow is messages between groups under ACLs and routing, as `ipc/README.md` § "Who may call what" states. |

## Deleted 2026-11-30

| was                        | why                                                                                                                                                                                                                                                                      |
| -------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `A-hierarchical-skills.md` | Declined. Its premise, a `resolve` skill that reads every SKILL.md frontmatter on each turn, is gone: no `ant/skills/resolve/` exists, and each harness lists the skills itself.                                                                                         |
| `E-encryption-at-rest.md`  | The shipped half, `secrets.value` sealed under the `SECRETS_KEY` keyring, is documented in `SECURITY.md` and `store/README.md`. The deferred half named `messages.db`; the store is DynamoDB over PostgreSQL, and its disk encryption is the operator's (`SECURITY.md`). |
| `X-sso-saml.md`            | OIDC login through Dex is built, and Dex connects SAML and OIDC providers, so authd needs no SAML code. SCIM deprovisioning is not built; `authd/README.md` states the gap and when to build it.                                                                         |

## Deleted 2026-12-16

| was                       | why                                                                                                                                                                                                         |
| ------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `41-qemu-substrate.md`    | The QEMU substrate is removed; gVisor is the only turn substrate. The port and its `Turn` vocabulary now live in `runed/README.md` § "The port carries one rendered turn", and the egress rules in `SECURITY.md`. |
