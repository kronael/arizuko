# onbod

onbod turns a stranger's chat into a routed chat with the person's consent.
It greets an unrouted chat with a pairing link, admits the paired person
through the gates, and writes the route the person chooses. The pairing
threat model is in [SECURITY.md § Pairing](../SECURITY.md#pairing-consent-is-the-boundary);
the held-chat rules are in [ROUTING.md § Unrouted chats](../ROUTING.md#unrouted-chats-held).

## From an unrouted chat to a routed one

<!-- twin:pairing -->

```
inbound message, no route claims the chat
  │
  ▼
┌──────────────────┐   observe rule matched ──► stored as observed,
│ routd routeMiss  ├──►                         no turn, no greeting
│                  │   else: held under no folder, cursor advances;
│                  │   the operator sees it in /v1/routing/unrouted
│                  │   and may claim it with a chat_jid= rule
└────────┬─────────┘
         │ ONBOARDING_ENABLED, platform allowed,
         │ a Discord guild only on @mention
         ▼ POST onbod /v1/onboarding
┌──────────────────┐
│ onboarding row   │   one per chat JID, carries inbound sender
│ awaiting_message │
└────────┬─────────┘
         │ claim greeting generation; commit pair token
         │ and outbound message together in routd's store
         ▼
chat: greeting + https://<host>/pair/<token>
         │ the person opens it in a browser
         ▼
┌──────────────────┐   proxyd auth=user: no session ──► OAuth,
│ webd /pair/<t>   ├──► back to the same URL
│                  │   GET   confirm page, writes nothing
│                  │   POST  CSRF, RedeemPairing, one batch:
│                  │         acl_membership(child=sender, parent=sub,
│                  │         added_by=pairing) + token delete
└────────┬─────────┘
         │ success page links /onboard
         ▼
┌──────────────────┐   no gate          approved
│ onbod admitJID   ├──►gate matches     queued, chat told
│ observePairings  │   gates, no match  refused, chat told
└────────┬─────────┘
         ▼ browser /onboard
┌──────────────────┐   queued           queue position
│ world choice     ├──►holds no folder  create a world, if invited
│                  │                    or gate-approved
│                  │   1 admin world    route it, via sole_world
│                  │   N admin worlds   picker, via picker
│                  │   0 admin worlds   "no world" page
└────────┬─────────┘
         ▼
routes row: platform=<p> room=<id> → world, added_by=<sub>, added_via
the next message reaches the world; history does not move
```

<!-- /twin -->

A chat needs two things before an agent answers it, and each fails closed on
its own. The **identity axis** is the `acl_membership` edge that pairing
writes: it says who the channel identity is. The **location axis** is a
`routes` row: it says which folder the chat feeds. Routing never reads the
ACL and the ACL never creates a route, so an anonymous sender in an unrouted
chat gets nothing from either.

Two paths write the location, and neither reads the other. Onboarding is the
self-serve path on the identity axis. The operator's claim on the held-chat
view is the location-axis path. A greeted chat that never pairs stays in the
held view until someone claims it.

- **First contact is canned text, never an agent turn.** The greeting is
  `ONBOARDING_GREETING` plus the link. An unknown chat has no folder, so no
  spend cap could bound a turn for it.
- **The link proves the person reads the chat and names no folder.** The
  folder comes later, from the person's own choice on `/onboard`.
- **A chat the operator approved before its person paired is still observed.**
  `observePairings` reads approved rows with no `user_sub` too and stamps the
  pairing's `user_sub` on them; the row stays `approved` and no gate runs.
- **The observer never writes a route.** `observePairings` advances the
  onboarding row only. The success page at `/pair/<token>` sends the person
  on with a static link to `/onboard` (`pairContinueURL`), because the world
  choice is a browser form. A route appears only when the person loads
  `/onboard`.
- **The onboarding row is one admission queue for the whole instance**,
  keyed on the JID. It names no target and no approver. `approved` is
  instance-wide, and a gate throttles by identity provider; a gate is not a
  world's policy. Any approval that names a location is the route write's
  own authority check below.
- **Admission never refuses a pairing.** `RedeemPairing` writes the edge and
  knows nothing about gates; `admitJID` runs later, on a tick. A refusal
  reaches the chat as a message and the row's status `refused`.

### Who may write which route

`POST /onboard` with `action=add_route` writes a route only when both checks
pass (`handleAddRoute`, `onbod/main.go`):

- `auth.Authorize` allows `admin` for the caller on the target folder, deny
  rows included (`mayAdminRoute`).
- The match is `platform=<p> room=<id>`, and `<id>` is the room of a JID paired to the
  caller (`userOwnsMatch`). An instance operator (`auth.IsOperatorSub`) skips this
  check. Every match still passes `matchRe`: an optional platform, one more
  predicate, no wildcard.

The picker offers only folders where the caller holds `admin` (`adminFolders`), the same verdict the write applies.

`insertRoute` is onbod's only `routes` writer. It stamps `added_by` with the
caller's sub and `added_via` with the act: `picker` when the person chose,
`sole_world` when onbod routed to the only world the person administers,
`invite` when the person accepted an invite sent to that chat. The
provenance is a column on the row and not an audit row, because onbod's
audit log and routd's are different tables.

### A world is a top-level folder

World, agent and session are words for folder shapes, and none is a table. A
world owns nothing of its own: its roster is the `acl` rows on `<world>/**`
and their members, its vhost derives from the name, and its secrets resolve by
folder ancestry. A `worlds` table would be a second path beside each of those.
An agent creates a world only in a `/root` turn: `register_group` refuses a
top-level folder to every other one (`routd/groups_resource.go`). The CLI and
the dashboard create one, and onbod creates one for a person admitted through an enabled
gate or holding an invite to `/`. A world has no grant root of its own:
`role:operator` holds every action on `**`, and a per-world root is a scoped
`acl` row.

### Invites

An invite is a bearer link to `/invite/<token>` that grants a place in the
tree. onbod stores `hex(sha256(token))` as the invite's key, never the raw
token. `target_glob` decides the mode (`invites.MintInvite`,
`store/invites/invites.go`):

- **No trailing slash is a join.** Redemption writes an `admin` row on that
  folder for the caller. A caller who already holds `admin` there is sent to
  `/onboard` and no use is spent.
- **A trailing slash is a subgroup create.** Redemption grants nothing yet.
  It records an `invite_redemptions` row, and the person names the new
  folder under that parent on the username picker. `/` alone makes a
  top-level world.
- **`**` is refused\*\*, because it is not a valid folder.

Each use adds the caller to the invite's `redeemers` list, which
`GET /v1/invites` and `/dash/invites/` show. A restored use keeps the name.

onbod checks the issuer's current authority before consuming an invite.
It checks again before an invited folder writes its grants. These checks use
`CheckGrant`; the rule write proves the returned policy version.
The issuers `cli`, `onbod` and `routd` use trusted authority without that check.

When the `admin` row write fails, onbod calls `RestoreInvite` to return the use.
If restoration fails, the invite stays spent and onbod logs the error.
`handleCreateWorld` creates the folder with `container.CreateGroup`: the rows,
the default tasks and the admin grants commit in one batch, then the directory and
its git repository follow. It spends the subgroup redemption before that write,
which is what stops two worlds from one invite. When the folder's `groups` row
was not created, onbod puts the redemption back. When the row exists and the
directory setup failed, the redemption stays spent: the person resubmits the
form and onbod finishes that world.

### An invite to a waiting chat

A chat with an `onboarding` row and no route takes one operator action:
`POST /v1/onboarding/{jid}/invite`, the **send invite** form on its
`/dash/onbod/` row, or `invite_create` with `chat_jid` in a `/root` turn. All three need the
issuer to hold the grant the invite gives. onbod mints a single-use invite that
records the chat and its sender, and queues the link into that chat as a
platform message, which opens no engagement window. When the message cannot be
queued, onbod revokes the invite and answers 502. An unknown chat answers 404
and a routed one 409.

```
operator: send invite ──► chat: https://<host>/invite/<token>
  │ the person opens it, signs in
  ▼
GET   confirm page naming the chat identity, writes nothing
POST  sender already linked to another account ──► 409, invite unspent
      else: spend a use, approve the admission row, write the pairing edge
  │
  ├─ join: grant admin, route the chat
  └─ create: the person names the world on /onboard, onbod routes the chat
  ▼
chat: "Workspace <folder> is ready — reply here to start."
```

The chat gets the default route `platform=<p> room=<id>` even when the person already
administers another world. A use and its redemption are put back when the
pairing write fails.

## Responsibilities

- Read due greeting generations; commit the pairing credential and outbound
  message together (`promptUnprompted`).
- Consume unacknowledged pairing edges and admit only their sender's waiting
  rows (`consumePairings` → `admitJID`).
- Serve `/onboard` landing, world picker, username picker, world-creation page;
  redirect to `/auth/login` for OAuth.
- Match users to gates (github, google, catch-all); enforce per-gate
  daily limits.
- Consume due gate work to promote queued users within the gate's daily limit.
- Let an `approved` caller who administers no world create a top-level one
  (`mayCreateFirstWorld`) — **only while at least one
  enabled gate exists.** With no gate, `admitJID` approves every paired
  identity, so the gate is what keeps world creation invite-only by default;
  configuring one is the operator's opt-in to self-serve signup.
  `handleCreateWorld` checks `mayCreateFirstWorld` before it writes, so the
  dashboard form is a convenience and never the authorization.

**onbod writes role edges for each world.** Browser pairing writes identity
edges with `added_by='pairing'` in routd's transaction. `unpair` can remove
those identity edges after its authority check. onbod mints the pairing link
and observes the result; it is
not in that link's redemption path. Accepting an invite sent to a chat writes
the same edge from onbod (`onboarding.Pair`).

**Greeting cadence.** A due prompt starts one delivery generation. `prompted_at`
records that start; pending delivery remains durable until acknowledged or expired. The re-arm
lives in `onboarding.InsertOnboarding`, which routd calls once per route MISS: a
chat that messages again after `onboarding.PairingTTL` gets a fresh link, while a
since-routed or silent chat is never greeted again. The dashboard reprompt
button is the operator's bypass for a chat that has gone quiet, and it fully
resets the row (verdict included) so the observer can advance it.

## Tables owned

`onboarding`, `invites`, `invite_redemptions`, `onboarding_gates`, hot
`onboarding_work`, derived `state_index`, and its own `audit_log`.
onbod owns these entities. The driver prepares their declarations in
`store/schema/entities.go`; marked startup migrations backfill existing work keys once.
`store.OwnerDriver` is the door (`onbod/db.go` `openOwned`): it dials onbod's
own table prefix on the instance's store server, and onbod is the only daemon
that makes those tables.

Writers reach the owned tables through onbod's `/v1/*` admin surface, or write
them directly with the same discipline (host CLI `arizuko invite`/`gate`,
dashd through its own handle).

`invite_redemptions` is the one owned entity with no resreg resource and no
`/v1` path, deliberately. It is not a management entity: it holds one
in-flight authority between redeeming a subgroup invite and naming the
workspace, written by `store.consumeInvite` and deleted by
`handleCreateWorld`. A REST/MCP face would publish a create verb for the
authority that decides which tenant a new folder lands in — the same
authority described by BUGS `F50`.

`auth_users` belongs to authd. `acl`, `groups`, and `routes` belong to routd. onbod
holds a second reader on routd's owner (`store.OpenOwner`) for
dashboard rendering, and cross-writes `acl`/`groups`/`routes` during world
creation and invite redemption.

onbod also writes FILES: `container.CreateGroup` creates `groups/<folder>/` and
the per-group `web/pub` and `web/priv` slots, so onbod needs the same tree
routd reads.

## Browser and admin entry points

The binary is [main.go](main.go). proxyd supplies user identity to `/onboard` and `/invite/{token}`.
`GET /onboard` renders world selection, username selection, or queue position. A signed-in person with no grant and no invite sees "Invite Required".
`POST /onboard` accepts CSRF-protected form actions. A caller without a transit-proven identity receives 401.
`GET /invite/{token}` shows the signed-in caller a confirm page and writes nothing, because chat clients fetch links for previews. `POST /invite/{token}`, with the page's CSRF token, accepts the invite.
The complete resource and operator-action paths appear below under Resource map and recovery.

## Dependencies

- `auth` (JWT, identity), `chanlib` (env helpers, router client), `container` (CreateGroup), `core`, `store`, `theme`

## Configuration

| Variable                                   | Default           | Meaning                                                                                                           |
| ------------------------------------------ | ----------------- | ----------------------------------------------------------------------------------------------------------------- |
| `ONBOARDING_ENABLED`                       | unset             | Literal `0` exits immediately; other values do not disable this binary.                                           |
| `ONBOARDING_GREETING`                      | empty             | Text prepended to the setup link.                                                                                 |
| `ONBOD_LISTEN_ADDR`                        | `:8080`           | HTTP listener; LISTEN_ADDR is not read.                                                                           |
| `ONBOARD_POLL_INTERVAL`                    | `10s`             | Go duration for due greeting, pairing, gate and notice checks. Use a positive duration.                           |
| `AUTHD_URL`                                | required          | JWKS endpoint for inbound token verification.                                                                     |
| `AUTH_BASE_URL`                            | unset             | Public auth origin used to build links.                                                                           |
| `AUTH_SECRET`                              | unset             | Shared state configuration loaded with the instance.                                                              |
| `WEB_HOST`                                 | unset             | Shared public web origin.                                                                                         |
| `DATA_DIR`                                 | working directory | Root for group and web-slot creation.                                                                             |
| `ASSISTANT_NAME`                           | `arizuko`         | Instance display name from core config.                                                                           |
| `SECRETS_KEY`                              | unset             | Keyring loaded by core config for group setup context.                                                            |
| `DYNAMODB_URL`                             | required          | Store endpoint.                                                                                                   |
| `AWS_REGION`                               | `us-east-1`       | Store signing region.                                                                                             |
| `AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY` | required          | Daemon store identity.                                                                                            |
| `STORE_CA`                                 | unset             | Base64 PEM endpoint certificate; unset uses system trust.                                                         |
| `ARIZUKO_INSTANCE`                         | unset             | Audit and observability instance label.                                                                           |
| `LOG_LEVEL`                                | `info`            | JSON stderr verbosity.                                                                                            |
| `OTEL_EXPORTER_OTLP_ENDPOINT`              | unset             | Optional OTLP logs through obs.                                                                                   |
| `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`       | unset             | Optional OTLP trace export; independent of the log endpoint.                                                      |
| `MAX_CONCURRENT_CONTAINERS`                | absent            | Shared config rejects this variable whenever it is present; configure MAX_CONCURRENT_AGENTS for execution limits. |
| `METRICS_ENABLED`                          | `false`           | Literal true mounts public GET /metrics.                                                                          |

[core/config.go](../core/config.go) also parses the shared instance fields; OAuth login itself belongs to authd.

## Health signal

`GET /health` returns 200. Queued users see their position on `/onboard`
(auto-refreshes every 30s).

## Token role

onbod uses the same `auth/` library every other daemon does — it is
**not** a special-case auth path. authd is the sole platform-token
signer; onbod never holds a signing key.

- **Transit verifier.** onbod constructs authd's lazy JWKS verifier at boot
  (`auth.FetchKeys` → `KeySet`) and gates its public routes with
  `stripUnsignedGuard(ks)` — keeps the proxyd-stamped `X-User-Sub` (the
  OAuth'd end-user) only when the request proves it transited proxyd via
  a valid ES256 bearer (`auth.ProxydTransit`). The bearer is a transit
  proof ONLY; its `service:proxyd` subject never overwrites the end-user
  `X-User-Sub`. Unproven identity headers are stripped.
- **Admin verifier.** `/v1/*` endpoints check bearer scope
  (`invites:read`, `invites:write`, `gates:read`, `gates:write`) via
  `auth.HasScope` — identical pattern to routd.
- **CSRF protection.** POST /onboard actions and POST /invite/{token} require double-submit token
  (cookie `onbod_csrf` + form field `csrf`) to prevent cross-site
  exploitation of the auth proxy cookie.

## Testing

Integration tests set `DATA_DIR` to a temp dir and start two stores — onbod's
own and routd's — to match the split topology. `handleCreateWorld`
handles both test and production: when `cfg.core` is nil (test env
without a full config), it calls `core.LoadConfig()` from env vars
rather than panicking. Do not remove this nil-check.

## Files

- `main.go` — config, poll loops (`promptUnprompted`, `admitFromQueue`), public HTTP handlers, CSRF
- `admin.go` — bearer-gated `/v1/*` admin surface
- `db.go` — `openOwned`: the owned-store door and its entity set
- `dash.go` — `/dash/onbod/`, onbod's own operator page
- `invites_resource.go`, `gates_resource.go`, `onboarding_resource.go`,
  `audit_resource.go` — the four resreg resources, REST + MCP from one handler

## Related docs

- [`auth/README.md`](../auth/README.md) — the `acl` row and `acl_membership`
- [`resreg/README.md`](../resreg/README.md) — the `/v1/*` contract
- [`ARCHITECTURE.md` § Data ownership](../ARCHITECTURE.md#data-ownership) — the routd tables onbod opens

## Resource map and recovery

| Resource           | REST endpoints                                                                                                                         | MCP surface                                                                                                                                       |
| ------------------ | -------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------- |
| `onboarding`       | `POST`, `GET /v1/onboarding`; `POST /v1/onboarding/{jid}/approve`, `.../reprompt`, `.../invite`, `DELETE /v1/onboarding/{jid}` | Catalog names `onboarding.create`, `onboarding.list`, `onboarding.approve`, `onboarding.reprompt`, `onboarding.delete`, `onboarding.invite`; no agent socket in onbod. |
| `onboarding_gates` | `GET /v1/gates`; `PUT`, `DELETE /v1/gates/{gate}`                                                                                      | No derived tools; routd's hand-authored gate tools federate here.                                                                                 |
| `invites`          | `POST`, `GET /v1/invites`; `DELETE /v1/invites/{ref}`                                                                                  | No derived tools; routd's hand-authored invite tools federate here.                                                                               |
| `audit`            | `GET /v1/audit`                                                                                                                        | No onbod agent socket.                                                                                                                            |

The public browser routes are `GET`, `POST /onboard` and `GET`, `POST /invite/{token}`.
The operator page uses `GET /dash/onbod/` and `POST /dash/onbod/approve/{jid}`, `/dash/onbod/deny/{jid}`, `/dash/onbod/reprompt/{jid}`, `/dash/onbod/invite/{jid}`.
`GET /health`, `GET /openapi.json`, and optional `GET /metrics` are public.
No MCP or IPC listener runs here; routd owns the agent tool socket.

`StoreReach["onbod"]` reaches `onbod` and `routd`.
Owned entities hold admissions (`onboarding`), limits (`onboarding_gates`), invite hashes and use counts (`invites`),
unspent subgroup authority (`invite_redemptions`), version markers (`resreg_scopes`), and audit events (`audit_log`).
The cross-owner handle reads or writes routd's groups, routes, grants, membership, profiles, and pairing tokens.
Disk writes create `DATA_DIR/groups/<folder>`, `DATA_DIR/web/pub/<folder>`, and `DATA_DIR/web/priv/<folder>`.
No local onboarding database or delivery spool exists.

Startup runs greeting, pairing observation, and queue admission once.
The configured poll consumes due greetings, pairings, gate work and notices
every 10 s by default. State changes wake gates atomically. Exhausted gates
wait until UTC midnight; quota or configuration changes wake them sooner.
Deliveries enter the durable routd queue directly. SIGTERM closes HTTP immediately.
A failed enqueue reschedules its generation after 30 s. Routd retries queued
delivery and rejects pairing greetings after credential expiry. Store errors
leave work pending. Startup migrations backfill work once, with durable markers.
Store opening or required auth configuration failure exits. `/health` still returns 200 during runtime dependency faults.
Grep `open onbod's store`, `open routd's store`, `onbod: unproven identity stripped`, and `http server error`.

A re-greet cooldown limits rate, not total lifetime greetings ([BUGS F41](../BUGS.md)).
Cross-owner writes cannot share one store transaction; invite-use restoration compensates a failed routd write.
Tests cover invite limits, queue admission, pairing, and handler gates; live OAuth and outbound platform delivery need integration checks.

Sources: [boot, config, loops](main.go), [owned store](db.go), [resource contracts](../resreg/resources/onboarding.go),
[entity ownership](../store/schema/entities.go), [owner reach](../store/schema/owner_reach.go).

JWKS keys load lazily during verification through auth.FetchKeys; there is no fixed background JWKS ticker.
