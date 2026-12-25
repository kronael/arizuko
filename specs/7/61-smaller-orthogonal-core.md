---
status: shipped
---

# specs/7/61 — smaller, orthogonal components

A phase-7 task to remove integration code and give each remaining concern one owner.
The task covers ant, upstream login, the core component boundaries, turn control
and the hot paths.

## State on 2026-12-01

| Section                        | Outcome                                                                                     |
| ------------------------------ | ------------------------------------------------------------------------------------------- |
| 1. ant environment integration | declined for phase 7: no pinned harness reads a shared declaration; the Go ant is phase 8   |
| 2. upstream broker for login   | declined: Dex stays optional (`authd/README.md`)                                            |
| 3. core component cuts         | declined until a measured incident names one; each would be its own spec                    |
| 4. turn control                | cuts 1 to 3 built                                                                           |
| 5. hot paths                   | two passes built; A6, B2, B6, B7, B8, B9 and B10 declined, with the reasons in that section |

Nothing in this spec waits on code.

## The owner asks for less machinery

Owner, verbatim:

> it would be mostly ideal if we could give arizuko integration in the environment. but i agree today its best if its ts.

> still you should try to make it smaller have this as a task for 7/ … where we want to also try to replace the oauth layer if we can and simplify everything we have into more orthogonal components

The owner later moved the language question out of this spec: "it makes not much
sense to have ant in typescript after all … have the rewrite for 8/ not 7/". A Go
ant that drives the `claude`, `codex` and `pi` CLIs is phase 8. This task tests
which responsibilities the environment or an upstream component can take over,
whatever language ant is written in.

All source measurements below use detached commit
`9be919983c1f2c60772631cc2eab5b4f67b6039e`, measured 2026-11-08.
Counts include blank lines and comments. Production counts exclude test filenames.
Sections 1 to 3 end in a decision not to build. Sections 4 and 5 record the cuts
the owner approved and their state.

## Each cut keeps the product contract

Candidate ownership after the cuts:

```text
┌────────────────────────────┐
│ environment (changed)      │
│ trusted MCP and hooks      │
└──────────────┬─────────────┘
               │ configuration (changed)
┌──────────────▼─────────────┐
│ harness                    │
└──────────────┬─────────────┘
               │ events
┌──────────────▼─────────────┐
│ ant (changed)              │
│ turn and policy            │
└──────────────┬─────────────┘
               │ gated.sock
┌──────────────▼─────────────┐
│ routd (changed)            │
│ one address resolver       │
│ one placement renderer     │
└──────────────┬─────────────┘
               │ delivery
┌──────────────▼─────────────┐
│ channel adapter            │
└────────────────────────────┘

Dex ── upstream login ──► authd token issuer
native provider callbacks (removed only after owner approval)
```

The environment integrations are candidates, not claims about a supported standard.
Dex remains optional under `authd/README.md` § "Dex is an upstream broker, not
a replacement".
Core process composition belongs to [7/26-single-world-deployment](26-single-world-deployment.md).
The cuts here must preserve ownership when components share a process.

```yaml
- path: specs/7/61-smaller-orthogonal-core.md (new)
  job: record the task, measured boundaries, candidate deletions, and owner decisions
  names: [ant, authd, routd]
  never: approve a runtime contract or prescribe unmeasured replacement code
- path: specs/7/index.md (changed)
  job: list the spec and its state
  names: [status]
  never: report a status the spec does not hold
```

## 1. Ant can lose translations when the environment supplies them

### Measured current state

`ant/src/` contains **3,759 production lines in 20 TypeScript files** and
**3,478 test lines in 22 files**. The three harness files total 1,262 lines:
`claude.ts` 628, `codex.ts` 343, and `pi.ts` 291.
These files also implement credentials, continuity, and event reduction.
Their full size is not a deletion estimate.

`ant/src/mcp-servers.ts:30` declares one MCP server. It starts `socat` against
`/run/ipc/gated.sock`. All arizuko tools pass through routd's grant, hold, and
audit checks. Third-party tools arrive through that same gate.
The harness translations are:

