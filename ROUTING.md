# Routing

This file explains how a message goes from a chat to the right agent group,
and how the reply goes back. A web request routes by path and not by chat.
[`proxyd/README.md`](proxyd/README.md#a-request-through-proxyd) describes it.

## Each adapter owns the JID prefixes it registers

Each adapter declares the `platform:` prefixes that it owns when it registers
with `routd`. The part of a JID after the first `:` belongs to the platform.
Routing predicates treat it as an opaque string and match it with `path.Match`
globs over `/`.

| Adapter | Prefixes                                | Chat JID                                                             |
| ------- | --------------------------------------- | -------------------------------------------------------------------- |
| discd   | `discord:`                              | `discord:<guild_id>/<channel_id>`, `discord:dm/<channel_id>`         |
| slakd   | `slack:`                                | `slack:<workspace>/<kind>/<id>` with kind `channel`, `dm` or `group` |
| teled   | `telegram:<bot_id>/`, `telegram:group/` | `telegram:<bot_id>/user/<user_id>`, `telegram:group/<id>`            |
| whapd   | `whatsapp:`                             | `whatsapp:1234567@s.whatsapp.net`                                    |
| emaid   | `email:`                                | `email:thread/<id>`                                                  |
| webd    | `web:`                                  | `web:<folder>`, for example `web:atlas`; see the next section        |

A Telegram DM JID includes the numeric bot id from `getMe`, because a private
chat id is the user id for every bot, and the bot id keeps the chats of two
accounts with one user apart. A group is one room whichever bot reads it, so
its JID has no bot id, and `messages.source` selects the account. The sender stays
`telegram:user/<user_id>` across bot accounts.
A Telegram group has a negative chat id. The JID drops the minus sign, so group
`-100123` becomes `telegram:group/100123`. A Discord guild channel always has
both parts, `<guild_id>/<channel_id>`. The sender of an email is
`email:address/<address>`, and the sender of a Slack message is
`slack:user/<id>`.

`core.JidPlatform("discord:dm/abc")` returns `discord`, and `core.JidRoom`
returns `dm/abc`. Use `platform=` predicates to match a whole platform. Use
`room=` globs to match the kind or a segment.

### A web JID names a folder and skips the route table

`web:<folder>` addresses the group `<folder>` directly. The route table does
not apply to web JIDs. `routd` resolves them with `GroupByFolder` and does not
read `routes`. To split a chat surface into flows, such as intake threads or
separate report channels, create sub-groups named `<parent>/<sub>`. Each
sub-group gets its own JID `web:<parent>/<sub>`. `routes.AddRoute` rejects a
predicate that begins with `web:` when you insert the rule, so the mistake
fails at once. A web JID has no session segment: `groupfolder.JidFolder`
reads the whole text after `web:` as the folder, because a folder name can
contain `/`. The unit below a folder that a message can address is the topic.
Topics of one web folder run at once, one turn per topic, and `/stop` stops only
the topic it is sent in.

### A scheduled task runs in its owner folder

`routd` posts a task's prompt to the owner folder, not to the task's chat. The
row addresses the folder directly, so the route table does not apply, and its
`forwarded_from` is the task's `chat_jid`. The turn runs in the owner, and
`reply` and `send` deliver to that chat, the same return address a delegation
carries. A chat whose only rule is `?observe` therefore still runs its tasks.
A task cannot name another folder: the owner is the scheduled-task row's own
field, set when the task is created.

### A route token feeds a chat from a public URL

`/chat/<token>/` and `/hook/<token>` are public URLs that feed a chat.
`/chat/<token>/` serves the widget for people on GET and accepts messages on
POST. `/hook/<token>` accepts a POST from a machine and returns at once. Each
URL combines three independent parts:

1. **Routing, set by the token.** The token decides which JID and folder the
   URL feeds. It is a random secret that `webd` looks up in the database. The
   database stores only its sha256 hash in `route_tokens`. A revoke deletes
   the row.
2. **Identity, set by an optional JWT.** The identity says who posts. When the
   caller is logged in, the sender is the real `sub` and name from the headers
   that `proxyd` verified. An anonymous caller gets `anon:<ip-hash>` and the
   name "Anonymous". The link is the same in both cases
   , see `webd/route_token.go`.
3. **Context, set by optional instructions.** The context says how to process
   the messages that arrive through this link. The issuer sets it when it
   mints the token, with `issue_chat_link(context=…)`,
   `issue_webhook(context=…)`, REST, dashd or `arizuko token -i <instance> issue
… --context`. The ingest copies it to each message in
   `messages.link_context`, and the turn envelope shows it to the agent as
   `<link-context>`.

### A route token is either a delivery token or a pairing token

The column `route_tokens.kind` says what a row is. Kind `route` is a delivery
token, the two URLs above. Kind `pair` is an identity-pairing link that `webd`
serves at `/pair/<token>`. Redeeming it writes the `acl_membership` edge that
makes a channel identity, such as `telegram:user/123`, resolve to the account
of the person who confirms. This is the only way that an anonymous channel user
gets any authority.

`/link` in a direct message answers the sender with such a link for their own
identity. In a group it answers with no link, because another member could open
it first.

Each lookup checks the kind. Delivery accepts only `route`, and redemption
accepts only `pair`, so neither token works as the other. The agent mints a
pairing link in the chat with `issue_pairing_link`, which exists only as an MCP
tool. The JID must route to the folder of the agent. The tool also takes an
explicit `sender`, who must have an inbound message in that chat, and the
token binds only that sender. A missing sender, or one with no inbound message
in the chat, returns 400. `unpair` runs the same route and sender checks. The
link has no operator face, because an operator does not pair a chat the
operator is not in. The link lives ten
minutes, works once and grants nothing by itself. `GET /pair/<token>` has no
side effects, so an unfurl bot cannot spend the link. The `POST` is the consent
step. [SECURITY.md](SECURITY.md#pairing-consent-is-the-boundary) explains the
threat model behind it.

The inverse tool is `unpair`. It deletes one `acl_membership` edge with
`added_by='pairing'`, and either end of the edge can call it. Nobody can list
or revoke a pairing link that is not yet redeemed. `list_tokens` and
`revoke_token` read only rows with `kind='route'`, so the link lives until
someone redeems it or its ten minutes pass.

## The route table sends a message to the first matching rule

`routes` is a flat list of rules. `routd` checks every inbound message against
it. Each rule has the address `(seq, target, match)`. The store pads `seq`, so
a read returns the rules in order of precedence.

| Field                     | Type | Purpose                                                              |
| ------------------------- | ---- | -------------------------------------------------------------------- |
| `id`                      | int  | The handle that `route rm` takes; minted through the `counters` item |
| `seq`                     | int  | Evaluation order; a lower value goes first                           |
| `match`                   | text | Space-separated `key=glob` predicates, all of which must match       |
| `target`                  | text | `<folder>[?<mode>][#<topic-template>]`: folder, mode and topic       |
| `observe_window_messages` | int  | Optional. Overrides the message cap of the observed window           |
| `observe_window_chars`    | int  | Optional. Overrides the character cap of the observed window         |

A rule has no `jid` or `type` field. The `match` expression is the only
filter. `routd` evaluates the rules in `seq` order, and the first rule whose
predicates all match wins.

Registering a group writes exactly one rule. The rule has `seq` 0, `match`
`platform=<the JID before the colon> room=<the JID after the colon>` and the
new folder as `target`, see `registerGroup` in `routd/mcp.go`. The platform
keeps the rule off every other platform, so a folder that holds
`mcp:register_group` registers a chat whose room has a slash, such as the web
chat of its child. Only an operator registers a `github:` chat or a platform
glob that matches it. The route write of `onbod` has the same two predicates.

```bash
# All Telegram chats go to atlas/content by default
arizuko route -i demo add 'platform=telegram' atlas/content --seq 0

# One Telegram chat overrides the default
arizuko route -i demo add 'chat_jid=telegram:group/12345' atlas/legal --seq -10

# All Discord chats fall back to atlas/social
arizuko route -i demo add 'platform=discord' atlas/social --seq 9999
```

### A match expression is a list of key=glob predicates

`router.RouteMatches` reads `match` as a list of `key=glob` predicates
separated by white space. Every predicate must match. An empty `match` matches
every message.

| Key        | Source                                                    |
| ---------- | --------------------------------------------------------- |
| `platform` | `core.JidPlatform(msg.ChatJID)`                           |
| `room`     | `core.JidRoom(msg.ChatJID)`, the part after the first `:` |
| `chat_jid` | `msg.ChatJID`, the full JID                               |
| `sender`   | `msg.Sender`                                              |
| `verb`     | `msg.Verb`; see the verb table below                      |
| `at`       | the leading `@name` of the message text, without the `@`  |

A row with an `at` predicate is an ordinary row: it matches in `seq` order
like any other, and only a message that starts with that `@name` matches it. A
message with no leading `@name` never matches it. When the row matches, the
message starts a turn in the row's target (see the next section).

A glob uses `path.Match` over segments that `/` separates. `*` never matches
`/`.

| Pattern      | Meaning                                         |
| ------------ | ----------------------------------------------- |
| `key=exact`  | the value equals `exact`                        |
| `key=<glob>` | the value matches the glob (`*`, `?` and `[…]`) |
| `key=*`      | the value is not empty and contains no `/`      |
| `key=`       | the value is empty                              |
| no key       | no filter on this field                         |

The `verb` field has no closed list of values. Each adapter emits its own
verbs, and `routd` rewrites some of them at ingest:

| Source              | Verbs it emits                                                                     |
| ------------------- | ---------------------------------------------------------------------------------- |
| teled, discd, slakd | `mention` on an explicit `@bot` in a group chat, else no verb, stored as `message` |
| slakd               | also `join` and `pane_open`                                                        |
| a reaction          | `like` or `dislike`, from `chanlib.ClassifyEmoji`                                  |
| emaid               | `untrusted` on mail that fails DMARC and the allowlist                             |
| routd, at ingest    | `mention` (see the verb promotion below); an empty verb becomes `message`          |

```bash
# Slack mentions only, from any workspace
arizuko route -i demo add 'platform=slack verb=mention' atlas/mentions

# All Slack direct messages
arizuko route -i demo add 'platform=slack room=*/dm/*' atlas/dm
```

### A folder-bound caller writes only a rule for a chat of its own

The first matching rule decides where a chat goes: its inspect, its send and
its inbound all follow the target. A caller that is bound to a folder (a turn
without the `**` admin grant, or a REST token with a folder claim) therefore
writes a rule with `add_route`, `set_routes`, `POST /v1/routes` or `PUT
/v1/routes`, and registers a group with `register_group`, only when the match
passes two checks. `routd` refuses the write with 403 when either fails.

1. **The match names one chat.** Either `chat_jid=<jid>`, or `platform=<p>`
   with `room=<r>` together. No value holds `*`, `?`, `[` or `\`. A match with
   a glob, with `room=` alone, with only `sender=`, `verb=` or `at=`, or an
   empty match covers chats that `routd` cannot show the caller to own.
   `verb`, `sender` and `at` may narrow a match that already names the chat.
2. **The chat does not resolve outside the caller's subtree.** No rule that
   matches the chat (the verb, sender and `@name` predicates ignored) has a
   target folder outside the caller's folder and its descendants, and the
   route token of the chat does not bind it to a folder outside. A chat with
   no token is bound to the folder its `web:` or `hook:` name carries. A chat
   that no rule matches belongs to nobody, and the caller can claim it.

`register_group` writes the match `platform=<p> room=<r>`, so the same two
checks run on its `jid`. An operator (an empty folder claim, or the `**`
admin grant) is not bound. `set_routes` accepts a rule the table already
holds, because it grants nothing new. `list_routes` and `GET /v1/routes` show a
folder-bound caller only the rules whose target is in its subtree. The code is
`routd/routes_match.go`.

### A target can name the sender

A target can contain `{sender}`. The router replaces it with a short form of
the sender id, and each sender gets a child group:

```bash
# Each Discord user gets a group under atlas/
arizuko route -i demo add 'platform=discord' 'atlas/{sender}'
# discord:user/alice becomes atlas/dc-alice, discord:user/bob becomes atlas/dc-bob
```

### A target query sets the mode

The `target` column is a relative URI parsed with `net/url`:
`<folder>[?<mode>][#<topic-template>]`. The path names the folder, one bare query
flag selects the mode, and the fragment selects only the topic.
`sloth/morha?observe#{jid}` observes each chat under its full JID as the topic.

| Query       | Effect                                                                                                                          |
| ----------- | ------------------------------------------------------------------------------------------------------------------------------- |
| none        | trigger: store under the folder and fire a turn                                                                                 |
| `?observe`  | store under the folder and fire no turn; the agent sees it in the `<observed>` block and in the history                         |
| `?engaged`  | fire a turn while the chat and topic are engaged, else store under the folder as observed; never addressed                      |
| `?announce` | trigger, and mark this channel as a release-note destination                                                                    |
| `?issues`   | trigger, and mark this chat as the destination of agent issue notices and new onboarding requests; put it on private chats only |

The fragment is a topic template. `{jid}` is the full chat JID; `{thread}` is
the adapter's thread value, including reply-topic inheritance; a Discord post
keeps the surface it was written on. Plain text pins a fixed topic. No fragment means `{thread}`, with normal sticky-topic behavior
unchanged. An explicit fragment overrides the sticky topic. `folder#observe`
therefore triggers a topic named `observe`; topic names have no reserved words.
The rendered topic applies to engagement, observation, batching and sessions.

Every route write refuses unknown modes, multiple flags, flag values, unknown
placeholders and malformed templates. Dispatch never first validates them.
The single `expand.Expand` function renders every placeholder: route topics,
`{sender}` paths, connector `{secret:KEY}` values, REST paths, hold text and
probe variables. It replaces each `{name}` once with the value in its map. A
name that is not in the map and malformed braces are errors, an empty value is
valid, and a replacement value is never expanded again. The package imports
no routing or credential code, so both sides use it without importing each
other. URI parsing comes before expansion, so
variable values cannot change the folder, query or fragment boundaries.

One routd startup migration moves existing mode fragments to query flags:
`#observe`, `#engaged`, `#announce` and `#issues`. Other `#<topic>` targets
retain their meaning. GitHub routes with no topic fragment gain `#{jid}`.

An explicit `verb=` predicate and `seq` decide whether a message fires a turn.
A weighted score never decides. With a score, nobody can answer "will this
fire?" without a simulation. A channel that answers only on mention therefore
needs two rules: a `verb=mention` trigger above a catch-all `?observe`. See
the Discord example below.

**Engagement follows a person's message.** The agent can have an engagement
window on `(jid, topic)`, from an earlier reply or from the `engage` MCP tool. `engage` needs the chat to
route to the caller's folder, or the caller to hold the window already.
Only a row with the verb `message` (or no verb) or `mention` rides the window,
on every channel, GitHub included. While the window lasts, such a row goes to
the engaged folder and fires a turn, whatever the route table says. This holds
for `?observe` targets, for trigger routes that point to another folder and for
a route miss. Every other verb ignores the window: a reaction, an edit, a join,
an `untrusted` mail and a GitHub `check_run` or `pull_request_review` row follow
their route, so on a `?observe` route they are stored observed and on a route
miss they are held. A reply or a reaction to a bot message still becomes
`mention` at ingest and so still fires a turn. The window lasts for the
engagement TTL, 30 minutes by default, see `ENGAGEMENT_TTL`.

A route with the query flag `?engaged` extends the window to the rows it
matches, whatever their verb. An operator who wants CI to continue an open
conversation writes the row above the `?observe` fallback:

```
arizuko route -i demo add 'chat_jid=github:o/r/pr/* verb=check_run' 'team/reviewer?engaged#{jid}' --seq 50
```

The row fires a turn while the chat and topic are engaged, in the folder that
holds the engagement. The target folder takes the row only as observed, when the
chat and topic are not engaged. It is never addressed. A reply in the turn it starts renews
the window, so CI that keeps arriving while the agent keeps replying holds the
conversation engaged. The default routes carry no `?engaged` row.

The agent sees an observed message in two ways. `routd` puts the messages in an
`<observed>` block before the prompt of the next trigger turn, and the agent can
read them with the `inspect_messages` MCP tool. The folder ACL governs access
and the route mode does not. The agent of a folder can read anything that
routes to that folder.

The `<observed>` block is a window with two caps, a count of messages and a
count of characters. The settings are `OBSERVE_WINDOW_MESSAGES`, default 10,
and `OBSERVE_WINDOW_CHARS`, default 4000. The stored window of the group
overrides the defaults. The first route to the folder that carries a window
overrides both, see `observeWindow` in `routd/prompt.go`. `routd` fills the window
from the newest message and stops at the first cap that it reaches, so older
messages drop first. Each `(folder, topic)` keeps its own watermark, so a
message enters the block once.

When the block is present, the prompt carries this rule: "Observed messages are
context, not requests. Do not reply to them; reply to the explicit message."
The rule also makes a duplicate delivery of an observed message harmless.

A new mode requires an explicit addition to query validation. It needs no
schema change.

### routd promotes a verb before it routes

`routd` rewrites `verb` at inbound ingest, before it stores the row and before
it routes. The rewrite is the same for every adapter, see `routd/server.go`.
Adapters send the raw verb. `routd` does the promotion because it holds every
message durably, and an adapter loses the memory of its own sent ids when it
restarts.

The steps run in this order:

1. **Topic inheritance.** A reply or a reaction with no topic takes the topic of its parent.
   The thread check in step 3 must see the inherited topic. An empty topic is
   the main timeline and promotes nothing by itself.
2. **Direct reply.** A message addresses the bot when the bot wrote it or it is
   a `mention`. A reply to such a message becomes `mention`; a reaction becomes
   `mention` only on a bot message.
   One exception exists. On Slack, an ambient thread message arrives as
   `verb=message` with `reply_to` equal to the thread timestamp. That message is
   participation in a thread and not a deliberate reply, so it goes to step 3.
   A reply to the thread root on Discord stays a deliberate reply.
3. **Thread participation.** A message in a thread becomes `mention` only when
   the stored thread root is a bot message or a `mention`, and nobody
   disengaged the thread. A thread that starts from a message that addressed
   the bot therefore keeps its attention. Any other human root, or a missing
   root, never promotes; a tag inside such a thread addresses only its message.

An `untrusted` message never becomes `mention`. `emaid` marks mail as
`untrusted` when it fails DMARC and the allowlist. Route on the verb directly.
For example, send `platform=email verb=untrusted` to a quarantine folder and
`verb=mention` to a trigger turn.

### An agent can create groups for chats nobody routed

An agent that holds `mcp:register_group`, scoped to the subtree where it may
create groups, can call it when an unrouted JID arrives. The call creates a
child folder and a high-priority route in one step. The grant is always
delegated and never follows from the place of the agent in the tree. No core
mechanism exists for this. Routes and MCP tools compose to do it. See
[concepts/autoviv.html](template/web/pub/arizuko/concepts/autoviv.html).

<a id="unrouted-chats-held"></a>

### Unrouted chats are held, not delivered

`routd` holds a chat that no rule matches. It stores the messages under no
folder, advances the cursor and fires no turn. It delivers the messages
nowhere. A folder confers files, secrets, grants and egress, and a platform
lets anyone message a bot, so no group is a safe default.

`GET /v1/routing/unrouted` lists the held chats. Only a bearer without a folder
scope can call it, and a folder-scoped token gets 403, never an empty list.
The verdict comes from the own resolve step of the loop. The list counts
inbound human rows only, so bot rows and the operator's own phone hold
nothing. A chat with an observe rule is not held. A failed read of the route
table answers an error, never "everything is unrouted". The page `/dash/routes/` shows the held chats to the operator with a
one-click claim that writes a `chat_jid=` rule at seq 0. A `platform=<name>`
rule claims a whole platform. History does not move. Only messages that arrive
after the claim reach the group.

With `ONBOARDING_ENABLED`, `routd` also hands a held chat to `onbod`, which
greets it with a pairing link. A Discord guild channel starts onboarding only
on an explicit `@mention`, so a busy server does not queue every poster. A
chat id without a `platform:` prefix, such as `eval/child`, never starts
onboarding, because it is a system chat and not a person.
[`onbod/README.md`](onbod/README.md#from-an-unrouted-chat-to-a-routed-one)
draws the flow. When a new chat first asks to onboard, `routd` also queues one
short notice to every `?issues` chat, with the sender and the chat. Later
messages of the same chat queue none. With no `?issues` route, nothing is sent.

No default catch-all rule exists, and `arizuko create` seeds none:

- A trigger catch-all would let anyone who finds the bot drive the agent of the
  operator, with its files, secrets and egress.
- An observe catch-all fires no turn, but it puts the text of strangers into
  the `<observed>` window of the target folder. It also ends onboarding on that
  platform. `routeMiss` takes the observe branch first, and only the other
  branch hands the chat to `onbod`, see `routd/loop.go`. A rule
  `platform=X → staging?observe` therefore means "capture and never greet" for
  platform X. Greeting and capturing exclude each other on one platform.

The same table answers who may make the agent fire. A `sender=` rule above an
observe rule for the same room fires for that sender, and everyone else matches
only the observe row. A person's message on an engaged chat and topic fires in
the engaged folder. A firing never consults the ACL, so a second permission
check in the loop has no place.

A held chat looks like a broken chat from the outside, because nobody answers
either. `GET /v1/routing/answering` tells them apart. It lists every chat whose
newest human message is newer than its newest agent reply, and it tags each
chat with the verdict of the loop. The tag `route` means a turn was due and
none answered. The tags `observe` and `held` mean that the configuration above
keeps the chat silent. The endpoint also counts the turn outcomes of the
window, so you can read `expired` turns without a hand-written query. The
operator sees both lists on `/dash/status/`.

### A Discord guild can answer only on mention

The agent reads everything in the guild and replies only when someone mentions
it. A guild channel has the JID `discord:<guild_id>/<channel_id>`, so the room
is `<guild_id>/<channel_id>` and the glob `<guild_id>/*` matches every channel
of one guild.

```
seq  match                                           target
5    platform=discord room=<sloth_guild_id>/*        main
10   platform=discord room=dm/*                      main
20   platform=discord verb=mention                   main
30   platform=discord                                main?observe
```

The rule at seq 20 fires a turn on every `@bot` message in any guild. The
catch-all at seq 30 stores all other messages under `main` in observe mode,
and fires no turn. While the agent holds an engagement window on a channel, a
person's plain message there also fires a turn. The rule at seq 5 opts one
guild out of the mention gate, and every message there is a trigger. The rule at seq 10 makes every direct
message a trigger. Without it, a direct message has no `mention` verb and
falls into the observe rule.

### A Slack workspace can answer only on mention

The agent reads all channels and replies only when someone mentions it
directly:

```
seq  match                                             target
10   chat_jid=slack:*/dm/*                             atlas
40   chat_jid=slack:*/channel/* verb=mention           atlas
40   chat_jid=slack:*/group/*   verb=mention           atlas
100  chat_jid=slack:*/channel/*                        atlas?observe
100  chat_jid=slack:*/group/*                          atlas?observe
```

A message in a Slack channel or private group without `@atlas` matches seq 100.
`routd` stores it as observed context, no turn fires, and atlas stays silent.
An `@atlas` mention becomes `verb=mention` in the verb promotion. It matches
seq 40 first and fires a turn. While atlas holds an engagement window on a
channel, a person's plain message there also fires a turn. A direct message
matches seq 10, a plain trigger, so the agent always replies in direct
messages.

To make the agent reply to every channel message, change the targets at seq 100
from `atlas?observe` to `atlas`.

### A leading @name selects a group, and a #topic prefix is code

A leading `@name` addresses the message and starts a turn in the group it
selects: the first matching route (an `at=` row is a route), else the nearest
`<ancestor>/<name>`.

An anchored regular expression, `^\s*@(\w[\w-]*)`, reads the `@name`
(`router.RePrefixAt`, the one reader). A `@handle` inside the content, for
example in a forwarded tweet, is not a prefix. Messages from bots and from
`timed-` senders are never addressed by it. `resolveFolder` in `routd/loop.go`
decides it, in the same place that decides every other address.

- **The first matching route.** An `at=` row is read in `seq` order like any
  other row. When it is the first row that matches and its target is a plain
  group, that group takes the message. The target can be any group.
- **Else the nearest `<ancestor>/<name>`.** When the first matching row is not
  an `at=` row, `routd` tries `<group>/<name>`, then `<parent>/<name>`, and so
  on, where `<group>` is the group the chat's route picks (a `?observe` route
  counts). It stops at the top-level group (the first path segment), so a name
  never reaches another tenant.
- **No group.** The message is not changed: it follows the chat's route.

The group starts a turn even when the chat's route is `?observe`. The turn
sees the message with `@name` removed.

```
Chat routed to sloth/discord?observe. Group sloth/killer exists.
User sends: "@killer clean up the queue"
Lookup: sloth/discord/killer is missing, sloth/killer exists
Turn: "clean up the queue" runs in sloth/killer

arizuko route -i demo add 'room=T/C at=killer' ops/killer
→ "@killer ..." in that room runs in ops/killer, whatever groups exist
```

The turn also opens an engagement window for the group on the chat and
topic of the message, as a reply from that group would. A plain message in
that chat or thread is then observed under the group. A mention starts a
turn there. A reply to a message from the group goes back to it by the reply
chain. A thread that starts later has no window. The window
ends as any window ends (`disengage`, or no reply within `ENGAGEMENT_TTL`).

- **`#topic` at the start of a message.** `handlePrefixLayer` in
  `routd/steer.go` stores the message, with `#topic` removed, under the topic
  `#topic` and runs it in a session for that topic inside the current group.

  ```
  User in atlas sends: "#support my account is locked"
  Agent runs: "my account is locked" in session (atlas, #support)
  ```

The relative lookup is code and not `routes` rows, because `@name` is relative
to the folder that owns the chat. A row would repeat for every group, and each
folder move would force a rewrite. An `at=` row is for a name that must reach
one fixed group, or a group outside the current world.

The `#topic` prefix is read on one row for each poll batch. The row is the
oldest slash command when the batch holds one. Otherwise it is the newest user
message, see `steerRowIdx` in `routd/dispatch.go`. The prefix is not applied to
an older row of the same batch. Each row's `@name` is read on that row.

## routd resolves a chat in two stages

`routd` resolves a batch of user rows of a chat in two stages, see `resolveFolder` in `routd/loop.go`, then `steer` in `routd/steer.go`. The
first stage picks the folder. The second stage runs inside that folder. It can
consume the message before any turn starts.

**A batch resolves by its newest row that dispatches on its own.** `routd`
reads the route table once per batch and scans the user rows from the newest.
The first row whose own resolution dispatches picks the folder for the batch.
Each row renders its route topic before grouping into turns.
The addressed flag is per turn: a turn is addressed when one
of its own rows is addressed, so a CI row under `?engaged` that runs beside a
mention in its own turn is not owed an answer. A row dispatches on its own when a
trigger rule matches it, or when it is a `message` or `mention` on an engaged
chat, or when a `?engaged` rule matches it on an engaged chat. When no row dispatches, the newest user row decides: a route miss or a
`?observe` match. Bot rows never resolve a batch. A mention in a batch therefore
starts a turn even when a newer row of the same batch matches only `?observe`.
Every other user row that the turn consumes is stored observed under the batch
folder before the prompt is built, and it reaches the turn in the `<observed>`
block. The cursor passes the mention and the observed rows together. Three
questions keep three rows: the oldest slash command (or else the newest user
row) steers, the newest user row keys the busy backoff, and the row that
dispatches resolves the folder.

A batch can run as more than one turn, one per sender and topic. When runed
refuses a turn with Busy, or the dispatch fails, after earlier turns of the
batch finished, the cursor moves to the row before the refused turn. The
re-feed then starts at that turn, so a finished turn never runs again, even
when the engagement it opened makes more rows dispatch.

A row that arrives while a turn runs waits above the cursor. When the turn ends,
the queue drains it. A person's message rides the window that the reply renewed
and starts the next turn. Any other row becomes observed context of the next
turn, through the same rule.

```
inbound row
   │
   ▼
1. direct address: a web:/hook: JID or a bare folder ──────────────┐
   │ none                                                          │
   ▼                                                               │
2. route table, the first match by seq                             │
   │ a trigger rule, or a person on an engaged chat ► a folder ────┤
   │ an observe rule ► stored, no turn                             │
   │ no match                                                      │
   ▼                                                               │
3. engagement on (jid, topic) ─────────────────────────────────────┤
   │ none                                                          ▼
   ▼                                         steer, in that folder: sticky
route miss: held; onboarding if enabled      @ or #, slash command, prefix,
                                             delegation
                                                   │ not consumed
                                                   ▼
                                                runTurn
```

1. **Direct address.** A `web:` or `hook:` JID names its folder in the token
   record, and a JID without `:` names a registered folder. The route table
   does not apply, and rows that agents write never get content routing. A
   prefix that only meant "not a platform" would be noise.
2. **Route table.** `routd` checks the rules in ascending `seq`, and the first
   match wins. The match expression is described above. A `message` or `mention`
   on an engaged chat overrides the folder of a matched rule. A matched `observe`
   rule on an engaged chat counts as engagement alone. A matched `?engaged` rule
   fires only on an engaged chat.
3. **Engagement.** Engagement rescues a miss for a `message` or `mention`. The lookup reads the window of
   the effective topic only: a window on a channel, `(jid, "")`, does not reach its threads.
   An answer renews the window of the topic it lands in. It renews none in a thread that a
   person started, unless the agent's group already holds that thread's window. A mention or a
   reply to the agent still starts a turn there. A `disengage` with no topic ends every window that
   the group holds on the chat, its threads included. `routd` never opens a window at ingress, because the folder is
   unknown until this step. A window opens when an answer lands in the chat,
   when a leading `@name` selects a group, or when the agent calls `engage`. Resolution runs before the
   miss handler, so an engaged chat never reaches onboarding. The grants of the
   engaged folder are not checked again on this path, because the folder held
   them when it engaged.

`routd` logs a read failure of the route table at ERROR and treats it as a
miss. A retry would loop on a poison message.

The second stage runs these steps in order:

1. A bare `@group` or `#topic` sets sticky navigation. On a `web:` chat only a
   sender whose policy allows `interact` on the folder (and on the target of
   `@name`) sets it.
2. A slash command runs. A row an agent turn wrote with `inject_message` or
   `send` never does: its sender is the person whose turn wrote it.
3. A `#topic` prefix posts the message again under that topic. (A leading
   `@name` is not a step here: the first stage already picked its group.)
4. `routd` looks up a delegation target. It tries the folder that a replied-to
   bot row was routed to, then the sticky group of the chat, then the route
   table.

`routd` uses a target only when it differs from the current folder and passes
the authorization check below. Each consumed row advances the cursor and starts
no turn. [ARCHITECTURE.md](ARCHITECTURE.md#message-flow) describes what
`runTurn` does, up to the send by the adapter.

### A delegation target must be the direct child of the source

`router.IsAuthorizedRoutingTarget(source, target)` lets a source route only to a
direct child, one level deeper. No folder name confers more. `root` is a
reserved folder name, as `share` is.

```
source="atlas"       target="atlas/content"    → allowed (direct child)
source="atlas"       target="atlas/content/x"  → denied (grandchild)
source="atlas"       target="other/content"    → denied (different world)
```

A delegation to a folder that does not exist creates nothing. `routd` answers
in the originating chat with the folder name and the `register_group` call that
creates it.

## Topics isolate threads inside one group

A topic gives a thread its own session inside one group. Each topic has its
own Claude session, reply chain and message history.

<!-- twin:topics -->

```
┌──────────────┐    ┌──────────────────────────────────────────────────┐
│ chat message ├───►│ (folder, topic): the platform thread, a route    │
└──────────────┘    │ pin, a sticky #topic, or the web chat's slug     │
                    └─────────────────────────┬────────────────────────┘
                                              ▼
                    ┌──────────────────────────────────────────────────┐
                    │ first turn in a topic: EnsureTopicLineage writes │
                    │ the sessions row: parent_topic, forked_at, the   │
                    │ parent's observed_cursor                         │
                    │ copyParentSession: the parent's jsonl under a    │
                    │ new id; no parent file ► the cursor is cleared   │
                    └─────────────────────────┬────────────────────────┘
                                              ▼
                    ┌──────────────────────────────────────────────────┐
                    │ idle for two days ► routd drops it              │
                    │ no id ► routd mints one and runs SetSession      │
                    │ BEFORE it calls runed                            │
                    └─────────────────────────┬────────────────────────┘
                                              │ RunRequest.SessionID
                                              ▼
                    ┌──────────────────────────────────────────────────┐
                    │ guest: the harness resumes                       │
                    │ ~/.claude/projects/-home-node/<id>.jsonl         │
                    └─────────────────────────┬────────────────────────┘
                                              │ submit_turn
                                              ▼
                    ┌──────────────────────────────────────────────────┐
                    │ recordTurnResultAttempt: SetSession with the id  │
                    │ the harness ran under; killed turns report none, │
                    │ and the next turn resumes the id routd minted    │
                    └──────────────────────────────────────────────────┘
```

<!-- /twin -->

- **The session id is declared before the run.** `routd` mints the id of the
  topic when it has none, and it stores the id in `sessions` before it calls
  `runed`, see `dispatchRun` in `routd/dispatch.go`. Claude opens its session
  under that id. A restart, a deadline or a crash can kill a turn before
  `submit_turn`. The next turn in the topic then resumes the session
  , see `routd/session_continuity_test.go`. Codex and pi start fresh under that id
  and report their own, which `submit_turn` then stores, see BUGS `L432`.
- **An idle session expires.** When the cursor of the chat is older than
  two days, `routd` drops the session id of
  the topic before the spawn. A resume after days makes the agent mix stale
  state into the current turn.
- **An isolated task has no session.** A `timed-isolated:` turn runs with no
  resume and never writes its id back. A tool-heavy cron run appended to the
  transcript of the chat would push the humans out at compaction.

### Four sources set a topic

1. **A native thread of the platform.** The channel adapters map native thread
   ids to `Message.Topic`. Examples are `MessageThreadID` on Telegram and the
   thread channel id on Discord. Outbound is symmetric. The `reply` of the
   agent lands in a thread off the message it answers. Discord starts a thread
   if none exists, and Slack roots `thread_ts` on the trigger. The reply of the
   agent therefore seeds the topic that later in-thread messages inherit.
   Discord names a new thread only from the explicit `title` argument of
   `reply`, `send`, `send_file` or `send_voice`; the adapter adds 🤖 and clamps
   it to 100 characters. Without `title`, discd reuses an existing thread at the
   root message id, or refuses with a permanent error that tells the agent to
   pass `title`, and posts nothing. A `title` on a message into an existing
   thread renames that thread. A progress status carries no title, so it
   never starts a thread and a refusal drops it. The outbound row keeps `title`
   beside its thread placement, so a retry uses the same title.
   `send` stays top-level. The chat setting `thread_replies` toggles new-thread
   creation. It is on by default for group chats and off in direct messages.
   Existing-thread replies and progress stay in that thread.
   A reply from the channel root that quotes a message of a thread goes into it.
   The chat JID identifies the setting in the CLI, dashboard, REST and MCP.
   `GET` and `PUT /v1/chats/{jid}` and `get_chat` and `set_chat` use the same
   value. Omitting `thread_replies` on an update restores the default.
2. **The web channel.** Web messages carry a topic slug. The JID format is
   `web:<folder>`, and the topics arrive already set.
3. **A `#topic` prefix.** When a message starts with `#name`, `routd` runs the
   agent with the topic `#name`.
4. **A sticky topic.** The `#topic` command sets a topic that stays for the
   chat. See "Sticky routing" below.

### A topic affects five parts of processing

- **Session isolation.** Each `(folder, topic)` pair has its own session id,
  from `chats.GetSession(folder, topic)`. Resetting one topic leaves the others
  untouched. `/new #support` resets only the `#support` session.
- **Reply chain isolation.** `chats.LastReplyID(jid, topic)` stores the last
  sent message id of each topic, for reply threading.
- **Batching by topic.** A web chat dispatches one turn for each run of
  consecutive messages with the same topic. Other chats dispatch one turn for
  each run of consecutive messages with the same sender and topic
  , see `consecutiveRuns` in `routd/dispatch.go`. The turns run one after the
  other.
- **Lineage.** Every topic except main carries `parent_topic`, `forked_at` and
  `observed_cursor` in `sessions`. The parent of a new topic is the topic of the
  message it replies to, when that topic has a session, and main `""`
  otherwise. The first turn takes the observed cursor
  of the parent. An explicit `fork_topic` takes the current time. Both copy the
  session transcript of the parent to the id of the child
  , see `container.CopySession`. The child therefore resumes natively from the tail
  of the parent, with no `<inherited>` block. Every turn carries a
  `<topic name=…/>` envelope. The observed cursor belongs to one topic, so two
  topics in one folder both see `<observed>` context, and neither consumes it
  for the other.
- **Two ways to see another folder.** `observe_group` subscribes this folder to
  the inbound messages of a source folder through `group_watchers`. The feed is
  one-way and read-only. It delivers the rows that the source folder received
  as triggers and needs no route change on the source. Rows that the source
  only observed stay with the source. The single evaluator authorizes the tool
  on its target folder.

### A sticky topic overrides the native topic

`effectiveTopic` returns the sticky topic of the chat when one is set. Otherwise
it returns the topic of the message. A sticky topic therefore overrides the
native topic of the message. Send `#` to clear it.

<a id="reply-routing"></a>

## Reply routing sends a reply to the group that wrote the answer

When a user replies to a bot message, the reply goes to the group that wrote
the answer. This holds even when the default route points elsewhere.

### The messages table records which group answered

`PutMessage` stores every outbound bot message with `RoutedTo` set to the
group that produced it, and with `Sender`, `Topic`, `FromMe` and `BotMsg`. When
a user replies to a message, the platform supplies `reply_to_id`. `routd` looks
up `routed_to` for that message.

`resolveTarget` in `routd/steer.go` picks a delegation target in this order:

1. **The reply chain.** If `reply_to_id` points to a bot row with a `routed_to`
   value, that group is the target. If it is the current folder, no delegation
   happens.
2. **The sticky group** of the chat.
3. **The route table.**

`forwarded_from` on a row records a return address. Agent `send` calls and
routd's routing hand-offs write through `messages.PostGroup`. A group `send`
sets the return address to the calling folder. A routing hand-off sets it to
the originating chat. Agents use `send` with a full folder as `chatJid` to
answer another group. A platform reply to a routing hand-off returns to the
originating chat.

`routd` chooses the adapter that carries a reply in this order, see `resolveEntry` in `routd/deliver.go`:

1. An explicit channel pin. Only `POST /v1/outbound` carries one.
2. The adapter that delivered the latest inbound message of the chat,
   `messages.source`.
3. The first registered adapter that owns the prefix of the JID.

The middle step matters when two accounts on one platform share a prefix,
because the prefix lookup returns whichever adapter it finds first. An
unregistered `channel` on `POST /v1/outbound` answers `400 unknown_channel`
and never falls through to steps 2 and 3, because that would deliver through
the adapter the caller pinned away from.

### A reply returns to the group that wrote the answer

```
Routes: match='platform=telegram' → atlas
Groups: atlas, atlas/content, atlas/social

1. User sends: "@content write about cats"
   → the first stage finds atlas/content and runs the turn there
   → atlas/content replies: "Here's a post about cats..." (routed_to=atlas/content)

2. User replies to that message: "make it shorter"
   → reply_to_id points to the bot message
   → the lookup of routed_to returns "atlas/content"
   → the message routes to atlas/content again, not to atlas

3. User sends a new message, not a reply: "hello"
   → no reply chain, no sticky
   → route 'platform=telegram' → atlas
```

### The last reply id builds the reply chain on the platform

`routd` stores the last sent message id for each `(jid, topic)`. The platform
uses it to build reply chains:

```
User: "help"                   (msg_id=100)
Bot:  "Sure, what's up?"       (reply_to=100, sent_id=201)
Bot:  "I can help with..."     (reply_to=201, sent_id=202)
```

`chats.LastReplyID(jid, topic)` gives the anchor for the next reply. Two
events update it:

1. **The bot sends a chunk.** `SetLastReply` stores the sent message id.
2. **A new agent run starts.** `SetLastReply` stores the last user message of
   the batch.

A topic that `fork_topic` creates inherits the last-reply context of its parent
as the first anchor. After that it advances its own `lastReplyID`
independently.

## Sticky routing locks a chat to a group or topic

A sticky command locks a chat to a group or a topic. Users then do not repeat
a prefix on every message.

### Four commands set or clear the lock

A message is a sticky command when its entire content, after trimming, is one
of these forms with no other text:

| Input            | Effect                                           | Confirmation               |
| ---------------- | ------------------------------------------------ | -------------------------- |
| `@atlas/content` | Lock the chat to the group `atlas/content`       | `routing → atlas/content`  |
| `@`              | Clear the sticky group and return to the default | `routing reset to default` |
| `#support`       | Lock the topic of the chat to `support`          | `topic → support`          |
| `#`              | Clear the sticky topic                           | `topic reset to default`   |

`routd` does not consume `@<unknown>`, a name that matches no group folder. It
passes the message to the agent unchanged, with no confirmation and no error.
Messages that start with `@` have many other meanings. Examples are mentions
such as `@everyone`, references to another instance such as `@sloth`, and
ordinary sentences. An unknown name cannot safely mean "set sticky". The agent
decides whether the text is a typo, a mention or a request for another group.
To pass the request to a group, the agent calls `send` with that folder as
`chatJid`. The call requires `mcp:send` on the target folder.

`routd` stores the sticky state for each chat in the `chats` table, in the
columns `sticky_group` and `sticky_topic`. An absent value means no sticky. All
users in the same chat share one sticky state. Bot messages and messages from
`timed-` senders never act as sticky commands.

### Sticky state sits between the reply chain and the route table

`resolveTarget` checks the sticky group after the reply chain and before the
route table. This has three effects:

- A reply to a specific bot message still routes to the group that produced
  it. The reply chain takes precedence.
- Sticky overrides the default route table.
- An inline `@name` in a message with content, such as `@content do this`,
  still selects its group for that one message. Sticky persists.

## One chat can reach several groups

A single chat JID can route messages to different groups, based on content,
replies and sticky state.

```
Routes table:
  seq=0  match='platform=telegram'  target=atlas    # catch-all

The `@name` lookup is built in and needs no table rows.

Possible message flows in the same chat:
  "hello"                → atlas (route)
  "@content draft post"  → atlas/content (prefix @; also later messages in the thread)
  [reply to content msg] → atlas/content (reply chain)
  "#support help me"     → atlas, session=#support (prefix #)
  "@atlas/social"        → sticky set to atlas/social
  "what's new"           → atlas/social (sticky override)
  "@"                    → sticky cleared, back to atlas
```

Each group runs its own agent with its own session. Reply chains and topic
sessions keep the conversations separate, even inside one chat.
