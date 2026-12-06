# store

The access layer for the tables the split topology shares.

## Purpose

`store` is a library, not a daemon: the door onto one owner's tables plus the
typed accessors over them. `served.go` is the only place that dials the
instance's store server, and every package below reads and writes through the
handle it answers.

`ActiveProgress` reads the latest status of running or pending-retry turns.
Normal history and replay queries exclude status rows before applying their
limits. Web readers add active snapshots independently of those cursors.

A provider refusal atomically stores its attempt, classification and reset with the pause and breaker state. Missing classifications remain unknown; invalid stored classifications return an error.

## Layout

| Package                                         | Holds                                                                                                                                                                                                         |
| ----------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `store`                                         | the `*Store` handle and its doors: opening and preparing an owner, the write funnel, `WriteSet`, the audit glue, the keyring, the cursor transition, the work queue, the index migrations                     |
| `store/schema`                                  | what is stored, with no I/O: entity names and owners, `KeySep` and the key builders other packages share, the ordered widths, the state indexes and their companion writes, the scope and folder-scope tables |
| `store/acl`                                     | grants, membership edges, user profiles                                                                                                                                                                       |
| `store/routes`                                  | routing rules, route tokens                                                                                                                                                                                   |
| `store/chats`                                   | chats, sessions, reply state, system messages                                                                                                                                                                 |
| `store/groups`                                  | groups, watchers, network rules, installed packages                                                                                                                                                           |
| `store/tasks`, `store/secrets`, `store/invites` | scheduled tasks and their runs; sealed secrets, OAuth halves and the use log; invites and redemptions                                                                                                         |
| `store/messages`                                | messages, the inbound queue, the archive import; the append batch                                                                                                                                             |
| `store/turns`                                   | turn context, archive, control and results                                                                                                                                                                    |
| `store/feeds`                                   | the projections of `messages` (folder feed, activity, delivery queue, attachment retry) and the scans over them                                                                                               |
| `store/ingress`                                 | the tables satellite daemons read to accept outside traffic: gitd sources, googd Drive files, slakd panes, web and proxyd routes                                                                              |
| `store/onboarding`                              | onboarding, gates, pairing                                                                                                                                                                                    |
| `store/folders`                                 | the two operations that write every folder-scoped entity: seeding a folder and purging one                                                                                                                    |
| `store/storetest`                               | the test openers and fixtures the entity packages' tests share; no production importer                                                                                                                        |

Where a symbol goes:

- **Every state index and every ordered width is declared in `store/schema`.**
  `Store.Obj` wraps every handle with `schema.StateIndexes`, and writers in a
  dozen packages write through `Obj` directly (`resreg.Apply`, `arizuko apply`,
  onbod `writeWorld`). An index or a width declared in an entity package would
  apply only in a process that links that package: a lost index on a live
  write, with no error. So an attribute an index or a companion reads is a
  `schema` constant.
- **An attribute or key only one entity package uses stays unexported in it.**
- **The root holds no entity logic**, and nothing in `store/schema` imports it.

Each package imports only the ones above it, measured acyclic:

```
schema     <- core, objstore, retry
store      -> schema
chats, routes, acl, tasks, secrets, invites -> store, schema
groups     -> acl, tasks
messages   -> chats, routes, tasks
turns      -> chats, groups, messages, tasks
ingress    -> routes
onboarding -> acl, messages, routes
feeds      -> chats, messages, tasks, turns
folders    -> groups, tasks, turns
```

An entity function takes the store as a parameter, after the context where it
takes one: `messages.PutMessage(s, m)`, `chats.ChatItem(ctx, s, jid)`. A
multi-table batch stays whole in one function in one package (§ Multi-table
writes); the packages split its write builders and attribute names, never the
batch.

## Every table is an entity

`schema/entities.go` names every table this package holds as an objstore entity,
read and written through objstore's two primitives, so the package issues no
statement of its own. Message search is not a table: `feeds/messages_scan.go` reads
`messages` and `message_folders` newest first, a page at a time, and routd
matches each row (`routd/README.md` § Message search).