| Concern            | Current translation                                                                                                                                           | Candidate cut                                                                                                           |
| ------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------- |
| MCP configuration  | Claude SDK `mcpServers` and `strictMcpConfig`, `ant/src/claude.ts:559`; Codex `mcp_servers.*` argv, `ant/src/codex.ts:58`; pi `mcp.json`, `ant/src/pi.ts:199` | Remove these renderers if each pinned harness consumes one trusted environment declaration.                             |
| Tool policies      | One `bindings` table, `ant/src/policy.ts:67`; Claude SDK hooks plus native settings hooks; Codex `hooks.json` through `policy-cli.js`; pi `pi-extension.ts`   | Remove format and event translations when a shared hook contract preserves the required effects. Keep the policies.     |
| Status and results | Each harness reduces its events to `Frame`, `ant/src/backend.ts:44`; one status extractor, `ant/src/index.ts:157`                                             | Keep reduction until the environment also supplies equivalent lifecycle events. MCP discovery alone removes none of it. |
| Turn submission    | `ant/src/mcp.ts` sends `submit_status` and `submit_turn`; `ant/src/index.ts:410` handles submission nudges and continuity                                     | Keep completion acknowledgement, usage, failures, and the nudge continuation. Final prose is not message delivery.      |

`mcp-servers.ts` is 45 lines. `policy.ts` is 178 lines, `policy-cli.ts` 40,
and `pi-extension.ts` 156. These are whole-file counts, not additive savings.
Pi's extension also guards native writes and configures model providers.
Claude's native settings are `ant/.claude/settings.json`; policy rows become
SDK callbacks through `claudeHooks` at `ant/src/claude.ts:283`.
Codex renders and writes hooks at `ant/src/codex.ts:296` and `:315`.

### Candidate cut and first measurement

Use a standard environment declaration for MCP discovery and a shared hook
contract when the pinned harnesses demonstrate both. Do not invent a fourth
configuration format and keep three translators behind it.
If the environment owns the trusted socket declaration, `injectMcpEnv` can also
disappear. The socket, grant checks, holds, and audit records must stay.

First record each pinned harness's behavior with the same socket and policy fixtures.
Measure tool discovery, tool names, eager availability, and attempts to add an
agent-written MCP server. The environment must preserve the exclusive gated socket.
Do not copy secret environment values into pi's MCP configuration.

For hooks, measure pre-call denial, input rewrite, post-call context injection,
Stop continuation, edit/write coverage, and background task completion.
`CODEX_HONOURS` currently excludes rewrite at `ant/src/codex.ts:283`.
Pi excludes Stop rows at `ant/src/pi-extension.ts:85`.
A shared spelling does not prove shared semantics.

Record removable function ranges, replacement lines, startup time, hook subprocess
count, and the same successful and refused calls through each installed harness.
Keep `policy.ts` as the declaration. Keep credentials, skills, prompt delivery,
steering, cancellation, deadlines, continuity, event reduction, and `submit_turn`
until a separately measured replacement supplies each responsibility.

**Decision (2026-12-01): not built in phase 7.** Each cut needs a pinned harness
that consumes one environment declaration or one hook contract, and none does:
Claude, Codex and pi each read their own MCP format and their own hook events.
A local standard without harness adoption is a fourth format with three
translators behind it. The owner moved ant's rewrite in Go to phase 8; that
rewrite meets the same question with the harnesses of its day.

## 2. An upstream broker can replace only the provider dance

### Measured current state

The decision in `authd/README.md` remains: Dex is an optional upstream broker.
Its historical classification measured about 345 replaceable lines, not the whole auth layer.
No new broker runtime experiment accompanies this draft.

Today's physical Go line counts are:

| Scope                     | Non-test files / lines | Test files / lines |
| ------------------------- | ---------------------- | ------------------ |
| `auth/`, direct children  | 14 / 2,331             | 24 / 4,144         |
| `auth/`, recursive        | 17 / 2,824             | 25 / 4,536         |
| `authd/`, direct children | 11 / 1,947             | 20 / 4,604         |
| `authd/`, recursive       | 16 / 2,962             | 21 / 5,136         |

The recursive `auth/` count includes `surrogate/` and the 33-line `authtest/`
support file. Surrogate credential exchange is a separate concern from user login.
The recursive `authd/` count includes its owned `authstore/`.

The six files that the retired `proxyd-cut` spec (git history) measured total **1,388 lines** at that commit:
`auth/oauth.go` 416, `authd/oauth.go` 429, `auth/es256.go` 224,
`auth/jwks.go` 196, `authd/sessions_resource.go` 79, and
`authd/signing_keys_resource.go` 44. `authd/dex.go` was **126 lines** there.
The four evaluator files total **1,072 lines**: `auth/authorize.go` 684,
`auth/acl.go` 107, `auth/delegate.go` 199, and `auth/scope.go` 82.

