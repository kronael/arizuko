---
status: draft
---

# specs/9 — data model and later features

What arizuko's state is, tier by tier, the product asks of 2026-11-30, and which unsigned features wait for later approval.

Phase 9 opened in 2026-05 as a three-action platform program: MCP+REST
unification, data-model sharpening, and git-as-truth. Two of the three have
since resolved elsewhere. Persistent machines, identity-held accounts and
local service discovery also wait here for explicit contract approval.

| Spec                                                               | Status  | Hook                                                                                                                                                                                                                                          |
| ------------------------------------------------------------------ | ------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| [2-data-model.md](2-data-model.md)                                 | draft   | the cold / warm / hot tier model — the vocabulary `CLAUDE.md` and `specs/CLAUDE.md` lean on for "every cold-tier entity is a resreg resource"                                                                                                 |
| [7-configurable-autocalls.md](7-configurable-autocalls.md)         | draft   | operator-extensible `<autocalls>`: a DB-backed resreg resource layered over the four builtins, with two bounded kinds (`template`, `query`)                                                                                                   |
| [20-group-machine-size.md](20-group-machine-size.md)               | draft   | each group sizes its own guest with `mem`, `smp` and `timeout` keys in its `container_config`, tmpfs derived from `mem`, the host check per turn against `MemAvailable` (`L513`); build when a measured group needs more than 2 GB or 2 vCPUs |
| [21-state-transitions.md](21-state-transitions.md)                 | partial | Every work-producing write schedules its next transition; due keys replace polling scans.                                                                                                                                                     |
| [54-agent-machine.md](54-agent-machine.md)                         | draft   | Persistent root and optional background processes; 8–15 engineering days estimated; storage, reset and power contracts need approval.                                                                                                         |
| [55-identity-held-credentials.md](55-identity-held-credentials.md) | draft   | Canonical personal payer and model enrollment; 12–20 engineering days estimated; billing, token exposure and internal funding need approval.                                                                                                  |
| [56-identity-held-tools.md](56-identity-held-tools.md)             | draft   | Explicit human-account selection for tools; 5–8 engineering days estimated after the identity join; consent, audit and revocation need approval.                                                                                              |
| [59-local-daemons.md](59-local-daemons.md)                         | draft   | Shared package declarations and socket discovery; 15–25 engineering days estimated; bootstrap, store enrollment and remote authorization need approval.                                                                                       |
| [60-world-memory.md](60-world-memory.md)                           | draft   | A world's shared facts live in `/var/lib/share/facts/`; `/recall-memories` reads them after the folder's own and `/find` writes there on request. Skills and the manual only; 1–2 days.                                                       |
| [61-connectors-resource.md](61-connectors-resource.md)             | draft   | Connectors become rows of a routd resreg resource, so a package can ship one; `connectors.toml` is deleted. A contract change; 3–5 days; build when a package must install a connector.                                                       |
| [62-whisper-package.md](62-whisper-package.md)                     | partial | Speech to text ships as the `whisper` service package on the in-repo `sidecar/whisper` image, replacing the host `whisper.service`. routd calls `/inference` (`L979` fixed); the package, `L514` and `L437` remain.                           |
| [64-repo-improver.md](64-repo-improver.md)                         | partial | The `improver` package opens one simplify, speed or tests pull request a day on one repo, from the `improve` find mode in `kronael/tools`; no new arizuko code.                                                                               |
| [65-graded-replies.md](65-graded-replies.md)                       | planned | The reply ceiling follows the question: 200 chars for a short question, 1,500 for an explicit ask, 500 otherwise, counted over the whole turn; measured 60–80-word answers to 4-word questions.                                               |

## The order of work

The owner asked for six products on 2026-11-30: shared memory, one interface
to chat with different agents, a shared MCP and skills gateway, ephemeral
machines for agents, an inference gateway, and voice to text. Three need a
new spec, 60 to 62. The other three are built or have their spec already:
the `/me` portal is the shared interface; every turn already runs on its own machine
(`8/41-qemu-substrate.md`); the `litellm` package is the inference gateway
and no instance enables it yet.

1. Finish phase 7 first: the `7/61` core cuts land, and the `7/26` and
   `7/60` live checks run. Nothing below rebases onto an unlanded core cut.
2. Start the 14-day soak of `8/42-dynamo-over-postgres.md` and run the live
   items of `8/41-qemu-substrate.md`. Both are operator time, and every
   product runs on them.
3. Run the four checks of `8/60-minimum-arizuko.md` on p7test and retire it
   into the docs.
4. `62-whisper-package.md`. routd now calls the host whisper's `/inference`
   (`L979` fixed); the package and the host-unit retirement remain.
5. `60-world-memory.md`. Skills only, and every guest already mounts the
   share.
6. Enable the `litellm` package on krons, an owner action on a live
   instance: one Claude, one Codex and one pi turn through the gateway, each
   with a cost row from `GET /v1/cost?turn_id=`.
7. `61-connectors-resource.md`, after sign-off on the contract change.

Deferred, not ordered: `20-group-machine-size.md`, `54-agent-machine.md`,
`55-identity-held-credentials.md`, `56-identity-held-tools.md`,
`59-local-daemons.md`, `7-configurable-autocalls.md`, and the Go rewrite of
ant, which has no spec yet.

## Where the other two actions went

**MCP+REST unification** was pulled forward into active phase 5 —
`resreg/README.md` is the mechanism,
`resreg/README.md` the
rollout. It is shipped, not pending.

**Git as truth is rejected, not deferred.**
`resreg/README.md` decided the opposite:
the SQLite DB is authoritative and YAML manifests are a transport
dump/import — `pg_dump`/`pg_restore` for the cold tier — with no DB→YAML
sync, no startup-apply, no SIGHUP reload. Committing a `dump` to git
is fine; a continuously-synced git working tree is not the model.

## Deleted 2026-08-02

| was                                     | why                                                                                                                                                                                        |
| --------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `3-git-as-truth.md`                     | the rejected approach above, and built on "the gateway is the only git writer" — `gated`/gateway was deleted at v0.50.0. No git-writing code was ever written.                             |
| `4-data-ingestion-curation-eventing.md` | an open-questions doc premised on git-as-truth shipping, which self-disclaimed as not a vehicle for future work.                                                                           |
| `6-functions.md`                        | 574 lines on a `functions` primitive spawned by a new `fnspd` host daemon bridging **containerized `gated`** to systemd-user. `gated` is gone and `fnspd` never existed outside this file. |

If the functions primitive revives, it needs a fresh spec against
`routd`/`runed`, not a revert — the execution model it assumed no longer
exists.
