---
status: partial
---

# Work follows state transitions

Work is a durable obligation that a state-changing write schedules and its consumer acknowledges.

## The problem

At `ba80338b4b372c61374e3534f5f326d069baf96b`, timers discover work by filtering ordinary rows. Their cost grows with unrelated data.
The owner approved replacing these reads with explicit transitions on 2026-11-14.
`objstore.Store` remains exactly `Query` and `GuardedBatch`.

## Where it fits

```text
writer ── guarded state + index write (changed) ──► owner store
                                                        │
clock ── due key range (changed) ──► consumer ◄───────────┘
                                      │
                                      └── acknowledge or reschedule (changed)
whole-partition work discovery (removed)
```

The hot-tier index contains pointers, not a second copy of resource data.
Each owner prepares and migrates its own index. Cold-tier resources retain their REST/MCP handlers.
Queries, claims and acknowledgements retain their existing ownership and authorization checks.

## Inventory

Costs count rows selected by keys before attribute filters, per pass. `N` is
all rows in a partition; `D` is due work; `A` is live work; `Q` is today's
approved rows for one gate. Snapshot rebuilds cost `N` only after a verified
owner-version change. Startup and marked migrations are separate from recurring
work discovery. The after column describes the implemented code.

| Component / entry                   | State and former discovery                         | Frequency                       | Before → after                                                         |
| ----------------------------------- | -------------------------------------------------- | ------------------------------- | ---------------------------------------------------------------------- |
| routd `maybeRecoverTurns`           | running/retry rows; filtered live partition        | 30 s                            | N → due control + returned-run pointers; idle 0 rows                   |
| routd `turnControl.tick`            | retry state/deadline; filtered live partition      | 30 s                            | N → D pointers + primaries                                             |
| routd input ordering                | chats and live turns filtered by folder/cursor     | each dispatch                   | N chats + A turns → preceding spans + folder/chat live keys            |
| routd breaker                       | exact singleton; refused chats in memory           | 30 s                            | 1 each pass → singleton only with due control work                     |
| routd `recoverStatuses`             | owed flag; filtered live partition                 | 30 s                            | N → owed pointers + primaries                                          |
| routd `maybeRetryOutbound`          | pending by creation time; backoff after hydration  | 30 s, limit 200                 | ≤200 non-due payloads → ≤200 D pointers + payloads                     |
| routd `maybeGC`                     | running age; activity already time-keyed           | hourly                          | N + expired activity → expired keys                                    |
| routd `flushProgress`               | memory updates then exact turn/status reads        | loop tick; publish ≥5 s         | all pending updates → only publish-due updates                         |
| routd `ScheduleLoop`                | active partition; parse/fill deadlines             | startup + 60 s                  | N → D; startup firing keys only                                        |
| routd approvals                     | exact held pending-action id per waiter            | 2 s                             | waiter count → coalesced verdict work; held rows 0                     |
| onbod pending check                 | onboarding partition + sender aliases              | 10 s                            | N + awaiting senders → due prompt/notice and pairing work              |
| onbod gate admission                | gates × two onboarding filters                     | formerly ~60 s; now 10 s        | gates × N → D gate work + queue candidates; Q per admission batch      |
| chanlib retention: gitd/slakd/discd | retained partition; deadline filter then oldest 50 | 15 s                            | N payloads → D pointers + ≤50 payloads                                 |
| chanlib/gitd health                 | retained partition for backlog count               | registration 30 s + requests    | N → 1 exact counter                                                    |
| runed spawn retention               | partition filtered by creation time                | hourly                          | N → expired keys                                                       |
| runed VM recovery                   | runtime records on filesystem                      | startup                         | filesystem only; unchanged                                             |
| googd file polling                  | all bindings; local deadline filter                | default 30 s, minimum 10 s      | N → 1 owner marker + D; N on owner-version changes                     |
| proxyd route/web snapshots          | full route partitions per request                  | request-driven                  | N → 1 owner marker per snapshot; N on changes                          |
| dashd tasks/routes/tokens           | full task/route/token partitions                   | browser refresh, generally 10 s | N → snapshot markers; tokens by JID; N on changes                      |
| wildcard ACL policy                 | full ACL partition filtered in Go                  | auth on refresh/request         | N → wildcard pointers/primaries                                        |
| webd SSE                            | hub notifications and heartbeat                    | ping 15 s                       | 0 → 0 timer store reads; replay by turn/chat keys                      |
| CLI token `send --wait`             | exact turn snapshot and frames                     | 1 s                             | 3,600 requests/hour → one replaying SSE stream                         |
| CLI operator-direct `send`          | replies by chat/time                               | 1 s                             | keyed reply range retained; stream contract open                       |
| whapd retained inbound              | reads/sorts every JSON file                        | formerly 30 s                   | N files → startup load once; writer/retry timer drains due generations |
| adapter marks                       | exact mark at expiry                               | per-mark deadline               | 1 → 1; startup restore once                                            |
| adapter health/API retries          | platform/HTTP, count listed above                  | heartbeat/backoff               | no other store discovery                                               |
| emaid                               | IMAP fallback/IDLE renewal                         | 30 s / 28 min                   | 0 empty-poll store reads                                               |
| teled/discd/slakd                   | reconnect/readiness/typing                         | platform deadlines              | 0 store discovery reads                                                |

For a backlog of 17,816 held messages, the 15-second retention sweep plus
30-second registry health probe selects 6,413,760 rows per hour per adapter.
This is a computed example using L822's recorded backlog, not a live measurement.
The Go source inventory searches `time.NewTicker`, `NewTimer`, `AfterFunc`,
`Tick`, `After` and `Sleep` outside vendor/test code. The WhatsApp inventory
also includes `setInterval` and `setTimeout`.

Sources: `routd/loop.go`, `routd/turn/control.go`, `routd/turn/status.go`,
`routd/schedule.go`, `store/tasks/tasks.go`, `store/feeds/message_delivery.go`,
`onbod/main.go`, `chanlib/chanstore/inbound_pending.go`, `runed/runstore/spawns.go`,
`googd/main.go`, `proxyd/main.go`, `webd/hub.go`, `webd/turn.go`.

## Removed recurring scans

- `DueTasks`: active-task partition and deadline filtering.
- `RunningTurns` during runtime recovery, `DeferredTurns`, `OwedTurnStatuses`,
  turn expiry and `TurnsSince`: live/archive partition filtering.
- `oldestModelInput`: all chats and all live turns before folder selection.
- `PendingOutbound`: creation-time candidates whose retry deadline is not due.
- Message ID, status, frame, bot-reply and chat-turn selection: chat-partition
  filters now use their dedicated access keys.
- `pollOnboarding`: onboarding, pairing-edge and per-gate partition scans.
- `DueForRedelivery` and `HeldCount`: retained payload discovery/counting.
- `DropSpawnsBefore`, `ExpireOrphans`, live spawn/folder capacity reads:
  spawn-history filtering.
- `googd.sweep`: whole bound-file discovery on unchanged configuration.
- Proxyd route/web and dashd task/route snapshots on unchanged owner versions;
  dashboard token matching and `ACLWildcardRows` full partitions.
- WhatsApp retained-file directory rediscovery and CLI `pollRound` snapshots.

## One retry policy

A retry is another attempt at an unfinished operation, scheduled from its last failure.
The owner approved unifying retry policy on 2026-11-14. The baseline for this
extension is `635ca04ea3a5d1ed0de889d3b894d6167e8c3d57`; L862 records the drift.

```text
failure + replay safety ──► retry policy (new) ──► stop + common notice
                                  │
                                  └── due time ──► existing owner state (changed)
                                                        │
                             next attempt ◄── due key ──┘
per-feature delay tables and budgets (removed)
```

`retry/policy.json` declares the policy once. Go, Node/Bun and browser readers
use that declaration. The policy owns classification, delay, exhaustion and
notice text. Owners retain payloads, idempotency, authorization and guarded
state transitions. The policy has no store, queue or daemon dependencies.

The first failure schedules 30 seconds, then doubles to a one-hour cap.
The tenth failed attempt stops automatic execution. A server's retry time is
a lower bound; a caller or credential deadline can stop earlier. Cancellation,
permanent errors and unknown failures stop. HTTP 408/425/429 and 5xx, plus
identified transport failures, are transient. An owner must establish safe
replay before scheduling: an unknown result of a non-idempotent create cannot
be retried merely because the transport failed. Success starts a new failure
episode. No feature-specific budget or delay setting overrides this policy.