A narrower, reproducible candidate count covers ten native function bodies:

| Function locations                                         | Functions                                                       | Lines |
| ---------------------------------------------------------- | --------------------------------------------------------------- | ----- |
| `auth/oauth.go:69-122`, `:137-150`, `:232-356`             | Six `Exchange*` / `Fetch*` functions and `checkGitHubOrgMember` | 189   |
| `authd/oauth.go:202-270`, excluding separating blank lines | `googleCallback`, `githubCallback`, `discordCallback`           | 67    |
| Total                                                      | Ten function bodies                                             | 256   |

The 256-line count differs in scope from the historical 345-line classification of the proxyd-cut spec.
It includes callback prologues, dispatch calls, and admission checks that a replacement
must retain or supply. It excludes imports, route registration, buttons, and authorize URLs.
Neither number is a net deletion promise.

### Candidate cut and cost

If new evidence justifies a mandatory broker, delete the native exchange/userinfo
functions, callback wrappers, and provider-specific login wiring.
Use the existing Dex callback and the existing `dispatch` path.
The Dex client in `authd/oidc.go` already exists, so do not subtract it as newly added code.
Measure the actual patch after preserving the shared logic and adding required admission checks.

Keep signed CSRF state, PKCE cookies, safe returns, identity linking, scope snapshots,
and session issuance. Keep the ES256 mint and rotation, JWKS, refresh families,
service-token exchange, and the grant evaluator.
Relevant boundaries are `authd/oauth.go:279`, `authd/oauth.go:305`,
`authd/server.go:185`, `authd/server.go:209`, and `authd/http.go:164`.
`auth.PostForm` also serves Dex and surrogate credentials. Deleting native login
does not delete that shared transport or `auth/surrogate/`.

The cost is a required broker process, its supported persistent storage, connector
configuration, secrets, callback registration, upgrades, and an additional login dependency.
The measured connector limits of the proxyd-cut spec remain evidence for its decision, not fresh vendor claims.
Before reconsideration, pin and test the proposed Dex version and storage topology.
Measure idle memory, login latency, broker outage behavior, and the net repository deletion.

Prove Google verified-email/glob admission, GitHub organization admission and login-based
principals, Discord snowflake principals, account linking, and the same arizuko claims.
The native checks are `authd/oauth.go:219` and `:245`.
The Dex claims reader, `dexCallback` in `authd/oidc.go`, admits by the same verified-email list as Google.
Do not remove an admission rule merely to make the deletion larger.
Without new evidence and an owner decision, retain the optional broker.

**Decision (2026-12-01): declined.** Dex stays optional. The candidate deletion
is 256 lines of function bodies, the native callbacks enforce admission rules the
Dex claims reader does not read, and a required broker adds a process, its
storage, its secrets and a login dependency.

## 3. Core components need one owner per concern

### Measured current state

[ARCHITECTURE.md](../../ARCHITECTURE.md) is the component map.
The following inventory names source components, not a live instance's enabled services.
Go entrypoints come from `rg -l '^func main\(' --glob '*.go'`.

| Daemon or service         | Responsibility                                                                            |
| ------------------------- | ----------------------------------------------------------------------------------------- |
| `routd`                   | Message append, routes, prompt assembly, dispatch, outbound lifecycle, per-turn MCP host. |
| `runed`                   | Turn admission, isolated guest lifecycle, mounts, egress process, execution records.      |
| `authd`                   | Arizuko signing authority, OAuth login, sessions, signing keys.                           |
| `proxyd`                  | HTTP entry, proxy routes, identity headers, folder web and WebDAV access checks.          |
| `webd`                    | Web chat, route-token chat/webhooks, SSE.                                                 |
| `dashd`                   | Operator cockpit and management pages.                                                    |
| `onbod`                   | Onboarding gates, invitations, redemption.                                                |
| `timed`                   | Poll due tasks, enqueue task messages, request rescheduling through routd.                |
| `teled`, `discd`, `slakd` | Telegram, Discord, Slack adapters.                                                        |
| `emaid`, `whapd`          | Email and WhatsApp adapters; `whapd` uses TypeScript.                                     |
| `gitd`, `googd`           | GitHub events/replies and Google document comment threads.                                |
| `ttsd`, `sidecar`         | Speech synthesis and the whisper-cpp transcription image.                                 |
| `davd`, `vited`           | External WebDAV binary and Vite static origin; neither has a Go daemon entrypoint.        |