Each entity file argues its own coordinate in its header: what the partition
costs, which reads become the reader's work, and which attribute is ordered
and why. The table is the summary; the file is the authority.

| Entity               | Coordinate                                                       | Attributes                                                                                                                                                                                                                                                                                          |
| -------------------- | ---------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `inbound`            | one partition, then the chat and the message id                  | `body`, the accepted request; `received_at`. One item for each message routd accepted and has not appended. The append batch deletes it                                                                                                                                                             |
| `messages`           | the chat, then `core.TS` of the instant plus the message id      | sender, content, verb, source, attachments, topic, `routed_to`, errored, `is_observed`, turn id. Two messages can share an instant in one chat, so the id is in the key                                                                                                                             |
| `message_folders`    | the folder, then the message's own position                      | a pointer to the message, written when `routed_to` is stamped                                                                                                                                                                                                                                       |
| `message_activity`   | one constant partition, then the message's position              | the newest messages across every chat, swept at `ActivityRetention`                                                                                                                                                                                                                                 |
| `message_delivery`   | the delivery status, then the message's position                 | attempts. `sent` is the absence of an item                                                                                                                                                                                                                                                          |
| `chats`              | the chat JID                                                     | `agent_cursor`, `input_first` and `input_last` (the waiting user rows), sticky group and topic, errored, `is_group`                                                                                                                                                                                 |
| `sessions`           | folder and topic                                                 | `session_id`, `parent_topic`, `forked_at`, `observed_cursor`                                                                                                                                                                                                                                        |
| `chat_reply_state`   | JID and topic                                                    | `last_reply_id`, engagement window and folder, `disengaged_at`                                                                                                                                                                                                                                      |
| `system_messages`    | the folder, then the queue instant                               | source, kind, body. The drain deletes exactly the items it read, so an event that arrives after the read is never deleted unrendered                                                                                                                                                                |
| `turn_context`       | the turn id                                                      | one live turn: folder, topic, chat, trigger sender and message, return address, run id, state, `run_returned`, `retry_count`, `addressed`, `gateway_key_hash`, `attempt_id`, `input_last`, `provider_failure_attempt`, `provider_failure_kind`, `status_owed`                                       |
| `turn_archive`       | the turn id                                                      | a finished turn (`expired`, or `done` with its run returned; no status owed), whole; the write that finishes it moves it out of `turn_context`                                                                                                                                                      |
| `turn_results`       | folder and turn id                                               | session, status, recorded instant, and the harness, `metered` and per-model `models` usage the turn reported. Create-if-absent makes one terminal result one delivery. Provider refusals hold input without a result row                                                                            |
| `turn_control`       | `{routd, singleton}`                                             | the instance breaker: `phase`, `episode`, the held `folder` (empty holds every folder), the provider `reason` of a provider hold, `next_probe_at`, the probe turn and attempt, `successor`                                                                                                          |
| `groups`             | the folder                                                       | product, config, `container_config`, `cost_cap_cents_per_day`, added and updated instants                                                                                                                                                                                                           |
| `routes`             | `seq`, padded so text order is precedence, then target and match | `id` minted through `counters`, observe-window caps, `added_by` and `added_via`. `added_via` names the act, `picker` or `sole_world` for onbod, so a reader learns who wrote a rule without knowing which daemon did                                                                                |
| `route_tokens`       | the sha256 of the token                                          | JID, owner folder, context, `kind`: `route` for a delivery bearer, `pair` for an identity link                                                                                                                                                                                                      |
| `web_routes`         | the path prefix                                                  | `access`, redirect target, owning folder                                                                                                                                                                                                                                                            |
| `proxyd_routes`      | the path                                                         | backend, auth. proxyd serves runtime CRUD; compose and package installation also write owned route rows                                                                                                                                                                                             |
| `acl`                | principal, action, scope, params, predicate, effect              | `granted_by`, `granted_at`, `grant_option`                                                                                                                                                                                                                                                          |
| `acl_membership`     | child and parent                                                 | `added_by`, `added_at`. Roles and JID-to-sub claims share it                                                                                                                                                                                                                                        |
| `secrets`            | scope kind, scope id, key                                        | `value`, sealed AES-256-GCM, `created_at`. Surrogate OAuth adds `provider`, `refresh_val`, sealed like `value`, `expires_at` and `scope_list` to the same item, so an OAuth connect at `GITHUB_TOKEN` takes the item a pasted PAT at that key held. `provider` present is what marks the OAuth half |
| `secret_use_log`     | the instant a tool call resolved one                             | spawn, caller, folder, tool, key, outcome, latency                                                                                                                                                                                                                                                  |
| `network_rules`      | folder and target                                                | the per-folder egress allowlist                                                                                                                                                                                                                                                                     |
| `scheduled_tasks`    | the task id                                                      | owner, chat, prompt, cron, `next_run`, status, `context_mode`                                                                                                                                                                                                                                       |
| `task_run_logs`      | the instant a task ran                                           | task, duration, status, result, error                                                                                                                                                                                                                                                               |
| `pending_actions`    | the call id                                                      | one tool call held for a human verdict                                                                                                                                                                                                                                                              |
| `installed_packages` | folder and name, `''` for instance-wide                          | source, revision, manifest, asset hashes                                                                                                                                                                                                                                                            |
| `github_sources`     | the source key                                                   | gitd's sealed webhook secret, owning folder                                                                                                                                                                                                                                                         |
| `gdrive_files`       | the Drive file id                                                | the folder that binds it; googd polls exactly the files it names                                                                                                                                                                                                                                    |
| `user_profiles`      | the person's sub                                                 | username, daily spend cap                                                                                                                                                                                                                                                                           |
| `group_watchers`     | observer and source                                              | nothing: the pair is the fact                                                                                                                                                                                                                                                                       |
| `pane_sessions`      | team, user, thread                                               | the Slack pane's channel and context JID                                                                                                                                                                                                                                                            |
| `counters`           | the name of what it numbers                                      | the count; one counter, `routes.id`, moved by compare-and-swap                                                                                                                                                                                                                                      |
| `onboarding`         | the chat JID                                                     | status, `user_sub`, gate, created, prompted, queued and admitted instants. No credential: the link is a `pair` row in `route_tokens`                                                                                                                                                                |
| `onboarding_gates`   | the gate                                                         | `limit_per_day`, enabled                                                                                                                                                                                                                                                                            |
| `invites`            | the invite ref                                                   | `target_glob`, issuer, issued and expiry instants, `max_uses`, `used_count`                                                                                                                                                                                                                         |
| `invite_redemptions` | the person, then the instant                                     | one unspent redemption's `target_glob`; the point delete is the claim                                                                                                                                                                                                                               |