Go errors can carry an explicit failure fact while preserving their cause.
Classification honors cancellation first, then that fact, then structural HTTP
status and retry time, followed by the existing transport classification.
Known HTTP status determines the class even when a wrapped transport error exists.
JavaScript checks the error cause chain for cancellation before those facts.
Retry-After accepts unsigned seconds and the three HTTP date forms in UTC.
For RFC850, resolve the two-digit year to the latest matching timestamp no later
than the supplied clock plus 50 calendar years. Reject invalid calendar values.
These date rules follow [RFC9110 sections 5.6.7 and 10.2.3](https://www.rfc-editor.org/rfc/rfc9110.html#section-5.6.7).

The execution client exposes HTTP status and Retry-After through its error.
A failed diagnostic-body read retains the response facts. A successful response
with a failed body read returns that read error. Turn completion classifies the
error; a nonterminal execution outcome without a request error retains the
explicit crash retry, subject to recorded-result, reply and cancellation gates.

Runtime preparation and control errors retain their causes until common
classification sets the existing `Terminal` bit. An explicit permanent fact, a
render failure and an ended turn context are terminal; a preparation failure the
classifier cannot place is transient, bounded by the turn budget. A received guest exit frame takes precedence over a later control
error. Clean EOF without an exit frame retains crash recovery. Neither the
execution port nor its values gain fields.

`provider_reasons` declares provider classes in the same policy. Authentication
is permanent; outage and rate limiting are transient. A spend limit is permanent
unless a valid future reset proves it temporary. Unknown reasons stop. Only a
transient class retains its future reset as a retry lower bound.

A refusal that retains a future reset is about the model of one folder, because
the model is set for each folder. It holds the folder of the refused turn until
the reset: `turn_control.folder` names that folder, and every other folder runs.
A refusal with no reset holds every folder and keeps its probe. That refusal
takes the breaker from a folder hold, with its own probe and due time. A refusal
for one folder leaves a breaker that another turn owns; its turn waits on its
own due time and on the input order of its folder. The operator's retry
(`RetryNow`) makes a hold due now, alone or in one batch with a deferred turn.
A hold for one model or one credential inside a folder is not built.

The refusal callback atomically stores `provider_failure_kind` with the attempt
marker and reset. Completion and notices consume that stored fact; another
folder's pause or an elapsed reset cannot change it. The callback does not charge
the retry count. Completion retains terminal, reply, recorded-result, stop and
deadline gates. A clean runtime exit cannot erase a recorded provider refusal.
The breaker remains independent. An absent legacy kind means unknown; malformed
present values fail decoding. The archive retains the internal field, and the
stored keys remain unchanged.

Due times and counts persist with messages, turns, retained ingress, onboarding
output and Google file work. These obligations outlive the worker. A terminal
transition removes its due pointer but retains the failed payload and cause.
The owner renders the common failure notice once; delivery of that notice uses
the existing outbound queue. A failed notice cannot create another notice.
Unavailable channels expose the retained failure through their health/operator
surface, since they cannot promise delivery through the failed channel.

Connection attempts and request-scoped reads retain state only for their
caller lifetime. Their cancellation ends the operation. Durable owners make
one transport attempt per due transition; nested HTTP retries must not multiply
the operation's budget. Existing stored deadlines remain authoritative across
the upgrade. A changed stored key requires a marked migration; no migration
from the state-transition implementation may be removed.

## Capacity retry transitions

A Busy result defers execution. `DeferTurn` saves the exact
input keys and deadline as `pending_retry`, advances the chat cursor and spends
the common retry budget. The tenth failure stops. Busy sends no failure or retry
notice and does not trip turn control. A deferred Busy turn keeps typing on
until replay. Admission, breaker probes and replay use the common retry path.
New messages form the next turn; they neither join the saved batch nor change
its deadline. Local admission refusals leave input unread and spend no retry.

No live or archived turn of krons or sloth holds the `waiting_capacity` state
(measured 2026-11-30), so the store reads `pending_retry` only. Expiry and runtime recovery act on running turns, not deferred turns.

Processing errors retain the common decision for the process lifetime. Routine
checks honor its deadline and Stop, including checks received during processing.
Confirmed new human input and explicit control changes clear the deadline and
Stop without resetting the count. Only successful processing resets the count.
A wake received during processing applies after its outcome. Existing timers
compare their captured decision under the queue mutex before admission.
Shutdown prevents admission through every path.

`AppendMessage` returns the stored message, confirmed insertion and error.
Duplicates and ambiguous writes do not prove insertion. If an ambiguous write
commits, its duplicate cannot rearm stopped processing; durable input awaits
later new input or restart. This is a process-lifetime consumer limit, not a
second retry budget on each stored message. Control recovery has one consumer
and one singleton work key. It remembers that work's existing generation before
waking refused or in-flight candidates, then acknowledges the observation.
A repeated failed acknowledgement cannot rearm processing again. Restart clears
both the consumer decision and this remembered generation.

## Retry inventory

The before column is measured from the extension baseline. The target column
states this extension's contract, not its current completion status. `P` means
persisted; `M` means memory. References name the implementation, not a second policy.

| Retry / source                                                                                                                    | Before: budget; delay; classification                                                              | Exhaustion / notice; state                                       | Target                                                                       |
| --------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------- | ---------------------------------------------------------------------------- |
| Attachment fetch: `routd/enrich.go`, `dispatch.go`                                                                                | Message age <30 min; busy 4–60 s; most 4xx permanent, other errors transient                       | Attachment unavailable text; M timer, persisted payload          | Shared decision; P due/count/cause; common notice                            |
| Outbound and status: `store/feeds/message_delivery.go`, `routd/loop.go`, `routd/turn/status.go`                                   | Default 10 retries; 30 s doubling to 1 h; delivery error markers                                   | Dead letter; operator/status surface; P                          | One shared budget, due time and notice; preserve revision fences             |
| Turn recovery: `routd/turn/control.go`                                                                                            | ≤3 retries; 30/120/300 s, scheduled 15/45/180 min; terminal/replied/deadline gates                 | Stop status; P                                                   | Shared decision and notice; saved input and replay gates retained            |
| Busy run / processing error: `routd/turn/control.go`, `routd/dispatch.go`                                                         | Unbounded; 4 s doubling to 60 s, processing errors fixed 4 s                                       | Log; mostly M, deferred-turn deadline P                          | Shared policy and durable input obligation                                   |
| Startup chat read: `routd/loop.go`                                                                                                | Unbounded; 30 s; any read error                                                                    | Log until cancellation; M                                        | Caller-lifetime shared policy                                                |
| Channel HTTP: `chanlib/retry.go`, Slack/Telegram callers                                                                          | 3 attempts; 300/800 ms ±20%; transport/5xx or 429-only; Retry-After capped at 30 s                 | Return last result; M                                            | One transport attempt under durable owner; shared classification             |
| Ingress POST: `chanlib/chanlib.go`                                                                                                | 2 attempts; 500 ms; any error, with legacy 401 repair                                              | Return error; M                                                  | Single delivery attempt; credential repair remains separate                  |
| Retained ingress: `chanlib/inbound.go`, `chanstore`                                                                               | Unbounded; 30 s doubling to 15 min; 400/403/413/422 permanent                                      | Drop permanent payload, log; P                                   | Shared decision; terminal payload retained without due pointer               |
| Discord send: `discd/bot.go`                                                                                                      | 3 attempts; 1 s; 429-only around SDK retries                                                       | ErrNotDelivered / permanent / unknown error; M                   | Outer delivery owns retry; SDK retry settings must not multiply it           |
| Telegram poll: `teled/bot.go`                                                                                                     | Unbounded; 3 s; any poll error                                                                     | Warning; platform cursor plus M wait                             | Shared connection policy; platform remains input authority                   |
| Telegram HTML send: `teled/bot.go`                                                                                                | One plain-text retry after HTML 400                                                                | Return final result; M                                           | Protocol repair exception: request representation changes                    |
| Typing: `chanreg/httpchan.go`                                                                                                     | 4 attempts; 1 s; transport errors only                                                             | Log and swallow; M                                               | One attempt returning shared facts; no durable obsolete indicator            |
| Audit webhook: `audit/audit.go`                                                                                                   | 3 attempts; 2/4 s; transport and all non-2xx                                                       | Warning; M                                                       | One attempt; common terminal notice; local audit retained                    |
| WhatsApp reconnect: `whapd/src/main.ts`                                                                                           | 10 retries; 3 s doubling to 60 s; logged-out/405 terminal                                          | Exit or re-pair health; M                                        | Shared connection policy; re-pair remains terminal                           |
| WhatsApp registration: `whapd/src/main.ts`                                                                                        | Unbounded; linear 2 s steps to 30 s; any error                                                     | Warning; M                                                       | Shared connection policy                                                     |
| WhatsApp retention: `whapd/src/retain.ts`                                                                                         | Unbounded; fixed 30 s; any send error                                                              | Warning; payload P, timer/count M                                | Shared P count/deadline; terminal files retained                             |
| IMAP reconnect/poll errors: `emaid/imap.go`                                                                                       | Unbounded; 1 s doubling to 60 s; authentication terminal                                           | Log and stop on authentication failure; platform UID plus M wait | Shared connection policy; IDLE renewal remains protocol work                 |
| Google files: `googd/poll.go`, `googstore`                                                                                        | Unbounded; 30 s doubling to 15 min on 429/5xx/quota403; other failures use ordinary interval       | Log; P cursor/backoff/deadline                                   | Shared failed-attempt state; successful polling keeps its own interval       |
| Onboarding output: `store/onboarding/onboarding_state.go`, `onbod/main.go`                                                        | Unbounded; 30 s; any failed enqueue                                                                | Log; P generation/deadline                                       | Shared P budget/cause; preserve generation and credential expiry             |
| Approval read failure: `routd/pending_actions.go`, `approval_work.go`                                                             | Repeat after 2 s until hold/caller deadline                                                        | Caller error or verdict; M waiter, verdict work P                | Shared read policy; unchanged held rows still own no timer                   |
| Auth refresh: `ipc/extcall.go`                                                                                                    | Once after 401, only with a changed credential                                                     | Agent sees final error; M                                        | Protocol repair exception; unchanged secret never retries                    |
| CAS: `objstore/{protocol,consistent,reach,indexed}.go`                                                                            | 8 or 16 immediate conflicts; actual errors return                                                  | Refusal/error; M                                                 | Concurrency protocol exception: no failed external operation to reschedule   |
| Domain CAS: `store/{messages,turn_archive,folder_scope,message_delivery}.go`, `onbod/main.go`, `emaid/emaistore/email_threads.go` | Bounded immediate version races, generally 3/8/16                                                  | Refusal/error; M                                                 | Same CAS exception; preserve atomic semantic guards                          |
| Ant fresh session: `ant/src/index.ts`                                                                                             | One fresh-session attempt after unusable continuity                                                | Turn failure; M                                                  | Protocol repair exception; never replay a completed side effect              |
| Ant provider: `ant/src/{claude,codex,pi}.ts`                                                                                      | Claude SDK-owned; Codex stops after 3 WAITING events; pi max2, 2–10 s, provider retries0           | Provider failure to routd; M                                     | Provider protocol stays distinct; common classification/notice where exposed |
| Browser SSE: `webd/route_token.go`, `assets/arizuko-client.js`                                                                    | Fixed 3 s / native EventSource reconnect; unbounded                                                | Connection UI/error callback; M                                  | Shared connection budget and notice; preserve event replay cursor            |
| Scheduler enqueue: `routd/schedule.go`                                                                                            | Claimed task failure revisits schedule; no separate failed-attempt budget                          | Task run log; P schedule                                         | Shared failed-attempt due state; ordinary cron cadence stays separate        |
| Discord gateway: `discd/bot.go`, `third_party/discordgo/wsapi.go`                                                                 | Unbounded; 1 s doubling to 600 s; failed Open                                                      | SDK log; M                                                       | Shared connection decision; preserve Resume and protocol repair              |
| Credential recovery: `gitd/main.go`, `googd/main.go`                                                                              | GitHub 60 s, Google 30 s without a budget; failed identity request                                 | Log; disconnected/withdrawn capabilities; M                      | Shared decision; successful verification keeps its cadence                   |
| Ack-mark cleanup: `chanlib/mark.go`, `chanstore/ack_mark.go`                                                                      | Unbounded; next typing event or startup sweep; any removal/store failure                           | Log and retained mark; P payload, M timer                        | Shared P count/due/generation; terminal mark retained                        |
| Consumer store failures: router, ingress, onboarding, scheduler, Google                                                           | Unbounded ordinary ticks; any failed read or transition                                            | Log; M episode absent                                            | Independent caller-lifetime decisions; preserve sibling progress             |
| DynamoDB SDK: `objstore/dynstore`                                                                                                 | Default 3 attempts; exponential jitter to 20 s; transport, 500/502/503/504, timeout/throttle codes | Return error; M                                                  | Disable nested retry; retain native failure facts for the owner              |
| OTLP logs/spans: `obs/obs.go`, `spans.go`                                                                                         | 1 min elapsed; jitter from 5 s to 30 s; temporary URL errors, 429/502/503/504                      | SDK error; M batch                                               | One export attempt; retain local logs and batching                           |

The IMAP authentication rule above applies to IDLE recovery; `runPoll` currently
retries authentication failures too. The common classifier must stop both paths.
GitHub `verifyToken`/`reverify` repeats a failed identity request every minute
until success or permanent refusal. This startup recovery uses the common policy;
it is not a successful periodic credential check. The native UI streams in
`webd/pages.go` and `webd/me.go` also use EventSource through the external HTMX
SSE extension. They must share the browser reconnect policy with the token page
and SDK. The extension and the application cannot both schedule reconnection.

The DynamoDB SDK retries requests by default, and `dynstore.Client` keeps that
retryer: `aws.NopRetryer`, which would hand the owner each failed attempt once,
is not set. Discord's
`MaxRestRetries` and `ShouldRetryOnRateLimit` both control nested retries; set
them to zero/false while retaining proactive rate-bucket waiting.

Ant's exposed failure verdicts consume the canonical provider and HTTP classifiers.
An explicit permanent verdict and `HarnessConfigError` stop. A failure the
harness cannot classify is transient (`terminal: false`): the turn budget of ten
bounds its replays. One fresh attempt after unusable continuity remains a protocol repair.
Claude reads failed-result diagnostics from the SDK's `errors` array. Only an exact
missing conversation or resume-message UUID permits fresh-session repair. Known
API failures and provider facts bypass that repair. Generic execution and resume
failures do not prove another execution safe.
Multiple diagnostics have no final-error ordering contract. Their joined text is
unclassified and cannot adopt an earlier rate-limit event.

The Claude dependency lock resolves `@anthropic-ai/claude-agent-sdk` to `0.3.278`;
the image installs `@latest`. That SDK exposes `api_retry` events with attempt,
budget, delay and status fields. Ant does not consume them. The built image's
numeric retry budget, backoff, classification and give-up rules remain unverified.
Codex stops after three matching WAITING errors; a nonerror event resets the count.
The Codex CLI's internal backoff remains unverified. Pi explicitly enables two
retries with a two-second base delay, a ten-second cap and zero provider retries.

The breaker remains distinct, and only a provider refusal opens it. A failed run
is its own turn's failure: its retry schedule and notice handle it, and it holds
no folder (L930 option (a), the owner's decision of 2026-11-30, after one failed
run held `sloth/morha` for an hour). Its episode and probe ownership are not an
operation retry budget. Provider libraries also own stream/session protocol
state; replacing those internals with a message retry would replay different
work. The exposed failure still reaches routd's durable policy.

Successful periodic checks are not retries: channel registration heartbeats,
gitd/googd credential rechecks, Slack/chanreg health probes, Google ordinary
polls, IMAP renewal, SSE heartbeat and CLI reply waiting retain their cadence.
QEMU/egress/socket readiness, guest-init connection establishment and teardown
polls stay bounded by the lifecycle deadline; they observe a changing resource
inside one spawn/kill attempt. The failed spawn itself returns to the saved turn.
Discord gateway failure pacing belongs to the adapter's connection lifetime.
Identify/Resume, opcode-7 replacement and invalid-session repair remain protocol
work. Voice connections have no production caller in the inspected adapter.
Slack health probes observe current health; the watchdog exits after its configured
consecutive stale probes (defaults: five, 60-second cadence, 300-second staleness).
These observations and Compose restarts remain distinct from an operation retry.

## Attachment retries

Attachment retry state belongs to the exact message coordinate. A pending state
indexes its deadline in `attachments/due`; a failed state has no due pointer.
The message stores its failure count and deadline. Completion
clears the raw input and retry metadata. Terminal failure retains the input and
commits the common unavailable notice once. Every transition guards the observed
revision, raw input and content. An appended identity is immutable;
archive import restores its raw input and retry metadata together.

Enrichment runs before turn admission. A pending saved turn postpones its existing
deadline without spending an execution retry. The 30 s tick reads the due index
and wakes the original chat when media is on; it does not acknowledge work. A turn acquiring input keys touches the chat
revision atomically, or guards its absence when the chat does not exist. Retirement
uses that revision to refuse a concurrent owner. One attempt makes one request per attachment
and removes all files it created when a transient failure postpones the message.

Startup discovers unread input through the chat sweep and saved input through the
deferred-turn index. A message without retry metadata starts with zero failures.
Its first failed fetch commits the deadline and due pointer atomically.

## Module map

```yaml
- path: retry/policy.json (new)
  job: declare the single delay, budget, failure classes and notice templates
  names:
    [
      base_ms,
      max_ms,
      max_failures,
      transient_statuses,
      notices,
      provider_reasons,
    ]
  never: declares per-feature profiles or override budgets
- path: retry/retry.go (new)
  job: decide the next due time and render failure notices from the declaration
  names:
    - 'Failure{Kind, RetryAt}'
    - 'Decision{Failures, NextAt, Stop}'
    - 'Decision.IsDue(now) bool'
    - 'Decision.Record(err, now, deadline)'
    - 'Next(failures, failure, now, deadline) Decision'
    - 'HTTPFailure(status, retryAfter, err, now) Failure'
    - 'ProviderFailure(reason, resetAt, now) Failure'
    - 'Error{Failure, Err}; Error() string; Unwrap() error'
    - 'FromError(err, now) Failure'
    - 'Notice(cause, decision) string'
  never: owns payloads, stores or a worker loop
- path: retry/retry.mjs (new)
  job: apply the same declaration in Node, Bun and browsers
  names: [next, notice, httpFailure, providerFailure]
  never: copies policy values into a second declaration
- path: retry/retry.d.mts (new)
  job: expose the JavaScript policy types to TypeScript callers
  names: [Failure, Decision, providerFailure]
  never: adds runtime state
- path: retry/fixtures.json (changed)
  job: share literal expectations for decisions and provider classification
  names: [reason, resetAt, kind, retryAt]
  never: duplicates fixture sets across languages
- path: retry/retry_test.go (new)
  job: prove failure boundaries, deadlines and cross-language decisions
  names:
    [
      TestPolicy,
      TestJavaScriptPolicy,
      TestDecisionEpisode,
      TestHTTPFailureCombinedFacts,
      TestRetryAfterParity,
    ]
  never: derives expected values from the policy under test
- path: ant/Makefile (changed)
  job: build the repository context with -f Dockerfile .. from ant/
  names: [image]
  never: introduces a second image target
- path: ant/Dockerfile (changed)
  job: install Ant in /app and the canonical reader and declaration in /retry
  names: ['COPY ant/package*.json ./', 'COPY ant/ ./', 'COPY retry/ /retry/']
  never: copies a second policy into Ant or changes /app/src
- path: ant/.dockerignore (removed)
  job: leave context exclusions to the repository root
  names: []
  never: supplies a second exclusion list
- path: .dockerignore (changed)
  job: exclude host Ant dependencies and generated output from the root context
  names: [ant/node_modules, ant/.next, ant/dist]
  never: excludes the canonical retry directory
- path: runed/mounts.go (changed)
  job: mount the canonical retry directory read-only beside the existing dev source mount
  names: [buildMounts, ARIZUKO_DEV]
  never: mounts /retry in release mode or introduces another dev flag
- path: runed/mounts_test.go (changed)
  job: verify exact dev sources, read-only retry access and release-mode absence
  names:
    [
      TestBuildMounts_ArizukoDevAcceptsTrueSpelling,
      TestBuildMounts_RetrySourceIsDevOnly,
    ]
  never: requires Docker or a running guest
- path: runed/env_contract_test.go (changed)
  job: join the actual Ant reader import to the release COPY layout and exclusions
  names: [TestAntRetryPackagingContract]
  never: uses a dummy import or claims image-build verification
- path: ant/src/backend.ts (changed)
  job: decode provider envelopes and classify their facts through the canonical reader
  names: [providerFailure, isProviderFailurePermanent]
  never: declares provider classes or changes Turn and Frame fields
- path: ant/src/claude.ts (changed)
  job: decode failed Claude payloads and select their final canonical verdict
  names: [ClaudeTurn.push, runClaude, claudeAPIError]
  never: classifies assistant or tool text or overrides final facts with an earlier rate event
- path: ant/src/codex.ts (changed)
  job: classify provider failures when emitting failed results
  names: [CodexTurn.push, CodexTurn.finish]
  never: changes the private stream-completion flag or WAITING protocol
- path: ant/src/index.ts (changed)
  job: retain the selected verdict through submission and process exit
  names: [runAttempt, runTurn, main, failureExitCode]
  never: adds execution retries, submission retries or wire fields
- path: ant/src/provider-failure.test.ts (changed)
  job: verify provider facts and verdicts through reducers and turn submission
  names:
    [
      'Claude rejected rate-limit fixture',
      'provider policy covers reset boundaries',
      'resumed HTTP failures bypass continuity repair',
      'Codex provider verdict respects reason and reset',
    ]
  never: treats arbitrary model text as a provider refusal
- path: ant/src/claude.test.ts (changed)
  job: verify final-error precedence and explicit transient HTTP verdicts
  names: [ClaudeTurn, runClaude, claudeAPIError]
  never: retains permanentAPIError or a second text-to-status parser
- path: ant/src/index.test.ts (changed)
  job: verify conservative failures and verdict retention across failed submission
  names: [runTurn]
  never: spends another execution attempt after a failed fresh repair
- path: ant/src/pi.test.ts (changed)
  job: verify opaque Pi failures stay transient through the common Ant consumer
  names: [PiTurn.finish]
  never: changes Pi retry settings or invents provider facts from diagnostics
- path: ant/src/harness-main.test.ts (changed)
  job: verify actual process exits and one submission under callback failure
  names: [main, failureExitCode]
  never: requires credentials or a paid model
- path: ant/testdata/harness-main.ts (changed)
  job: script adapter and submission failures for entrypoint tests
  names: [adapter, submitTurn]
  never: introduces product configuration
- path: ant/README.md (changed)
  job: state Ant verdict ownership and canonical reader packaging
  names: ['Timers and failure diagnosis']
  never: claims a verified SDK retry budget
- path: objstore/indexed.go (new)
  job: commit a primary mutation and its derived index pointers atomically
  names: [Indexed, Indexer, IndexItems, QueryIndex, DueIndexKey, Reindex]
  never: adds a driver method or splits one guarded batch
- path: objstore/replace.go (changed)
  job: bound replace batches including derived index writes
  names: [Replacer.Write]
  never: separates a row from its work pointers
- path: objstore/consistent.go (changed)
  job: reuse immutable snapshots only under a verified settled owner version
  names: [Snapshot.Read, ReadConsistent]
  never: serves cached data on a missing, held or unreadable marker
- path: proxyd/resource.go (changed)
  job: keep route and proxy snapshots consistent with the current owner version
  names: [snapshot, webSnapshot, buildSnapshot]
  never: caches authorization decisions
- path: googd/state.go (new)
  job: reconcile verified bindings and preserve persistent polling deadlines
  names: [boundFiles, reconcileBindings, pollState]
  never: forgets cursors when a binding is removed
- path: googd/googstore/state.go (new)
  job: index active file deadlines and migrate channel work once
  names: [Open, Due]
  never: adds an objstore method
- path: googd/poll.go (changed)
  job: consume due file generations and save cursor, result and next deadline together
  names: [sweep, save, pollFile]
  never: commits a result against a newer binding generation
- path: whapd/src/retain.ts (changed)
  job: schedule retained file delivery from writes and acknowledged generations
  names: [InboundLedger, retain, start]
  never: removes a newer retained generation on old completion
- path: whapd/src/main.ts (changed)
  job: start and stop the durable inbound ledger consumer
  names: [InboundLedger]
  never: discovers retained files on a periodic directory walk
- path: dashd/route_tokens.go (changed)
  job: cache verified task views and select tokens through JID keys
  names: [tasksViaRoutd, listRouteTokens]
  never: caches an authorization verdict
- path: dashd/authz.go (changed)
  job: resolve chat folders through a verified route snapshot
  names: [jidFolder]
  never: reuses routes after an unreadable owner marker
- path: cmd/arizuko/send.go (changed)
  job: follow token turns through one replaying event stream
  names: [cmdSend, streamRound]
  never: applies the POST body deadline to a healthy event stream
- path: store/served.go (changed)
  job: establish ACL index readiness only in fresh test-owned namespaces
  names: [TestOwner]
  never: migrates a foreign production owner's tables
- path: store/state_index.go (new)
  job: declare access keys for state transitions and migrate existing rows once
  names:
    [MigrateStateIndexes, RecoverableTurns, LiveTurnsInFolder, LiveTurnsInChat]
  never: exposes an operator-managed resource
- path: store/feeds/attachment_retry.go (new)
  job: persist attachment retry state on exact messages and select due work
  names:
    [
      AttachmentRetry,
      ReadAttachmentRetry,
      DeferAttachments,
      CompleteAttachments,
      DueAttachments,
    ]
  never: stores attachment work in a separate primary or an in-memory timer
- path: routd/enrich.go and routd/dispatch.go (changed)
  job: enrich attachments before turn admission using guarded retry decisions
  names: [enrichAttachments, downloadFile, runBoundTurn, processChat]
  never: exposes uncommitted enrichment or spends a turn retry on attachment work
- path: store/messages/messages.go (changed)
  job: resolve chat identities and report confirmed insertion from the guarded append
  names:
    - MessageByID
    - ActiveProgress
    - LastStatusRow
    - TurnFrames
    - BotRepliesSince
    - 'AppendMessage(m) (core.Message, bool, error)'
    - 'putMessage(ctx, m, status, options) (core.Message, bool, error)'
    - 'appendMessage(ctx, m, status, options) (core.Message, bool, bool, error)'
  never: confuses the private CAS-retry result with confirmed insertion
- path: cmd/arizuko/group_rename.go (changed)
  job: commit primary and derived pointer changes from guarded journal images
  names: [renameApplyBatch, renameSteps]
  never: journals derived pointers as source data
- path: store/store.go (changed)
  job: give every writer the same index-maintaining storage handle
  names: [NewOver, Obj]
  never: derives runtime identity from a path
- path: store/tasks/tasks.go (changed)
  job: claim due schedules and acknowledge their next transition
  names: [DueTasks, RecoverFiringTasks, RescheduleTask]
  never: discovers due tasks by an attribute filter
- path: store/schema/entities.go (changed)
  job: prepare the owner's internal index and bound bulk writes
  names: [EntitiesByOwner]
  never: registers internal work as a management resource
- path: store/acl/acl.go (changed)
  job: read current wildcard-principal policy only after its index is complete
  names: [ACLWildcardRows, aclRows]
  never: authorizes with a partial legacy backfill
- path: store/routd_work.go (new)
  job: schedule and acknowledge coalesced router obligations
  names: [DueWork, AcknowledgeWork, RescheduleWork]
  never: acknowledges another generation
- path: routd/approval_work.go (new)
  job: notify registered waiters from durable verdict work
  names: [waitForApproval, publishApprovalWork]
  never: polls unchanged pending-action rows
- path: store/onboarding/onboarding_state.go (new)
  job: schedule greetings, pairing acknowledgments, notices and gate admissions
  names:
    [
      AdmitGate,
      PairingWork,
      ReadyOnboardingPrompts,
      ReadyOnboardingNotices,
      QueuePairingGreeting,
    ]
  never: consumes another generation's work
- path: onbod/main.go (changed)
  job: consume due work and enqueue each generation durably
  names: [pollOnboarding, consumePairings, queueNotices, admitFromQueue]
  never: treats unreadable gates as an ungated instance
- path: store/messages/messages_archive.go (changed)
  job: preserve delivery deadlines and operations through archive restoration
  names: [ExportMessagesJSONL, ImportMessagesJSONL]
  never: restores an expiring credential without its expiry
- path: routd/db.go (changed)
  job: migrate owner access paths and index the stored append result
  names: [Open, Obj, 'AppendMessage(m) (core.Message, bool, error)', PutMessage]
  never: reports an ambiguous write or a duplicate as confirmed insertion
- path: resreg/entity.go (changed)
  job: preserve indexes during manifest replacement
  names: [On]
  never: declares its own task index format
- path: cmd/arizuko/group_rename_rows.go (changed)
  job: recognize derived pointers during rename preflight
  names: [renameMap]
  never: treats internal migration markers as resource rows
- path: store/state_index_test.go (new)
  job: prove due-only reads, atomic transitions, and migration restart behavior
  names: [TestDueTasksReadOnlyDueRows, TestStateIndexKeepsConcurrentTransition]
  never: uses a live instance
- path: store/turns/turn_context.go (changed)
  job: bind input and decode retry facts while selecting recovery and expiry by key
  names:
    [
      OpenTurnContext,
      prepareTurnBinding,
      RunningTurns,
      SweepExpiredRunning,
      TurnsSince,
      TurnPendingRetry,
      ProviderFailureKind,
      turnFrom,
    ]
  never: invents missing provider facts, creates an inputless chat or expires a restarted turn
- path: store/turns/turn_control.go (changed)
  job: guard retry deferral, due claims, provider facts and status intents
  names:
    [
      DeferredTurns,
      DeferTurn,
      RequeueDeferredTurn,
      ClaimControlledTurn,
      claimDeferredTurn,
      RecordControlledProviderFailure,
    ]
  never: filters the live partition to discover work
- path: store/turns/turn_archive.go (changed)
  job: keep retry facts and archived history keyed by start time
  names: [archivedTurnsSince, writeTurn]
  never: moves a turn outside the write that settles it
- path: store/turns/turn_archive.go (changed)
  job: fence folder retirement against the stored turn state
  names: [RetireFolderTurns]
  never: retires input owned by another folder
- path: store/turns/turn_control_test.go (changed)
  job: prove controlled claims and provider writes retain their observed state
  names: [TestClaimControlledTurn, TestControlledProviderFailureGuards]
  never: admits a stale claim
- path: store/turns/turn_context_test.go (changed)
  job: reject malformed provider metadata without guessing legacy facts
  names: [TestProviderFailureKindMetadata]
  never: accepts a present empty kind
- path: store/turns/turn_archive_test.go (changed)
  job: preserve attempt facts in the existing archive journey
  names: [TestFinishedTurnMovesToTheArchiveWhole]
  never: drops provider classification at completion
- path: store/folders/provider_failure_test.go (changed)
  job: verify provider facts share the existing atomic refusal write
  names: [recordRefusal, TestProviderRefusalWriteErrorChangesNothing]
  never: infers classification in the storage writer
- path: store/README.md (changed)
  job: document the stored attempt classification
  names: [provider_failure_kind]
  never: advertises a second provider retry policy
- path: routd/model_pauses_retirement_test.go (removed)
  job: capacity binding replacement is outside the deferred-turn model
  names: []
  never: replaces a saved retry binding
- path: routd/turn_control_replay_test.go (changed)
  job: prove saved input retains its binding during replay
  names: [TestTurnControlSavedReplay]
  never: adopts a changed route for saved input
- path: routd/capacity_recovery_test.go (new)
  job: fence stale Busy results and recover waiting probes without runtime teardown
  names:
    [TestBusyRejectsNewerAttempt, TestDeferredProbeRestartRearmsWithoutKill]
  never: changes a newer execution attempt
- path: routd/busy_retry_test.go (new)
  job: prove Busy shares execution retries
  names: [TestBusyDefersAndReplaysSavedTurn, TestBusySharesExecutionRetryBudget]
  never: wakes a saved batch early or merges newer input into it
- path: routd/turn/control.go (changed)
  job: replay pending_retry turns and admit processing through the retained retry decision
  names:
    [
      savePending,
      admit,
      tick,
      replay,
      recover,
      runForGroup,
      classifyTurn,
      complete,
      refuse,
      groupState.processRetry,
      turnControl.controlWakeGeneration,
      'EnqueueMessageCheck(groupJid, wake)',
      'wakeRefused(generation)',
      drainWaitingLocked,
    ]
  never: lets maintenance, stale timers or repeated control generations rearm a stopped episode
- path: routd/process_retry_test.go and routd/control_work_test.go (changed)
  job: measure maintenance, active wakes, stale timers, count retention and control acknowledgement failures
  names:
    [
      TestProcessRetryMaintenanceCannotRearm,
      TestControlWakeRetainsInFlightCandidate,
    ]
  never: replaces actual saved-input replay or ingress with only a queue stub
- path: store/messages/messages_test.go and store/feeds/message_index_test.go (changed)
  job: distinguish insertion from duplicate and concurrent guarded refusal
  names: [AppendMessage]
  never: treats an ambiguous committed write as confirmed insertion
- path: routd/server.go and routd/mcp.go (changed)
  job: wake processing only for confirmed insertion of human input
  names: [ingest, putAgentMessage]
  never: treats a duplicate or bot message as new input
- path: routd/steer.go and routd/dispatch.go (changed)
  job: identify explicit command and delegation wakes
  names: [cmdRoot, cmdNew, handlePrefixLayer, delegate]
  never: changes a saved turn's input or deadline on new input
- path: routd/turn_control_provider_test.go (changed)
  job: verify provider facts across callback, restart and completion
  names:
    [TestTurnControlProviderFailureFacts, TestTurnControlProviderInstancePause]
  never: lets provider classification override terminal or recorded outcomes
- path: routd/model_pauses_test.go and routd/model_pauses_admission_test.go (changed)
  job: model transient provider outcomes with nonterminal runtime verdicts
  names: [pauseProvider.Run, admissionProvider.Run]
  never: removes explicit terminal-outage coverage
- path: dashd/turn_control_test.go (changed)
  job: drive the operator's retry of a deferred turn through routd's API
  names: [TestTurnControlDashboardOperatorRetryAndAudit]
  never: writes the turn or the breaker from dashd
- path: routd/README.md (changed)
  job: document refusal classification and terminal notices
  names: [provider refusal]
  never: promises universal provider replay
- path: routd/turn_control_retry_test.go (changed)
  job: distinguish request refusals from actual execution crashes
  names:
    [
      TestTurnControlExecutionFailureFacts,
      TestTurnControlRetriesManagerCrash,
      TestTurnControlExecutionRetry,
    ]
  never: permits a terminal or recorded outcome to replay
- path: runed/runtime.go (changed)
  job: project common failure facts onto the existing terminal bit
  names: ['runFailure(ctx context.Context, err error) RunResult']
  never: widens Runtime, RunResult or RunOutcome
- path: runed/qemu.go (changed)
  job: preserve preparation and control causes before outcome rendering
  names:
    [
      spawn,
      'await(...) (turnEnd, error)',
      'lastWord(...) (int, bool, error)',
      turnResult,
    ]
  never: converts known control errors into crash fallback
- path: runed/manager.go (changed)
  job: classify renderer errors and forward runtime verdicts
  names: [execute, spawn]
  never: replaces the runtime terminal bit
- path: runed/qemu_test.go (changed)
  job: exercise real preparation and control boundaries without guest processes
  names:
    - TestQemuPreparationFailureIsTransient
    - TestAwaitPreservesControlFailure
    - TestAwaitTakesTheExitFrameWhenQemuExitsInTheSameMoment
    - TestAwaitReportsAGuestThatNeverSaidHowItExited
    - TestTurnEndingThroughManagerAndRouter
  never: introduces a process seam for unreachable guard mutations
- path: runed/manager_test.go (changed)
  job: prove common failure projection and terminal forwarding
  names: [TestRunFailureClassification, TestTerminalOnWire]
  never: duplicates classifier cases across runtime boundaries
- path: runed/README.md (changed)
  job: state preparation classification and actual crash behavior
  names: ['How a turn ends']
  never: promises blanket retry for QEMU start failure
- path: specs/8/41-qemu-substrate.md (changed)
  job: bind startup failures to common classification
  names: ['The seam']
  never: changes the two-operation execution port
- path: runed/api/v1/client.go (changed)
  job: retain response facts and propagate successful response body failures
  names:
    [
      'APIError{Status, Code, Msg, RetryAfter}',
      HTTPStatusCode,
      HTTPRetryAfter,
      call,
    ]
  never: retries an execution request
- path: runed/api/v1/client_test.go (changed)
  job: verify failure facts through the actual HTTP client
  names: [TestCallFailureFacts]
  never: substitutes a fabricated APIError for the response boundary
- path: chanlib/chanstore/inbound_index.go (new)
  job: declare retry keys and migrate retained messages, counts and failure state
  names: [MigrateInbound]
  never: changes a primary message ID
- path: chanlib/chanstore/inbound_pending.go (changed)
  job: apply observed retry decisions and maintain the held count atomically
  names:
    - 'Held{ID, Payload, Attempts, Revision}'
    - 'Retain(ctx, id, payload, firstSeenAt, decision, notice) error'
    - 'Reschedule(ctx, observed, decision, notice) error'
    - 'Drop(ctx, observed) error'
    - 'ReadInboundFailure(ctx, id) (*retry.Error, error)'
    - 'parseInboundDecision(item) (retry.Decision, error)'
    - DueForRedelivery
    - HeldCount
  never: loads payloads outside the selected due batch
- path: chanlib/inbound.go (changed)
  job: record each failed delivery and gate failed discovery with Decision
  names: [sweepInbound, 'SweepInboundOnce(ctx) error', ErrInboundUnavailable]
  never: retries stopped payloads or hides storage failures
- path: chanlib/inbound_test.go (changed)
  job: prove permanent retention, failure limits and visible persistence errors
  names:
    [
      TestRefusedInboundRemainsHeldWithoutRedelivery,
      TestRetainedInboundDuplicateDoesNotPost,
      TestSweep,
    ]
  never: changes the real postInbound boundary
- path: chanlib/chanstore/chanstore_test.go and chanlib/chanstore/inbound_index_test.go (changed)
  job: prove observed completion, migration restart and due selection
  names: [Retain, Reschedule, Drop, MigrateInbound, DueForRedelivery]
  never: treats failed rows as lost payloads
- path: chanlib/chanstore/import_test.go (changed)
  job: use normalized pending state in the active import fixture
  names: [TestImport]
  never: normalizes fixtures that exercise legacy migration
- path: gitd/server.go and gitd/server_test.go (changed)
  job: preserve failed-retention errors before permanent ingress classification
  names: [webhook, TestWebhook_PermanentRefusalRetainsStoppedInput]
  never: acknowledges an input neither destination retained
- path: chanlib/README.md, slakd/README.md, discd/README.md and gitd/README.md (changed)
  job: describe bounded retention with stopped payloads included in health counts
  names: [retained inbound]
  never: promises unbounded redelivery
- path: chanlib/dedup.go (changed)
  job: claim creates and release only on proof that no delivery occurred
  names: [OpenAdapterStore, deliverOnce]
  never: replays an unknown or partial create
- path: chanlib/chanlib.go and chanreg/httpchan.go (changed)
  job: carry bounded HTTP failure reasons and Retry-After through the adapter boundary
  names:
    [StatusError, ResponseError, Post, SendMessage, postInbound, adapterErr]
  never: repeats a transport attempt except changed legacy credential repair
- path: runed/runstore/state_index.go (new)
  job: declare spawn expiry and live pointers with a marked backfill
  names: [MigrateStateIndexes]
  never: changes the execution port
- path: runed/runstore/spawns.go (changed)
  job: select expiry and liveness from their work populations
  names: [DropSpawnsBefore, ExpireOrphans, countLive, LiveSpawnInFolder]
  never: reads finished history to discover active runs
- path: runed/db.go (changed)
  job: migrate runed work before serving
  names: [Open]
  never: migrates routd data
- path: store/feeds/message_delivery.go (changed)
  job: commit common retry decisions and acknowledgments atomically
  names:
    - PendingOutbound
    - 'PutOutboundFailure(ctx, message, failure) (Decision, error)'
    - PendingMessage
    - RecordDeliveryFailure
    - FailStatus
    - MarkDelivered
  never: finds retry eligibility after loading unrelated payloads
- path: ipc/ipc.go and routd/mcp.go (changed)
  job: record the first failed send through the same outbound message renderer
  names: [StoreFns.PutOutboundFailure, putOutboundRow, recordOutboundFailure]
  never: claims a retry was queued when persistence failed
- path: routd/turns.go (changed)
  job: remove the unused initial delivery path
  names: [deliverRow]
  never: retains a test-only production sender
- path: routd/db.go and routd/server.go (changed)
  job: suppress external message creation from configured source folders
  names: [SetDisabledGroups, mutedGroup, sendOutbound]
  never: persists mute configuration or changes a storage port
- path: routd/mcp.go and routd/turn/status.go (changed)
  job: apply source-folder send gates and render stored provider facts
  names:
    [
      buildRoutdFns,
      mcpDeliver,
      mcpAppendDoc,
      mcpSendVoice,
      executeStatus,
      publishOwedStatusLocked,
    ]
  never: suppresses authorization, placement or existing-message mutations
- path: routd/turn_status_test.go (changed)
  job: preserve ordinary legacy status and reject malformed provider facts
  names: [TestTurnStatusProviderMetadata]
  never: treats two absent attempt IDs as a provider refusal
- path: routd/muted_mcp_test.go (changed)
  job: prove muted message creation preserves evidence without platform effects
  names: [TestMutedFolderMCPText]
  never: substitutes a test-only sender for the MCP entrypoint
- path: routd/loop.go (changed)
  job: distinguish genuine wakes from due-work checks and apply source-folder send gates
  names:
    [
      maybeRetryOutbound,
      retryOutbound,
      'Enqueue(chatJID, wake)',
      Run,
      sweepChats,
    ]
  never: runs synchronous command processing for a maintenance check
```

## Atomic work keys

```text
primary state (changed) ── same guarded batch ──► work pointer (new)
        ▲                                            │
        └──────────── exact key ◄── due range ─────────┘
```

The index protocol reads only the primary keys named by a write. It guards the
observed revision and writes the state and pointer changes in the same batch.
A concurrent writer causes a reread, never a stale pointer. A failed caller
condition changes neither data nor work. Updates preserve untouched attribute
bytes, including legacy timestamp widths; pointer derivation uses the full
next state without rewriting that full state. Replace/import uses the same handle.
Batch packing includes derived writes; no atomic transaction is split.

`tasks.DueTasks` selects the `tasks/due` key range through
`objstore.IndexItems`. The primary remains the schedule authority.

Active schedules enter a due-time index. Claim moves them to `firing` and
removes that due key. Reschedule writes the next due key or a terminal state.
Pause and delete remove work. A missing initial cron time is a scheduled
initialization obligation; its consumer computes the first real deadline.
The startup recovery reader selects only `firing` keys.

## Turn transitions

Admission writes `running` and its startup/live and expiry pointers. A runtime
return writes the recovery obligation; a live guest is not runtime recovery
work. Startup reads only live pointers. The runtime consumer reconciles only
returned runs and the explicit breaker probe. Successful reconciliation
finishes the turn or schedules `pending_retry` at `next_attempt_at`.

A retry claim removes its due key. A status intent creates a status pointer;
publishing and acknowledging that exact attempt removes it. Finishing moves
the primary into `turn_archive` with its history pointer atomically. Both live
and archived history are keyed by start time. Expiry selects only older running
turns without an outstanding provider failure and guards the deadline again
at commit, so a concurrent restart cannot expire a fresh run.

`turns-v1` backfills both primary partitions once. The task migration remains.
Counting tests select one of 40 turns using two reads (pointer and primary),
and zero after acknowledgment. A concurrent restart mutation expires a fresh
run without the deadline guard and fails the test.

## Breaker obligations

Control writes schedule one immediate `routd_work/control/singleton` generation.
The consumer processes returned runs, then parks open state at `next_probe_at`.
Only the consumer can postpone work; concurrent producers always make it due.
Turn lifecycle, unread-span and route/group changes also schedule reconciliation.
Runtime recovery reads returned turns only when this work is due. Startup
still reconciles live turns. A deferred Busy probe uses the common retry deadline
without a new breaker episode.
A failed transition leaves its work pending. The work survives archival until
the breaker leaves probe state. Probe interruption compares the observed control
state and atomically guards the hydrated turn lifecycle, so a concurrent
successful completion cannot be reopened. Acknowledgment and rescheduling bind the
consumed generation, so they cannot erase a concurrent transition.

Dispatch registers an in-flight candidate before reading input or admission.
A control wake enqueues both refused and in-flight candidates; an active
worker retains the wake as another pass. Each new attempt clears its previous
refusal. This closes the read-to-refusal registration race.

The control wake enters the queue directly; it does not reenter synchronous
command processing while a candidate holds the chat lock.

`control-work-v1` backfills the singleton once. Route and group writes need no
backfill: startup rebuilds the chat queue and their next mutation schedules work.

`TestControlWorkReadsOnlyDueState` measures zero breaker reads between
transitions and deadlines. The control tests preserve concurrent generations,
hydrated deadlines, completed probes, archived retries and busy recovery.
`TestControlWorkRearmsUnownedProbe` prevents a probe without an owner from
remaining closed to admission. `TestInterruptTurnKeepsConcurrentCompletion`
requires the atomic lifecycle guard. Thirteen guard mutations fail their tests.

## Retained inbound transitions

`Retain` enters held state once per message ID and writes both the due pointer
and backlog increment in the same guarded batch. A repeated platform event
changes neither deadline nor count. The clock selects due pointers, sorts
only that set by `first_seen_at` and ID, and loads at most 50 payloads.
Transient failure moves the due pointer. Permanent or exhausted failure retains
the payload and count with `retry_state=failed` and removes its due pointer.
Acceptance removes the primary and pointer and decrements the count exactly once.
Completion guards the observed revision and failure count. A stale completion
does nothing and returns no storage error; the winning row owns the next action.
Duplicate retention does not reset a stopped episode. Malformed payloads stop
without an HTTP request.

Before a direct send, a retention-enabled client reads the exact message key.
A held row returns its stored failure and notice without another POST, even when
due; the sweep owns replay. Pending state carries an explicit transient class
and stored retry time; stopped state carries a permanent class. Lookup or metadata
failure returns `ErrInboundUnavailable`, since custody is unconfirmed. GitHub
returns 503 for that condition before classifying a held failure. A missing row
permits the first direct attempt. Concurrent first admissions can both read absence;
the router's stable message ID prevents duplicate ingestion.

The stored `attempts` is the failed-attempt count. One renderer writes the count,
`retry_state`, canonical notice and pending deadline. Due reads validate the count,
state and deadline, then recheck the hydrated state and deadline before delivery.
Each row owns its delivery failures. `SweepInboundOnce` returns discovery and
transition errors; the sweep logs them and runs again on its next 15-second tick.
A permanent store error never parks the sweep; each message's own budget bounds
its redelivery.

The startup `inbound-due-v1` marker gates pointer backfill; the counter's
create-if-absent write gates its initial count. `inbound-retry-v1` then normalizes
rows without `retry_state` through the shared decision using their prior count.
Active rows retain the exact stored deadline. Exhausted rows retain their payload
without a due pointer. Each guarded row update records its normalized state, so
an interrupted migration cannot charge the same failure twice. The marker is last.
A completed migration reads only those three keys. All migration steps remain.
The HTTP `pending_inbound` field counts every held payload, including stopped rows.
One of 40 due messages reads two rows; health reads one. Sixty due messages
read 60 pointers and 50 payloads, preserving the existing oldest-first order.

## Run transitions

A queued spawn writes expiry and live pointers. Start keeps it live. Exit,
error and kill remove live pointers; immutable creation time determines its
expiry key. Startup reads only live pointers for orphan teardown. Admission
counts live pointers and dereferences only live runs for a folder check.
The hourly retention timer reads and deletes only expired keys and guards
creation time at deletion. `spawns-v1` backfills existing data once.

## Outbound transitions

Queuing a delivery writes its next attempt deadline and due pointer. Each
transient failure atomically increments the attempt count and schedules a full
backoff from that failure, capped at one hour. Exhaustion or permanent refusal
moves pending to failed under a must-exist guard. A confirmed delivery removes
pending and failed work together; status acknowledgments still fence revisions.
Replay moves a failed row back to pending, due immediately, with a fresh budget.

The first failed delivery commits its message, count one, decision and due pointer
in one batch through `PutOutboundFailure`. Never-attempted queued announcements
keep count zero. Duplicate identities retain their stored count and deadline;
a confirmed sent identity creates no retry obligation. Failure transitions use
the observed delivery revision. A stale attempt cannot adopt newer work by rereading.
MCP returns the common notice only after persistence succeeds, with the router
as the scheduled resend owner. File sends and unknown create outcomes stop.
The unkeyed REST outbound endpoint records a terminal first failure; it cannot
promise safe replay. Its failure response is HTTP 400, including a failure to
record that outcome. A successful platform send returns HTTP 200 even if recording
fails. Both paths retain thread placement and failed-message evidence.

`SEND_DISABLED_GROUPS` suppresses external message creation by the source folder.
One process-local `routd.DB` gate covers MCP sends, deferred delivery and status
creation after placement resolution. Suppressed work follows the existing success
acknowledgment without a platform ID or another retry. Existing message mutations,
panes, internal folder messages and operator REST sends retain their behavior.
Forwarding retains its existing audit-only evidence.

The consumer reads at most 200 due pointers and exact delivery/message keys.
Two hundred delayed messages cannot hide one due delivery: that fixture reads
three rows. `outbound-v1` backfills existing pending work once. Legacy rows
have no recorded last-attempt instant, so their initial key preserves the
creation/queued-time calculation; subsequent failures write explicit deadlines.
Every pending delivery carries an explicit deadline: `outbound-retry-v1`
materialized the missing ones once, and no live instance holds a pending
delivery without one (measured 2026-11-30), so the legacy decoder and that
migration are gone. Runtime delivery reads explicit deadlines. The common policy applies on the next failure, including to rows
already at or above ten failures. `PendingMessage.NextAttemptAt` is internal
data, not a REST/MCP field. Dead-letter REST and MCP responses expose the
persisted common terminal notice; replay clears it. `delivery_attempts` counts
failed attempts, including a permanent refusal. Existing counts remain unchanged.

## Message and progress transitions

An append resolves an existing message identity before reading chat state or
preparing a write. Duplicate delivery returns the stored row without scheduling
work again. New appends retain the observed chat-revision guard.

Appending a message writes chat-scoped identity, platform/status aliases,
turn/status or turn/reply pointers, and bot/source time pointers in the same
batch. A delivery resolves the stored identity before changing its state, so
append-order timestamp adjustment cannot strand it. Redelivery retains that
coordinate. Progress flush reads only updates whose publication deadline is due.

`messages-v1` walks the chat partition list once before workers start. Group
rename commits primary and derived pointer changes together from its guarded
journal images. Derived pointers never enter the rename journal as data. Index declarations
return complete keys: message indexes retain the primary's exact sort key;
due-time indexes append a SHA-256 source identity to the deadline. Composite
lookup partitions hash their tuple. This preserves full-width primary keys and
prefix-ID cursor ordering within DynamoDB's key limits.

## Onboarding transitions

An unprompted row owns a durable greeting generation and retry deadline.
Claiming a generation retains its work. Onbod queues the pairing token hash
and outbound message in one routd transaction through the common message
renderer. The generation fixes the message ID and timestamp across retries.
Onbod acknowledges only that generation. The raw credential remains only in
the existing outbound message body; delivery stops at its pairing expiry.
Reprompt and expiry rearm clear the whole generation. Queue/refusal verdicts
also persist a notice generation. The daemon queues still-applicable notices
after admission, then acknowledges their exact generation; immediate admission
cancels an unsent queue notice. Legacy prompted rows do
not acquire another greeting merely because the indexes are backfilled.

A committed pairing membership owns an acknowledgment obligation. Onbod reads
only that sender's awaiting rows, applies guarded admissions, then acknowledges
the membership revision. A new greeting generation checks existing pairing
once, covering pairing before onboarding and explicit reprompt.

Queue and approved-admission pointers are partitioned by gate. An onboarding
or gate mutation atomically wakes each affected gate, including deletion and
raw manifest replacement. This before/after companion renderer uses the same
`Query` and `GuardedBatch` port. Internal gate work carries a generation and due
time; its due pointer changes in the same transaction. The consumer reads only
due gates, exact configuration, today's quota and the oldest eligible queue.
It removes empty/disabled work and schedules exhausted gates at UTC midnight.
Admission commits against the observed owner version and queued-row state;
acknowledgment also fences concurrent quota or configuration changes.

`onboarding-v1` and `pairings-v1` backfill each owner's existing rows before its
workers start. Gate work and derived pointers are hot implementation state;
the existing onboarding and gate REST/MCP resources remain the management API.
The onboarding archive carries optional `work` attributes for prompt and notice
generations. Message archives carry optional `delivery` attributes for retry
deadlines, operations and credential expiry. Readers accept archives without
these fields. Restores preserve pending work without copying index revisions.

Measured by `TestOnboardingReadsOnlyDueWork`: forty unrelated rows plus one
greeting read two items; the acknowledged pass reads zero. An idle daemon tick
reads no onboarding rows. Each admission batch recounts today's approved keys;
quota reads exclude historical days. Tests cover
pairing before onboarding, reprompt, FIFO admission, midnight, gate replacement,
quota release, owner-version races and archive restoration. Eleven disabled
guards fail their tests; stale-notice, archive-loss and delivery-metadata races
also fail before their fixes.

## Config reads are consistent and hold no copy

Config writers already bump their owner's scope marker in the same transaction.
A reader of config holds no copy of it between two reads (`CLAUDE.md`, "No
caches"). proxyd reads `proxyd_routes` for each request and `web_routes` for
each `/pub/*` request. dashd reads the route table and the task list for each
page. googd reads the Drive bindings on each poll tick. Each read runs under
`objstore.ReadConsistent`: one marker read, the table read, one marker read,
and the table read again when the version moved. Missing, held or unreadable
markers return an error. There is no stale-on-error fallback. A matched proxyd
route names its own backend, so the auth policy and the backend come from one
read. Authorization continues to read current grants independently. Read
errors propagate to HTTP 503, including the public-file path; an unreadable
access-rule table never means an empty rule set.
`TestRoutesAreReadFromTheStoreOnEachCall` rewrites a row without a marker bump
and reads the new row. A read that keeps a copy and skips the marker fails
four tests in `proxyd/route_reads_test.go`: the read on each call, the held
marker, the consistent reload and the missing version.

## WhatsApp retained files

The ledger recovers its existing JSON files once at startup. A successful
retain write adds the payload to the pending set. An accepted delivery removes
the file and its pending entry together; failed unlink keeps the entry.
Acknowledgments identify the payload generation, so a newer retain survives an
older send. One drain sends the oldest pending payloads and stops at the first
delivery failure. A remaining obligation schedules a retry after 30 seconds;
an empty set owns no timer. Startup recovery is immediate. No file-format
migration is needed.
Each retain orders the pending set; each send selects its current oldest row
after the previous await. A shared serializer also covers failed-retention
delivery. One callback updates delivery health for every successful send.
The counting filesystem test measures zero directory or payload reads on
repeated drains. Nine mutations fail, including discovery, overlap, generation,
clone, unlink, empty timer, startup recovery, transport serialization and order.

## Google file polling

Google comments require time-triggered API reads. The existing routd scope
marker identifies binding changes. A verified binding snapshot is reconciled
into googd's per-channel `file_poll` partition on startup and committed changes.
New or reactivated bindings enter active work immediately. Removed bindings
become inactive and retain their cursor. Each active row owns a due pointer.
The worker reads only due rows and verifies their binding by file ID before
calling Google. Cursor, status, backoff and `next_poll_at` commit together under
the consumed revision. Successful ordinary polls schedule the configured
interval; rate limits and server errors retain the 30-second to 15-minute
backoff. Failed persistence leaves the old obligation pending.

`file-poll-v1` backfills the channel's existing work keys once. The row and index
are hot adapter state; `gdrive_files` remains the existing managed resource.
The global owner marker is deliberately reused; unrelated config changes may
refresh the snapshot without introducing another invalidation format.
The counting test measures at most eight reads for one due file among forty
future files; an idle pass reads one marker. Seven guard mutations fail,
including due range, hydration state, binding incarnation, revision, backoff
and elapsed time across earlier files. Restart retains cursors and deadlines.

## Dashboard refreshes

Task refreshes reuse the immutable REST result under the existing settled
routd version. Authorization runs on each render, before the 500-row window.
Activity keeps its bounded time-key feed and resolves ordinary chats against a
verified route snapshot. Token JIDs read only their indexed credentials; token
writers create or remove those pointers atomically. `route-tokens-v1` backfills
existing credentials once. Unreadable or held snapshots never expose rows.
No HTTP fields or authorization rules change. Task-list failures propagate as
errors; they cannot be cached as successful empty results. Two unchanged
refreshes read two markers and no tables. One token JID among forty unrelated
credentials reads two rows, then zero after revocation. Three access-path
mutations fail; a task-read fault test fails before error propagation.

## Approval verdicts

Held calls register a waiter before reading their authoritative row. A verdict,
expiry or removal writes one coalesced `routd_work` obligation in the same
transaction. The DB's consumer reads at most 200 due approval keys, sends wake hints and
acknowledges only the observed generation. An unchanged held row owns no work.
Waiters reread under the settled owner version after notification; store errors
schedule a read retry. A held manifest replacement cannot authorize a call or
turn its temporary deletion into a final verdict. Their
deadline still uses conditional expiry and a final read when another verdict
wins. The consumer starts on registration, parks without a timer when no waiters
remain, and cancels its reads before joining at DB close.
`approvals-v1` backfills existing final verdicts once. Work is hot internal
state; pending actions retain their existing management resource.

The counting test measures zero rows for forty held calls, two rows for one
verdict and zero after acknowledgment. Nine mutations fail: scheduling,
generation, notification, registration order, retry, removal, cancellation and
batch bound and settled version.

## Pending input ordering

A chat with `input_last` past `agent_cursor` holds waiting input. The reader
reads the `chats` partition once and keeps each chat whose
`max(input_first, agent_cursor)` sorts at or before the bound. The live turns
are the `turn_context` partition: deferred input is selected by folder, and
admitted input is checked by chat even when its route changes folders. Both
partitions are small, so each is its own index.

Appends bind their span write to the chat revision used to compute it. A
conflict retries the whole append, including timestamp selection. The message,
span, derived keys and folder count commit together. A refused append is a
duplicate only when its message ID already exists; other refusals remain errors.

`TestInputIndexReadsOnlyEligibleChats` reads two rows with forty irrelevant chats.
Consumption removes the key; long cursor ties and concurrent hydration remain
correct. `TestInputSpanKeepsConcurrentAppend` fails when the observed-revision
guard is removed. `TestInputOrderKeepsAdmissionAcrossRouteChange` requires the
chat-specific admission index.

## Wildcard policy discovery

Authorization reads the `acl/wildcard` partition directly; `acl-wildcard-v1`
ran on every instance, so the read no longer checks its marker. Other daemons
do not backfill the owner's store. Exact-principal reads stay keyed.
Only an asterisk in the principal coordinate enters that partition; wildcards
in actions, scopes or predicates do not qualify. Primaries remain the policy
authority. The common ACL decoder rejects unreadable rows, and owner-version
checks retain a consistent policy. Every authorization reads current pointers;
no policy decision is cached. Revocation deletes the pointer atomically.

`acl-wildcard-v1` validates existing coordinates and backfills once. The marker
is written only after the index is complete. Manifest replacement and rename
use the common indexed writer for forward and reverse transitions.

`TestACLWildcardIndexReadsOnlyWildcardRows` reads two rows with forty
unrelated grants: one pointer and its primary. Revocation leaves no read row. Policy, manifest replacement and forward/reverse rename
tests preserve wildcard deny behavior. Nine mutations cover selection,
principal parsing, pointer production, migration validation and its marker,
read errors, rename maintenance, upgrade readiness and its error cause.

## Delivery and CLI cleanup

Adapter requests make one transport attempt. Structured refusals carry the
shared failure fact and Retry-After over HTTP; unknown or partial creates stop
as unresolved. A first refusal releases the claim only with explicit proof
that no delivery occurred. Discord and Telegram retain partial chunk claims.
Legacy credential repair and rejected HTML repair each allow one changed request.
Slack `ok:false` alone does not prove refusal: `internal_error` and `fatal_error`
can follow partial success, per [Slack's message API](https://docs.slack.dev/reference/methods/chat.postMessage/).
GitHub rate-limit facts retain the primary reset and the secondary minimum when
no retry header is supplied, per the [GitHub rate-limit documentation](https://docs.github.com/en/rest/using-the-rest-api/rate-limits-for-the-rest-api).

Onbod queues deliveries through its existing routd store handle. It has no
outbound HTTP client or service-token exchange. `AUTHD_URL` remains required
for inbound token verification.

Token `send --wait` and `--stream` share the existing replaying turn stream.
The SSE client has no total body deadline; the POST keeps its thirty-second
timeout. The operator-direct path still reads the indexed reply range because
its current contract ends on quiet time rather than a turn completion event.

## Hot paths: one write and the fewest reads

The owner set the aim on 2026-11-29, verbatim: "routd should just receive the
messages quickly and then handle them itself; definitely not a sync delivery",
"it should be typically 20 ms or so, or even 10", and "the state is handled badly
or wrongly structured". Schema and entity changes are approved. The storage port
keeps `Query` and `GuardedBatch`, authorization keeps its model, and no process
holds a copy of a read.

### Measured cost before the change

`routd/turn_profile_test.go` `TestTurnStoreProfile` counts every call of one
addressed turn on the store port, at `ccd7f3e92` (the second turn of the test).
`routd/ingest_cost_test.go` `TestStoreCallLatency` measures one call on the test
endpoint: a batch of one write takes 2.0 ms (p50) and a point read 0.56 ms (p50).

| Phase          | Reads | Batches | Largest sources                                                          |
| -------------- | ----- | ------- | ------------------------------------------------------------------------ |
| accept         | 7     | 1       | chat 2, message 2, routes 1, work 1, id pointer 1                        |
| admit          | 115   | 4       | policy 64 (7 reads of one policy), chat 11, turn 7, routes 5, session 5  |
| reply          | 33    | 4       | policy 16, turn 3, chat 3                                                |
| result         | 13    | 4       | turn 7                                                                   |
| finish         | 26    | 6       | turn 11, work 3, result 2                                                |
| one whole turn | 194   | 19      | 213 calls; an accept into a chat with a worker adds a command pass of 28 |

The accept also waits for the chat lock while the worker holds it (BUGS `L970`).

### Why the calls happen

1. **The accept does the worker's job.** `ingestMessage` resolves the parent, the
   thread, the verdict and the route, appends the row and runs a command pass.
2. **A pass reads one fact many times.** The chat item is read 11 times in one
   admission, the turn 7 times, the policy 7 times. Each function reads what it
   needs and passes nothing down.
3. **A transition is several writes.** Admission writes the turn three times
   (`OpenTurnContext`, `SetTurnAddressed`, `SetTurnTriggerMsg`). The end of a run
   writes it four times (`SetTurnRunID`, `SetRunReturned`, `FinishTurnStatus`,
   `AcknowledgeTurnStatus`).
4. **Small state is read through pointers.** A write to an indexed entity first
   reads the item (`indexPoint`) and then puts every pointer again. A read through
   a pointer partition costs one query plus one point read for each pointer. The
   partitions behind these pointers are small: `turn_context` holds only live
   turns, and `chats` holds 136 items on krons.
5. **One turn is five entities.** `turn_context`, `turn_archive`, `turn_results`
   and `run_turns` hold one turn, and a read by turn id tries two of them.
6. **A routed append moves a counter.** `message_folder_counts` is one item per
   folder, written by compare-and-swap on every routed row. Every chat of a folder
   writes the same item. The readers are one dashboard page and the folder scan of
   a search, which reads the keys as the list of folders.

### Entities on the hot paths

| Entity                  | Writer                            | Hot readers                               | Target                                                                       |
| ----------------------- | --------------------------------- | ----------------------------------------- | ---------------------------------------------------------------------------- |
| `inbound` (new)         | accept                            | the chat's worker                         | partition `routd`, sort `chat ␟ id`; `body`, `received_at`; no pointer       |
| `messages`              | the worker and the agent tools    | the pass, by cursor                       | unchanged key; the append reads the id pointer and the chat's newest key     |
| `chats`                 | append, cursor advance, pins      | every pass                                | read once in a pass and passed down; `is_group` rides the append; no pointer |
| `turn_context`          | admit, run return, result, finish | admit, replay, recovery, status           | one write for each transition; the live partition is the index; no pointer   |
| `turn_archive`          | finish                            | history, a read by id after the turn ends | unchanged; keeps `turn_archive/started`                                      |
| `turn_results`          | `submit_turn`                     | finish, usage pages                       | unchanged in this change                                                     |
| `run_turns`             | run return                        | typing and error flags of one run         | removed; the turn item holds `run_id`; one run carries one turn              |
| `turn_control`          | refusal, probe, retry             | admit, recovery                           | unchanged item; not indexed                                                  |
| `routd_work`            | approvals; control companions     | the 30 s consumer                         | `approvals` unchanged; `control` kept, see below                             |
| `message_folder_counts` | every routed append               | `dashd` groups page                       | removed; the page counts the folder feed                                     |
| `state_index`           | every write of an indexed entity  | pointer reads                             | holds pointers only for large partitions                                     |
| `acl`, `acl_membership` | operator and agent grants         | every policy read                         | unchanged; one policy read for each operation                                |

### Target layout

```text
adapter ── POST /v1/messages ──► accept (changed): checks in memory, 1 write
                                    │ inbound row (new)
                                    ▼ wake in process
                              chat worker (changed), under the chat lock
                                    │ 1 read: the chat's inbound rows
                                    │ each row: lookups, append; the batch
                                    │ deletes the inbound row
                                    ▼
                              pass (changed): chat, routes, group, session,
                              policy read once and passed down
                                    │
                                    ▼
                              admit (changed): 1 write of the whole turn
                                    │
                                    ▼
                              run ── return (changed): 1 write
                                    │
                                    ▼
                              finish (changed): 1 batch, turn to archive
synchronous command pass inside the accept (removed)
```

- **Accept.** No read and one batch of one item. The checks that need no store
  stay in the request: required fields, channel ownership, sender scheme and the
  idempotency key. A repeated id finds its inbound row and writes nothing. An id
  that the worker already appended gets a new inbound row, and the append drops
  it against the `message/id` pointer. So the stable id still decides.
- **Worker.** `processChat` drains the chat's inbound rows first, in the order
  routd received them. All lookups run there: the reply parent, the thread
  engagement, the verdict of a reaction and the verdict command. A store failure
  leaves the row, and the queue retries the chat. A start and the 30 s tick read
  the keys of the `inbound` partition and wake each chat in it. The partition
  holds only rows that are not appended, so this read is the size of the backlog.
- **Command pass.** A chat with a running turn still gets its command pass, on
  its own goroutine. One pass is queued for a chat at most.
- **A pass reads a fact once.** The pass holds the chat item, the route table,
  the group, the session and the policy as values. A callee takes the value.
  A value lives for one pass and no longer, so this is not a cache.
- **A transition is one write.** Admission writes `addressed` and
  `trigger_msg_id` with the turn. The run return writes `run_id` and
  `run_returned` together. Finish moves the turn to the archive in the batch
  that settles its status.
- **The partition is the index for small state.** A reader of live turns reads
  the `turn_context` partition and filters. A reader of chats with input reads
  the `chats` partition. `messages`, `message_delivery`, `scheduled_tasks`,
  `turn_archive` and the onboarding entities keep their pointers, because their
  partitions grow with traffic.

### What the target removes

| Removed                                                                                                                                      | Replaced by                                                       |
| -------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------- |
| the append, the lookups and the command pass inside `POST /v1/messages`                                                                      | the `inbound` row and the worker                                  |
| `SetChatIsGroup` as its own read and write                                                                                                   | `is_group` in the append batch, written when it differs           |
| `run_turns` entity, `SetTurnRunID` batch, `TypingJIDsForRun`, `status_chats`, `AddTurnStatusChat`                                            | `run_id` on the turn; the status goes to the turn's return chat   |
| `message_folder_counts` entity, `addFolderCount`, `tryCountFolderMessageBy`                                                                  | a key-only count of the folder feed on the one page that shows it |
| pointers `turns/live`, `turns/folder`, `turns/chat`, `turns/recovery`, `turns/retry`, `turns/status`, `turns/expiry`, `turn_context/started` | one read of the live `turn_context` partition                     |
| pointer `chats/input`                                                                                                                        | one read of the `chats` partition                                 |
| `Indexed` for `chats`, `turn_context`, `turn_control`, `routes`, `groups`                                                                    | plain writes; a turn write guards its own `revision` attribute    |
| `SetTurnAddressed`, `SetTurnTriggerMsg` as writes                                                                                            | attributes of the admission write                                 |
| repeated `ReadPolicy` in one dispatch                                                                                                        | one `ReadPolicy`, evaluated for each decision                     |
| the pointer put for a key the item already had                                                                                               | `IndexChanges` puts only a new key                                |
| the item read before a `Put` that requires absence                                                                                           | the absence condition of the batch                                |

`routd_work/control` stays. The CLI writes a group row and onbod appends a
message from their own processes (`cmd/arizuko/main.go` `PutGroupRow`,
`onbod/main.go` `PutOutboundOnce`), so a wake held in routd's memory would miss
their writes. The companion write stays on `routes`, `groups` and
`turn_control`. It leaves `chats` and `turn_context` only when a test shows that
every writer of those two is routd's process.

### Migration

The change moves forward only, and a live row needs no rewrite.

- `inbound` is a new table. `PrepareOwner` makes it at start.
- A message that an old binary accepted is already in `messages`. The startup
  sweep of the chats feeds it as before.
- An entity that stops being indexed keeps its `_index_revision` attribute and
  its pointer items. No code reads them. A turn write guards `revision`, and an
  absent `revision` is the guard for a row that an old binary wrote.
- `run_turns` and `message_folder_counts` keep their tables and rows. No code
  reads them, and no code deletes a table.
- The reindex markers of the removed pointers (`turn-access-v2`,
  `chat-input-v1`, `control-work-v1`) are not read after the pointers leave;
  `turns-v1` now names only `turn_archive`. Pointer items an old write left in
  `state_index` stay, and no code reads them.

### Order of work and state

| Step | Change                                                                | State                                 |
| ---- | --------------------------------------------------------------------- | ------------------------------------- |
| 1    | measure: request duration, call counts for each phase                 | done                                  |
| 2    | accept writes one `inbound` row; the worker appends                   | done                                  |
| 3    | `is_group` in the append batch; route table read once for each append | done                                  |
| 4    | one policy read for each dispatch and each tool socket                | done; a tool call still reads its own |
| 5    | the pass holds chat, routes, group and session                        | not built, see below                  |
| 6    | admission and run return are one write each                           | done                                  |
| 7    | `run_turns` and `status_chats` removed                                | done                                  |
| 8    | index writes: only new pointer keys; no read before an absence `Put`  | done                                  |
| 9    | `turn_context` and `chats` leave the pointer index                    | done; `Indexed` stays, see below      |
| 10   | `message_folder_counts` removed                                       | done                                  |

`chats` and `turn_context` keep the `Indexed` wrapper with no pointer keys.
About 25 writers set their attributes, and the wrapper gives each write its
revision guard and its `routd_work/control` companion, for one point read for
each write. A plain write needs every writer to carry both itself, which is a
change of its own.

Each step keeps the tree green. `TestAcceptIsOneStoreWrite` bounds the accept
and `TestTurnStoreProfile` bounds each phase of a turn; a step that lowers a
count lowers the bound in the same commit.

### Measured cost after steps 1 to 4, 6 and 8

The same tests, the second turn of the profile. The worker's append of the
accepted row is in the admit phase now.

| Phase          | Reads before | Batches before | Reads after | Batches after |
| -------------- | ------------ | -------------- | ----------- | ------------- |
| accept         | 7            | 1              | 0           | 1             |
| admit          | 115          | 4              | 75          | 3             |
| reply          | 33           | 4              | 32          | 4             |
| result         | 13           | 4              | 13          | 4             |
| finish         | 26           | 6              | 26          | 6             |
| one whole turn | 194          | 19             | 146         | 18            |

A burst of 50 messages into a chat with a running turn took a median of 37 ms
for one accept, and 594 ms at p99. The accept now takes 5 to 9 ms at the median
and 25 ms at p99 on the same test endpoint, under a host load of 12. The command
passes of that burst still make about 1,080 reads; step 9 cuts the pointer
reads among them.

### Measured cost after steps 6, 7, 9 and 10

The same tests at `6e8f5facb`, with the policy read of `ad00566d5` (one
ancestor walk, no marker read) and the reply-pointer read of `d29f834e6`.
Items are the writes of all batches of the phase.

| Phase          | Reads before | Batches before | Items before | Reads after | Batches after | Items after |
| -------------- | ------------ | -------------- | ------------ | ----------- | ------------- | ----------- |
| accept         | 0            | 1              | 1            | 0           | 1             | 1           |
| admit          | 75           | 3              | 16           | 70          | 3             | 10          |
| reply          | 32           | 4              | 12           | 27          | 4             | 11          |
| result         | 13           | 4              | 11           | 12          | 4             | 5           |
| finish         | 26           | 6              | 16           | 21          | 5             | 10          |
| one whole turn | 146          | 18             | 56           | 130         | 17            | 37          |

Step 5 is not built. The reads it targets are real (`chats` 13, `routes` 6,
`sessions` 5 and `groups` 3 in the admit phase), but writes inside the pass
change the facts a held value would carry: idle expiry deletes the session,
`EnsureTopicLineage` writes the forked topic's session between the prompt and
the run, and the append moves the chat item. A value threaded through the pass
has to be read again after each of those writes, and that rule is a change of
its own.

## Open questions

- Can external Go callers accept the confirmed-insertion result added to
  `Store.AppendMessage`? `PutMessage` retains its error-only signature.
- Can external turn-callback clients accept a recorded terminal refusal for an
  unknown provider reason? The canonical classifier stops unknown failures.
- Should external runed Go clients consume the added `APIError.RetryAfter` field?
- Can external channel clients consume the standardized failure status and
  Retry-After header contract? No new JSON failure schema is introduced.
- Can external `/v1/outbound` callers accept HTTP 400 for terminal delivery
  failures? The unkeyed create cannot promise safe automatic replay.

- Should a separate user-facing API deliver terminal notices across daemons?
  Dead letters expose the notice; no cross-daemon notification contract exists.

- Retained ingress stops after ten failures and keeps its payload without a due
  pointer. Should its existing operator surface expose exact-ID replay? Keep
  the payload and failed health state; duplicate ingress must not reset it.
- Should Slack acknowledgement wait for confirmed durable acceptance? A failed
  retention lookup blocks HTTP delivery to preserve stored retry limits. Events
  already acknowledged by the platform have no confirmed custody in that case.
- The unified policy removes `MAX_TURN_RETRY` and `MAX_OUTBOUND_RETRY`.
  Existing environment files remain readable, but those values no longer select
  behavior; routd logs an error at startup when either is set. Should the CLI
  also report obsolete retry settings during generation?
- Browser EventSource errors expose neither HTTP status nor Retry-After.
  Treat lost streams as transient under the common budget. A richer fetch-based
  stream decoder would expose those facts but adds a separate protocol change.

- Which stream/auth/completion contract should replace operator-direct send's
  keyed reply poll? The `/me` stream needs a public endpoint, live user grants
  and a topic; it has no replay or equivalent quiet-time completion contract.
  Keep the existing local operator contract until that decision.

- May provisioning drop onbod's unused `AUTHD_SERVICE_KEY` and `ROUTER_URL`?
  The daemon accepts existing environments and does not need those values.

- The archive adds optional `work`, `delivery` and `attachment_retry` metadata. Does any external
  archive consumer require a version signal for these additive fields?
- Onbod uses its existing routd store handle to enqueue greetings atomically
  and acknowledge pairing revisions. If this handle becomes remote, which
  durable command surface should carry these two cross-owner transitions?
- Pairing credentials expire ten minutes after mint. Expired queued greetings
  stop delivery; should a new generation start automatically or require the
  existing inbound/reprompt trigger?
- Run retention currently deletes every state after seven days. Should active
  spawns be exempt? This change preserves the existing all-state contract.

## Preserved contracts

1. Proxyd route/ACL freshness is a request contract. Keep immediate revocation
   and use existing version markers; do not introduce a time-based cache.
2. Retention orders due rows by `first_seen_at`. Keep that order by sorting
   due pointers before selecting 50. The read cost is O(D), not O(50).
3. Cross-daemon state notifications must remain durable across a failed HTTP
   call. Any added notification contract must name its retry and acknowledgement.

## Contract

Baseline: detached `ba80338b4b372c61374e3534f5f326d069baf96b`; no live-instance actions are authorized.
Counting stores measure key-selected rows, including rows hidden by filters.
Work consumers read O(D) work rows and exact primary keys. Each admission batch reads only today's approved rows for its gate. Configuration snapshots check exact version keys;
current ACL reads select all wildcard-principal grants before matching. These costs are separate
from due work and remain explicit in the inventory.
Tests cover entry, reschedule, acknowledgement, deletion, competing writes,
restart migration and a second migration run that reads only its marker.
Each guard is disabled in a mutation run and must make its test fail.
Covering tests run one package at a time. Final gates run `./routd` and
`./store` once each with `-short -timeout 45m`, then `make lint` once.