| Library or supporting component                                   | Responsibility                                                                                       |
| ----------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------- |
| `types`, `core`                                                   | Shared IDs, configuration, row and message types.                                                    |
| `objstore`                                                        | `Query` and `GuardedBatch` storage port and Dynamo-compatible implementation.                        |
| `store`, `authd/authstore`, `runed/runstore`, `chanlib/chanstore` | Owning entities and persistence operations.                                                          |
| `audit`, `obs`                                                    | Durable audit records and optional telemetry.                                                        |
| `auth`                                                            | Offline verification, middleware, grant evaluation, delegation, shared OAuth primitives.             |
| `resreg`                                                          | One management handler exposed through REST and MCP, with injected authorization.                    |
| `chanlib`, `chanreg`                                              | Adapter protocol/reliability and registered-channel delivery.                                        |
| `router`, `queue`                                                 | Pure route/prompt functions and folder scheduling.                                                   |
| `ipc`                                                             | In-process agent MCP tools and calls into routd.                                                     |
| `container`, `diary`                                              | Group/package asset setup and memory summary reads.                                                  |
| `groupfolder`, `mountsec`                                         | Folder containment and mount path checks.                                                            |
| `egress`, `substrate`, `mcpfw`                                    | Standalone egress proxy, substrate capability declaration, MCP filter. Arizuko does not run `mcpfw`. |
| `proxycfg`, `compose`, `theme`                                    | Caddy configuration reader, deployment generation, shared page CSS.                                  |
| `kernel`, `ant`, `anteval`, `cmd/arizuko`                         | Guest kernel/init, harness and skills, capability acceptance runner, operator CLI.                   |

### Candidate cuts, in value order

1. **Resolve a conversation address once.** `discd/bot.go:299` maps a thread to
   parent JID and topic. `routd/turns.go:57` reconstructs the thread JID for
   delivery accounting. `ipc/ipc.go:775` records outbound placement.
   `routd/mcp.go:514` and `routd/reads.go:50` decide read reach from JIDs.
   L716 measured false delivery nudges on five of six turns despite visible replies.
   Candidate: one core resolver consumes adapter-supplied parent/topic facts.
   Reads, stored delivery, and completion accounting consume that same address.
   Do not guess a parent from a thread snowflake or add a second routing table.
   Proof: replay parent-plus-topic and thread-JID inputs against the same stored
   conversation and obtain the same rows, delivery result, and authorization target.
   An unrelated chat and folder must remain refused.
   L761 also reports three refused history reads. Its own-chat exception failure
   remains unmeasured in the entry. Trace that failure before changing authorization.
   Normalization and route authorization require separate changes and evidence.

2. **Render delivery placement once.** `routd/turn/placement.go:30` supplies turn
   placement. Cross-chat `replyToId` placement also lives in `routd/mcp.go:289`.
   Text, documents, and voice enter the helper with different flags at
   `routd/mcp.go:284`, `:322`, and `:341`.
   L719 measured a file outside the thread opened for its turn.
   L720 measured five recovery replies in the channel root.
   Candidate: one placement function resolves explicit destination, named reply
   message, topic, and chat preference for every answering medium and progress notice.
   Transport-specific senders consume its result.
   Keep the explicit `replyToId` rule. The owner rejected a stored handoff origin
   because one recovery request can answer several conversations.
   Proof: identical placement fixtures for text, file, voice, progress, and retry;
   preserve an explicit foreign destination and root placement for ordinary sends.
   The patch must remove the second rule implementation, not just wrap both.

3. **Separate proxy transport from arizuko access checks.** `proxyd/main.go:99`
   and `:275` build reverse proxies. `proxycfg/caddy.go` renders the same stored
   routes for Caddy. `/auth/forward` already exists at `proxyd/main.go:330`.
   Current totals: proxyd has 1,960 production lines and 4,438 test lines;
   proxycfg has 121 production lines and 167 test lines.
   These totals include access checks that must stay.
   Candidate: exercise the `proxycfg/README.md` boundary with a fronting proxy, then delete only
   the transport implementation whose behavior that deployment proves equivalent.
   Preserve folder scoping, WebDAV write enforcement, transit proof, redirects,
   route order, optional authentication, and uncached authorization.
   Proof: run the same HTTP cases through each composition and compare responses,
   identity headers, access refusals, websocket behavior, latency, and idle memory.
   Record exact deleted functions and required configuration before any cutover.