## Group settings preserve the harness document

`groups.config.harness` is one opaque JSON value. `GroupConfig` reads it;
`SetGroupSettings` replaces it while preserving unrelated settings and writing
an audit row in the same batch. These operations preserve the raw value's
key order, escapes, unknown fields and numeric spelling through unrelated
settings writes and bulk `arizuko apply`. JSON encoding can compact whitespace.
Decoding the value through `map[string]any` would lose large-number precision.

Settings writes check that a supplied harness is an object; ant owns backend,
model and effort semantics. Malformed stored settings return a read error,
never empty defaults. Observe-window updates return the error without writing;
prompt assembly logs the error and uses its instance window.
[Harness selection](../ant/README.md#the-harness) owns the document's meaning.

`routd/harness_carry_test.go` checks stored JSON through dispatch and the real
HTTP client/server into `Turn.Env`. `cmd/arizuko/apply_harness_test.go` checks
the same carry after import. `store/groups/groups_test.go` covers preservation and
audit atomicity; `routd/groups_detail_test.go` covers REST/MCP target denial.

## Multi-table writes are security invariants

A write that spans two entities carries a security property, not tidiness.
Each site below writes its parts in one guarded batch, or orders them so a
partial run is safe, because a partial write escalates.

| Site                                             | What a partial write would cost                                                                                                          |
| ------------------------------------------------ | ---------------------------------------------------------------------------------------------------------------------------------------- |
| group delete, `folders.DeleteGroup`              | a re-created folder inherits the last tenant's admin row                                                                                 |
| invite redeem, `invites` `consumeInvite`         | without the conditional increment on `used_count`, redemption past `max_uses`                                                            |
| world creation, onbod `writeWorld`               | admin on someone else's world; the group, edge and grant go in one batch whose create-if-absent on `groups` refuses a concurrent creator |
| pairing, `onboarding.RedeemPairing`              | two parents for one JID; the edge and the token delete go in one batch                                                                   |
| `/always`, `routd/pending_actions.go`            | an approved call with no rule, or a standing skip-approval rule with no approved call                                                    |
| engagement, `routd/db.go` `SetEngagementAudited` | a window with no audit row                                                                                                               |

**A batch stays inside one owner.** The driver names tables by owner, and one
`TransactWriteItems` reaches one owner's tables. So invite redemption cannot
put onbod's counter and routd's grant in one batch: `RestoreInvite` releases
the use when the grant write fails, through the counter protocol so a lost
race cannot become a lost decrement.

**A group delete is a purge.** `groups` goes first, which makes the folder
unreachable. A failure part-way leaves rows nothing can find, and the next run
collects them. `schema/folder_scope.go` lists every scope that confers on a folder or
routes into it once, a completeness test walks the schema, and nothing relies
on a cascade. A purge keeps history: `messages`, `audit_log`, `secret_use_log`,
`session_log`, `task_run_logs` and `turn_archive` keep the old folder name for
forensics, and `FolderScopeKeep` names the reason for each.

**Membership is a graph, not a tree.** `acl_membership` edges form a DAG; a
parent need not be a path prefix of its child.
`objstore.AddEdge` guards every write against a cycle, and the read path walks
the same graph (`Ancestors`). A visited set stops a cyclic walk, and
`objstore.Reachable` refuses a walk past 10,000 principals, because the same
walk runs on the authorization path. A JID-to-sub alias and a role assignment share
the table.

## How the storage layer is organised

- One file per entity. An operation that carries an invariant stays whole in
  the file of the entity it guards, even when it writes a second one.
- A method is named for the question it answers, never for the verb it runs.
- A daemon with handler code of its own gets its own storage package:
  `authd/authstore`, `runed/runstore`, `emaid/emaistore`,
  `chanlib/chanstore`, `dashd/dashstore`. `audit` and `store` get none.

`Store.Obj` returns the object-store handle. Production uses dynstore without a local pool; `Close` performs the opener's cleanup when supplied.

State-changing writes maintain `state_index` pointers in the same guarded batch.
The `tasks/due` partition orders work by UTC due time; `tasks/firing` contains
claimed work for startup recovery. `outbound/due` selects persisted delivery
deadlines; a failed attempt writes its next deadline in the same batch as its
attempt count or dead-letter transition. Turns have separate live, returned-run,
retry-time, status-intent, expiry and history keys. The source row retains its identity and
wire fields. `_index_revision` guards pointer changes against concurrent writes.
`objstore.Indexed` implements this protocol over the two storage methods.
Approval and breaker transitions also write generation-guarded `routd_work`
obligations. Their consumers acknowledge or postpone only the observed generation.
Manifest replacement uses the same writer. Migrations commit a completion
marker only after all existing rows have their pointers.

Wildcard-principal grants have an `acl/wildcard` access path. Authorization
checks its completion marker and current pointers on every policy read.
An incomplete backfill fails closed; only routd migrates the existing rows.

Message identity, status and reply lookups use chat-scoped pointers. Delivery
transitions resolve the stored coordinate, including append-order adjustments.
`messages-v1` backfills pointers once; group rename updates them atomically. Attachment deadlines and failure counts stay on their message; the due key indexes pending work.
Onboarding writes schedule greeting and notice generations, pairing
acknowledgments, and due `onboarding_work` gate records. Admission uses keyed
queues and today's quota, fenced by the owner version. Gate and admission
changes wake affected work in the same batch. `onboarding-v1` and `pairings-v1`
backfill existing rows. Archives preserve generation and delivery metadata.

Two cursors, `chats.agent_cursor` and `sessions.observed_cursor`, are copies of a
`messages.timestamp` compared back against that column, so both are declared
ordered at `core.TS`'s width and `cursor.go` moves each one forward and only
forward, a guarded transition rather than an update. A cursor that moves
ahead of the rows it is compared against re-feeds consumed messages (BUGS
`L97`).

## Hot paths

A hot operation is an accept, an append, an admission, a run return, a reply and
a finish. Four rules decide the layout of the entities they touch.

1. **One write for one transition.** Every attribute that a transition sets
   goes in one guarded batch. A second write to the same item in one operation
   is a defect.
2. **One read of a fact for one operation.** The caller reads an item once and
   passes the value down. A function that needs the chat takes the chat.
3. **The partition is the index for small state.** `chats`, `turn_context`,
   `turn_control`, `routes` and `groups` are small, so a reader reads the
   partition and filters. A pointer in `state_index` is for a partition that
   grows with traffic: `messages`, `message_delivery`, `scheduled_tasks`,
   `turn_archive` and the onboarding entities.
4. **No shared item on a per-message path.** An item that every chat of a
   folder writes makes those chats race.

`routd/turn_profile_test.go` reports the store calls of one turn for each
phase, and `routd/ingest_cost_test.go` reports the calls of an accept.

## Public API

The doors are in `served.go`, and they are the only place the endpoint-opening
policy is written:

- `Handle(owner) (*dynstore.Store, error)` — dials one owner's tables; makes
  nothing
- `OpenOwner(owner) (*Store, error)` — the store one owner's tables live in, for
  a daemon that only READS them; probes for that owner's own entity so an owner
  that has never booted is loud instead of empty
- `OwnerDriver(owner) (Driver, func() error, error)` — the driver plus the close
- `PrepareOwner(ctx, d, owner, extra…)` — makes what one owner serves; the
  OWNER daemon calls it at boot, a reader never does
- `EnsureEntitySet(ctx, d, owner, entities…)` — exactly the entities named, plus the owner's counters and version marker
- `TestNamespace()`, `TestOwner(owner, extra...)` — one test's own private table
  namespace, and the release that drops it
- `NewOver(obj objstore.Store) *Store` — wrap a handle

Entity functions, by package (each takes the `*Store`):

- Messages (`messages`): `PutMessage`, `NewMessagesForChat`, `MessagesSince`, `MarkMessagesErrored`, `LatestSource`; attachment retry is `feeds.CompleteAttachments`
- Groups (`groups`): `PutGroupRow`, `AllGroups`, `GroupByFolder`, `SetGroupSettings`; the delete is `folders.DeleteGroup`
- Sessions (`chats`): `GetSession`, `SetSession`, `EnsureTopicLineage`, `ForkTopic`, `TopicLineage` — the run history is runed's, over its own `/v1`
- Sticky (`chats`): `StickyPins` (both at once), `SetStickyGroup`, `SetStickyTopic`
- People (`acl`): `CreateUserProfile`, `Username`, `SetUsername`, `ProfileNames`, `UserCap`, `SetUserCap` — one item per sub in `user_profiles`. Account linking lives in authd (`auth_users` + `oauth_identities`), not here.
- ACL (`acl`): `AddACLRow`, `RemoveACLRow`, `ListACL`, `ACLRowsFor`, `ACLWildcardRows` (scope listing is `auth.UserScopes` — a projection of these, not a second query)
- Membership (`acl`): `AddMembership`, `RemoveMembership`, `Members`, `Ancestors` — roles + JID→sub claims (`acl_membership` table)
- Tasks (`tasks`): `CreateTask`, `GetTask`, `ListTasks`
- Task runs (`tasks`): `RecordTaskRun`, `ReadTaskRunLogs`, `AllRunLogs`, `FailedRunsSince`
- Turn control (`turns`): `ReadTurnControl`, `RecordControlledProviderFailure`, `RetryNow` — guarded batches control turn admission and episode changes.
- Turns (`turns`): `OpenTurnContext`, `TurnContextOf`, `DeferTurn`, `ClaimControlledTurn`, `SweepExpiredRunning`, `RunningTurns`, `TurnGatewayKey`, `RecordTurnResult`, `GetTurnResult`
  — `pending_retry` is the sole deferred state. Busy shares the execution retry
  budget.
- Secrets (`secrets`): `SetSecret`, `GetSecret`, `ListSecrets`, `SecretKeysIn`,
  `DeleteSecret`, `FolderSecretsResolved` (walk parents → root),
  `CountPlaintextSecrets` + `EncryptPlaintextSecrets`
  (seal unprefixed rows in place through the explicit CLI command).
  AES-256-GCM encrypted at rest under the `v2:` prefix; key derived via SHA-256
  from the `SECRETS_KEY` env var, which is REQUIRED — every write path refuses
  without it rather than storing plaintext (BUGS S2). A legacy un-prefixed row
  still reads correctly until it is sealed.
- Routes (`routes`), onboarding (`onboarding`), ingress tables (`ingress`) — see source

`messages.is_observed` marks rows stored under a
folder via a `?observe` route target — they do not fire a turn but are
surfaced to the next trigger turn's `<observed>` block. `routes.target`
is `<folder>[?<mode>][#<topic-template>]`; per-route caps `observe_window_messages` and
`observe_window_chars` override the env defaults.

`sessions` carries topic lineage as attributes: `parent_topic`,
`forked_at`, `observed_cursor`. `EnsureTopicLineage` seeds an item
idempotently on first turn, inheriting the parent's cursor rather than
stamping now; `ForkTopic` branches explicitly. Parent context arrives via a
`cp` of the parent's Claude Code session jsonl (`container.CopySession`) — no
inline injection. `ObservedSince` feeds the `<observed>` block, and
`AdvanceObservedCursor` moves each topic's cursor independently and forward
only (`ROUTING.md` § Topic Routing).

## Coverage

Statement coverage of the packages under 70%, measured 2026-12-06 with
`go test -short -cover ./store/...` (own tests) and with
`-coverpkg=./store/...` over the same run (whole store suite). A package's
own number is low where its rows are written by a sibling package's tests.

| Package           | Own tests | Store suite | Where the rest is                                                                                                                     |
| ----------------- | --------: | ----------: | ------------------------------------------------------------------------------------------------------------------------------------- |
| `store`           |     30.8% |       72.5% | the entity packages' tests drive the handle, the funnel and the cursor                                                                |
| `store/schema`    |      9.3% |       89.1% | every write through `Obj` runs the state indexes and companions                                                                       |
| `store/chats`     |     45.9% |       74.0% | the messages, turns and feeds tests write chats                                                                                       |
| `store/messages`  |     46.9% |       77.7% | the feeds and turns tests append messages                                                                                             |
| `store/invites`   |     58.4% |       76.1% | the onboarding archive and import tests                                                                                               |
| `store/routes`    |     62.0% |       75.5% | the ingress and onboarding tests mint route rows                                                                                      |
| `store/folders`   |     66.9% |       66.9% | `PurgeFolderInvites` and `SeedDefaultGroup` have no store test; cmd/arizuko and routd call them                                       |
| `store/groups`    |     68.1% |       69.8% | `GroupConfig`, `FolderCap`, `SetFolderCap` and the network-rule `...Into` writers have no store test; routd and cmd/arizuko call them |
| `store/storetest` |      0.0% |       80.0% | test support; every entity package's tests run it                                                                                     |

## Verification limits

Store tests exercise schema, guarded transitions, indexes, containment, and fault paths against a DynamoDB endpoint.
`OpenMem` uses a private remote test namespace; it is not an in-process production fallback.
[BUGS L650](../BUGS.md) records shared store-server memory pressure; the library does not restart or resize that server.
Local documentation checks do not exercise the store suite or prove live server capacity.

## Dependencies

- `core`, `objstore` (+ `dynstore`), `audit`, `groupfolder`

## Files

- `served.go` — the doors onto an owner: `Handle`, `OpenOwner`, `OwnerDriver`, `PrepareOwner`, `TestNamespace`
- `store.go` — the `*Store` itself, the secret keyring, `OpenMem`
- `entities.go` — `EnsureEntitySet`, the counters, `ApplyInChunks`
- `scopes.go`, `writeset.go`, `audit_helpers.go` — the write funnel that moves the version marker, `WriteSet`, the audited writes
- `cursor.go` — the forward-only guarded transition the two cursors share
- `state_index.go`, `routd_work.go` — the index migrations and the routd work queue
- one file per entity in each package of § Layout; `schema/<package>.go` holds that package's shared attributes

## Related docs

- `ARCHITECTURE.md` § Data ownership

## Ownership and connection configuration

| Owner or reader     | Reach and responsibility                                                                                              |
| ------------------- | --------------------------------------------------------------------------------------------------------------------- |
| routd               | Prepares its entities in EntitiesByOwner plus audit_log and resreg_scopes.                                            |
| onbod               | Prepares onboarding, onboarding_gates, invites, invite_redemptions, audit_log, and resreg_scopes; also reaches routd. |
| authd, runed        | Prepare entities declared in their own storage packages, under their own prefix.                                      |
| dashd               | Reaches routd and onbod; owns no entities.                                                                            |
| webd, proxyd        | Reach routd; own no schema.                                                                                           |
| gitd, googd, slakd  | Reach routd plus their own adapter prefix.                                                                            |
| teled, discd, emaid | Reach only their adapter prefix.                                                                                      |
| ttsd                | Opens no store.                                                                                                       |
| cmd/arizuko         | Ordinary reach is authd, onbod, routd; offline operations can use explicit owner credentials.                         |

[StoreReach](schema/owner_reach.go) declares daemon access, not table ownership. [EntitiesByOwner](schema/entities.go) declares the store package's owned entities.
The driver renders tables as `<owner>.<entity>`. Libraries carry no runtime identity or path-derived owner selection.

| Variable                                     | Default   | Meaning                                                                  |
| -------------------------------------------- | --------- | ------------------------------------------------------------------------ |
| `DYNAMODB_URL`                               | required  | Endpoint selected by FromEnv.                                            |
| `AWS_REGION`                                 | us-east-1 | Signing region.                                                          |
| `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` | required  | Caller identity; FromEnv does not use an SDK credential-discovery chain. |
| `STORE_CA`                                   | unset     | Base64 PEM certificate added to system trust.                            |
| `ARIZUKO_DEFAULT_PRODUCT`                    | unset     | Default product for SeedDefaultGroup; the caller supplies it.            |

`store` itself hosts no HTTP routes, MCP socket, resreg resource, metrics endpoint, or background loop.
The daemon decides retry, retention, health, and audit policy. All production row state lives at the configured endpoint.
`OpenOwner` probes the owner's required entity and refuses an unprepared owner. A reader never creates the schema.
Driver attempts time out after 30 s and can retry through the AWS SDK; a complete operation can take more than 30 s.
A guarded refusal returns false/nil at objstore; WriteEntities converts an unexpected refusal to ErrRefused.
TryWriteEntities preserves a normal conditional refusal. Always distinguish refusal from transport failure.
No local database takes over after a server fault. Caller logs identify the failed entity or operation.

Sources: [opening and preparation](served.go), [entity sets](schema/entities.go), [version markers](schema/scopes.go),
[driver environment](../objstore/dynstore/env.go), [driver timeouts](../objstore/dynstore/dynstore.go).