Sources for the incident measurements: `.diary/20261108.md` entries L716, L719,
and L720; `BUGS.md` entry L761. These records describe distinct failures.
The draft does not claim one refactor fixes all four.

**Decision (2026-12-01): declined until a measured incident names a cut.** The
incidents above are from 2026-11-08. The local change for L761 admits mention
routes and the bound Discord thread, and its live report is the open item in
that entry. A resolver or a placement rule written now would rest on those
incidents and not on a current measurement. A cut that a new incident justifies
is its own spec with the proof named above.

Keep authn, authorization, resource handling, storage, and execution as separate
concerns. Keep one resource handler for REST and MCP.
Do not widen `objstore` or `runed.Runtime` to make consolidation convenient.
Keep `egress`, `substrate`, and `mcpfw` free of arizuko-internal imports.
Process count alone does not measure orthogonality.

## 4. Turn control has one owner for each fact

The owner approved three cuts of the turn-control code on 2026-11-23, with one
condition, verbatim: "yes go oc! if they dont cut important features". Sections
1 to 3 stay candidates and authorize no implementation.

| Cut | Change                                                            | State                                            |
| --- | ----------------------------------------------------------------- | ------------------------------------------------ |
| 1   | Delete the mid-turn steer chain that no production code reached   | done, `3bd8e6a79e2dcec9f44b22d1d0f98de40c564048` |
| 2   | One deferred turn state: `waiting_capacity` joins `pending_retry` | done, `6f56958aa8308383bdc29d541ca91042a8303fd8` |
| 3   | Delete the `model_pauses` entity; the operator retries a row now  | done, `294fd024d31cbfa983a6f9ecdfa97c57f553f692` |

Cut 3 leaves two facts, and each has one owner:

```text
guest ── submit_turn.provider_failure ──► routd refuse (changed)
                                             │ one guarded batch
                 ┌───────────────────────────┴───────────────┐
                 ▼                                           ▼
   turn_context: the attempt's facts             turn_control (changed)
                 │ the run returns               holds folders, has the reason
                 ▼                                           ▲
   pending_retry, cause, due time                            │
                 ▲                                           │
                 └──── turn_control retry (new) ─────────────┘
                       operator: REST, MCP, dashboard

model_pauses row, list, clear, CLI verb (removed)
```

```yaml
- path: store/turns/turn_control.go (changed)
  job: hold the breaker row and write a provider refusal and an operator retry
  names:
    - 'TurnControlState.Reason'
    - 'TurnControlState.Holds(folder string) bool'
    - 'RecordControlledProviderFailure(ctx, tc, controlBefore, controlAfter) (bool, error)'
    - 'RetryNow(ctx, control *TurnControlState, tc *TurnContext, now) (bool, error)'
  never: stores a second row for a refusal
- path: store/model_pauses.go (removed)
  job: the pause row; `RetireFolderTurns` moved to `store/turns/turn_archive.go`
  names: []
  never: read by admission
- path: resreg/resources/turn_control.go (new)
  job: declare the operator resource, list and retry
  names: ['TurnControlRow', 'list_turn_control', 'retry_turn_control']
  never: declares a table of its own
- path: routd/turn_control_resource.go (new)
  job: list the breaker and the deferred turns, and make one row due now
  names: ['mountTurnControl', 'turnControlPostBuild', 'turnControlHandler']
  never: launches a turn; the recovery tick does
- path: routd/turn/control.go (changed)
  job: record a refusal on the attempt and the breaker
  names: ['refuse(l, tc, reason, reset) error']
  never: reads or writes a pause row
- path: dashd/turn_control.go (new)
  job: show the waiting rows with one retry button for each row
  names: ['handleTurnControl', 'handleTurnControlRetry']
  never: writes routd's store
- path: cmd/arizuko/model_pauses.go (removed)
  job: the `model-pauses` verb
  names: []
  never: released a hold
```

### Measured premises of cut 3

The plan for cut 3 was a claim. Each premise was measured at
`aa4c7b371492a91602391cc821198adebf5efbaa` before the cut.

| Premise                                               | Result                                                                                                                                                                                                                                               |
| ----------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| No admission path reads `model_pauses`                | True. `admit` reads `turn_context` and `turn_control` only.                                                                                                                                                                                          |
| The `clear` action deletes the row and requeues none  | True. `TestModelPausesRESTMCPOperatorAndAuditParity` required an unchanged breaker after a clear.                                                                                                                                                    |
| `noteParked` reads the row                            | It stopped the typing indicator of a parked chat in the reporting folder. `TurnControlState.Holds` now answers that for every held folder.                                                                                                           |
| `refuse` reads the row                                | It carried `opened_at` and `attempts` into the next row. Nothing else used them.                                                                                                                                                                     |
| `refuse` and `RecordControlledProviderFailure` can go | False. They also record the refusal on the running attempt and open the breaker before the run returns, and tests pin both. They stay, without the pause row. Deferring the turn in the callback would release a guest that routd has not confirmed. |
| A stored `model_pauses` row breaks nothing            | True. `PrepareOwner` prepares the declared entities and reads no table list. The table stays in the store of a live instance and no code reads it.                                                                                                   |

The provider's reason moved to `turn_control.reason`, because an authentication
refusal ends its turn and leaves no deferred turn to carry it.

### What cut 3 removes for the operator

- `arizuko model-pauses list|clear`. REST, MCP and the dashboard keep the same
  resource, as they do for `dead_letters` and `pending_actions`.
- The fields `opened_at`, `attempts`, `evidence` and `queued_count` of the list.
  A deferred turn shows its own `retry_count` and `next_attempt_at`.
- The audit row of a retry is not in one batch with the write. The retry writes
  the breaker and the turn in one guarded batch, and resreg records the call
  after it.

### Measured size of cut 3

`git diff --numstat aa4c7b371492a91602391cc821198adebf5efbaa 294fd024d31cbfa983a6f9ecdfa97c57f553f692`,
Go files only: production code 359 lines added and 574 removed; test code 414
added and 617 removed. The plan estimated 520 production lines removed. The
difference is the operator resource, its dashboard page and the retry, which
the plan did not count, and `refuse`, which stays.

The hold scope of a provider refusal changed after this cut:
[9/21-state-transitions](../9/21-state-transitions.md) states it.

## 5. The hot paths get one write and the fewest reads

The owner approved the cuts of the merged core and store scan on 2026-11-29,
verbatim: "yes to all, cut all that is unused or serves no useful features". The
same day the owner set the target for an accept, verbatim: "it should be
typically 20 ms or so, or even 10", and widened the task to the layout of routd's
state. [9/21-state-transitions](../9/21-state-transitions.md) §"Hot paths: one
write and the fewest reads" holds the measured cost, the target layout, the
removed parts, the migration and the state of each step.

| Scan item                                             | State                                                                                                                                             |
| ----------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------- |
| L970, the accept waits for the append and a pass      | done, `6c8a99c6265bd4f944f3c96918a44a4c3bd7bb84`                                                                                                  |
| A3, `is_group` in the append batch                    | done, in the same commit                                                                                                                          |
| A11, route table read outside the append retry        | done, in the same commit                                                                                                                          |
| A8, only new pointer keys are put                     | done, `2dbaacb564191c98a854c0ed19ca55009fc14f26`                                                                                                  |
| A9, no item read before a `Put` that requires absence | done, in the same commit                                                                                                                          |
| A2, one policy read for each decision point           | done for the dispatch and the tool socket, `25a7a74d5cdf78127e0b50e755c9c9b8b88b7c4d`                                                             |
| A5, admission attributes in the admission write       | done for `addressed` and `trigger_msg_id`, `9a3c8fcacc17ebce9c809e56862d259842afd1e3`; the run return, `3062703da3a4542f66bdbb879a6a34305127fb86` |
| A1, snapshot files                                    | done, `d80c5f6841b58c6addf0571b5ce11cc4a6dc7a81`                                                                                                  |
| A13, the routd.DB forwarding layer                    | done, `26438d2938dd5a0aa5ec9ba644950e2c41b5f400`                                                                                                  |
| A12, functions only tests called                      | done, `4b2b20af042e26c326a5b6b5c600a4b12e82d0cf`                                                                                                  |
| A15, the executor registry and the had-output result  | done, `31d5d9b03a762f0cae69887668bf86f481ce8e61` and `ad05a366b9ed3386d0d3fa6f98b14c2a8e5d98e5`                                                   |
| A4, due attachments on the 30 s tick                  | done, `3769dc1f0f33b05e64910bfc3ae1ad9d5aa77035`                                                                                                  |
| A7, reply pointers without their messages             | done, `d29f834e645535d551fe265a4d030de488c5c4e4`                                                                                                  |
| B4, six one-off start migrations                      | done, `0f91c05378e50f4cdd7c3b90d15e64e28374f06e`                                                                                                  |
| B1, `run_turns` and `status_chats`                    | done, `3062703da3a4542f66bdbb879a6a34305127fb86`                                                                                                  |
| A16, drifted claims                                   | done, `3b83fea68d1a07bac6ecd64c58bb730ea3f810e4`                                                                                                  |
| B3, one ancestor walk and no marker read              | done, `ad00566d5eb90b655c02cf5ccf585f21ffad09b0`                                                                                                  |
| B11, unused substrate values                          | done, `2f71a63237a07701d20e889c3d0e75e4befab813`                                                                                                  |
| B5, compat reads                                      | two done, `3ee20f492dcf87030b9dd7bd510586619a865f37`; two kept, live rows need them                                                               |
| step 9, live turns and input from their partitions    | done, `ecb1e8b3d7f05147743e8e9b4470d7f4905a8587`                                                                                                  |
| A10, one revision guard for a turn write              | done, `541890180caea6ea952c6168b4c9f1a116df8a90`                                                                                                  |
| step 10, `message_folder_counts`                      | done, `6e8f5facbd870f039e2bc3d48b97489e0e3499b7`                                                                                                  |
| A14, parked typing from facts in hand                 | done, `54160c908e86fbf5c929bcb7cdc61eca1b51024f`                                                                                                  |
| A6 (step 5), B2, B6, B7, B8, B9, B10                  | declined; [9/21-state-transitions](../9/21-state-transitions.md) and the list below say why                                                       |

Each declined item, and why:

- A6, step 5 of [9/21-state-transitions](../9/21-state-transitions.md): the pass
  holds no copy of chat, routes, group and session, because writes inside the
  pass change those facts (idle expiry, topic lineage, the append), and a held
  value needs a re-read rule of its own.

Two premises of the scan were false at
`396f0be8c5167648726237f23334520caf019ebc`.

- An inbound row carries no `routed_to`, so the accept never wrote
  `message_folder_counts`. The lost races are in `MarkMessagesObserved`, which
  the chat's worker runs.
- B10 names `oldestModelInput` unused. Every dispatch calls it, and it keeps a
  folder's input first in, first out across chats after a pause
  (`TestModelPausePollHeldOrder`, `TestInputOrderSkipsARunningTopic`). It stays.
- B8 narrows the policy marker to the acl entities. It saves no read in a quiet
  instance and adds a second marker write to every acl write; not built.
- B6, B7 and B9 each add a mechanism: a combined reply write through the `ipc`
  seam, a `source` attribute on the chat with a backfill, and a per-topic status
  pointer with a reindex. This pass removed code; they wait for one that adds it.
- B2 replaces the `routd_work/control` companion with a wake in routd's memory.
  The CLI writes a group row and onbod appends a message from their own
  processes, and the companion is the only signal that reaches routd from them.

## Contract

Reproduce whole-file counts from the recorded commit:

```bash
rg --files ant/src -g '*.ts' -g '!*.test.ts' | xargs wc -l
rg --files ant/src -g '*.test.ts' | xargs wc -l
rg --files auth -g '*.go' -g '!*_test.go' | xargs wc -l
rg --files authd -g '*.go' -g '!*_test.go' | xargs wc -l
wc -l auth/oauth.go authd/oauth.go auth/es256.go auth/jwks.go \
  authd/sessions_resource.go authd/signing_keys_resource.go authd/dex.go
```

The native-body count sums each function from its `func` line through its closing
brace, excluding blank separators between functions. It uses the ranges above.
A later spec that reopens a declined cut remeasures the changed sources, records
the actual deletion against the retained behavior and the replacement cost, and
names a mutation check that breaks each claimed equivalence.

Sections 4 and 5 keep their bounds in tests: `TestAcceptIsOneStoreWrite` and
`TestTurnStoreProfile` (`routd`), and the turn-control tests that cut 3 names.
