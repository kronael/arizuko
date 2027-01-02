# Changelog

All notable changes to arizuko are documented here.

arizuko is a fork of [nanoclaw](https://github.com/nicholasgasior/nanoclaw)
(upstream at v1.1.3).

<!-- Each release entry opens with a `>` blockquote — that's the
     chat broadcast, extracted verbatim. Its shape is root
     CLAUDE.md "## Announcing". -->

---

## [Unreleased]

- Discord catch-up starts from the cursors stored before the gateway opens.
- A new thread session keeps its history and new-session notice when runed is
  busy or unreachable on the first attempt.
- An answer in a thread that a person started no longer opens its window.
- An answer that opens a thread no longer renews the channel window.
- `disengage` without a topic ends all the group's windows on the chat, including
  its thread windows.
- `reply` to the current folder in a turn started by another folder answers the
  sending folder.
- The prompt lists the group's other running topics in `active_topics`.
- `send` accepts `<folder>#<topic>` to hand work to a topic, including one in the
  current group.
- A scheduled memory task posts to no chat. A run without its own
  `.compact-log.jl` line is an error.
- A model login refusal queues an operator notice. The oracle skill checks the
  Codex login with a model call and reports a 401.
- At startup, runed gives root-owned entries in the groups' web folders to
  the agent and logs any failures. The agent also owns new slot directories
  that runed creates.
- `post` sends text to a Discord channel.
- `send_file(files=[...])` sends 2 to 10 files as one Telegram album.
- In tool log lines, `turn_id` is the turn's ID. `session_id` holds the session ID.
- A group can keep local package files by listing them in `.package-keep`.
- The Discord digest backfills channels with no stored message in the time window.
- `package sync` follows no link in a group folder.
- The agent image includes the stock `itinerary` and `weather` skills.
- The agent manual gives the operator grant command. Research skills check for
  material they can cut, and `humanize` covers talks, slides and speeches.
- The code skills cover measured 10x redesigns, codebase-wide changes,
  differential testing and TigerStyle rewrites.
- Agent egress docs instruct folders expecting multiple hosts to request a
  one-time `mcp:network_allow` grant on their own folder and note that bare `*`
  is refused.
- A `reply` or `send_file` in a bound thread that passes `title` while it quotes a
  message outside that thread is refused, so it cannot rename the bound thread.
- Container out-of-memory kills are detected from Docker state and reported as
  "Agent ran out of memory" without retrying.
- A fresh session opened inside an existing thread receives the thread starter
  and prior thread messages in its observed context.
- Telegram: Markdown `[label](url)` links (`http`/`https`) render as HTML links
  in messages and file captions, with plain-text fallback on markup errors.
- A month summary includes daily files for partial boundary weeks and weeks
  whose week file is not written yet (BUGS L1154).
- Discord: bot mode requests `IntentsGuilds` so guild catch-up and thread state
  events arrive for thread routing.
- GitHub: `workflow_job` and queued or in-progress CI webhooks are dropped
  before storage.
- GitHub: default-branch pushes by the bot or a GitHub App account deliver as
  `verb=merge` instead of being dropped.
- A spent or unknown reply-lint override key line is stripped before delivery
  instead of leaking into chat.
- The `sonnet` subagent runs Sonnet 5.6, and the settings example names the
  current Claude model IDs.
- An operator signs in from any chat: `/login` answers with a link to one page
  that lists Claude, Codex, Antigravity and WhatsApp, and `/login codex` with a
  link straight to that one. The link holds no secret. A model sign-in runs the
  vendor's own CLI; the turns that this person starts use the login, and a token
  that a CLI refreshes is saved.
- A key or an OAuth connection that a person saves at `/dash/me/` reaches their
  turns, from the web and from a linked chat. dashd stored it under
  `user:<account>` and a turn looked under `<account>` or the chat id, so none
  arrived. routd moves the stored rows at its next start.
- `/dash/profile/` lists and unlinks the chat accounts of a signed-in person.
- The agent image carries the Antigravity CLI, `agy`.
- The agent never gives its own manual or a skill as a source, and a list of more
  than 20 lines arrives as a file, also when it stands in a code block.
- `cz-estate-agent` gives no opinion on a price before it knows the property and
  the goal. It guessed from memory.
- The agent can react to a person's message, edit and pin by the ids it sees. The
  tools asked for an id that a received message does not carry (BUGS L1147).
- The first turn of a topic on Codex or pi reads the diary. routd names the
  session in advance, so ant took it for a continued one (BUGS L1142).
- The agent decides whether a message is for it. It answers what is for it, and
  sends nothing to talk between people or to a question to the room that anyone
  can answer. It speaks unasked only when its files alone hold the answer or
  someone is about to act on a wrong figure.
- A turn that the agent ends in silence posts nothing. The chat got "Agent could
  not produce a reply" although nothing had failed (BUGS L1151). The reminder to
  answer is gone, and with it the socket method `check_turn` and the `nudge` of
  `submit_turn`.
- `/dash/status/` lists no chat as "no reply" when its turn chose silence (BUGS
  L1152).
- `arizuko_unanswered_turns_total{folder}` counts addressed turns that ended
  without an answer. It replaces `arizuko_nudged_turns_total`.
- A retried turn is told to check what the first attempt did before it repeats
  a step.
- The digest posts a new message again. Its script sent no `output_type`, so
  only edits of older messages passed (BUGS L1146).
- A nightly memory job that is retried a day late keeps the day it was for.
- Guest, pairing and invite links no longer reach the request logs, the traces or
  the web audit. The path shows `{token}` (BUGS L1074).
- An open chat page closes within about 15 seconds after its access is revoked
  (BUGS L1073).
- Disconnecting GitHub at `/dash/me/connections` revokes the token at GitHub. It
  only asked GitHub whether the token was valid (BUGS L1148). A provider that
  refuses a revocation is logged with what to do (BUGS L1048).
- Connecting a provider fails when another account is signed in at the time the
  provider sends the person back (BUGS L1050). A connection that is under way
  during this deploy has to be started again.
- A late token refresh no longer overwrites a connection the person has just
  renewed (BUGS L1049).
- A route, link, webhook or GitHub source whose folder contains `..` is refused
  (BUGS L436), and so is a file, voice message or post to a chat id without a
  platform (BUGS L639).
- A link that an agent plants in its media folder cannot make routd delete,
  overwrite or transcribe a file outside the group (BUGS L1030).
- A chat whose processing failed waits for its retry time. The 30-second check
  ran it again at once (BUGS L881). A turn that stopped after ten failures stays
  stopped until new input, a restart or `POST /v1/turn_control/retry`.
- A saved turn that cannot be claimed is logged and retried. It counted as done
  and never ran (BUGS L1103).
- Each topic has its own two-day idle time, so a quiet topic starts fresh though
  the chat is busy (BUGS L1081).
- The `?issues` chats hear once when a model spend or usage limit starts to hold
  turns (BUGS L672).
- Slack: a reply over 40,000 characters arrives in parts. Slack cut its end
  (BUGS L480).
- `arizuko dump` carries invites that a person followed but has not used yet
  (BUGS L1040).
- runed removes the directory of a turn that a restart killed, with the copies of
  the model credentials in it (BUGS L972). onbod deletes expired pairing links
  (BUGS L517).
- `python3.14` works in the sandbox (BUGS L675), and the kokoro image is pinned
  (BUGS L515).
- Installed units: put `arizuko generate` before `docker compose down`, as in
  `INSTALL.md`. Compose refuses a file that names a removed package (BUGS L674).
- A reply to `/root`, `/new <text>` or a scheduled task arrives on Discord. It
  quoted an id only routd knows, and Discord refused it. `/root` in a thread is
  answered in that thread (BUGS L1144).
- A reply that quotes a message of a thread lands in the thread (BUGS L1145).
- The digest reads a channel's history back to the start of its window, not the
  last 200 messages only.
- A Discord send that fails on the bot token says that `DISCORD_TOKEN` is
  refused.
- A "tell me when this changes" task says that the output has changed, so the
  agent reports it and does not look for the old value (BUGS L1143).
- An agent on Codex or pi starts with the group's memory: `~/work.md`, the
  person's file and the newest diary summaries (BUGS L1142).
- An agent on Codex or pi knows its web address, group and world, so its links
  open. Only Claude turns had them (BUGS L1141).
- A Codex turn no longer sees the apps and plugins of the ChatGPT account behind
  its login. codex offered 235 of their tools to every group, and no grant
  covered them (BUGS L1140).
- The agent's manual opens with the one rule it broke most: the answer goes out
  through `reply`. In 81 product cases the agent needed the reminder 28 times
  with the old manual and 2 times with this one. The manual is 14 KB, not 24 KB.
- The scripts of a packaged skill run from the path the agent is told. The
  skills named `~/.claude/skills/<name>` and `~/public_html`; the sandbox mounts
  them at `$CLAUDE_CONFIG_DIR/skills/<name>` and `/var/lib/public_html`, so the
  trip, estate, knowledge-site and macrohype scripts failed as written.
- Every product has a persona that loads. `creator`, `personal`, `pm`,
  `reality`, `socials` and `strategy` shipped it as `SOUL.md`, which nothing
  reads. `helpdesk` and `support` log each request they hand over in
  `~/escalations.md` and send it to the chat or group in `facts/escalation.md`.
- `self`, `web`, `howto`, `channels`, `voice` and the other platform skills are
  rewritten from the code. `reload`, `infra`, `info` and `auth` are gone: `self`
  answers what they answered.
- `tests/productbench` runs the cases of a product, and of the agent alone, on
  the real agent without an instance. A case can check a tool call, a file or
  silence.

- The agent sends the dashboard page when a step needs the person: a sign-in, a
  key, an approval. It no longer has a reason to ask for a token in chat.

- Grants name a person one way. routd compared the token's `user:<account>` with
  rows stored as `<account>`, so an operator's own token was refused on
  `/v1/acl`, `/v1/turn_control`, `/v1/turn_usage`, `/v1/installed_packages` and
  `/v1/chats`. routd renames every row stored as `user:<account>` at its next
  start, so such a grant or deny now counts on every surface. A row for
  `user:*` or `user:**` matches nobody; routd logs it, and an operator writes
  one row per login provider, such as `google:*`.
- A route marked `operator` answers 403 to everyone else behind an external
  proxy too. `/auth/forward` let any signed-in person through.
- A deny that names call parameters no longer takes the operator role away; it
  denies the calls it names.
- A row scoped `*` no longer reaches the whole instance. It passed the
  installed-packages reads and the proxyd route API, which take `**`.
- `/dash/groups/<folder>/grants` shows where each grant applies and revokes that
  row. It tried to delete a row scoped to the folder, so a `<folder>/**` grant
  stayed and the page reported success.
- Unlinking a chat at `/dash/profile/` takes the same check as the API: a person
  under a deny cannot drop the link that carries it.
- Deleting a folder deletes the grants it held on other folders, so a new folder
  of the same name starts without them.
- `X-User-Groups` leaves out folders a person holds only a hold rule, a shell
  key, a capability or a claim-bound grant on.
- A grant with a half-written action (`mcp:`, `hold:send`, `shell:KEY`) or with
  spaces in its params is refused where it is typed.

- Google sign-in verifies Google's signed ID token, bound to the sign-in by a
  nonce, on the same code as Dex. It no longer calls the userinfo endpoint,
  and accounts, settings and routes are unchanged.
- `GOOGLE_ALLOWED_EMAILS` guards Dex sign-in too: with a list set, Dex must
  send a verified address that matches. authd asks Dex for the `email` scope.
  A Dex session from before the list stays until `DELETE /v1/sessions/{family_id}`.

- A chat that a person links at `/onboard` gets a route that names its platform.
  A room id alone also took the chat of another adapter with the same id. Older
  routes keep working.
- A finished run that the store refused to record is written again within 15
  seconds, so the dashboard does not show it as live until the next run.
- Connect Telegram, Discord, Slack and email from **Services → Settings**.
  The host CLI can write the same sealed credentials with the instance
  stopped. Use `arizuko config list` for the managed settings and their
  `.env` fallbacks. A saved change restarts the owning daemon. Routd waits
  until no agent turn is running.

- Remove unused daemon environment controls: `MEDIA_MAX_FILE_BYTES` for
  Telegram, Discord, Slack and email, `SLAKD_STALE_SECONDS`,
  `SLAKD_WATCHDOG_SECONDS`, `SLAKD_STALE_FAIL_LIMIT`, `WEBHOOK_RATE_HOOK`,
  `WEBHOOK_RATE_WEB`, `CHAT_ANON_DOS_RPM`, `SESSION_IDLE_EXPIRY`,
  `CONNECTOR_CALL_TIMEOUT_MS`, `HITL_WAIT`, `MAX_TURN_RETRY`,
  `MAX_OUTBOUND_RETRY`, `COST_CAPS_ENABLED`, `CONNECTORS_TOML`,
  `ROUTD_SERVICE_TOKEN`, `WHATSAPP_PHONE`, `PUB_REDIRECT_URL` and
  `EMAIL_VERIFY_DKIM`. Compose now passes `TRUSTED_PROXIES` to proxyd
  and `AUTH_BASE_URL` to dashd.

- A Discord reply carries its parent's author and text, a reply to a later
  chunk of a long message included.
- People link their own accounts online: `/dash/profile/` lists the logins and
  the chat accounts that act as them, and drops a chat account. `/link` to the
  bot in a direct message answers with the page that adds one.
- WhatsApp can be linked online: `/dash/channels/whatsapp/pair` gives a code for
  the phone. The dashboard was refused by whapd, and a finished pairing needed a
  restart. A link that works stays up until the phone accepts the new code.
- A group that `@name` calls answers in the chat that called it, although the
  chat's route names a sibling group of the same world.
- A Discord reply stays on the surface where the person wrote it: a reply from
  the channel root to a thread message is answered at the root. The prompt marks
  the crossing with `thread="<id>"` or `thread="root"` on `<reply-to>`.
- A folder may set the mode of its own default route, `?observe` included, and
  re-write or narrow a match it already holds. An agent with `set_routes` can
  make its channel mention-only.
- `network_allow` and `network_deny` say when the rule takes effect: from the
  folder's next turn.
- The history tools return `coverage`, which says what their rows leave out,
  and refuse a `before` that is not a timestamp.
- The `learn` agent records platform faults in `~/issues.md`, and a subagent's
  entry is announced to the main agent, which can send it.
- A `/root` send into another world's chat no longer opens an engagement window
  there, and a turn's status line stays out of a chat that belongs to another
  world. A scheduled task opens no window in either context mode.
- With a web host configured, every invite link is a full https link:
  `invite_create`, `/invite`, `arizuko invite create` and the dashboard. `/invite` names the group it leads to.
- A `/root` turn lists and revokes every invite.
- `/dash/onbod/` offers Approve only where an approval changes something.
- `list_acl` shows every row whose scope covers the folder, glob rows included.
- A REST tool with an unset credential answers `credential not set: <KEY>` and
  sends no request.
- A shared Telegram contact shows its name, phone and user id; a location shows
  its coordinates, and a venue its name and address.
- A `/root` turn creates a top-level world with `register_group`; no other turn
  can.
- Creating a world says when its own web host has no DNS record or no valid
  certificate: `register_group`, `arizuko group add` and the dashboard, and the
  onbod log for a world a person creates.
- `arizuko group add` for a Discord guild chat writes its two routes. The chat
  answers mentions only.
- A group's own line for a packaged skill has a place: `## Skill notes` in the
  group's `CLAUDE.md`. `learn` writes a repair to a packaged skill there.
- `reply` and `send` take a required `output_type`: `plain`, `factual`,
  `correction` or `decision`. A small check runs before delivery: a factual
  reply names its source, a correction says what was wrong, a decision report
  states one recommendation. A missing or unknown type is refused.
- A scheduled task can carry a `command`. It runs in the folder's sandbox on
  every fire, and the agent runs only when its output or exit code changes, so
  a quiet check costs no model call.
- The run log of a scheduled task tells the truth: `queued` when it fires, then
  `success` or `error` when its turn ends. `inspect_tasks` and `/dash/tasks/`
  say for each task whether it works, is late, fails or has stopped.
- An operator invites a waiting chat in one step: **send invite** on
  `/dash/onbod/`, or `invite_create` with `chat_jid` in a `/root` turn. The
  chat gets one link.
  The person signs in, accepts, names the world, and the same chat then talks
  to the new world's agent.
- An invite link opens a confirm page and is used only when the person accepts,
  so a link preview no longer uses it up. A world that is not created gives the
  invite back. `/dash/invites/` shows who used each invite.
- Agents default to Opus 5.6 (`claude-opus-5-6`) at high effort, and the
  `opus` subagent runs it at xhigh. Rebuild the agent image: Opus 5.6 needs
  the newer Claude SDK. A group's harness setting still wins, then
  `ARIZUKO_DEFAULT_MODEL` for a group without one. A model gateway must allow
  `claude-opus-5-6`.
- A refused turn binding that no stored due time, finished turn or newly opened
  breaker explains is an ERROR line and the retry backoff, not a silent hold.
- A run whose end the store fails to record no longer leaves its chat busy or
  holds a concurrency slot; runed retries the write at the next admission.
- A scheduled task whose re-arm write fails is re-armed on a later tick. It no
  longer stays `firing` until a restart.
- A scheduled task whose prompt routd refuses goes to `error` at once. A
  one-shot whose enqueue fails for a passing reason retries on the turn retry
  backoff, shows `firing` while it waits, and goes to `error` after the tenth
  failure.
- A group-context scheduled prompt that starts with `/`, `#` or `@` goes to the
  agent. It no longer runs as a chat command.
- A turn that fails for a retryable reason is retried. The harness no longer
  submits an `error` result that closed the turn before routd could retry it.
- The `turn finished` log line of a failed turn is a WARN that carries the
  error. A turn refused as not yet due logs `outcome=deferred`, not `error`.
- Rotating the signing key is a hard cut: delete the `authd.signing_key_slot`
  item and restart the instance, and every unexpired access token stops
  verifying at once. `GET /v1/signing_keys` reports `active` or `retired` and
  no longer carries `retired_at` or `serves_until`.
- `POST /v1/tokens` is removed, with the `downscoped` token type and its
  `parent_jti` claim. No daemon, route or scope called it.
- A bearer from `arizuko token issue bearer` that holds `sessions:read`,
  `sessions:write` or `signing_keys:read` lists and revokes sessions and reads
  signing-key metadata at authd's `/v1/sessions` and `/v1/signing_keys`. The
  folder claim no longer refuses a caller that holds the scope.
- A runed restart closes the session history row of each interrupted run with
  result `error`.
- `sudo arizuko ant [-i instance] <folder> [--topic|-T <topic>] [--harness <h>]`
  opens the folder's harness, claude, codex or pi, in its terminal UI, inside
  the gVisor sandbox a chat turn gets, in `/home/node`, resumed on the topic's
  stored session. A topic with no stored session is refused, and `--harness`
  opens a fresh session of that harness. The folder runs no turn while the UI
  is open, and the UI has no arizuko tools. routd serves the run as
  `POST /v1/interactive_runs`. runed runs it as the `interactive` kind, which
  counts toward `MAX_CONCURRENT_AGENTS`. The `ant/ant` launcher is gone. The
  ant image pins bun 1.4.5.
- A signed-in person attaches up to five files to a message on the chat page
  (paperclip, shown when `MEDIA_ENABLED=true`). webd keeps each file for an hour
  and sends routd an `InboundAttachment` whose URL is `WEBD_URL/files/<id>`;
  routd fetches it with its bearer, as for teled and emaid. A file over
  `MEDIA_MAX_FILE_BYTES` is refused with a JSON 413 and the text stays in the
  composer. Guests get no paperclip and a 415 on multipart. webd now reads
  `MEDIA_ENABLED` and `MEDIA_MAX_FILE_BYTES`.
- A guest link lists its conversations from the server: `GET /chat/<token>/topics`
  answers the `/api/groups/<folder>/topics` frame for every conversation on the
  link, so anyone holding it sees them all, an agent with only the token included.
  The guest page reads it and keeps no list in `localStorage`; a list an older
  page kept there (`arz_chat_threads`) is no longer read.
- The web chat is one page, `/me/`, in the dash's shell (the rail, tokens and
  dark theme of dashd), for a signed-in person and, without the rail, at
  `/chat/<token>/` for a guest. It lists the agents the person may open and
  their own conversations, shows progress and renders agent markdown, pages
  older messages, and ends a failed or stopped turn with a notice and Retry.
  `?folder=` and `?topic=` name the view. Gone: `/panel/<folder>`, webd's `GET /`,
  `/x/*`, `/me/chats`, `/me/chats/new`, `/me/settings`, `/me/folders/*`,
  `/static/*` and the corner chat widget; `/me/chats/<folder>/<topic>/sse` stays.
  `/api/*` answers a missing identity with JSON 401 and a refused agent with JSON
  403. `generate` no longer writes the `/panel/`, `/x/` and `/static/` proxyd
  rows and deletes the ones it wrote earlier (owner `arizuko`); an operator's row
  on one of those paths stays. webd reads `ASSISTANT_NAME` and `DASH_ACCENT_COLOR` like dashd.
- webd serves one frame shape on every stream and history endpoint:
  `{id, role, sender, content, html, kind, phase, turn_id, created_at}`, with
  agent markdown rendered to `html` and the stored `phase` of a status row. The
  guest history field `ts` is now `created_at`. `/api/groups/{folder}/topics`
  lists only the caller's conversations, `/api/groups/{folder}/messages` answers
  `{data, has_more}` with active progress, and `/api/*` errors are JSON. `arizuko
  talk` exits 1 on a `final` status frame instead of waiting.
- `/stop` stops the turns of the topic it is sent in, on every channel; before, it
  stopped every turn of the folder. A user who wants to stop turns in several
  Telegram or Discord topics sends `/stop` in each. A web `/stop` with nothing
  running is answered in its own conversation. The conversations of a web
  folder run at once: each topic batch is a saved turn under its own work key.
  `/stop` stops only the turns that reply in its chat. A runed spawn with no
  routd turn is no longer killed by `/stop`; runed reaps it at its run timeout.
- On a `web:` chat the sticky `#topic` and `@group` pin moves every conversation of the
  folder, so only a sender whose policy allows `interact` on the folder (and on the target of `@name`) sets it; a guest or a sender
  without access is told so and nothing is pinned.
- ttsd is gone: the `kokoro` package sets `TTS_ENABLED` and
  `TTS_BASE_URL=http://kokoro:8880` for routd, which calls kokoro directly. An
  instance that selects the `ttsd` package runs
  `sudo ./arizuko package rm -i <name> ttsd` with the new binary, after
  `make build` and before `generate` and the restart (INSTALL.md).
- `arizuko store enroll` retires every store user that no `StoreReach` row
  enrolls: it deletes the policy and the keys.
- The `repost` verb is gone: the MCP tool, `POST /repost`, the capability and
  the grant default. Every bundled adapter answered unsupported.
- The Helm chart, `make lint-helm` and the Kubernetes how-to page are gone.
- bare `arizuko chat` is gone; `arizuko chat thread-replies` stays.
- The `secret_use_log` entity is no longer written; the `secret.read` audit row
  is the record. `ONBOARDING_PLATFORMS` is no longer delivered to onbod.
- `make image` no longer builds the standalone `arizuko-egress` image; the
  ant image leaves out `ant/src/*.test.ts`.
- Every group creation is one function, `container.CreateGroup`, in the CLI,
  dashd, onbod and routd's `register_group`. `register_group` now seeds the five
  default tasks, which the other three already did; the tasks commit with the
  group row. All four run the same git-init step; it creates the
  repository where `git` is installed, which is the host CLI, and is a no-op in
  the daemon image, which carries no `git`. A failed directory setup is finished by the next create of that
  folder, and by an onbod person's retry of their own world. `arizuko group add`
  on an existing folder adds the route only: it no longer rewrites the row's
  mounts or product, and no longer re-seeds tasks. A failed route insert in
  `register_group` also removes the tasks and member edge it created.
- gVisor is the only turn substrate. `RUNED_SUBSTRATE` is `gvisor` or absent;
  `qemu` and any other value fail at start, and `arizuko generate` refuses
  `qemu`. Every instance without the key, which includes every QEMU instance,
  switches to gVisor at its next generate, so the host needs Docker, the
  `runsc` runtime and the `gvisor-slots` shared mount, and no KVM. INSTALL.md
  lists the steps for a host that ran QEMU, including deleting `images/` trees
  and old `vms/` directories. The kernel and rootfs builds, `make kernel`, `make rootfs`,
  `arizuko images`, `RUNED_KERNEL_DIR`, `RUNED_ROOTFS_DIR` and the vsock and tap
  settings are gone.
- One rule for an instance operator: an `admin` allow row scoped exactly `**`
  and no `admin` deny row scoped exactly `**`. Before, any admin row whose
  scope matched the string `**` made an operator: `*`, `*/**`, `**/**`,
  `**/*` and `?*`, with action `admin` or `*`. Those people lose operator
  access: the dashd operator pages, routd's operator calls, the `**` stamp (so
  `/dav`, `/priv` and every operator dashboard narrow to their other scopes)
  and the onbod dashboard. A row scoped `a/**` never gave it. The reverse
  also holds: a deny scoped `*` or `*/**` used to demote an operator, and now
  only a deny scoped exactly `**` does, so a person suspended that way is an
  operator again. Before upgrading, run `arizuko group -i <instance> grants`
  and look for admin rows with those scopes and for denies on `admin` or `*`
  with a scope other than `**`. To keep a person an operator, run
  `arizuko group -i <instance> grant <sub> '**'`, which adds them to
  `role:operator`; to suspend one, write a deny scoped `**`.
- A grant or deny whose door scope starts with a glob (`**`, `*`, `*/**`, `?`,
  `[a-z]*/**`) needs the operator test. A folder delegated `mcp:add_acl` on
  `**` without `admin` can no longer write rows at `**`, and an admin on `*`
  or `*/**` can no longer write one deny or grant that spans the instance. It
  can still write a deny per existing folder (BUGS `L1071`). An operator or
  the host CLI can write instance rows, and so can an elevated `/root`
  `add_acl` and a root `acl:write` REST token, which the host mints and
  which writes `**` denies without the operator test.
- proxyd now enforces a route set to `auth: operator`; before, it admitted
  every signed-in person.
- A deny that a tenant writes on `role:operator` inside its own folder does
  not demote the operators and keeps the other folders working, but it
  narrows the operators on that folder and stops door-checked grants at `**`
  and at any scope that may meet the folder. No door removes it, not even an
  operator's (BUGS `L1071`). Find denies that reach operators on the host with
  `arizuko group -i <instance> grants` (all principals; a deny on `*` or on an
  operator's own sub narrows them too) and remove each deny
  exactly as the listing prints it with
  `arizuko group -i <instance> ungrant <principal> <scope> <action> --effect deny [--params ...]`.
- webd and onbod decide folder access with `auth.Authorize` on the folder, so
  a deny row takes effect. webd needs an `interact` verdict (an `admin` or `*`
  row covers it), onbod route add and delete need `admin` on the target. A
  person whose only access to a folder is a row for another action, such as
  `mcp:send` or `chats:get`, loses the webd views of it: `/panel/`, `/me`,
  `/api/groups`, `/x/groups` and the `/mcp` list and send tools. To restore
  it, run `arizuko group -i <instance> grant <sub> <folder> interact`.
- onbod decides on the bare subject (`alice`), not the `user:alice` that proxyd
  stamps, so folder admins and operators now pass its route and operator
  checks. At every start onbod renames what it wrote
  under the prefixed form (a world owner's and an invitee's acl rows, the
  profile, invite redemptions) to the bare sub, so existing worlds keep their
  owners, and a pre-upgrade dump applied later is healed when onbod next
  starts (an online `arizuko apply` needs an onbod restart; the `--stopped`
  apply in INSTALL.md restarts it).
  Rows another writer made under `user:<sub>` (for example a `user:cli`
  token's rows) stay. `arizuko group -i <instance> grants` has a GRANTED_BY
  column: the `user:` rows granted by `onbod` or `invite` are the ones the
  rename moves.

- runed raises the gVisor pids limit from 512 to 4096. The limit counts the
  sandbox's host threads, about six per bind mount, so a turn with ~130 skill
  mounts died at start with `urpc method "containerManager.StartRoot" failed: EOF`.
- routd queues no status line for a scheduled turn that has only its folder
  as chat JID, so the status retry sweep no longer logs `no channel for jid`.
- `make image` builds every image; it is the target a standard deploy runs.
- Arizuko speaks the newest ExtendDB and pins no store image. An empty Merge
  now creates its item on DynamoDB semantics (ExtendDB 0.1.15 and later).
- routd resolves `host.docker.internal`, so voice transcription reaches whisper.
- Images set the modes of the files they copy, so a checkout made under umask
  027 builds images that their runtime users can read.
- runed's gVisor scratch UID is the constant 59999; `RUNED_GVISOR_SCRATCH_UID`
  is gone. Reserve UID and GID 59999 on a gVisor host.
- One `issues` skill replaces `bugs`, `arizuko-issue` and `on-bug-sweep`. It
  records a defect or a platform problem, hunts a bug class, and renders the
  open list as one page that reads on a phone. The text is the one in
  kronael/tools.
- Agents get the `pr-draft` and `gh-comment` skills, and a `gh`
  command whose PR, issue or comment body fails their lint is refused with the
  reasons.
- WhatsApp runs on Baileys 7.3.1. A pairing code now comes only after WhatsApp
  accepted the request, so a refusal is an error and not a code that never
  links. The 6.x releases let a stranger forge messages (GHSA-qvv5-jq5g-4cgg)
  and answered messages in a way WhatsApp bans accounts for. An existing link
  stays valid, and chats keep their phone-number names.
- WhatsApp: text and media in disappearing and view-once messages arrive, and
  a person stays in one chat when a message names them by private id only and
  WhatsApp has told us their number before. Replacing a link opens one
  connection, and a pairing code that does not come within 12 s is an error that
  a new try clears.
- WhatsApp reactions: two people with the same emoji are both delivered, a
  direct reaction goes by the phone number, and the bot no longer reads its own.

## [v0.75.44] — 2026-12-07

> arizuko v0.75.44 — reply limits count words
>
> The reply limit counts words and lines instead of characters, and the agent may send a somewhat longer reply when it needs to.
>
> • Reply limit — a short question gets 30 words, an ask for detail 300, anything else 80.
> • Override — a denied reply names a one-time key; resending under it delivers the reply without the key line.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- **The reply ceiling counts words and is soft.** `ant/hooks/reply_lint.py`
  counts words and lines, never characters: a short question gets 30 words / 2
  lines, an explicit ask 300 / 20, anything else 80 / 6. A denial names a
  one-time key; a resend whose first line is `override with <key>` goes
  through without that line, up to three times the ceiling, and a second key
  passes any length. The two-denials pass is gone.

## [v0.75.43] — 2026-12-06

> arizuko v0.75.43 — short answers to short questions
>
> An agent's reply now fits the question: a short question gets a short answer, and the store and routd are split into small packages.
>
> • Short answers — a question of 15 words or fewer gets at most 200 characters; an explicit ask for detail gets up to 1,500.
> • Improver package — one pull request a day that makes a repository simpler, faster or better tested.
> • Isolation fixes — routes, web routes, held-call verdicts, principals and shell secrets stay inside the caller's folder.
> • Discord catch-up — a message sent into a bot thread while the adapter was down is no longer lost.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- **The reply ceiling follows the question.** The core `ant/hooks/reply_lint.py`
  hook grades the message a turn answers: a question of 15 words or fewer gets
  200 chars / 2 lines, an explicit ask to explain, compare or report gets
  1,500 / 20, anything else, a cron or GitHub event included, keeps 500 / 6.
  The ceiling counts every `reply` and `send` of the turn, and the denial names
  the grade (`specs/9/65-graded-replies.md`).
- **store and routd are split into small packages.** The store is 16
  packages of 300 to 1,620 production lines (`store/schema` holds the
  declarations; `store/messages`, `store/turns`, `store/groups`, ...), and the
  turn engine lives in `routd/turn` behind a four-method `Host`. routd has
  13,219 production lines; a test fails any package over 15,000. Stored data
  and wire shapes do not change.
- **A channel seam replaces routd's 20-verb `Deliverer`** (BUGS L1001 item 2).

### Added

- **The `improver` package** (`packages/improver`): a daily `/improver run
OWNER/REPO` opens one simplify, speed or tests pull request with its
  measurement, never a feature, and holds while its last pull request is open
  (`specs/9/64-repo-improver.md`).

### Removed

- routd's unused `POST /v1/tasks/runlog`, `POST /v1/tasks/{id}/reschedule`,
  `GET /v1/tasks/runs` and `GET /v1/web_routes/owner` (BUGS L1002).

### Fixed

- **Isolation review fixes.** A route's match and `register_group` bind to the
  caller, and a `hook:<folder>/…` chat counts as that folder's (L1005, L1025); proxyd strips client identity headers on `/auth/forward`
  (L1006); a folder bearer's `POST /v1/messages`, a pending-action verdict and
  `GET /v1/principals` bind to the caller (L1007, L1013, L1014); `engage`
  needs a route to the caller's folder (L1008); web routes refuse a foreign
  slot (L1009); a `shell:env` grant reads folder secrets only (L1012);
  `root` is a reserved folder name (L1015); an injected message carries the
  turn's own sender (L431); an allow-all turn cannot reach compose-internal
  services (L1010); a stray vsock connect no longer fails another turn's boot
  (L1011); runed refuses symlinks a turn plants in its home.
- **Discord catch-up fetches a thread only the bot posted in** (L1019).
- **`fetch_history` no longer claims a cache, and the digest merges its rows**
  (L1020).
- **The packaged mutation checker fails on suspicious, timed-out and crashed
  mutants** (L1021).
- **The onbod tests no longer write groups into the source tree** (L1024).

## [v0.75.42] — 2026-12-06

> arizuko v0.75.42 — a smaller core
>
> Three minimization rounds remove about 1,160 lines of duplicated, forwarding and dead core code and about 1,880 lines of duplicated tests, with no feature lost.
>
> • Smaller core — core production code is 73,920 lines, down from 75,525 since v0.75.38.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- **Minimization rounds 2-4.** One store key builder, one audit-event builder,
  one JSON-RPC envelope pair, one adapter-status function and one agent-socket
  gate replace their copies; routd's store forwarders, dashd's re-declared
  response types, the test-only `store.PutGroup` and `SeedItem`, and unused
  hook and option surfaces are gone. Contract-changing cuts wait as BUGS L1000-L1003.

## [v0.75.41] — 2026-12-05

> arizuko v0.75.41 — the agent is told before its background shells stop, and every group runs a command
>
> An agent that ends its turn with background shells still running gets one notice naming them, saying they stop at the end, and how to wait for them.
>
> • Background shells — one notice before they stop; the agent can wait in the turn or stop them, and a second end stops them.
> • Owed replies — the check that the agent answered runs even while a background shell runs.
> • Groups — the group `agent` setting names the command each turn runs, `ant` by default.
> • Smaller core — 443 lines of duplicated and forwarding code removed, no feature lost.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- **Every group runs a command.** The group `agent` setting names the command
  that runs each turn, `ant` by default; there is no group without one. `0` is
  refused like any other value that is not a name, and the dashboard writes
  `ant` for a blank Agent field.
- **Smaller core.** Minimization round 1 removes 443 lines: one OAuth
  exchange for three providers, test-only store and routd methods, forwarding
  wrappers and an unused resreg hook surface.

### Fixed

- **The turn knows its background shells stop at the end.** A session that
  would end with background shells or Monitors running first sends the agent a
  `<background-tasks>` notice naming each task, how to wait for it (a foreground
  Bash command, then Read its output) and how to stop it (TaskStop). A second
  end stops them.
- **The owed-reply check runs while a background shell runs (L999).** Only a
  running background Agent defers it.

## [v0.75.40] — 2026-12-05

> arizuko v0.75.40 — a turn ends when the agent is done, and stops any leftover shell
>
> A background shell no longer holds the session open: when the turn ends, ant stops the CLI and any shell still running, so no extra turn runs and no tool is refused.
>
> • Turn end — leftover background shells stop with the turn; no extra model turn, no refused tools.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- **A turn ends at idle and stops leftover shells (L998).** ant leaves the SDK
  message loop when the session ends; the SDK closes the CLI and the background
  shell with it. The agent waits for a shell inside its turn, or runs it inside
  an Agent.

## [v0.75.39] — 2026-12-05

> arizuko v0.75.39 — a background shell no longer makes the agent's tools refuse
>
> When an agent ran a background shell or Monitor and its turn ended, the follow-up turn got every tool call refused; now the session stays open until the shell reports.
>
> • Background shells — the claude session stays open while a background shell or Monitor runs, so its notification turn keeps working tools.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- **A background shell's notification turn keeps its tools (L998).** ant ended
  the prompt stream on `idle` while a background shell or Monitor still ran;
  Claude Code then ran the notification turn with its SDK hooks unreachable and
  answered every tool call with its cancel text. `SessionEnd` now counts the
  tasks of the last `background_tasks_changed`.

## [v0.75.38] — 2026-12-05

> arizuko v0.75.38 — a GitLab-style dashboard, and Discord messages survive a restart
>
> The dashboard is a narrow icon rail and flat pages; discd catches up on messages posted while it was down; seven agent-filed problems are fixed.
>
> • Dashboard — a 52 px icon rail on the left, flat pages, one accent colour; a top icon row on a phone.
> • Discord — after a restart, discd fetches up to 100 missed messages per channel and thread, oldest first.
> • Replies — a turn that a merge, a reaction or a CI event starts no longer owes a reply to its origin chat.
> • Skills — oracle runs codex without its sandbox; find keeps a fact whose source the proxy refuses; solve looks names up with /recall-memories.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- **dashd is an icon rail.** The top navigation is a fixed 52 px rail of
  monochrome icons with tooltips; pages are flat, with one accent colour.

### Fixed

- **discd catches up after a restart (L997).** discd keeps the newest accepted
  message id per channel in its own `inbound_cursors` entity and fetches one
  page after it on a new gateway session.
- **An event-verb turn owes no reply (L996).** routd marks a turn addressed
  only for a message or a mention.
- **Agent-filed problems (L991-L995).** The oracle skill passes
  `--dangerously-bypass-approvals-and-sandbox`; the `post` and `quote` tool
  texts name the adapters that take them; find § Stale keeps a fact whose
  source the egress proxy refuses; the company-brain digest treats Discord
  50005 as a gone message; solve uses `/recall-memories`.
- **A direct chat whose folder is gone is not onboarded (L518).**
- **The obsolete product lab script is removed (L501).**
- **BUGS.md** drops about 80 entries that earlier commits had fixed or whose
  premise no longer holds.

## [v0.75.37] — 2026-12-03

> arizuko v0.75.37 — a guest boots in about 1 s, and an assigned pull request gets a review verdict
>
> The guest kernel is cut to what an agent uses, so a turn starts about a third sooner; the agent reviews an assigned pull request to a verdict; a full disk no longer stops a turn.
>
> • Boot — the guest kernel is built from allnoconfig plus one fragment: bzImage 3.8 MB instead of 9.1 MB, boot p50 1050 ms instead of 1591 ms.
> • Review — an assigned pull request or a review request runs `/refine` to convergence, then submits APPROVE or REQUEST_CHANGES.
> • Retry — a turn that fails on a full disk retries with the normal backoff instead of stopping.
> • Skills — `/refine` is the kronael/tools v0.5.23 skill, copied unchanged.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- **A full disk no longer stops a turn.** `retry` classes `ENOSPC` as
  transient, so routd retries the turn with the normal backoff (L989).

### Changed

- **A smaller, faster guest kernel.** `kernel/Dockerfile` runs `allnoconfig`
  with `kernel/arizuko.fragment`; 510 options instead of 1204. Modules, the
  block layer, cgroups, netfilter, namespaces, seccomp, KASLR and CPU
  speculation mitigations are off: the VM is the security boundary.
- **An assigned pull request gets a review verdict.** An assignment or a
  review request runs `/refine` until a fresh audit finds nothing to fix,
  three rounds at most, then submits `APPROVE` or `REQUEST_CHANGES` on the
  audited head. The audit checks correctness, test completeness and
  minimality.
- **`/refine` is the kronael/tools v0.5.23 skill, copied unchanged.** It
  settles the ask and every claim, runs the diff gates, reviews by context
  and loops to convergence.

## [v0.75.36] — 2026-12-02

> arizuko v0.75.36 — a tool that runs out of memory no longer kills the agent
>
> When a tool fills the guest, the kernel kills the tool and the turn continues; two chats of one folder keep their input order.
>
> • Memory — a tool that runs out of memory no longer kills the agent in the middle of a turn: the kernel kills the tool, and the turn continues and reports the failure.
> • Order — two chats of one folder keep their input order.
> • Guest — each guest reports its real peak memory and its memory pressure when it exits.
> • Skills — the agent skills follow kronael/tools v0.5.21, and the core package has 66 skills, down from 89.
> • Skill guard — the skill guard no longer flags the packaged skills.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- **Agent skills follow kronael/tools v0.5.21.** browse, diagrams, humanize
  and tsx are synced; py, rs, ts and software are merged by hand (software
  gains cli, service, data, trader, credits, money and js-perf runbooks);
  fin, merge, sh, writing and 16 more tuned skills take upstream's changes
  that need no host tools.
- **One skill per job.** The core package ships 66 skills, down from 89:
  duplicates go (bash, python, rust, typescript, cli, service, data,
  testing, agent-browser, merge-trivial, dispatch, soul, the four model-tier
  skills, create-eval), and the p5js, ascii-art, ascii-video, manim-video,
  excalidraw and popular-web-designs skills live once, inside `create`,
  whose mode files no longer name tools the agent lacks.
- **solve matches `when_to_use` too.** The skill scan read `description`
  only, so the trigger words of 22 skills never reached it.
- runed adds `psi=1` to the guest command line, and the `guest exited` line
  carries the guest's peak used memory and the `some` and `full` memory
  pressure totals (BUGS `L986`). The QEMU resident set it showed before counts
  the guest page cache.

### Fixed

- A tool that runs out of memory no longer kills the agent's harness (BUGS
  `L985`). guest-init starts the agent at `oom_score_adj` -900 and sets
  `BASH_ENV` to a file that resets each tool's bash to 0, so the kernel kills
  the tool. On sloth/morha 2 of 7 guest OOM kills since 2026-11-30 killed
  `claude` and failed the turn. guest-init changed, so the kernel artifact
  must be rebuilt.
- Two chats of one folder keep their input order (BUGS `L984`). While a
  replay held the folder's topic, a later input of another chat could run
  before an older one.
- The skill guard skips skills on a read-only mount (BUGS `L987`). It flagged
  9 packaged files and failed to quarantine them on every turn; on codex and
  pi it left those skills out of the session.

## [v0.75.35] — 2026-12-01

> arizuko v0.75.35 — a message is accepted with one store write
>
> routd accepts a message faster, a failed run holds no folder, and the core is smaller.
>
> • Accept — a message is accepted with one store write (5–9 ms at the median, down from 37 ms), and a failed run no longer holds a whole folder for an hour.
> • Core — the code is about 1,100 lines smaller, and one turn makes 130 store reads and 17 batches, down from 146 and 18.
> • Refusals — a provider safety refusal ends its turn once and is not retried.
> • Shares — a folder that holds `mcp:*` or `admin` gets a writable world share, and a container capability needs a row that names it.
> • pi — a pi turn no longer fails on an empty Codex login file left in the group's `.codex`.
> • Specs — phases 5, 6 and 7 are closed.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- routd accepts a message with one store write. `POST /v1/messages` checks
  the fields in memory, writes one `inbound` row and answers. The chat's
  worker resolves the reply parent, the thread and a verdict, and appends the
  message in the batch that deletes its `inbound` row. A start and the 30 s
  tick wake every chat that holds an `inbound` row. A burst of 50 messages
  into a chat with a running turn took 37 ms at the median for one accept and
  594 ms at p99; it now takes 5 to 9 ms and 25 ms.
- routd reads due attachment retries on the 30 s tick, and only with media
  on, not on the 2 s poll.
- routd no longer writes `current_tasks.json` and `available_groups.json`
  into the ipc dir; nothing read them.
- A container capability — `egress`, `web:publish` or `gh:write` — needs a row
  that names it. `*`, `admin` and `mcp:*` no longer grant one. Every turn's
  world share is writable: the `share_mount(readonly)` grant is gone, and a
  folder holding `admin` or `mcp:*` (every onboarded world, and six `sloth`
  folders) no longer gets a read-only share (BUGS `L538`).
- routd no longer runs six one-off start migrations (route modes, GitHub
  route topics, the member send grant, GitHub source routes, the chat input
  span, the turn archive). Every instance past v0.75.12 already ran them. An
  instance older than v0.75.12 upgrades through v0.75.33 first.
- One turn costs 130 store reads and 17 batches of 37 items, down from 146
  reads and 18 batches of 56 items: live turns and waiting input are read from
  their own partitions, the run return is one write, a policy read walks the
  route ancestors once, and the folder message count is gone. The usage page
  counts each folder's feed instead, and a folder-scoped search lists the
  folders from the groups.
- The `run_turns` and `message_folder_counts` tables keep their rows, and no
  code reads them.

### Fixed

- A failed run no longer holds its folder (BUGS `L930`). A failed run held the
  folder for the turn's retry, then one hour after the retries ran out; one
  failed Codex run held sloth/morha for an hour on 2026-11-30. Only a provider
  refusal opens turn control now; the turn's own retry schedule and notice
  handle a failed run.
- A Codex safety refusal ("blocked by our safety systems") ends its turn as
  refused and is not retried (BUGS `L982`). It was retried and posted the stop
  notice, 8 times in sloth/morha on 2026-11-30.
- A pi turn no longer fails on the empty `auth.json` runed left in the group's
  `.codex` after `HOST_CODEX_DIR` was removed (BUGS `L983`). runed deletes the
  empty login files when a turn stages no login; a file with content stays.

### Specs

- Phases 5, 6 and 7 are closed: 6/46, 7/26, 7/60 and 7/61 are shipped, and
  7/60 ran a pi turn on a local model with no vendor model call.

## [v0.75.34] — 2026-11-30

> arizuko v0.75.34 — voice notes are transcribed again
>
> A voice note reaches the agent with its text again, and phase 9 has its first three specs.
>
> • Voice — routd sends voice notes to the whisper server's `/inference`, so the agent reads what was said.
> • Specs — 9/60 shared world memory, 9/61 connectors as a resource and 9/62 the whisper package are drafted; 8/A, 8/E and 8/X are retired.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- Voice notes get a transcript again (BUGS `L979`). routd posts the audio to
  the whisper server's `/inference` as a multipart form and sends no model;
  the server loads its own `WHISPER_MODEL`. routd logs each non-200 answer
  with the status and the start of the body. routd no longer reads
  `WHISPER_MODEL`.

## [v0.75.33] — 2026-11-29

> arizuko v0.75.33 — one folder's limit stays in its folder
>
> GitHub deliveries no longer time out, and a provider limit on one folder no longer stops the others.
>
> • Reliability — gitd answers GitHub at once and delivers from its store, so webhooks no longer fail with 502; one folder's spend cap holds only that folder.
> • Operators — the waiting-turns page shows each held turn with a Retry now button, and the grants, tokens and task-run pages load again.
> • Memory — each group's daily and weekly memory jobs also refresh diary summaries, profiles and stale facts.
> • Guests — the default guest size is 2047M, because a guest of exactly 2 GiB never boots.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- Every group keeps its memory on the schedule it already runs (BUGS `L974`),
  with no new task. The daily `/compact-memories episodes day` run also writes
  the `summary:` a diary day file lacks. The weekly `episodes week` run also
  runs `/users sweep`, a profile for each person in the week's transcripts, and
  `/find stale`, which re-verifies at most 10 facts older than 14 days.
- routd serves the acl list over REST, `GET /v1/acl?folder=<folder>`, on the
  handler of `list_acl` (L964). It is operator-only: a root operator token, or
  `service:dashd` with `acl:read`, which authd adds to dashd's scopes.
- The agent's `reply` writes an audit row, as every other recorded tool does.

### Changed

- routd deletes the `model_pauses` entity (`specs/7/61-smaller-orthogonal-core.md`
  §"4. Turn control has one owner for each fact"). A refused turn is a
  `pending_retry` turn with its cause and due time, and `turn_control` holds the
  folders and carries the provider's `reason`. Operators read both at
  `GET /v1/turn_control` (`list_turn_control`, `/dash/turn-control/`) and make
  one row due now with `POST /v1/turn_control/retry` (`retry_turn_control`): a
  deferred turn together with the breaker that holds its folder, or the breaker
  alone. A `model_pauses` table that a live instance already holds stays unread.
- `RUNED_GUEST_MEM` defaults to `2047M`, and runed refuses a guest of exactly
  2048 MiB at start (L975).
- dashd reads every sibling `/v1` through one reader, gives every page one
  skeleton and serves `/dash/me/env` from the secrets handlers; a wire test runs
  its routd readers against routd's own handler.

### Fixed

- A provider refusal that names a future reset holds only the folder of the
  refused turn until the reset; every other folder runs (L958). A refusal with
  no reset still holds every folder. On krons one folder's monthly spend cap had
  held every folder for 11 hours.
- routd logs `admission holds the turn` with the folder, the held folder, the
  reason and `next_probe_at`, once for each chat and breaker episode (L959). A
  held instance wrote no line before.
- The retry notice carries the date when the retry is on another UTC day:
  "Retry 1 at 2026-12-02 13:00:00 UTC" (L960). A time alone read as today.
- routd stores a provider reason only when the retry policy names it, and
  `unknown` for any other string that a guest reports (L961).
- gitd holds each accepted webhook in the store, answers 202 and posts it to
  routd from the store (L969). GitHub cancels a delivery after 10 s and does not
  resend it; in 24 h on sloth GitHub recorded 2628 of 7019 deliveries as 502.
- dashd's grants, tokens and task-run pages decode what routd serves; they
  showed an error banner (L964, L962, L963).
- A task change or an invite revoke from the dashboard names the operator in
  the audit row, not `rest:dashd` or `system` (L965, L966). The "no reply"
  verdict on the status page has its style (L967).
- MCP tool audit rows carry the turn id (L976).

### Removed

- `arizuko model-pauses`, `/v1/model_pauses`, `list_model_pauses`,
  `clear_model_pause` and `/dash/model-pauses/`. The `clear` action deleted a
  row that admission never read, so it released no hold. The `service:dashd`
  scopes are now `turn_control:read` and `turn_control:write`; authd, routd and
  dashd deploy together.

## [v0.75.32] — 2026-11-28

> arizuko v0.75.32 — one deferred turn state
>
> A turn that cannot start yet now waits like any other retry, so the core is smaller and the chat stays quiet.
>
> • Turns — when the run host is full, typing stays on and no failure notice appears; after ten refusals the chat reads "Execution capacity unavailable".
> • Core — `pending_retry` is the only deferred turn state; turns saved by older releases still replay.
> • Docs — eight shipped phase 5–6 specs now live in the docs of the code they describe.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- routd folds `waiting_capacity` into `pending_retry` (spec 9/21): a runed
  `busy` answer saves the input, advances the chat cursor and spends the
  common retry budget. About 240 production lines go. Stored
  `waiting_capacity` rows still decode and replay.
- Specs 5/9, 6/34, 6/45, 6/47, 6/48, 6/49, 6/50 and 6/53 are retired into
  the docs of their owning packages.

### Fixed

- A `busy` answer keeps typing on, sends no notice and leaves turn control
  closed (L956); the tenth one sends the final "Execution capacity
  unavailable" notice (L957).

## [v0.75.31] — 2026-11-26

> arizuko v0.75.31 — phase 6 closed
>
> A folder can register its own child chats, and the agent answers an unknown `@name`.
>
> • Groups — a delegated folder registers the web chat of its child without an operator.
> • Replies — one rule for a message that opens with an `@name`: answer it unless the name is another person the agent knows.
> • Specs — every phase 1–6 spec is shipped, a costed decision, or moved to phase 9; 5/33 waits on one auth sign-off (L538).
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- `register_group` writes the route `platform=<platform> room=<room>`, so a
  folder that holds `mcp:register_group` on its subtree registers a chat whose
  room has a slash, such as the web chat of its child or a Slack channel. A
  `github:` chat or a platform glob that matches it still needs an operator.
- The agent manual holds one rule for a message that opens with an `@name`:
  the agent answers it unless the name is another person it knows. The routing
  reference pointed the other way and now points at that rule.
- anteval: `web-route` asks for a page in the folder's public slot with a
  `public` web route and wants 200; the new `web-route-private` puts an `auth`
  route on such a page and wants the 303 to the login. The earlier prompt named
  a path outside `/pub/`, which answers 302 whatever the route table holds.
- Agent skills no longer tell the agent to reason inside `<think>` tags; the
  manual's delivery contract has no such tag.

### Changed

- Specs 6/45, 6/47 and 6/48 close as costed decisions; 6/54, 6/55, 6/56 and
  6/59 move to phase 9. Specs 5/9 and 6/34 are shipped.

## [v0.75.30] — 2026-11-26

> arizuko v0.75.30 — the agent pushes as it works
>
> The agent pushes its commits to the pull request branch before each progress reply and before a turn ends.
>
> • GitHub — work no longer waits in the agent's clone; every progress reply has its commits on the branch.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- The agent manual says to push to the pull request's branch before posting
  progress and before the turn ends; a repository rule against `git push`
  does not apply to a change the user asked for.
- Docs: the retries page names exit 78 as the only terminal exit and topic
  admission per folder and topic; runed, egress and comment text match the
  code (routd resolves credentials; each turn's proxy sits on its tap pair).

## [v0.75.29] — 2026-11-25

> arizuko v0.75.29 — no caches, a lighter guest, and fewer moving parts
>
> Search and config now read the store directly, the guest keeps its scratch on disk, and dead code is gone.
>
> • Memory — routd keeps no message index; search reads the store, so a large instance saves about 0.8 GB.
> • Guest — /tmp lives on disk per turn, /dev/shm is capped, and unused steering code is removed.
> • Logs — audit_log keeps 90 days, and unchanged channel registrations are no longer written.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- `find_messages` and `GET /v1/messages/find` read the store for each search
  and keep no index (spec `8/42` §8). A search is a bounded scan, newest first:
  one call reads at most 20,000 messages and answers `searched_to` and
  `complete`; a new optional `before` continues an incomplete search. Hits come
  newest first and carry no `rank`; the MCP answer carries no `source`. An
  empty `scope` is the folder of the caller on both surfaces, and a message
  with no `routed_to` is found only with its chat as scope. Each surface
  confines the scope before the search, so `limit` counts hits the caller can
  read: a filter after the search could answer an empty list while the
  caller's own matches lay below `limit` foreign ones.
- authd reads its signing keys from the store for each mint, each
  verification and each `/v1/keys` answer, and holds no key in memory. A
  rotation that another process wrote applies to the next token, and a retired
  key stops serving when its window ends: both waited for a restart before.
  `/v1/keys` answers 503 while the store does not answer.
- routd records `channel.register` in `audit_log` when a registration is new or
  changes the URL, the prefixes, the capabilities, the principal or the
  address. An adapter's three-minute heartbeat registers the same values and
  writes no event: on sloth that heartbeat was 359,291 of the 414,506 events of
  routd's log, 2,415 each day.
- `audit_log` keeps 90 days. routd, authd, onbod and runed each delete the
  older events of their own log at start and then once a day. It is the one
  table that expires; messages and every other log stay without limit.

- `anteval/backends/backends.toml` holds one case per backend for the group
  harness document (`anteval run --cases backends`).
- The `codex` grant and the conversion of flat `model` and `effort` settings
  left the trip manifest, the oracle skill, the upgrade procedure and the CLI
  reference. No code reads either.
- Post-deploy gate 5 holds the command of the run that creates and removes its
  instance (`.claude/skills/eval/gates.md`).

### Removed

- routd's in-memory BM25 message index, its boot walk, the `index_warming`
  refusal and the feed beside each message write. On sloth the index held
  473 MB of heap for 320,798 messages and took 56 s of boot work.
- `objstore.Snapshot`, the copy of a table that proxyd, dashd and googd kept
  between two reads. proxyd reads `proxyd_routes` for each request and
  `web_routes` for each `/pub/*` request, dashd reads the route table and the
  task list for each page, and googd reads the Drive bindings on each poll
  tick. Each read is `objstore.ReadConsistent`, so a held replace still
  answers 503. A read costs two marker reads and one table read, where the
  copy cost one marker read.
- `chanlib.URLCache`, the 4,096-entry LRU in front of `file_urls` in discd and
  slakd. The `/files/<id>` proxy reads `file_urls` for each download, so an id
  resolves while the store holds it and no longer.

- The mid-turn steer chain, which no code called: `Turn.RegisterSteer`,
  `Manager.SetSteer`, `RunOutcome.steered`, the `steer` and `steer_ack` frames
  on `ctl`, the `/run/ipc/input` dir, its `_close` sentinel and the second
  turn in one ant process. A message that arrives during a turn waits for the
  next turn, as it did. The guest-init change needs a kernel rebuild.

### Fixed

- A Claude turn gets `TaskCreate`, `TaskUpdate`, `TaskList` and `TaskGet`
  again: the session sets `CLAUDE_CODE_ENABLE_TODO_TOOLS`, which Claude Code
  requires for a model outside its own list. Without it no Claude turn could
  show a checklist (L935). The `reply` and `send` tool texts name the native
  checklist. Needs a new agent image.

- runed gives the `.codex` directory of a new group and the `share` directory
  of its world to the agent uid. A group made on the VM substrate had both as
  root, so its first Codex turn failed on `hooks.json` (`runed/mounts.go`).
- runed gives the directories it stages inside a group home to the agent uid.
  `~/.claude/skills` of a new group was root-owned, and the agent could add no
  skill (`runed/vmtree.go`).
- The anteval catalog loads only cases the runner can expand, `web-route`
  requires the tool that exists, and a case puts a host on the eval allowlist
  with `requires = ["egress:<host>"]`.
- `anteval run` starts a run that installs no gateway on a host without the
  gateway images, and reads the operator's checkout under `sudo`.
- `anteval run` ends a failed `create` without a failed removal.
- An anteval check that names no `chat` reads the chat of the run. Every
  product suite omits the field, and each case failed on HTTP 400.

## [v0.75.28] — 2026-11-24

> arizuko v0.75.28 — a turn gives back the memory it no longer uses
>
> The guest drops its page cache every 30 seconds, so the host gets that memory back during a long turn.
>
> • Memory — the guest drops its page cache during a turn and logs its memory at exit.
> • Tasks — schedule_task names the folder that owns the task.
> • Digest — a failed post keeps the digest state, so no update is lost.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- guest-init writes `vm/drop_caches` every 30 s during a turn and logs
  MemTotal, MemFree, Cached, Shmem, AnonPages and SReclaimable at turn exit.
- `peakGuestKiB` is documented as counting each guest page once.

### Fixed

- `schedule_task` answers with the owner folder (L932); `network_allow` says a
  rule applies from the next turn (L933); a failed digest `post_blocks` apply
  keeps the state (L934).

## [v0.75.27] — 2026-11-24

> arizuko v0.75.27 — two pull requests of one repo run at once
>
> A folder now runs one turn per topic, so a second pull request no longer waits for the first.
>
> • Turns — two topics of one folder run at the same time, inside the agent limit.
> • GitHub — a pull request assigned to the agent gets review, refine, fix, verify, release and merge in one routine.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- The `pr-assigned` skill gives the agent one routine for a GitHub pull request
  that is assigned to it: adversarial review, refine, fix, verify, release,
  merge, one reply. A review request asks for the review only.

### Changed

- One folder runs one turn per topic, not one turn: two PR topics of a repo
  folder run at once inside `MAX_CONCURRENT_AGENTS`. routd and runed both admit
  by (folder, topic); a hold still takes the whole folder. Each turn binds its
  MCP socket and stages its credentials in `ipc/<folder>/t-<hash>/`, and
  `POST /v1/runs/stop` takes an optional `turn_id`. The agent manual tells a
  topic to change a repository in its own git worktree and to append to the
  diary and notes (L920).

## [v0.75.26] — 2026-11-23

> arizuko v0.75.26 — one failure no longer stops the whole instance
>
> A failed turn now holds only its own folder, and the store reads one page at a time.
>
> • Turns — a failed run pauses only its folder for 30 seconds, not every folder for an hour, and the pause cannot deadlock.
> • Store — every query names a page and point reads use GetItem, so the store no longer loads whole partitions.
> • Network — a guest started while three others ran could get no path to its proxy; each guest's firewall rules now sit in their own chain.
> • pi — a failed model call is retried three times; a new topic keeps its parent's history.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- The turn breaker holds only the failed turn's folder; a provider refusal
  still holds all; a first failure holds 30 s; the probe no longer waits for
  one named turn, which could deadlock (L826).
- Every store query names a page of at most 1,000 items, and an exact-key read
  is a `GetItem`.
- runed puts each tap's rules in a chain named after the tap and removes it by
  name; iptables could not find an older guest's port-matched rules once three
  guests ran, so a reused tap dropped its proxy traffic (`fetch failed`).
- pi retries a failed model call 3 times; a pi topic fork copies the parent
  session (L913).
- Delivery verbs refuse a `<status>` block (L760); a malformed observe window
  is an error (L904); dashd accepts an RFC 3339 one-shot (L485); whapd answers
  200 when stale (L484); hold e2e tests read the gate's answer (L790).

## [v0.75.25] — 2026-11-23

> arizuko v0.75.25 — an agent does what it is told and finishes
>
> An instruction that names an action is its approval, so "fix then merge" now ends merged.
>
> • Agent — an instruction that names an action approves it; the agent no longer asks again or adds its own gates.
> • GitHub — replies are a few lines; no report file lands as a PR comment.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- The agent manual treats an instruction that names an action as its approval,
  adds no gate the instruction did not set, never bypasses branch protection,
  and builds a requested change instead of proposing it (L921).
- On GitHub the agent replies in a few lines and sends a report file only when
  asked (L922).

## [v0.75.24] — 2026-11-23

> arizuko v0.75.24 — git works in the agent's shell again
>
> The agent's shell had no HOME in the VM guest, so git ignored its GitHub login.
>
> • Agent shell — `git fetch` and `git push` use the granted GitHub token again.
> • Discord — a turn's first status shows in the chat instead of failing to start an untitled thread.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- The agent image declares `HOME=/home/node`. The VM guest gets no runtime
  HOME, so git never read `~/.gitconfig` and its `gh` credential helper (L919).
- A turn status never starts a new thread on a channel whose threads need a
  title (`thread_title` capability, declared by `discd`); it goes to the chat
  (L918).

## [v0.75.23] — 2026-11-23

> arizuko v0.75.23 — the second refine pass completes
>
> The last three areas of the second refine pass ship: the runtime, the operator tools and web surfaces, and the channel adapters.
>
> • Runtime — a stopped turn kills its whole CLI process group, and a failed turn submission is reported instead of dropped.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- Round 2 of the refine pass in runed, container, ant, kernel, egress, compose,
  obs, the CLI, dashd, webd, onbod, theme and the channel adapters: 47 fixes and
  deletions. A stopped turn signals its CLI's whole process group; a failed
  `submit_turn` is reported; an approved caller who already holds a world can no
  longer create a second first world.

## [v0.75.22] — 2026-11-22

> arizuko v0.75.22 — long work checkpoints and continues
>
> A long turn no longer loses its work at the time limit: the agent posts where it stands, and the platform continues in the same session.
>
> • Checkpoint — at 20 minutes the agent posts a progress summary and ends the turn; a continuation resumes the same session behind waiting chats.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- The run ceiling `RUNED_RUN_TIMEOUT` defaults to 40m. At half of it ant asks
  the agent to post a short progress summary to the source chat and end the
  turn; a turn that ignores the note stops at the ceiling. In both cases routd
  queues one continuation in the same chat, topic and session, behind other
  waiting work. After eight continuations with no new message from a person,
  routd stops and says so in the chat.

### Fixed

- Round 2 of the refine pass: further fixes and deletions in routd, router,
  store, objstore, ipc, resreg, chanreg, auth, authd, proxyd and mcpfw.

## [v0.75.21] — 2026-11-22

> arizuko v0.75.21 — a full refine pass: 73 fixes, less code
>
> Six audits read every daemon and library; their confirmed findings shipped as fixes and deletions, and busy GitHub chats no longer lose messages.
>
> • Ingest — a burst of messages on one chat no longer fails with `store_error`.
> • Access — a folder-scoped token can no longer read the instance-wide activity and session feeds.
> • Errors — a failed secret read, logout revocation or upstream call now fails loudly instead of falling back.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- routd serialises appends per chat, so concurrent ingests on one chat no longer
  exhaust the chat row's retries (BUGS `L915`).
- A deferred turn that waits for older input no longer logs an error every
  minute (BUGS `L916`).
- The aggregate activity, session and volume reads refuse a folder-scoped
  caller.
- A connector's user-secret read error is returned, not replaced by the folder's
  credential; logout answers an error when the refresh family is not revoked;
  an expired parent token can no longer be downscoped.
- `arizuko apply` validates every row before its first write, so an invalid
  manifest no longer leaves its scope part-written.
- Further fixes across routd, store, ipc, resreg, proxyd, authd, runed, ant,
  dashd, webd, onbod, the CLI and the channel adapters: decoded connector results
  redact secrets, MCP keeps empty strings and tool metadata, sockets close on
  cancel, history queries are encoded, TTS writes use distinct files, and the
  video-transcription switch controls video.

### Changed

- Dead code, test-only wrappers in production files, duplicate models and
  narration comments are removed.
- 25 findings that would change a contract or schema wait for sign-off
  (BUGS `L917`).

## [v0.75.20] — 2026-11-21

> arizuko v0.75.20 — webhooks survive a burst, every shell is logged in
>
> gitd no longer loses GitHub webhooks when many arrive at once, and an agent can call `claude` and `codex` from its shell in every harness.
>
> • Webhooks — a burst of GitHub events no longer answers 502 and loses events.
> • Logins — `claude` and `codex` work from the agent's shell on codex and pi turns; `codex` also on claude turns.
> • Discord — a `title` on a message into an existing thread renames it; system notices are not stored as messages.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- gitd lost GitHub webhooks in a burst: every retained inbound message raced
  one shared count row and gave up after 8 lost races. The count is gone;
  `/health` counts the held rows.
- discd stored Discord system notices, such as a thread rename, as messages. A
  notice then became the default reply target and Discord refused the reply.
- routd logs the store error behind a failed ingest.

### Changed

- Every harness shell inherits the turn's model credentials, so `claude` and
  `codex` run logged in from Bash on codex and pi turns, and `codex` on claude
  turns. Claude Code deletes its own token from its environment, so `claude`
  in the shell of a claude turn is not logged in (BUGS `L914`). With a model
  gateway, the raw credentials still stay out of the guest.
- A `title` on a message into an existing Discord thread renames the thread.
- The agent keeps code and Markdown lines at 80 columns, with 100 as the hard
  ceiling (`software/code.md`). A PR body or GitHub comment keeps one line per
  paragraph, because GitHub shows each newline as a line break.

## [v0.75.19] — 2026-11-21

> arizuko v0.75.19 — the agent names its Discord threads
>
> A Discord thread the bot starts takes the title the agent chose, not the first words of the reply.
>
> • Discord threads — `reply`, `send`, `send_file` and `send_voice` take `title`; a new thread without one is refused, and the agent sends again with a title.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- discd names a new thread from the explicit `title` of the delivery tool, with
  🤖 in front and at most 100 characters. Without `title`, discd reuses an
  existing thread at the root message or refuses with a permanent error and
  posts nothing. A progress status never starts a thread.
- The outbound row keeps `title` beside its thread placement, so a retry
  starts the thread with the same title.

## [v0.75.18] — 2026-11-20

> arizuko v0.75.18 — one key per GitHub and Gmail account
>
> gitd's token is the only GitHub token a shell gets, emaid keeps a Gmail login alive, and a spend limit no longer blocks a turn before it starts.
>
> • Credentials — a granted `GITHUB_TOKEN` is gitd's `.env` value; emaid renews its Gmail token at each login.
> • Budgets — the gateway refuses at the limit and the turn ends with status `budget` and one notice.
> • pi — a Codex token pi refreshes during a turn is saved back to the operator's login.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- The Google connector template declares `read_sheet_range`, a read of a sheet
  range through googd. A REST connector refuses a path value that contains
  `/`, `?`, `#`, `%` or `..`.
- An anteval case can name its group's harness.

### Changed

- routd no longer refuses a turn before spawn for budget; the model gateway
  refuses at the limit, and the turn ends with status `budget` and a notice.
- A Codex login that pi or codex refreshes during a turn is written back to the
  operator's file with its owner and mode.
- dashd edits a group's harness as backend, model and effort fields; a malformed
  settings document fails the write.
- pi: one status block per turn reaches the chassis, a gateway budget refusal
  ends as `budget`, and `models.json` providers work under the model gateway.
- Skill frontmatter accepts CRLF line ends and a BOM.
- The daemon image no longer carries the sqlite packages.
- A granted `GITHUB_TOKEN` is only gitd's `.env` token; a user or folder row of
  that name no longer reaches the shell. `store.SharedShellKeys` names such keys.
- emaid signs in to Gmail with `EMAIL_REFRESH_TOKEN` and the surrogate Google
  client (`SURROGATE_GOOGLE_CLIENT_ID/SECRET`), renewing the access token at each
  login. `EMAIL_ACCESS_TOKEN`, which expired after an hour, is removed.

## [v0.75.17] — 2026-11-19

> arizuko v0.75.17 — one GitHub token for gitd and `gh`
>
> The GitHub token in `.env` now serves both gitd and an agent's `gh`, so one rotation reaches both.
>
> • GitHub — a `shell:env:GITHUB_TOKEN` grant gives `gh` gitd's token; no folder copy can go stale.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- routd reads `GITHUB_TOKEN`, the token gitd uses. A `shell:env:GITHUB_TOKEN`
  grant resolves the caller's own row, then the folder's row, then that instance
  token, so `gh` in the shell and gitd's replies use one value.

## [v0.75.16] — 2026-11-16

> arizuko v0.75.16 — work follows state changes
>
> Writers schedule the next step, so idle checks stop reading unrelated history.
>
> • Delivery and admission — retries, pairing and queued greetings keep durable deadlines and acknowledgements.
> • Store load — due keys replace task, turn, adapter and spawn scans; unchanged dashboards and proxy routes reuse verified snapshots.
> • Recovery — migrations preserve existing rows, and guards keep concurrent transitions from losing work.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- One retry rule for every owner (`retry/policy.json`): 30 s doubling to one
  hour, ten failures. A turn now retries up to ten times instead of three.
  `MAX_TURN_RETRY` and `MAX_OUTBOUND_RETRY` no longer apply; routd logs an error
  when either is set.
- L834–L853: task, turn, delivery, onboarding, adapter and spawn writers maintain
  their work keys atomically. Startup backfills existing rows once behind retained
  migration markers. Due checks read due work; backlog health reads one counter.
- Proxy and dashboard snapshots verify owner versions on every use. Missing,
  held or unreadable markers fail closed. Authorization reads current indexed
  wildcard policy after its backfill completes.
- L854–L855: onboarding uses its durable delivery queue without an unused HTTP
  credential. Token `send --wait` shares the replaying SSE stream with `--stream`;
  a long turn no longer expires at the POST client's thirty-second deadline.

- L901: routd no longer refuses a turn before the spawn on a spent cap. Before the
  key mint it moves the gateway's team and user caps onto the operator's, and the
  model gateway refuses the model call. ant ends that turn with `submit_turn`
  status `budget`, and routd publishes "Budget reached for today. Automatic
  retries stopped." once, with no retry, no instance breaker and no model pause.
  A spent folder still boots a guest for each message.
- L902: the borrowed Codex login survives a token refresh. runed stages `auth.json`
  as a writable copy, and when the turn ends a newer, usable copy replaces
  `HOST_CODEX_DIR/auth.json` atomically; ant saves the token pi refreshes into the
  staged file. Operator action: compose binds `HOST_CODEX_DIR` read-write into
  runed, so that directory must be writable by runed. A turn that holds the login
  can replace it with another usable login.
- The dashboard's group settings page edits the harness as backend, model and
  effort fields, with a "Use instance defaults" control. It writes to the store as
  the operator.
- L906: pi accepts a `models.json` provider whose `baseUrl` is the model gateway or
  a path under it, and refuses any other by name.
- L905: compose passes `SHEETS_API_URL` to googd.
- L908: the skill guard and the skill scan accept `SKILL.md` frontmatter with CRLF
  line ends or a byte order mark.
- L909: pi hands each completed `<status>` block to the chassis once.

### Added

- anteval: a case may set `harness`, the group's harness document as JSON text. The
  runner writes it through the groups update before the case's first turn and
  clears it after its turns. A run with a codex harness case needs `HOST_CODEX_DIR`
  and allows the Codex hosts, and the eval bearer gains `routes:write:own_group`
  only for a run with such a case.
- `template/connectors/google.toml`: a Google Sheets connector over googd's
  passthrough with one tool, `read_sheet_range`. Resolving and reopening a comment
  thread are not declared (L910).
- The `learning-assistant` package: an agent that answers from the pages it has
  published, researches what they do not cover and keeps the site in order. The
  `knowledge-site` skill holds the page contract, the page components, the
  linter `site_lint.py` with six rules and `catalogue.py`, which writes the
  archive page. The `research` skill answers with the page URL and its sources,
  tags each claim `[V]`, `[I]` or `[U]` and refreshes a page on a schedule. The
  package also ships a persona, four eval cases and the product pages.
- Agents draw every image for a phone column 360 px wide: portrait or square,
  labels of 12 px or more, and a check at 360 px before the image goes out.
  Landscape A3 drawings at 2480×1753 px showed labels 2-3 px high on a phone.
  The rule is in `ant/CLAUDE.md` § Images are read on a phone, and the `tufte`
  and `create` skills point at it.

## [v0.75.15] — 2026-11-14

> arizuko v0.75.15 — a slow file download no longer loses the file
>
> A file whose download fails for a moment now waits and is fetched again; merges to a repository's default branch arrive with verb merge.
>
> • Files — a transient download failure retries for up to 30 minutes instead of asking the user to send the file again.
> • GitHub — a route on `verb=merge` sends merges to master to a group.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- gitd delivers a push to the repository's default branch with verb `merge`, so
  a route `verb=merge` sends merges to master to a group that writes changelogs.
  Every other push keeps verb `push`; the message text is unchanged.

### Fixed

- L833: one slow attachment download lost the file. routd gave it the TTS
  client's 30 s for headers and body together, then told the agent "the file
  could not be fetched", and the agent asked the user to send it again (krons,
  a 4.5 MB PDF in rhias/nemo, 2026-11-13, during a Telegram Bot API slowdown).
  routd now downloads with its own client, a header timeout and a body deadline
  scaled to the size; a transient failure defers the turn and fetches again,
  for up to 30 minutes from the message. teled times only the headers of each
  Telegram file call, keeps a getFile 4xx as a 4xx, and logs each failed step
  with its time.

## [v0.75.14] — 2026-11-13

> arizuko v0.75.14 — finished turns move to an archive, and less code
>
> routd keeps finished turns in an archive table, so its periodic reads touch only live turns; about 1,300 lines of unused code are gone.
>
> • Store load — the 30 s pass reads only live turns, and a wake reads none.
> • Archive — every finished turn stays, in `turn_archive`.
> • Sources — every skill uses one rule for checking and citing claims.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- L829: onbod read its whole onboarding table three times every 10 s; it reads
  it once per tick.
- L830: a web chat view read one turn per past status row; it reads only turns
  with a live status.

- L832: the personal, pm, strategy and reality products tell the agent that
  only `/find` writes `facts/`. Decisions go to the diary and preferences to
  user memory. The pm board is `workspace/tasks.md`, the reality threads are
  in `workspace/threads/` and the strategy briefings are in `reports/`.
- L823: every 30 s pass and every wake read the whole `turn_context`
  partition (krons 5,713 rows, sloth 6,688, never pruned). A finished turn now
  moves to `turn_archive` in the write that finishes it, and startup moves the
  existing finished rows once; the passes read only live turns, a wake reads
  none, and a run's chats are keyed by run in `run_turns`.

### Changed

- `ant/CLAUDE.md` § Rigor states once how to check a claim, what counts as
  a source and how to cite it; skills point to it. Reviews run before a reply
  is sent.
- Test-fixture importers moved out of production packages; unused functions
  are deleted.

### Removed

- Proactive interjection: the scan, the `PROACTIVE_*` settings, the
  `/dash/proactive/` page and `chat_proactive` writes. No instance enabled it.
- The pre-breaker `held` turn state, the legacy retry migration and model-pause
  probe ids. krons and sloth held none (BUGS L823).

### Deploy steps

Ship the image and restart. At its first start routd moves every finished
turn to `turn_archive` once (krons about 5,700 rows, sloth about 6,700).
Re-running `/find` on hand-written facts in the four products is an operator
action (BUGS L832).

## [v0.75.13] — 2026-11-13

> arizuko v0.75.13 — a model refusal fails one turn, not the instance
>
> A provider safety refusal now fails only its own turn with a refusal notice; it no longer closes the instance for an hour.
>
> • Refusals — the user sees "The model refused this request"; the instance keeps running.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- L831: a Claude safety refusal (`stop_reason: refusal`) made ant exit 1, so
  routd counted a crash and opened the instance breaker for an hour (krons,
  rhias/nemo on Fable 5.2: 5 times on 2026-11-12/13). ant now submits the turn
  as `refused`; routd fails that turn with a refusal notice, no retry, and the
  breaker stays closed.

### Deploy steps

Ship the image and restart.

## [v0.75.12] — 2026-11-13

> arizuko v0.75.12 — a dispatch no longer reads every chat
>
> A folder's older input from another chat still runs first, but each dispatch now reads one chats partition instead of every chat.
>
> • Dispatch — keeping a folder's input in order costs one read, not one per chat.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- L827: each dispatch read every chat (krons: 155 chats, about 465 reads plus
  155 whole `turn_context` reads) to run a folder's older input first. Each
  chat item now carries `input_first` and `input_last`; one `chats` read finds
  the chats that may hold older input. A one-time migration seeds the
  attributes for input already waiting.

### Deploy steps

Ship the image and restart. The migration runs once at routd start.

## [v0.75.11] — 2026-11-13

> arizuko v0.75.11 — a refused chat runs when the breaker admits again
>
> After the breaker opened, krons answered nothing until the next message in each chat; it now runs those chats when the breaker admits again, and pi can use the lent Codex login in a guest.
>
> • Breaker — a chat the instance breaker refused runs when the breaker admits again.
> • Store load — filtered reads no longer fetch one item per request, and old turns stop re-publishing status every 30 s.
> • pi — the lent Codex login is read-only inside the guest, so pi accepts it.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- L824: a chat the instance breaker refused was never woken again after
  v0.75.10 removed the 2 s poll; the 30 s tick now wakes it once the breaker
  admits.
- L825: 32 legacy turns on krons owed a "cleared" status that could never be
  acknowledged, so each 30 s pass re-read the whole `turn_context`; the store
  driver also sent a filtered read's limit as the page size, one item per
  request.
- L828: guest-init bound read-only files without remounting them read-only, so
  ant's pi refused the lent Codex login in a QEMU guest.

### Deploy steps

`guest-init` is in the initrd, so build the kernel for each instance
(`make kernel DATA_DIR=<instance data dir>`), set `RUNED_KERNEL_DIR` to the new
directory, run `arizuko generate` and restart.

## [v0.75.10] — 2026-11-12

> arizuko v0.75.10 — routd stops polling the store, and usage per turn
>
> routd no longer reads every chat every two seconds, which overloaded the shared store; each turn now records what it used.
>
> • Store load — writers wake their chat directly; an idle tick reads no chat.
> • Usage — `arizuko usage` sums each turn's tokens and cost per folder or day.
> • Scheduled tasks — a task re-fired after a restart no longer sends its prompt twice.
> • Docs — ARCHITECTURE.md and every daemon README describe the code as it is.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- L821: routd read every chat from the store every 2 s (krons: 155 chats, 471
  store calls per tick; sloth: 376 chats, 1,134), which saturated the shared
  store. Every writer now wakes its chat; one sweep at startup re-feeds unread
  rows; turn recovery runs every 30 s. `arizuko send` posts to routd's
  `POST /v1/messages`.
- L819: a scheduled task re-fired after a restart wrote its prompt twice.
- L808, L809: a resumed Claude session reported session totals as the turn's
  usage, and a nudged round's usage was dropped.
- A group handler that is invalid, missing or not executable ends the turn with
  the terminal exit 78 instead of a retry.

### Added

- Per-turn usage on the turn's `turn_results` item for Claude, Codex and pi:
  tokens per model, cost, and Codex credits. Readers: the
  `agent self-reported model usage` log line, the operator resource
  `turn_usage`, and `arizuko usage [-i] [--since] [--by folder|day]`.
- `make pi-smoke` in `ant/` runs the installed pi bridge against a scripted
  provider.

### Changed

- `ARCHITECTURE.md` and every daemon `README.md` were checked against the code
  and rewritten.

### Deploy steps

Ship the image and restart. On sloth, gitd re-delivers its held inbound once
routd answers; watch `extenddb.service` CPU while it drains.

## [v0.75.9] — 2026-11-11

> arizuko v0.75.9 — packages come from GitHub
>
> An instance installs a product from GitHub at a tag instead of from a checkout every instance on the host shares.
>
> • Packages — `github.com/<owner>/<repo>/<dir>@<ref>` installs a product at that tag; `catalog:` is gone.
> • Services — the adapters ship inside the `arizuko` binary and install by name, e.g. `package add gitd`.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- A package source no longer reads the checkout every instance on a host
  shares (BUGS `L818`). The forms are:
  `github.com/<owner>/<repo>[/<dir>][@<ref>]`, fetched shallow at the ref with
  `<dir>` as the package root and the commit as the revision, for example
  `github.com/kronael/arizuko/packages/macrohype@v0.75.8`; an absolute path; a
  `.tgz`; and the bare name of a service package this release ships
  (`teled`, `gitd`, `litellm`), which the `arizuko` binary now carries.
  `catalog:<name>`, relative paths and `git+`/`git@`/other git URLs are
  refused. `create -p` and `group add -p` take a source; `create -p` prints the
  `package add -g main <source>` that selects the product, and routd's first
  boot no longer selects it.
- Installed service fragments are files that `package sync` writes; generate
  no longer links them into `HOST_APP_DIR/template/services` (closes BUGS
  `L202`). A template fix reaches an instance at the next `package sync` with
  a binary built from it. The image no longer carries
  `/opt/arizuko/template/services`.

### Deploy steps

Every `package` verb of this release refuses a `catalog:` row, and generate
refuses a service fragment that has no installed `arizuko.yml`. Build this
release next to the running binary, and migrate each instance before its next
restart:

1. With the running v0.75.8 binary, adopt every `services/<name>.yml` that is a
   link into the checkout and has no `installed_packages` row:
   `arizuko package add -f -i INST catalog:NAME`.
2. With the v0.75.8 binary, withdraw every row whose source is `catalog:NAME`
   (`arizuko get -i INST installed_packages` lists them):
   `arizuko package rm -i INST [-g FOLDER] NAME`.
3. With this release, select each again: a service by its bare name,
   `arizuko package add -i INST [-g FOLDER] NAME`; a product from GitHub,
   `arizuko package add -i INST -g FOLDER github.com/kronael/arizuko/packages/NAME@v0.75.8`.
   A package moves to the end of the order.
4. Restart the instance. A row whose source is an absolute path needs nothing.

## [v0.75.8] — 2026-11-10

> arizuko v0.75.8 — macrohype, product packages and faster recovery
>
> Products are packages in one catalog, macrohype joins them, and a restart no longer waits minutes on old turn status.
>
> • macrohype — a daily price and attention monitor for a watchlist that posts only when a phase changes.
> • Packages — every product is `catalog:<name>` from `packages/`.
> • Recovery — routd no longer reads every chat to clean up a retried turn's status.
> • Grants — `group ungrant` removes any stored row, and the skills state when a group send needs a grant.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- Product package `macrohype` (`catalog:macrohype`): a daily market attention
  monitor for a group. One stdlib script scores the Bybit daily close and the
  English Wikipedia page views of each watchlist asset against their own last
  `window` days and prints one line when an asset enters `move`, `chatter` or
  `hype`; every other run prints nothing. A closed day on disk is never
  fetched again. `packages/macrohype/tests` proves the alert and silence rules
  offline, `eval/macrohype.toml` holds the agent cases, and the product pages
  are `products/macrohype/`.

### Fixed

- routd recorded which chats a turn's status reached by reading every chat
  partition of the instance; on sloth that held startup recovery and status
  publishing for minutes. The turn row now lists those chats.
- A legacy turn that cannot be resumed closes without a status cleanup.
- L812, L813: `self/mcp.md` and `recall-messages` say a send to another group
  needs an `mcp:send` grant on it, and the agent tells the user instead of
  trying a refused send.
- L814: `arizuko group ungrant` removes a stored row whose action is outside
  the grant vocabulary.
- L815: the prettier pre-commit hook uses the system node, and `packages/` is
  outside prettier like `ant/`.
- L817: the store policy tests skip unless an enforcing store endpoint is named.

### Changed

- Product packages live in `packages/<name>` at the repository root, and
  `ant/examples/` is gone. `catalog:<name>` resolves a product there under the
  same name; a name that is also a service package in `template/services`
  stays an error. `arizuko create -p` and `arizuko group add -p` record the
  source `packages/<name>`.

### Deploy steps

An `installed_packages` row whose source is a path under `ant/examples/` names
a directory that no longer exists, and every `arizuko package` verb on that
instance stops at `Failed: read <source>`. Select the product from the catalog
before the first package operation on this release:

```sh
arizuko package rm -g FOLDER NAME && arizuko package add -g FOLDER catalog:NAME
```

`TestMovedPathSourceIsRepairedFromTheCatalog` covers both the refusal and the
repair.

## [v0.75.7] — 2026-11-10

> arizuko v0.75.7 — old saved turns close once
>
> v0.75.6 tried to close old saved turns but could not store the close, so it retried them on every poll.
>
> • Recovery — an old turn without an attempt id now closes once and stays closed.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- L811 follow-up: closing a legacy turn required an `attempt_id` that rows from
  before durable deferral never carry, so the close was refused and logged on
  every poll (krons: 33 turns). The completion guard treats an empty attempt as
  absent; `TestFinishTurnStatusClosesLegacyRowWithoutAttempt` covers it.

### Deploy steps

Ship the daemon image and restart.

## [v0.75.6] — 2026-11-10

> arizuko v0.75.6 — routd starts on upgraded instances
>
> v0.75.5's router stopped at startup on instances whose env files only root can read, and one old saved turn could block recovery of all others.
>
> • Startup — routd reads its own environment and never the operator's store credential.
> • Recovery — an old turn that cannot be resumed is closed, and recovery continues with the rest.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- L810: routd loaded `env/operator.env` at startup through the host CLI loader,
  so it took the operator's store credential and exited when `.env` is
  `root:root 600`. Daemons now load configuration from their compose
  environment only; `TestOnlyTheCLILoadsTheOperatorEnv` guards it.
- L811: one legacy pending turn without a resumable input stopped startup
  recovery for every chat and repeated its error on each poll. Such a turn is
  closed as failed with one WARN, and migration continues.

### Deploy steps

Ship the daemon image and restart. Guest rootfs and kernel are unchanged from
v0.75.5.

## [v0.75.5] — 2026-11-09

> arizuko v0.75.5 — retries you can see, group models and saved messages
>
> A failed turn keeps your message, retries on a schedule and shows one status line that it edits; groups select their models; GitHub Apps and Google Drive support replies.
>
> • Retries — a failed turn shows one status line, retries three times and deletes the line when it succeeds.
> • Provider limits — the instance pauses new turns, saves your messages and retries after the provider's reset.
> • Group messages — one group can ask another once; a second hop is refused, so groups cannot loop.
> • Group models — each group selects its backend, model and effort through harness settings.
> • GitHub Apps — replies and repository tools use tokens limited to the turn's repository.
> • Google Drive — bound documents receive comment replies and report their connection state.
> • Progress — native checklists reach chat and web clients, including after reconnection.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Features

- A failed turn keeps its input and retries three times: 30 s, 2 min and 5 min
  for chat, 15, 45 and 180 min for a scheduled task. The retry waits as a saved
  `turn_context` row and releases the chat cursor, so new messages keep flowing.
  `MAX_TURN_RETRY` lowers the budget and is capped at 3 (specs/5/12-turn-retry.md).
- One status message per turn and chat names a short cause and the retry time,
  is edited as the retry runs, is deleted on success and is edited to the final
  cause on exhaustion. No error prose, path or stderr reaches the chat.
  Email gets the first and the final post only.
- A failed execution opens one instance breaker: no new agent launches until
  the failed turn's retry, the probe, runs without failure. After the probe turn
  exhausts its retries the breaker stays open one hour.
- Provider spend limits, rate limits, authentication refusals and outages open
  the same breaker for the whole instance. The refused turn retries no earlier
  than the provider's reset time. Operators list the reporting folders and clear
  their rows through REST, MCP, the dashboard or `arizuko model-pauses`
  (specs/6/60-model-credential-pause.md).
- `MAX_CONCURRENT_AGENTS` bounds the agents that run at once; scheduled tasks
  hold at most one of those slots. One folder runs one turn at a time.
- GitHub and Google Drive edit and delete the comments and replies they posted,
  so both show the turn status as one comment that routd edits and deletes.
- Every message carries `hops`, its distance in agent turns from a person.
  `send` to a group and `inject_message` are refused at two hops, so a person
  can ask A, A can ask B, and B answers on a platform chat (BUGS L807).
- Group deletion retires unfinished turns and consumes their saved input atomically.
  Admission checks group existence in the same transaction.
  Late provider reports cannot restore deleted input. Completed turn history remains available.
- Groups select their backend, model and effort with one `harness` document.
  The groups REST/MCP resource and dashboard replace the document with an audited
  write. Codex receives reasoning effort on new and resumed runs.
- A group's `agent` setting selects a named handler under `/usr/local/bin/`.
  The default `ant` runs directly under Bun. Invalid handler names fail terminally.
- Native checklists supply bounded, coalesced turn progress. Web clients replay
  active progress after reconnection and remove progress when the turn ends.
  Addressed turns receive one steering reminder when they have no plan.
  Child checklist updates do not replace the parent turn's progress.
- Approval pages show routd's rendered request and standing rule. The agent
  waits for the original call's result and never reissues an approved call.
- Agents message other groups with `send(chatJid="<folder>", text="...")`.
  `send` and routing hand-offs share `store.PostGroup` and check target authority.
- The member `mcp:send` permission floor requires a platform `jid` parameter.
  A group destination requires an explicit target grant, including across tenants.
- ACL policy reads local rows before release defaults from `auth/defaults.go`.
  A local hold can override a default skip. Failed policy reads block access.
- ACL changes, unpair, approvals and invitations check the writer's authority
  through `CheckGrant`. Rule writes prove the checked policy version.
  Invitation redemption checks the recorded issuer's current authority.
- Route targets accept query modes and topic templates through one placeholder
  renderer. Writers validate targets and authorize the target folder.
  Concurrent route reassignment causes a conflict before a stale mutation applies.
- GitHub conversations use their full chat JID for routing and topic separation.
  GitHub App replies and typing reactions use a token limited to one repository.
  App bot identity and PAT identity both support mention detection.
- GitHub reply credentials follow source precedence: repository, organization,
  then App. Repository and organization sources use `GITHUB_TOKEN`.
  App sources require installation access without a PAT fallback.
- The connector broker derives `GITHUB_INSTALLATION_TOKEN` from the trusted turn
  repository and its selected App source. User secrets cannot replace this token.
  The guest receives neither App private keys nor installation tokens.
- Source deletion, installation suspension and repository removal invalidate
  cached App access. Token reuse rechecks installation access.
  Source revocation removes only its recorded seeded routes and rejects concurrent handoffs.
- Only instance operators manage GitHub sources and routes that match GitHub
  ingress, including implicit routes from `register_group`.
  This requirement covers repository, organization and App sources.
  The dashboard's GitHub sources page lists, adds and deletes sources.
  Creation shows the webhook URL and secret once.
- Google Drive polls comments on bound files, replies to threads and probes Drive
  and Sheets independently. The dashboard shows credential, API and file state.
  Authenticated passthrough exposes Drive and Sheets to configured connectors.
  Polling continues without an account email. API probes identify disabled Drive access.
- Drive stores a cursor only after the whole poll sweep succeeds.
  Resolve and reopen actions without text receive a nonempty description.
  Routd accepts these actions without blocking the poll cursor.
- Turn deadlines default to 60 minutes. Ant warns five minutes before its query
  deadline. Ordinary failure notices use durable identifiers per turn.
  Only addressed turns owe a reply or publish progress.
- Routd runs scheduled tasks after startup recovery and preserves each scheduled
  message's stable identity.
- Shared-store enrollment requires complete daemon keys and an explicit region.
  Snapshot copies scan in pages of 500 and check every table's count.
  Isolated acceptance covers owner-readable keys, read-only copying and startup
  with the source server stopped.
- `arizuko rm` removes instance files, services and the enrolled store account.
  Store removal deletes declared tables by name with scoped daemon keys, without
  requiring `ListTables` permission. Fresh runtime directories belong to the run UID.
- `anteval run` creates, enrolls, starts and removes a disposable instance.
  Cleanup runs after setup failures, case failures and interrupts.
  Partial reports survive driver errors outside the disposable instance.
  The runner preserves the configured backend and supplies the registered chat-link tool grant.
  Publishing checks pass callback details to the child that performs the work.
- Anteval checks devices, artifacts, cached images and occupied allocations
  before creation. Available memory must cover the configured guest plus
  1536 MiB for services and the gateway.
- Standalone Webdata supplies expiring browser-extraction handles.
  The CZ estate package adds authorized browser challenge solving, parcel
  open-data methods and the current ownership workflow.
- Operator and package documentation describes proxyd static serving, routd's
  task ticker, Bun ant launch and group handler selection.
  The bug queue records deferred process folds, contract proposals and existing test failures.

### Fixed

- L699: `anteval` runs a Codex smoke. `ARIZUKO_BACKEND=codex` takes the local
  Codex login from `HOST_CODEX_DIR`, runs direct without the Anthropic-only
  gateway and allows `chatgpt.com` and `auth.openai.com` for the eval folder.
- L806: Codex turns report their own token usage, not the resumed thread's
  running total (sloth logged 24,903,877 input tokens for a turn that used 441,113).
- L807: a group cannot start a turn in another group from a turn that a group
  started; sloth and sloth/trading had sent each other turns for 80 minutes.
- L771: a timed-out run is not retried.
- L797: `/arizuko-issue` records arizuko and platform-internal problems.
  User-project findings stay in the group's own files.
- L798: digests stop after delivery failures without scheduling retries, and
  edit only messages that the current posting account wrote.
- L799: runed checks tap rules before teardown, so an early guest failure does
  not delete rules it never installed.
- L800: a skipped Codex topic fork logs at info, not as a missing Claude transcript.
- L801: gitd drops senderless security-advisory webhooks as unsubscribed events.
- L802: ant recovers linked-channel history through the current thread.
- L691: `make images` and `make kernel` stage their exports readable by the
  caller, so a complete export is kept.
- Trip computer and CZ estate packages tighten their page, map-link, census
  and output checks.

### Removals

- Remove `vited` and live reload. Proxyd serves the web tree directly with
  public and private access checks.
- Remove the `timed` daemon. Routd owns the task ticker.
- Remove `delegate_group`, `escalate_group` and `<escalation_origin/>`.
- Remove the shell ant entrypoint and emitted TypeScript build tree.
- Remove the bundled private-store deployment, private host-address synthesis,
  flat group `model` and `effort` readers, and retired component pages.
- Remove per-chat and per-folder circuit breakers, separate failure-notice
  suppression and the `queue` package. The instance breaker in routd owns
  admission after a failure.

### Breaking changes

- Replace delegation and escalation calls with `send` to the target folder.
  A group that another group started cannot send to a group; it answers on a
  platform chat.
- A run that reaches `RUNED_RUN_TIMEOUT` is not retried; its status says
  "Time limit reached".
- `MAX_CONCURRENT_CONTAINERS` is refused. Rename it to `MAX_CONCURRENT_AGENTS`
  in `.env` by hand before `arizuko generate`; no command renames it.
- runed's `POST /v1/runs` accepts only `service:routd`.
- Flat group `model` and `effort` overrides do not apply.
  A present `harness` document replaces instance defaults as a whole.
  Omitted model or effort selects the adapter's native default.
  Changing backends requires ending the active run and using `/new` for affected topics.
- Direct mode supplies the configured host Codex login without a separate
  `codex` grant. Gateway mode withholds the host login.
  Review existing Codex grant and deny rows before rollout.
- Dashboard pages, rows and counts require `interact` on each folder.
  Operator status requires an `admin` verdict on `**`.
- The CLI selects operator membership only when the action is omitted at `**`.
  Explicit `admin` writes an ACL row. Grant listings show stored rows and
  memberships without release defaults.
- GitHub ingress management requires instance operator authority on every surface.
  Existing source secrets remain valid until an operator rotates them.
- A store URL or CA override in `env/operator.env` must match `.env`.
  Host commands and containers use the same external store address.

### Environment/configuration

- Set `DYNAMODB_URL`, `STORE_CA` and `AWS_REGION` for the external shared store.
  Enrollment writes scoped credentials to `env/<daemon>.env` and `env/operator.env`.
  Private-store port settings do not apply. Keep the enrollment administrator
  password outside the instance.
- Keep `ARIZUKO_BACKEND`, `ARIZUKO_DEFAULT_MODEL` and `ARIZUKO_DEFAULT_EFFORT`
  as instance defaults. Group `harness` selects overrides through `ARIZUKO_HARNESS`.
  Group `agent` selects the turn handler. Numeric `agent: 0` is unsupported.
- Set `GITHUB_APP_ID` and `GITHUB_APP_PRIVATE_KEY` for App access.
  The private key is base64-encoded PEM. Configure the App connector with the
  derived `GITHUB_INSTALLATION_TOKEN` slot, never a stored user token.
- Configure googd with `GDRIVE_SA_KEY_JSON`, optional `GDRIVE_IMPERSONATE`,
  `GOOGD_CONNECTOR_TOKEN` and `GDRIVE_POLL_INTERVAL`, which defaults to 30s with
  a 10s minimum. `GDRIVE_API_URL` and `SHEETS_API_URL` select API endpoints.
- `RUNED_RUN_TIMEOUT` defaults to `60m`.
- `MAX_CONCURRENT_AGENTS` (default 5) replaces `MAX_CONCURRENT_CONTAINERS`.
  `MAX_TURN_RETRY` above 3 is capped at 3.
  `RUNED_ROOTFS_DIR` and `RUNED_KERNEL_DIR` select the matching guest artifacts.
- Anteval requires explicit model credentials, an external test store and
  separate vsock, tap and proxy allocations. Its credential preflight requires
  `ANTHROPIC_API_KEY` or `CLAUDE_CODE_OAUTH_TOKEN`; `ARIZUKO_BACKEND=codex`
  requires a `HOST_CODEX_DIR` that holds `auth.json` instead.

### Migrations

- Routd moves legacy `#observe`, `#engaged`, `#announce` and `#issues` mode
  fragments to query flags once. Other fragments remain topic templates.
- Routd adds `#{jid}` to unpinned GitHub routes once, including routes selected
  by `platform=github` and `chat_jid=github:`. Explicit topic fragments remain unchanged.
- Startup binds legacy GitHub sources to unique default routes at their owner
  folder. Missing, edited or ambiguous seeds require the manual procedure in
  INSTALL.md. Restart does not retry skipped sources.
- The member-send migration removes the old `system:4r` wildcard `mcp:send`
  allow row when the row has no grant option. Operator-authored rows remain.
- Move private-store instances through INSTALL.md's enrollment and snapshot-copy
  procedure before upgrading. Complete the count checks before destination startup.
- Convert flat group model settings to complete `harness` documents before
  restart. The runtime does not infer a backend or convert those settings.

### Deploy steps

1. Before restart, export groups and convert flat `model` and `effort` settings
   to complete `harness` documents as INSTALL.md directs.
   Preserve unrelated settings and row fields. Preview with `arizuko plan`.
   Apply with `arizuko apply`. Verify each intended backend, model and effort.
2. Complete external-store enrollment or the snapshot move before startup.
   Remove conflicting store URL and CA overrides from `env/operator.env`.
3. Before trusting GitHub ingress, disable affected webhooks and rotate source
   secrets registered by or disclosed to non-operators.
   Inventory sources with `arizuko github list`.
   Remove affected sources and register them as an operator.
   Follow INSTALL.md for sources without route ownership metadata.
   Configure GitHub with each new secret before enabling deliveries.
4. For App access, set `GITHUB_APP_ID` and `GITHUB_APP_PRIVATE_KEY`.
   Install the App on selected repositories and configure the connector token slot.
5. Rename `MAX_CONCURRENT_CONTAINERS` to `MAX_CONCURRENT_AGENTS` in each
   instance's `.env` before generation:
   `sudo sed -i 's/^MAX_CONCURRENT_CONTAINERS=/MAX_CONCURRENT_AGENTS=/' /srv/data/arizuko_<instance>/.env`.
   `arizuko generate` and the daemons refuse the old key.
6. Ship the daemon image, ant rootfs and kernel/initrd together.
   Run `sudo make images DATA_DIR=<data-dir>` and
   `sudo make kernel DATA_DIR=<data-dir>`.
   Update both `RUNED_ROOTFS_DIR` and `RUNED_KERNEL_DIR` before generation and restart.
   The old initrd selects the removed shell entrypoint.
7. Regenerate Compose with `arizuko generate -i <instance>` and resolve frozen
   fragments and missing daemon keys. Use INSTALL.md's shared-store systemd unit
   and the release image. Reload systemd after unit changes.
   Normal startup removes orphaned `timed` and `vited` containers.
8. Restart krons first with `sudo systemctl restart arizuko_krons`.
   Verify real replies and post-deploy gates 1–4.
   Run anteval only by explicit operator action on a disposable instance.
   Verify the generated operator docs and their version stamp.

## [v0.75.4] — 2026-11-08

> arizuko v0.75.4 — thread delivery, pi and research tools
>
> Replies count in Discord threads, file and delegated answers keep their thread, and pi supports the same tools and delivery.
>
> • Delivery — Discord thread replies count as answers and avoid a false delivery nudge.
> • Threads — file answers follow the trigger. Delegated replies follow their target message.
> • Codex and digests — unreachable model hosts end the turn. Stale digest windows are refused.
> • Delegation — tool guidance reserves escalation for work that needs the parent.
> • pi — a supported backend with the same tools and delivery, using normal provider setup.
> • Products — estate research adds pasture and site checks. Trip plans add checks and car research.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- L716: a reply to a Discord thread's own JID counts as the turn's delivery.
- L717: Codex ends repeated network-wait errors; any other event resets the error count.
- L718: digest recovery refuses an end time that differs from the posted run's end.
- L719: file answers join or start the thread of the triggering message.
- L720: delegated and escalated replies use the target message for thread placement.
- L721: delegation and escalation guidance explains that each call starts a turn.

### Added

- pi uses the shared MCP tools, explicit delivery, native providers and existing credentials.
- CZ Estate Agent adds listing research, pasture expansion, financing and output checks.
- Estate research adds zoning history, building costs, municipality and source review methods.
- Trip computer adds site and map-link checks, shared page assets and used-car research.

### Operator note

Any pi provider works, including a local model. Use the operator's normal pi
provider setup and a `network_rules` row for the provider host.
Pi image smoke and live acceptance remain deferred. L721 still needs live
verification after deployment; the guidance does not enforce a turn limit.

## [v0.75.3] — 2026-11-06

> arizuko v0.75.3 — one Discord token, safer installs, closed grant holes
>
> Discord takes one `DISCORD_TOKEN` whose `Bot ` prefix picks bot mode, a package install keeps a copy of a file it replaces, and two grant holes are closed.
>
> • Discord — one `DISCORD_TOKEN`: `Bot <token>` runs a bot, a bare token runs a user; `DISCORD_BOT_TOKEN` and `DISCORD_USER_TOKEN` are gone.
> • Packages — an install copies a changed group file to `~/.package-backup/<time>/` before it replaces it, and deletes copies older than 30 days.
> • CZ estate agent — the `estate-site` skill ships the site generator, its components and a default stylesheet that `local.css` overrides.
> • Grants — `/root` runs as a batch of one; a delegation refuses a `?` or `[` glob the granter does not hold.
> • Dashboard — group delete names the `arizuko group rm` command; `/always` is offered only for a tool with concrete keys.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

- `discd` reads one variable, `DISCORD_TOKEN`: put `DISCORD_TOKEN=Bot <token>` (bot) or the bare user token in `.env` and remove `DISCORD_BOT_TOKEN` and `DISCORD_USER_TOKEN`; discd does not read the old keys.

## [v0.75.2] — 2026-11-06

> arizuko v0.75.2 — onboarding requests reach the operator, a fuller trip computer
>
> A new onboarding request now sends one notice to the operator's `#issues` chats, and the trip computer ships its census workflow and scripts.
>
> • Onboarding — a new request queues one `#issues` notice with the sender, the chat and the dashboard link; later messages of the same request send none.
> • Trip computer — the itinerary skill ships the census workflow, its guides and four scripts (OSM census, OSM trails, map links, page check).
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

## [v0.75.1] — 2026-11-06

> arizuko v0.75.1 — @name starts a turn, filed issues reach the operator
>
> A leading `@name` now starts a turn in its group even where the chat only observes, and an issue an agent files always sends its notice.
>
> • Routing — a leading `@name` addresses the message: the first matching route (an `at=` row is a route), else the nearest `<ancestor>/<name>`; the turn sees the message without the `@name`.
> • Issues — a core hook tells the agent to send each new `~/issues.md` line to `#issues`, also when it appends by hand.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

## [v0.75.0] — 2026-11-06

> arizuko v0.75.0 — one command onto a shared store, and @name reaches any group
>
> `arizuko store enroll` gives every daemon its own store key on a shared server and copies an instance there; `@name` now finds the nearest group of that name.
>
> • Store — `arizuko store enroll -i NAME [SNAPSHOT]` mints the account and one scoped key per daemon, and with a snapshot copies every table and checks the counts.
> • Routing — `@name` at the start of a message reaches the nearest `<ancestor>/<name>` in the world; an `at=<name>` route sends it anywhere; the thread follows.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

## [v0.74.5] — 2026-11-05

> arizuko v0.74.5 — issue notices reach the operator
>
> When an agent files an issue, it also sends the line to the operator's private issue chat.
>
> • Routing — a `#issues` route marks a private chat for issue notices; `send` to `#issues` queues the line there with no turn and no grant to that chat.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

## [v0.74.4] — 2026-11-05

> arizuko v0.74.4 — typing while you wait
>
> A message that waits behind another turn now shows typing at once, not only when its own turn starts.
>
> • Presence — an addressed message parked behind a busy folder or a full run cap types until its turn ends; a busy runed keeps typing on.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

## [v0.74.3] — 2026-11-05

> arizuko v0.74.3 — packages ship their Python scripts
>
> A package's Python scripts now reach the release, so the Company Brain digest runs again.
>
> • Packages — `.gitignore` ignores only scratch `.py` at the repo root; the digest, excalidraw and video scripts ship.
> • Store — moving `.env` to another store server drops the stale loopback line from `env/operator.env`.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

## [v0.74.2] — 2026-11-05

> arizuko v0.74.2 — a grant never exceeds its granter
>
> Every grant written through REST or the dashboard is checked against what the granter holds, and the dashboard's operator check honours a deny.
>
> • Grants — REST `acl` and dashd grant writes pass `auth.Delegate`; a held deny that overlaps the request refuses it.
> • Dashboard — operator access is decided by `auth.Authorize`, not by the scope listing alone.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

## [v0.74.1] — 2026-11-04

> arizuko v0.74.1 — CZ Estate Agent, safer re-registration
>
> A Czech real-estate research product joins the catalog, and registering an existing group again no longer resets its operator config.
>
> • CZ Estate Agent — cadastre, open parcel data, zoning, valuation and municipality skills in one product.
> • Groups — `register_group` on an existing folder keeps its `container_config`.
> • Web — agents read the site's own `CLAUDE.md` style before writing a page.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

- `cz-estate-agent` product replaces `cuzk`: the `katastr` skill plus `parcel-open-data` (open CUZK services, zoning plans), `property-valuation` and `obec-profile`, and an estate persona. Re-point installs with `catalog:cz-estate-agent`.

## [v0.74.0] — 2026-11-04

> arizuko v0.74.0 — packages from anywhere, docs everywhere
>
> A package installs by name, path, Git URL or `.tgz` archive, every instance carries the operator docs, and a removed service no longer stops an instance from starting.
>
> • Packages — `catalog:<name>` installs products too; a local or remote `.tgz` installs with its sha256 as the revision.
> • Docs — every instance serves the operator docs at `/pub/arizuko/`, and the `arizuko` skill falls back to the public docs and the source on GitHub.
> • Start — a service fragment deleted by hand no longer breaks the next start; `arizuko package rm` is the way to remove one.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

- `arizuko package add`: one source resolver. `catalog:<name>` also installs a product from `ant/examples` (a name in both places is an error); a `.tgz` archive, local or http(s), installs with its sha256 as the revision.

## [v0.73.2] — 2026-11-04

> arizuko v0.73.2 — Company Brain leaves the persona alone
>
> Installing Company Brain on an existing group no longer replaces that group's persona.
>
> • Company Brain — ships skills and their config example only; the group keeps its own `PERSONA.md`.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

## [v0.73.1] — 2026-11-04

> arizuko v0.73.1 — Company Brain and Trip Computer
>
> The two products carry their product names.
>
> • Products — `company-brain` and `trip-computer` replace `brain` and `trip`.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

- Products: `brain` is now `company-brain` and `trip` is now `trip-computer` (`ant/examples/`, product pages, `arizuko create -p trip-computer`).

## [v0.73.0] — 2026-11-04

> arizuko v0.73.0 — the company brain and the trip computer
>
> Two products package skills that already run for real teams: a team digest and a trip planner.
>
> • Brain — a daily or weekly digest of a team's chat threads and GitHub work, set up from one `~/digest.toml`.
> • Trip — itinerary and weather skills join the trip product; Codex comes from the host login through the `codex` grant.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

- Products: new `brain` package (`ant/examples/brain`, skills `digest`, `digest-work`, `digest-discourse`); `trip` ships `itinerary` and `weather`.
- Removed the `teled-jynx` catalog fragment (`template/services/teled-jynx/`); `teled-atlas` is the remaining multi-account example.

## [v0.72.9] — 2026-11-04

> arizuko v0.72.9 — quieter in groups, one turn deadline
>
> The agent no longer answers a group reply meant for another person, and a turn's deadline comes from one setting.
>
> • Groups — a reply to another person's message does not continue an engaged conversation; a reply to the agent or a mention still does.
> • Turns — `RUNED_RUN_TIMEOUT` (default 30m) is the only turn deadline; `CONTAINER_TIMEOUT`, `IDLE_TIMEOUT` and a group's `Timeout` are gone.
> • Store — every read of the base table is strongly consistent, as specs 6/37 and 6/42 state.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

## [v0.72.8] — 2026-11-04

> arizuko v0.72.8 — tasks that cannot strand, Codex by grant
>
> The scheduler alone sets a task's next run, an agent can move it, and a folder gets the host Codex login only through a grant.
>
> • Tasks — routd fills a missing `next_run` from the cron and re-arms after each run; `reschedule_task` lets an agent or operator move it.
> • Codex — `arizuko group grant folder:<f> <f> codex` lends the host Codex login to that folder as a copy its uid can read.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

- Tasks — the scheduler alone fills `next_run`: `DueTasks` gives an active cron task without one the cron's first instant, and routd computes the run after each fire. A cron that will not parse sets the task to `error`.
- Tasks — an active row with a cron and no `next_run` (the old BUGS L74 state, dead since it was written) is now filled and starts firing; an active row with neither a cron nor a `next_run` is set to `error`. `schedule_task` requires `cron`.
- Tasks — `reschedule_task` moves a task's next run (agent face of `PATCH /v1/tasks/{taskId}`); a job that calls it in its own turn keeps its time.

## [v0.72.7] — 2026-11-04

> arizuko v0.72.7 — every GitHub mention reaches the agent
>
> A person's `@<bot>` anywhere on GitHub now starts a turn, not only on a pull request.
>
> • GitHub — a mention in an issue, discussion, commit comment, push, project update or CI output starts a turn; CI and pushes without one stay observations.
> • Routes — a new GitHub source gets a mention trigger for every chat level; an existing source needs two route rows (see `gitd/README.md`).
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

- **GitHub mentions start a turn everywhere.** An `@<bot>` written by a person on an issue, discussion, commit comment, push, project status update or CI output now starts a turn, as on a PR. `store.GitHubSourceRoutes` seeds a mention trigger for every chat level. A source registered earlier needs the `issue/*` and repository mention rows added with `arizuko route add` (`gitd/README.md`). (L651)
- A folder holding the `codex` grant gets the host Codex login (`HOST_CODEX_DIR`) as a per-turn copy the agent's uid can read; a folder without it gets none. Codex needs `chatgpt.com` and `auth.openai.com` in the egress allowlist.

## [v0.72.6] — 2026-11-03

> arizuko v0.72.6 — package tasks fire, rename works on real instances
>
> A scheduled task that a package installs now runs on its cron, and `group rename` no longer refuses an instance with `node_modules` trees.
>
> • Tasks — a task row written without `next_run` gets it from its cron, so package tasks fire.
> • Rename — `arizuko group rename` skips `node_modules`, as it skips `.git`.
> • Telegram — `teled-atlas` ships as a catalog fragment for a second bot account.
> • Skills — the core `trader` skill is gone; `data` covers trading bots.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

## [v0.72.5] — 2026-11-03

> arizuko v0.72.5 — per-group effort, and typing that stays on
>
> A group can set its turn effort beside its model, and the typing indicator now lasts the whole turn.
>
> • Effort — a group's config may carry `effort` (low, medium, high, xhigh, max); it wins over `ARIZUKO_DEFAULT_EFFORT`.
> • Typing — every adapter receives the turn ceiling, so typing lasts as long as the turn; a typing call refused during a restart is retried.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

## [v0.72.4] — 2026-11-03

> arizuko v0.72.4 — one progress line, gone when the turn ends
>
> A long turn shows one progress line where its answer goes, and the line is removed when the turn ends; no extra thread opens.
>
> • Progress — one temporary line, placed like the reply and deleted at turn end on every platform that can edit and delete (web included); no agent-written opener; the nudge comes at 180 s and only where the line shows.
> • Replies — a reply over the ceiling is denied at most twice per turn; the third try goes through.
> • Turns — the run ceiling defaults to 30 minutes.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

- Progress line: a long turn shows one temporary `⏳` line where the answer will go, and arizuko deletes it when the turn ends. The agent-written `🤖` opener and its thread are gone, and a channel that cannot both edit and delete shows no line. webd gained `delete` (an SSE `delete` frame, `onDelete` in the SDK). The status nudge comes at 180 s, only on an addressed turn whose sink shows a line, and asks what the user gets next (`ARIZUKO_PROGRESS`, `specs/6/46-turn-progress.md`).

## [v0.72.3] — 2026-11-03

> arizuko v0.72.3 — short chat replies, and /solve on every turn
>
> A chat reply over the ceiling is sent back to the agent to shorten, and every turn starts with /solve, which checks claims before the reply goes out.
>
> • Replies — a `reply` or `send` over 500 characters or 6 lines (code fences excluded) is denied until the agent shortens it or moves the long part to `send_file`.
> • Solve — the nudge fires on every prompt; a new task (first prompt, or after 20 idle minutes) keeps the stronger text; `/solve` may find the context already holds what it needs, and checks each number, name, date or path against its source.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

- Reply length: the core `ant/hooks/reply_lint.py` PreToolUse hook denies a `reply` or `send` over the 500 chars / 6 lines ceiling of `ant/CLAUDE.md` § Response Style and tells the agent to rewrite it shorter.

## [v0.72.2] — 2026-11-03

> arizuko v0.72.2 — agents remember days, weeks and months
>
> A new task starts with the newest day, week and month summaries of the folder, labelled folder-wide, so the agent knows recent history without mixing threads.
>
> • Memory — `compact-memories <lens> <level>` writes the diary and episode summaries with one technique; a new task (first prompt, or after 30 idle minutes) gets the newest summary of each level.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

- **Memory levels reach the turn again.** The core hook adds `<memory scope="folder">` — the newest `~/diary/` and `~/episodes/` summary of each day, week and month, at most six entries — to the first prompt of a session and the first after an idle gap; a live session gets nothing more. Diary rollups now land flat beside the day files (`~/diary/YYYY-WNN.md`, `YYYY-MM.md`), the same shape as episodes; `compact-memories` carries one technique for both lenses. Spec `specs/4/28-memory-levels.md`. Measured before: 0 of 141 krons sessions in 7 days called `/recall-memories`, so nothing read the levels the crons wrote.
- `diary` skill: the PreCompact hook is the only nudge; the Stop-hook claim is gone (`L500`).

## [v0.72.1] — 2026-11-03

> arizuko v0.72.1 — a reaction in a Discord thread reaches the agent
>
> A reaction on the agent's message inside a Discord thread now starts a turn, and a thread the agent starts has a short title.
>
> • Discord — a reaction inside a thread lands on the parent chat with the thread as its topic, like a message.
> • Discord — a thread the agent starts is titled with 🤖 and the first four words of the reply.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

## [v0.72.0] — 2026-11-03

> arizuko v0.72.0 — each thread keeps to its own conversation
>
> The prompt no longer carries folder-wide memory, so an agent stops continuing another thread's topic, and threads keep the agent's attention after an answer.
>
> • Threads — the agent reads the folder diary and episodes only on request, and "the conversation" means the current thread's history.
> • Attention — the agent disengages only when asked to stop, so a thread keeps its attention after each answer.
> • Prompt — a core `prompt_context` hook adds `~/work.md` and the sender's file; runed and routd write no rules or home files into the prompt.
> • Model — an agent names the model it runs when asked.
> • Discord — a thread the agent starts carries 🤖 in its title.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

## [v0.71.9] — 2026-11-03

> arizuko v0.71.9 — a reply to a mention reaches the agent
>
> A reply to a message that mentioned the agent now reaches the agent, so nobody has to tag it again.
>
> • Replies — a message addresses the agent when the agent wrote it or it mentions the agent; a reply to such a message, or any message in a thread started by one, reaches the agent. A reaction reaches it only on the agent's own message.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

## [v0.71.8] — 2026-11-02

> arizuko v0.71.8 — scheduled tasks run, and the solve hook stops blocking prompts
>
> A scheduled task now runs in its owner folder and answers in its chat, and the `/solve` hook no longer blocks prompts.
>
> • Scheduled tasks — a task runs in its owner folder and delivers to its chat, even when that chat only observes.
> • Solve — the hook command names its absolute guest path; v0.71.7's `~` path stayed literal and blocked every prompt.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

## [v0.71.7] — 2026-11-02

> arizuko v0.71.7 — package hooks at their native path
>
> A package hook is mounted at `~/.claude/hooks/<name>` again, the path Claude Code reads, so one package works the same inside and outside arizuko.
>
> • Hooks — the core `/solve` hook runs as `python3 ~/.claude/hooks/solve_nudge.py`; runed mounts each package hook there.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

## [v0.71.6] — 2026-11-02

> arizuko v0.71.6 — package hooks run from the package
>
> A package hook runs from the read-only package mount, so nothing is bound into a group home for it.
>
> • Hooks — a package hook command names its file under `/opt/arizuko/packages/<name>/` (core: `/opt/arizuko/ant/`); runed mounts no hooks into the home.
> • Threads — an agent can edit and delete its own message inside a Discord thread.
> • Web — a web slot runed creates belongs to the agent uid, so the agent can write it.
> • Images — the image build refuses untracked or ignored files under `ant/hooks` and `ant/.claude`.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

## [v0.71.5] — 2026-11-02

> arizuko v0.71.5 — turns start again after v0.71.4
>
> v0.71.4 stopped every turn from starting; this release fixes the mount and writes the solve hook in Python.
>
> • Turns — runed makes a mount point under the group home in the home itself, so the core hook binds and every turn starts.
> • Solve — the `/solve` nudge hook is a Python script.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

## [v0.71.4] — 2026-11-02

> arizuko v0.71.4 — agents triage new tasks with /solve
>
> A hook in the core package tells the agent to run `/solve` when a session starts or resumes after a pause, so a new question gets triage and recall first.
>
> • Solve — a `UserPromptSubmit` hook nudges `/solve` on a session's first prompt and after 30 idle minutes; runed no longer writes a `[solve]` line into every prompt.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

## [v0.71.3] — 2026-11-02

> arizuko v0.71.3 — threads keep attention after a mention
>
> A thread that starts from a message that mentioned the agent keeps the agent's attention, so people do not tag it again on each message.
>
> • Threads — a message in a thread whose first message mentioned the agent reaches the agent; other human-started threads still need a tag per message.
> • Discord — the progress message inside a thread is now removed at the end of the turn.
> • Notices — a failed-turn notice that cannot be sent is now logged.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

## [v0.71.2] — 2026-11-02

> arizuko v0.71.2 — the GitHub agent answers only when asked
>
> A GitHub agent starts a turn only on an explicit ask, so CI results and pushes no longer each cost a turn.
>
> • GitHub — a turn starts on an @mention, a review request or assignment to the bot, a reply to a bot comment, or a human comment on a bot-authored PR or issue; CI runs, pushes and review-state changes stay context.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

## [v0.71.1] — 2026-11-02

> arizuko v0.71.1 — dump and apply, and safer package installs
>
> `arizuko dump` and `arizuko apply` replace `archive` and `export`, and an instance no longer restarts in a loop over a bad package tree.
>
> • State transfer — `arizuko dump` writes a full dump and `arizuko apply <dump.tar>` restores it; `arizuko apply <rows.yml>` writes only the rows in the file and deletes nothing.
> • Packages — a `sudo arizuko package` run gives the `packages/` tree to uid 1000, and the core install reads only the skill directories that git tracks.
> • Images — `make images` refuses to build when the tree holds untracked or ignored skill paths.
> • Instance name — `generate` and `run` take the instance name from `-i` and refuse to run without it.
> • Sending — `send` refuses a chat JID that has no platform prefix.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

## [v0.71.0] — 2026-10-28

> arizuko v0.71.0 — packages are selected in the database
>
> `arizuko package add|rm|sync` replaces `arizuko sync`, and an agent can no longer select a package for its own group.
>
> • Packages — `arizuko package add [-g folder] <source>` selects a package, `package rm` withdraws it, and `package sync` installs the selection; the selection lives in the database, not in an agent-writable file.
> • Order — core comes first, then packages in the order you add them; a later package overrides an earlier one on the same skill, hook, tool or `group/` file, and `package sync` prints each override.
> • Group files — `package sync` writes every `group/` file of the winning package again, and the turn settings carry an `Edit(~/<path>)` deny rule for each one.
> • Safety — `package add` and `package sync` check for unmanaged files before they write anything; `-f/--force` replaces only those files.
> • Package rows — a group package can declare resource rows such as `scheduled_tasks` and `network_rules`; `package rm` withdraws them.
> • CLI — every command reads `-i/--instance`, `-h/--help` and its flags the same way; `-h` prints the usage and exits 0.
> • Release notices — routd queues a release notice only for configured `#announce` routes.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

## [v0.70.15] — 2026-10-26

> arizuko v0.70.15 — headed Chromium in every guest
>
> The agent image now carries Xvfb, so an agent can run Chromium headed where a site blocks headless browsers.
>
> • Agent image — `xvfb` and `xauth` are installed; no extra image is needed for headed browsing.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

## [v0.70.14] — 2026-10-26

> arizuko v0.70.14 — curl in the guest uses the egress proxy
>
> An agent's `curl http://…` now goes through the egress proxy instead of failing on DNS.
>
> • Egress — the guest also gets lower-case `http_proxy`, `https_proxy` and `no_proxy`, which curl reads for `http://` URLs.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

## [v0.70.13] — 2026-10-26

> arizuko v0.70.13 — egress refusals name their cause
>
> The egress proxy now tells an agent why a request failed, so the agent no longer asks for a grant that it already has.
>
> • Egress — an allowed host that the proxy cannot resolve or reach answers `502 upstream unreachable: <error>`, not `403 denied`.
> • Egress — a 403 body names the reason: `host not allowed`, `blocked address` or `peer`.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

## [v0.70.12] — 2026-10-25

> arizuko v0.70.12 — separate Telegram DM chats by bot
>
> Each Telegram bot has a separate DM chat with each user, so messages and routes stay separate across bot accounts.
>
> • Telegram DMs — chat JIDs use `telegram:<bot_id>/user/<user_id>`; senders keep `telegram:user/<user_id>`.
> • Pairing — pairing and unpairing bind the explicit sender from an inbound message in the chat.
> • Product files — product seeding excludes the source repository's `.git` directory.
> • Group delete — `arizuko group rm` also deletes the group directory and its web directories.
> • Group rename — execution and rollback check stored row images before each write.
> • Package files — package install and update select `<name>.yml` and `<name>.yaml` by package name.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Operator note

- krons and sloth have their stored Telegram DM chats moved to the new JIDs. The one-time migration tool does not ship.
- Route changes that assign each bot's DMs to a different folder remain an operator action.
- Agent migrations 225 and 226 describe explicit pairing senders and Telegram DM chat JIDs.

## [v0.70.11] — 2026-10-24

> arizuko v0.70.11 — GitHub mentions always get a turn
>
> On GitHub every mention starts a turn, each comment shows where it sits, and the agent acts instead of promising.
>
> • Mentions — a mention in a batch starts a turn even when newer CI or review rows follow it.
> • Location — each GitHub message names its thread, file, lines and diff; replies name their comment.
> • Engagement — only a person's message or mention keeps a chat engaged; `#engaged` routes extend it.
> • Progress — no progress comment on GitHub; chats delete the progress message when the turn ends.
> • Skills — the agent drops the skills that forbade it to push, merge or open a PR.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Operator note

- Migration 224 states the GitHub rules and removes the `review`, `gh-comment` and `pr-draft` skills.
- A route target `#engaged` extends engagement to other verbs, such as CI; the default routes have none.

### Added

- Route target `#engaged` fires a turn only while the chat is engaged, for any verb.
- Every GitHub message opens with a location header: id, thread, review, file, lines, side, diff.

### Changed

- Only a person's message or mention keeps a conversation engaged, on every channel.
- `reply` on a GitHub chat needs `replyToId`.
- GitHub gets no progress comment; gitd no longer advertises `edit`.
- A chat deletes the progress message when the turn ends, where the channel can delete.

### Fixed

- A mention in a batch starts a turn even when a newer row matches only `#observe`.
- An edit or deletion of a reply to the bot no longer counts as a mention.

### Removed

- The skills `review`, `gh-comment` and `pr-draft` leave the agent image.

## [v0.70.10] — 2026-10-24

> arizuko v0.70.10 — GitHub replies do the work first
>
> On GitHub the agent now acts before it replies, answers in the right thread and hears comments on its own PRs.
>
> • GitHub style — replies lead with a short TL;DR, put detail in a collapsed block and name their comment.
> • Bot-authored PRs — a human comment on a PR or issue the bot opened counts as a mention.
> • Duplicates — a redelivered late message no longer stores a second copy.
> • Turn end — a successful turn no longer reports a failure when its deadline signal arrives.
> • Grants — every grant write refuses an action name that no gate reads.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Operator note

- Migration 223 delivers the `github` output style to live agents.
- To revoke every token, delete the `signing_key_slot` item and restart authd; key rotation does not revoke refresh tokens.
- Telegram login is gone; authd no longer mounts `POST /auth/telegram`.

### Changed

- A turn's observed window shows the folder's own bot replies, so the agent does not answer a message twice.
- The dedup check for late redelivery reads only the newest 256 rows of a chat.

## [v0.70.9] — 2026-10-23

> arizuko v0.70.9 — turns wait for background agents
>
> A turn now stays open while its background agents work, so their results no longer arrive after the session closed.
>
> • Sessions — a claude session ends when its work is done and Claude Code is idle; one `submit_turn` posts the result.
> • Background agents — a Stop no longer ends the turn while background tasks run.
> • Deadline — one process deadline covers every run, and the agent gets a `[deadline]` note 60 seconds before it.
> • Steering — steering lines reach a waiting session and no longer go to subagents.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Operator note

- The agent manual states the session lifecycle and the early end (`TaskStop`, then `reply`); migration 222 delivers it to live agents.
- A Claude Code that sends no session-state event ends the session at its first result and logs an ERROR.
- Spec 6/51 (group machine caps) is a draft; no code ships with it.

## [v0.70.8] — 2026-10-22

> arizuko v0.70.8 — cleaner context, safer deletes
>
> An agent no longer sees its own message repeated as context, and deleting a folder now stops its running turn.
>
> • Context — the observed window leaves out the message the turn is already answering.
> • Delete — `arizuko group rm` and the dashd delete page stop the folder's running turn first.
> • Memory — each turn log shows peak guest memory; guests give freed pages back to the host.
> • Store — the PostgreSQL buffer pool is capped at 32 MB.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Operator note

- `arizuko group <instance> rm` refuses when runed is unreachable; `-f` removes the rows without stopping runs.
- The dashd delete page answers 503 when runed is down and removes nothing.
- Recreate `extenddb_db` (restart the instance) so `shared_buffers=32MB` applies.
- About 1,000 lines of unused code are gone, among them `character.json` and the `scripts/` sync scripts.

## [v0.70.7] — 2026-10-22

> arizuko v0.70.7 — run cap reaches routd
>
> routd now gets the same turn limit as runed, so it stops redispatching turns that runed refuses.
>
> • Run cap — compose delivers MAX_CONCURRENT_CONTAINERS to routd, so queued turns stop redispatching in a loop.
> • Deleted folders — deleting a folder stops its running turn after the purge.
> • Bare folder chats — a chat addressed by a folder path no longer starts onboarding.
> • Four adapters retired — the Reddit, LinkedIn, Twitter/X and Bluesky adapters are removed.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Operator note

- Run `arizuko generate <instance>` and recreate routd so `env/routd.env` carries `MAX_CONCURRENT_CONTAINERS`.
- An instance that still runs `reditd`, `linkd`, `twitd` or `bskyd` keeps its installed fragment; remove it by hand.
- `GatedFns` in `ipc` is now `RoutdFns`; Go callers rename it.

## [v0.70.6] — 2026-10-21

> arizuko v0.70.6 — explicit answers, one task thread
>
> Agents deliver answers explicitly, keep task updates together, and start GitHub work only for requests or watched pull requests.
>
> • Explicit answers — addressed work gets one reminder before a visible failure notice.
> • Task threads — immutable summaries keep checklists, answers and attachments together.
> • Queued follow-ups — new requests wait for the active task instead of joining its running turn.
> • GitHub asks only — PR requests, assigned-PR changes and completed CI can start turns.
> • Shorter approvals — a hold asks in one line, and /always pins only the tool's declared keys.
> • Separate bot accounts — nonempty labeled keys override each account's base credential.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Compatibility and security

- Turn results no longer deliver `result` prose; use `reply`, `send`, `send_file` or `send_voice`.
- Hidden status, completion and Stop checks reject turn IDs that do not match their MCP socket.
- `ARIZUKO_BACKEND=pi` is refused until its MCP bridge ships; select `claude` or `codex`.
- Go file/voice send methods add `threadRoot`; message edits carry explicit thread context.
- `turn_context` adds `addressed` and `nudged`; existing rows read as false and zero.
- Replace `arizuko_prose_fallback_turns_total` with `arizuko_nudged_turns_total{folder,outcome}`.
- routd sends its service bearer only to a registered adapter host, never to an attachment host.
- The archive export file and its entries are mode 0600; they hold secret rows and route tokens.

### Reliability

- Thread sends, edits, files and retries keep placement; failures never post at the parent.
- Adapter calls allow 60 seconds for routd under load; social errors retain platform details.
- Reading marks recover during replacement, and rate limits no longer produce a fabricated status.
- A missing Telegram reply target is a visible failure; retry with a valid target or a new send.
- A reply into a thread the bot started forks from the answered turn's session, not from nothing.
- The observed context window drops scheduled-task prompts, so cron rows no longer crowd out the chat.
- The whapd image installs git, which its `libsignal` dependency needs, so it builds from a cold cache.

### Operator notes

- `arizuko images <instance> [--prune]` lists rootfs and kernel trees, marks the ones in use
  (`RUNED_ROOTFS_DIR`, `RUNED_KERNEL_DIR`), and with `--prune` removes the rest.
- Approvals: a hold shows one line written as the agent's request, with three buttons (spec `6/49`).
- Bundled `template/services/teled-jynx.yml` reads its own `env/<name>.env`.
  Nonempty `<KEY>_<LABEL>` in `.env` replaces `<KEY>`; empty overrides inherit the base value.
  Set distinct bot tokens so two Telegram services do not poll one bot.
- For existing GitHub sources, remove legacy `verb=message` and issue-mention trigger routes.
  Keep PR mention routes and observation fallbacks.
- Subscribe to `check_run`, `check_suite` and `workflow_run` for completed CI on assigned PRs.
  The token needs Pull requests read access. Other CI events remain observations.

## [v0.70.5] — 2026-10-18

> arizuko v0.70.5 — one progress message, and a file on GitHub
>
> The agent shows its work as a single message it keeps rewriting, and it can
> hand you a file on a pull request.
>
> • One progress message — a status is created once and edited in place,
> ending ✓ or ✗, instead of a trail of interim notices
> • Marked as reading — the message that started a turn carries a 👀 until
> the turn ends, set in one place for every channel that can react
> • Send a file on GitHub — `send_file` posts the file's text as a comment,
> and refuses a binary or an oversize file before anything is sent
> • Answers only where wanted — a GitHub comment reaches the agent when it
> names it or the assignees include it, not on every pull request
> • googd holds the Google credential — the daemon is named for the key it
> carries, not for one of the APIs it reaches
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- GitHub `send_file`: the file's text becomes a comment — caption, file name,
  then a fenced block whose fence outgrows any backtick run in the content.
  GitHub publishes no attachment API, so a binary file, a file over the 65536
  character comment cap, an unreadable file and a missing token are each
  refused before any request, naming the `github` connector instead
  (spec `6/27`).
- One turn-progress renderer in routd: `Begin`/`Update`/`End` is the only
  declarer of "the agent is working", rendered as presence and as one
  `verb=status` message edited in place (spec `6/46`).
- The 👀 mark lives once in `chanlib`, over an `ack_marks` entity, with a boot
  sweep for marks a crash left standing.
- gitd edits its own comments, verified by reading the comment's author before
  the `PATCH` rather than trusting the id grammar.
- webd renders an edit as a replace frame keyed on the chat JID.
- googd: the Google service-account credential, degrading rather than exiting
  when the key cannot reach an API.

### Changed

- gitd answers only where the comment names the bot or the conversation's
  assignees contain it. Everything else on a watched repository is context.
- `gdrid` is `googd`: the daemon holds the Google credential, and the
  credential is not Drive's. The JID stays `gdrive:<fileId>`.
- A rate-limited 403 and a timed-out thread lookup are retryable; a permanent
  refusal answers 400 rather than 502.

### Known limits

- An unmentioned comment on a watched repository still runs a turn and spends
  the model before posting nothing (`BUGS.md` `L445`).
- The observed-context window is keyed on the folder, so repository CI events
  can crowd out the conversation a turn is answering (`L442`).
- googd cannot start as a container yet: no compose fragment, and `Send`
  refuses (spec `6/45`, `partial`).

## [v0.70.4] — 2026-10-16

> arizuko v0.70.4 — the agent answers on GitHub
>
> An agent can now be mentioned on a pull request and answer there, and an
> inline review comment gets its reply under the code line it is about.
>
> • GitHub ingress and reply — a comment, review comment or review request
> reaches the agent and its answer posts back as the bot
> • Tag it for review — a review request, an assignment or an @-mention wakes
> the agent; a push or a label no longer does
> • Email reaches Gmail — emaid speaks SASL XOAUTH2, so an access token works
> where Google stopped accepting passwords
> • A failed turn says why — the agent's own last line is the reason, instead
> of the boot noise that followed it
> • The operator docs are one design system, guarded by a test that fails on a
> page-local style
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- GitHub channel: a comment, inline review comment, review or review request
  on a bound repository reaches the agent, and `reply` posts back as the
  token's own account (spec `6/27`).
- `review_requested`, `assigned` and an @-mention of the bot arrive as
  `mention`, so being asked wakes the agent regardless of recent activity.
- `GITHUB_TOKEN` on gitd enables `send_text` and the self-drop that stops the
  agent answering itself; without it gitd stays ingress-only.
- `GITHUB_APP_ACCEPTS_REPO=1` lets an App-kind source take a delivery that
  carries no installation. The secret still verifies; the binding is what it
  gives up. Set it on one instance only.
- emaid: SASL `XOAUTH2` on IMAP and SMTP via `EMAIL_ACCESS_TOKEN`. Exactly one
  of `EMAIL_ACCESS_TOKEN` and `EMAIL_PASSWORD` may be set; nothing refreshes
  the token, and a refusal stops the poller rather than retrying.
- `tests/webdocs/design_test.go` fails on a page-local `<style>`, a colour in
  a style attribute, a missing docs shell or a sidebar missing a section.

### Changed

- An inline review reply is addressed by `ReplyTo` and posts to the thread's
  root comment. The topic stays `pr/<n>`: one session per pull request.
- emaid's five auth keys (`EMAIL_TRUSTED_AUTHSERV`, `EMAIL_TRUSTED_DOMAINS`,
  `EMAIL_STRICT_AUTH`, `EMAIL_UNVERIFIED_SUBJECT_PREFIX`, `EMAIL_VERIFY_DKIM`)
  now reach the generated `env/emaid.env`. Before this they were dropped, so
  every inbound stayed untrusted and `EMAIL_STRICT_AUTH` never took effect.
- Every operator docs page draws from `hub.css`; no page carries its own
  style, and all nine sections appear in every sidebar.

### Fixed

- gitd no longer reports a transport error as not-delivered, which released
  the dedup claim and made a retry post the comment twice.
- A webhook is answered 5xx when neither routd nor retention took it, so
  GitHub's redelivery still means something.
- A GitHub token refused at boot degrades gitd to ingress-only instead of
  exiting, which used to restart-loop the whole instance.
- A failed turn reports the agent's last line; it previously kept the first
  200 bytes of the guest log, which is boot noise.
- A turn's session id is declared before the run, so a turn killed by a
  restart keeps its transcript.

## [v0.70.3] — 2026-10-14

> arizuko v0.70.3 — stop after the task
>
> Agents can end a conversation after answering, and operators can rename a
> folder subtree with a checked inventory and a recovery journal.
>
> • disengagement — explicit stops survive final prose and tool replies
> • thread mentions — bot participation in a human thread adds no automatic mention
> • engagement control — `ENGAGEMENT_TTL=0` disables automatic windows
> • folder rename — stores, files and operational links move under one mapping
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- Final prose and MCP replies respect a conversation's explicit stop. Fresh
  addressed tasks can reopen engagement; ordinary members can disengage their
  owned or current conversations without a hold approval.
- Ambient thread messages gain mention status only when the recorded root is a
  bot message. Explicit mentions, direct replies and reactions remain valid.
- Explicit zero TTL reaches routd through compose and disables automatic opening
  and renewal. The unset default is 30m. Existing windows retain their deadlines.
- Typing timer tests use controlled time. Export tests verify the member
  disengagement grants.

### Added

- `arizuko group <instance> rename <source> <destination>` supports nested
  mappings, a complete private owner inventory, collision checks, dry-run and a
  durable journal with resume and rollback. Execution requires stopped writers.
  Platform chat IDs, human identities, opaque IDs and historical text stay intact.
- `arizuko chat <instance> --folder <folder>` selects the group's MCP socket.

## [v0.70.2] — 2026-10-07

> arizuko v0.70.2 — the logs say what happened
>
> A failing turn now names its cause, the journal is readable again, and `make lint`
> and `make test` can both report a real result for the first time in weeks.
>
> • a failed turn says WHY — 27 terminal failures on sloth named no cause while the
> log on disk said "you've hit your individual spend limit"
> • 4110 fewer error lines an hour — virtiofsd was reporting the uid clamp three times
> per file operation, burying every real error in the same journal
> • `make lint` reports 0 issues — the gate could not read its own config, so 80
> findings had accumulated behind it, 6 of them the error-swallowing class it exists for
> • `make test` can pass — it ran with Go's default 10-minute per-package timeout on a
> two-core host, so it reported FAIL on a healthy tree every time
> • the guest boot budget is measured at last: p50 1.54 s against the 1.0 s gate
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- **A terminal turn names its cause.** 27 failures on sloth told the journal only
  `Turn failed (terminal)`; the reason sat three lines higher in the turn log on disk.
  `runed` builds the error from the stderr TAIL, so a reason printed earlier falls
  outside the window by construction — fixed at the producer, because every later
  consumer that keeps a tail inherits the same hole (BUGS `L397`).
- **virtiofsd stops reporting the uid clamp 4110 times an hour.** The daemon runs as
  the agent's uid with `--sandbox=none`, so each file operation tries to regain root
  and cannot; that refusal is the control the clamp exists for and nothing can act on
  it. There is no configuration that is both quiet and clamped, so the three known
  lines are counted instead of logged and one `DEBUG` summary per share survives — a
  share that STOPS reporting the clamp has lost it (BUGS `L396`).
- **`make lint` reads its own config.** The file was schema v1 and the installed
  binary is golangci-lint v2, which refuses a v1 config outright, so the static half
  of the one gate CI enforces had never reported on this code. 80 findings had
  accumulated: 50 `errcheck`, 21 `staticcheck`, 6 `nilerr`, 3 dead symbols. All are
  fixed by handling or deleting, none by `//nolint` or a new exclusion, and the
  deprecated `ReverseProxy.Director` in `proxyd` is migrated to `Rewrite` behind a
  parity test written against the old code first — `Rewrite` adds no
  `X-Forwarded-For` unless asked (BUGS `L357`).
- **`make test` can report a real result.** It passed no `-timeout`, and Go's default
  is 10 minutes of WALL clock per package while `go test ./...` runs packages
  concurrently on two cores. `routd` needs 452 s of its own and died at 600 s it
  mostly spent descheduled (BUGS `L398`).
- The release rootfs is read-only because the HOST says so, the tap carries only the
  address family its rules are written in, and a truncated turn log names how many
  lines it dropped (BUGS `L381`, `L383`, `L385`).

### Changed

- **`CONTAINER_IMAGE` is gone**, with `core.Config.Image` and `core.DefaultImage`.
  Nothing read the field: the guest boots the exported root filesystem tree
  `RUNED_ROOTFS_DIR` names. An operator who retagged an image and set it here got a
  silent no-op (BUGS `L384`).

## [v0.70.1] — 2026-10-05

> arizuko v0.70.1 — the turn starts again
>
> v0.70.0's image refused every turn: it wrote an IPv6 knob the runed container
> cannot write. The seal now reads first and writes only when the family is open.
>
> • turns start under the v0.70.0 substrate — 33 refusals in two minutes on
> sloth, none after the fix
> • the IPv6 seal still refuses a turn when the family is open and will not close
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- `sealIPv6` wrote `/proc/sys/net/ipv6/conf/<tap>/disable_ipv6` on every tap,
  and `/proc/sys` is read-only in the runed container whatever its
  capabilities, so no turn started. The tap inherits `default.disable_ipv6=1`
  from docker's v4-only network; the seal reads the knob and writes only when
  it does not read `1`, where a failed write still refuses the turn (BUGS
  `L395`).

## [v0.70.0] — 2026-10-05

> arizuko v0.70.0 — a turn runs in its own virtual machine
>
> Docker has left the turn path: every turn now boots one KVM guest, and egress
> isolation stopped being a setting an operator can leave empty.
>
> • one KVM guest per turn — runed boots the release's own kernel, exports the
> turn's files over virtio-fs and reaches the guest over vsock; the folder, the
> skills and the session history arrive at the same paths as before
> • egress cannot be off — the guest's one interface is a tap whose rules accept
> its own proxy and drop everything else, and runed refuses to start without the
> proxy binary, so `EGRESS_IMAGE` and its three companions are gone
> • no resolver in the guest — a host name is only meaningful inside a request to
> the proxy, which closes the UDP/53 side channel by construction
> • the turn's credential is the guest's vsock CID, a host-kernel fact a guest
> cannot forge, in place of the container's uid
> • 2800 lines net gone in one commit — measured, 3055 deleted against 258 added:
> the Docker runtime, the per-folder network carve, the proxy-container lifecycle,
> `RUNED_SUBSTRATE`, `CONTAINER_IMAGE` and the docker socket
> • the web server idles at 0% and a third of the memory — it watches pages with
> inotify instead of polling 48k files, and reference clones left the public tree
> • routd and dashd publish on loopback only, and the instances' host ports move
> above 49000; only proxyd faces the network
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- **The turn substrate is a KVM virtual machine, one per turn** (spec
  `6/41`). `runed` boots `qemu-system-x86_64` with the release's guest kernel by
  direct kernel boot, exports the turn's staging tree through one virtio-fs
  share, bridges the agent's MCP port over vsock and reaps every pid the turn
  started from a record on disk. No `docker run`, no per-folder docker network,
  no proxy container, no `docker.sock` in runed's service — it holds `/dev/kvm`,
  `/dev/vhost-vsock` and `/dev/net/tun` instead. `ant/` changes by zero lines and
  the mount table the agent sees is unchanged.
- **Egress isolation is a property of the substrate, not a setting.** The guest's
  only interface is one tap whose rule set accepts that guest's own egress proxy
  and drops everything else in both directions, and `runed` refuses to start when
  the proxy binary is missing. `EGRESS_IMAGE`, `EGRESS_NETWORK_PREFIX`,
  `EGRESS_UPLINK_NETWORK` and `EGRESS_SUBNET` are gone, and `arizuko create`
  writes none of them. That closes the half of BUGS `L24` which asked whether
  isolation should default on: it cannot default off.
- **`RUNED_SUBSTRATE` is gone.** One legal value is a setting that stops applying
  without saying so.
- **`CONTAINER_IMAGE` is gone**, with `core.Config.Image` and `core.DefaultImage`.
  Nothing read the field: the guest boots the exported root filesystem tree
  `RUNED_ROOTFS_DIR` names, and `make rootfs` exports it from `arizuko-ant:latest`.
  An operator who retagged an image and set it here got a silent no-op, and
  `specs/4/P` documented per-instance tags as a shipped feature. Selection is by
  tree now: export, repoint `RUNED_ROOTFS_DIR`, restart one instance (BUGS `L384`).

- **routd, dashd and davd publish on loopback.** `API_PORT`, `DASH_PORT` and
  `DAV_PORT` bind `127.0.0.1` by construction; proxyd's `WEB_PORT` is the one
  entry point from off the host. The deployed instances take their host ports
  above 49000, one block each (krons 49200+, sloth 49300+); the host-network
  shape with no port mapping stays a proposal (BUGS `L392`).
- **The web slot holds pages only.** `~/public_html` is served, indexed and
  watched in full, so a source clone or a working tree belongs in
  `~/workspace/`; migration 213 says so, and krons' and rhias' reference
  clones moved there (BUGS `L360`).

### Fixed

- vited watches the web tree with inotify instead of polling it. A write from
  another container reaches the watcher through the shared bind mount, so the
  poll bought nothing, and on krons' 48k-file tree it held the idle dev server
  at 26% of a core (BUGS `L391`). With the reference clones out of the tree the
  same server idles at 0% and 110 MB, from 20% and 232 MB (BUGS `L393`).
- A moved `STORE_HOST_PORT` reaches `env/operator.env`: the loopback line a
  previous generate wrote is generate's own and follows the port, so the host
  CLI does not keep dialling the port the store left.
- The turn's numbers all come from its SLOT. `RUNED_VSOCK_CID_BASE` gives each
  instance a window of the host's vsock space, because a CID identifies a guest to
  the host kernel and both instances were claiming 3; and the tap's name, the tap's
  /30 and the two vsock ports are then derived from `cid - CIDBase` rather than from
  the absolute CID, which had put the ports where no operator asked for them and run
  the tap subnet out at any base over 64 (BUGS `L378`, `L382`).
- The guest gets an address and a route before its init runs, on the kernel command
  line. Without them every model call hung to the turn's deadline, on a substrate
  that was otherwise working (BUGS `L377`).
- The agent's own output leaves the guest. QEMU's exit status is QEMU's, and it was 0
  while the agent had exited 1, so the one failure worth reading recorded a clean
  turn and dropped the stderr. An absent exit frame is now the error condition, and a
  log truncated at its 10 MB cap says how many lines it dropped (BUGS `L375`, `L385`).
- The guest has a `/dev/null`. `CONFIG_DEVTMPFS_MOUNT` does nothing on an initramfs
  boot — the kernel mounts devtmpfs only from `prepare_namespace()` — so `/dev` was
  whatever the cpio carried, and it carried nothing (BUGS `L374`).
- The uid clamp is the daemon's own uid. `--uid-map` needs an unprivileged caller AND
  `--sandbox namespace`, whose `/proc` mount is refused inside a container, and the
  clamped share then accepted writes from one uid while `guest-init` ran as root, so
  no bind target could be made on it (BUGS `L372`, `L373`).
- The release rootfs is read-only because the HOST says so. virtiofsd 1.10.1 has no
  read-only export flag, so the share's guarantee had rested on the guest choosing to
  mount it `ro` — and one guest that did not would write the release every later turn
  boots from, on both instances (BUGS `L381`).
- The tap carries one address family. The rule set is `iptables` and the guest kernel
  has a full IPv6 stack, so `runed` takes IPv6 off the device before the link comes
  up rather than writing a second rule set for it (BUGS `L383`).
- The reap removes the turn dir, including the `<socket>.pid` files virtiofsd writes
  beside its sockets, which nothing named: 250 turn dirs accumulated in one evening.
  A staging tree that will not unmount is reported by path and no longer keeps the
  record, because a kept record costs a CID forever (BUGS `L376`, `L362`).
- `runed` can see what it shows a guest. Every path `MOUNT_ALLOWED_ROOTS` and
  `HOST_CODEX_DIR` name is bound into runed's own container at the same absolute
  path, and the binds need AppArmor off, since `docker-default` denies `mount(2)`
  whatever the capabilities (BUGS `L370`, `L371`).
- `METRICS_ENABLED` reaches the daemons that read it, so `6/44`'s gate measures a
  counter something can scrape (BUGS `L380`).
- `make lint`, the one gate CI enforces, can read its own config. `.golangci.yml` was
  schema v1 and the installed binary is golangci-lint v2, which refuses a v1 config
  outright — so the static half of the gate had never reported on this code, in CI or
  locally (BUGS `L386`).
- `virtiofsd` was started with `--translate-uid`, a flag the packaged daemon
  (1.10.1) does not have — it answers `error: unexpected argument`. Every VM turn
  would have failed its share. The flags are `--uid-map` and `--gid-map`, now
  rendered from the same constants the precondition requires in the daemon's
  `--help`, and the operator's map is shape-checked at start (BUGS `L367`).
- The image carried neither `iptables` nor `iproute2`, so the tap's rule set could
  not be written and the tap itself could not be created. BusyBox's `ip` is on
  Alpine's PATH and has no `tuntap` subcommand, so the precondition passed on a
  binary that cannot do the job; it now proves the capability and names the package
  to install (BUGS `L369`).
- Every mount source was translated through `HOST_DATA_DIR`, which was right only
  while the docker daemon resolved it on the host. virtiofsd is runed's own child,
  so every turn failed to stage its tree — on every folder, while runed answered
  `/health`. The renderer now emits the path runed sees (BUGS `L368`).
- `AddRoute` could mint a route id another rule already held, because every writer
  that STATES an id — a restore, an archive apply, a package install — leaves
  `CounterRouteID` where it was. The rule that landed was then unaddressable, and
  it took a second rule down with it. The mint now skips a held id (BUGS `L365`).
- `route rm <id>` deleted the FIRST row carrying that id. Three readers answered
  "which rule does this id name" and two of them first-matched or swallowed the
  refusal, so the agent's `delete_route` bound its authz check to an arbitrary
  rule and onbod reported a live rule as absent. One reader now, 409 with both
  coordinates, and the CLI names the row it removed (BUGS `L364`, `L366`).

## [v0.69.0] — 2026-09-19

> arizuko v0.69.0 — the operator page checks the proof
>
> A stamped operator header is worth nothing on its own, and nine dashboards
> were taking it at face value; they check proxyd's signature now.
>
> • nine dashboards verify the transit proof — eight channel adapters and ttsd
> read `X-User-Groups` and nothing else, so anyone who could reach the port
> could send `["**"]` and get the operator page
> • a folder can hold `gh:write` — an agent whose folder was granted it can
> approve and merge pull requests with `gh`, and an operator `**` does not
> confer it
> • a person admitted to a group gets a profile — every caller of the writer
> was a test, so new people stayed nameless on every operator surface
> • gitd has a documentation page, and the docs no longer describe daemons
> that were deleted in June
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Security

- Nine operator dashboards read `X-User-Groups` and nothing else, so anyone who
  could reach the port could send `X-User-Groups: ["**"]` and receive the
  operator page. Eight channel adapters inherit one `chanlib` handler and `ttsd`
  is the ninth, so it was nine surfaces from two call sites. Both call
  `auth.RequireOperator` now, the gate every core daemon already used: the scope
  counts only behind proxyd's `service:proxyd` bearer. `chanlib` already built
  the keyset it was documented as lacking — one authd answers both the
  service-token question and the transit question — so it is exported as
  `chanlib.AuthdKeys` and injected (`L270`). Measured on krons after the deploy:
  a forged `["**"]` gets 403 from a live adapter dashboard.

### Added

- A folder can hold `gh:write`, so an agent whose folder was granted it can
  approve and merge pull requests with `gh`. Exact-action match — an operator's
  `**` does not confer it — and the PAT's own scope is the real lock.

### Fixed

- A person admitted to a group gets a user profile. Every caller of
  `CreateUserProfile` was a test, so onbod's `writeWorld` ended by renaming a
  profile that was never there and a new person stayed nameless on every
  operator surface (`L269`).
- The egress proxy and the spawn it serves can no longer be handed the same
  address.
- A dashboard route survives compose generation.
- A route's `added_by` and `added_via` survive an apply, and the round-trip test
  says so rather than counting rows (`L265`).
- `ant/Makefile` hardcoded `docker`, so `make images DOCKER="sudo docker"` built
  every image except `arizuko-ant` and still read as finished. Privilege is
  parameterized.

### Changed

- The hold tests wait for the notice rather than for the row that precedes it,
  and five copies of the same one-second poll became one wait with a budget that
  survives `-race`. The cause was a recorder writing outside its own lock
  (`L290`).
- The last SQL-era helpers have no caller and are gone.

## [v0.68.1] — 2026-09-16

> arizuko v0.68.1 — the adapter stays up so you can fix it
>
> A WhatsApp session the server ends no longer takes the daemon with it, so the
> endpoint you re-pair through is still there when you need it.
>
> • whapd stays up unpaired — `/health` says 503 disconnected and
> `/v1/pair/status` says unauthenticated, instead of the container restarting
> forever and the router failing to resolve it at all
> • an errored chat recovers — the flag clears on the next clean turn instead of
> standing for the life of the instance
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- whapd called `process.exit(1)` on a server-side logout, and `restart:
on-failure` made that a loop — 2,820 restarts on krons, and every error the
  instance reported traced to it. A logout is not a crash and not transient, and
  the pairing endpoints live in that process, so the exit took away the one
  surface that fixes it. It stays up unpaired now (`L303`). Measured after:
  restarts 2,820 to 0, and the router's probe reports `health: status 503
disconnected` instead of a DNS failure that named nothing.
- `chats.errored` had one writer and no clearer, so it reported a past minute as
  a present state and could only grow. A clean turn clears it, beside the
  circuit-breaker clear — not the cursor advance, which the failure path takes
  too (`L304`).
- Nineteen folder-scope verdicts named entities no owner declares. A second
  completeness test locks the direction the first did not cover (`L302`).

## [v0.68.0] — 2026-09-16

> arizuko v0.68.0 — one store, no second path
>
> SQLite leaves the code. Every daemon reaches its owner's tables on the
> instance's store server and nowhere else, so there is no file path left to
> point at the wrong place.
>
> • one store, not two — the branch each daemon's boot took between a file and
> the endpoint is gone, and so are the two SQL migration chains
> • an instance needs a store server — `DYNAMODB_URL` is required, and a daemon
> without one refuses to start instead of opening an empty file
> • the test suite proves the real protocol — every fixture runs against a
> DynamoDB endpoint, so a green suite is evidence about the store production has
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Removed

- `objstore/sqlstore`, `db_utils` and both SQL migration chains
  (`store/migrations`, `routd/migrations`). The DynamoDB driver is the only
  driver.
- The file branch in every opener: `store.Served`, `store.Open`,
  `store.OpenRoutd*`, `store.OpenOnbod*`, `store.Migrate`, `store.New`,
  `store.DB`, `routd.OpenAt`, `routd.Create`, `runed.OpenAt`, `runed.Create`,
  and the `SQL()` door on both owners.
- `resreg`'s column-shaped read. Every resource an owner subsystem declares is
  entity-shaped, so the SQL half of `Backend` had nothing left to read.
- `arizuko create`'s file seeding and its `store/` chown: there are no files to
  seed and no uid to hand them to.

### Changed

- `store.OpenOwner`, `store.OwnerDriver` and `chanlib.OpenAdapterStore` take no
  path. The endpoint holds the tables and the owner name says which.
- `routd.OpenMem`, `runed.OpenMem` and `store.OpenMem` reserve a private table
  namespace on the endpoint the test process dials, and `Close` drops it.
- Every test that touches a store runs against one: `dyntest` starts ExtendDB's
  development build per test binary and turns off the two delays it simulates
  for a real control plane. `ARIZUKO_TEST_DYNAMO_ENDPOINT` points the same
  suites at an endpoint that is already running.
- `go test ./... -short` takes **14 m 54 s** and is green (2 cores, one endpoint
  per test binary). It was 3 m 33 s on files; a fixture now makes its owner's
  thirty-three tables instead of opening a file, which is what the minutes buy.

### Fixed

- `arizuko create` needed a store server that cannot exist yet, so a fresh
  install failed at the first command. `create` makes the instance's FILES and
  declares the `--product` choice; routd's own boot writes the `main` row, its
  floor and its default tasks (`L300`).
- slakd's watchdog counted its own shutdown as a dead token, so a clean SIGTERM
  reached `os.Exit(1)` instead of returning.
- dashd carried `database/sql` for three optional strings whose `Valid` half
  nothing read (`L291`), and a `*sql.Tx` parameter threaded through nineteen
  store functions that could only ever be nil (`L301`).

### Operators

- **An instance with no `DYNAMODB_URL` cannot run this release.** Its daemons
  exit at boot naming the missing endpoint. Move the instance to a store server
  first (`INSTALL.md` § The store server); an instance still on files keeps
  running on the image it already has.

## [v0.67.0] — 2026-09-13

> arizuko v0.67.0 — the store is a service
>
> Your instance's data now lives on a DynamoDB-protocol server instead of
> SQLite files on the box, so it can run on a managed store and every daemon
> reaches only what its own key allows.
>
> • the store is a network service — one server per instance, tables per owner,
> a bounded key per daemon; the same driver points at Amazon DynamoDB
> • message search runs in the router — no full-text engine under it, and the
> grammar is terms, "phrases" and -term
> • the gateway owns spend — one ledger, enforced on the request
> • migration is hand-driven — the migrate subcommands are gone
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Security

- **A stamped identity header now needs proxyd's proof behind it.** Every
  daemon dashboard accepted `X-User-*` from any caller that could reach its
  port, so a forged header reached the operator surface directly. `X-User-*`
  is trusted only behind proxyd's `service:proxyd` ES256 bearer
  (`auth.ProxydTransit`). Five tests asserted the hole was correct behaviour;
  they are gone.
- **A reply target resolves inside its own chat only.** `MessageByID` and
  `TopicByID` matched on the message id alone, so a reply could address a
  message in another tenant's chat. Both are scoped by `chat_jid`.
- **Approving a held call now re-issues it.** `/approve` answered "the agent
  will re-issue it" and nothing happened, on every platform. `messages.timestamp`
  is compared as text and was written with a layout that strips trailing zeros,
  so the re-issue trigger sorted behind the cursor that had to pick it up — and
  a cursor only moves forward. `core.TSLayout` is now the one write layout for
  every compared timestamp column, and migration `0044` pads the rows already
  stored (BUGS `L97`).
- **The agent container holds a key scoped to its own turn** (spec `6/23`).
  routd mints a gateway key per turn, bounds it by the folder's remaining daily
  budget and the run's ceiling, and deletes it when the turn ends. Cost comes
  from the gateway's own spend log; the agent's self-reported number is a log
  line, not a billing row.
- **Two connectors can no longer share a tool name in silence** (spec `6/19`).
  A later source shadows an earlier one and says so; a duplicate inside one
  source is an error. routd refuses to start on a connector file it cannot
  load, rather than dropping every external tool with a warning.
- **proxyd's identity answer is one declaration** (spec `6/22`). The
  forward-auth endpoint and the Caddyfile renderer read the same header set, so
  a fronting proxy cannot copy three of four and leave every caller nameless
  while returning 200.

### Changed

- **An instance's store is a network service** (spec `6/42`). Every owner —
  routd, runed, authd, onbod and each adapter — lives on ONE DynamoDB-protocol
  server per instance, reached over TLS, with tables named `<owner>.<entity>`.
  `DYNAMODB_URL` is the switch: set it and no daemon opens a file. The
  deployment is ExtendDB over PostgreSQL, both containers with their data under
  the instance directory; the same driver points at Amazon DynamoDB unchanged,
  so the store can be a managed service instead of a disk. Each daemon signs as
  itself with its own access key under a policy bounded to the owners it
  reaches, which is what the per-owner bind mount used to do. Migration is
  hand-driven: the ten `migrate-*` subcommands are gone and nothing replaced
  them, because an instance moves once, under an operator who watches it.
- **Ranked message search runs in the router, with no full-text engine under
  it** (spec `6/42` §8). `find_messages` answers from an in-memory BM25 index
  routd rebuilds from the store at boot — 260 ms and 19 MB for krons' 24,296
  messages, with the same top ten as FTS5 on twelve measured queries. The
  grammar is terms, `"phrases"` and `-term`; a search during the boot walk is
  refused with "index warming" rather than answered empty, because an empty hit
  list reads as "no such message". `store` issues no SQL statement at all now.
- **The model gateway owns spend; arizuko stores none** (spec `6/39`).
  A second ledger can only agree, lag, or lie, so there is one number and
  LiteLLM holds it. A folder is a gateway team by identity — the folder path is
  the `team_id` — and its `cost_cap_cents_per_day` is that team's one-day
  budget, so the cap is enforced on the request itself rather than by a sum
  arizuko kept: over budget, the gateway answers 429 and the call never reaches
  a model. The caller rides the turn's key as `user_id`, set by routd, so the
  spender cannot choose whose budget it spends. The pre-spawn gate is a single
  `GET /team/info` doing three jobs: it creates the team a turn's key needs to
  exist at all, converges its budget on the operator's cap, and reads the spend
  its refusal quotes. `cost_log`, `SpendTodayFolder`, `SpendTodayUser`,
  `log_external_cost` and `POST /v1/cost` are gone; `/v1/cost`,
  `/v1/cost/summary` and `/dash/usage/` read the gateway. An instance with no
  gateway has no meter and every surface says so instead of showing a zero — a
  cap set there is enforced by nothing, which routd logs at ERROR.
  Migration `0046` RENAMES `cost_log` to `cost_log_archive`: those rows are the
  only copy of what was spent before the gateway metered anything, and the
  rename also makes any writer left behind fail loud instead of quietly
  starting a second ledger.
- **Every daemon opens its database through one opener** (spec `6/37`).
  `db_utils` owns the pragma set, and `authd` now fails to start when it
  cannot enter WAL mode rather than logging a warning and serving on.
- **proxyd is cut to the half no off-the-shelf proxy can do** (spec `6/22`).
  Routes are rows, `arizuko proxy-config` renders a Caddyfile from them, and
  `/auth/forward` answers who the caller is so Caddy or Traefik can front the
  stack. proxyd keeps the folder and `acl` scoping, which is the part nobody
  else has.

### Added

- **GitHub arrives as a channel, not a special case** (`gitd`, spec `6/27`).
  Webhook deliveries become inbound messages through the same `chanlib`
  surface every adapter uses; `github_sources` registers a repository or an
  org and the JID grammar carries it.
- **`mcpfw`: a standalone MCP tool-call filter** (spec `6/12`). A transparent
  proxy in front of a third-party MCP server, deny-wins and default-deny,
  with zero arizuko imports — usable outside arizuko.
- **A package declares what it needs from `.env`** (spec `5/28`). A manifest's
  `env` section names a key as `generate` (minted at install), `default`
  (derived every generate) or `required` (the operator must set it, and
  install refuses until they do). A package installs with working defaults, or
  it refuses before the first write — never installs and then will not start.
- **`substrate`: declare what a substrate can do, and degrade loudly**
  (spec `6/25`). A profile states backend, persistence, sessions and egress;
  what is delivered is reported against what was declared, with the reason.
- **Traffic no route claims is held and listed** (spec `6/35`), at
  `GET /v1/routing/unrouted`.

- **The model gateway: the agent container stops holding the real model
  credential** (spec `6/23`). Set `MODEL_GATEWAY_URL` and
  `MODEL_GATEWAY_KEY` and every spawn talks to a gateway that holds the
  credential, meters the spend and logs the traffic; the container carries
  only a virtual key. One declaration, three readers — `claude` takes an env
  pair, `codex` a `-c` provider block, `pi` a `registerProvider` override.
  Unset is the default and byte-identical to before.
  `arizuko packages <name> add litellm` ships the gateway itself, and its
  JSON log lines join `journalctl -u arizuko_<name>` with every other daemon.
  Which credential the gateway holds matters: an API key works for all three
  harnesses, while a subscription token keeps plan billing only for
  first-party clients — measured, `pi` gets a 400 from Anthropic and needs
  extra-usage credits or an API key.
- The configured gateway host joins each spawn's egress allowlist by
  construction. Egress isolation would otherwise deny it and every turn
  would fail with no model call, on an instance that looks correctly
  configured.

### Fixed

- **A bot reply could not be written to a served store at all.** The write that
  says "this chat exists" names no attribute, and the driver rendered it as an
  empty update the server refused — which took the whole batch, and with it
  every agent reply. It renders as the removal of a name the model never
  writes, and the conformance suite pins it on both drivers (BUGS `L292`).
- **An operator write could land in a file no daemon reads.** The store door
  branches on `DYNAMODB_URL`, and `send`, `route` and their siblings resolved
  an instance's directory without loading that instance's environment, so on a
  served instance they wrote to SQLite and reported success. Naming an instance
  loads its environment (BUGS `L294`).
- **The agent never saw reply excerpts or its own user memory file.** Both
  were built and neither reached the prompt: 374 of 374 messages on one
  instance, 2146 of 2146 on another.
- **`PERSONA.md` reaches the system prompt.** `SYSTEM.md` replaces the base
  prompt, `PERSONA.md` appends to it, so a group adds voice without restating
  the platform contract.
- **Every adapter dashboard 404'd.** The route mounted under the channel name
  while proxyd routed the daemon name.
- **A cross-channel reply reference no longer breaks a Discord thread post.**
- **`connectors.toml` refuses an unknown table or transport** instead of
  loading nothing and looking healthy.

### Changed

- **One `[[connector]]` block for every external tool source** (spec `6/19`).
  `connectors.toml` carried two block shapes read by two loaders —
  `[[mcp_connector]]` for a remote MCP server and `[[ext]]` for a REST API. They
  are now one block with `transport = "mcp" | "rest"`. **The `[ext.auth]`
  vocabulary is gone**: `method`, `secret`, `secret2`, `header`, `header2`,
  `param` — six fields for one idea, with a hardcoded ceiling of two credentials
  that porkbun already sat on. In its place, the `{secret:KEY}` placeholder the
  MCP connector already used, now usable in three sinks: `headers`, `query` and
  `body`. A bearer is a literal prefix rather than a mode, so a provider with an
  unusual scheme needs no new case, and a provider with four credentials is
  written like one with one. No instance in the fleet had a `connectors.toml`,
  so the only files that moved are the four built-in DNS providers.

### Added

- **Sign in through Dex** (spec `6/22` step 4). Set `DEX_ISSUER` +
  `DEX_CLIENT_ID` (+ `DEX_CLIENT_SECRET`) and the login page offers `/auth/dex`:
  Dex authenticates against its connectors and authd maps the ID token's
  `federated_claims` to the same `<connector>:<id>` principal the native
  callback would mint, so a grant row serves either login path. The folder claim
  and scope snapshot stay authd's. Unset, nothing changes.
- **An approval now BLOCKS the call it gates, and buttons answer it** (spec
  `5/19`). A `hold:mcp:<tool>` rule used to let the agent report "waiting" and
  finish the turn, so an approval typed a minute later reached an agent that had
  already moved on. The suspended call now waits inside the turn (`HITL_WAIT`,
  default 10m) and the operator's yes takes effect where it was asked. The
  non-blocking shape is still there for a rule that wants it — write the row with
  `effect='async'`. Exactly one of the waiter and the agent runs an approved
  call, never both.
- **React ✅ or ❌ to a held notice and that is the verdict** — on every platform,
  including the ones with no buttons at all. A reaction already arrives as an
  ordinary inbound naming the message it targets, so this needed no adapter
  change: routd rewrites it into the `/approve <id>` it stands for at ingest, and
  it meets the same operator gate as a press or a typed command. 👍 and 👎 are
  deliberately NOT verdicts — they are ordinary social reactions, and reading one
  as "run the gated call" is an approval nobody gave.

- **The held notice carries Approve / Reject / Always buttons** — natively on
  Telegram, Discord and Slack, folded into typable text everywhere else, so the
  prompt is answerable on every channel. A button's data is the command it
  replaces verbatim, so a press and a typed `/approve <id>` are the same inbound
  text under the same operator gate: no token in the notice, no button-only path
  to a verdict. Slack needs its app's Interactivity Request URL pointed at
  `/slack/interactivity`; WhatsApp takes the fold, because Baileys ships no
  button-send builder (WhatsApp reserves native buttons for the Business API) —
  a press from any source is still read by its id.

- **A turn authorizes on two axes: the folder it was routed to AND the person who
  spoke** (spec `5/33` §"Two axes", BUGS `L147`). Until now every agent tool call
  authorized as the destination alone — the attested sender was computed for the
  budget gate and thrown away, so a grant could name a folder but never a person.
  `auth.Caller` now carries `Route` (the destination, which confers in full)
  beside `Principal` (the sender, whose grants apply only inside that folder's
  subtree, and only for an action named exactly). Write an `acl` row against a
  sender and their grants reach the turns they trigger, in the folder they are
  speaking in and nowhere else. **Nothing changes for anyone unpaired**: a sender
  matching no row contributes nothing, which is 163 of the 164 senders on the
  reference instance. Two bounds keep the union from becoming a way to borrow
  authority in a shared chat — reach stops at the conversation's own subtree, and
  a `*`/`admin` row never confers through it, because raising a turn by identity
  already has an explicit, one-shot mechanism in `/root`. Deny is bounded by
  neither: a deny row on a person refuses the turn they triggered, which is the
  first per-person restraint the model can express.

- **`arizuko talk` — a terminal conversation with the agent** (spec `6/26` gap 1).
  `arizuko talk` opens a REPL, `arizuko talk -p "what broke?"` runs one turn and
  exits, `-p` alone reads the prompt from stdin, `@work` picks a chat and `-t
bugfix` picks a thread. The client authenticates with an authd-minted ES256
  bearer and CHOOSES its destination, so one config reaches every folder its
  subject holds: `-g`, else a `group` key, else the only reachable folder, else
  an error listing them. It holds no DB handle and takes no instance argument —
  it POSTs `/mcp` (`list_groups` + `send`) and reads the round off
  `/me/chats/<folder>/<thread>/sse` through the PUBLIC proxyd URL, so it runs
  from a second machine. `-p` is ONE ITERATION of the REPL loop, not a second
  path into the queue. Config is `~/.config/arizuko/talk.toml`, refused unless
  mode `0600` — the reason `psql` refuses a group-readable `.pgpass`.

- **The `always` verdict on a held tool call** (spec `6/26` Decision 5). Answering
  a held call with `always` approves it AND writes the skip-approval row that
  stops arizuko asking again for that exact shape — one transaction, so a crash
  cannot leave a call approved with no standing rule. Three faces, one renderer:
  `/always <id>` in chat, `standing=true` on the existing
  `POST /v1/pending_actions/{id}/approve`, and a button on `/dash/approvals/`.
  The notice states the rule it will write, and the writer writes exactly that
  matcher — a surface cannot record a narrowing it did not display.
  `never` deliberately does NOT ship: `acl` rows carry no verdict identity, so
  nothing could later tell a `never`'s tool deny from standing policy.
- **`add_acl` and `remove_acl` can write and drop a SHAPED row.** `grantACLTx`
  inserted `params` and `predicate` as empty literals, so no argument-narrowed
  rule was expressible through the agent or REST face at all. Both writers now
  take a `core.ACLRow`, so the `auth.Delegate` candidate and the row actually
  written are one value from one builder. `revokeACLTx` matches `params` exactly
  rather than assuming `''`. New `auth.ValidateParams` refuses a spec the
  evaluator would read differently from how it is stored.

### Changed

- **One MCP surface behind two doors; the token vocabulary is gone** (BUGS
  `L139`). `POST /chat/<token>/mcp` served `send_message` / `get_round` /
  `get_round_status` while `POST /mcp` served `list_groups` / `send` /
  `get_history` — two names for one queue, so a client author had to know which
  door they came through before they could name a tool. Both doors now call the
  same builder: a route token authenticates an ANONYMOUS principal whose
  destination set has exactly one element, so `list_groups` returning a single
  row IS the pinned link, said in the language the surface already speaks.
  `list_groups`, `send` and `get_history` are the only names; `webd/chat_mcp.go`
  is deleted. **The tool names change and no known client breaks**: no JS calls
  them (the widget is plain POST + SSE, `webd/static/` holds only `style.css`),
  and the one Go client — the `SMOKE_E2E` end-to-end test — moves to the
  blocking `POST /chat/<token>?wait=` surface, which this change does not touch.
  The token, `route_tokens`, the per-link `context`, `target_folder` and every
  non-MCP `/chat/<token>/` browser surface are UNCHANGED — the token is still the
  only way a caller with no account becomes a principal. A route-token caller
  cannot reach any folder but its own, and not its subfolders either
  (`auth.MatchGroups` is segment-wise); both are pinned by test.

- **MCP connectors are HTTP endpoints, not subprocesses** (spec `5/13` shape 2,
  BUGS `L132`). The connector spawned a stdio subprocess inside routd, whose
  image is static Go binaries — no node, no npx, no `github-mcp-server` — and
  routd holds no docker socket by design. Every command
  `template/connectors/github.toml` offered was therefore dead, and no instance
  ever configured one. A `[[mcp_connector]]` block now takes a `url` and a
  `headers` map, and the broker renders the same `{secret:KEY}` placeholders
  into request headers instead of a process environment. Both shipped
  connectors point at hosted servers that exist:
  `https://api.githubcopilot.com/mcp/` and `https://mcp.buildkite.com/mcp`.
  Nothing around the transport moved — the broker still narrows the folder's
  secrets to the connector's declared keys, still writes `secret_use_log`, and
  still scrubs secret values out of the result.
- **Connector catalogs are discovered per folder.** A remote MCP server
  authenticates `tools/list` (GitHub's answers `401`) and the credential is
  folder-scoped, so routd's boot — which has no folder — dials nothing.
  Each turn's socket build discovers with that folder's credential through the
  same audited broker seam a call uses. A connector that cannot be reached
  registers no tools and is logged at error; it never fails the turn.
- **A connector endpoint must be `https://`**, refused at load rather than at
  first call, because the credential now rides in a header.

  MCP's own OAuth 2.1 becomes reachable with this change — the spec says an
  stdio server "SHOULD NOT" use it and takes credentials from the environment —
  but it is NOT wired: connectors authenticate with the broker-resolved static
  token, which for GitHub may be a PAT or a `5/15` surrogate token. What remains
  is recorded in `5/13` §"OAuth is the next step, not this one".

  **Breaking for operators with a `connectors.toml`:** replace `command` /
  `env_template` / `scope` with `url` / `headers`. No instance in the fleet has
  the file, so nothing live is affected.

### Fixed

- **The agent's operating manual told it that every line it writes is delivered;
  only the LAST one is** (BUGS `L149`). `ant/src/claude.ts` reads the harness's
  `result` field, which carries the final assistant message alone, so any text
  written before a tool call never left the container. Meanwhile `ant/CLAUDE.md`
  stated the opposite and separately asked the agent to close a tool-using turn
  with a one-line confirmation — so an agent that answered a question, filed the
  answer to its diary, then closed with "done" shipped the receipt and destroyed
  the reply. Measured on the reference instance: **34 destroyed answers across 16
  chat sessions**, the largest 2195 characters delivered as 355. Nothing looked
  wrong from outside — `status` was `sent`, `errored` was `0`, and the platform
  returned a real message id for the truncated text. `ant/CLAUDE.md` now states
  the contract that exists: make every tool call first, write the answer once at
  the end, and never close a turn with a receipt for an answer you already wrote.

## [v0.66.0] — 2026-08-29

> arizuko v0.66.0 — a credential for the CLI the agent drives, and fourteen fixes
>
> An agent can now hold a real token for a tool it runs in its own shell, every
> harness enforces the same policies, and a queue-wide re-verification closed
> fourteen defects — several of them cross-tenant.
>
> • `gh` works — one named secret per `shell:env:<KEY>` grant, nothing implicit
> • codex and pi get the skill guard, the tool log and mid-turn steering
> • folder containment is one exact predicate; a folder named `%` reads nothing
> • the egress proxy no longer follows a redirect on the caller's behalf
> • a group born on any surface can speak, and five daemons drain on SIGTERM
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- **An agent can hold a credential for a CLI it drives itself** (spec `5/13`
  §Shell credentials, BUGS `L132`). A capability credential was broker-only,
  and the broker needs a tool name to resolve for — so `gh`, which is a `Bash`
  call, had no way to authenticate. marinade's `secrets` table has held
  `folder|atlas|GITHUB_TOKEN` since June while two gates refused it. A
  `shell:env:<KEY>` acl row now names one secret that may enter the container
  env: `arizuko group <inst> grant 'folder:atlas' 'atlas'
'shell:env:GITHUB_TOKEN'`. No row, nothing crosses — and an operator's
  `(*, **)` row does not confer it, because the action is matched exactly.
  Model credentials are excluded even under `shell:env:*`.
- **`ghWriteGate` refuses the GitHub writes an agent must not make** — `gh pr
review --approve`, `pr merge`, `pr create`, `release create`, `repo
create/delete` — on every segment of a command chain, on all three harnesses.
  It is defence in depth, not the lock: scope the token at GitHub, since a
  shell credential can be spent with `curl` too.

- **Every harness runs arizuko's capabilities, not just claude** (spec `6/7`,
  BUGS `L59`). The skill guard, the tool log and mid-turn steering used to be
  claude SDK callbacks, so codex and pi ran with none of them. They are now
  harness-neutral policies in `ant/src/policy.ts` plus one `BINDINGS` table,
  and three renderers read it: claude SDK callbacks, a generated
  `$CODEX_HOME/hooks.json`, and a pi extension loaded with `-e`. Verified end
  to end on codex 0.147.0 — a skill carrying `curl … | bash` is quarantined.

- **Release announcements reach chats again** (BUGS `L89`). They had been silent
  since 2026-06-11 for four stacked reasons: the image did not carry
  `CHANGELOG.md`, so the announce step had nothing to read; no route on any
  instance carried the `#announce` fragment the v0.59.0 opt-in requires; the
  destination was built by treating a route's `room=` as an address, which it is
  not (`chat_jid` is the whole JID, `platform`+`room` are its halves); and with
  no destination the step still stamped `~/.announced-version`, recording the
  non-delivery as delivered. The image now ships the changelog, the step builds
  `<platform>:<room>`, and zero destinations is an error instead of a silent
  success.

### Fixed

Fourteen defects, from a re-verification of every open `BUGS.md` entry. Each
fix ships with a test that fails when the fix is removed.

- **A folder's messages, audit trail, routes and errored chats stay its own**
  (`L122`). Six read paths still wrote folder containment as SQL `LIKE
?||'/%'`, which is case-insensitive and treats `_` and `%` as wildcards —
  and `isValidFolder` permits all three in a folder name. A tenant placed at a
  folder named `%` read every other tenant's message content; a `Coach`/`coach`
  pair, which a live instance has carried, read each other. All six now call
  `groupfolder.SQLSubtree`, the exact predicate the cascades already used.
- **The egress proxy does not follow a redirect for the caller** (`L109`). The
  allowlist ran once, on the first request line; every later hop met only the
  address-class dialer check, so one allowlisted redirector reached any host.
  The 3xx now goes back to the client, which re-issues the hop through the name
  policy.
- **`add_acl` validates the row it actually writes** (`L93`). The gate built its
  candidate with the effect hardcoded to `allow` while the write took the
  caller's own `effect`, so `auth.Delegate`'s ban on delegating a `deny` never
  saw one — an un-delegated power to disable another principal.
- **A new group can speak** (`L119`). The `folder:<f> → role:member` edge lived
  in one of four creation surfaces, so a group made by the CLI, by dashd or by
  web onboarding matched zero allow rows and came up with no messaging tools at
  all. `store` owns the write now, and the other three call it inside the
  transaction they already had.
- **The operator can manage proxyd routes again** (`L100`, authz half). authd
  mints the JWT sub as `user:<id>` and `acl` rows store bare subs, so every
  `proxyd_routes` action was denied for every operator — and webd's five
  `routes.*` tools with it.
- **A folder's own log directory is read-only at any depth** (`L115`).
  `main/logs` was protected and `main/trading/logs` was not, so anyone scoped to
  `main` could delete a child folder's logs over WebDAV.
- **webd answers folder containment the same way every other surface does**
  (`L101`). Its own predicate was wider than `auth.MatchGroups` (scope `atlas`
  reached `atlas/content`) and narrower (`atlas/**`, what world creation writes,
  matched nothing), so a creator was refused their own portal.
- **A stringified numeric tool argument is honoured** (`L123`). MCP dropped
  `{"limit":"50"}` silently and the handler read its own default, while REST
  parsed the same value — one call, two answers.
- **A suffixed chat token can be revoked by its own command** (`L52`). The owner
  folder was parsed out of the JID rather than read off the row, so
  `web:<folder>/<suffix>` yielded a folder that matches nothing and every such
  token was a standing credential.
- **A `chat_jid=web:*` route rule is refused on both writers** (`L57`). It can
  never fire, and `inspect_routing` annotated it as if it governed.
- **Five daemons drain on SIGTERM** (`L127`). `authd`, `onbod`, `routd`, `runed`
  and `ttsd` armed the signal handler after their listener, so a signal in that
  window killed the process with the shutdown below it never run. `tests/shutdown`
  reads the ordering from source for all nine daemons.
- **One retry layer at a rate limiter, not two** (`L124`). reditd wrapped
  chanlib's 429 retry in its own: nine requests for one logical call.
- **A create call retries a 429, never a 5xx** (`L108`). bskyd, reditd and linkd
  replayed posts that carry no idempotency key, so a lost response double-posted.
- **`make test-race` finishes** (`L26`). The documented pre-tag gate died on go's
  10m per-package default; `store` needs 856s and `routd` 612s. 0 races.

### Changed

- **`Harness.run` takes a turn and nothing else.** Steering was a closure passed
  to all three occupants and read by one; a closure cannot cross into codex's
  hook subprocess, so the queue is a file both sides reach.
- **The skill rescan binds to every tool.** codex writes with `apply_patch`, not
  `Write`/`Edit`, so a write-tool matcher never fired there. The rescan does not
  care which tool wrote the file, which is why it is the row that catches it.

## [v0.65.0] — 2026-08-21

> arizuko v0.65.0 — three agents, one contract
>
> Your group's container can now run Claude Code, codex or pi behind the same
> arizuko contract, and two long-silent context bugs are fixed.
>
> • codex and pi join the agent contract — pick one per instance with ARIZUKO_BACKEND
> • codex resumes its own session, so turn two is no longer blind
> • codex shows interim ⏳ status — it showed none before
> • a re-fed turn keeps its ambient context instead of losing it
> • the guard that scans skills is now one function, not three that had drifted
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- **The agent contract has a second and third occupant: `codex` and `pi`
  backends.** Spec `6/7`'s harness seam is now real code: `ant/src/backend.ts`
  is one requirements-shaped interface (`Turn` in, `Frame`s out, one `run()`
  per harness, a `HarnessProfile` declaring capabilities; continuity travels
  as an opaque token, a resume miss as `retryFresh`) with
  one file per backend. `codex.ts` drives `codex exec --json` — arizuko tools
  reach it through its native MCP client (`-c mcp_servers.*` → the gated
  socket), skills through a prompt index on top of codex's own `$HOME`
  discovery. `pi.ts` drives `pi -p --mode json` — native Agent-Skills loading
  via `--skill`, no MCP client, so the terminal frame is its only delivery.
  **codex resumes its own rollout**: a turn persists one under `CODEX_HOME`
  and `codex exec resume <thread_id>` continues it (measured against
  codex-cli 0.147/0.148 — a resumed turn recalled a word given only in the
  previous turn, on 29,184 cached input tokens). The group layer
  (episodes/diary/work) remains the continuity that survives a harness swap,
  because no backend replays another's transcript. The `5/23` skill-guard moves to load time for
  both (`skills-scan.ts` — same pattern table, second hook point): a blocked
  skill is excluded from what the connector loads. Select with
  `ARIZUKO_BACKEND=codex|pi` in the instance `.env` — `buildArgs` now emits it
  as real container env, closing the omission that killed the first
  second-backend slot; unknown values fail the turn loudly. The `pi` CLI is
  baked into the agent image (codex already was). anteval gains a `contract`
  dimension (`fresh-context`, smoke): `/new` in the case prompt itself proves a
  turn works on an empty transcript. Conformance matrix — what each backend
  can and cannot do — in `specs/6/7` § "The harness seam".

### Fixed

- **An elevated `/root` turn's own marker never reached the chassis.**
  `ARIZUKO_IS_ROOT` was written only into `settings.json`'s env block, which
  the SDK subprocess reads and `ant` does not, so the check that keeps a root
  turn from adding the shared read-only tree read undefined on every turn.
  `buildArgs` emits it as real container env now, always — `"1"` or empty — so
  the value is present-and-false rather than absent-and-ambiguous, the shape
  that hid the same class twice before (BUGS `L60`).

- **A re-fed turn no longer loses its ambient context.** The per-topic observed
  cursor advanced while the prompt was being rendered — before the container
  spawned. Every failure after that point re-feeds the batch (transport
  failure, the busy backoff, runed refusing admission at capacity), and the
  re-fed turn rebuilt its prompt against a watermark the first attempt had
  already consumed, so the observed window was read once and lost. Under
  `L55`'s starvation that was near-constant. The render reports the watermark
  now and writes nothing; the dispatch applies it on the same success path that
  advances the message cursor (BUGS `L58`).

- **codex streamed no interim `<status>` at all.** The runtime extracted
  status text from claude's raw message shape (`message.content[]`), which
  codex's `{item:{text}}` events do not have — so a long codex turn showed the
  user nothing until the end. Interim text now rides the seam's status frame
  and the chassis extracts `<status>` blocks at one site for every backend.

- **anteval cases stopped inheriting the eval chat's history.** The topic-fork
  repair (BUGS `L54`) made every case topic's first turn fork the eval
  folder's main session, so each case answered in front of every prior run's
  transcript — the cross-case contamination per-case topics had removed came
  back. `anteval run` now requires `--folder` and resets the root session
  before every case (a steer-consumed `/new`, held until the session is
  observably gone); a baseline that will not clear aborts the run loudly. A
  new `continuity` dimension (`knowledge-outlives-transcript`) proves group
  knowledge reaches a transcript-less isolated turn, and the fork/resume
  contract routd shares with the agent is pinned end-to-end in
  `tests/feat_continuity_test.go`.

- **A route shipped in a release now reaches an instance that already exists.**
  proxyd's route table arrived as a `PROXYD_ROUTES_JSON` env var that proxyd
  read only while the table was empty; once an instance had booted once, every
  route added to a later release was ignored forever. krons was running 12 of
  the 18 routes arizuko ships — `/invite/`, `/pair/`, `/me`, `/me/`, `/panel/`,
  `/dash/onbod/` and `/dash/timed/` all answered as if they did not exist, with
  every health check green. `arizuko generate` now writes the routes as rows and
  the env var is gone. Each row records an owner: the ones arizuko ships are
  rewritten by every generate, and a route you create through
  `/v1/proxyd_routes` (or the `/dash/proxyd/` page) is yours — generate leaves
  it alone, at any path. To take a shipped path over, delete it and add your
  own; editing arizuko's row in place is refused with 409, because that edit
  would only survive until the next deploy (BUGS `L45`).
- **A compose fragment that has fallen behind the catalog now says so.** It was
  only ever replaced when byte-identical, so a fragment written by an older
  version looked like an operator edit and froze — every mount and env var
  added since an instance was created silently never arrived. `generate` names
  each frozen file now (BUGS `L41`, `F53`).
- **One anonymous chat visitor no longer rate-limits the next.** The DoS shield
  on `/chat/` and `/hook/` keyed on the connection's peer address, which behind
  an edge proxy is the same value for everyone, so the whole world shared one
  `CHAT_ANON_DOS_RPM` bucket. It keys on the client now. A forwarding peer
  missing from `TRUSTED_PROXIES` also warns once, instead of silently
  collapsing the shield, the audit source IP and the anonymous sender identity
  into a single value (BUGS `L40`, found by anteval).
- **A product's skill lands where the agent reads it, on both seed paths.**
  `--product` copied `skills/<n>/` to the group root and `products apply`
  relocated it under `.claude/`, so the more prominent command seeded a dead
  skill. Both seeders share one placement rule now (BUGS `L37`).
- **Handing an asset between two products in one mix no longer deletes it.**
  The stale-asset check ran per product against its own hashes, so identical
  bytes from a new provider read as the old provider's clean leftover. It takes
  the mix's union now, which also removes the false "edited locally" warning
  (BUGS `L34`).
- **`packages install` names every grant it applies** — effect, principal,
  action and scope, not a count. Files and routes are inert until `generate`; a
  grant is live on landing (BUGS `L36`).

### Changed

- **Every agent turn now gets its own egress proxy, holding only that
  folder's allowlist.** One shared proxy used to serve every container,
  telling them apart by source IP from a registry runed wrote to at spawn
  and deleted from at exit. If runed died in between, the entry outlived
  the container — and Docker reuses addresses, so the next tenant on that
  address inherited the previous folder's reach. There is no registry now,
  so there is nothing to go stale: the allowlist is baked into a proxy that
  is started before the container exists and dies with the turn. A proxy
  that fails to start fails the spawn; nothing falls through to an
  unfiltered container. Your `network_rules` are untouched and mean exactly
  what they meant. **Upgrading an instance that runs crackbox today**: run
  `make images`, replace `CRACKBOX_ADMIN_API=...` with
  `EGRESS_IMAGE=arizuko-egress:latest` in its `.env`, then
  `arizuko generate` and restart — runed refuses to start on the old var
  rather than quietly spawning unfiltered. Spec `specs/6/24`.

- **crackbox is now a local-development command, not a proxy daemon.** The
  proxy it used to run is its own piece (`egress/`), the KVM sandbox
  library it carried is another (`sandbox/`), and `crackbox run` is what
  composes them on your own machine. Production runs `egress` and never
  runs `crackbox`. Gone with the shared design: `crackbox proxy serve`,
  `crackbox state`, the admin API, the client library, transparent
  interception, SNI peeking, the DNS filter and `~/.crackboxrc`.

- **A product may no longer ship `tasks.toml`** — it is refused like
  `migrations/` and an `mcpServers` key. Nothing ever read it, while `5/21`
  told authors it seeded scheduled tasks. A scheduled task is a
  `scheduled_tasks` row created through `schedule_task`, the dashboard or
  `POST /v1/tasks` (BUGS `L35`, spec `5/28`).
- **The product catalog documents every shipped product.** Six templates had no
  page and four pages had no template; the six are written and the four say they
  are shapes. A test holds the two sets together (BUGS `L38`).

## [v0.64.0] — 2026-08-15

> arizuko v0.64.0 — phase 5 closed, and the delivery paths that were quietly lying
>
> Every phase-5 spec is shipped and re-verified against the code. The fixes that
> matter are the ones where a daemon reported success it had not earned.
>
> • The web chat no longer hangs — the SSE key is read from the chat, not derived from a token
> • `inspect_routing` no longer shows an agent other folders' routes
> • whapd stops reporting a WhatsApp send it never made; a rate limit now reaches you instead of silence
> • Products carry their own live tests, run by arizuko's own eval harness
> • A product may no longer ship payloads nothing reads — they refuse instead of applying silently
> • Slack and Discord retain an inbound routd rejected, so a deploy no longer drops it
> • A dead-lettered message is readable and replayable instead of only countable
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- **HITL firewall: hold a tool call until a human approves it (spec `5/19`).**
  Mark a tool with a `hold:mcp:<tool>` rule — optionally narrowed by argument,
  e.g. only when `host=*.prod.example.com` — and the agent's call suspends
  instead of running. The chat gets `⏸ mcp:delete held for approval (id ab12)`
  and an operator answers `/approve ab12` or `/reject ab12`. On approval the
  **original agent** re-issues the call in its own next turn, so it runs with
  that agent's container, session, grants and secrets; nothing executes out of
  turn. The release is one-shot, and re-issuing with different arguments is
  held again — you approve a call, not a permission. Review from the dashboard
  too: `/dash/approvals/` lists every held call with its full arguments and
  per-row approve/reject (the portal banners the count), riding the same
  funnel over `GET /v1/pending_actions` +
  `POST /v1/pending_actions/{id}/approve|reject`. A folder with no hold rules
  is unchanged.
- **Skill-guard: what the agent writes into `~/.claude/` is scanned before it
  lands (spec `5/23`).** A skill written today runs in the next session, so a
  skill file is code the agent grants itself — and until now nothing looked at
  it. A `PreToolUse` hook scans `Write`/`Edit`/`MultiEdit` content bound for
  `~/.claude/` against 120 threat patterns (secret-interpolating shell
  commands, credential-store reads, curl-pipe-to-shell, invisible characters
  hiding an instruction) and refuses a critical match, naming the pattern and
  line so the agent can rewrite. Lower-severity matches pass. The scanner fails
  open: a guard that bricks the agent when it throws is worse than the threat
  it was added for.
- **`arizuko products <inst> list` — see the catalog before you seed from it
  (spec `5/21`).** One row per bundled product: its name, brand and tagline.
  Until now the only way to learn what `--product` accepted was to mistype it
  and read the error, and `brand`/`tagline` were declared in every
  `PRODUCT.md` and parsed by nothing. A product directory whose manifest won't
  parse is listed as broken rather than skipped, so a malformed manifest can't
  quietly read as "this product doesn't ship".

### Removed

- **Mastodon support is dropped.** The `mastd` adapter, its compose fragment,
  its helm block and the `go-mastodon` dependency are deleted, and no
  `mastodon:` JID exists any more. A routing rule that matches `mastodon:`
  matches nothing — remove it or point it at a platform you still run.
- **The dashboard's chat portal is gone; chat lives at `/me/chats`.**
  `/dash/chat/` duplicated webd's conversation list, and to offer "continue"
  links it stored the RAW reusable chat bearer in a `chat_sessions` table —
  a plaintext credential store readable by anyone who could read the DB.
  The page, its links and that table are all deleted (routd migration `0036`;
  the table held zero rows fleet-wide, so nothing is lost). The cockpit's
  `chat` tile and every folder link now point at `/me/chats`, which reads
  only token hashes.
- **The cockpit no longer mints route tokens.** `/dash/tokens/{folder}/` keeps
  the list and the revoke button; the "Issue new token" form is gone. It was a
  second writer over `route_tokens` with its own label validation, beside
  routd's resource. Mint from the agent (`issue_chat_link`, `issue_webhook`,
  `issue_pairing_link`), from `POST /v1/route_tokens/{chat,hook}`, or with
  `arizuko token`.

### Changed

- **A resource is declared once.** Its shape — REST paths, row schema, agent
  tool names, arguments and descriptions — lived in the catalog AND was
  restated at each daemon's mount site, two copies held in step by care. A
  daemon now obtains the shape with `resreg.Mount(name)` and supplies only its
  handler and gate, so a mount cannot name different paths or quietly drop the
  agent's tools. The OpenAPI emitter lost its second path renderer with it: the
  document describes the endpoints a daemon really mounts, never a convention
  guessed from the resource's name.

- **One `/v1/sessions` now means one thing.** Three daemons answered that path
  over three unrelated tables, so a generated client or an aggregator got
  whichever daemon it happened to be pointed at. `authd` keeps `/v1/sessions`
  (the logins); runed's spawn history moved to `/v1/spawn_sessions` and
  `/v1/spawn_sessions/recent`, routd's topic→session-id lookup to
  `/v1/topic_sessions`. Scopes, responses and `authd`'s path are unchanged, and
  the one cross-daemon caller is advisory — a mixed-version window renders "no
  prior session", never a failed turn. Each daemon's ownership test now derives
  the set of names it must not serve instead of taking a hand-written list, so
  the next squatter fails a test rather than shipping (BUGS `F46`).

- **An API token for a tool never enters the agent's environment.** Until now
  every secret you set on a folder was decrypted at spawn and handed to the
  container as an environment variable, so a GitHub token or a pasted API key
  sat in the environment of code the agent runs. Now the container env carries
  model credentials only — the operator keys from the host `.env`, and the
  triggering person's own keys when they set them at `/dash/me/env`. A tool that
  needs a capability credential gets it from the broker on the host, for that one
  call, narrowed to the keys the call declares and scrubbed from the result. No
  operator action: set secrets the same way, and the connector and `[[ext]]`
  paths that already used the broker are unchanged. Specs
  [`5/13`](specs/5/13-ext-mcp.md), [`5/14`](specs/5/14-credentials.md).

- **A release is an image: agents no longer read skills off the host checkout.**
  `routd` and `runed` read `ant/` — skills, `CLAUDE.md` and the per-surface
  output-styles — from `/opt/arizuko`, the copy the Dockerfile bakes in. Until
  now compose bind-mounted `HOST_APP_DIR` and pointed `APP_SRC_DIR` at it, so
  every group's skills came from a working tree on the host: an uncommitted
  edit, a `git checkout` of another ref, or a stray file reached live agents
  with no build, no tag and no restart. `MIGRATION_VERSION` now advances only
  when an image is built and deployed, which is what the release checklist
  always claimed. The dev loop survives as `APP_SRC_DEV=1`, which restores the
  read-only bind — never set it on an instance.

- **Agents now write ASD-STE100 Simplified Technical English (migration 199).**
  The house style set how MUCH an agent says and never said which words to pick,
  so the vocabulary drifted: metaphors, a fresh synonym every paragraph, long
  compound clauses. Terse and unintelligible is still unintelligible. The
  aerospace maintenance-manual standard fixes the other axis — one word one
  meaning, no metaphor or idiom, active voice with the actor named, simple
  tenses, one instruction per sentence, 20 words in a step and 25 in
  description. It bans telegraphic style, so "run the test" stays and "run test"
  does not: length is cut by dropping whole sentences, never words inside one.
  Two of an agent's readers fail on the same ambiguity — a non-native speaker,
  and another agent parsing the output. The floor lives in `ant/CLAUDE.md`
  §Response Style and holds on every surface; a group `PERSONA.md` adds voice on
  top and never loosens it.

- **Each daemon's database moved into a directory of its own, and its container
  can no longer reach anyone else's (spec `5/16` step 7).** `store/routd.db` is
  now `store/routd/routd.db`; likewise `store/authd/auth.db`,
  `store/onbod/onbod.db`, `store/runed/runed.db`. That is not cosmetic — a
  directory is what a container mount can point at, so "this table belongs to
  routd" stopped being a rule people follow and became one the system enforces.
  `webd` and `proxyd` are handed `store/routd/` and cannot open `auth.db` at
  all; `authd` gets `store/authd/` and nothing else; `onbod` gets its own plus
  the one owner directory it genuinely cross-reads; `dashd` gives up the
  whole-instance mount it had been holding, `.env` secrets and the live agent
  MCP sockets included. `store/messages.db`, the retired pre-split file, has no
  owner and stays flat.

  **No operator step on an existing instance.** `arizuko generate` moves the
  tree, and the systemd unit already runs it on every restart — after the
  containers stop, before they start, the one moment the whole tree is in one
  process's hands. A database and its `-wal`/`-shm` move together or not at
  all, a second run does nothing, a crash mid-move is repaired by the next run,
  and a file found in two places stops everything rather than guessing which
  copy holds your rows. Rehearsed against `.backup` copies of all three live
  instances carrying uncheckpointed WALs: identical row counts, clean
  `integrity_check`, every daemon's boot path resolving.

  One layout, not two: the old flat path is gone rather than kept as a
  fallback, and an owner daemon pointed at a file that is not there now says so
  and stops instead of quietly creating an empty one.

- **Tenancy is settled, and settled as "no new machinery" (spec `5/5`, now
  shipped).** Five questions that had been open for months got answered on
  2026-08-07, and four of the five answers are decisions not to build.
  A "world" stays what it already is — a top-level folder — rather than
  becoming a `worlds` table, because three of the four things such a table was
  meant to own already work somewhere else (the roster is the `acl` scope
  glob, the vhost is derived from the hostname, world-scoped secrets fall out
  of the folder walk) and the fourth, a per-world grant root, is a grant rule
  rather than a table. That decision is worth more than the feature would have
  been: the alternative renamed every live tenant's web address, socket path,
  container home and grant scope at once, and bought vocabulary with it.
  Onboarding keeps its instant canned greeting instead of running an agent
  turn, and the reason is written down — a turn on the signup path is a
  spend channel until the admission path refuses an uncapped folder.
  A subagent keeps exactly its parent's grants. "Prototype" leaves the
  vocabulary; **product** is the word, and it is the one with shipped code.
  Nothing in the system changes today; what changes is that the next person to
  ask these questions finds the answers and their cost instead of the
  questions.

### Fixed

- **Outbound delivery is exactly-once-or-visible, end to end (BUGS `D5`,
  `L20`, `L22`; specs `5/Q`, `5/34`, `5/E`).** Every bot row's stable id now
  travels as `idempotency_key` into the adapter, which claims it in its own
  durable SQLite ledger BEFORE the platform call — a resend of a delivered
  row returns the recorded platform id and posts nothing, so routd's retry
  sweep can no longer double-post. The sweep itself backs off exponentially
  per row (30s doubling to 1h, ~an hour of retries instead of five minutes),
  whapd's in-memory queue — a second, weaker retry writer — is deleted, and
  adapters classify their own failures: a provable refusal (a 429, an
  `ok:false`) releases the claim so the sweep's retry can actually post,
  while an ambiguous failure (5xx, lost response) keeps it held and
  dead-letters visibly rather than guessing. Without that last rule a plain
  rate limit poisoned the key and turned the whole retry budget into
  refusals.
- **A webhook or chat link with a suffix reaches the folder it was minted for
  (BUGS `L4`, spec `5/W`).** `route_tokens` now records `target_folder` at
  issue time. Before this the folder was parsed back out of the JID, which
  cannot be done once a suffix is present: `web:team/forms` reads exactly like
  a plain token at a folder named `team/forms`, and `hook:a/b/c` reads as
  folder `a/b`. Payloads landed in the onboarding queue — or, when the guessed
  folder existed, in another tenant's chat. `list_tokens` returns
  `target_folder` (where it delivers) beside `owner_folder` (who may revoke),
  and two folders can no longer mint the same JID. Three surfaces read the
  recorded folder now: routing, dashboard visibility and proxyd's `X-Folder`
  stamp — the last two were the cross-tenant ones.
- **A duplicate migration number is an error instead of a dropped migration.**
  The runner skipped any file whose version was not greater than the last one
  applied, so two files numbered `0084` applied the first and silently dropped
  the second, on every instance. `db_utils` now rejects a duplicate or gapped
  version set before applying anything.
- **A failed message is recorded, retried a bounded number of times, then
  dead-lettered (BUGS `L21`, `L19`).** An agent `send`, `send_file` or `reply`
  that failed used to leave no row at all, so nothing ever retried it and the
  message was simply gone. Every failure now writes a durable row. The sweep
  bounds retries by ATTEMPTS rather than by time — `delivery_attempts` against
  `MAX_OUTBOUND_RETRY` (default 10) — and a permanent refusal dead-letters on
  the first attempt instead of burning the whole budget, which previously meant
  roughly 2880 doomed attempts at a platform that had already said no. The 24h
  age limit is gone: it failed rows for the passage of time, so routd down for a
  day discarded a whole backlog without one attempt.

- **The outbound queue that never delivered is deleted (BUGS `D4`).** Adapters
  re-register every three minutes as a heartbeat, and each registration built a
  new channel whose empty outbox was then "drained" — so the queued backlog
  became garbage within one heartbeat. It never delivered, and therefore never
  double-delivered; removing it changes nothing you can observe. The durable row
  plus the sweep is the only retry path, which is what the specs claimed all
  along. A re-registration at a NEW url now also takes effect immediately
  instead of being masked by the cached channel.

- **proxyd no longer accepts HS256 bearers (BUGS `L6`).** Nothing had minted one
  since authd took over OAuth, so the branch admitted no real caller — but it
  ran FIRST on every request and stamped identity headers straight from the
  token, which turned a leaked `AUTH_SECRET` into "log in as anyone" without
  touching authd. The whole HS256 file is gone.

- **A webhook payload reaches its folder (BUGS `L1`).** routd carried its own
  copy of the JID-folder helper and had simply omitted the `hook:` case, so
  every webhook delivery returned 204, stored a row, and then parked in
  onboarding as if it were a stranger's first message.

- **`plan` on an unmodified export no longer reports phantom updates (BUGS
  `Z2`).** An absent list re-parsed as nothing while the live row held an empty
  list, and the comparison called those different — so every affected row
  showed as changed. Fixed in the engine, so it covers every resource rather
  than the one that reported it.

- **A product that ships an MCP server now fails loudly (BUGS `J15`).** The
  `settings.json` `mcpServers` key reached no consumer, so such a product
  applied cleanly and did nothing. It now refuses the apply and names the
  connector path that works.

- **Smaller ones.** `emaid` joins the owner-DB mechanism with real migrations
  (`F55`); the product catalog prints the directory name that `--product`
  actually takes and refuses a manifest that disagrees (`J12`); a held tool call
  can no longer be created for a tool the caller cannot run or that does not
  exist (`J2`); routd's queue reads the same concurrency ceiling runed does,
  so raising it moves both (`F71`); a container failure that a retry cannot
  repair — a bad image — is no longer retried, and the user is told the real
  cause (`F73`).

### Added

- **A group can now be built from several products at once, not one (spec
  `5/28`).** `~/products.toml` declares an ordered mix — `[[product]]` blocks
  with a `source` — and `arizuko products <inst> apply <folder>` blends them.
  Blending is per PAYLOAD KIND, never a content merge, because two products
  share no merge base: `skills/` union with the last provider winning wholesale,
  `PERSONA.md` first-wins, `CLAUDE.md` one marked region per product so operator
  text between regions is never touched, `facts/`/`tasks.toml`/`migrations/`
  union and REFUSE a filename collision, `settings.json` keys union and refuse
  a key collision while an `mcpServers` key refuses the whole apply, at most one
  `Dockerfile.ant` — and **anything the table does
  not name is copied whole, first provider wins**, which is what keeps every
  product's `PRODUCT.md` and `BRANDING.md` from being dropped by a table-strict
  blend. Identity and knowledge seed once and become the group's own state;
  skills and `mcpServers` stay upstream-managed but a file edited since the last
  apply is reported and skipped, never clobbered. Each product gets its own
  `installed_packages` row under `(folder, name)` — the first non-empty folder
  the record has ever carried — so `packages sync` re-applies group mixes
  alongside instance packages. `arizuko create --product` is unchanged: one
  product, verbatim.

- **Passing the admission queue can now get you a workspace, where the operator
  configured a gate (spec `5/18` step 8; BUGS `F42`).** The queue would admit
  you and then send you away: the "pick a username" page rendered only for
  someone arriving from an invite, so `approved` was a status nothing read.
  It is now the second authority for creating a first, top-level workspace —
  but only on an instance with at least one enabled onboarding gate. That
  condition is deliberate and it preserves every existing deployment's
  behaviour: with no gate configured, admission approves everyone who messages
  the bot, so unlocking on `approved` alone would have turned invite-only
  signup into open signup everywhere. Configuring a gate is the operator's
  opt-in, and the gate's daily limit paces it. Refusal stays where it belongs —
  on the write, not on a hidden form.

- **A chat that greets you can now hand you a link that still works (specs
  `5/31`, `5/18`; BUGS `P1b`).** onbod's greeting used to mint an onboarding
  token of its own, carry the JID across OAuth in an unsigned cookie, and write
  its own `acl_membership` edge — a second, differently-stamped writer into the
  table identity pairing already owned, which meant `unpair` could not reach the
  edges onboarding created. The greeting now sends a pairing link
  (`/pair/<token>`), and redemption is the same `store.RedeemPairing` an agent's
  `issue_pairing_link` uses: one writer, one stamp, every claim revocable.

  Both callers mint through one function. `store.IssuePairingLink` takes the
  executor as an argument, so routd mints inside resreg's mutation transaction
  and onbod on the routd.db handle it already writes routes through — no shared
  Go closure across a process boundary, and no second hashing scheme to drift.
  `route_tokens.owner_folder` is NULLable to make it possible: a greeting goes
  out before any human, and therefore any folder, is known, and inventing a
  placeholder group would be the platform manufacturing operator data.

  Admission stopped riding the browser. `RedeemPairing` writes the edge and
  nothing else; a poll observer on onbod's existing tick finds the committed
  edge and queues, approves, or refuses. A refusal used to be a 403 on a page
  that no longer exists by then, so it travels to the chat instead, with its own
  `onboarding.refuse` audit row — the outcome is still told to the person it
  happened to.

  **A dead link can be replaced from the chat.** Greeting once per JID, ever,
  was a permanent lockout: the primary key blocked a fresh row, and the only
  escape was an operator button most deployments route nobody to. A route miss
  past `PairingTTL` now re-arms the greeting — the miss is the trigger, so a
  chat that has since been routed, or has gone silent, is never greeted again.
  On krons that distinction is not theoretical: three of the twelve stale
  `awaiting_message` rows belong to active group chats that route today.

- **The audit trail is readable everywhere it is written (spec `5/I`, BUGS
  `F29`).** Four daemons keep their own `audit_log`, and until now only routd's
  could be read: `/dash/audit/` opened `routd.db` directly, so an operator who
  killed a run or whose login was recorded got nothing without `sqlite3` on the
  box. Each owner now serves its own table at `GET /v1/audit` — one read-only
  `resreg` registration mounted by routd, runed and authd — and `/dash/audit/`
  federates all three over those APIs, merged newest-first with a source
  column. It asks the daemons rather than opening their database files, which
  is the same ownership rule that keeps each daemon migrating only its own
  schema; a source that fails gets a banner naming it, because an empty section
  would claim nothing happened there.

  Operator-only by mechanism, not convention: the gate is the `audit:read`
  scope, and no human token can hold it — a user's scopes are folder globs, and
  a folder glob can never satisfy a `resource:verb` scope, not even `**`.
  On routd's agent socket the same handler appears as `query_audit`, default-
  deny and pinned to the agent's own folder subtree, which closes this spec's
  self-introspection question. Reading the log does not write to it; a refused
  read still does.

  Also pinned here, closing the spec's last open question: which argument names
  get redacted (now including `dsn`, `private_key` and `service_key`, while
  `serving_keys` — a count — stays readable), and what happens to an oversized
  field. One long argument used to collapse a whole row to `{"_truncated":true}`
  and take the folder and target with it; it is now truncated on its own, and
  the rest of the row survives. authd's `daemon.start` row recorded its database
  path in the clear — redacted at the writer now, and scrubbed from history by
  authd migration `0007`, found by auditing that column before publishing it.

  `onbod` is the fourth owner and still has no endpoint (BUGS `F35`).

- **authd can be asked which key is signing and who is logged in (spec `5/1`,
  BUGS `F15`).** The daemon that signs every token in the system published
  nothing an operator could inspect. `GET /v1/keys` serves the JWK Set, which
  carries what a verifier needs and nothing about a key's life — so "did the
  rotation take" meant `sqlite3` on the box — and `FROM refresh_tokens` had
  exactly one reader in the tree, keyed by token hash, so "who has a live
  session" had no answer at all.

  Three endpoints, registered as `resreg` resources so they appear on
  `openapi.json` like everything else. `GET /v1/signing_keys` gives kid,
  algorithm, created/retired timestamps and when a retired key stops verifying.
  `GET /v1/sessions` gives one row per login lineage — who, what scope, when it
  started, how many times it rotated, whether it is active, revoked or expired.
  `DELETE /v1/sessions/{family_id}` ends one: the incident-response verb, when a
  session must die and its holder cannot or will not do it. `/auth/logout`
  already covered the self-service half; this is what was missing.

  Neither read can leak what it reads over. The private PEM and the token hash
  are named in no query, no response struct and no schema, so the strongest
  thing either surface can say is that a key or a session exists. Read and kill
  are separate scopes, so a dashboard that renders the session table cannot end
  a session, and both refuse a folder-scoped caller outright — neither table has
  a folder column, so there is nothing that could contain one, and answering
  "everything" or silently "nothing" are both worse than saying no. The revoke
  writes its audit row inside its own transaction, into the log `/dash/audit/`
  has federated since `5/I` — which is what made this endpoint buildable.

- **`/dash/authd/` — the identity cockpit, and the sign-out that ends a
  session (spec `5/1`, BUGS `F15`).** The endpoints above now have the page
  they were built for, which is what completes `5/1`. It shows which key signs
  right now, what a rotation retired and when its already-issued passes stop
  being accepted, and one row per login — who, what they can reach, when it
  started, how often it has renewed itself. Each row carries a sign-out behind
  the usual confirm, and the confirm states the delay rather than promising an
  instant cut: revoking stops the renewal, and the pass already in that browser
  lives out its own quarter-hour. An operator told "signed out" who then watched
  the person keep clicking would reasonably conclude the button was broken.

  It reads authd over HTTP and never opens `auth.db`. dashd is not mounted on
  that file and must not be: authd is the sole signer, so the file is the trust
  boundary, and HTTP is also what applies the scope gate and writes the
  revoke's audit row inside the mutation's own transaction. Those rows are not
  copied onto the page — it links to `/dash/audit/`, which has federated authd's
  log since `5/I`.

  There is no fleet-wide logout button, and the page says so instead of hiding
  it. Signing everyone out means retiring the active key, which stays an
  out-of-band operation on purpose; an operator who wants it, finds only
  per-login buttons and no explanation will otherwise click all of them.
  `service:dashd` gains the three scopes this needs — read the keys, read the
  sessions, end one — each bounded by a projection with no credential column in
  it, and the grant is pinned by name and by count so a fourth cannot follow
  quietly.

- **`/dash/proactive/` — see which groups may speak first (spec `5/6`).**
  Proactive interjection shipped its mechanism and its operator page months
  before an operator could see any of it: `mode:` meant opening every group's
  `CLAUDE.md` by hand, the per-chat cooldown meant a `sqlite3` prompt, and a
  broken `proactive:` block — the case that actually costs an hour — was loud
  in the log and invisible in the dashboard. The page lists every group's mode,
  quiet hours and parse error, plus when each chat last interjected.

  Read-only on purpose. The group's `CLAUDE.md` stays the single source for
  `mode:`, so there is nothing to keep in sync, and the 24h cooldown is
  mandatory by spec, so there is no override to offer. Modes are parsed by the
  same `proactive.Parse` routd's scanner gates on — a second reader in dashd
  would have drifted into claiming `lurk` about a group routd refuses to run.

  Still off everywhere: `PROACTIVE_ENABLED` defaults false and no shipped
  template sets it. The page says so in a banner rather than faking a live
  switch dashd cannot read.

- **`concepts/audit.html` — what the audit trail records, and where to read
  it (spec `5/I`).** Nothing on the docs site described `audit_log`, and
  `/dash/audit/` was not mentioned anywhere. The page covers the row-per-change
  rule, why the row rides the mutation's own transaction, the split between the
  table and the log stream, and what is deliberately not audited. It also names
  where each daemon's rows come from: `/dash/audit/` federates routd's, runed's
  and authd's own `audit_log` over their APIs rather than opening their database
  files.

- **`arizuko packages <inst> sync` — re-apply every installed package in one
  pass (spec `5/28`).** `upgrade` re-applied one package from its recorded
  source; there was no way to ask "bring everything back to what its source
  says" short of naming each package by hand. `sync` is that verb, and it is
  deliberately `upgrade` over the whole `installed_packages` set through one
  shared updater rather than a second one beside it — so the refuse-a-dirty-
  asset rule is identical by construction, not by agreement. It reports
  `updated` / `unchanged` / `SKIPPED` per package and writes nothing for a
  package already at its recorded revision, so re-running it is free and the
  report stays truthful.

  A locally edited fragment is reported and skipped rather than fatal: with
  `upgrade` a dirty asset stops the one package you named, but with `sync` it
  would otherwise stop the whole instance, and one hand-edited file should not
  block every other package from syncing.

  It is not `generate`'s catalog relink. That converts a fragment which is
  still a byte-identical copy of the bundled catalog into a symlink and never
  reads the installed-package record — different input, different output, and
  the two are now named apart in the spec so they stop being conflated.

### Fixed

- **A resource's name was written in two places, and that is how one of them
  once went wrong (spec `5/16`, now shipped).** A resource's name is its
  address: it becomes both the `/v1/<name>` URL and the prefix of the agent's
  tool. It was declared once in the shared catalog and typed out again, as a
  bare string, everywhere a daemon served it — 20 such sites. Two copies of one
  identity is a bug waiting for someone to edit one of them, and in July
  someone did: proxyd's live route table started answering as `routes` while its
  own catalog and published API said `proxyd_routes`. Every name is now written
  once, in `resreg/resources/names.go`, and all 37 declarations read it. Nothing
  moved — every URL, tool and API document is byte-identical; what changed is
  that they can no longer disagree. A test parses the source and rejects a
  re-introduced string literal, which the previous guard could not do: at run
  time the constant and the literal are the same text, so a copy with the right
  value passed every check right up until the day it didn't.

- **Security: any signed-in user could create a workspace inside any other
  tenant and take admin over it (BUGS `F50`; spec `5/18`).** The "create a
  workspace" page took the parent folder from a `pending_target` browser cookie
  and used it as given. `HttpOnly` stops page scripts from writing that cookie;
  it does not stop the person holding the browser. Anyone who could complete
  sign-in could post `pending_target=<someone-else>/` and get a group under that
  tenant's tree plus `admin` on it — on instances with an open sign-in policy
  (`GOOGLE_ALLOWED_EMAILS=*@…`, `GITHUB_ALLOWED_ORG`), that is everyone in the
  allowed set. **Operators should assume it was reachable and review
  `groups`/`acl` for folders they do not recognise.**

  The parent now comes from a row onbod writes when the invite is redeemed
  (`invite_redemptions`, onbod migration 0005), inside the same transaction that
  consumes the invite. Nothing the browser sends names a parent any more, and the
  row is deleted on success so one invite redemption creates exactly one
  workspace. Checking a permission instead would not have worked: a
  "create a subgroup" invite grants nothing until the workspace is named, so the
  person legitimately using one holds no permission to check at that moment.

  Nothing to do on upgrade — the table is created by migration and both existing
  paths keep working: redeeming an invite still lands you in the tree you were
  invited to, and an approved admission under a configured gate still creates a
  top-level workspace and only a top-level one.

- **`/openapi.json` could promise endpoints the daemon serves nowhere (BUGS
  `F33`).** Each daemon handed the generator a hand-written list of resource
  names with no connection to the routes it actually mounted, so the two agreed
  only by care — and three times they did not (`F21`, `F27`, `F32`). A generated
  client aimed at those paths got a 404. The generator now takes the daemon's
  routing table itself and documents exactly the REST faces mounted on it, so a
  daemon cannot advertise what it does not serve. Recognition is by mount
  identity, not by asking whether some handler answers a path: three daemons
  serve `GET /v1/sessions` over three unrelated tables, and proxyd answers every
  path from a catch-all, so a path check would have published the wrong schemas.
  One endpoint changed as a result — routd now advertises `DELETE
/v1/acl_membership` (unpair), which it has always served; the other 44
  operations across all daemons are unchanged.

- **`packages upgrade` erased the ownership record `remove` depends on (BUGS
  `F40`).** `install` records which proxyd routes, `acl` grants and skill dirs a
  package owns; `upgrade` then replaced that record wholesale with just its
  compose fragments. After any upgrade, `remove` could no longer find those
  identities: the routes stayed live, the grants stayed granted, and the skill
  dirs stayed on disk with nothing recording that the package had put them
  there. Only the fragment half of the record is rewritten now.

- **The dashd kill button described the wrong loss for a hold (spec `5/8`).** A
  folder's run slot is not always an agent turn — an archive restore or a vacuum
  claims the same slot as a `hold`. The confirm dialog said "Any reply it hasn't
  sent yet will be lost" for those too, which describes an agent's reply rather
  than an external job aborted part-way. The runs table now shows a Kind column
  and words the confirm per kind.

  Found alongside it: the runed-page test fixture hand-wrote a `spawns` schema
  missing the `kind` column its migration added weeks ago, so those tests had
  been passing against a schema the daemon does not have. Fixture corrected; the
  wider "hand-written fixtures drift from migrations" class is BUGS `F41`.

- **A refresh-token family killed for reuse could keep a live successor (BUGS
  `F36`).** Presenting a refresh token twice is the signal that one of them was
  stolen, and authd's answer is to revoke the whole rotation lineage. The revoke
  and the successor's insert were unordered, so the kill could commit against
  the rows that existed at that instant and the successor could land a moment
  later, unrevoked, good for another thirty days. The alarm fired, was recorded,
  and the credential it exists to destroy walked away.

  The claim and the successor now happen in one transaction, so nothing can land
  between them — SQLite has a single writer, so a competing revoke either
  commits first or waits and takes the successor with it. The claim also refuses
  a lineage that is already dead, which closes the same hole against `/auth/logout`:
  a revoke that commits _before_ the transaction opens is not an interleave the
  transaction can see. The grants re-snapshot moved ahead of the claim to make
  the transaction possible — a network call cannot sit inside a write lock —
  and that has its own benefit: a grants outage no longer spends the refresh
  token, so a brief blip stops logging people out.

  Reproduced on demand before it was fixed rather than waited for: parking one
  redeem mid-rotation and running a competing one through it failed ten times
  out of ten, and passes ten out of ten now.

- **`/dash/runed/`'s kill button answered 503 in every deploy.** dashd read
  `RUNED_URL` with a bare `os.Getenv`, and compose emits neither `RUNED_URL`
  nor `PROXYD_URL` — so the variable was empty everywhere and every click got
  "RUNED_URL not configured". Both URLs now resolve through one `backendURL`
  helper that falls back to the compose service name on the fixed in-container
  `:8080`; the env vars still work as overrides.

- **Identity pairing — a chat account can act as a real user (spec `5/31`).**
  A channel user was anonymous: `telegram:user/123` held no grants and had no
  way to acquire any, unless it happened to arrive through onboarding's
  route-miss path and provision a whole world. Pairing extracts that bridge.
  The agent in a chat mints a link with `issue_pairing_link(jid)`; the human
  opens `/pair/<token>`, signs in, and confirms — and from the next tool call
  the channel identity resolves to their account and acts with what they
  already hold. It grants nothing new; a token that could grant would be an
  invite, and that is `5/5`. `unpair` (agent MCP) or `DELETE
/v1/acl_membership` (REST) drops the link from either end.

  Consent is the whole security boundary, because the edge is directional:
  whoever controls the paired chat account can act as the human. So the
  confirm page names the channel identity and states that consequence in one
  sentence, `GET` writes nothing (an unfurl bot must not spend a pairing), and
  the `POST` carries a double-submit CSRF token. Threat model in `SECURITY.md`
  §"Pairing: consent is the boundary".

  Mechanically a pairing IS a route token — `route_tokens.kind='pair'` — which
  puts the token and the `acl_membership` edge it writes in one database and
  therefore one transaction. Resolution is kind-scoped both ways, so a delivery
  bearer and a pairing link can never be redeemed as each other. Links live ten
  minutes and are single-use.

  Fixed on the way: proxyd wrote an `auth_return` cookie that **nothing read**,
  so any caller bounced to OAuth landed on `/` instead of the page they asked
  for — it now rides authd's signed `StateIntent.Return`. CSRF moved to
  `auth/csrf.go`, shared by webd and onbod instead of copied.

- **Engagement is readable and stoppable (spec `5/G`).**
  `GET /v1/engagement?jid=` now returns `engaged_until`, and
  `GET /v1/engagement` with no `jid` lists the live windows in the caller's
  subtree, newest deadline first — so an operator can find engaged chats
  instead of only looking up a jid they already knew. Only a root/service
  token (empty folder claim) sees the whole fleet; a tenant sees its own
  subtree and never an unclaimed window.

  `/dash/engagement/` puts that list in the dashboard and gives each row a
  **disengage** button, behind a confirm. A runaway engagement — the agent
  replying in a chat nobody wants it in — had no operator remedy but waiting
  out the TTL. The button goes through routd's `POST /v1/engagement`, never
  dashd's own `routd.db` handle, which is what earns `routes:write` on the
  `service:dashd` grant: routd applies the containment and writes the audit
  row, and a direct-DB write would have done neither.

  Two gaps closed on the way. `POST /v1/engagement` wrote **no audit row at
  all** — an operator ending a conversation appends no message and runs no
  turn, so there was no trace it happened; the row now rides the write's own
  transaction (`engagement.set` / `engagement.clear`). And the write's
  containment checked the jid's ROUTE TARGET while a live window belongs to
  the folder that CLAIMED it — with the body's `folder` caller-supplied, a
  tenant could clear a sibling's window that `GET /v1/engagement` would never
  have shown it. The write now contains on the claiming folder, the same
  predicate the list applies per row.

  The docs now match: `concepts/engagement.html` documents all three faces and
  says 30 minutes, which is what routd has always run. It said 20, and so did
  `reference/env.html`, because `core.Config` carried an `EngagementTTL` field
  with a 20m default that **nothing anywhere read** — `env.html` even named it
  as the reader. The field is deleted and `routd.DefaultEngagementTTL` is the
  only place the number is written. Also corrected: a claim on both pages that
  your own messages extend the window. They don't; only the bot's replies do.

- **`reference/openapi.html` described a gap that had been closed.** The page
  said routd advertises six resources and that `scheduled_tasks` was missing
  from the document — "those endpoints work but no generated client will find
  them". Both stopped being true when the `MCPOnly` fold shipped. routd
  advertises **eight** resources over fifteen paths, `scheduled_tasks` among
  them, and the page now explains why that one is served at `/v1/tasks`
  instead of `/v1/scheduled_tasks`: `timed` calls it from another container on
  its own restart schedule, so it is a deliberate exception, written down so
  nobody re-files it. Two neighbouring errors went with it — onbod's row listed
  one of its three resources, and an example cited a path nothing serves.

### Changed

- **routd's `/openapi.json` no longer advertises an endpoint that 404s, and
  now covers `groups`.** `acl` published a `GET /v1/acl` nothing served,
  because its mount function reassigned the endpoint list after the
  declaration was published; `groups` had to be held out of the document for
  the same reason. Both mount-time overrides are gone — an action with no REST
  twin is declared `MCPOnly` on the one list that mounting AND emission read
  (`acl`'s list, `groups`' register, and `network_rules`, which declared three
  paths no daemon served). The `operationId` convention is settled as
  `<action>_<name>`: generators turn it into a method name, so a dot could
  never survive to the caller.

- **Build requires Go 1.27 (`toolchain go1.27rc2`) — BREAKING for builders.**
  `go.mod` declares `go 1.27` and pins the release candidate; all five Go
  Dockerfiles (root, `crackbox`, `anteval`, `ttsd`, `linkd`) build
  `FROM golang:1.27rc2-alpine` (neither `1.27-alpine` nor `1.27rc-alpine`
  exists yet). With `GOTOOLCHAIN=auto` — Go's default — any Go 1.21+ fetches the
  toolchain on first build and nothing else changes; `GOTOOLCHAIN=local` and
  offline builds must install `go1.27rc2` by hand. Forced along the way:
  `golang.org/x/net` v0.54 → v0.57, because v0.54 build-tags `http2/server.go`
  off under Go 1.27 and `http2.TrailerPrefix` disappears, breaking grpc's
  compile. Adopted with it: stdlib `uuid` (`google/uuid` stays as an indirect
  dep — `mcp-go/server` still needs it), `strings.CutLast` at 8 parse sites, and
  removal of 4 manual HTTP body drains the 1.27 client now does on `Close`. The
  pin moves to `go 1.27.0` at GA. Spec `5/36`.
- **`go fix` modernizer sweep — 130 files, −95 LOC, no toolchain needed.** Every
  fix targets a pre-1.25 idiom the repo never back-filled: membership loops →
  `slices.Contains` (17 sites), copy loops → `maps.Copy` (9), and `int32` +
  `atomic.AddInt32` pairs → `atomic.Int32` in test helpers.
- **5/33 tiers removed — one ACL evaluator, `role:member` floor + delegation
  (BREAKING).** Depth-derived tiers are gone: authorization is a single
  `auth.Authorize(principal, action, target, params)` over ACL rows — a delegated
  row's scope IS the containment. The old parallel `[]string` grant firewall
  (`grants.DeriveRules`/`CheckAction`) and the persisted per-tool containment
  backfill were **redundant second evaluators** and are deleted (~2.7k LOC). Every
  group is born a **`role:member`** (messaging verbs: reply/send/…); reads and
  memory (`set_work`) are always-on; everything else — register*group, routes,
  `network*\_`, schedule\__, invite, mint, acl, egress, `web:publish`,
  `share_mount(readonly)`— is **explicit delegation** from a lineage ancestor or
  the operator's`/root`grant. **Migration`0023`demotes existing sub-folders to
  the floor** (they no longer get management by depth); the operator re-delegates
  what each needs. Container capabilities (share RO / open egress / web publish)
  travel to runed as typed booleans, not a grant language.`ARIZUKO_TIER`dropped
  (decision 10). Spec:`specs/5/33`.

### Removed

- **The codex backend and ant's `Backend` seam — a second harness that could
  never run.** ant carried a `Backend`/`Caps`/`Session` interface with two
  implementations (`backend/claude.ts`, `backend/codex.ts`) selected by an
  `ARIZUKO_BACKEND` env var, documented in `ant/README.md`, `EXTENDING.md` and
  spec `5/K`. **It was unreachable:** `ant/src/index.ts` read the var, but
  `container/runner.go` `buildArgs` never emitted it into the container — it
  passes only `TZ`, `ARIZUKO_MODEL`, `ARIZUKO_QUERY_TIMEOUT_MS`, the proxy vars
  and `HOME`. No instance set it either. The codex backend has never executed a
  turn in production and had no path to. `Caps` and four `Session` methods
  (`interrupt`, `sendUserMessage`, `setModel`, `setPermissionMode`) had no call
  site outside tests (`BUGS.md` `F6`/`F6.1`).

  Harness independence is not lost, because it never lived in that interface.
  It lives at the **process boundary** — the agent MCP tool surface plus
  `submit_turn`, served on the per-turn unix socket `routd` hosts in-process,
  which ant already speaks every turn as an ordinary socat client. Anything
  that speaks that protocol replaces ant wholesale, in any language, with no
  arizuko code change. An in-process TypeScript interface was a second, weaker
  copy of genericity the wire protocol already provides. ant now drives Claude
  Code directly (`ant/src/claude.ts`); `5/K`'s one durable idea — _ant wraps a
  harness, it never is one_ — moved into `5/P` § "The container model", and
  `5/K` is deleted. The `~/.codex` container mount stays: it serves the
  `oracle` skill, which is unrelated and live.

- **`identities` / `identity_claims` and `arizuko identity` — a model nothing
  read.** The advisory cross-channel identity tables (spec `5/9`) had a read
  surface and a CLI writer that never met: `GET /v1/identities/{sub}` was
  re-pointed at `auth_users` + `oauth_identities` (the model the OAuth login
  path actually populates) in `90e46d62`, which left `arizuko identity
list|link|unlink` writing rows no reader ever looked at. Zero rows on every
  deployed instance. Manually binding a platform identity to a person is what
  `5/31` pairing does, with consent and an inverse (`unpair`). Dropped by authd
  migration `0006`; `inspect_identity` is unchanged — it already resolves
  through authd's endpoint.

- **`user_profiles.linked_to_sub` — the third account-link model, never
  written.** Two readers consulted it (`store.CanonicalSub`, dashd's "Linked
  accounts" list) and no writer ever filled it: linking a provider from
  `/dash/profile` goes `?intent=link` → authd's OAuth dispatch →
  `oauth_identities` in `auth.db`. So the profile page's linked-accounts table
  was structurally always empty; it is gone, and the "Add a provider" buttons
  (which do work) stay. Zero non-NULL values on every instance. Dropped by routd
  migration `0027` along with `CanonicalSub`, `LinkSubToCanonical`,
  `LinkedSubs`, `AuthUserBySub` and the `AuthUser` row type. Showing a real
  linked-account list means dashd consuming authd's `GET /v1/identities/{sub}`
  — tracked in `BUGS.md` P2 step 3, not shipped here.

## [v0.63.0] — 2026-07-31

> arizuko v0.63.0 — packages, connectors, and delegated grants
>
> Install capabilities as packages, wire OAuth connectors from config, and
> re-delegate grants with a `WITH GRANT OPTION` level.
>
> • `arizuko packages install|upgrade|remove` — capabilities from a git source, hot-applied, no restart
> • Surrogate OAuth connectors — add a "Connect &lt;service&gt;" flow with a TOML drop-in + env creds
> • Grant delegation — pass onward only a subset of what you hold, WITH GRANT OPTION (5/33 phase 1)
> • `route_tokens` REST folded onto its resreg resource — one handler, both faces
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- **Grant delegation with `WITH GRANT OPTION` (spec `5/33`, phase 1).** ACL rows
  gain a `grant_option` axis (Postgres semantics): a holder may re-delegate a
  grant onward only if it holds that grant WITH the option, and only a **subset**
  of what it holds (`auth.Delegate`, enforced on every non-root `add_acl`). The
  operator is the single delegation root (`role:operator`, `(*, **)` WITH GRANT
  OPTION), invoked via `/root`; authority strictly narrows down each delegation
  chain — no depth number gates it. Internally root becomes a **grant, not a
  folder location** (`id.IsRoot` replaces the `id.Tier == 0` location checks).
  Tiers still back the default capability bundles for now; their full removal
  (path = pure coordinate) is the staged remainder of `5/33`.

- **Operator-configurable OAuth providers — surrogate (spec `5/15`).** Adding a
  "Connect &lt;service&gt;" flow is now pure config: drop
  `<datadir>/surrogate/<name>.toml` (`auth_url`/`token_url`/`secret_key` required —
  a missing one is a hard boot error naming the file; a same-named file overrides
  an embedded default) and set `SURROGATE_<NAME>_CLIENT_ID/_SECRET` in `.env`.
  `NewEngine(dataDir)` binds creds for **every** registered provider, not just the
  hardcoded github — the connections page hides a provider until it has creds.
  `github` and `google` ship built-in. Recipe: `EXTENDING.md` + web how-to
  `howto/oauth-provider.html`.

- **`arizuko packages install | upgrade | remove` — a package manager (spec `5/28`).**
  A package is a git source (or local dir) shipping compose fragments, proxyd
  routes (`*-routes.json`), and grants (`*-grants.json`). `install` resolves an
  immutable revision, writes the files, hot-applies routes/grants to the live
  `routd.db` (proxyd reads `proxyd_routes` per request → **no restart**, fixing
  `5/27` C2), and records an **installed-package record** (source + revision +
  owned identities + per-asset hash). `upgrade` **refuses a locally edited (dirty)
  asset** instead of overwriting it; `remove` withdraws routes before dropping
  fragments and deletes exactly what the record owns. A fourth asset kind —
  **skills** (`skills/<name>/` → `<datadir>/skills/`, layered by `seedSkills`) —
  and the `dashd` surface (`/dash/packages/`) ship too. (A group seed is
  create-time `arizuko create --product`, not a package asset.)

### Changed

- **`route_tokens` REST face folded onto its resreg resource (spec `5/16`).** The
  operator `/v1/route_tokens/{chat,hook}` + list + revoke endpoints now ride the
  SAME shared handler as the agent's `issue_chat_link`/`issue_webhook`/
  `list_tokens`/`revoke_token` MCP tools (one renderer, two injected gates — tier
  Gate for the agent socket, scope+containment `routeTokensRESTGate` for REST). The
  bespoke `handleToken*` bodies are deleted; the REST wire shape is unified with the
  MCP tools (`{token,jid,url}` / `{tokens:[…]}` / `{deleted}`), retiring the old
  `RouteTokenResponse`/204 shapes. The REST-only `resolve` (URL token → jid, webd;
  no MCP twin) stays hand-rolled. Request shapes are unchanged. `/v1/groups` REST
  twin remains a write-discipline decision (see `BUGS.md`).

- **`.yml` is the only package format — the legacy `.toml` converter is gone.**
  Once every live data dir was migrated (krons/marinade/sloth, `.toml.bak` kept),
  `compose/legacy.go` was deleted. `arizuko generate` reads `services/*.yml` only.

### Fixed

- **Compose packaging hardening (codex audit C1, C3–C8).** Package names are
  validated before any path join (no `remove ../x` traversal); `packages add`
  reads sources then writes atomically and warns on unsatisfied `depends_on`;
  `writeManagedEnv` fails loud on a malformed managed marker instead of erasing
  the `.env` tail; route sidecars decode strictly (unknown field errors) and
  gained `redirect_to`. See `BUGS.md`. (C2, the package-route ↔ proxyd-DB
  lifecycle, is resolved by the package manager's hot-apply above.)

## [v0.62.0] — 2026-07-28

> arizuko v0.62.0 — native docker compose packaging
>
> Channel adapters are now plain docker compose files, so adding or removing one is a one-file drop with no code changes.
>
> • adapters ship as `template/services/<name>.yml` — docker `include`s them verbatim
> • `arizuko packages list | add | remove` manages the adapter catalog
> • optional daemons gated by `COMPOSE_PROFILES`, not a bespoke `PROFILE` var
> • existing instances auto-convert their `services/*.toml` on next generate
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- **Compose packaging is native docker compose (spec `5/27`).** Adapters ship as
  `template/services/<name>.yml` — partial compose files docker `include`s
  verbatim — instead of a custom TOML mini-format parsed by `compose.go`. Optional
  daemons (`web` tier, `timed`, `onbod`, `davd`, `crackbox`) are always emitted with
  `profiles:` and started by `COMPOSE_PROFILES`, which `arizuko generate` derives
  from the feature flags and writes into a `# --- compose-managed` block in the data
  dir's `.env` (with `APP`/`FLAVOR`/`DATA_DIR`, which the fragments interpolate). The
  `PROFILE=minimal|web|standard|full` var is gone; so are all Go emission
  conditionals. Adapter secrets no longer land in `docker-compose.yml` — they arrive
  via the scoped `env/<daemon>.env`.
- **`arizuko packages <instance> list | add <name> | remove <name>`** — adds/removes
  an adapter package (fragment + optional `<name>-routes.json`) from the bundled
  catalog.
- **Per-adapter proxyd routes move to `services/<name>-routes.json`.** Routes are
  assembled into proxyd's single `PROXYD_ROUTES_JSON`, so they cannot live in the
  fragment; `[[proxyd_route]]` TOML blocks are gone.
- **Legacy data dirs convert themselves.** `arizuko generate` rewrites any
  `services/*.toml` as `.yml` (plus a routes file), re-points stale
  `ROUTER_URL=http://gated:8080` at routd, and deletes the TOML.

## [v0.61.3] — 2026-07-25

> arizuko v0.61.3 — agents on Opus 5, refreshed skills
>
> Agents now default to Opus 5 (from Opus 4.8), and the vendored skill bundle is refreshed from kronael/tools.
>
> • default agent model → Opus 5 — per-group `ARIZUKO_MODEL` override still wins
> • skills refreshed from kronael/tools — updated create/software/merge/py/rs/… + new create/cv, create/art/logo, software/testing, software/dynamic-analysis
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- **Default agent model is now Opus 5** (`ant/src/backend/claude.ts` `DEFAULT_MODEL` `claude-opus-4-8` → `claude-opus-5`). A per-group `ARIZUKO_MODEL` env override still takes precedence.
- **Vendored agent skills refreshed from kronael/tools** (v0.3.66) via `scripts/sync-ant-skills.sh`: updated `create`, `software` (+ new `testing`, `dynamic-analysis`, `strict-typing`), `merge`, `humanize`, `py`, `rs`, `scavenge`, `fable`, `opus`, `sonnet` and others; new `create/cv`, `create/art/logo`. Delivered to existing groups via migration 180.

## [v0.61.2] — 2026-07-21

> arizuko v0.61.2 — `/root` works from any folder now
>
> Operators: `/root <cmd>` from a deep (tier-2+) folder no longer hits "tier N cannot …" — elevation now lifts the structural tier too, so egress / ACL / group / route / task management all work under `/root`.
>
> • `/root network_allow` / `add_acl` / `register_group` from a subtree folder now succeed instead of 403ing
> • one elevation lifts BOTH gate halves (row-ACL + structural), not just one
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- **`/root` was still capped by the folder's static tier (`routd`).** Every agent-socket structural gate (`auth.AuthorizeStructural`) resolved the caller's tier from the SOCKET folder, blind to `/root` elevation — so an operator `/root network_allow('sub/folder', …)` (and `add_acl` / `register_group` / cross-folder `add_route` / `cancel_task`) from a tier-2 folder still 403'd "tier N cannot …". `turnIdentity` (tier 0 under `/root`, else the folder's tier) is now threaded into all five postBuild structural gates; `network_rules` also never received the elevated `authorize` (raw `s.db.Authorize` re-derived the static tier) — now routed through the shared `toolGrant`. Operator-gated via `IsOperator`. (`d452d6ef`, `a17ccf54`)

### Changed

- **`routd` agent-socket postBuilds: shared mount tail factored into `mountAgentResource`** — 6 of 7 near-identical `resreg.MCPTools(…)` tails collapsed to one helper (`acl` keeps its inline `list_acl` visibility override). Behavior-preserving; kills the duplication that let the elevation bug drift across gates. (`afe57cef`)

## [v0.61.1] — 2026-07-16

> arizuko v0.61.1 — Slack @-mentions actually ping now
>
> When an agent writes `@name` on Slack, it now becomes a real mention that pings the person, instead of dead grey text.

### Fixed

- **Slack `@name` was dead text (`slakd`).** The agent writes `@ondra` (the form it's taught on inbound), but `chat.postMessage` renders plain `@name` as unlinked text — a real ping needs `<@USERID>`. `toMrkdwn` now rewrites a resolvable `@name` → `<@ID>` via a name→id index (learned from inbound traffic, refreshed from `users.list` on a miss); code spans and `@channel`/`@here`/`@everyone` pass through untouched. (`98168f64`)

## [v0.61.0] — 2026-07-16

> arizuko v0.61.0 — agents show their work live; operator commands fixed
>
> Multi-step turns report progress by themselves now — one live ⏳ checklist that ticks off in place. And operator slash commands (`/root`) that were silently ignored over Slack/Telegram/etc. now work.
>
> • Live tasklist status — one message, edited as tasks move pending → running → done
> • Harness-driven — progress comes from the agent's own task list, not a skill it might skip
> • Operator commands fixed — `/root` (and sticky-nav / delegation) over a channel adapter raced past the steering layer and ran as plain text; now intercepted correctly
> • Route-token minting is operator-only — creating a public endpoint stays a `/root` action
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- **Live tasklist status (spec 5/24).** A `TodoWrite` PostToolUse hook in the ant harness (`ant/src/todo-status.ts`) renders the agent's task list into one `⏳` checklist (`☑`/`⏳`/`☐`); `routd`'s `submit_status` now **edits that single message in place** per turn (last-persisted `verb='status'` row) instead of streaming a new `⏳` per call, falling back to a fresh send on adapters that can't edit. Progress moves from an LLM-invoked skill (unreliable) to deterministic harness bookkeeping over the agent's own todo list. The `progress` skill collapses to a pointer; `<status>` blocks stay as the floor for planless turns.

### Fixed

- **Live status swallowed the agent's reply (`routd`).** Interim `⏳` rows are `is_bot_message=1`, so `TurnHasBotReply` counted them and `recordTurnResult` skipped delivering the real answer on any multi-step turn — the user got only the checklist. Status rows now carry `verb='status'` and are excluded; the live id derives from the persisted row (the per-turn in-memory map is gone). (codex-caught pre-deploy)
- **Operator slash commands ignored over channel adapters (`routd`).** Steering (`/root`, sticky-nav, `@child` delegation) ran only in the `pollOnce` backstop, but adapter ingest enqueues straight into the queue worker — so a Slack `/root …` reached the agent as plain unelevated text (marinade atlas, 2026-07-16: an operator `/root mint` never elevated; the agent had no mint tool and fell back to the broken `mcpc` path). Steer now runs at the top of `processGroupMessages`, the one path both ingest and the backstop converge to. (`caf38bfb`)
- **`/root` elevated tool visibility but not authorization (`routd`).** An elevated turn swapped the socket's grant rules to the tier-0 `*` set, but the second gate half (`db.Authorize`) still used the folder's static tier, so every root-only tool 403'd even under `/root`. `turnAuthorize` now elevates both gate halves together. (`7533391a`)

### Changed

- **Route-token minting is operator-only.** `issue_chat_link`/`issue_webhook` create a public unauthenticated endpoint and are granted only at tier 0 (operator `/root`) — removed from tier 1/2; `list_tokens`/`revoke_token` stay at tier ≤2 (own-folder scoped). (`grants/grants.go`)

## [v0.60.2] — 2026-07-15

> arizuko v0.60.2 — replies stop getting stuck after a release

### Fixed

- **System-turn delivery no longer trips the circuit breaker (`routd`).** A `/migrate` (or other system/auto) turn delivers its prose to a bare folder jid that has no channel; the resulting "no channel for jid" error was retried and tripped the per-folder circuit breaker, which then **blocked real replies for that folder** — mass-triggered on every `MIGRATION_VERSION` bump (v177 fired `/migrate` for ~150 groups × 3 instances). `deliverRow` now skips a bare-folder jid (marks it terminal, debug-logs) instead of the doomed Send. (`5f7a2f3a`)

## [v0.60.1] — 2026-07-15

> arizuko v0.60.1 — reactions first, leaner runbook
>
> Agents lead with a reaction when a clear one fits, and never leave you hanging when you expect a reply.
>
> • Reaction-first — a clear 👍/✅/👀 beats a limp text "ok"; a reaction is the floor when a reply is expected (silence on an addressed message is a bug).
> • Leaner agent runbook — the in-container guidance is 50% denser (no behavior lost), so agents attend to it better and cost less per turn.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- **Reactions are floor-first (`ant/CLAUDE.md`).** A reaction is now the minimum when a reply is expected — silence on an addressed message is a contract break — and agents prefer a clear reaction (👍 ack, ✅ done, 👀 seen) over a text "ok"/"done", using words only when the emoji would be ambiguous or a question needs them. (`0a2a9ba3`)
- **Agent runbook compacted 718→359 lines.** The per-turn `ant/CLAUDE.md` is 50% denser with zero behavior loss (verified by an opus coverage report + anchor check) — better attention, lower per-turn cost. (`0a2a9ba3`)

## [v0.60.0] — 2026-07-15

> arizuko v0.60.0 — live status, replies that thread
>
> Agents can post a checklist and update it in place, X replies actually thread, and Slack's permanent send errors stop retry-storming.
>
> • Live status checklists — post one message and `edit` it to tick tasks off, instead of a stream of ⏳ pings.
> • X replies thread — a reply now threads under the message instead of posting standalone.
> • Fewer stuck deliveries — permanent Slack send errors (gone channel, dead thread) give up cleanly instead of retrying.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- **Live-status editing + `progress` skill.** `send`/`reply`/`send_file` now return the created message's id (`{ok, id}`), like `post` already did; the agent uses it to `edit` its own message in place. The `progress` skill turns that into a live checklist — post once, edit to tick tasks off — for multi-step turns only (never forced onto a simple reply; falls back to ⏳ `<status>` pings where `edit` isn't supported). (`5d5a374c`)

### Fixed

- **X (Twitter) replies now thread (`twitd`).** twitd's `/send` ignored `reply_to` and fell to a standalone send path, so agent replies never threaded. `/send` now routes to the reply verb when `reply_to` is set. (codex #5)
- **Permanent Slack send errors stop retry-storming (`chanlib`).** `chanlib`'s send handler mapped every adapter error to a retryable 502, defeating slakd's `ErrInvalidRequest` (400) — a gone/archived channel or dead thread was retried as transient. It now routes through `writeBotResult`, so permanent errors surface as 400 and routd gives up cleanly. Completes the v0.59.0 slakd thread fix. (codex #1)

### Notes

- A codex bug-hunt recorded 9 delivery-layer / announce defects in `BUGS.md`; the two above are fixed here. The rest (double-post window, non-functional 502 outbox, `#announce` on `room=` routes, announce guard/discovery, topic collision) remain open — several are redesigns pending sign-off. (`b5d5b733`)

## [v0.59.0] — 2026-07-15

> arizuko v0.59.0 — announcements you opt into, replies that land
>
> Release notes stop broadcasting to every channel, and Slack thread replies no longer vanish.
>
> • Opt-in release announcements — tag one channel per server with `#announce`; every other channel stays quiet.
> • Slack thread replies land — a reply into a thread Slack can't find now posts at channel root instead of failing silently.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- **Opt-in release announcements (`#announce` route fragment).** The auto-migrate release note is no longer blasted to every channel a group routes to. A route target tagged `folder#announce` (mirroring `#observe`) marks that channel as the group's announcement target; the migrate skill posts the release line ONLY to `#announce` routes, deduped per server (one per Slack workspace / Discord guild / Telegram chat). No `#announce` route → the group announces nowhere; mute by dropping the fragment. `core.ParseRouteTarget` reserves `announce` (inbound-neutral — the route still triggers normally); `router.Describe` surfaces it. (`65af0458`)

### Fixed

- **Slack threaded replies no longer vanish (`slakd`).** A reply into a Slack thread whose parent Slack can't find (`thread_not_found` / `message_not_found`) was returned as a bare error → routd read it as a retryable 502 → retried, then dropped the reply, while top-level sends landed. slakd now logs the Slack error on every `chat.postMessage` failure (it was silently discarded), classifies those thread errors as permanent, and retries the send once at channel root so the reply lands. (`94338af2`) marinade 2026-07-15.

### Changed

- **Dead Go-ant skeleton removed; component specs consolidated.** The unwired Go standalone-ant stub (`ant/cmd/ant`, `ant/pkg/{agent,runtime,host}`) is gone — the standalone ant already ships in TS. The former phase-12 "components" specs were consolidated into phase 6 (`6/7`–`6/15`), with the component-extraction story (toolbox, method, the `servekit` web/service concept) written up there. (`0eeca67b`)

## [v0.58.0] — 2026-07-14

> arizuko v0.58.0 — links that carry context, chats that stay answered
>
> Chat links and webhooks can carry per-link handling instructions, "Connect GitHub" wires your own creds, and agents stop dying or forgetting mid-chat.
>
> • Chat-link & webhook context — per-link instructions the inbound is handled with (`<link-context>`).
> • Same link, your identity — post as yourself when logged in, anonymous when not.
> • Connect GitHub in the dashboard — OAuth writes and refreshes your token; no pasted PATs.
> • Chats stay answered — agents no longer error out or forget the thread after a quiet spell.
> • New product: Argus, an AWS SRE agent — each engineer can act with their own AWS keys.
> • Typing stays on through long turns; per-group data mounts and the operator dashboard hardened.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- **aws-devops product (Argus).** An AWS SRE agent in your team's chat: read-before-write discipline, per-operator AWS keys via the secrets table (a user's BYOA keys shadow the team's folder fallback for the turns they trigger — CloudTrail names the human), default-deny egress with one `amazonaws.com` allowlist entry. `ant/examples/aws-devops/` + web pages; spec `specs/17/product-aws-devops.md`.

- **Route-token link context (`<link-context>`).** A chat link / webhook URL now composes three orthogonal axes: routing (the token — shipped), identity (optional JWT overlay: same link posts as your real `sub` when logged in, `anon:<ip-hash>` when not — shipped), and NEW: context — optional issuer-authored instructions on how to process that link's inbound. `issue_chat_link` / `issue_webhook` (+ REST, dashd form, `arizuko token issue --context`) take an optional `context`; webd snapshots it onto each arriving message (`messages.link_context`) and routd renders it into the agent prompt as a `<link-context>` tag. Omitted → NULL → behavior unchanged. Spec `specs/5/W` § link context. (`91061a4e`, `904033e6`, `e0c876d9`)
- **Per-daemon `audit_log` in `routd.db`.** routd's own mutation paths (acl / secrets / tasks) now write tx-bound audit rows into `routd.db`'s own `audit_log` (migration `0016-audit-log.sql`) via `audit.EmitInTx`, and proxyd / webd / dashd write there through a sibling `routd.db` handle. Retires the frozen pre-split `messages.db` as a live audit sink; in-tx rollback fixed so an audit-insert failure rolls the mutation back. (`19b2c383`, `67496732`)
- **resreg read-one + per-action MCP args.** OpenAPI now emits a fifth operation, `GET /v1/<name>/{pk}` (read one), and MCP tool args are reflected **per action** (`MCPArgs`) so a read-one tool doesn't carry create-body fields. (`ecfb48a2`, `8b612a1d`)
- **`proxyd_routes` single-sourced.** `MCPDoc` / `MCPArgs` / the REST endpoint set (`resources.ProxydRoutesEndpoints`) are authored once and shared by proxyd and the webd MCP forwarder, so the two faces can't drift. (`ecfb48a2`)
- **5/16 MCP+REST unification — REST faces on the shared handler.** `web_routes`, `acl`, `routes`, and `scheduled_tasks` now serve their operator `/v1/*` REST face from the SAME in-process handler as the agent MCP tool, with authz injected per surface — operator scope + `ownsFolder` for REST, tier grants for the agent. One renderer, two faces, no drift; the hand-rolled REST handlers are retired. (`27537500`, `44c53cef`, `3195f867`, `0b6ca53e`)
- **Surrogate OAuth (spec 5/15, GitHub pilot).** "Connect GitHub" in the dashboard runs the OAuth dance and writes access + refresh tokens into the same `secrets` row a pasted PAT lands in; the broker refreshes near-expiry tokens at call time. Standalone `auth/surrogate` engine + TOML provider registry + `/dash/me/connections`; reuses the shipped login PKCE/state primitives, never touches login OAuth. (`9bc6b499`, `4c45d132`, `db845980`)
- **`groups` agent tools on resreg.** `register_group` + `refresh_groups` ride one `resreg.Resource` (forwarder — the row+route+git-init FS side-effects can't ride a resreg SQL tx), replacing two hand-rolled `ipc/ipc.go` bodies; every agent-facing cold-tier tool is now on resreg. (`ef3d4f99`)
- **`route_tokens` agent tools on resreg.** `issue_chat_link` / `issue_webhook` / `list_tokens` / `revoke_token` fold onto one `resreg.Resource` via the Gate seam, args preserved exactly; mint tier-caps `owner_folder` to the socket folder and revoke stays scoped to the caller's own tokens. The REST twin stays hand-rolled (separate step). (`96ca858f`)
- **onbod invites REST face on resreg.** `/v1/invites` create/list/revoke ride the shared resreg handler (one tx wrapping mutation + audit); the retired bearer-scope checks return as the injected REST Gate; invites now appear on onbod's `/openapi.json`. (`154cd17f`)
- **onbod gates REST face on resreg; phantom path fixed.** `GET/PUT/DELETE /v1/gates` fold onto a shared resreg handler; Endpoints single-sourced at the real `/v1/gates` path, killing the phantom `/v1/onboarding_gates` OpenAPI entry. (`4bd09532`)
- **secrets REST face on resreg — write-only, no audit leak.** `POST/DELETE /v1/secrets` ride a shared handler as a forwarder (`Store: nil`) so resreg's params-summary audit never sees a plaintext value; operator containment (`secrets:write` + own-folder/own-sub) closes a pre-fold bearer-only hole; write-only on `/openapi.json`, no phantom GET. (`0ae1ffa8`)
- **Truthful Endpoints OpenAPI.** `/openapi.json` emits each resource's real mounted `Endpoints` (the same slice `RegisterREST` mounts) instead of a fixed PK-CRUD convention, so handler and doc cannot drift — phantom `PATCH`/`DELETE /v1/routes/{seq}` gone, real `PUT`/`DELETE`-by-id present. (`7c14efd6`)
- **dashd tool browser renders the facade tools.** The cold-tier facade tools' MCP metadata (`MCPDoc`/`MCPArgs`/`MCPNames`) is single-sourced in `resreg/resources`, and `ipc.ListTools` walks the resreg registry with the same grant-visibility filter the agent socket uses — the browser matches the live agent's surface. (`df9ebad3`, `d5023c60`)

### Security

- **No default root; root via operator `/root` elevation.** No group spawns as root by folder shape any more: a NAMED top-level world resolves to tier 1, and root (tier 0, cross-group `*`) is a transient elevation gated on the caller's `**` operator grant (`/root` steer command), flowing an unforgeable `Elevated` flag through dispatch → runed → container. `/migrate` becomes per-group self-migrate — no root fan-out. (`aa4d9d4e`)
- **Cross-tenant `web_routes` delete + task read (fixed).** A NAMED tier-0 tenant could delete — then re-claim — a sibling tenant's web route (the delete scope widened on tier, not on the operator's empty-folder claim), and any `tasks:read` holder could read any task by ID (`GET /v1/tasks/{id}` skipped the containment its DELETE/PATCH siblings run). Both now bind to the caller's folder, with fail-on-broken leak guards; a REST test that codified the old leak was replaced. (`ad44b081`, `48aebca0`)
- **Cross-tenant scheduled-task management over REST (fixed).** A folder-scoped REST operator token could cancel/patch scheduled tasks OUTSIDE its own subtree: the tasks REST gate's folder check was a no-op for per-task ops, and the handler's tier cap was looser than folder containment — a tier-0 operator could delete ANY tenant's task, a tier-1 any same-world sibling's. Fixed by decoupling containment into a routd-internal per-face predicate (agent → tier `AuthorizeStructural`, REST → `ownsFolder`); TDD-confirmed the leak and its close. (`0d25b687`)
- **routes REST tier-1 over-restriction (fixed).** The same tier-in-handler bug denied a tier-1+ REST token management of its OWN folder's routes (403). The decouple corrects it — REST containment is now own-or-descendant, tier-independent. (`0d25b687`)

### Fixed

- **`proxyd_routes` `redirect_to` data loss.** The `redirect_to` field was dropped on export/apply; now round-trips. (`a8b3c17d`)
- **Secrets read surface removed from OpenAPI.** The `secrets` resource no longer advertises a read/list operation — secret values are write-only over the API. (`a8b3c17d`)
- **`[[ext]]` apikey-query secret leak.** The query-string credential is now scrubbed from the response even on a transport error; `json-body` and `apikey-query` guard against an empty resolved secret. (`2813d545`)
- **Env-profile `.env` fallback carried only one model key.** The operator-default fallback now carries all four model keys (`ANTHROPIC_API_KEY`, `CLAUDE_CODE_OAUTH_TOKEN`, `OPENAI_API_KEY`, `CODEX_API_KEY`). (`2813d545`)
- **Surrogate refresh: bodyless 4xx is transient, not a reconnect.** A transient bodyless 429/4xx no longer nulls the credential and forces a needless reconnect — only a definitive OAuth error body (e.g. `invalid_grant`) signals reconnect; the still-valid refresh token is kept. (`e813efd5`)
- **GB1 silent-failure causes.** The silent-no-reply class rooted out: a turn that delivers nothing now logs ERROR, notifies the chat, and counts `arizuko_silent_turns_total` (`d65e73c2`); dispatch to an unregistered (ghost) group is refused with a chat notice instead of a config-less spawn (`c9979e78`); `DeleteGroup` cascades routes + engagement so no ghost targets remain — group delete is the hard invariant, cascade best-effort (`836d3f88`, `a4c4a68d`); `send_file` failure returns 422 and persists no row instead of a silent 200 that re-sent the document captionless and fileless (`d347a0dc`); golangci-lint errcheck+nilerr config + `make lint-strict` gate the swallow class statically (`3aa59fd3`).
- **compose: `ONBOARDING_ENABLED` reaches routd.** routd detects the route miss that fires chat-initiated onboarding; without the flag in its scoped env file the greeting + admission queue never fired. (`4b4d868c`)
- **PRODUCT.md manifests dropped the non-existent `facts` skill.** `facts/` is a directory written by find + recall-memories, not a skill; `create --product` no longer lists it. (`a96630c0`)
- **Chats stay answered — no more dying or forgetting after a quiet spell.** routd resumes one Claude Code session per chat, but the CLI's 30-day transcript retention pruned it out from under a long-quiet chat → "No conversation found" → the turn errored and the thread's context was dropped. Now the resume is skipped when the transcript is gone (start fresh silently, the error is never surfaced), and transcripts are kept effectively forever (`cleanupPeriodDays` pinned, since Claude Code has no true disable). (`c1779c71`, `fda067b2`, `af9bf7fa`)
- **Typing indicator stays on through long turns.** The refresher's 10-minute backstop fired before a healthy long turn (~19.5m run cap) could finish, so the indicator vanished mid-work; raised to 20m + a regression guard proving typing clears on every non-delivery exit. (`de902517`, `a4775ead`)
- **Per-group host mounts actually work.** `MOUNT_ALLOWED_ROOTS` was never plumbed through `arizuko generate`, so per-group data mounts (e.g. backtest datasets) were silently denied platform-wide; now carried into runed's env and surviving regen. (`022c8757`)
- **ipc `writeJSON` marshal-error swallow now logged.** A `json.Marshal` failure dropped the tool result and left the caller to time out with no trace; it now logs ERROR. (`7464e306`)

### Changed

- **runed is fully DB-stateless (spec 5/P).** Dropped the in-memory admission FIFO; over-cap / folder-busy returns a retryable `busy` reject that routd requeues off the `spawns` table — one queue, owned by routd, no over-admit. (`04111d6f`, `64354707`)
- **Phase-5 specs renumbered + split-consistent.** `5/5` retired (folded into `5/17-openapi-mcp`), phase-5 numeric gaps closed (`5/30`–`5/46` → `5/3`–`5/18`); `5/8-yaml-manifests` + `5/16` made honest to the split (per-owner-DB apply + `config_version`, single-source resource model). Docs-only. (`f7af8457`, `39e7a941`, `5d94fa57`)
- **Docs repositioned to the platform bet.** Landing rewritten to the `5/A` grand-message order with a new lead — many specialized agents, one self-hosted platform (isolation that keeps memory, hand-offs through the org tree, `@folder` chat pinning) — plus a codex honesty pass (absolutes → shipped truth: SQLite state named next to folder state, crackbox conditional, git as possibility). slack-team gains the departments showcase; README lede matches. (`0dc9a49b`, `42e065c6`, `4e163126`)
- **Platform specs pulled into 5/: HITL + portability.** `17/4` → `5/19-hitl-firewall`, collapsed per codex+fable review (one `pending_actions` resreg resource, injected `CheckHold` at the MCP choke point, no dispatcher — the agent re-issues one-shot by args-hash); `17/7` → `5/20-ant-portability` (sharable products as the plugin system). Socials-daemon direction stubbed (`specs/17/A`). Specs-only. (`6e9b0fb0`, `da5590de`, `a21b68c1`)

---

## [v0.57.0] — 2026-07-01

> arizuko v0.57.0 — credential model + external REST tools
>
> Model API keys now live in their own dashboard section, agents see only the tools they're granted, and arizuko can call REST APIs like DNS providers directly — with the token brokered so it never enters the container.
>
> • Model keys — `/dash/me/env`: set your `ANTHROPIC_API_KEY` / `OPENAI_API_KEY` / `CODEX_API_KEY` in a dedicated section, kept user-scoped
> • Grant-gated tools — an agent's tool list shows only what its folder is granted; ungranted connectors stay hidden
> • External REST tools — `[[ext]]` descriptors let arizuko call Cloudflare / Porkbun / Gandi / Namecheap DNS APIs directly; the token never enters the container
> • BYOA fix — your own capability key (e.g. `GITHUB_TOKEN`) now resolves for MCP connector calls, not just the folder default
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- **Env-profile key model + `/dash/me/env`.** Model API keys (`ANTHROPIC_API_KEY`, `CLAUDE_CODE_OAUTH_TOKEN`, `OPENAI_API_KEY`, `CODEX_API_KEY`) get a dedicated dashboard section, distinct from capability tokens at `/dash/me/secrets`. The store rejects these keys at folder scope — user-scoped only. (`95f4ab6e`, `b52c0f81`)
- **Grant-gated `tools/list`.** MCP connector and `[[ext]]` REST tools register into an agent's tool list only when `Authorize(folder, scope)` passes; default tier allows all, an explicit deny hides the tool. Call-time grant check stays as defense in depth. (`90a28180`)
- **Shape-3 REST descriptor.** `[[ext]]` TOML blocks map tool names to REST endpoints; arizuko makes the HTTP call directly and injects the secret from the table — bearer / apikey-header / apikey-query / basic / json-body auth, path-param substitution, response scrubbing. Built-in providers: Cloudflare, Porkbun, Gandi, Namecheap. (`a528fbe1`, `0de4ef3c`)

### Fixed

- **BYOA key invisible to MCP connectors.** `ConnectorSecrets` resolved folder scope only, so a user's own capability key (e.g. `GITHUB_TOKEN`) never reached the connector subprocess. Now threads `callerSub` and resolves the triggering user's key via `FolderSecretsForUser`. (`0d244973`, `161ea01a`)
- **`/dash/me/secrets` DELETE bypassed the env-profile guard.** DELETE accepted env-profile key names that CREATE and PATCH rejected. Guard added. (`0de4ef3c`)
- **Ext provider descriptor correctness.** Porkbun `{record_id}`→`{id}`, Namecheap base/path split, Gandi `rrset_name`/`rrset_type` param names. (`0de4ef3c`)

### Changed

- **Credential model spec (`5/14`) shipped; surrogate OAuth (`5/15`, ex-`11/14`) drafted.** Three credential types — env-profile / capability / infra — resolution chain, and write paths consolidated; OAuth write-path split into its own design-complete spec; `5/13` reduced to handler shapes. (`659ead85`)

---

## [v0.56.0] — 2026-06-26

> arizuko v0.56.0 — BYOA secrets + Discord thread replies + groups config
>
> Users can now bring their own API keys via the dashboard; Discord threads now stay live after the bot's first reply; per-group settings (model, threading, observe window) consolidated into a single JSON config column.
>
> • BYOA — `/dash/me/secrets`: store personal API keys (e.g. `ANTHROPIC_API_KEY`) encrypted at rest; they override the group's keys for your spawns
> • Discord threads — bot now responds to follow-up messages in threads it started, without requiring `@mention`
> • Thread fix — `thread_replies=false` suppresses new thread creation only; in-thread replies still land in the thread
> • Groups config — behavioral settings migrated to a JSON config column; `arizuko group thread-replies` CLI
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- **BYOA user secrets.** Web-chat users can bring their own API keys (e.g. `ANTHROPIC_API_KEY`) at `/dash/me/secrets`; keys override the group's keys for that user's spawns and are sealed at rest under `SECRETS_KEY`. (`24d0b545`)
- **`arizuko group thread-replies` CLI.** Set per-group threading preference from the host: `on` / `off` / `default`. (`7e10c71c`)

### Fixed

- **Discord thread follow-up.** Bot now responds to messages typed in a thread it started, without requiring an explicit `@mention`. The promotion gate (`ReplyTo != ""`) was blocking `threadHasBotMessage` for Discord — Slack always sets `ReplyTo` for in-thread messages; Discord does not. (`68b24a84`)
- **`thread_replies=false` over-suppression.** Setting a group to never start new threads also silently dropped the `threadID` for in-thread triggers, sending replies to the main channel where the thread participant couldn't see them. Now only new-thread creation is suppressed. (`89fbe3cf`)
- **Channel heartbeat re-registration.** `chanlib` re-registers with routd every 3 minutes to survive auto-deregister on inactivity; previously a deregistered adapter silently dropped outbound. (`3625947b`)
- **Log-channel silent delivery drop.** Failed sends from deregistered log channels were silently discarded. Failed sends now log. (`8e61521a`)
- **`arizuko network` wrong DB.** CLI opened `messages.db` instead of `routd.db` for egress-rule reads; rules were always empty. (`2dfa5670`)
- **Durable typing on steered turns.** Typing indicator no longer clears mid-turn when the delivery target is steered; cleared on actual delivery. (`d77464aa`)

### Changed

- **Groups config JSON column.** Per-group behavioral settings (`model`, `thread_replies`, `observe_window_messages`, `observe_window_chars`, `open`) migrated from individual SQL columns into a single `config` JSON column. No backwards compatibility; migrations auto-apply on restart. (`eb968c20`)
- **routd internal cleanup.** `threadHasBotMessage`/`replyTargetIsBot` moved to `DB` methods; group config setters route through `store.New`; `AllGroups` now includes `container_config`; secrets `writeLog` hardened. (`75887187`)

---

## [v0.55.0] — 2026-06-19

> arizuko v0.55.0 — dashboard hardening + reply threading
>
> Security, correctness, and reliability improvements across the board: dashboard CSRF guards, XSS fixes, and 14 codex-audit bugs resolved; ⏳ status messages now thread with replies instead of posting to the main channel; timed tasks no longer go NULL next_run on enqueue failure.
>
> • Dashboard — CSRF guard on state-mutating forms, pair-status XSS fix, routes PATCH authz, label validation, nav/design polish (codex + design audit, 14 bugs)
> • routd — `deliverTurn` centralizes threading policy; ⏳ status messages thread with the triggering reply
> • timed — reschedule with `computeNextRun` on enqueue failure; tasks no longer drop to NULL `next_run`
> • chanlib — typing indicator starts even when eager send fails; stale-inbound is 200 not 503
> • codebase — 3-round dead-code sweep (MatchesAudience, MintNarrower, GetState/SetState, NoSocial embeds, LastStatusAt, 100+ lines removed)
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- **Dashboard CSRF + authz.** State-mutating dashd forms now carry a CSRF token; routes
  PATCH enforces folder ownership; pair-status endpoint is XSS-clean; label inputs are
  validated server-side. (codex audit: 14 items resolved across `29e759f7`/`91159586`/`80bd29da`)
- **⏳ status messages thread with replies.** `deliverTurn` centralizes threading policy;
  callers no longer supply `threadRoot` directly. Status messages (`<status>…</status>`)
  now appear in the same Slack/Discord thread as the reply, not the channel root. (`4fd19264`)
- **timed: NULL next_run on enqueue failure.** On a transient queue error, `reschedule`
  now calls `computeNextRun` so the task's next fire time is correct instead of NULL. (`b55d0c2a`)
- **chanlib: typing indicator on transient send failure.** Typing loop now starts even when
  the eager send fails with a transient error, preventing silent dead typing. (`a0117c46`)
- **chanlib: stale inbound is 200, not 503.** Health returns 503 only when the platform
  connection is genuinely down; stale-inbound is informational. Fixes slakd false-positive
  unhealthy. (`bc6dd1dc`)
- **jid_prefix_mismatch for internal daemons.** `timed`/`onbod` `POST /v1/messages` was
  blocked since the June 14 security commit; fixed entry ownership check. (`62c6edfc`)

### Changed

- **codebase refine (3 rounds).** Deleted dead exports: `MatchesAudience`, `MintNarrower`,
  `Caller.Tier`, `GetState`/`SetState`, `SetPaneStatusAt`, `LastStatusAt`, `routerSvc`,
  `EnvDur`, `fileResolver`/`FileURL`, `NoSocial` embed in teled/discd. Stale gated/gateway
  comments removed. `reditd` now checks response status codes. `UserAgent` bumped to v0.55.0.
- **Agent status rule tightened.** `ant/CLAUDE.md` mandates `<status>` blocks on any turn
  with tool calls, not just "long tasks".

---

## [v0.54.0] — 2026-06-17

> arizuko v0.54.0 — cockpit control planes + chat session dashboard
>
> The operator dashboard gains four new control planes and a redesigned conversation view that works like ChatGPT — with session history, continue links, and search.
>
> • routd control plane — errored chats with retry; runed control plane — active spawns with kill
> • Audit log browser — every operator action, filterable by category, actor, and folder
> • Usage analytics — 7-day instance totals, per-group breakdown, and daily volume chart
> • Chat session list — auto-titled sessions grouped Today/Yesterday/7 days/Older with continue links and search
> • Branding — `ASSISTANT_NAME` labels the nav and page titles; `DASH_ACCENT_COLOR` overrides the CSS accent per instance
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- **routd control plane.** `GET /dash/routd/` — operator-gated: errored chats grouped by
  JID (count, last error, retry button), pending outbound count, route and group totals.
  `POST /dash/routd/retry` clears `errored=0` for a chat JID.
- **runed control plane.** `GET /dash/runed/` — active spawns (state queued/running) with
  per-run kill form, recent runs colored by state/outcome/duration.
  `POST /dash/runed/kill` proxies to `RUNED_URL /v1/runs/stop` using the service token.
- **Audit log browser.** `GET /dash/audit/` — full `audit_log` table with category, actor,
  and folder filters; cursor pagination (51-row look-ahead); outcome colored. Read-only.
- **Usage analytics.** `GET /dash/usage/` — three summary cards (total msgs, tokens, cost
  over 7 days), per-group table sorted by token spend, 7-day daily volume breakdown.
- **Chat session list (ChatGPT-style).** `handleChatPortal` shows all past sessions from
  `chat_sessions` table, grouped Today/Yesterday/7 days/Older. Each row shows an
  auto-title (first user message body, truncated) and a Continue link (`/chat/<token>/`).
  Supports `?q=` title search and `?group=` filter.
- **`chat_sessions` table.** Minted at `POST /dash/chat/<folder>/` — raw token stored
  alongside the folder and created_at so sessions are reconstructable. Queried with a
  first-message JOIN for auto-title derivation.
- **Nav identity badge.** Caller name and ◆ operator indicator always visible at the right
  of the nav bar as a profile link.
- **Relative activity timestamps.** `relativeTS` renders "5m", "2h" etc.; full ISO
  timestamp in `<abbr>` tooltip. Status errored count links to `/dash/routd/`.
- **Branding support.** `ASSISTANT_NAME` → nav label and `<title>` suffix.
  `DASH_ACCENT_COLOR` → CSS `--accent` override appended by `dashHead()` for white-labelling.
- **hub.css palette.** `theme/theme.go` updated to arizuko gold `#d4af37` accent, navy
  `#0a0e1a` background, monospace body font. Added `--hover`, `--accent2`, `--bright` vars.

### Fixed

- **XSS: `folderPath` in form action.** `chat.go` form action attribute now wraps
  `folderPath(first)` with `esc()`, preventing a folder name with `"` from breaking out.

### Tests

- `splitAdminDash` DSN names now per-test (`t.Name()` suffix) — no shared-state race on
  parallel runs.
- `TestHandleChatNew_nilDB`: 303 redirect when `d.db` is nil.
- `TestAuditNilDB`: 200 unavailable banner, not panic.
- `TestAuditActorFilter` / `TestAuditFolderFilter`: filter params return only matching rows.
- `TestRoutdRetryNonOperatorForbidden` / `TestRunedKillNonOperatorForbidden`: 403 gate.
- `TestBrandNameAccentPropagation`: `brandName` and `accentOverride` appear in portal response.

---

## [v0.53.2] — 2026-06-16

> arizuko v0.53.2 — sign-in flow fixed; branded login page
>
> Signing in via Google/GitHub/Discord now lands you in the dashboard as expected.
>
> • Auth cookie path fixed — proxyd exchanges the `refresh_token` cookie with authd (`POST /v1/refresh`) and stamps identity headers; previously the authd-issued cookie was invisible to proxyd
> • Login page branded — uses `theme.Page` with `.oauth-btn` links; shows a "Not authorised" banner on `?error=unauthorized`
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

---

## [v0.53.1] — 2026-06-16

> arizuko v0.53.1 — auth redirect bug fixed
>
> The `/auth/login` page on HTTPS deployments no longer redirects the browser to `http://authd:8080` (the Docker-internal address). Auth flows were silently broken on all non-local deployments.
>
> • proxyd proxies `/auth/*` to authd instead of issuing a 302 to the internal URL; the browser only ever sees the public `WEB_HOST`
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

---

## [v0.53.0] — 2026-06-16

> arizuko v0.53.0 — operator cockpit: services hub and federated dashboards
>
> The operator dashboard gains a live services grid and federated per-daemon control planes for onboarding and scheduled tasks.
>
> • Services hub — `/dash/services/` probes all 8 core daemons concurrently; DNS failure = unknown, refused/timeout = err (was always unknown); linked tiles for built pages only
> • Onboarding queue — `GET /v1/onboarding` list + approve/deny/reprompt; `/dash/onbod/` control plane with action buttons
> • Scheduled tasks control — `/dash/timed/` shows task table, loop health, lag/stuck flags via routd `/v1/tasks`
> • Portal alert banner — landing page promotes already-computed errored-chat and failed-task counts into a visible banner with link to status
> • Proxyd federated routing — `/dash/onbod/` and `/dash/timed/` route to their own daemons; `/dash/` catch-all remains dashd
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- **Cockpit services hub (spec 6/1).** `GET /dash/services/` — operator-only tile grid,
  8 core daemons, concurrent 500ms `/health` probes. `classifyHealth` now distinguishes
  DNS failure (container not deployed = `unknown`) from connection-refused/timeout (daemon
  down = `err`). Tiles with a built control plane link to it; others render as plain text
  until the page ships.
- **Onboarding queue API.** `ListOnboarding`, `ApproveOnboarding`, `DenyOnboarding`,
  `RepromptOnboarding` in `store/onboarding.go`. Four new `GET/POST /v1/onboarding`
  routes in onbod, gated by `invites:write` scope.
- **`/dash/onbod/` federated dashboard.** Operator-gated table of the admission queue
  with approve/deny/reprompt action buttons as form POSTs.
- **`/dash/timed/` federated dashboard.** Reads tasks from routd `GET /v1/tasks` via
  service bearer (no direct DB read), shows loop health in-memory with lag/stuck flags.
- **Portal alert banner.** `handlePortal` promotes `erroredCount`/`failedTasks` (already
  computed) into a visible `banner-warn` with a link to `/dash/status/`.
- **Playwright harness targets.** `make play` (Playwright suite, was `test-dash`),
  `make integration` (pure integration tests), `make test-all` (unit + integration + play).
- **Proxyd federated routes.** `/dash/onbod/` → onbod:8080 and `/dash/timed/` → timed:8080
  added to `coreProxydRoutes` before the `/dash/` catch-all → dashd.
- **BUGS.md.** Open-issues queue seeded with critique findings: spec 6/1 read-path
  contract, missing audit-log page, missing usage/analytics page, relative timestamps,
  nav identity signal.

### Fixed

- **`classifyHealth` distinguished DNS from refused.** Previously mapped all errors to
  `unknown`; a daemon that is genuinely down in production was indistinguishable from
  a container not deployed. Now: DNS lookup failure → `unknown`; refused/timeout → `err`.
- **prettier exclude for BUGS.md.** `.pre-commit-config.yaml` had `bugs\.md$` (lowercase);
  file is `BUGS.md` — hook failed on every commit.

---

## [v0.52.0] — 2026-06-15

> arizuko v0.52.0 — threads, mentions, and reliability
>
> Reply threading lands on every platform, Slack @mentions reliably reach the agent, and a whole class of silent failures got fixed.
>
> • Replies thread, sends don't — `reply` starts/joins the platform thread (Discord, Slack, Telegram); `send` is top-level; preference per group
> • Thread @mention promotion — replies inside a thread where the bot already posted auto-promote to mention, so the agent stays in the conversation
> • Slack @mentions delivered — `app_mention` events were silently dropped since launch; now wired; outbound text converts CommonMark → mrkdwn
> • Turn retry on OOM/timeout — a run killed mid-flight reschedules with 10s backoff instead of failing permanently
> • Observability — spans, 9 metric families, and HTTP middleware (OTLP-exportable); ARIZUKO_DEFAULT_MODEL sets the instance default model
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- **Reply threading (spec 5/L, 5/T).** `reply` lands in a thread off the trigger
  message (Slack threads on TS, Discord starts one if needed, Telegram replies inline);
  `send` posts top-level. Per-group `thread_replies` preference (on by default for
  group chats, off in DMs). Thread-participation mention promotion: replies in a
  thread where the bot already posted are promoted to `verb=mention` automatically.
- **Turn retry.** Runs killed by SIGKILL, OOM, or container timeout reschedule
  with a 10s backoff instead of counting as failures and draining the breaker.
- **Observability (spec O).** `obs/` gains spans (turn lifecycle, model call,
  MCP tool, container spawn, token mint/refresh), 9 metric families, and an HTTP
  middleware. Set `OTEL_EXPORTER_OTLP_ENDPOINT` to export; zero overhead when unset.
- **Instance model control.** `ARIZUKO_DEFAULT_MODEL` sets the agent model instance-wide;
  per-group override (`ARIZUKO_MODEL` from the group's grants or secrets) is now
  delivered as `docker -e` so the per-group choice actually takes effect.
- **Mid-turn progress + timeout summary.** `<status>` lines stream to the channel
  while the agent works; on `RUNED_RUN_TIMEOUT` the agent gets a graceful "you're
  running out of time" nudge instead of a hard kill.
- **proxyd redirect_to (migration 0072).** DB-backed exact-path redirect on
  `proxyd_routes`; `/arizuko → /pub/arizuko/` row added on krons.
- **proxyd /priv/<folder>/ (spec 5/10).** Folder-scoped grant check on the private
  web surface — caller's folder must contain the target folder, mirrors WebDAV.
- **chanreg reliability.** Dead JID self-evicts from the outbox (no head-of-line
  block); permanent 4xx sends surface to the agent for correction (not retried as 502).
- **Agent skills (migrations 160-161).** Creative bundle (14 skills: diagrams,
  ASCII art, web designs, video scripts…), `/browse`, `/sonnet` + `/haiku` subagent
  dispatch, model-economy guidance. `/migrate` self-heals a missing merge-base.

### Fixed

- **slakd: app_mention events delivered.** `dispatch()` was hitting the default
  no-op branch; wired to `handleMessage` with `verb="mention"` unconditional (fixes
  BotUserID startup race that suppressed the verb via text-scan).
- **routd: thread mention via MCP path.** `threadHasBotMessage` now also matches
  on `turn_id` so the first bot reply (stored `topic=""` by the MCP path) is found.
- **Skill migrations unstick.** `/migrate` is refreshed from `/opt/arizuko/ant/`
  on every spawn; routd clears the session first so the agent reads the fresh skill.
- **timed: sub-folder cron stall.** PathEscape the task ID in the reschedule URL;
  tasks with a `/` in the folder path were silently stalling.
- **routd: re-arm stranded tasks.** Scheduled tasks left in `firing` state across
  a restart are re-armed on startup.
- **webd /chat 502.** `service:webd` was not granted `messages:write`; fixed.
- **Turn double-execution.** routd now out-waits runed's RunTTL so a slow spawn
  doesn't get dispatched twice on timeout.
- **runed: ctx honored.** Container is killed when routd drops the request (not
  left running until container timeout).
- **runed: EndSpawn/EndSession errors logged.** Silent discard could leave a spawn
  in `running` state forever; now logged at `Error` level so the operator can
  identify and reset zombie spawns.
- **Less channel noise.** MCP reply rows carry turn_id to suppress duplicate
  result prose; isolated cron turns (`compact-memories`) never deliver a reply.
- **Quiet agents don't trip the breaker.** Silent turns (agent chose not to reply)
  no longer count as failures.
- **Clearer tool errors.** Bad emoji on a Slack reaction → 400 the agent can
  correct, not a 502. Caller-input errors in chanlib → 400, not 502.
- **Discord typing in thread.** Typing indicator now shows in the live thread,
  not the parent channel.
- **slakd: mentions resolve to names.** The bot's own `@mention` token renders as
  `@AssistantName`; no `users:read` scope needed.
- **vited scoped watcher.** Only watches the served trees; cleans up on SIGTERM.

---

## [v0.51.0] — 2026-06-09

> arizuko v0.51.0 — uniform MCP+REST, web vhosts, leaner core
>
> Every operator action is now reachable both ways (agent MCP and HTTP REST), each world gets its own web address, and a big internal cleanup makes each daemon own its surface.
>
> • Uniform MCP+REST — manage ACLs (`add_acl`/`remove_acl`), invites (`invite_create`/`list`/`revoke`), and post/forward/quote/repost/voice from agents OR HTTP, one handler each
> • Web virtual hosts — each world is reachable at its own derived hostname (e.g. `krons.fiu.wtf` → that world), no per-host config; `get_web_presence` tells an agent its public URL
> • Slack stays put on quiet channels — the watchdog no longer restarts on silence, only on real auth failure (fixes the marinade flap)
> • Directory URLs serve `index.html` (`/pub/<x>/foo/` now resolves)
> • Leaner core — removed ~900 lines of dead monolith-era code; each daemon owns its own auth/routes/groups surface
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- **Uniform MCP+REST surfaces (spec 5/5).** `add_acl`/`remove_acl` MCP tools
  (twins of `POST`/`DELETE /v1/acl`); `invite_list`/`invite_revoke` MCP tools +
  revived `invite_create` (was dead in the split); REST turn-face
  `POST /v1/turns/{id}/{post,forward,quote,repost,send_voice}` for the social/feed
  verbs that were MCP-only. One shared renderer per resource feeds both faces.
- **Web virtual hosts (spec 5/V).** A world `W` is reached at the derived host
  `W.<HOSTING_DOMAIN>`; proxyd 302s it to `/pub/W/`. `WEB_VHOST_ALIASES` overrides
  the host for label≠world cases. `get_web_presence` MCP tool + `GET /v1/web_presence`
  report a folder's canonical host + public/private URLs.

### Fixed

- **proxyd:** `/invite/{token}` accept URLs were unreachable (no route + unset
  `AcceptURLBase`); both wired.
- **slakd:** the inbound watchdog restarted on quiet channels (Events-API silence
  ≠ dead), causing redeploy-window flapping that disabled Slack subscriptions; now
  exits only on `auth.test` failure.
- **vited:** trailing-slash directory requests (`/pub/<x>/foo/`) 404'd instead of
  serving `index.html`.
- **cli:** `arizuko group add`/`rm` wrote to `messages.db`, but groups/routes live
  in `routd.db` post-split — now routd.db-preferring + audit-free.

### Removed

- Retired `vhosts.json` + the in-place host rewrite (replaced by the derived
  redirect); the `set_web_host`/`get_web_host` MCP tools; the dead `get_history`
  MCP alias; the entire dead proxyd-era local-OAuth mount layer in `auth/` (authd
  owns OAuth); and monolith-era leftovers in `store/`/`core`. Each daemon owns its
  own surface (~900 lines net).

---

## [v0.50.0] — 2026-06-07

> arizuko v0.50.0 — the monolith is gone
>
> arizuko now runs as three focused daemons instead of one — and Telegram replies that were silently failing are fixed.
>
> • The `gated` monolith is retired — auth, routing, and execution are now separate daemons (authd / routd / runed)
> • Telegram replies work again — including second accounts that were silently dropping every outbound message
> • Tighter isolation — every action is bound to your folder, identically on the agent (MCP) and REST surfaces
> • Eight new creative skills — ASCII art, diagrams and more, auto-discovered on demand
> • Routing is self-documenting — the agent explains trigger / observe / mention-only correctly
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Removed

- **The `gated` monolith is deleted** (~8000 LOC: the `gated`, `gateway`, and
  `api` packages). The daemon split — `authd` (sole token authority), `routd`
  (conversation/router + in-process per-turn agent MCP host), `runed`
  (container execution: the only daemon with the docker socket + crackbox) —
  is now the only topology. The `CUTOVER_SPLIT` flag is gone; every instance
  runs the split. Specs 5/1, 5/E, 5/P shipped.

### Fixed

- **Telegram replies failed whenever an adapter's channel name differed from
  its daemon.** Channel adapters exchanged their service token under
  `CHANNEL_NAME` (e.g. `telegram`, `telegram-rhias`) instead of their daemon
  principal (`teled`), so `authd` 401'd the exchange and every outbound reply
  fell back to a token `routd` rejects. Adapters now exchange as
  `AUTHD_SERVICE_NAME` (the daemon, written per adapter by compose);
  multi-account variants share the base principal. Telegram was the only
  affected live instance.

### Changed

- **Uniform authz middleware in `routd`.** authn (who) and authz (may you do
  THIS to THESE params) are two orthogonal layers; the authz gate binds
  `(action, required-scopes, target-resolver)` at registration and runs one
  folder-containment decision, identical across MCP and REST. Handlers that
  resolve a `jid`/`folder`/`run_id` bind it to the caller's folder, closing
  cross-folder access. Spec 5/5.
- **`runed` run-control hardened** — run-control endpoints enforce folder
  containment; the per-spawn token broker downscopes to per-turn agent tokens.
- **Migrate-split integrity** — the split migrator no longer silently falls
  back to a default token on a missing service key.

### Added

- **Eight creative skills** (adapted from NousResearch/hermes-agent, MIT):
  ascii-art, and seven more pure-capability skills. No daemon/MCP/route/schema
  change; all `/dispatch`-discoverable and user-invocable.
- **Self-documenting routing** — `self/chat-routing.md`: the chat `routes`
  table, first-match-wins ordering, and the trigger / observe / mention-only
  intents the agent must tell apart.

### Docs

- Full split alignment across `ARCHITECTURE`, `README`, `ROUTING`, `SECURITY`,
  `EXTENDING`, `GRANTS`, `CLAUDE`, and per-daemon READMEs — `gated`/`gateway`
  references rewritten to `routd` (routing/MCP/secrets/ACL) + `runed`
  (container spawn, egress isolation).

---

## [v0.49.0] — 2026-06-01

> arizuko v0.49.0 — sharper replies and an accurate reference site
>
> The agent now formats and threads replies correctly across Telegram, Slack and Discord, and the reference docs match the running code again.
>
> • Telegram replies render right — bold and headings no longer show raw markdown
> • Per-channel styles refresh every turn — tone/format fixes actually take effect
> • Reliable thread replies — the agent resumes Slack/Discord threads instead of restarting
> • Reactions work while messaging is paused — read-only channels can still react
> • Reference docs rebuilt to match the code — schema, MCP tiers, env vars, changelog
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- **Daemon split flipped to in-process MCP.** routd now hosts the agent's
  per-turn MCP socket itself; runed is a pure container-spawner (the
  runed→routd federation is gone). Built and tested behind `CUTOVER_SPLIT`;
  default deployments still run the gated monolith — nothing changes for live
  instances yet.
- **Output styles refresh every spawn** (was skip-existing), so per-channel
  format/tone edits reach every group. Spec 5/Y.
- **Docs reconciled to code** — repo docs, per-package READMEs, specs, and the
  reference site (schema → migration 0071, MCP tool tiers, split env vars,
  package symbols) all match the running code.

### Fixed

- **Security — dashd memory endpoints now require admin.** `PUT`/`DELETE
/dash/memory/{folder}/{file}` wrote/deleted any group's `MEMORY.md` /
  `PERSONA.md` / `CLAUDE.md` with no authorization — any logged-in user could
  cross-tenant overwrite or delete them (and a logged-in operator could be
  CSRF'd into it). Both handlers now require an admin grant on the target folder.
- **Output styles now actually refresh on every spawn** — the new overwrite
  couldn't replace files left root-owned by a past sudo op; it unlinks before
  rewriting so the styles update instead of silently staying frozen.
- **Release announcements deliver again** — the `/migrate` broadcast used the
  wrong send parameter (`jid` instead of `chatJid`), so version announcements
  silently never reached any channel.
- **Telegram formatting** — `**bold**` and `#` headings render correctly (teled
  converts markdown→HTML; the per-surface guidance was backwards).
- **Thread resume** — the agent resumes only valid session UUIDs and treats
  placeholders as fresh, fixing Slack/Discord threads that sometimes restarted.
- **SEND_DISABLED** channels still allow reactions/edits/pins while blocking
  messages (read-only-with-reactions).
- **routd correctness (dormant split):** breaker no longer trips on clean runs;
  round_done delivered; steered turns marked done; dispatch forwards
  model/container-config/isolation; double-persist removed; GetRoute 404-vs-500;
  route-token JID validation.
- **invite_create** tool tier description corrected (0-1); **eval** skill
  queries fixed (errored moved to messages; migration-version source).

### Added

- **Egress allowlist + grants wired to runed spawns** — restores crackbox
  network isolation on the dormant split.

---

## [v0.48.0] — 2026-05-30

> arizuko v0.48.0 — a correctness pass across the router and every adapter
>
> Deep bug-fix sweep: agent audit logging is back on, inbound messages no longer drop on transient failures, /health stops lying after a disconnect, and reply threading is fixed on email + Mastodon.
>
> • MCP audit logging restored — agent tool calls are recorded again (was silently off)
> • No dropped inbound — Bluesky + X stop losing messages on a transient send failure
> • Honest /health — Telegram/Slack/X report disconnected when the platform link drops
> • Reply threading fixed on email + Mastodon; adapter capabilities now match reality
> • 74+ new tests across 13 packages
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- Test coverage: 74+ unit/integration tests across gateway, ipc, queue, container,
  chanlib, store, the channel adapters, webd, proxyd, dashd, routd, runed, authd.
- Split-daemon groundwork (authd/routd/runed, dual-verify, compose-wire) lands
  additively behind the `CUTOVER_SPLIT` flag — dormant; default deployments run gated.

### Fixed

- **gateway**: `SetAudit` preserved across `Run` (per-tool-call MCP audit was silently
  nil in prod); `transcribeOnce`/`downloadFile` close the body + error on non-200 /
  oversize (no leak, no silent truncation); `sendDocument`/`sendVoice` honor
  `SEND_DISABLED_CHANNELS`; `groupBySender`/`processWebTopics` batch consecutive runs
  (preserve causality); group-create rolls back on `AddRoute` failure (no orphan group);
  `observeWindow` first-match; `sendVoice` validates text length.
- **adapters**: cap-map drift corrected + a per-adapter consistency test so it can't
  recur; **bskyd** marks a notification seen only after delivery succeeds (no inbound
  loss); **twitd** advances the mention cursor only after router ack (no dropped
  mentions); `/health` clears on poll/auth failure for **teled/slakd/twitd**; **emaid**
  `In-Reply-To` + **mastd** `ReplyTo` threading; **teled** cancel race + empty-photo
  panic + reply-to fallback.
- **authd/routd/runed** (dormant split): parity, spec-conformance, and dual-verify
  hardening — additive, behind `CUTOVER_SPLIT`, not active by default.

---

## [v0.47.0] — 2026-05-30

> arizuko v0.47.0 — docs you can navigate, a chat that remembers
>
> The docs site got a full redesign and the "ask the agent" chat became a real, persistent popup; a batch of platform-reply bugs are fixed.
>
> • Docs — reference & components get a navigable three-pane; concepts, how-to & products read as a guided tour; version + updated on every page; old docs preserved at `/legacy/`
> • Chat — the ask-the-agent widget is now a bottom-docked popup (full-screen on mobile) with persistent, browsable threads
> • Bluesky — default replies/likes/deletes now resolve (were silently failing)
> • Reddit `delete` works; email history carries the trust signal; X/Telegram cursor fixes
> • Under the hood — authd token authority, routd/runed daemons, proactive interjector land as additive groundwork (not yet switched on)
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- **Docs two-chrome system** (spec 5/D) — every doc page uses one of two reused
  layouts: a navigable three-pane (left nav + content + right TOC) for the
  catalogues (`reference/`, `components/`), and a thin-nav guided-tour layout
  for the learning sections (`concepts/`, `howto/`, `products/`). Landing +
  security stay one-pagers. The global footer carries the version + a
  "previous docs" link; each page carries a git-stamped updated date. The
  pre-redesign docs are preserved at `/pub/arizuko/legacy/`.
- **Rebuilt "ask the agent" chat widget** — a bottom-docked popup that expands
  upward on desktop and goes full-screen on mobile, with persistent, browsable
  threads (localStorage visitor id + thread list, 30-day prune) and a new
  `GET /chat/<token>/<topic>/messages` endpoint that loads a thread's history
  before the live stream connects. Backed by a dedicated `arizuko/support`
  group with the docs + codebase in context.
- **authd auth surface** (cutover step 1, additive) — `POST /v1/tokens`
  (issuer-mint + downscope), `POST /v1/service-token`, `/auth/*` OAuth in
  authd, and an `auth.TokenSource` service-token bootstrap. The live HS256
  path is unchanged; the cutover flip stays gated.
- **routd + runed daemons** (additive) — the conversation/execution split
  lands as code; gated still orchestrates.
- **Proactive interjector** (spec 5/6) in the routd loop.
- **`arizuko plan` + `arizuko get`** — resreg manifest preview + per-resource
  export.

### Fixed

- **Bluesky** — inbound messages now carry the full `at://` URI as their id, so
  an agent's default reply / like / delete resolves (a bare rkey made them
  silently fail); `Send` returns the created post's URI.
- **Reddit** — the `delete` verb is advertised so it reaches the working impl.
- **X (Twitter)** — the mention cursor compares snowflake ids as BigInt, not
  lexically.
- **Email** — replayed history carries the trusted/untrusted Verb signal.
- **ipc** — `quote`/`repost` record outbound (own-feed threading + engagement);
  `list_acl` registration matches its tier enforcement.
- **authd verify hardening** — issuer pinned, missing `exp`/`nbf` rejected (no
  fail-open), ES256 pinned against alg-confusion, the retired-key forgery
  window closed, the refresh-token reuse race fixed.
- **Docs accuracy** — adapter callback route is `POST /send` (not `/v1/send`,
  fixed on 11 pages), the token-mint tier model, `path.Match` semantics, tier
  slash-count, JID is a plain string (not `net/url`), `arizuko token` CLI.

---

## [v0.46.1] — 2026-05-29

> arizuko v0.46.1 — reliability & auth fixes
>
> The agent stays in the conversation, scheduled tasks fire on time, and a batch of routing, delivery, and auth bugs are gone.
>
> • Slack threads — the agent auto-attends a thread it started, no re-@mention needed
> • Auth — pin/unpin/pane/inspect tools that were wrongly denied for everyone now work
> • Scheduled tasks — fire correctly even when their next-run carries a non-UTC offset
> • Onboarding — the per-gate daily admission cap now holds across days
> • Web publishing — agents redirect a clean top-level URL into their own slot
> • Hardened — two data races, audit-webhook delivery, per-turn web-chat isolation, and a web/standard deploy break
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- **web_routes redirect serving on `/pub`** — proxyd now honours
  agent-registered `web_routes` rows on the `/pub/*` path (after the
  global `PUB_REDIRECT_URL`, before the vited proxy). Longest matching
  `path_prefix` wins: `redirect` → 302 prefix-rewrite
  (`redirect_to` + suffix, query preserved), `deny` → 403, `auth` →
  JWT gate then proxy, public/no-match → proxy as before. proxyd reads
  the table per-request via `store.AllWebRoutes` (no row cache, spec
  5/8). The `set_web_route` MCP tool now rejects a `redirect` whose
  `redirect_to` leaves the caller's own slot (`/pub/<folder>/...` or
  `/priv/<folder>/...`) — closes an open-redirect / cross-folder
  impersonation gap. So an agent can publish a clean top-level URL
  (`/pub/guides/*` → `/pub/atlas/guides/*`) without write access
  outside its slot.

### Fixed

- **Auth: 6 tools were permanently denied for every tier.**
  `pin_message`, `unpin_message`, `unpin_all`, `pane_set_prompts`,
  `pane_set_title` (since 6/D) and `inspect_tasks` (5/3) had no case in
  `AuthorizeStructural`, so they fell through to "unknown tool" and were
  refused even for root. Added the policy cases.
- **Data races** (caught under `-race`): per-turn state set by
  `submit_turn` vs the worker goroutine (gateway); unlocked `activeCount`
  read in the queue's `runForGroup`. Both guarded.
- **Routing reliability**: the queue's steer-into-dying-container
  teardown no longer starves groups waiting on the concurrency limit;
  `ObservedSince` watched-source context no longer vanishes after a
  topic's first turn (UNION arg/placeholder misalignment).
- **Delivery correctness**: web-chat SSE no longer closes the wrong
  turn's stream (`round_done` filtered by `turn_id`); `timed` fires
  tasks whose `next_run` carries a non-UTC offset; `reditd` no longer
  skips an item when delivery fails mid-poll; `linkd` 401-retry no
  longer replays writes with an empty body; `teled` multi-chunk HTML
  fallback no longer duplicates; `twitd` registers the `twitter:` JID
  prefix it actually uses.
- **Slack thread auto-attend**: a message in a thread the agent started is
  now treated as a reply-to-bot (`slakd` sets `ReplyTo`=thread root), so the
  spec 5/L promotion fires and the agent keeps responding without a re-
  @mention — instead of going silent once the engagement window closed.
- **Onboarding**: per-gate `limit_per_day` now counts by admission time
  (`admitted_at`, migration 0071) not queue time, so a prior-day backlog
  no longer drains past the daily cap.
- **CLI**: `arizuko token revoke` accepts an explicit `<owner_folder>` and
  `jidFolder` handles multi-segment folders (`web:acme/eng`), so tokens
  minted on behalf of a descendant (or under a nested folder) can be revoked.
- **Observability / infra**: audit web + system webhook batches are now
  flushed (were leaking + undelivered); proxyd logs a DB error instead
  of silently serving an empty route table; `compose` no longer emits a
  `proxyd` `depends_on` on `dashd` in web/standard profiles (broke
  `docker compose up`); `FlushSysMsgs` no longer double-delivers system
  messages on a commit failure; container idle-timer + egress nil-guard
  hardened.

### Changed

- **Dead code removed** (~175 lines, behavior-identical): proxyd's no-op
  per-request proxy cache; unused `store` proxyd-routes CRUD and `resreg`
  `Columns`/`Scan`; a write-only onbod `authSecret` field; narrowed
  slakd's `paneStore` interface.
- **Spec direction locked** (design, not yet built): the
  auth/genericization spine — central `authd` as sole ES256 signer,
  capability scopes replace tiers, service-JWT-at-boot, and a single
  big-bang `gated` split into `authd` (first) then `routd`/`runed`/`mcpd`.
  See `specs/5/{1,U,5,3,35}`, new `specs/5/N` (web publish single-source),
  and `specs/12/{16,17}` (messaging-gateway, mcp-firewall).

---

## [v0.46.0] — 2026-05-28

> arizuko v0.46.0 — full-text search, message actions, config-as-YAML, OpenAPI
>
> Agents can now search the whole message history, pin/edit/delete messages, and the entire cold-tier config is one reflective engine you export and apply as YAML with an auto-generated OpenAPI doc.
>
> • `find_messages` — FTS5 full-text search over messages (phrases, OR/NOT, prefix, NEAR; bm25-ranked + snippet)
> • Message actions — pin / unpin / edit / delete, native per platform
> • resreg engine + YAML manifests — one struct → SQL + REST + MCP + OpenAPI + YAML; `arizuko export`/`apply` round-trip the cold tier
> • `GET /openapi.json` on every daemon — engine-generated, no codegen
> • SDK 0.3.153 + tool deferral — connector tools load on demand, not every turn
> • Fixes — replies/voice/files thread correctly (`reply` is now the default response tool); FK CASCADE actually enforced
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- **`find_messages` MCP tool** — FTS5 full-text message search (spec
  5/C). Supports bare tokens, `"exact phrase"`, `a OR b`, `a NOT b`,
  `prefix*`, `NEAR(a b, 5)`; optional `scope` (chat_jid or folder
  subtree), `sender`, `since`, `limit` (default 20, max 200). bm25
  ranking + snippet. ACL gate is post-fetch `JIDRoutedToFolder` per
  row. `messages_fts` virtual table + sync triggers (migration 0070);
  `store.FindMessages` reads via `routed_to`.
- **Message actions: pin / unpin / edit / delete** — `pin_message`,
  `unpin_message`, `unpin_all`, `edit`, `delete` MCP tools on
  `chanlib.BotHandler` (spec 5/Z). Native per platform (Slack
  pins.add/remove/list, Discord channel pin, Telegram
  pin/unpinAll); adapters without a primitive return
  `*UnsupportedError` with a hint. `delete`/`edit` are own-message by
  default (platform enforces authorship); `:any` is a distinct grant.
- **resreg reflective engine + YAML manifests** — one typed `Resource`
  - `RowType` struct drives SQL CRUD, REST, MCP, OpenAPI, and YAML from
    a single declaration (spec 5/8). 10 cold-tier resources registered
    (`acl`, `acl_membership`, `groups`, `network_rules`,
    `onboarding_gates`, `proxyd_routes`, `routes`, `scheduled_tasks`,
    `secrets`, `web_routes`). `arizuko apply <inst> <manifest.yaml>` /
    `arizuko export <inst>` CLI: state-based apply in one tx,
    `config_version` compare-and-swap (`--force` bypasses), canonical
    YAML export. Token resources (`invites`, `route_tokens`) parked out
    of v1 — CLI/MCP only. `config_meta` migration 0067.
- **OpenAPI emission** — engine-generated `GET /openapi.json` (OpenAPI
  3.1) from `RowType` reflection, mounted on gated, timed, onbod, webd,
  proxyd, dashd (spec 5/8, subsumes 5/4). No huma/swag/codegen; public
  endpoint, cached per process. Aggregator landing at
  `/pub/arizuko/reference/openapi.html`.

### Changed

- **Agent SDK 0.2.34 → 0.3.153 + tool deferral** — `ant/` runs
  `@anthropic-ai/claude-agent-sdk` 0.3.153. Per-MCP-server `alwaysLoad`
  in `ant/src/mcp-servers.ts`: the `arizuko` core server (send / reply
  / inspect\_\* / send_file) stays eager; connector servers defer their
  tools behind the Tool Search Tool so a large connector catalog no
  longer floods every turn's context (spec 6/A § "Tools side: deferred
  disclosure").

### Fixed

- **Foreign-key enforcement** — `foreign_keys` now rides the DSN
  (`_pragma=foreign_keys(on)`) on both `store.Open` and `OpenMem`, so
  every pooled `database/sql` connection enforces it (a one-shot
  `db.Exec` only covered one connection, leaving the CASCADE FKs inert
  on the rest). The FKs in migrations 0068 (`web_routes.folder` →
  `groups.folder`) and 0069 (`route_tokens.owner_folder` →
  `groups.folder`) are now actually enforced: orphan rows are rejected
  and deleting a group cascades to its routes + tokens.
- **In-thread replies** — explicit `reply`/`send`/`escalate` and
  voice/file replies now thread to the originating chat thread (via the
  active turn topic) instead of leaking to the parent channel.
- **`reply` is the default response tool** — sharpened the `send`/`reply`
  MCP tool descriptions so agents thread their answers by default
  (`reply`); `send` is reserved for explicit fresh top-level messages.
  Fixes agents posting answers to the channel root instead of the thread.

---

## [v0.45.11] — 2026-05-26

> arizuko v0.45.11 — FHS mount paths + agent web slots (public_html, private_html)
>
> Platform mounts moved to FHS canonical locations, and each group now has two writable web slots — `~/public_html/` (public) and `~/private_html/` (OAuth-gated) — served at `/pub/<folder>/` and `/priv/<folder>/`.
>
> • `/workspace/self`→`/opt/arizuko`, `/workspace/web`→`/var/lib/www`, `/workspace/ipc`→`/run/ipc`, `/workspace/share`→`/var/lib/share`, `/workspace/data/groups`→`/var/lib/groups`, `/workspace/extra/<n>`→`/mnt/<n>` — devcontainer "your project" lie removed, FHS canonical paths
> • `~/public_html/` and `~/private_html/` — Apache mod_userdir convention. Bind-mounts of `<data>/web/{pub,priv}/<folder>/`. Public slot serves at `/pub/<folder>/`, private slot serves at `/priv/<folder>/` behind OAuth
> • New `/priv/*` URL prefix served by vited under JWT gate. Filesystem at `<data>/web/priv/` is parallel to `web/pub/` — never reachable via `/pub/`
> • Fixes the krons "I built a research hub but can't deploy it" failure: agent writes to `~/public_html/research/`, served at `/pub/krons/research/`. Operator-curated `/pub/arizuko/` stays operator-managed
> • Migration 150 broadcasts the new model to every group on next spawn
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- `container/runner.go buildMounts` — FHS rename + `~/public_html`/`~/private_html` bind mounts; layered tier-1/tier-2 web overlay removed
- `container/runner.go SetupGroup` — creates per-group `web/pub/<folder>/` and `web/priv/<folder>/` at group setup
- `proxyd/main.go route` — new hand-wired `/priv/*` JWT-gated branch forwarding to vited
- `ant/vite.config.js pubFallback` — skips `/priv/*` so missing private files 404 cleanly instead of falling back to `/pub/priv/*`
- `ant/src/index.ts` — IPC socket + share + extras paths follow FHS rename (`/run/ipc`, `/var/lib/share`, `/mnt/*`)
- `mountsec/mountsec.go` — extras path `/workspace/extra/` → `/mnt/`
- Migration `150-v0.45.11-fhs-and-web-slots.md`, `MIGRATION_VERSION` 149 → 150
- `ant/skills/self/migration.md` stale "Latest migration version: 144" → 150
- `specs/4/18-web-vhosts.md` → `specs/5/V-web-vhosts.md` (web layout is a platform-core concern)
- 25 specs + root MD updated for the new mount model and slot conventions

---

## [v0.45.10] — 2026-05-25

> arizuko v0.45.10 — defensive web-publish recipe
>
> Forensic trace of an atlas/strengths failure on marinade found an agent that wrote files correctly, then moved them based on env vars that promised a subdomain vhost that doesn't exist on this instance. Four pages shipped with broken URLs before pushback caught it.
>
> • Verify-before-announce is now mandatory — agents cannot emit a URL they haven't curl-verified to return 200
> • Explicit fall-through to Case A (root `/pub/`) when subdomain URLs fail — single-vhost deployments work without operator overlays
> • Anti-patterns named: trusting env vars without verifying, moving working files to "fix" 4xx, treating 4xx as transient
> • Operator overlay precedence reiterated — `~/CLAUDE.md` beats the case-by-tier logic
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- `ant/CLAUDE.md ## How to publish a web page` — verify-before-announce, fall-through rule, anti-patterns block
- Migration `149-v0.45.10-web-publish-defensive.md`
- `MIGRATION_VERSION` 148 → 149
- `ant/skills/migrate/SKILL.md` — announce format (URL on own line, plain text, `https://` prefix) — shipped in same release window

---

## [v0.45.9] — 2026-05-25

> arizuko v0.45.9 — compact-memories correctness
>
> Audit across krons + marinade + sloth found 578 cron runs marked success while 35+ weekly/monthly rollups were silently skipped. `diary/month/` never created in any group across any instance. This release rewrites the skill to be deterministic and auditable.
>
> • Deterministic target-period math — week = last completed ISO week, month = last completed calendar month; no more current-vs-last-completed ambiguity
> • Optional period-override arg for backfills (`/compact-memories episodes week 2026-W18`)
> • Compact-log JSONL written every invocation — actual audit trail (`task_run_logs.status='success'` only confirms dispatch)
> • Diary-month path explicit — `mkdir -p ~/diary/month/` on first invocation; was 100% broken before
> • Strict frontmatter validation — period format, bare-filename sources, no duplicates, no body leak
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- `ant/skills/compact-memories/SKILL.md` — full rewrite of target-period semantics, validation rules, audit logging
- Migration `148-v0.45.9-compact-memories-fix.md`
- `MIGRATION_VERSION` 147 → 148

---

## [v0.45.8] — 2026-05-22

> arizuko v0.45.8 — Tufte-style chart skill
>
> The agent now reaches for a Tufte-compliant chart whenever you ask it to visualize, build a dashboard, or critique a graph. Output is a single self-contained HTML/SVG file — no external JS, no external CSS — ready to attach via `send_file`.
>
> • New stock skill `tufte` — adapted from `aref-vc/tufte-claude-skill` (MIT), substantive content (principles, kill-list, chart-selection, checklist, presets) preserved verbatim
> • Triggers on "make a chart", "visualize", "improve this chart", "design a dashboard", `/tufte`, and the usual viz keywords (chart, graph, dashboard, infographic, sparkline, small multiples, KPI tile)
> • Two output stacks: self-contained HTML/SVG (default for chat replies) and React (Recharts + D3 fallback) for projects that already use React
> • Upstream gallery PNGs and printable PDF dropped to keep skill under 200 KB; full gallery remains at the upstream repo
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- `ant/skills/tufte/` — new stock skill (`SKILL.md`, `principles.md`, `chart-selection.md`, `kill-list.md`, `checklist.md`, `before-after.html`, `cheatsheet.html`, `presets/html-svg.md`, `presets/react.md`, `assets/*.svg`, `LICENSE`)
- Migration `147-v0.45.8-tufte-skill.md`
- `MIGRATION_VERSION` 146 → 147

---

## [v0.45.7] — 2026-05-22

> arizuko v0.45.7 — web JIDs are 1:1 with groups
>
> Form intakes, separate report channels, and any sub-flow with its own JID now need a sub-group. The route table no longer redirects `web:*` chats — `add_route` rejects such rules at insert time. Atlas got bit by this on the strengths form; the fix prevents the next agent from repeating it.
>
> • `web:<folder>` always resolves to group `<folder>` directly — `GroupByFolder` only, no route fallback
> • `store.AddRoute` rejects `chat_jid=web:*` predicates with `ErrWebJIDRouted` and a clear "create the group instead" message
> • `/self web-routing.md` carries the full rule + rationale; `ROUTING.md` adds a short summary
> • Bundles v0.45.6 work (send_file TL;DR caption rule, round_done routing fix, AppSrcDir split, atlas template, message-handling rules)
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- `store.ErrWebJIDRouted` + `matchesWebJID` predicate (`store/routes.go`)
- `ant/skills/self/web-routing.md` — "Web JID model" section (dense, ~50 lines)
- Migration `146-v0.45.7-web-jid-rule.md`
- Regression tests: `TestAddRoute_RejectsWebJIDPredicate`, `TestAddRoute_AllowsNonWebJID`, `TestResolveGroup_WebStrict1to1`, `TestFolderForJid_WebStrict1to1`

### Changed

- `ROUTING.md` — new "Web JID model" subsection in JID prefix table
- `template/web/pub/concepts/web-native-agents.html` — form intake row + worked example call out that sub-chats require sub-groups
- `MIGRATION_VERSION` 145 → 146

### Fixed (bundled v0.45.6)

- `gateway/gateway.go: publishRoundDone` — pass chatJID via turnState, no DB lookup (1a6c7c8 + 52f8043)
- `gateway/gateway.go` — route `round_done` to originating chat JID, not group folder (1a6c7c8)
- `container/runner.go` — separate `AppSrcDir` from `HostAppDir` for in-container reads (308f60e)
- `ant/CLAUDE.md` — `verb=mention` always requires visible output (4c9bd38); exhaust recall-memories+web_search before "not found" (0a6cdbb); `<think>` exemption explicit (66c8c8f)
- `migrate` skill announce — one msg per Slack workspace/Discord server, dedup recipients, lead with top user-facing bullet (6e82164, d375fc6, 56d54d5)
- Discord output-styles — length ceiling aligned with CLAUDE.md (995eeb0)
- `send_file` rule — always includes TL;DR caption distilled from file contents (555f704)

---

## [v0.45.5] — 2026-05-21

> arizuko v0.45.5 — platform_id column, uniform native message id
>
> Bot messages now carry a `platform_id=` attribute in agent XML — the platform-native id (Slack TS, Telegram msg_id, etc.) available directly, no inspect_messages lookup needed.
>
> • `platform_id=` attr in message XML — use it as `targetId` for `like`/`delete`
> • Dedicated `platform_id` column replaces overloaded `reply_to_id` for outbound delivery
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- `platform_id` column in messages table (migration 0064)
- `FormatMessages` emits `platform_id=` attribute on bot messages
- `Message.PlatformID` field in core.Message

### Changed

- `MarkMessageDelivered` stores platform-returned id in `platform_id` (not `reply_to_id`)
- `IsBotMessageByID` matches on `platform_id` column (was `reply_to_id`)
- ant/CLAUDE.md: `like`/`delete` now reference `platform_id=` attr directly; removed inspect_messages workaround

---

## [v0.45.4] — 2026-05-21

> arizuko v0.45.4 — fix agent tool names, Slack delete/like workflow
>
> The agent was calling `send_reply` and `send_message` — tools that don't exist. Fixed to `reply` and `send`. Also documents how to find a Slack message TS for delete/like (inspect_messages → reply_to_id).
>
> • `reply` and `send` are the correct tool names — `send_reply`/`send_message` never existed
> • Slack delete/like: use `inspect_messages` → bot row → `reply_to_id` for the Slack TS (superseded in v0.45.5 by `platform_id=` attr)
> • Slack `like` errors (scope missing): log, don't retry, don't alarm users
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- ant/CLAUDE.md: all `send_reply` → `reply`, `send_message` → `send` — these were
  hallucinated tool names causing `tool-not-found` errors every turn
- ant/CLAUDE.md: Slack delete/like workflow — `inspect_messages` → find bot row →
  use `reply_to_id` as Slack TS for `targetId`; the `id=` XML attribute is internal DB only
- ant/CLAUDE.md: Slack `like` error handling — scope issue, log to issues.md, no retry loop

---

## [v0.45.3] — 2026-05-20

> arizuko v0.45.3 — slakd reaction/delete logging + build fix
>
> Like and delete calls now log to journald — channel, message ID, and any Slack error — so failures are visible without guessing. Docker BuildKit now actually activates under sudo.
>
> • slakd `like`/`delete` log the message TS and surface Slack errors in journald
> • `make images` works under sudo — `DOCKER_BUILDKIT` injected via `env` to survive sudo's env reset
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- slakd: `Like` and `Delete` now log channel, timestamp, and Slack error code to
  journald — previously errors were returned to the agent silently
- build: `DOCKER_BUILDKIT=1` injected via `sudo env` so BuildKit activates when
  `make images` runs under sudo (earlier approach with `export` was stripped)

---

## [v0.45.2] — 2026-05-20

> arizuko v0.45.2 — Slack threading + 👀 cleanup
>
> Replies now thread under the triggering message by default — no `reply_to_id` needed. Orphan 👀 reactions from crashes are swept on restart. Bot messages are visible to the agent so it can find and delete its own posts.
>
> • `send_reply` defaults to the inbound trigger — threads correctly without manual `reply_to_id`
> • Orphan 👀 cleared on startup via `reactions.list` sweep — no stuck reactions after crashes
> • `inspect_messages` now includes bot messages — agent can see and delete its own posts
> • Docker builds faster: BuildKit cache, parallel `make -j`, context pruned from 4 GB to ~200 MB
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- slakd: `activeEyesTS` snapshot on typing start so removal targets the
  right message even when new inbound arrives mid-processing
- slakd: sweep `reactions.list` on startup, remove any orphan 👀 the bot
  left from a prior crash (single page, no pagination needed)
- gateway: seed `last_reply_id` with the inbound trigger TS at turn start
  so `send_reply` with no `reply_to_id` threads under the triggering message
- store: `MessagesBefore` includes bot messages — `inspect_messages` now
  shows outbound rows so the agent can find platform IDs for `delete`

### Changed

- docker: BuildKit cache mount + parallel `make -j docker-build` via per-daemon
  `OUT` variable; `.dockerignore` excludes `refs/` (2.8 GB) and `bin/`
- docs: `ant/CLAUDE.md` — Slack/Discord threading rules, `send_reply` default,
  `delete` authorship constraint
- docs: `SECURITY.md` — audit trail section (proxyd JSON access log, journald
  as single sink)

---

## [v0.45.1] — 2026-05-20

> arizuko v0.45.1 — slakd typing via reactions
>
> Typing indicators on Slack now use 👀 reactions instead of the discontinued RTM typing API. One code path for all channel types.
>
> • slakd typing — `reactions.add eyes` on the trigger message replaces `conversations.typing` (RTM-only, dead). Works in pane sessions and regular channels identically.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- slakd: typing indicator uses `reactions.add`/`remove` with 👀 (`eyes`)
  on the trigger message instead of the discontinued `conversations.typing`
  (RTM-only). One code path for pane and regular channels. Tracks last
  inbound message TS per JID.

---

## [v0.45.0] — 2026-05-20

> arizuko v0.45.0 — observe_group, user portal, file threading
>
> Agents can now subscribe to another folder's messages as ambient context. Users get a web portal to browse folder trees and chat threads. File uploads now thread correctly on platforms that support it.
>
> • observe_group — subscribe to another folder's inbound messages as `<observed>` context; unobserve_group cancels it.
> • User portal — `/me/` three-pane dashboard: folder tree, chat list, thread view with live SSE updates.
> • send_file replyTo — file uploads carry thread context on Slack and other platforms.
> • Landing page — "agents as data" framing; primitive-first lede; shorter how-it-works.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- `observe_group(source)` / `unobserve_group(source)` MCP tools: subscribe a
  folder to receive another folder's primary-delivered messages as `<observed>`
  ambient context on the observer's next trigger turn. New `group_watchers`
  table (migration 0063); `ObservedSince` extended with UNION join.
  Auth: tier 0/1 any target, tier 2 own subtree or parent chain. Spec 5/F.
- webd `/me/*` user portal: three-pane shell (folder tree | chat list |
  thread+SSE), send form, settings page, file stub. 11 tests.
- `send_file` `replyTo` parameter threaded through full chain: chanlib
  `BotHandler`, chanreg, gateway, ipc `GatedFns`, all 10 adapter impls.
  slakd uses it as `thread_ts` in `files.completeUploadExternal`.

### Fixed

- slakd: `setStatus` missing-scope log was `assistant:write required` — corrected
  to `chat:write or assistant:write`.

### Changed

- Landing page: "agents as code" → "agents as data" (the folder is context the
  LLM loop reads). Primitive-first lede. "how it works" cut to two paragraphs.
  `broadcast` removed; `escalate_group` added to coordinate section. Ingest
  section now mentions chat, email, and webhook as input paths alongside WebDAV.
- Output styles: Discord drops headers by default (use `**bold**`). Discord and
  Slack DM/thread capped at 150-word sweet spot / 250-word hard max.

---

## [v0.44.0] — 2026-05-20

> arizuko v0.44.0 — typing indicators, silent-agent fix, ingest docs
>
> Slack typing indicators now show while the agent thinks. The agent no longer goes silent on short or ambiguous messages — it searches conversation history first.
>
> • Slack typing — slakd was missing the typing capability flag; fixed, indicators now fire.
> • Silent agent — agent now calls inspect_messages before giving up on a short message ("ok", "better", "yes").
> • Ingest section — landing page explains how to feed agents knowledge (WebDAV, /find, webhooks).
> • migrate announce — hard-blocked paraphrase; script output used verbatim.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- slakd: `"typing": true` was missing from the capability map sent to the
  gateway on registration. `HTTPChannel.Typing` silently skipped the HTTP
  call when the cap was absent. Typing indicators now fire on Slack.
- slakd: reverted over-engineered permanent-error switch on `conversations.typing`
  (not_in_channel, not_allowed_token_type) introduced while diagnosing the
  cap bug. Simple warn-and-continue restored.
- ant: agent now calls `inspect_messages` before staying silent on short or
  ambiguous messages ("ok", "better", "yes", "improve"). Prevents silent turns
  after session resume with no context.
- migrate skill: announce step now hard-blocks paraphrase with a bold
  constraint; script stdout used verbatim as the broadcast message.

### Changed

- Landing page: new `ingest` section (WebDAV drop, `/find` skill, webhook
  push path) placed between `organize` and `coordinate`.
- specs/8/8: company-brain status → "not planned"; data ingestion framed
  as the primary gap; connector skill and Onyx integration as future directions.

---

## [v0.43.0] — 2026-05-20

> arizuko v0.43.0 — tasks dashboard + engagement thread fix
>
> The operator dashboard now shows scheduled task run history and lets you create, pause, resume, and cancel tasks. Slack thread replies to an engaged agent now reliably continue the conversation.
>
> • Tasks dashboard — /dash/tasks/ with per-task run history, status, and actions.
> • Engagement root fallback — Slack thread follow-ups route to the engaged agent even when thread topic differs from engagement record.
> • Agent organization platform — landing page and README reframed.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- dashd tasks dashboard: `GET /dash/tasks/` lists all tasks with last-run
  status; `GET /dash/tasks/{id}` shows run history from `task_run_logs`;
  `POST /dash/tasks/` creates a task; `POST /dash/tasks/{id}/{action}` runs
  pause/resume/cancel.

### Fixed

- Engagement root fallback: Slack thread replies arrive with
  `topic="<thread_ts>"` which has no engagement record. When the threaded
  topic has no own record, `pollOnce` now checks the root topic (`topic=""`)
  so the engaged agent continues handling follow-ups.

### Changed

- Landing page rewritten as "agent organization platform" — four grouped
  sections (organize, coordinate, connect, operate) replacing flat bullet list.
- README reframed as agent orchestration platform.
- `ipc.go`: `buildMCPServer` local `id` → `identity` (name clarity, no behavior change).

---

## [v0.42.0] — 2026-05-19

> arizuko v0.42.0 — dashboard overhaul + security hardening
>
> Five new dashd pages, secrets encrypted at rest, and local chat sessions now go through the same grants checks as remote callers.
>
> • Invites page — issue/revoke onboarding links from /dash/invites/.
> • Per-group model selector — pick Opus 4.7, Sonnet 4.6, or Haiku 4.5 per group.
> • Skill enable/disable — toggle agent skills per group without editing files.
> • Grants viewer — add/revoke ACL rows per group from /dash/groups/{folder}/grants.
> • Workspace links — settings page links to /dav/{folder}/ for CLAUDE.md, PERSONA.md, MEMORY.md editing.
> • Secrets encrypted AES-256-GCM; SECRETS_KEY separate from AUTH_SECRET.
> • ARIZUKO_LOCAL_SUB — set a sub on local MCP sessions to enforce ACL rows.
> • Slack typing indicators on regular channels and DMs via conversations.typing.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- dashd invite management: `GET/POST /dash/invites/` + revoke.
- dashd per-group model selector: dropdown writes `groups.model`; container
  passes `ARIZUKO_MODEL` to ant. Migration `0060-group-model.sql`.
- dashd skill enable/disable: checkbox creates/removes `.disabled` marker.
- dashd grants viewer: `GET/POST /dash/groups/{folder}/grants`, add/revoke.
  `store.ListACLByScope` added.
- dashd usage: groups list shows 7-day token cost and message count.
- dashd workspace links: settings + memory pages link to `/dav/{folder}/`.
- `compose`: davd starts with `--allow-all` (dufs flag enabling upload,
  delete, search, archive).
- `ARIZUKO_LOCAL_SUB`: when set, local MCP sessions call `db.Authorize` for
  every tool invocation. Empty = full operator access (unchanged).
  `StoreFns.Authorize` wired in `gateway.go`. `container/runner.go` reads env.
- `cli_audit` table (migration `0061-cli-audit.sql`): logs mutating CLI
  commands (`group add/rm/grant`, `invite`, `secret`, `network`, `token`,
  `identity`) with OS user and redacted args.
- Slack `conversations.typing` for regular channels/DMs via `TypingRefresher`
  (3s refresh). Requires `im:write` + `channels:write` bot scopes.
- Tools browser: `ipc.ListTools` + `GET /v1/tools` + dashd
  `/dash/groups/{folder}/tools` collapsible detail view.
- `max_children` field in dashd group settings page.

### Fixed

- `list_acl` MCP tool always returned "unknown tool" — added `case "list_acl"`
  in `policy.go`.
- `inject_message` and `escalate_group` tier gates were dead — structural
  check now runs before the grants check.
- Tier-2 web mount scoped to group's own subfolder (was full world dir).
- Egress wildcard `"*"` now only for tier ≤ 1 (was ≤ 2).
- Purge failure on startup now `os.Exit(1)` (was swallowed).
- `FileProxyHandler` accidentally deleted in `05c84aa`; restored to
  `chanlib/handler.go` (broke `slakd` and `discd` builds).
- `list_routes` grant name mismatch fixed (was `get_routes`).
- `set_observe_window` added to `policy.go` (was hitting default "unknown tool").
- `HOST_APP_DIR` made mandatory — removed `execDir()` fallback that caused
  recursive skill nesting when binary wasn't in app root.

### Changed

- Secrets encryption: `SECRETS_KEY` independent of `AUTH_SECRET`; falls back
  when unset.
- `set_group_open` tier gate: tier > 1 (was > 2).
- Tier 2 now equals tier 1 scoped to own subtree (egress wildcard + web mount).
- Engagement overrides `#observe` mode: active `(jid, topic)` engagement fires
  a turn even when the route targets an `#observe` folder.
- `ipc.ListTools` gains a `callerSub` parameter; `ListTools()` (tool browser)
  passes empty string for zero-auth display.

---

## [v0.41.0] — 2026-05-18

> arizuko — chat links and webhooks share one primitive
>
> Mint a public chat URL or a webhook URL with one MCP call; both flow into the same agent through the same store.
>
> • `issue_chat_link` / `issue_webhook` MCP tools — agents mint URL-bound credentials on demand.
> • New `/chat/<token>/` and `/hook/<token>` surfaces; legacy `/slink/*` 301s to the new paths.
> • `arizuko token issue|list|revoke` CLI plus REST `/v1/route_tokens` for operators and dashd.
> • `route_tokens` table replaces the single-column `groups.slink_token`; no backfill — reissue by hand.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- Route tokens primitive (`route_tokens` table) + four MCP tools
  (`issue_chat_link`, `issue_webhook`, `list_tokens`, `revoke_token`)
  - REST surface at `/v1/route_tokens`. Spec: `specs/5/W-webhook-routes.md`.
- webd `/chat/<token>/` (widget + SSE) and `/hook/<token>` (fire-and-forget)
  share one handler set; both accept any valid token regardless of JID kind
  (kind is metadata for the agent, not a URL gate).
- `arizuko token` CLI subcommand (issue / list / revoke), local-only.
- dashd operator UI for `route_tokens` (issue + revoke per folder).
- Migration `0059-route-tokens.sql`: create table + drop
  `groups.slink_token` column.

### Changed

- `/chat/<folder>` operator chat panel moved to `/panel/<folder>` so the
  `/chat/` prefix is unambiguously public.
- proxyd rate limiter renamed `slinkAnonDOS` → `chatAnonDOS`
  (env `SLINK_ANON_DOS_RPM` → `CHAT_ANON_DOS_RPM`); signed headers
  renamed `X-Slink-*` → `X-Chat-*`; helper
  `auth.VerifySlinkSig` → `auth.VerifyChatSig`.
- onbod stops auto-seeding chat tokens at folder creation —
  operator/agent mints on demand.

### Removed

- `core.Group.SlinkToken` + `core.GenSlinkToken`.
- `store.GroupBySlinkToken` (replaced by `LookupRouteToken`).
- `webd/slink.go` + `webd/slink_test.go` + `webd/slink_e2e_test.go`
  (replaced by `webd/route_token.go`).
- `container.Input.SlinkToken` / `SLINK_TOKEN` container env var.

## [v0.40.9] — 2026-05-18

> arizuko v0.40.9 — stay in the conversation
>
> Once the bot replies in a thread, it keeps listening — no @mention needed for follow-ups until the 10-minute window closes.
>
> • Engagement: bot auto-routes inbounds for 10 min after a reply; no re-mention needed.
> • `engage` / `disengage` MCP tools — agents claim or release a conversation programmatically.
> • Per-surface output styles: Slack dm/channel/thread/pane each use their own style file.
> • ~300 lines of dead code removed; slakd JID parser unified in chanlib.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- Engagement primitive (`chat_reply_state.engaged_until + engaged_folder`) — `(jid, topic)` pair
  stays engaged for `ENGAGEMENT_TTL` (default 10m) after each bot reply or `verb=mention`.
  `resolveOrEngaged` fallback in gateway delivers inbounds to the last engaged folder when
  the route table would otherwise drop them. Spec: `specs/5/G-engagement.md`.
- `engage(jid, topic)` / `disengage(jid, topic)` MCP tools (`ipc/ipc.go`) with three-arm
  authz: owned engagement, default route, or fresh chat.
- Per-surface output styles: runner derives `<platform>-<surface>` from JID shape + topic + pane;
  ships `slack-{dm,channel,thread,pane}`, `telegram-{dm,group}`, `discord-{dm,channel}`, `web.md`.
  Spec: `specs/5/Y-output-styles-per-surface.md`.
- Migration `0058-engagement-column.sql` — two `ALTER TABLE` on `chat_reply_state`.

### Changed

- `SetLastReply` + `BumpEngagement` replace single-site outbound write; timed-sender outbounds
  skip `BumpEngagement` so scheduled turns don't hold the engagement window open.
- slakd JID parser moved to `chanlib.ParseSlackJID`; slakd and container/runner use the shared impl.

### Fixed / Refined

- discd: dropped dead `botMsgs`/`sentIDs` reply-tracking (−163 lines); reply-to-bot promotion
  already moved to gateway in spec 6/J.
- emaid: unified email content renderer (was copy-pasted in two handlers).
- webd: extracted `sseHeaders` helper (was copy-pasted in two SSE handlers).
- dashd: removed dead `pageTop`/`dashNav`; portal nav consistent with all other pages.
- auth: dropped unused `signState` wrapper and vestigial `bool` param on `renderCollision`.
- Various smaller dead-code removals: `stderrTail`, `cpDir`, `jidParts`, inline `btoi`, `proxydRouteFields` DRY.

## [v0.40.8] — 2026-05-17

> arizuko v0.40.8 — route tokens spec
>
> Design landed for unified browser-chat + webhook tokens — one table, two URL prefixes, no behavior change yet.
>
> • Spec at github.com/kronael/arizuko/blob/main/specs/5/W-webhook-routes.md.
> • Reference docs preview the surface: /pub/arizuko/reference/tokens.html.
> • Concept overview at /pub/arizuko/concepts/tokens.html.
> • Implementation tracked under the v0.41 line — slink stays live until then.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Spec

- `specs/5/W-webhook-routes.md` — route_tokens primitive (status: `spec`,
  supersedes `specs/1/W-slink.md`). One table, two URL prefixes
  (`/chat/<token>/` for browser widget + SSE, `/hook/<token>` for
  webhook ingest), JID prefix carries intent (`web:<folder>` vs
  `hook:<folder>/<source>`). MCP surface: `issue_chat_link`,
  `issue_webhook`, `list_route_tokens`, `revoke_route_token`; REST
  mirrors at `/v1/route_tokens/{chat,hook}`. ACL per tier
  (`9-acl-unified`). Operator-facing concept page at
  `template/web/pub/concepts/tokens.html`.
- Implementation and `/slink/*` URL removal land in a follow-up
  release. No backfill — the single live slink consumer reissues by
  hand via `issue_chat_link` post-deploy.

## [v0.40.7] — 2026-05-17

> arizuko v0.40.7 — slack replies render properly
>
> Slack replies now use native mrkdwn, so _bold_, _italic_ and links render instead of showing raw asterisks and brackets.
>
> • New `slack` output-style — agent emits `*bold*`, `_italic_`, `~strike~`, `<url|text>` directly.
> • Selected automatically on the Slack channel; other channels unaffected.
> • Existing groups pick it up on next `/migrate`; new groups get it from the agent image.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- `ant/output-styles/slack.md` — channel-specific output style instructing
  the agent to emit Slack mrkdwn (`*bold*`, `_italic_`, `~strike~`,
  `<url|text>`) instead of CommonMark. Selected by `container/runner.go`
  when the inbound channel is `slack`; written into the container's
  `~/.claude/settings.json` as `outputStyle: "slack"` and prepended to
  the system prompt by `ant/src/index.ts`. Ships via Dockerfile COPY
  (new groups) and `/migrate` skill (existing groups).

## [v0.40.6] — 2026-05-17

> arizuko v0.40.6 — slack-team installable end-to-end
>
> Hostile oracle on the slack-team product flow found three broken commands that would trip a fresh operator on first run. All fixed; the compose-with-support pattern now actually composes.
>
> • `arizuko create acme --product slack-team` now lands a fully-seeded main group (PERSONA + CLAUDE + facts). Setup.html §1 was telling operators to skip the very product the page exists to ship.
> • `arizuko group <inst> add <jid> <folder> --product <name>` is real. cmdGroup accepts `--product`, mirroring cmdCreate.
> • setup.html §12 `add_route` invocations rewritten to single `route:='<json>'` shape per ipc/ipc.go:1525.
> • setup.html §11 email ingest inlines `EMAIL_TRUSTED_AUTHSERV` + `EMAIL_TRUSTED_DOMAINS` + `EMAIL_STRICT_AUTH` (spec 8/17) — slack-team CLAUDE.md routes on verb=untrusted which needs these set.
> • Root docs (README/ARCHITECTURE/ROUTING/SECURITY/EXTENDING) surgical updates from the root-doc audit pass.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- `cmd/arizuko/main.go cmdGroup add`: accept `--product <name>` flag,
  passing productDir to container.SetupGroup. The compose-with-support
  story in slack-team setup.html §12 was fiction; child groups got no
  product overlay. Fixed.
- `cmd/arizuko/main.go cmdCreate`: --product help string lists
  slack-team (was missing from `creator|personal|pm|reality|...`).
- `template/web/pub/products/slack-team/setup.html`: §1 uses
  --product slack-team; §11 inlines EMAIL_TRUSTED_AUTHSERV/DOMAINS/
  STRICT_AUTH; §12 add_route uses real `route:='<json>'` shape.
- Root docs surgical updates (autoviv cross-link in ARCHITECTURE,
  verb=untrusted in ROUTING + SECURITY, .disabled sentinel +
  .merge-base in EXTENDING, email/webhook ingest in README).
- `slakd/bot.go`: drop mdToMrkdwn call (matches working-tree state).

### Changed

- `template/web/pub/concepts/jid.html`: refinements.
- `ant/output-styles/slack.md`: new style override for Slack outbound.

## [v0.40.5] — 2026-05-17

> arizuko v0.40.5 — emaid sender auth, dashd visual refresh, slack-team installable
>
> Grab-bag tightening operator-facing surfaces: email ingest with DMARC + sender-allowlist + quarantine routing; AWS-style dashboard refresh; the slack-team product template now actually ships something `arizuko create` can apply.
>
> • emaid: `EMAIL_TRUSTED_AUTHSERV` env required (fail-closed default). DMARC pass + optional domain allowlist → `verb=message`; everything else → `verb=untrusted` (operator routes to a quarantine sub-group). `EMAIL_STRICT_AUTH=1` drops outright. Spec 8/17.
> • dashd: sans body + single accent + sticky tables + breadcrumbs; nav highlights active page. CSS-only round 1 + dashd handler tweaks round 2.
> • slack-team product template at `ant/examples/slack-team/` finally complete (PRODUCT manifest + PERSONA + CLAUDE overlay + facts/README). `arizuko create --product slack-team` works end-to-end.
> • teled: drop only self (not every other bot). Third-party bots in observed channels reach the gateway.
> • Spec 8/18 (discussion): per-daemon /dash/ + central hub; shared chanlib template wins big.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- emaid sender authentication + quarantine (spec 8/17). New
  `EMAIL_TRUSTED_AUTHSERV` (required), `EMAIL_TRUSTED_DOMAINS`
  (optional allowlist), `EMAIL_STRICT_AUTH` (drop untrusted),
  `EMAIL_UNVERIFIED_SUBJECT_PREFIX` (opt-in [UNVERIFIED] marker).
  Library: `emersion/go-msgauth/authres` (MIT, small). Adds
  `verb=untrusted` to the verb taxonomy; gateway spec 6/J amended
  to skip mention promotion on untrusted (attacker reply-to-bot
  must not escalate).
- dashd theme refresh (CSS in `theme/theme.go`): system sans body,
  single blue accent, sticky-header tables, zebra rows, `.btn-danger`,
  `.btn-secondary`, `.crumbs`, `--danger/--warn/--ok` color vars.
- dashd path-aware nav + breadcrumbs: new `dashNavFor(urlPath)` +
  `pageTopFor(w, r, title, crumbs...)`; group settings / new-group /
  whatsapp-pair pages render a breadcrumb chain.
- slack-team product template complete (`ant/examples/slack-team/`):
  PERSONA.md, CLAUDE.md (autoviv + email-quarantine instructions),
  facts/README.md alongside the existing PRODUCT.md + BRANDING.md.
- spec 8/18 (status: discussion): per-daemon /dash/ + central hub
  pattern. Audit identifies shared chanlib template as the biggest
  build-order win.

### Fixed

- teled: drop only OWN bot messages (was dropping every `From.IsBot`,
  silently swallowing legitimate third-party-bot content for any
  `#observe`-routed channel — DeeperDexBot postings on sloth/main
  route 12 stored zero rows for weeks).
- Dockerfile: emaid, bskyd, mastd, reditd binaries added to image
  build + COPY layer. Without these the template/services/\*.toml
  drop-ins could enable adapters that couldn't actually start.
- emaid oracle ship-blockers: bool env vars accept truthy strings
  (`true`/`1`/`yes`/`on` case-insensitive — was literal `true` only,
  silently failing open on operator typos); strict-drop mark-seen
  error surfaced instead of swallowed (was causing infinite reprocess
  loop on a single bad message).

## [v0.40.4] — 2026-05-17

> arizuko v0.40.4 — migrate skill stops lying, does real 3-way merge
>
> The migrate skill claimed to merge skills + CLAUDE.md across versions. It had no merge base. Two releases (v0.40.1, v0.40.2) shipped without their content reaching subgroups until a hand-correction cp.
>
> • `.merge-base/` snapshot under each group's `~/.claude/`. seedSkills mirrors upstream exactly (renames + deletions propagate). Operator-edited `ours/` preserved on re-seed.
> • migrate skill step (a) is a real 3-way merge per file: missing/changed/conflict branches explicit.
> • `.disabled` sentinel disables a stock skill (removes SKILL.md AND wipes its merge-base for a clean re-enable).
> • `<group>/CLAUDE.md` operator-owned; `<group>/.claude/CLAUDE.md` ant-managed via merge. Customize at the group level.
> • Gateway keeps the child-notify backstop so a failed `/migrate` doesn't silently hide release news from subgroups.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- `container/seedSkills`: write each synced file to both `~/.claude/<path>`
  AND `~/.claude/.merge-base/<path>` (new merge base for the migrate
  skill's 3-way merge). Merge-base mirrors upstream exactly via
  RemoveAll-before-cp; live `ours/` preserved via skip-if-exists.
- `container/seedSkills`: honor `~/.claude/skills/<name>/.disabled`
  sentinel — remove its SKILL.md so Claude Code stops indexing AND
  RemoveAll its merge-base (re-enable starts fresh, no stale base).
- `ant/skills/migrate/SKILL.md` step (a) rewritten with real 3-way merge
  using `.merge-base/` as base. Bash hardened: `set -euo pipefail`,
  `shopt -s nullglob`, `find -print0` + `while IFS= read -r -d ''`.
- Inline "both changed" merge: agent reads base/ours/theirs, writes
  merged ours in the current turn (no Task subagent spawn).

### Changed

- `ant/CLAUDE.md` Storage section: document `<group>/CLAUDE.md` as
  operator-owned overlay vs `<group>/.claude/CLAUDE.md` as ant-managed.
- Tests: TestSeedSkills_PreservesOursOnRerun (S1),
  TestSeedSkills_MergeBaseMirrorsUpstream (S2/S3),
  TestSeedSkills_DisabledRemovesMergeBase (S7).
  Gateway test re-asserts children DO get notified on auto-migrate.

### Docs

- New `/pub/concepts/autoviv.html` — compose existing primitives for
  per-channel autoviv (catch-all route to tier-1 + register_group call
  from tier-1 agent when sender holds `**` super-grant).
- `slack-team/setup.html` `## 10. multi-workspace`: documents BOTH paths
  (multiple slakd in one instance via distinct .toml filenames per spec
  5/R-multi-account, OR multiple arizuko instances for full isolation).

## [v0.40.2] — 2026-05-17

> arizuko v0.40.2 — self-service WhatsApp re-pair + uniform reaction-mentions
>
> Operator clicks a button to re-pair WhatsApp instead of running docker by hand. Reactions on the bot now trigger the agent on every platform, not just Discord.
>
> • New `/dash/channels/whatsapp/pair` page — operator-only (`**` super-grant). Code returned once, 60s expiry, 5/hr rate limit. Audit row to `messages`. Spec 8/15.
> • Reactions and text-replies pointing at the bot get `verb=mention` promotion uniformly across Discord, Telegram, WhatsApp, Slack — driven by `is_bot_message` in the gateway, not per-adapter ring buffers. Spec 6/J.
> • slack-team product docs: new "same shape on Discord" section (3 deltas: no sidebar, mention syntax, JID namespace); persona-pane reframed as runtime steering by design, not a TODO.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- dashd: `/dash/channels/whatsapp/pair` re-pair page + handler.
  Operator gate via `requireAdmin(w, r, "**")` (CSRF inside).
  Proxies to whapd `/v1/pair/start` with `CHANNEL_SECRET`; writes
  an audit row (`sender=whapd:pair`, `verb=admin.pair`,
  `chat_jid=arizuko:admin/whapd`) on every start. Spec 8/15.
- whapd: `WhapdBot` class with in-memory pair state machine, mutex,
  60s expiry timer, 5/hr rate-limit deque, socket swap on
  `connection.update.open`. New `POST /v1/pair/start` (code returned
  ONCE) and `GET /v1/pair/status` (state only — code redacted; any
  process with `CHANNEL_SECRET` can read /status). 55 tests across
  4 files.
- compose: `dashd` env extended with `CHANNEL_SECRET` + `WHAPD_URL`.

### Changed

- gateway: reactions and text replies pointing at the bot's own
  messages are now promoted to `verb=mention` uniformly across all
  adapters (Discord, Telegram, WhatsApp, Slack). Promotion happens
  once in `api.handleMessage` driven by `is_bot_message` in the
  stored row; per-adapter `botMsgs` ring buffers + adapter-side
  promotion removed from `discd`. Spec: `specs/7/J-mention-promotion.md`.
  Operators with `verb=mention`-filtered routes will now see
  reactions-on-bot fire on every platform, not just Discord.

### Docs

- slack-team product: "same shape on Discord" section + persona-pane
  reframed (runtime `pane_set_prompts` + `ARIZUKO_ASSISTANT_NAME`
  cover both axes; no need for static frontmatter — by design).

## [v0.40.1] — 2026-05-17

> arizuko v0.40.1 — web URLs that resolve, @ messages that arrive
>
> Two friction fixes from this week's krons runs: agents now know their real publishing URL, and bare `@` no longer eats your message.
>
> • `$WEB_PREFIX` matches the actual mount per tier — root publishes at `/pub/...`, tier-1 worlds at `<world>.host`, tier-2 hands off to the parent.
> • `@<unknown-folder>` falls through to the agent instead of "Failed: group X not found". Mentions and cross-instance refs stop disappearing.
> • Agent gets a concrete recipe in CLAUDE.md: per-tier publish steps, local-path → public-URL mapping, response-size pattern (short summary + offered report file).
> • Web docs site refilled: every daemon has a component page, five new concept pages (tasks, secrets, personas, onboarding, skills), landing tightened.
> • Specs 8/15 + 8/16 for self-service whapd re-pair (in dashd) landed as drafts.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- container: `WEB_PREFIX` now matches the agent's actual mount and
  served URL. Previously every non-root tier got `WEB_PREFIX=pub/<folder>`,
  but tier 1 worlds publish via the vhost subdomain (no `/pub/` path) and
  tier 2+ have no web mount at all. Tier 1 now gets `WEB_PREFIX=<folder>`
  (the vhost subdomain prefix); tier 2+ gets empty `WEB_PREFIX` so the
  agent can detect "no publishing surface" and ask its parent world.
  `ant/CLAUDE.md` updated with the three tier cases + per-tier publish
  recipe (`ls /workspace/web/`, `echo $WEB_PREFIX`, `curl -sI`).

### Changed

- core: split `Paner` capability interface into `Suggester`
  (SetSuggestions) and `Namer` (SetName) — single-method capability
  interfaces per Effective Go. MCP tools (`pane_set_prompts`,
  `pane_set_title`) and HTTP endpoints (`/v1/pane/*`) unchanged.
- gateway: `@<folder>` sticky-routing command now passes unknown group
  names through to the agent instead of erroring; known folders still
  pin routing as before. Removes false-positive consumption of messages
  starting with `@` (mentions, cross-instance refs, sentences in
  non-English).
- ant/CLAUDE.md: new sections — "Local paths vs public URLs" (mapping
  table for `~/`, `/workspace/web/pub/`, `/workspace/web/` plus
  WebDAV `/dav/<folder>/` translation) and "Response size + medium"
  (surface-vs-sweet-spot table, long-answer pattern: write to
  `~/reports/`, post summary, offer file).

### Docs

- Web docs site (`template/web/pub/`): five new concept pages (tasks,
  secrets, personas, onboarding, skills), five new component pages
  (gated, webd, proxyd, dashd, onbod) plus timed, ttsd, davd and a
  channels overview. Landing tightened. Howto rewritten as an
  operator on-ramp. Old `cookbooks/`, `docs/`, `blog/` directories
  removed.
- In-repo docs: refilled five weak per-pkg READMEs (sidecar, api,
  theme, db_utils, router). Three oracle review passes cleared
  accuracy bugs (Paner refs, fictional `grants`/`admissions`/`vhosts`
  tables, dashd "read-only" stale claim in 4 places) and ring-rule
  violations.
- `template/web/CLAUDE.md`: documents the actual cp + sudo-delete
  deploy procedure for krons.

### Specs

- 8/15 (status: spec): self-service WhatsApp re-pair in dashd
  (operator-only via `**` super-grant). Replaces the manual
  stop/wipe/`--pair`/restart docker dance with a button.
- 8/16 (status: discussion): companion whapd auth-dir auto-rotate
  on consecutive 401s.
- 6/I (status: discussion): per-turn modality envelope design space.

## [v0.40.0] — 2026-05-16

> arizuko v0.40.0 — topic lineage, Slack pane, ambient siblings
>
> Topics fork from where you reply, the Slack assistant pane is wired end-to-end, and folders can share ambient context.
>
> • Forks `cp` the parent's Claude Code session — new topics resume from parent's tail natively.
> • New `fork_topic` MCP tool + default fork-from-reply: branching elsewhere forks from that thread, not main.
> • Slack assistant pane shipped — pane-open fires a turn; `pane_set_prompts` / `pane_set_title` steer the UI.
> • Cross-folder ambient: flip `groups.open` and siblings share `<observed>` context; `set_observe_window` overrides per-route caps.
> • dashd TIER 1: routes editor, group settings, group create/delete UI for operators.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- **Topic lineage** (spec 6/F): `sessions.parent_topic`, `forked_at`,
  `observed_cursor`. On fork the gateway `cp`s parent topic's session
  jsonl to child UUID — child resumes natively from parent's tail.
- **`fork_topic` MCP tool** + default fork-from-parent: new topics seed
  `parent_topic` from the trigger message's `reply_to`. `<topic name=…/>`
  envelope rendered every turn.
- **Slack assistant pane** (spec 6/D, all 8 phases): `pane_sessions`
  persists pane state; `assistant_thread_started` synthesises a
  `pane_open` turn + sets title + suggested prompts;
  `assistant_thread_context_changed` rebinds the workspace channel.
  `<surface>slack-pane</surface>` + `<pane-context jid=…/>` hints.
- **`pane_set_prompts` / `pane_set_title` MCP tools** — stage Slack
  pane UI; fires after the next outbound. Backed by slakd
  `/v1/pane/prompts` + `/v1/pane/title`.
- **Cross-folder ambient** (spec 6/F): `groups.open` flag widens
  `ObservedSince` to include open siblings. `set_observe_window` MCP
  overrides per-route caps. Slack typing via `assistant.threads.setStatus`.
- **dashd TIER 1**: routes editor, group settings, group
  create/delete, admin auth.
- **Playwright test suite** for dashd (routes + groups + auth coverage).

### Changed

- **`buildAgentPrompt` is the single renderer** for chat + web-topic
  paths — two call sites cannot drift.
- **Observed cursor is per-topic, not per-folder**: `ObservedSince`
  replaces `ObservedTail`; each topic advances independently.
- **Web docs**: gold/blue palette restored, light-theme contrast +
  footer, new concept pages (scopes, engagement, slack-pane).
- **ant/CLAUDE.md** hard ceiling on response length.

### Fixed

- **`ObservedTail` no longer excludes the trigger JID** — observed
  context includes the channel that fired the turn.
- **discd self-loop** dropped in user mode.
- **`fork_topic` auth** — added to `AuthorizeStructural` switch.

### Schema

- Migration **0055** adds `sessions.parent_topic`, `forked_at`,
  `observed_cursor`.
- Migration **0056** adds `pane_sessions` table.
- Migration **0057** adds `groups.open` flag.

## [v0.39.1] — 2026-05-15

> arizuko v0.39.1 — discord reply + reaction mentions
>
> • Replies to the bot's messages now count as mentions, even in user-mode
> Discord where the gateway omits `ReferencedMessage`.
> • Reactions on the bot's own messages are promoted to `verb=mention`
> regardless of emoji — direct engagement, not an emoji vote.
> • Live MESSAGE_CREATE inbound now populates `reply_to_id` from
> `m.MessageReference.MessageID` (history fetch already did this).
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- **discd: reply-to-bot and reaction-to-bot fire turns.** Replies to
  one of the bot's messages set `verb=mention` (matched against an
  in-memory ring buffer of the last 256 sent message IDs). Same path
  promotes reactions on bot-authored messages to `verb=mention`. Fixes
  the silent-fall-through on sloth's wildcard `#observe` catch-all.
- **discd: inbound MESSAGE_CREATE carries `reply_to_id`.** The live
  handler now writes `MessageReference.MessageID` into the inbound
  message, matching the history-fetch path.

## [v0.39.0] — 2026-05-15

> arizuko v0.39.0 — route modes
>
> • Routes get a `#observe` mode — store messages under a folder as context without firing the agent. Trigger routes (no fragment) unchanged.
> • Mention-only channels are now a stacked pair (`verb=mention` trigger + catch-all `#observe`) instead of opaque impulse weights.
> • Observed messages surface to the next trigger turn as `<observed>` context, capped by `OBSERVE_WINDOW_MESSAGES` / `OBSERVE_WINDOW_CHARS`.
> • Migration auto-converts existing impulse-config routes; `impulse_config` column dropped.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- **Route mode rides on `target`.** `routes.target` is now `folder` or
  `folder#observe`. Trigger mode (no fragment) fires a turn as today.
  Observe mode stores the inbound under `folder` with `is_observed=1`
  but does not dispatch. The agent sees observed messages via the
  existing folder ACL plus a trailing `<observed>` window on the next
  trigger turn. Spec: `specs/7/B-route-mode-ingestion.md`.
- **Verb filtering via match keys + seq priority.** Mention-only
  channels ship as a `verb=mention` trigger row stacked above a
  catch-all `#observe` row. The impulse weighting helper is gone.
- **Observed-window prompt block.** When a trigger turn has observed
  messages on the same folder, the system prompt gains the rule
  "Observed messages are context, not requests."

### Schema

- Migration **0054** converts existing `impulse_config` routes:
  all-zero → `target#observe`; mixed → `target#observe` plus a
  higher-priority duplicate per non-zero verb (`seq-1`, `match` +
  `verb=<v>`). Then drops `impulse_config`, adds
  `routes.observe_window_messages` / `routes.observe_window_chars`
  (nullable; instance defaults via env), and `messages.is_observed`.

### Removed

- `routes.impulse_config` column, `core.Route.ImpulseConfig`,
  `store.GetImpulseConfigJSON`, the `gateway/impulse.go` gate, and
  `core.Config.ImpulseEnabled` (`IMPULSE_ENABLED` env var).

### Operator note

Existing routes auto-convert on first start under v0.39.0. New
observe-only routes use `target = folder#observe`. Default window:
`OBSERVE_WINDOW_MESSAGES=10`, `OBSERVE_WINDOW_CHARS=4000`. Per-route
overrides via `routes.observe_window_messages` /
`routes.observe_window_chars`.

## [v0.38.0] — 2026-05-14

> arizuko v0.38.0 — unified ACL
>
> • One `acl` table replaces `user_groups`, `user_jids`, `grant_rules`, dead `grants`. Plus `acl_membership` for roles + JID claims.
> • One `auth.Authorize(principal, action, scope, claims, params)` replaces `MatchGroups` + `CheckAction`.
> • Discord user-mode wires fixed: vendored discordgo fork, OP-2 user IDENTIFY, OP-14 subscribe — non-mention messages now deliver.
> • CLI: `arizuko grant <sub> **` adds operator role membership; per-folder grants land in `acl`.
> • MCP: `get_grants`/`set_grants` removed; new `list_acl(folder)` tool.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- **Unified ACL.** Migration 0052 introduces `acl` + `acl_membership`.
  Migration 0053 converts `user_groups` → `acl(sub, admin, folder)` and
  `user_groups(sub, '**')` → `acl_membership(sub, role:operator)`, then
  drops `user_groups`, `user_jids`, `grant_rules`, and the dead `grants`
  table. Spec: [`specs/7/9-acl-unified.md`](https://github.com/kronael/arizuko/blob/v0.38.0/specs/7/9-acl-unified.md).
- **`auth.Authorize(s, Caller, action, scope, claims, params)`** is
  the single authorization entry point. Walks membership transitively,
  matches against `acl` rows with action implication + deny-wins,
  falls back to `grants.DeriveRules` for `mcp:*` actions with no row.
- **`auth.AuthorizeStructural`** (renamed from legacy `auth.Authorize`)
  retains hierarchy/tier invariants for `register_group`,
  `delegate_group`, route management, task ownership.
- **Discord user-mode delivery.** Vendored discordgo fork at
  [`third_party/discordgo/`](https://github.com/kronael/arizuko/tree/v0.38.0/third_party/discordgo) exposes `RawIdentifyData` so discd can
  send the canonical user-account IDENTIFY (no `intents`, browser
  shape, `capabilities=22525`, `client_state.guild_versions`). OP-14
  guild-subscribe is dedup'd per-guild on Ready.
- **CLI**: `arizuko grant <sub> **` writes
  `acl_membership(sub, role:operator)`. `arizuko grant <sub> <folder>`
  writes `acl(sub, admin, folder, allow)`. `arizuko grants <sub>`
  prints both direct ACL rows and ancestor memberships.

### Removed

- `auth.MatchGroups` direct DB use — pure matcher remains.
- `store.UserGroups`, `store.Grant`, `store.Ungrant`, `store.Grants`.
- `store.GetGrants`, `store.SetGrants`.
- MCP tools `get_grants`, `set_grants` → replaced by `list_acl(folder)`.
- Specs `5/28-mass-onboarding.md`, `5/29-acl.md` (superseded by 5/A and 6/9).

## [v0.37.0] — 2026-05-14

> arizuko v0.37.0 — groups: path is identity
>
> • Group rows lose `name` + `parent` columns — derived from the folder path (`filepath.Base`, `filepath.Dir`). One source of truth.
> • `refresh_groups` / `list_groups` MCP responses no longer return `name`/`parent` — agents read `.folder` and derive what they need.
> • Sloth migration: legacy flat-slug `content` folded into `main/content` across all aux tables.
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- **`groups` schema collapsed (migration 0051).** Dropped `name` and
  `parent` columns. Folder path is the sole identity — parent =
  `filepath.Dir(folder)`, display name = `filepath.Base(folder)`.
  Helpers `groupfolder.ParentOf` and `groupfolder.NameOf` exposed for
  call sites that need the derived values.
- **MCP `refresh_groups` / `list_groups`** now return only
  `{folder}`. The `name` and `parent` fields are gone; consumers
  derive via path. No backwards compat — agent skills already read
  only `.folder` (`grep ant/skills/`).
- **`arizuko group add` CLI**: signature changed from
  `<jid> <name> [folder]` to `<jid> <folder>`. Display label is no
  longer a CLI concept.
- **`arizuko group list`**: prints folder only (one column).
- **`X-Group-Name` proxyd header** now carries the path basename
  (`groupfolder.NameOf`).

### Operator note

Instances with flat-slug groups (slug doesn't match the parent path
— e.g. sloth's `content` with `parent='main'`) must rename on-disk
dirs and aux-table refs BEFORE deploying v0.37.0. The repo ships
`tmp/sloth-fixup.sh` as the brute-force one-shot used for sloth.
Krons and marinade had no flat-slug rows; the column-drop migration
applied cleanly without data fixup.

## [v0.36.0] — 2026-05-14

> arizuko v0.36.0 — routes, costs, connectors
>
> • Runtime route mutation — `/v1/routes` + `routes.*` MCP, no restart to add/remove an adapter
> • Cost caps — per-folder/user daily budget; pre-spawn gate refuses over-cap turns
> • MCP connectors — drop-in stdio subprocess servers (github-mcp shipped)
> • Secrets broker — plaintext per-folder secrets with audit; `arizuko send --topic` continues a thread from CLI
> • Fix: multi-adapter `SQLITE_BUSY` flood that dropped inbound messages on busy instances
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- **`resreg/` resource registry (spec 6/5 Phase A).** New package with
  the Resource / Action / Endpoint / MCPTool / Caller / ScopePred types
  plus two auto-adapters: `RegisterREST(mux, r, build)` emits the HTTP
  handlers for every endpoint, `MCPTools(srv, r, caller)` emits matching
  MCP tools. One Handler per resource action drives both surfaces.
- **proxyd `/v1/routes` runtime API + `routes.*` MCP (spec 6/2 Phase-3).**
  Five actions: `list`, `get`, `create`, `update`, `delete`. Routes
  persist to `proxyd_routes` (migration 0050); mutations are visible to
  subsequent requests without restart. `PROXYD_ROUTES_JSON` keeps
  working as the seed source on first boot. MCP tools `routes.list`,
  `routes.get`, `routes.create`, `routes.update`, `routes.delete`
  surface through `webd /mcp` for operators (`**` group marker today;
  capability-token scopes per spec 6/5 land later).

- **Cost caps (spec 5/34).** Per-folder daily budget gate at the
  pre-spawn site. `groups.cost_cap_cents_per_day` + `auth_users.cost_cap_cents_per_day`
  store the cap; `cost_log` table aggregates spend (migration 0049).
  When today's spend ≥ cap, gateway sends "Budget reached for today
  (...). Resumes at 00:00 UTC." without invoking the LLM.
- [`cmd/arizuko/budget.go`](https://github.com/kronael/arizuko/blob/v0.36.0/cmd/arizuko/budget.go) — operator CLI: `set folder|user <name> --daily N`,
  `show folder|user <name>` (cap + spend + remaining + status).
- [`gateway/budget.go`](https://github.com/kronael/arizuko/blob/v0.36.0/gateway/budget.go) — `budgetGate` (composes folder + user caps; lower binds)
  and `recordTurnCost` (writes one cost_log row per model from
  `submit_turn.Models`).
- [`ant/src/index.ts`](https://github.com/kronael/arizuko/blob/v0.36.0/ant/src/index.ts) — captures `SDKResultMessage.modelUsage` (per-model
  tokens + `costUSD`) and forwards via `submit_turn`.
- `ipc.TurnResult.Models` + `ipc.ModelUsage` — the wire shape; cost in
  cents (SDK's `costUSD × 100`).
- `log_external_cost` MCP tool — oracle skill calls this after
  `codex --json exec` to record codex/openai spend; per-folder cap
  then covers it.
- [`ant/skills/oracle/SKILL.md`](https://github.com/kronael/arizuko/blob/v0.36.0/ant/skills/oracle/SKILL.md) — instructions for the `log_external_cost`
  call pattern.
- `core.Config.CostCapsEnabled` (`COST_CAPS_ENABLED=true` default).
  Escape hatch: set false to bypass the gate.

- **Secrets broker (spec 9/11 M0–M7).** Plaintext per-folder secrets
  stored in `secrets` table (migration 0047), audited via
  `secret_use_log` (migration 0048). Skills register the secret keys
  they need via `registerWithSecrets`; the agent receives them through
  `echo_secret`. dashd UI at `/dash/me/secrets` for operator CRUD; CLI
  shipped via `arizuko` parent commands. Spawn-env user overlay
  removed in favour of the per-call broker path.
- **MCP connector path (spec 9/11 M6–M7).** Skills declare custom MCP
  servers in TOML (`ant/skills/<name>/connector.toml`); the agent
  spawns the configured stdio subprocess per call. `github-mcp` is the
  first shipped connector (PAT-only auth via the secrets broker; OAuth
  dance deferred to spec 9/14). See [`EXTENDING.md`](https://github.com/kronael/arizuko/blob/v0.36.0/EXTENDING.md) "MCP connectors".
- **`arizuko send --topic <topic>`** — conversation continuity from the
  CLI: an injected message lands on the named topic so the agent sees
  history, instead of starting a fresh thread.

### Changed

- proxyd: env-var rename `SLINK_ANON_RPM` → `SLINK_ANON_DOS_RPM` (DoS shield, not metering).
- gateway: per-user cost cap now binds at pre-spawn for slink turns carrying a recognised JWT sub (`google:`, `github:`, `local:`).
- [`slakd/bot.go`](https://github.com/kronael/arizuko/blob/v0.36.0/slakd/bot.go) — outbound Slack Web API calls route through `chanlib.DoWithRetry`. 5xx and network errors now retry with jittered backoff (~300ms, ~800ms, 3 attempts total) in addition to the existing 429 + `Retry-After` handling. Replaces an ad-hoc 429-only retry loop with fixed 1s sleep.
- [`slakd/bot.go`](https://github.com/kronael/arizuko/blob/v0.36.0/slakd/bot.go) — `convInfoFor(channelID, channelType)` merges the prior `kindFor` + `chatName` paths into a single `conversations.info` lookup. Eliminates duplicate round-trips per inbound `message.*` event.
- [`slakd/bot.go`](https://github.com/kronael/arizuko/blob/v0.36.0/slakd/bot.go) — `ttlCache.get` lazy-deletes expired entries instead of returning stale values.
- [`slakd/bot.go`](https://github.com/kronael/arizuko/blob/v0.36.0/slakd/bot.go), [`slakd/jid.go`](https://github.com/kronael/arizuko/blob/v0.36.0/slakd/jid.go) — remove unused `slackMessage.Subtype`, `slackFile.ID`, `jidParts.isGroup()` and other dead JSON fields surfaced by the audit.

### Fixed

- **SQLite `busy_timeout` actually applied.** Every `sql.Open("sqlite", …)`
  site used the mattn DSN form `?_busy_timeout=5000`, which
  `modernc.org/sqlite` silently ignores (it only honors `_pragma=…`).
  Effective `busy_timeout` was 0, so any contended write across the
  daemons sharing `messages.db` returned `SQLITE_BUSY` immediately —
  surfacing as `router /v1/messages: status 500` and dropped inbound
  messages on multi-adapter instances. Switched all nine call sites to
  `?_pragma=busy_timeout(5000)`. Regression test
  `store.TestPutMessageNoBusyUnderConcurrentWriters` opens two `*sql.DB`
  handles against the same file and proves zero BUSY surfaces under
  fan-out writes.
- [`slakd/README.md`](https://github.com/kronael/arizuko/blob/v0.36.0/slakd/README.md) — `LISTEN_ADDR` / `LISTEN_URL` documented defaults corrected to `:8080` (matches code + service template; README previously documented `:9009`, which would have misled operators wiring proxyd routes).

### Removed

- proxyd `SLINK_AUTH_RPM` env var + auth-tier rate limit (subsumed by cost-cap per-user gate, spec 5/34).
- **slink steer surface (`POST /slink/{token}/{id}`).** The mid-turn steer
  HTTP path is gone, along with the matching MCP tool. Callers needing
  steering should poll `get_round_status` and submit a new round. Skill
  - spec docs reconciled in the same commits.

---

## [v0.35.0] — 2026-05-13

> arizuko v0.35.0 — 13 May 2026
>
> • Channel adapters declare proxyd routes in their service TOML — one PR adds a new adapter, no Go edits in proxyd
> • `PROXYD_ROUTES_JSON` env carries the route table; compose generates it at run time
> • New `[[proxyd_route]]` block: `path`, `backend`, `auth`, optional `gated_by`, `preserve_headers`, `strip_prefix`
> • Existing routes preserved verbatim: `/slack/`, `/slink/`, `/chat/`, `/api/`, `/x/`, `/static/`, `/mcp`, `/dash/`, `/dav/`, `/onbod/`
> • DNS NXDOMAIN egress filter shipped alongside (crackbox)
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- [`proxyd/routes.go`](https://github.com/kronael/arizuko/blob/v0.35.0/proxyd/routes.go) — `Route` struct + `LoadRoutes(raw string)` parser for `PROXYD_ROUTES_JSON`. Loader validates: unique paths (duplicate `path` is a hard error), well-formed `backend` URL, recognised `auth` (`public` / `user` / `operator`). Longest-prefix match at dispatch; ties resolved by load order.
- `[[proxyd_route]]` block in service TOML — [`template/services/slakd.toml`](https://github.com/kronael/arizuko/blob/v0.35.0/template/services/slakd.toml) carries the first one (`/slack/`, `auth=public`, `gated_by=SLACK_BOT_TOKEN`, `preserve_headers=[X-Slack-Signature, X-Slack-Request-Timestamp]`). Fields: `path`, `backend`, `auth`, `gated_by` (optional, drops route if env unset), `preserve_headers` (optional, header allowlist), `strip_prefix` (optional, default false).
- `coreProxydRoutes` slice in [`compose/compose.go`](https://github.com/kronael/arizuko/blob/v0.35.0/compose/compose.go) — static routes for core daemons (`dashd`, `webd`, `davd`, `onbod`) that don't have a `template/services/*.toml`. Merged with per-service routes before serialisation.
- DNS NXDOMAIN egress filter (crackbox) — per [`specs/10/15-crackbox-dns-filter.md`](https://github.com/kronael/arizuko/blob/v0.35.0/specs/10/15-crackbox-dns-filter.md). Restricts container egress to an allowlist of hostnames; non-matching DNS lookups return NXDOMAIN.

### Changed

- [`proxyd/main.go`](https://github.com/kronael/arizuko/blob/v0.35.0/proxyd/main.go) — route dispatch reads `routes []Route` from `PROXYD_ROUTES_JSON` instead of hardcoded prefixes. Bespoke handlers for `/slink/` (rate limiter + token resolver) and `/dav/` (group-scoped routing + davAllow write-block) remain in `dispatchRoute` (`main.go`), wired by path. Built-in routes (`/auth/*`, `/health`, `/pub/*`, vhost host-header rewrite) stay hand-wired.
- [`compose/compose.go`](https://github.com/kronael/arizuko/blob/v0.35.0/compose/compose.go) — `proxydService` no longer injects per-daemon `*_ADDR` env vars. Instead iterates `template/services/*.toml` for `[[proxyd_route]]` blocks, filters by `gated_by`, merges with `coreProxydRoutes`, JSON-encodes, and injects as `PROXYD_ROUTES_JSON`.
- [`proxyd/README.md`](https://github.com/kronael/arizuko/blob/v0.35.0/proxyd/README.md) — points at `compose/compose.go:coreProxydRoutes` + `template/services/*.toml [[proxyd_route]]` as sources of truth. Spec link to [`specs/7/2-proxyd-standalone.md`](https://github.com/kronael/arizuko/blob/v0.35.0/specs/7/2-proxyd-standalone.md).
- [`CLAUDE.md`](https://github.com/kronael/arizuko/blob/v0.35.0/CLAUDE.md) "## Conventions" — adds the channel-adapter convention: ship a `template/services/<daemon>.toml` with the daemon's compose env + a `[[proxyd_route]]` block; no edit to [`proxyd/main.go`](https://github.com/kronael/arizuko/blob/v0.35.0/proxyd/main.go) or [`compose/compose.go`](https://github.com/kronael/arizuko/blob/v0.35.0/compose/compose.go).

### Removed

- [`proxyd/main.go`](https://github.com/kronael/arizuko/blob/v0.35.0/proxyd/main.go) per-backend `*httputil.ReverseProxy` fields and the `loadConfig` `EnvOr("DASH_ADDR", ...)` / `WEBD_ADDR` / `DAV_ADDR` / `ONBOD_ADDR` / `SLAKD_ADDR` lines. `VITE_ADDR` retained (vited path falls back through `/pub/`).
- [`compose/compose.go`](https://github.com/kronael/arizuko/blob/v0.35.0/compose/compose.go) per-daemon address injection block in `proxydService`. Single `PROXYD_ROUTES_JSON` env replaces it.

### Schema

- Env: drop `DASH_ADDR`, `WEBD_ADDR`, `DAV_ADDR`, `ONBOD_ADDR`, `SLAKD_ADDR`. Add `PROXYD_ROUTES_JSON` (JSON array; absence = empty external table, built-ins still serve). `VITE_ADDR` retained.
- TOML: new `[[proxyd_route]]` block in `template/services/<daemon>.toml`. Field semantics in [`specs/7/2-proxyd-standalone.md`](https://github.com/kronael/arizuko/blob/v0.35.0/specs/7/2-proxyd-standalone.md).

### Spec

- [`specs/7/2-proxyd-standalone.md`](https://github.com/kronael/arizuko/blob/v0.35.0/specs/7/2-proxyd-standalone.md) Phase-1 ship (per-daemon TOML routes) marked shipped; HTTP API for runtime management, MCP tool surface, and `[auth].mode = "remote"` remain spec-only.

---

## [v0.34.0] — 2026-05-13

> arizuko v0.34.0 — 13 May 2026
>
> • Slack adapter (`slakd`) ships — bot-token, single-workspace, HTTP Events API via proxyd
> • Threads, reactions, file attachments and `:thumbsdown:` dislike all round-trip
> • Operator runbook: create Slack App, set bot token + signing secret, subscribe events at `/slack/events`
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- `slakd/` — Slack channel adapter (bot-token, v1). Verifies `X-Slack-Signature` HMAC, handles `message.*` / `reaction_added` / `member_joined_channel` (files arrive piggy-backed on `message.*` events), posts via `chat.postMessage` / `chat.update` / `chat.delete` / `reactions.add` / `files.getUploadURLExternal`. JID shape `slack:<workspace>/<kind>/<id>` with kind ∈ {`channel`, `dm`, `group`}; thread parents land in `Topic = thread_ts` so `get_thread` reconstructs slices without slakd-specific code. Spec: [`specs/2/l-slakd.md`](https://github.com/kronael/arizuko/blob/v0.34.0/specs/2/l-slakd.md).
- [`template/services/slakd.toml`](https://github.com/kronael/arizuko/blob/v0.34.0/template/services/slakd.toml) — compose template; mirrors `discd.toml` shape. Built into the shared `arizuko:latest` image (multi-binary).
- [`template/web/pub/howto/slack.html`](https://github.com/kronael/arizuko/blob/v0.34.0/template/web/pub/howto/slack.html) — operator runbook (Slack App setup, scopes, event subscriptions, bot invite, routing).
- proxyd `/slack/*` route — forwards to `slakd:8080` without rewriting body or signature headers so the Slack HMAC verifies. `SLAKD_ADDR` is auto-set when `SLACK_BOT_TOKEN` is present; missing token → no route exposed.
- compose generator: `slakd` in `daemonKeys` (scoped `SLACK_BOT_TOKEN`, `SLACK_SIGNING_SECRET`, `SLAKD_USERS_CACHE_TTL` to its own env file).

---

## [v0.33.27] — 2026-05-11

> arizuko v0.33.27 — 11 May 2026
>
> • All skills aligned to Anthropic's canonical Claude Code format — single `description:` with USE/NOT triggers; the silently-ignored `when_to_use:` field is dropped
> • All skills user-invocable by default — operators can `/skill-name` invoke any of them (except `/resolve` and `/dispatch` which stay internal)
> • Trigger phrases tightened — literal user phrases + file types in every description so `/resolve`'s dispatcher matches reliably
> • 8 new skills harvested from kronael/tools — `distill`, `learn`, `pr-draft`, `merge-trivial`, `release`, `improve`, `readme`, `visual`
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- 42 skills migrated from arizuko's two-field schema (`description:` + `when_to_use:`) to Anthropic's canonical single-`description:` field with USE/NOT pattern. `when_to_use:` was silently ignored by arizuko's own dispatch (`resolve/SKILL.md:42-47` awk loop reads only `description:`); the migration makes intent match reality. Content folded into `description` with literal trigger phrases (2-4 per skill) plus file types or contexts.
- All skills now carry explicit `user-invocable: true` except `dispatch` and `resolve` (internal-only — invoked by gateway nudge / by `/resolve`). Operators can slash-invoke any skill.
- `wisdom/SKILL.md` body rewritten: documents the canonical single-`description` shape, USE/NOT pattern, user-invocable default rule, and historical context for the dropped `when_to_use` field. Future skill authors apply both rules without re-derivation.

### Added

- 8 skills harvested from `kronael/tools` repo into [`ant/skills/`](https://github.com/kronael/arizuko/tree/v0.33.27/ant/skills): `distill`, `learn`, `pr-draft`, `merge-trivial`, `release`, `improve`, `readme`, `visual`. Already in canonical format; copied verbatim.

### Operator-review queue (not changed this release)

- `info` vs `self` — sharpened descriptions made them distinct, could still collapse
- `soul` — deprecated stub redirecting to `/persona`; safe to delete
- `slink-mcp` vs `mcp` — disambiguated; no consolidation needed

---

## [v0.33.26] — 2026-05-11

> arizuko v0.33.26 — 11 May 2026
>
> • `/resolve` dispatches on every turn — `/support` and other skills now stick across multi-turn cases on the same entity
> • `/support` verifies before send and investigates on failure — no more confident wrong answers; honest "I can't verify" is the floor
> • `/support` cites sources at the END of replies, not the start
> • `/migrate` now reaches nested subgroups (was silently skipping `atlas/support` etc.)
> • Tool discipline rule in CLAUDE.md — retry on 429, enumerate alternatives before declaring unavailable
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- [`ant/skills/resolve/SKILL.md`](https://github.com/kronael/arizuko/blob/v0.33.26/ant/skills/resolve/SKILL.md) — continuations no longer skip dispatch. They still skip recall (cheap) but re-match skills against the request. Same bug had blocked `/support` from firing past turn 1 on the same entity, kept `/recall-memories` from priming facts/ on follow-ups, and let the agent derive instead of reading source on continuations.
- [`ant/skills/support/SKILL.md`](https://github.com/kronael/arizuko/blob/v0.33.26/ant/skills/support/SKILL.md) — citation block moved to end of message (was sentence 2 after the lead answer). Added phase 4 (verify) and phase 5 (investigate). Verify re-greps the cited source for the value claimed; if fail, investigate re-checks entity ID, source path, field name, facts/, then re-runs Gather. If still unverifiable: ship "I can't verify — alternatives: A, B" honestly. Description gains keywords `verify before send`, `self-correct on derivation` so dispatch matches "verify this" / "check your answer" prompts.
- [`ant/skills/migrate/SKILL.md`](https://github.com/kronael/arizuko/blob/v0.33.26/ant/skills/migrate/SKILL.md) — sections (b) and overlay loop enumerate groups via `refresh_groups` MCP call instead of `/workspace/data/groups/*/`. The shell glob matched one level only; nested subgroups (`atlas/support`, `atlas/strengths`, `atlas/martin`, etc.) were silently skipped on every migration since the multi-level group hierarchy shipped. `refresh_groups` returns the full registered set.
- [`ant/CLAUDE.md`](https://github.com/kronael/arizuko/blob/v0.33.26/ant/CLAUDE.md) adds `# Tool discipline` section — on HTTP 429 / timeout / empty result, retry once with backoff before reporting unavailable. Before declaring an API or path doesn't exist, enumerate alternatives (inspect\_\* / facts/sources.md / refs/). "Not accessible" without enumeration is a contract break, same shape as "I derived" instead of "I read".
- Skills touched in this release (`resolve`, `support`, `migrate`, `persona`) drop the silently-ignored `when_to_use` frontmatter field. Per Anthropic canonical spec and arizuko's own dispatch (`resolve/SKILL.md:42-47` awks only `description:`), `when_to_use` content has never reached the matcher. Content folded into `description` with USE/NOT pattern. Full 43-skill overhaul queued separately.

### Fixed

- atlas/support `PERSONA.md` was malformed (body, no frontmatter — `personaBlock` returned empty, agent ran in default register). Frontmatter restored with proper `name` + `summary` fields. Atlas's voice register now anchors on every inbound turn for the support subgroup.

---

## [v0.33.25] — 2026-05-11

> arizuko v0.33.25 — 11 May 2026
>
> • SOUL.md renamed to PERSONA.md — universal LLM term, agent recognizes it
> • Gateway prepends a `<persona>` summary on every turn — voice register no longer drifts mid-session
> • Schema modeled on elizaOS Character format (summary, bio, lore, messageExamples, style.all/chat, …)
> • Migration broadcasts fan out to all groups again (v0.33.24 scoping reverted per operator request)
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- `<group>/SOUL.md` → `<group>/PERSONA.md` — auto-migrated on next container spawn ([`container/runner.go:429`](https://github.com/kronael/arizuko/blob/v0.33.25/container/runner.go#L429) renames legacy file in place if `PERSONA.md` absent)
- [`ant/CLAUDE.md`](https://github.com/kronael/arizuko/blob/v0.33.25/ant/CLAUDE.md) adds a `# Persona` section documenting the three-layer mechanism (system-prompt body at session start / gateway `<persona>` summary per turn / `/persona` skill for on-demand full re-read)
- `ant/examples/support/SOUL.md` → [`ant/examples/support/PERSONA.md`](https://github.com/kronael/arizuko/blob/v0.33.25/ant/examples/support/PERSONA.md) rewritten with full eliza-modeled schema: `name`, `summary`, `system`, `bio[]`, `lore[]`, `adjectives[]`, `topics[]`, `style.{all,chat}[]`, `messageExamples[]`, `knowledge[]`
- [`ant/skills/migrate/SKILL.md`](https://github.com/kronael/arizuko/blob/v0.33.25/ant/skills/migrate/SKILL.md) copies `PERSONA.md` (template) instead of `SOUL.md`; also reverts the v0.33.24 broadcast scoping — announcements fan out to all group JIDs again, per operator request
- [`ant/skills/hello/SKILL.md`](https://github.com/kronael/arizuko/blob/v0.33.25/ant/skills/hello/SKILL.md) references `PERSONA.md` and the gateway-prepended `<persona>` summary; drops the `/soul` nag for missing personas
- [`ant/skills/support/SKILL.md`](https://github.com/kronael/arizuko/blob/v0.33.25/ant/skills/support/SKILL.md) phase 3 drops the manual SOUL re-read (gateway anchors every turn now)
- [`ant/skills/soul/SKILL.md`](https://github.com/kronael/arizuko/blob/v0.33.25/ant/skills/soul/SKILL.md) deprecated — redirects to `/persona` for re-reads; authoring is operator-only

### Added

- [`gateway/persona.go`](https://github.com/kronael/arizuko/blob/v0.33.25/gateway/persona.go) — `personaBlock(folder)` reads `<group>/PERSONA.md` frontmatter `summary:`, returns `<persona name="X">summary\n(For full register: /persona)</persona>\n` or empty. Strict — no fallback to body text.
- `gateway/gateway.go:700, :770` — injects `personaBlock(group.Folder)` next to `autocallsBlock` at both prompt-build sites
- [`ant/skills/persona/SKILL.md`](https://github.com/kronael/arizuko/blob/v0.33.25/ant/skills/persona/SKILL.md) — read-only refresh of `~/PERSONA.md` for mid-session re-anchoring
- `refs/eliza/` — cloned elizaOS as a reference; canonical character schema lives at `packages/shared/src/onboarding-presets.characters.ts` and the runtime prompt-assembly at `packages/core/src/features/basic-capabilities/providers/character.ts`
- [`gateway/persona_test.go`](https://github.com/kronael/arizuko/blob/v0.33.25/gateway/persona_test.go) — tests no-file / no-frontmatter / no-summary / valid-summary paths

---

## [v0.33.24] — 2026-05-11

> arizuko v0.33.24 — 11 May 2026
>
> • Self-loop fix — agents no longer reply to their own echoes (the "Migration complete... Confirmed... Acknowledged." cascade is gone)
> • Migration broadcast scoped to root group only — no more announcements interrupting active DMs
> • Agents now owe a final reply after `<status>` — no more perpetual ⏳ with no follow-up
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- `gateway.makeOutputCallback` ([`gateway/gateway.go:846`](https://github.com/kronael/arizuko/blob/v0.33.24/gateway/gateway.go#L846)) now skips `dispatchOutbound` when the reply chat_jid is a local folder matching the agent's own groupFolder. Previously this triggered `LocalChannel.Send` to re-persist the outbound as a synthetic inbound (sender=`"local"`, BotMsg=false), which the poll loop picked up as fresh input and spawned another container that replied to its own echo. Witnessed sloth/main 2026-05-10 21:12–21:14: 5 self-acknowledgments in 51 seconds. Cross-group sends (groupFolder ≠ chatJid) still flow normally — the legit escalation path is unchanged.
- [`ant/skills/migrate/SKILL.md`](https://github.com/kronael/arizuko/blob/v0.33.24/ant/skills/migrate/SKILL.md) announce step — broadcast scoped to the current root folder's primary JID only, not every group's. Previously fanned out to all groups; on marinade 2026-05-10 11:44 the v0.33.22 broadcast landed in an operator DM mid-conversation, displacing a "cool"-acknowledgment reply.

### Changed

- [`ant/CLAUDE.md`](https://github.com/kronael/arizuko/blob/v0.33.24/ant/CLAUDE.md) "# Status updates" — added the contract rule: if you emit a `<status>` block, you owe a final user-visible reply. Silent tasks (file writes, cron compactions) emit neither. Gateway does not rescue contract breaks (would be brittle and break in unrelated ways). Driven by atlas/support 2026-05-11 03:02 — `<status>⏳ checking diary…</status>` emitted, final assistant turn was a `<think>` block stripped to empty, user saw ⏳ forever.

### Added

- [`gateway/gateway_test.go`](https://github.com/kronael/arizuko/blob/v0.33.24/gateway/gateway_test.go) `TestMakeOutputCallback_SkipsSelfRoutedLocalDispatch` — regression for the self-loop fix. Asserts no `sender="local"` row is created when groupFolder == chatJid.

---

## [v0.33.23] — 2026-05-10

> arizuko v0.33.23 — 10 May 2026
>
> • Mid-session steer-into-dying-container race fixed — messages arriving in the second a container is shutting down no longer get silently lost
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- `queue.SendMessages` ([`queue/queue.go`](https://github.com/kronael/arizuko/blob/v0.33.23/queue/queue.go)) now captures the SIGUSR1 error when steering into a running container. Previously the error was discarded (`_ = exec.Command(...).Run()`), so a kill against a dying container returned success from gated's perspective: chat cursor advanced, IPC file orphaned, no spawn ever followed up. Symptom on sloth 2026-05-10 20:23 — user message vanished, no reply, no error logged. The fix marks the slot inactive on signal failure and returns false; the caller falls through to `EnqueueMessageCheck` and a fresh container is spawned that drains the orphan via `drainIpcInput()` at session start.

### Added

- [`queue/queue_test.go`](https://github.com/kronael/arizuko/blob/v0.33.23/queue/queue_test.go) `TestSendMessages_SignalFailMarksInactive` — race regression test. Stubs `signalContainer` to return error, asserts slot becomes inactive, `SendMessages` returns false, IPC file persists for next spawn.
- `queue.GroupQueue.SetSignalContainerForTest` — test seam for the signal sender (default = `docker kill --signal=SIGUSR1`). `SetActiveForTest` now installs a no-op signal by default so existing tests don't accidentally exercise the race.

---

## [v0.33.22] — 2026-05-10

> arizuko v0.33.22 — 10 May 2026
>
> • Voice messages mid-session are now transcribed — previously they reached the agent as literal `[Voice message]` text with no attachment or transcript
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- Mid-session steering path (`gateway.go:535`) now calls `enrichAttachments` and renders through `router.FormatMessages` — the same pipeline as cold-start. Previously the steering path flattened raw `m.Content`, so messages arriving while a container was running bypassed media download, Whisper transcription, and the `<attachment>` envelope. Atlas's "the file didn't reach me" reply on marinade 2026-05-10 was the symptom.
- [`ant/src/index.ts`](https://github.com/kronael/arizuko/blob/v0.33.22/ant/src/index.ts) IPC drain hook stops re-wrapping messages in `<message>` and stops XML-escaping (gateway pre-renders the full envelope; the escape was defensive code that corrupted gateway output). Single producer, single trusted format.

### Added

- [`gateway/gateway_test.go`](https://github.com/kronael/arizuko/blob/v0.33.22/gateway/gateway_test.go) `TestPollOnce_SteerEnrichesAttachments` — regression that simulates a voice message arriving while a container is active and asserts the IPC payload contains both `<message>` envelope and `<attachment>` metadata. Would have caught the bug.

---

## [v0.33.21] — 2026-05-09

> arizuko v0.33.21 — 09 May 2026
>
> • Skills refined — dropped redundancy across the skill library, no capability change; agents load ~70 fewer lines of context per spawn
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- [`ant/skills/mcp/`](https://github.com/kronael/arizuko/tree/v0.33.21/ant/skills/mcp) — collapsed Python + Go example blocks into a single bash example with a one-line note that `mcpc` shells out identically from any language
- [`ant/skills/compact-memories/`](https://github.com/kronael/arizuko/tree/v0.33.21/ant/skills/compact-memories) — collapsed explanatory paragraphs in Gather/Compress sections into procedural one-liners; same rules, fewer words
- [`ant/skills/acquire/`](https://github.com/kronael/arizuko/tree/v0.33.21/ant/skills/acquire) — dropped "Useful search services" reference table (general web reference, not load-bearing for the acquire workflow)
- [`ant/skills/wisdom/`](https://github.com/kronael/arizuko/tree/v0.33.21/ant/skills/wisdom) — consolidated body rules and anti-patterns; restored explicit transient-info rule and debugging block
- [`ant/skills/dispatch/`](https://github.com/kronael/arizuko/tree/v0.33.21/ant/skills/dispatch) — added missing `when_to_use` frontmatter
- [`ant/skills/hello/`](https://github.com/kronael/arizuko/tree/v0.33.21/ant/skills/hello), [`ant/skills/hub/`](https://github.com/kronael/arizuko/tree/v0.33.21/ant/skills/hub) — added missing `user-invocable: true` frontmatter; `hub` description wrapped into folded YAML for ≤100-char lines

---

## [v0.33.20] — 2026-05-09

> arizuko v0.33.20 — 09 May 2026
>
> • New `/support` skill — verified-answer orchestrator: cites primary source up front, threads multi-turn cases on the same entity, never samples a range query
> • Support product (Atlas) gets the skill — factual questions land on the recorded outcome instead of a derived guess
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- `/support` skill ([`ant/skills/support/`](https://github.com/kronael/arizuko/tree/v0.33.20/ant/skills/support)) — orchestrator that answers concrete factual questions about domain entities with primary-source citations. Four phases: case (continuation detection by entity ID, reply-pointer, or correction phrase), gather (open canonical source, grep literal ID, read recorded outcome), reply (front-load answer + cite source path + field, render through `~/SOUL.md` Voice), persist (write new sources to `~/facts/sources.md`)
- Spec at [`specs/8/2-support-skill.md`](https://github.com/kronael/arizuko/blob/v0.33.20/specs/8/2-support-skill.md) — rationale, composition table, acceptance criteria. Driven by the 2026-05-09 Atlas support exchange that took 5 correction turns to land on a single field in `results.json`

### Changed

- [`specs/8/product-support.md`](https://github.com/kronael/arizuko/blob/v0.33.20/specs/8/product-support.md) skills table now requires `support`

---

## [v0.33.19] — 2026-05-09

> arizuko v0.33.19 — 09 May 2026
>
> • Inbound reactions clarified — agent now connects emoji reactions to the message they target instead of reading them as orphan emojis
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Changed

- [`ant/CLAUDE.md`](https://github.com/kronael/arizuko/blob/v0.33.19/ant/CLAUDE.md) "How messages arrive" — documents the inbound reaction shape (`verb="like"`/`"dislike"`, emoji body, `<reply-to>` pointer) so the agent treats reactions as acknowledgement of the parent rather than new turns

---

## [v0.33.18] — 2026-05-08

> arizuko v0.33.18 — 08 May 2026
>
> • Channel name in context — agent now knows the channel name (#general, "My Group") without a tool call
> • Discord user token support — set DISCORD_USER_TOKEN to run as a user account (see discd/README.md for ToS note)
> • Reaction guidelines — agent now knows when to react vs reply, and mirrors the user's emoji register
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- `InboundMsg.ChatName` / `messages.chat_name` — adapters now inject the human-readable channel/group name; emitted as `chat_name=` attribute in XML message context so the agent knows the channel without a tool call (discd: `#name`, teled: `Chat.Title`)
- `DISCORD_USER_TOKEN` — discd now supports user-account authentication alongside bot tokens; user mode skips Discord intents (see [`discd/README.md`](https://github.com/kronael/arizuko/blob/main/discd/README.md) for ToS implications)
- `# Reactions` in [`ant/CLAUDE.md`](https://github.com/kronael/arizuko/blob/main/ant/CLAUDE.md) — guidance on when to react vs reply, anti-patterns, and mirroring user emoji register

### Changed

- [`discd/bot.go`](https://github.com/kronael/arizuko/blob/main/discd/bot.go) — `channelName` helper eliminates three `"#" + ch.Name` lookups; `buildAttachments` nil-guard fix (was: panic if `b.files == nil`)
- [`mastd/server.go`](https://github.com/kronael/arizuko/blob/main/mastd/server.go) — CDN proxy now propagates request context and sends `User-Agent`
- [`gateway/tts.go`](https://github.com/kronael/arizuko/blob/main/gateway/tts.go) — removed dead `var _ = chanlib.ErrUnsupported` compile-time guard
- [`gateway/gateway.go`](https://github.com/kronael/arizuko/blob/main/gateway/gateway.go) — `slices.Collect(maps.Values(...))` one-liner; timeout result check flattened to if/else-if

---

## [v0.33.17] — 2026-05-08

> arizuko v0.33.17 — 08 May 2026
>
> • Health fix — idle-but-connected adapters now return 200 (was 503); smoke tests no longer false-alarm on quiet adapters
> • Codebase refactor — ~900 lines removed across all Go packages; chanlib upload dedup, retry dead-code, postVerb helper
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- chanlib: stale health (connected but idle adapter) returned 503, failing smoke tests and Docker healthchecks — now returns 200 with `status:"stale"`; only `status:"disconnected"` maps to 503

### Changed

- Codebase-wide refactor: ~900 lines removed across queue, timed, grants, router, api, core, chanreg, proxyd, teled, dashd, ipc, chanlib, container, auth, onbod, webd, store, gateway — redundant comments, dead code (chanlib retry `lastResp`/`lastErr` unreachable), extracted helpers (`receiveUpload`, `postVerb`, `activateLocked`), inlined single-use wrappers

### Added

- `/pub/reference/stats.html` — codebase LOC and test coverage by package group

## [v0.33.16] — 2026-05-07

> arizuko v0.33.16 — 07 May 2026
>
> • Ant link SSE fix — HMAC secret now shared between proxyd and webd; SSE auth was silently failing
> • Skill polish — frontmatter cleanup across all agent skills (when_to_use, descriptions, body minimalism)
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- compose: `PROXYD_HMAC_SECRET` now propagated to `proxyd` and `webd` env files — was missing, causing ant link SSE auth to silently fail (proxyd used ephemeral secret, webd rejected all signed headers)

### Changed

- Agent skills: all `when_to_use` fields split from descriptions; body "When to use" sections removed; multi-sentence descriptions trimmed; -172 net lines across 25 skill files

## [v0.33.15] — 2026-05-07

> arizuko v0.33.15 — 07 May 2026
>
> • Agent-controlled web routing — `set_web_route`/`del_web_route`/`list_web_routes` MCP tools; per-path `public`/`auth`/`deny`/`redirect` rules
> • Auth-gate default — unknown paths require login; agents can open specific paths to the public
> • Ant link rebrand — slink UI renamed "ant link"; mobile CSS, SSE reconnect, typing indicator
> • Voice replies — `send_voice` tool on Telegram/WhatsApp/Discord
> • Container UID fix — agent workspace writable after group creation
> • Invite → ant link — direct invites land on the group's ant link
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- `web_routes` DB table (migration 0045): agents set per-path access rules (`public`/`auth`/`deny`/`redirect`) via `set_web_route`, `del_web_route`, `list_web_routes` MCP tools
- proxyd: `web_routes` DB lookup per request; unknown paths default to auth-gate (redirect to login for browsers, 401 JSON for API/JSON clients)
- `send_voice` MCP tool: deliver synthesized voice on Telegram/WhatsApp/Discord; respects grants and `TTS_BASE_URL`
- slink: mobile CSS (100dvh, safe-area insets, iOS zoom prevention), SSE reconnect on disconnect, typing indicator
- slink: rebranded as "ant link" in UI
- container: `chownR` + per-uid fix so spawned agent containers run as UID 1000
- onbod: direct invite flow lands on ant link; subworld creation seeds `slink_token`

### Fixed

- onbod: `handleCreateWorld` nil-fallback for `cfg.core` restored — required by integration tests (set `DATA_DIR`) and unit tests (fall back to cwd)

## [v0.33.14] — 2026-05-06

> arizuko v0.33.14 — 06 May 2026
>
> • Products (`--product`) — `arizuko create <name> --product support` seeds group from atlas template
> • Discord mention-only — guild @mentions trigger replies; ambient traffic is context-only
> • Invite subgroups — invite link can create a new subgroup at any depth, not just join
> • Groups get a `product` column — queryable from dashd and CLI
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- `arizuko create --product <name>` — seeds new group from `ant/examples/<name>/` template
- 8 product templates: personal, support, trip, strategy, pm, reality, creator, socials
- `groups.product` DB column (migration 0044); stored on create
- Discord guild mention-only: `verb=mention` for @mentions, `verb=observe` (weight 0) for ambient messages
- `group add discord:*/*` auto-sets impulse_config to suppress non-mention replies
- Invite-gated subgroup creation at any depth: trailing-slash `target_glob` creates new group on claim
- `pending_target` cookie carries parent folder through OAuth → username picker → group setup

### Changed

- `group add` CLI now lowercases folder name by default (was raw name, caused `Coach` vs `coach` bug)
- Typing refresh interval halved: teled 10s→5s, discd 8s→4s
- Timing constants extracted to named package consts (gateway)

### Fixed

- proxyd: `/invite/` paths were falling through to `/pub` catch-all redirect
- ConsumeInvite: no longer inserts `user_groups` row for trailing-slash (subgroup-create) targets
- Container orphan cleanup: instance name included in container name for reliable matching

## [v0.33.13] — 2026-05-05

> arizuko v0.33.13 — 05 May 2026
>
> • Typing indicator stops on Telegram 403 (blocked user) — no more polling drop → outbox flood → adapter unhealthy loop
> • Agent think-only output fixed — `<think>`-only turns no longer counted as delivered; logged INFO not WARN
> • Agent CLAUDE.md — think blocks always closed; steered messages follow same response rules as regular inbound
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

Fixes the outbox flooding pattern seen in production: a user blocking the bot
caused teled to retry typing every 4s, Telegram dropped polling, adapter went
unhealthy, outbox filled. Fix is in `chanlib.TypingRefresher` — `send` now
returns bool; the per-JID loop stops on first false.

Also closes the silent-agent gap: gateway was marking `hadOutput=true` on any
text, including think-only output that gets stripped before delivery. Now
`hadOutput` is set only after stripping. Agents are also fixed at the CLAUDE.md
level — the bogus unclosed-`<think>`-for-silence instruction is replaced with
correct closed-block behavior.

### Fixed

- **[`chanlib/typing.go`](https://github.com/kronael/arizuko/blob/v0.33.13/chanlib/typing.go)** — `TypingRefresher.send` signature changed from
  `func(string)` to `func(string) bool`; loop exits on `false`.
- **[`teled/bot.go`](https://github.com/kronael/arizuko/blob/v0.33.13/teled/bot.go)** — typing interval 4s → 10s; `sendTyping` returns `false`
  on any Telegram error (403, network, etc.); loop stops immediately.
- **[`discd/bot.go`](https://github.com/kronael/arizuko/blob/v0.33.13/discd/bot.go)** — same `sendTyping` bool return pattern.
- **[`gateway/gateway.go`](https://github.com/kronael/arizuko/blob/v0.33.13/gateway/gateway.go)** — `hadOutput` set after stripping think/status
  blocks, not before. Agent-silent log downgraded WARN → INFO.
- **[`ant/CLAUDE.md`](https://github.com/kronael/arizuko/blob/v0.33.13/ant/CLAUDE.md)** — `# When to respond` rewritten: closed `<think>` blocks
  only for silence; steered messages follow same response rules; half the length.

## [v0.33.12] — 2026-05-03

> arizuko v0.33.12 — 03 May 2026
>
> • Codex per-group dirs no longer race Docker on cold start — gated pre-seeds `.codex/` for every group at boot, before auto-migrate fires
> • Fixes silent codex `Permission denied` on first spawn after restart, when parallel agent boots let Docker materialize the bind source as root
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

Closes the v0.33.11 cold-start race: when many groups spawn in
parallel (auto-migrate at gated boot), the runner's lazy
`os.MkdirAll(<groupDir>/.codex)` could lose the race against
`docker run`, leaving Docker to materialize the bind source as
root. The agent (uid 1000) then couldn't write codex state and
`codex login status` failed with `Permission denied`. Warm
single-spawn paths were never affected. Fix is a tiny startup hook.

### Fixed

- **[`gateway/gateway.go`](https://github.com/kronael/arizuko/blob/v0.33.12/gateway/gateway.go)** — new `seedCodexDirs()` walks all known
  groups at gateway start (synchronously, before
  `checkMigrationVersion` enqueues any auto-migrate spawn) and
  ensures each `<groupDir>/.codex/` exists. Runs as gated's uid
  1000, so the dirs land with correct ownership.
- The runner's lazy `os.MkdirAll` at spawn time is preserved as a
  safety net for groups added mid-flight.

### Operator notes

Existing root-owned `.codex/` dirs from v0.33.11 cold starts won't
be repaired automatically (gated as uid 1000 can't chown root).
Manual one-time fix on each instance:

```bash
sudo find /srv/data/arizuko_<inst>/groups -mindepth 2 -maxdepth 3 \
  -name .codex -user root -exec chown -R 1000:1000 {} \;
```

After deploy, new spawns will use the pre-seeded 1000-owned dir.

## [v0.33.11] — 2026-05-03

> arizuko v0.33.11 — 03 May 2026
>
> • Codex mount per-group isolated — each agent gets its own writable `.codex/` workspace; only `auth.json` + `config.toml` are shared (RO)
> • End-to-end test harness — slink-driven scenarios run on release via `make test-e2e`; CI gates them on tag pushes
> • Operator one-time: `chmod 644 ~/.codex/auth.json ~/.codex/config.toml` so the container can read host creds
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

Closes the codex isolation gap and adds a real release-only e2e
test path so silent mount-skips like v0.33.9's get caught earlier.

### Changed

- **[`container/runner.go`](https://github.com/kronael/arizuko/blob/v0.33.11/container/runner.go)** — codex mount is now layered:
  `<groupDir>/.codex` rw + RO file overmounts of `auth.json` and
  `config.toml` from `HOST_CODEX_DIR`. Per-group writable workspace
  (history, sessions, memories, sqlite state); shared credentials.
- **[`container/run_test.go`](https://github.com/kronael/arizuko/blob/v0.33.11/container/run_test.go)** — `TestRun_CodexDirMountWhenSet`
  asserts the parent dir mount + both file overmounts and verifies
  parent precedes file overmounts (mount order matters).

### Added

- **[`webd/slink_e2e_test.go`](https://github.com/kronael/arizuko/blob/v0.33.11/webd/slink_e2e_test.go)** — 4 active e2e scenarios + 1 stub:
  `DropAndRead`, `SSEStream`, `Steer`, `GetThread`, plus an oracle
  surface stub. Each guards on `testing.Short()`.
- **`Makefile` / [`webd/Makefile`](https://github.com/kronael/arizuko/blob/v0.33.11/webd/Makefile)** — `test-e2e` target separate
  from `test`; the latter now passes `-short` and stays fast.
- **[`.github/workflows/ci.yml`](https://github.com/kronael/arizuko/blob/v0.33.11/.github/workflows/ci.yml)** — `e2e` job gated on
  `refs/tags/v*` so the slow path runs on release.

### Operator notes

- Host-side cred files must be readable by container uid 1000:
  `chmod 644 ~/.codex/auth.json ~/.codex/config.toml`. Mode 600
  blocks the bind mount even though the file is RO.
- Per-group `.codex/` dirs land under
  `/srv/data/arizuko_<inst>/groups/<folder>/.codex/` — first
  spawn creates them.

## [v0.33.10] — 2026-05-03

> arizuko v0.33.10 — 03 May 2026
>
> • `HOST_CODEX_DIR` mount now actually lands on spawned agents (v0.33.9 silently skipped due to a stat check)
> • `~/.codex` from the host now appears at `/home/node/.codex` rw in every agent
> • No skill-side action — codex CLI just works once the operator sets `HOST_CODEX_DIR` and restarts gated
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

Hotfix release. v0.33.9 added the mount logic but guarded it with
`os.Stat(cfg.HostCodexDir)` running inside the gated container —
where the HOST path isn't visible — so the check always failed and
the mount silently skipped on every spawn.

### Fixed

- **[`container/runner.go`](https://github.com/kronael/arizuko/blob/v0.33.10/container/runner.go)**: dropped the `os.Stat` guard on the
  codex-dir mount. `cfg.HostCodexDir` is a HOST path that the
  docker daemon resolves at agent-spawn time, not a path that gated
  needs to read. Loud failure (docker errors at startup if the
  path is wrong) beats silent skip.
- **[`container/run_test.go`](https://github.com/kronael/arizuko/blob/v0.33.10/container/run_test.go)**: simplified the test — uses a
  literal `/host/codex` path, doesn't try to mkdir-and-stat
  anymore. `TestRun_CodexDirMountSkippedWhenMissing` retired
  (the runner doesn't probe; that test was testing the bug).

## [v0.33.9] — 2026-05-03

> arizuko v0.33.9 — 03 May 2026
>
> • `oracle` skill now picks up the operator's `codex login` from a host-side `~/.codex` mount
> • Agents share refresh-token rotation, sessions, history with the host — single login serves every group
> • API-key path (`CODEX_API_KEY` / `OPENAI_API_KEY` in folder secrets) still works alongside
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

Closes the auth-path ambiguity surfaced when the operator
investigated oracle and found `auth_mode: chatgpt` in
`~/.codex/auth.json` — a different mechanism from the env-var path
the v0.33.4 skill was built around. Both now coexist.

### Added

- **`HOST_CODEX_DIR` env knob** ([`core/config.go`](https://github.com/kronael/arizuko/blob/v0.33.9/core/config.go),
  [`compose/compose.go`](https://github.com/kronael/arizuko/blob/v0.33.9/compose/compose.go), [`container/runner.go`](https://github.com/kronael/arizuko/blob/v0.33.9/container/runner.go)): when set on the
  gated daemon's env, the host path is bind-mounted into every
  spawned agent at `/home/node/.codex` (rw). codex CLI then reads
  `auth.json` directly — same as on the host, including refresh
  rotation. Empty disables; agents fall back to the env-var path.
- **Skill update** ([`ant/skills/oracle/SKILL.md`](https://github.com/kronael/arizuko/blob/v0.33.9/ant/skills/oracle/SKILL.md)): documents both
  auth paths (host-mount vs folder-secret), unified missing-auth
  detection (`codex login status` OR env check), corrected
  description to surface the new mount option for `/dispatch`.
- Tests: [`container/run_test.go`](https://github.com/kronael/arizuko/blob/v0.33.9/container/run_test.go) covers the mount being present
  when `HostCodexDir` is set + a real dir, and skipped when unset
  or pointing to a missing dir.

### Notes

- ChatGPT-Plus / Free quota applies to the operator's account when
  using the OAuth path; no per-agent rate-limit isolation.
- All agents share `~/.codex/sessions/`, `~/.codex/history.jsonl`,
  `~/.codex/memories/` with the host — minor cross-group context
  leak in codex's own state, acceptable for one-shot oracle calls.
- Operators who want strict per-folder isolation should leave
  `HOST_CODEX_DIR` empty and use the env-var path with one API key
  per folder.

## [v0.33.8] — 2026-05-03

> arizuko v0.33.8 — 03 May 2026
>
> • Issues skill — clearer how/where to log unresolved user-reported bugs
> • Agent now exposes `/arizuko-issue` as a discoverable skill instead of buried CLAUDE.md prose
> • Leaner `ant/CLAUDE.md` — procedure moved to its own page
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- [`ant/skills/arizuko-issue/SKILL.md`](https://github.com/kronael/arizuko/blob/main/ant/skills/arizuko-issue/SKILL.md) — dedicated skill owning the
  user-reported-bug recording workflow. Frontmatter `description`
  surfaces it on `/dispatch`; body covers when to log, format, and
  the operator-consolidation contract.

### Changed

- [`ant/CLAUDE.md`](https://github.com/kronael/arizuko/blob/v0.33.8/ant/CLAUDE.md) "Recording user-reported issues" section reduced
  to a one-line pointer at `~/.claude/skills/arizuko-issue/SKILL.md`.
  CLAUDE.md is seeded into every group on spawn, so trimming
  procedure-heavy prose keeps the per-group bootstrap lean.

### Migration

- [`ant/skills/self/migrations/098-v0.33.8-issues-skill.md`](https://github.com/kronael/arizuko/blob/v0.33.8/ant/skills/self/migrations/098-v0.33.8-issues-skill.md) —
  no data migration; just announces the new skill location.
- [`ant/skills/self/MIGRATION_VERSION`](https://github.com/kronael/arizuko/blob/v0.33.8/ant/skills/self/MIGRATION_VERSION): 97 → 98.

## [v0.33.7] — 2026-05-03

> arizuko v0.33.7 — 3 May 2026
>
> • Docs sweep against HEAD — typed-JID examples, dropped `groups.state`, current verb matrix
> • `send_voice` now visible in the verb support matrix and chanlib route list
> • Oracle + ttsd reclassified from "planned" to shipped integrations across ARCHITECTURE.md and CLAUDE.md
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

Docs-only release. Walks the contributor-ring docs against the
codebase as it stands at v0.33.6 and fixes drift accumulated over
the seven releases shipped today.

### Changed

- **[`ROUTING.md`](https://github.com/kronael/arizuko/blob/v0.33.7/ROUTING.md)** — platform-JID example column rewritten to typed
  forms post-v0.33.0 (`telegram:user/<id>`, `telegram:group/<id>`,
  `discord:dm/<channel>`, `reddit:comment/<id>`,
  `mastodon:account/<id>`); route example uses
  `chat_jid=telegram:group/12345`; sender-expansion example uses
  `discord:user/<id>`.
- **[`GRANTS.md`](https://github.com/kronael/arizuko/blob/v0.33.7/GRANTS.md)** — `groups` table column list reflects migration
  0041 dropping `state` / `spawn_ttl_days` / `archive_closed_days`.
- **[`ARCHITECTURE.md`](https://github.com/kronael/arizuko/blob/v0.33.7/ARCHITECTURE.md)** — `Group` Key Type description drops `state`;
  oracle skill and `ttsd` reclassified from "planned" to shipped
  integrations.
- **[`CLAUDE.md`](https://github.com/kronael/arizuko/blob/v0.33.7/CLAUDE.md)** (root) — core-vs-integrations bullet matches the
  shipped reality (TTS via `ttsd`, oracle via folder secrets).
- **[`EXTENDING.md`](https://github.com/kronael/arizuko/blob/v0.33.7/EXTENDING.md)** — verb support matrix gained the `send_voice`
  row; count updated 11 → 12. discd / teled / whapd native;
  twitd hint-only; rest unsupported.
- **[`chanlib/README.md`](https://github.com/kronael/arizuko/blob/v0.33.7/chanlib/README.md)** — `NewAdapterMux` handler tree now lists
  `/send-voice`; calls out `NoVoiceSender` and `NoFileSender` mixins.
- **[`ipc/README.md`](https://github.com/kronael/arizuko/blob/v0.33.7/ipc/README.md)** — tool surface adds `send_voice` and
  `inject_message`; documents `submit_turn` JSON-RPC for per-turn
  agent output.
- **[`SECURITY.md`](https://github.com/kronael/arizuko/blob/v0.33.7/SECURITY.md)** — boundaries table gained a slink-MCP row
  (`POST /slink/<token>/mcp`, token IS the auth).
- **[`crackbox/README.md`](https://github.com/kronael/arizuko/blob/v0.33.7/crackbox/README.md)** — fixed `specscs` typo (5 occurrences) →
  `specs`.
- Migration `097-v0.33.7-docs-sweep.md` + version bump 96 → 97.

## [v0.33.6] — 2026-05-02

> arizuko v0.33.6 — 2 May 2026
>
> • emaid compose env-var names match the daemon — IMAP/SMTP wiring no longer starts with empty config
> • Adapters embedding `NoFileSender` now return structured `*UnsupportedError` with per-platform hints
> • mastd / reditd / linkd carry concrete `send_file` hints pointing at a viable alternative
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Fixed

- [`template/services/emaid.toml`](https://github.com/kronael/arizuko/blob/v0.33.6/template/services/emaid.toml): env-var names now match what
  [`emaid/main.go`](https://github.com/kronael/arizuko/blob/v0.33.6/emaid/main.go) reads (`EMAIL_IMAP_HOST`, `EMAIL_SMTP_HOST`,
  `EMAIL_ACCOUNT`, `EMAIL_PASSWORD`). Compose-deployed emaid was
  starting with empty config because the toml declared `IMAP_HOST` /
  `SMTP_USER` / etc. while the Go side requires the `EMAIL_` prefix.
  Go is the source of truth — operators with working `.env` files keep
  working.
- `chanlib.NoFileSender.SendFile` returns
  `Unsupported("send_file", "", ...)` instead of a bare
  `errors.New("send-file not supported")`. Adapter HTTP layer encodes
  this as 501 with the structured tool/platform/hint envelope so the
  agent gets actionable diagnostic.
- `mastd`, `reditd`, `linkd` override `SendFile` with platform-specific
  hints (Mastodon v2 media not wired; Reddit's 3-step image flow not
  wired; LinkedIn UGC `registerUpload` not wired) — each points the
  agent at inlining a URL via `post(content=...)` for now.

## [v0.33.5] — 2026-05-02

> arizuko v0.33.5 — 2 May 2026
>
> • Foundation for standalone `ant/` Go package — folder-as-agent CLI scaffolding
> • Skill-portability partition: 37 portable / 1 arizuko-only (`self`)
> • Existing TS runtime + `arizuko-ant:latest` unchanged this pass
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

Foundation pass for a standalone [`ant/`](https://github.com/kronael/arizuko/tree/v0.33.5/ant) Go package — drives the
official `claude` CLI against an ant-folder, shippable outside
arizuko. This pass lays the package skeleton only; the existing TS
runtime in [`ant/src/`](https://github.com/kronael/arizuko/tree/v0.33.5/ant/src) and `arizuko-ant:latest` are unchanged.

### Added

- [`ant/cmd/ant/main.go`](https://github.com/kronael/arizuko/blob/v0.33.5/ant/cmd/ant/main.go) — CLI flag stub:
  `ant <folder> [--prompt=<text>] [--mcp [--socket=<path>]]
[--sandbox=none|dockbox|crackbox]`. `--help` exits 0; body is
  unimplemented and exits `64` (EX_USAGE) so misconfigured callers
  fail loud.
- [`ant/pkg/agent/loader.go`](https://github.com/kronael/arizuko/blob/v0.33.5/ant/pkg/agent/loader.go) — `LoadFolder(path)` resolves
  `SOUL.md` / [`CLAUDE.md`](https://github.com/kronael/arizuko/blob/v0.33.5/CLAUDE.md) / `skills/` / `diary/` / `secrets/` /
  `MCP.json` / `workspace/`; `ErrNotFound` for missing or non-dir
  paths. Three unit tests.
- [`ant/pkg/host/`](https://github.com/kronael/arizuko/tree/v0.33.5/ant/pkg/host), [`ant/pkg/runtime/`](https://github.com/kronael/arizuko/tree/v0.33.5/ant/pkg/runtime) — package stubs (sandbox
  abstraction + Claude CLI driver). Doc comments only; wiring lands
  with the runtime port.
- [`ant/scripts/curate-skills.sh`](https://github.com/kronael/arizuko/blob/v0.33.5/ant/scripts/curate-skills.sh) — portable-vs-arizuko-only partition
  gate. Greps `@gated|@arizuko|gated.sock` in each `SKILL.md`.
  Current count: **37 portable, 1 arizuko-only** (`self`). No skills
  moved this pass.
- [`ant/README.md`](https://github.com/kronael/arizuko/blob/v0.33.5/ant/README.md) — three-question intro; documents the deferred work.
- Migration `095-v0.33.5-ant-foundation.md` + version bump 94 → 95.

### Notes

- [`ant/cmd/`](https://github.com/kronael/arizuko/tree/v0.33.5/ant/cmd), [`ant/pkg/agent`](https://github.com/kronael/arizuko/tree/v0.33.5/ant/pkg/agent), [`ant/pkg/host`](https://github.com/kronael/arizuko/tree/v0.33.5/ant/pkg/host), [`ant/pkg/runtime`](https://github.com/kronael/arizuko/tree/v0.33.5/ant/pkg/runtime)
  import zero arizuko-internal packages — same orthogonality property
  as `crackbox/`, enforced by the import graph.
- The new `ant` Go binary is not yet in the root `Makefile`'s
  `COMPONENTS` recursion (existing [`ant/Makefile`](https://github.com/kronael/arizuko/blob/v0.33.5/ant/Makefile) does not implement
  `build`/`lint`/`test` targets); `go build ./ant/cmd/ant` builds it
  ad-hoc, `go test ./...` typechecks it.

## [v0.33.4] — 2026-05-02

> arizuko v0.33.4 — 2 May 2026
>
> • New `/oracle` skill — agent can ask the `codex` CLI for a second opinion on tricky algorithms or unfamiliar libraries
> • Auth via `OPENAI_API_KEY` / `CODEX_API_KEY` in folder secrets — folders without the key fall back gracefully
> • No new MCP tool, no new daemon — skill + binary on the agent image, secret in the existing folder secrets path
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

Lets Claude consult a second model when uncertain — disagreement
with self, sanity check on a non-obvious implementation, library
Claude doesn't know well. Subprocess invocation, no new IPC.
Spec [`specs/5/H-call-llm-mcp.md`](https://github.com/kronael/arizuko/blob/v0.33.4/specs/5/H-call-llm-mcp.md) is now shipped.

### Added

- **`/oracle` agent skill** ([`ant/skills/oracle/SKILL.md`](https://github.com/kronael/arizuko/blob/v0.33.4/ant/skills/oracle/SKILL.md)) — drives
  the `codex` CLI as a one-shot subprocess (`codex exec "<prompt>"`
  argv, stdin, or piped). Documents when to invoke (tricky
  algorithm, unknown library, sanity check), the missing-key
  fallback, and how to add the secret via the existing folder
  secrets path. Output is advisory; cite when acting on it.
- **`@openai/codex` on the agent image** ([`ant/Dockerfile`](https://github.com/kronael/arizuko/blob/v0.33.4/ant/Dockerfile)) — added
  to the same global npm install as `@anthropic-ai/claude-code` and
  `@apify/mcpc`. Binary lands at `/usr/local/bin/codex` on `PATH`.

Agent migration 094.

## [v0.33.3] — 2026-05-02

> arizuko v0.33.3 — 2 May 2026
>
> • Reply pointer renders as a structural header above the `<message>` (`<reply-to id="..." sender="..."/>`) — no more buried attribute
> • Self-closing when parent is in session; carries excerpt body when not — no duplicate context
> • Same `id` attribute name on `<reply-to>` and `<message>` for consistency
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

Surfaces the reply target where the agent reads it first. Triggered
by sloth/content havoc earlier today: 4-hour session with strong
"writing Reddit posts" task gravity ignored reply pointers buried as
XML attributes. Structural prominence, no new instructions, same
session continuation.

### Changed

- **Inbound XML format** (`router/router.go FormatMessages`):
  `<reply-to id="X" sender="Y"/>` is now a sibling header rendered
  above its `<message>`, not an attribute and not an inline element.
  Self-closing when parent in session window; element body carries
  the excerpt when not. The `<message>` tag now also exposes its
  own `id`, matching `<reply-to>`'s `id` for symmetry. Retired
  `reply_to=` attribute on `<message>` and the inline
  `<reply_to sender="..." id="...">excerpt</reply_to>` element.
- **[`ant/CLAUDE.md`](https://github.com/kronael/arizuko/blob/v0.33.3/ant/CLAUDE.md) ## How messages arrive**: example rewritten to
  show the new shape. Notes the pointer as the user's intent signal.
- **[`specs/4/13-message-ids.md`](https://github.com/kronael/arizuko/blob/v0.33.3/specs/4/13-message-ids.md) ## Router XML** and
  **[`specs/1/N-memory-messages.md`](https://github.com/kronael/arizuko/blob/v0.33.3/specs/1/N-memory-messages.md)**: spec text + examples track
  the new shape.

## [v0.33.2] — 2026-05-02

> arizuko v0.33.2 — 2 May 2026
>
> • Public changelog page (`/pub/changelog/`) — back-broadcast from v0.33.1
> • Concept-page drift fixes — typed-JID migration numbers, voice platform table
> • Release broadcasts now fire on every version, not just skill-changing ones
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

Process release. Closes a gap where docs-only versions never
triggered the chat broadcast. Going forward, every CHANGELOG
version ships with a matching migration file — stub if no skill
changes — and the existing auto-migrate hook drives both skill
updates and announce in one mechanism. Spec
`specs/4/P-personas.md ## Versioning` rewritten to document this;
root [`CLAUDE.md`](https://github.com/kronael/arizuko/blob/v0.33.2/CLAUDE.md) "## Shipping changes" enforces it.

### Changed

- **Spec [`specs/4/P-personas.md`](https://github.com/kronael/arizuko/blob/v0.33.2/specs/4/P-personas.md) ## Versioning**: rewritten to
  require a migration file per release (file name
  `NNN-vX.Y.Z-summary.md`). Stub body fine for docs-only releases.
  Names the single trigger path:
  `gateway.checkMigrationVersion` → `/migrate` → broadcast.
- **Root [`CLAUDE.md`](https://github.com/kronael/arizuko/blob/v0.33.2/CLAUDE.md) ## Shipping changes**: step 2 spells out
  "every release, including docs-only".
- **[`ant/skills/self/migrations/CLAUDE.md`](https://github.com/kronael/arizuko/blob/v0.33.2/ant/skills/self/migrations/CLAUDE.md)**: naming convention
  `NNN-vX.Y.Z-summary.md`; explicit stub example for docs-only
  releases.

## [v0.33.1] — 2026-05-02

> arizuko v0.33.1 — 2 May 2026
>
> • Public changelog page at `/pub/changelog/` — dated, terse, in the chat-broadcast voice
> • Concept-page drift fixes — typed-JID migration numbers, voice platform table, routing example
> • Release-announce format documented in `CLAUDE.md` for authors
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

Docs-only release. Source ships with this tag; existing instances'
`/workspace/web/pub/` is agent-owned and updates only when the root
agent runs `/migrate`.

### Added

- **`/pub/changelog/index.html`** — public-facing release notes
  page in the same onepager voice as the concept pages. Reverse
  chrono, per-release block: H2 with version + date, one-paragraph
  context, 3–6 user-benefit bullets, link to the canonical
  CHANGELOG.md anchor on GitHub. Cross-linked from the root
  onepager's "go deeper" list.
- **Release-announce format spec** in root [`CLAUDE.md`](https://github.com/kronael/arizuko/blob/v0.33.1/CLAUDE.md) ("##
  Announcing"): each CHANGELOG entry's leading `>` blockquote is
  the chat broadcast verbatim — ≤ 9 lines, 3–6 bullets, user
  benefit before internal detail, no migration numbers / file
  paths / SHAs (those stay in `### Added/Fixed`). Mirrored as a
  one-line HTML-comment pointer at the top of [`CHANGELOG.md`](https://github.com/kronael/arizuko/blob/v0.33.1/CHANGELOG.md) and
  in [`ant/skills/migrate/SKILL.md`](https://github.com/kronael/arizuko/blob/v0.33.1/ant/skills/migrate/SKILL.md)'s broadcast example.

### Fixed

- **`concepts/jid.html`**: migration reference was `0038-typed-jids`
  (which is actually `message-turn-id`); corrected to
  `0042-typed-jids` + the `0043-typed-jids-tail` companion that
  picked up `routes.match room=`, `scheduled_tasks.chat_jid`, and
  `chat_reply_state.jid`.
- **`concepts/voice.html`**: platform-support table missing
  LinkedIn and X (Twitter) rows; both now listed as Unsupported
  (matches the structured `chanlib.Unsupported` returns).
- **`concepts/routing.html`**: pre-typed-JID example
  `chat_jid=telegram:12345` retired in favor of the kind-discriminated
  form `chat_jid=telegram:user/12345`.

## [v0.33.0] — 2026-05-02

> arizuko v0.33.0 — 2 May 2026
>
> • Voice replies (`send_voice`) — Telegram/WhatsApp PTT, Discord audio
> • Thread-scoped history (`get_thread` MCP)
> • External agents drive groups via `/slink/<token>/mcp`
> • OAuth account linking + collision UX (`/dash/profile`)
> • Typed JID routing (`telegram:group/*` instead of sign-bit guess)
>
> Full notes: github.com/kronael/arizuko/blob/main/CHANGELOG.md

### Added

- **`send_voice` MCP tool + TTS pipeline**: agent-controlled voice
  output. Gateway resolves the voice (arg > SOUL.md frontmatter >
  `TTS_VOICE` env), POSTs to the OpenAI-compatible
  `/v1/audio/speech` at `TTS_BASE_URL`, caches by
  `sha256(text+voice+model)` under `<data>/tts/`, and dispatches via
  the new `Channel.SendVoice` interface method. Telegram routes via
  `sendVoice` (push-to-talk, distinct from the music-attachment
  `sendAudio` used by `send_file`); WhatsApp via Baileys
  `audio + ptt:true`; Discord via inline audio attachment with
  `audio/ogg` ContentType. Mastodon, Bluesky, Reddit, LinkedIn,
  Email, X return structured Unsupported. New bundled `ttsd` daemon
  (thin OpenAI-compatible proxy with `/health`) defaults to a
  Kokoro-FastAPI backend at `http://kokoro:8880`; operators who
  prefer Piper/Coqui/OpenAI-cloud override `TTS_BACKEND_URL` and
  skip the bundled service. Config: `TTS_ENABLED`, `TTS_BASE_URL`,
  `TTS_VOICE`, `TTS_MODEL`, `TTS_TIMEOUT`. Spec
  [`specs/5/T-voice-synthesis.md`](https://github.com/kronael/arizuko/blob/v0.33.0/specs/5/T-voice-synthesis.md) is now shipped. Agent migration 088.
- **OAuth account linking + collision UX**: a new
  `auth_users.linked_to_sub` column collapses linked provider subs
  onto a canonical sub at JWT mint time (single resolve point in
  `auth.issueSession`). The OAuth callback fans out to seven cases
  — link-already / link-conflict / link-new / passive collision /
  etc. — and renders a small HTML page with two buttons (link to
  current, or log out and become the other) when the new sub
  doesn't fit silently. `/dash/profile` lists the user's linked
  subs and one "Link account" button per supported provider.
  Migration `0040-auth-users-linked-to-sub.sql`. Agent migration 086.
- **`get_thread` MCP tool**: scoped local-DB query keyed on
  (chat_jid, topic). Sits next to `inspect_messages` (whole chat,
  DB truth) and `fetch_history` (whole chat, platform truth);
  shares the new `store.MessagesByThread` helper with web chat's
  `MessagesByTopic`. Tier-gated like `inspect_messages` — non-root
  callers only see JIDs routed to their folder. Spec
  [`specs/5/C-message-mcp.md`](https://github.com/kronael/arizuko/blob/v0.33.0/specs/5/C-message-mcp.md) is now shipped. Agent migration 084.
- **slink MCP transport** at `POST /slink/<token>/mcp`. External
  agents can register a slink-token-bound URL as a remote MCP
  server in Claude Code (or any MCP client) and call three
  group-scoped tools: `send_message`, `steer`, `get_round`. The
  token is the auth — possessing it = group membership; no JWT,
  no bearer. Streamable HTTP, stateless, served via the same
  `mcp-go` library used by the existing per-instance `/mcp`.
  Shared `injectSlink` helper underneath `handleSlinkPost` and the
  MCP tools. Spec [`specs/5/J-sse.md`](https://github.com/kronael/arizuko/blob/v0.33.0/specs/5/J-sse.md) is now shipped. Agent
  migration 085.

### Changed

- **CHANGELOG entries open with a `>` blockquote summary** in plain
  user language (1-3 lines). `/migrate` skill step (e) now extracts
  ONLY the blockquote for the chat broadcast — the dev sections
  (`### Added/Changed/Fixed`) stay in the file but never reach
  end-users. Convention documented in agent migration 083.
  Backfilled v0.32.0, v0.32.1, v0.32.2.
- **`send_file` media-type dispatch audited per adapter**: telegram
  now also recognizes `.webm` (video), `.m4a`, `.flac` (audio).
  Discord sets per-extension `ContentType` so the rich-media bubble
  renders even when the upstream filename is ambiguous. Bluesky
  splits SendFile by extension — image extensions go through the
  PDS embed upload, non-images return Unsupported (PDS only accepts
  image blobs; agent should host the file elsewhere and send a link
  in post text). Whapd/twitd already dispatched correctly and were
  verified, no change. Mastodon/Reddit/LinkedIn/Email still
  `NoFileSender` — tracked in [`bugs.md`](https://github.com/kronael/arizuko/blob/v0.33.0/bugs.md).

### Fixed

- **Typed-JID migration tail (`0043-typed-jids-tail.sql`)**: `0042`
  rewrote JID-shaped values in `messages`, `chats`, `user_jids`,
  `grants`, `onboarding`, and the `chat_jid=`/`sender=` predicates
  in `routes.match` — but missed three columns that also hold JIDs:
  `routes.match` `room=` predicates, `scheduled_tasks.chat_jid`, and
  `chat_reply_state.jid`. After `0042` ran, every routed telegram
  chat became unrouted because `JidRoom("telegram:user/<id>")`
  returns `"user/<id>"` while the route still matched on the bare
  ID. The gateway then ran `InsertOnboarding` for each inbound, and
  `onbod` re-prompted operational chats with auth links. `0043`
  rewrites all three columns using the same kind-discriminator
  semantics as `0042` and is idempotent.
- **`IDLE_TIMEOUT` default raised to 60 minutes**
  ([`core/config.go`](https://github.com/kronael/arizuko/blob/v0.33.0/core/config.go)): the previous 30-minute default left short
  setups misreading a hand-edited `IDLE_TIMEOUT=60000` (60 ms) as
  60 seconds and killing containers mid-turn. Operators should
  strip the line from per-instance `.env` rather than carry stale
  values.
- **Agent silent on chat clarification requests** ([`ant/CLAUDE.md`](https://github.com/kronael/arizuko/blob/v0.33.0/ant/CLAUDE.md)):
  when the user asked a clarification-shaped question, the agent
  sometimes called the Claude Code SDK `AskUserQuestion` tool — an
  interactive prompt with no chat fallback — and produced no
  output. CLAUDE.md now explicitly bans `AskUserQuestion`; agents
  ask via `send_message` / `send_reply`. Agent migration 091.

## [v0.32.2] — 2026-04-30

> Cleaner URLs for the new HTTP API your agent now speaks. Plus a
> behind-the-scenes fix so docker rebuilds no longer briefly break
> agent spawning.

URL polish on the slink round-handle protocol shipped in v0.32.0.
The `/turn/` infix and `?steer=` query parameter both disappear;
the second URL segment after the token IS the round handle.

### Changed

- **Round-handle URLs**: drop `/turn/` infix and `?steer=` query
  parameter. The verb does the work — POST to the round URL means
  "extend this round" (steering), GET means "observe":
  ```
  GET  /slink/<token>/<id>            (was /slink/<token>/turn/<id>)
  GET  /slink/<token>/<id>/status     (was .../turn/<id>/status)
  GET  /slink/<token>/<id>/sse        (was .../turn/<id>/sse)
  POST /slink/<token>/<turn_id>       (was POST /slink/<token>?steer=<turn_id>)
  ```
  Cleaner REST shape, fewer special tokens to remember. Spec:
  [`specs/1/W-slink.md`](https://github.com/kronael/arizuko/blob/v0.32.2/specs/1/W-slink.md). Agent migration 082.
- `arizuko send` CLI URL builder + web docs at `/pub/slink/` and
  `/pub/slink/reference/` updated to the new shape.

## [v0.32.1] — 2026-04-30

> Quiet bugfix: agents in one world can no longer accidentally send
> to chats that belong to other worlds. You'll see fewer duplicate
> notifications during releases.

Closes the cross-world spam vector revealed by v0.32.0's release
broadcast: tier-1 world agents were sending to chats that route to
OTHER worlds' folders, producing the same release notice 2-4× per
chat. Outbound MCP now enforces JID-folder ownership; subtree
containment is the only rule.

### Fixed

- **Outbound MCP authorization**: `send`, `send_file`, `reply`,
  `post`, `like`, `dislike`, `delete`, `edit`, `forward`, `quote`,
  `repost` resolve the JID's owning folder via the `routes` table
  (`store.DefaultFolderForJID`) and check subtree containment via
  `auth.Authorize`. Caller folder must equal target folder or be a
  proper ancestor (target == X or target under X/). No tier bypass —
  even the instance root cannot direct-send to a JID that routes to
  a different world. Inter-world communication uses `delegate_group`
  / `escalate_group`. Unrouted JIDs are denied for every caller.
  Spec: [`specs/4/11-auth.md`](https://github.com/kronael/arizuko/blob/v0.32.1/specs/4/11-auth.md) "Outbound JID authorization." Agent
  migration 081.

## [v0.32.0] — 2026-04-30

> You can now poke your agent over a simple HTTP URL — drop a
> message, watch the reply. Useful for cron jobs, web pages, and
> scripts that need to talk to the agent without a full chat client.
> See [/pub/concepts/slink.html](/pub/concepts/slink.html).

Slink becomes the universal "drop a message, observe the round"
surface. Each agent run is exposed as a first-class object with a
stable handle (`turn_id`), pageable assistant frames, an SSE stream
that closes cleanly on round_done, and steering for chained
follow-ups. New `arizuko send` CLI for server-side use; full public
docs at `/pub/concepts/slink.html`. Rolls up the v0.31.1 follow-on
fixes (crackbox DNS alias, davd healthcheck, migration 079).

### Added

- **Slink round-handle protocol** ([`specs/1/W-slink.md`](https://github.com/kronael/arizuko/blob/v0.32.0/specs/1/W-slink.md)). Each agent
  run is exposed as a first-class object keyed by `turn_id` (= the
  inbound message id). Default `POST /slink/<token>` returns
  `{user, turn_id, status:pending}` synchronously and the round can
  be observed via:
  - `GET /slink/<token>/turn/<id>` — snapshot (status + frames)
  - `GET /slink/<token>/turn/<id>?after=<msg_id>` — cursor paging
  - `GET /slink/<token>/turn/<id>/status` — cheap status check
  - `GET /slink/<token>/turn/<id>/sse` — live stream + `round_done`
    Round_done arrives as an SSE event after `submit_turn`, then the
    stream closes. Cursor uses `messages.id` (same convention as
    `get_history`'s `before`).
- **Steering**: `POST /slink/<token>?steer=<turn_id>` injects a
  follow-up that lands on the in-flight round's topic. Per-folder
  queue serialization makes it the immediate next round; response
  carries `chained_from`. If the round has already finished, the
  steer becomes a fresh round (no `chained_from`).
- `messages.turn_id` (migration 0038) — gateway stamps every
  outbound assistant message with the inbound msg_id that triggered
  the run. Indexed; replaces time-window correlation.
- Gateway → webd `POST /v1/round_done` notification (channel-secret
  authed). Fires from `handleSubmitTurn` only when the round was on
  a `web:` chat. Enables the SSE terminal event.
- **`arizuko send <instance> <folder> "<msg>" [--wait | --stream | --steer <turn_id>]`** —
  operator CLI to inject messages from the server into any group via
  the slink round-handle protocol. Trivial wrapper; reads
  `slink_token` + `WEB_HOST` from instance state, posts, optionally
  polls or streams the round to stdout.
- Public web docs at `/pub/slink/` (landing) +
  `/pub/slink/reference/` (full protocol reference).
- Agent migration 080 documents the round-handle protocol for ants.
- Spec `specs/9/f-replaceability-research.md`: audit each shipped
  homegrown component (crackbox, future messaging-gateway,
  mcp-firewall, gated container orchestration) against off-the-shelf
  alternatives (squid, mitmproxy, envoy, NATS, Anthropic permission
  system). Bias toward replacement.

### Changed

- `core.Channel.Send(jid, text, replyTo, threadID, turnID)` —
  signature widened by one positional `turnID` so adapters can carry
  it through the wire. All three implementations
  (`HTTPChannel`, `LocalChannel`, `FakeChannel`) updated.
- `chanlib.SendRequest` body to webd's `/send` carries optional
  `turn_id`; webd handleSend stamps it on its outbound `core.Message`
  and includes it in the SSE assistant payload so subscribers can
  filter by turn.

### Fixed

- `container/network`: `docker network connect --alias crackbox`
  on per-folder networks. The `crackbox` short-name DNS only resolved
  on Docker Compose's default network; agent containers on per-folder
  networks hit DNS-fail on `HTTPS_PROXY=http://crackbox:3128` and
  hung 30 min until idle timeout. Fixes 1-2 minute reply latency
  observed on krons after v0.31.1.
- `davd`: wrap `sigoden/dufs` in alpine to add a `/health` probe.
  dufs ships distroless (no shell, no wget), so no healthcheck was
  possible. Multi-stage Dockerfile keeps the dufs binary, adds wget +
  ca-certificates + standard `HEALTHCHECK` probing root. Image:
  `arizuko-davd:latest`.

### Removed

- **Group state machinery**: `groups.state`,
  `groups.spawn_ttl_days`, and `groups.archive_closed_days` columns
  dropped (migration 0041). `core.Group.State` field removed.
  `timed.cleanupSpawns` daily loop and tar.gz archival removed.
  `webd /api/groups` `active` field dropped; `dashd /dash/groups`
  state badge dropped. Groups exist until explicitly removed; no
  closure-then-archive cycle. Agent migration 087.

### Typed JIDs

- **JID format**: kind discriminator in the first path segment
  (`telegram:user/<id>`, `telegram:group/<id>`,
  `discord:<guild>/<channel>`, `discord:dm/<channel>`,
  `mastodon:account/<id>`, `reddit:user/<name>`,
  `reddit:subreddit/<name>`, `email:thread/<id>`,
  `email:address/<addr>`, `bluesky:user/<percent-encoded-did>`,
  `linkedin:user/<urn>`, `linkedin:post/<urn>`). Whatsapp and twitter
  already conformed.
- `core.JID`, `core.ChatJID`, `core.UserJID` typed wire-form values
  with `database/sql` Scanner/Valuer + `encoding/json` marshalers
  (wire format stays a string).
- `core.MatchJID(pattern, value)` glob matcher; router uses it
  (`path.Match` — `*` doesn't cross `/`). `chat_jid=telegram:group/*`
  scopes to groups but not DMs.
- Mastodon drops the host segment (single-instance per arizuko
  deployment); re-add when multi-instance lands.
- Discord legacy rows without a stored guild*id migrate to
  `discord:*/<channel>`placeholder. New inbound from discd carries
  the real`discord:<guild>/<channel>`.
- Store migration `0042-typed-jids.sql` rewrites every JID-shaped
  value (messages, chats, user_jids, grants, onboarding, routes.match)
  to the new shape. Idempotent. Adapter inbound paths emit canonical
  forms; outbound accepts both legacy and typed during cutover.
  Agent migration 088.

## [v0.31.1] — 2026-04-30

Day-after polish + production-deploy fixes for crackbox. All three
instances (krons, sloth, marinade) now run the same image with
default-deny egress.

### Added

- `crackbox`: transparent-proxy listener on `:3127` (default-on,
  disable via `~/.crackboxrc`). Reads `SO_ORIGINAL_DST`, peeks
  SNI/Host header, runs the same allowlist as the forward path.
- `crackbox`: TOML config file lookup (`--config`,
  `$XDG_CONFIG_HOME/crackbox/crackbox.toml`, `~/.crackboxrc`,
  `/etc/crackbox.toml`). Precedence: flags > env > config > defaults.
- `pkg/match.Host`: bare `*` allowlist entry matches any host.
  Used by tier 0/1 spawns to route through the proxy for logging
  and future secret injection without name filtering.
- `Makefile::smoke INSTANCE=<name>` — post-deploy verification.
- Public web docs at `/pub/crackbox/` (landing) + `/pub/crackbox/reference/`
  (commands, config, threat model, library).

### Changed

- Egress is now controlled by the presence of `CRACKBOX_ADMIN_API`
  env. The `EGRESS_ISOLATION` boolean is gone — set the URL or
  don't. Operators can drop `EGRESS_ISOLATION=true` from their .env.
- Tier 0 (root) and tier 1 (world) bots route through crackbox with
  a `*` wildcard appended to their resolved allowlist. Strict
  filtering applies only to tier 2+ (buildings + rooms).
- [`compose/compose.go`](https://github.com/kronael/arizuko/blob/v0.31.1/compose/compose.go) now writes `EGRESS_NETWORK_PREFIX` and
  `EGRESS_CRACKBOX` into gated's env file explicitly. No more
  filesystem-path-derivation inside daemons.

### Fixed

- Path-derivation outage: [`core/config.go`](https://github.com/kronael/arizuko/blob/v0.31.1/core/config.go) no longer parses
  `filepath.Base(c.ProjectRoot)` to guess the network prefix.
  Inside a daemon container that yielded `home`; on krons the
  bug caused every `docker network connect` to fail and the
  retry loop replayed every inbound message forever. Compose
  generation owns the project name and writes it into env.
- Retry-loop bound: `gateway.processSenderBatch` advances the
  cursor past a failed batch instead of resetting to the prior
  cursor. A permanent failure no longer blocks the queue.
- Subnet-overlap retry: when `docker network create` reports
  "Pool overlaps with other one on this address space" (orphan
  network from a prior instance name), the allocator retries
  with the next /24 slot up to 8 attempts.
- `EgressCrackbox` was reading `CRACKBOX_CONTAINER` env while
  compose wrote `EGRESS_CRACKBOX`. Renamed to read the right
  one. New regression test pins every `EGRESS_*` env var to its
  config field.
- Admin auth: `CRACKBOX_ADMIN_SECRET` bearer token on `/v1/register`
  and `/v1/unregister` (read-only endpoints stay open). Empty
  secret keeps prior behavior + warns at startup.
- Registry persistence: optional `CRACKBOX_STATE_PATH` writes the
  registry to a JSON file atomically on every Set/Remove. Survives
  container restart.
- `/health` on the admin port now self-tests the proxy listener
  via `net.Dial`. Returns 503 `{"status":"proxy_down"}` if the
  proxy is dead — no more silent admin-green-but-proxy-broken.

### Wisdom

- "Identity is configured, never derived." [`CLAUDE.md`](https://github.com/kronael/arizuko/blob/v0.31.1/CLAUDE.md) and global
  `~/.claude/CLAUDE.md` updated. Don't `filepath.Base()` a runtime
  path to guess project / container / network names.
- "Components stay in single go.mod." Sibling tools live in arizuko's
  monorepo with one [`go.mod`](https://github.com/kronael/arizuko/blob/v0.31.1/go.mod); orthogonality is enforced by the
  import graph, not module separation.

## [v0.31.0] — 2026-04-29

Headline: **crackbox** ships as a sibling component with default-deny
network egress, per-folder Docker network isolation (east-west
containment), admin auth on mutating endpoints, on-disk registry
persistence, and a standalone `crackbox run --allow X -- <cmd>` CLI
for use on a developer laptop with no arizuko around. Replaces the
`egred/` prototype shipped earlier the same day. Specs 6/9 + 6/10 +
8/b shipped.

### Added (since v0.30.0 not already covered below)

- [`crackbox/pkg/admin`](https://github.com/kronael/arizuko/tree/v0.31.0/crackbox/pkg/admin): optional bearer-token auth on `/v1/register`
  and `/v1/unregister` (env `CRACKBOX_ADMIN_SECRET`). Read-only
  `/v1/state` and `/health` stay open. Empty secret keeps the prior
  behavior + warns at startup.
- [`crackbox/pkg/admin`](https://github.com/kronael/arizuko/tree/v0.31.0/crackbox/pkg/admin): optional registry persistence via JSON file
  (env `CRACKBOX_STATE_PATH`). Atomic `tmp + rename` per mutation;
  corrupt or missing file resets to empty with a warning. Survives
  container restart and `docker compose down/up`. Empty path keeps
  the prior RAM-only behavior.
- `crackbox/pkg/admin /health` performs a TCP self-test against the
  proxy listener and returns 503 `{status:"proxy_down"}` if the proxy
  port is dead. Catches the "admin green, proxy crashed" silent fail.

### Fixed (regressions from the same release cycle)

- [`core/config.go`](https://github.com/kronael/arizuko/blob/v0.31.0/core/config.go): dropped the auto-derive of egress network prefix /
  crackbox container name from `filepath.Base(c.ProjectRoot)`. Inside
  a daemon container, ProjectRoot is `/srv/app/home`, so derivation
  returned `home` instead of the host's `arizuko_<flavor>`. Compose
  generation (which knows the project name) now writes
  `EGRESS_NETWORK_PREFIX` and `EGRESS_CRACKBOX` into gated's env file
  explicitly. Daemons read env, never parse paths.
- `gateway`: bound the failure-retry loop. `processSenderBatch` on
  failure now advances the cursor past the failed batch; previously it
  reset to the prior cursor, replaying the same broken spawn forever
  whenever any permanent error (e.g. egress register against a
  missing crackbox container) hit.
- [`container/network.go`](https://github.com/kronael/arizuko/blob/v0.31.0/container/network.go): when `docker network create` returns "Pool
  overlaps with other one on this address space" (orphan from a prior
  instance name on the same /24), the allocator now retries with the
  next slot up to 8 times instead of looping forever.

### Changed

- `container`: per-folder egress network isolation. Each agent's folder
  now gets its own internal Docker network (`<prefix>_<sanitized-folder>`)
  carved as a /24 inside `EGRESS_SUBNET` (default `10.99.0.0/16` -> 256
  /24 slots). Crackbox is the sole shared container, attached to every
  folder network at agent-spawn time via `docker network connect`.
  East-west compromise containment: a hijacked agent in folder A can no
  longer ARP/scan agents in folder B — only crackbox is reachable.
  Networks persist for the instance lifetime; operators can
  `docker network rm <name>` to reclaim slots. New env: `EGRESS_ISOLATION`
  (master switch, replaces the old `EGRESS_NETWORK=<name>` enable
  signal), `EGRESS_NETWORK_PREFIX` (defaults to `<app>_<flavor>`),
  `CRACKBOX_CONTAINER` (defaults to `<app>_crackbox_<flavor>`).
  `EgressConfig.Network`/`Subnet`/`Enabled()` replaced with
  `Enabled bool`/`NetworkPrefix`/`CrackboxContainer`/`ParentSubnet`.
  Compose no longer declares an `agents` network — folder networks are
  runtime-managed by gated.
- `egred/` → `crackbox/` (specs 6/9 + 6/10): the network-isolation
  proxy moves to a sibling component (per [`specs/9/b-orthogonal-components.md`](https://github.com/kronael/arizuko/blob/v0.31.0/specs/9/b-orthogonal-components.md))
  with its own CLI, `pkg/proxy`, `pkg/match`, `pkg/admin`, `pkg/run`,
  `pkg/client` layout. No semantic change — daemon-mode wire shape
  (admin API at `:3129`, proxy at `:3128`) stays identical. Adds
  `crackbox run --allow X -- <cmd>` for standalone single-shot use
  on a developer laptop. Image renamed `arizuko-egred` → `crackbox`.
  Container env now points at `http://crackbox:3128`. arizuko's
  [`container/egress.go`](https://github.com/kronael/arizuko/blob/v0.31.0/container/egress.go) switches to `crackbox.Client`.

### Added

- `egred`: new daemon — forward HTTP/HTTPS proxy with per-folder
  allowlist for agent containers. Listens on `:3128` for proxy
  traffic (HTTP forward + CONNECT tunnel for HTTPS) and `:3129`
  for register/unregister HTTP API. Allowlist matched by hostname
  on the per-source-IP map. No MITM, no TLS termination. Allowlist
  core (`isAllowed`, `looksLikeDomain`, `looksLikeIP`) ported from
  `crackbox/internal/vm/{proxy,netfilter}.go` including test
  fixtures. (A transparent / iptables REDIRECT design was prototyped
  first and rejected: Docker user-defined bridges put the host on
  the gateway IP, not a container, so egred could not intercept
  packets.)
- `ant`: `proxy-shim.js` — tiny `NODE_OPTIONS=--require` shim that
  wires Node's built-in fetch (undici) to honor `HTTPS_PROXY`. Auto-
  loaded when egress isolation is on. curl/wget/pip/go/npm honor
  the env vars natively.
- `store`: `network_rules` table — per-folder domain/IP allowlist.
  `AddNetworkRule` / `RemoveNetworkRule` / `ListNetworkRules` /
  `AllNetworkRules` / `ResolveAllowlist(folder)` (folder-walk + dedupe).
  Default seed: `anthropic.com`, `api.anthropic.com`. Migration 0037.
- `container`: optional egress isolation via `EgressConfig`. When
  `EGRESS_NETWORK` + `EGRED_API` are set, agent containers spawn on
  the named Docker network and gated registers their IP with egred.
  Allowlist resolved per-folder via `store.ResolveAllowlist`.
- `compose`: emits `egred` service block + `agents` internal network
  when `EGRESS_ISOLATION=true`. CAP_NET_ADMIN granted to egred only.
- `arizuko network <instance> allow|deny|list|resolve` — CLI for
  managing per-folder allowlist rules.

### Fixed

- `queue`: serialize concurrent runs by group folder. Two JIDs that route
  to the same folder (e.g. `telegram:...` from `recoverPendingMessages`
  and `local:atlas` from `checkMigrationVersion` at startup) no longer
  spawn parallel containers. The second JID parks on the waiting list
  and resumes after the first finishes. Eliminates duplicated agent log
  lines (auto-migrate, session init, message turns) at deploy time.

## [v0.30.0] — 2026-04-28

### Added

- `store`: `secrets` table — AES-GCM encrypted folder/user-scoped k=v
  store keyed off `sha256(AUTH_SECRET)`. `SetSecret` / `GetSecret` /
  `ListSecrets` / `DeleteSecret` + `FolderSecretsResolved(folder)` for
  parent-walk last-wins resolution + `UserSecrets(sub)` overlay.
  Migration 0034.
- `container`: folder + user secrets resolved at agent spawn and injected
  into env (both SDK process and MCP server children). Single-user chats
  (`chats.is_group=0`) get `UserSecrets(UserSubByJID(jid))` overlaid;
  group chats get folder-scope only. `gated` opens store via
  `OpenWithSecret(AuthSecret)`; empty `AUTH_SECRET` no-ops gracefully.
- `proxyd`: WebDAV write-block + logs read-only middleware. Writes to
  `.env`, `*.pem`, any `.git` segment → 403; non-read methods on
  `<group>/logs/**` → 403. Reads pass through.
- `webdav`: default-on for new instances (`WEBDAV_ENABLED=true` in
  generated compose). Existing instances pick up on next compose regen.
  Per-group dufs container at `/dav/<group>/`. Concepts page at
  `/pub/concepts/webdav.html`.
- `arizuko chat`: interactive Claude Code session bound to root MCP
  socket. Local-operator only — socket access == root.
- `invites` rewrite (phase B of specs/8/35 tenant self-service):
  token-issuance vs realized-grant separation, atomic `ConsumeInvite`,
  `target_glob` replaces folder so a single token grants a path
  subtree. New CLI `arizuko invite <inst> create|list|revoke`,
  `invite_create` MCP tool (tier 0/1, target inside own world),
  `GET /invite/<token>`. Migration 0032 atomically rewrites the old
  `invitations` table; agent migration 076.
- `chats.is_group` column + per-adapter classification (Discord DM,
  Telegram negative chat.id, Mastodon visibility, Reddit modmail,
  etc.). Predicate `core.Chat.IsSingleUser()` gates user-scope
  secret injection at spawn. Migration 0033.
- `linkd`: LinkedIn adapter (OAuth2, poll + publish, chanlib-based).
  Native `post` (UGC, gated by `LINKEDIN_AUTO_PUBLISH`), `like`,
  `reply` (comments), `repost` (reshare), `delete`. Default port `:9010`.
- `fetch_history` MCP tool — channel-first history fetch with local-DB
  fallback. Native impls on `discd` (Discord messages before-cursor),
  `bskyd` (getAuthorFeed), `reditd` (subreddit `new.json`), `mastd`
  (notifications by account), `linkd` (UGC comments), `emaid` (IMAP
  SEARCH). `teled` and `whapd` return honest unsupported.
- `gateway`: ship 4+1 partial spec gaps —
  - `escalate_group` parent reply now routes back to the child chat
  - `dashd`: `PUT/DELETE /dash/memory/<folder>/<rel>` with path allowlist
  - `gateway`: `/status` auto-reply; `/approve`/`/reject` stubs
  - `container`/`ipc`: `work.md` + `get_work`/`set_work` MCP tools
  - `ipc`: `list_sidecars` + `configure_sidecar`
- `gateway`: mute mode — `SEND_DISABLED_GROUPS` now records outbound to
  `messages` table (visible in dashd / inspect_messages) while skipping
  the platform send. Previously short-circuited before `PutMessage`.
- `auth`: shared identity-sig middleware (`auth.RequireSigned` strict,
  `auth.StripUnsigned` lenient). Replaces duplicated `webd` /
  `onbod` middlewares; same crypto, same header-strip on failure.

### Changed

- `grants`: tier 3+ now derives `[send_reply, send_file]` (file send
  was missing on leaf rooms — agents reported "no file-sending tool
  available" because the tool was absent from MCP surface).
- `reditd`: default poll interval 30s → 5min (configurable via
  `REDDIT_POLL_INTERVAL`); `pollStaleAfter` 3min → 15min to match.
- `router`: glob semantics tightened — `key=*` now requires non-empty
  value, `key=` requires empty, exact/glob/omit unchanged. Operators
  get a clean three-state semantic (Go's `path.Match("*", "")` was
  matching empty).
- `twitd`: JID prefix `x:` → `twitter:` for naming convention parity
  with all other adapters (full platform name).
- `ant`: persona is opt-in. Removed "read SOUL.md, embody its persona"
  from session preamble; `/soul` skill remains for explicit invocation.
  New baseline `Rigor` section in [`ant/CLAUDE.md`](https://github.com/kronael/arizuko/blob/v0.30.0/ant/CLAUDE.md) — cite sources, verify
  numbers, refuse fabrication. Agent migrations 067, 068.
- `ant`: skill `/facts` renamed to `/find`. Agent migration 069.
- `ant`: `@anthropic-ai/claude-agent-sdk` auto-updates to `@latest` on
  every image build (was pinned in `package-lock.json` while the CLI
  was already auto-updating).

### Fixed

- `onbod`: replay-safe onboard link. Token presentation is now
  idempotent (SELECT only); single-shot consume happens at user_sub
  binding in `handleDashboard`. Previously a user clicking the link,
  bouncing through OAuth, and returning would hit "Invalid Link"
  because the token was consumed on first click without binding.
- `onbod`: rows stuck at `status=token_used` + `user_sub IS NULL` after
  30-min cool-down are reset to `awaiting_message` so the user gets a
  fresh link via the original channel. Pairs with the replay fix.
- `chanlib`: adapter re-registers on 401 from `/v1/messages` and retries
  once. When `gated` auto-deregisters a stale channel, the adapter's
  per-channel token becomes invalid; previously delivery looped on 401
  forever (krons logged ~40/min for hours). `RouterClient` now caches
  Register params and re-issues on 401.
- `proxyd`: vhost bare-root preserves trailing slash. `GET /` on a
  custom vhost (e.g. `lore.krons.cx`) was rewritten to `/<world>` (no
  trailing slash) — static upstreams serve `index.html` only at
  `/<world>/`, so bare host returned wrong content.
- `compose`: dufs entrypoint already runs `/bin/dufs`; dropped redundant
  `'dufs'` arg that caused exit 2 → restart loop on `sigoden/dufs:latest`.
- `onbod`: verifies `X-User-Sub` HMAC signature; strips spoofed identity
  headers if `X-User-Sig` invalid. Closes the trust hole flagged by
  TODOs at `handleOnboard` / `handleOnboardPost`.

### Removed

- `container` / `ipc`: per-group MCP sidecar subsystem (unused).

### Added

- Cross-channel identity (spec 5/9). New `identities` /
  `identity_claims` / `identity_codes` tables (migration 0035) link
  multiple platform sender subs to a canonical user. New endpoint
  `POST /auth/link-code` mints a 10-minute, single-shot
  `link-XXXXXXXXXXXX` code; the gateway intercepts inbound messages
  whose body is a bare code and binds the sender sub to the issuer's
  identity (transport-layer auth — never burns an agent turn). New
  read-only MCP tool `inspect_identity(sub)` returns
  `{identity:{id,name,created_at}, subs:[...]}` so agents can
  recognize the same user across channels. Advisory only — agents
  query, never enforce. New CLI: `arizuko identity list | link <sub>
[--name N] [--id ID] | unlink <sub>`. Agent migration 077.
- `submit_turn` JSON-RPC method on the gated MCP socket: agent
  delivers per-turn results (`turn_id`, `session_id`, `status`,
  `result`) over the existing unix socket. Hidden from `tools/list`;
  registered as a raw method handler so the LLM never sees it.
  Idempotent on `(folder, turn_id)` via the new `turn_results`
  table (migration 0036). Replaces the stdout-marker delivery path —
  a single channel for ant→gated where there used to be two. Agent
  migration 078.

### Removed (submit_turn cutover)

- `---ARIZUKO_OUTPUT_START---` / `---ARIZUKO_OUTPUT_END---` stdout
  markers. The marker scanner in [`container/runner.go`](https://github.com/kronael/arizuko/blob/v0.30.0/container/runner.go) is gone:
  `Run` now spawns and waits for exit, no stdout parsing. Heartbeat
  messages are gone (the marker scanner that needed them is gone).
  `OnOutput` field on `container.Input` is removed; per-turn delivery
  arrives through `submit_turn` instead.

- `twitd`: X / Twitter adapter via browser emulation
  (`agent-twitter-client@0.0.18`, the ai16z fork of
  `@the-convocation/twitter-scraper`). No official Twitter API.
  Bun + TypeScript daemon mirroring `whapd`'s shape. JID prefix `twitter:`
  with `home`, `tweet/<id>`, `dm/<id>`, `user/<handle>` surfaces.
  Native verbs: `send` (DM), `post`, `reply`, `repost`, `quote`,
  `like`, `delete`, `send_file`. Hint-only: `forward`, `dislike`,
  `edit`. Auth via 3 paths in priority order: cookie file
  (`$TWITTER_AUTH_DIR/cookies.json`), username/password env vars,
  `--pair` CLI. Cookies rotate atomically to `cookies.json.bak`.
  Polling loop drains mentions on `TWITTER_POLL_INTERVAL` (default
  90s); cursors persist in `cursors.json`. Risks documented in
  [`twitd/README.md`](https://github.com/kronael/arizuko/blob/v0.30.0/twitd/README.md): account suspensions, library churn, 2FA
  challenges, web-side rate limits.

### Changed

- `dislike` outbound is no longer native on `discd`, `teled`, `whapd` —
  emoji reactions are mechanically `like(emoji=...)`. Those adapters now
  return `*UnsupportedError` whose hint redirects to
  `like(target_id=..., emoji="👎")`. Native `dislike` stays on `reditd`
  (Reddit has a true downvote primitive). Inbound emoji classification
  is unchanged. Agent migration 075.

### Added

- `like` / `dislike` are now native on `reditd` (POST /api/vote dir=±1),
  `teled` (Bot API setMessageReaction), and `whapd` (Baileys reactions).
  Previously hint-only on these adapters; now real platform calls.
- Inbound emoji-reaction events emit synthetic `like` / `dislike` verbs
  on `discd` (MessageReactionAdd), `teled` (message_reaction updates,
  Bot API 6.4+), and `whapd` (`messages.reaction` Baileys event). The
  raw emoji is carried on `InboundMsg.Reaction`.
- `chanlib.ClassifyEmoji(emoji)` shared classifier — small explicit
  negative set; everything else (including unknown) → `like`.
- `teled` long-poll loop replaced with a custom `getUpdates` caller
  (allowed_updates includes `message_reaction`) since
  matterbridge/telegram-bot-api v6.5.0 doesn't model the type.

### Changed

- Social-event verb and MCP tool renamed `react` → `like`. Downvote
  counterpart for reddit (future) will be `dislike`.
- Verb taxonomy: MCP tools `send_message` → `send`, `send_reply` →
  `reply` (hard cutover, no aliases). Stored grant rules rewritten by
  migration `0031-grant-renames.sql`. Agent migration 073.

### Added

- Five new MCP tools end-to-end: `forward`, `quote`, `repost`,
  `dislike`, `edit`. Native implementations: forward (Telegram,
  WhatsApp), quote (Bluesky), repost (Mastodon, Bluesky), dislike
  (Discord), edit (Discord, Mastodon, Telegram, WhatsApp). Adapters
  without native primitives return a structured `*UnsupportedError`
  with a per-(tool, platform) hint pointing at a concrete alternative,
  so the agent learns instead of dead-ending.
- `chanlib.UnsupportedError{Tool, Platform, Hint}` — typed unsupported
  error. `errors.Is(err, chanlib.ErrUnsupported)` chains so existing
  call sites are unaffected. Adapter HTTP 501 carries the hint as JSON
  body; chanreg decodes; ipc renders as `unsupported: <tool> on
<platform>\nhint: <alt>` in the tool result.
- `grants`: `platformChatActions` (`forward`) split from
  `platformFeedActions` (`post`, `quote`, `repost`, `like`, `dislike`,
  `delete`, `edit`). Tier 3+ default gains `edit` so leaf rooms can
  correct their own messages: `{reply, send_file, like, edit}`.

### Added

- `ipc`: `post` / `like` / `delete` MCP tools — wire adapter-level
  implementations to the agent MCP surface. Platform-scoped grants derived
  per tier; `like` available at tier 3 (reply-adjacent).
- `chanlib`: channel-level liveness. Adapter `/health` now flips 503
  `{status:"stale"}` when no inbound message has been successfully
  delivered to the router within the staleness threshold (5m realtime,
  10m email), catching "connected but not flowing" breakages (e.g.
  whapd Baileys socket open but messages.upsert silent). Response
  includes `last_inbound_at` (unix seconds) and `stale_seconds` when
  stale. Order: disconnected > stale > ok.
- `ipc`: read-only `inspect_*` MCP family — `inspect_routing`,
  `inspect_tasks`, `inspect_session`. Tier 0 sees all instances, tier
  ≥1 scoped to own folder subtree. Replaces ad-hoc `Bash sqlite3 …`
  introspection. `inspect_logs`/`inspect_health` deferred — need
  journal/docker-socket the agent container doesn't have.
  See `specs/8/33-inspect-tools.md`.

### Changed

- `gateway`: inline `<autocalls>` block replaces `<clock/>` at the top
  of every prompt. Resolves `now`, `instance`, `folder`, `tier`,
  `session` at prompt-build time. Zero-arg read-only facts now cost one
  line each instead of paying per-turn MCP schema. `router.ClockXml`
  deleted. Registry is a flat slice in [`gateway/autocalls.go`](https://github.com/kronael/arizuko/blob/v0.30.0/gateway/autocalls.go); empty
  eval output skips the line. See [`specs/5/4-autocalls.md`](https://github.com/kronael/arizuko/blob/v0.30.0/specs/5/4-autocalls.md) and
  [`EXTENDING.md`](https://github.com/kronael/arizuko/blob/v0.30.0/EXTENDING.md) "Adding an autocall".

### Fixed

- `chanlib`: adapter `/health` now requires platform-connected, not
  just process-up. `NewAdapterMux` takes a required `isConnected
func() bool`; `/health` returns 503 `{status:"disconnected"}` when
  the platform link is down (whapd showing QR, mastd stream dropped,
  …). Docker `HEALTHCHECK` flips the container `(unhealthy)`
  automatically. All Go adapters + whapd updated.
- `grants`: tier-1 now hardcodes `send_message`/`send_file`/`send_reply`.
  Production routes store `room=X` without a `platform=` key, so
  `platformRules` returned empty and tier-1 agents had no send rules.
  Tier-2 got the same fix on the same day.
- `compact-memories` skill: recognizes XML-wrapped telegram messages
  (`<messages><message ...>`) as real user activity. Previous heuristic
  discarded them along with tool-result turns, producing false "no
  user activity" summaries.
- `gateway`: `errored` is now message-level, not chat-level. Previously
  a single crash set `chats.errored=1`, silencing the whole chat until
  a manual sqlite clear. Now `store.MarkMessagesErrored` tags the
  failing batch (`messages.errored=1`); the rows are re-fed to the
  agent next poll with `errored="true"` in the prompt so it can try
  differently. After 3 consecutive chat-level failures the circuit
  breaker (`gateway.onCircuitBreakerOpen`) calls
  `store.DeleteErroredMessages` + resets the session — no permanent
  quarantine. `chats.errored` column dropped (migration 0030).

### Testing

- Per-daemon integration tests landed for all daemons (gated, container,
  timed, onbod, dashd, webd, proxyd, teled, discd, mastd, bskyd, reditd,
  emaid, linkd, whapd) plus MCP socket round-trip.
- New [`tests/testutils`](https://github.com/kronael/arizuko/tree/v0.30.0/tests/testutils) package with `FakeChannel`, `FakePlatform`,
  `NewInstance` helpers.
- `container.Runner` interface extracted for test injection; `run_test.go`
  covers docker arg assembly and marker parsing.
- [`gateway/integration_test.go`](https://github.com/kronael/arizuko/blob/v0.30.0/gateway/integration_test.go) exercises poll loop + runner contract.
- `emaid`: SMTP send happy-path via injectable sender.
- `whapd`: vitest integration test for send handler.

### Changed

- **chanlib**: absorbed cross-package primitives. Single `URLCache` (12-hex
  LRU, cap 4096) replaces three divergent private `fileCache` impls in
  discd/mastd/reditd. `CopyDirNoSymlinks`+`CopyFile` (fsutil) replace
  duplicated copies in container + gateway (io.Copy path wins). `EnvInt`,
  `EnvDur` join existing `EnvOr`; core no longer carries its own copies.
  `ShortHash` replaces identical 4-byte sha256 log tags in onbod + webd.
- **mastd/reditd**: deduped message conversion. mastd `handleNotification`
  now calls `notificationToMsg`; reditd extracted `thingToMsg` shared by
  `handleThing` (poll) and `FetchHistory` (backfill). ~75 lines removed.
- **bskyd**: dropped no-op `oldestInPage` branch in `FetchHistory`; fixed
  staticcheck lints (numeric 401 → `http.StatusUnauthorized`,
  `t.Sub(time.Now())` → `time.Until`).

### Removed

- **store**: `ConsumeInvitation` (dead — onbod has its own atomic consume).
- **webd**: unused `authSecret` + `trustedProxies` config fields.

### Fixed

- **onbod**: `genToken` silently discarded `crypto/rand` errors; now panics
  on RNG failure (matches `core.GenSlinkToken`). A zero-entropy token
  would be a guessable credential.

## [v0.29.4] — 2026-04-19

### Changed

- **ipc**: replace the (disabled) token preamble with kernel-attested
  `SO_PEERCRED` on every MCP connection. `ServeMCP` takes an
  `expectedUID int` parameter (1000 = ant image's `node` user in prod,
  host uid when `--user` override fires in dev) and rejects any peer
  whose kernel-reported uid doesn't match. No client changes needed —
  standard MCP, unchanged socat bridge. Removed dead code:
  `GenerateRuntimeToken`, `verifyToken`, `McpToken` field,
  `ARIZUKO_MCP_TOKEN` env stamp. Security boundary remains per-group
  mount isolation (`buildMounts` bind-mounts only the group's own
  `ipcDir` → `/workspace/ipc`, validated by `folders.IpcPath`);
  peer-uid check is a cheap sanity gate, not the boundary.

## [v0.29.3] — 2026-04-19

### Fixed

- **ipc**: MCP token preamble enforcement disabled. Ant's socat bridge
  (`/ant/src/index.ts`, settings.json mcpServers.arizuko) connects to
  the unix socket and sends MCP JSON-RPC directly — it never wrote the
  `{"token":"<hex>"}\n` preamble that `ipc.ServeMCP` required, so every
  MCP connection was rejected and every `get_history`/`get_facts`/any
  gateway tool failed silently. Symptom: agents replied "nemám záznam"
  / "no context" because `get_history` was unreachable. Fix: pass empty
  token to `ServeMCP`; socket is already 0660 + chowned to container
  uid, filesystem perms are the real isolation boundary.

## [v0.29.2] — 2026-04-17

### Added

- **webd/mcp**: single JWT-gated MCP streamable-HTTP endpoint at `/mcp`.
  One endpoint per instance — the authed user can reach any folder in
  their `user_groups` ACL via `folder` arguments on each tool. Three
  tools: `list_groups` (filtered by grants), `send_message` (stamps
  authed sub/name), `get_history` (topic-scoped). No anonymous MCP.
- **webd/slink**: `POST /slink/<token>` with `Accept: text/event-stream`
  holds the connection open and streams user bubble + subsequent
  assistant responses on the same (folder, topic). Callers can now
  submit and receive on one request instead of POST + separate
  `/slink/stream` SSE.
- **webd/slink**: REST variant — `POST /slink/<token>` with
  `Accept: application/json` returns `{user: {...}}`. Add `?wait=<sec>`
  (1-120) to block until the first assistant reply, returning
  `{user, assistant}`. Enables scriptable curl-style usage without SSE
  plumbing.
- **container**: new env vars for bot identity — `ARIZUKO_GROUP_FOLDER`,
  `ARIZUKO_GROUP_NAME`, `ARIZUKO_GROUP_PARENT`, `ARIZUKO_WORLD` (tier-1
  top-level folder), `ARIZUKO_TIER` (0 root, 1 world, 2 building,
  3+ room). Hello/howto skills use these for in-persona greetings.
- **ant/skills/soul**: user-initiated `/soul` brainstorming skill that
  writes `~/SOUL.md`. Hello + howto read SOUL.md when present and
  inject tagline + persona into output.

### Changed

- **auth/store**: operator is implicit — emergent from grants, not a
  nil-sentinel. `store.UserGroups` now returns plain `[]string`
  (previously `*[]string` with nil = operator). `Claims.Groups` and
  `setUserHeaders` follow suit: always a slice, `**` inside it is the
  only operator signal. `auth.MatchGroups` handles `**` uniformly, so
  downstream gates (davRoute, webd.requireFolder) no longer need a
  "missing header = operator" special case. Less indirection, one
  code path.
- **webd/hub**: `serveSSE` flushes headers immediately on connect so
  plain net/http clients return from `Do` without waiting for the
  first event. Logging middleware's `statusWriter` now passes through
  `http.Flusher`.
- **compose/daemons**: unified internal listen port on `:8080` for
  every daemon (gated, webd, dashd, onbod, proxyd, vited). Host-side
  publish ports (`API_PORT`, `WEB_PORT`, `DASH_PORT`, `DAV_PORT`) map
  to container `:8080`. Peer URLs (`WEBD_URL`, `ROUTER_URL`,
  `DASH_ADDR`, `WEBD_ADDR`, `VITE_ADDR`) default in code to
  `http://<service>:8080` — compose no longer sets them. `proxyd`
  now reads `PROXYD_LISTEN` (default `:8080`) instead of `WEB_PORT`
  for its container-internal listen.
- **compose/env**: every arizuko daemon gets `env_file: ['.env']`.
  Shared config and secrets flow implicitly from the instance `.env`;
  per-service `environment:` blocks now hold only compose-side
  overrides (container paths, `TIMEZONE` transform, `API_PORT=8080`
  pin, feature-gated `DAV_ADDR`/`ONBOD_ADDR`). Eliminates the
  per-service env whitelists. Adapter TOMLs also pick this up.
- **template/services**: adapter TOMLs use literal
  `ROUTER_URL = "http://gated:8080"` — `${API_PORT}` interpolation is
  no longer correct since gated's container-internal port is fixed.
  Deployments with customized services/_.toml must be updated
  manually (e.g. `sed -i 's|:${API_PORT}|:8080|' services/_.toml`).

### Fixed

- **auth/proxyd**: new OAuth users with no groups now land on `/onboard`
  instead of `/`; unauthenticated requests to deep links (`/chat/X`,
  `/dash/Y`) preserve the original path through login via `auth_return`
  cookie (10-min TTL).
- **healthchecks**: unified all daemons on internal `:8080/health`.
  `dashd` compose now pins internal `DASH_PORT=8080` (host publish still
  uses `.env`); `timed` now runs a small HTTP server exposing `/health`
  (db.Ping); `onbod` registers `/health`; `vited` probes `/@vite/client`
  (Vite has no `/health`); `whapd` Dockerfile healthcheck moved from
  `:9002` to `:8080`; adapter service TOMLs (`teled`, `discd`, `mastd`,
  `bskyd`, `reditd`, `whapd`) set `LISTEN_ADDR=:8080`. Eliminates the
  mass of `(unhealthy)` containers from the port-unification migration.
- **webd (mobile)**: chat page now viewport-aware — `100dvh`, safe-area
  padding on footer, larger touch targets (44px send, 36px header
  buttons), 16px textarea font (prevents iOS zoom), `enterkeyhint=send`,
  hidden tagline <640px, bubble max-width 88% on phones.

### Ops

- **Makefile**: `make images` now runs `docker image prune -af` first
  to reclaim dangling layers (prevents disk-full on hosts with a ~100G
  root during successive agent-image rebuilds).
- **tests**: coverage expansion — `teled` →58.5%, `discd` →70.5%,
  `mastd` →69.5%, `bskyd` →84.2%, `timed` →72.1%, `dashd`, `onbod`.
  Integration tests drive inbound/outbound paths against in-process
  httptest mocks per platform.

## [v0.29.1] — 2026-04-16

### Changed

- **ant/resolve**: classification section headings (`## Classify`,
  `Continuation —`, `New task —`) are internal only — never emitted
  to the user. Fixes scaffolding leak observed on marinade Apr 16.
- **ant/compact-memories**: episodes now preserve user corrections
  verbatim rather than agent-drawn conclusions. Conclusions get
  redrawn fresh each recall; corrections don't.
- **ant/recall-memories**: weight corrections over conclusions.
  Never reuse a prior agent summary as a fact.
- **ant/migrate**: `~/.announced-version` is written BEFORE the
  broadcast loop, not after. Prevents a mid-fanout container restart
  from re-announcing the whole release. Also: fix broken
  `refresh_groups | jq .jid` (MCP tool returns folder, not jid) by
  looking up JIDs from the `routes` table.
- **ant/CLAUDE.md**: attachment rule — `[Document: …]` placeholder
  without `<attachment path=…>` tag means the file did NOT arrive.
  Do not claim you read it.

### Fixed

- **store.UserGroups**: correctness — only `**` marks operator (was
  checking `*`). Aligns with spec and CLAUDE.md.
- **onbod.userGroups**: same — drop `*` branch, align on `**`.

## [v0.29.0] — 2026-04-16

### Added

- **cli**: `arizuko group <instance> grant|ungrant|grants` — manage
  `user_groups` ACL rows from the host CLI instead of hand-editing
  SQLite. `grant <sub> <pattern>` is idempotent, `grants [<sub>]`
  prints an aligned table, `ungrant` reports zero rows cleanly.
  Migration `0026-user-groups-granted-at.sql` adds a nullable
  `granted_at` timestamp column.
- **auth**: `MatchGroups(allowed, folder)` helper for glob-matched ACL
  ([`auth/acl.go`](https://github.com/kronael/arizuko/blob/v0.29.0/auth/acl.go)). `**` matches anything; otherwise `path.Match`
  semantics. Shared by `onbod` route-creation guard and `proxyd.davRoute`.
- **onbod**: second-JID auto-link. When a user who already has a world
  messages from a new platform, the dashboard handler auto-routes the
  new JID into the existing folder and skips the username picker.
- **ant**: `/migrate` now broadcasts new releases — after migrations
  apply, root agent fans out the latest CHANGELOG entry to every
  registered group via `send_message`. Per-group `~/.announced-version`
  prevents re-broadcast. Manual fan-out until the automatic db_utils-based
  announcement path ([`specs/3/e-migration-announce.md`](https://github.com/kronael/arizuko/blob/v0.29.0/specs/3/e-migration-announce.md)) is implemented.

### Changed

- **proxyd**: `davRoute` uses `auth.MatchGroups` for folder
  authorization (was a dumb prefix check). Missing `X-User-Groups`
  header still means operator (unrestricted).
- **onbod**: `handleCreateWorld` gates route INSERTs behind
  `auth.MatchGroups` against the user's `user_groups` entries.
- **groupfolder**: `*` and `**` are now reserved folder names so they
  cannot collide with ACL glob patterns.
- **db_utils**: renamed from `dbmig/` to `db_utils/` (matches the
  `*_utils` convention). Unified schema ownership: `gated` (via `store/`)
  owns the shared DB schema; `timed` and `onbod` connect to the
  already-migrated DB and no longer carry their own migrations.
- **store**: now uses `db_utils.Run` instead of a duplicated inline
  migration runner; exposes `store.Migrate(db)` for tests that need a
  schema'd fixture.

### Removed

- **timed**: `timed/migrations/` (redundant — store creates the same
  tables) and the migration runner in [`timed/main.go`](https://github.com/kronael/arizuko/blob/v0.29.0/timed/main.go).
- **auth**: `auth/migrations/` (dead code — never loaded; tables live
  in store migrations).

### Fixed

- **queue**: remove duplicate error notification — gateway's
  `Failed: ...` message is now the single error surface. Queue-side
  `notifyError` was firing a second message for every failure.

## [v0.28.0] — 2026-04-15

### Added

- **auth**: ACL flip — no user_groups rows = no access, `*` = operator
- **onbod**: token-based web onboarding — chat sends auth link, user picks username on web dashboard
- **store**: user_jids table with unique JID constraint, migration 0024-0025

### Fixed

- **onbod**: XSS escaping on all user-controlled HTML output
- **onbod**: token consumed on first use (prevents replay attacks)
- **onbod**: JID uniqueness enforced (prevents hijacking)
- **ant**: bare-URL rule in output styles, dashboard vs docs clarification
- **ant**: 13 skills synced from host (aligned versions)

### Removed

- **onbod**: dead approve/reject chat flow, registerSelf, onboarding.channel column

## [v0.27.0] — 2026-04-15

### Added

- **webd**: web chat (slink) integrated into compose, auto-generate slink tokens
- **agent**: Python 3.14 via uv, uv/uvx instructions in CLAUDE.md and python skill
- **agent**: web routing table, auth flow, gateway commands in CLAUDE.md
- **skills**: web chat (slink) documentation in howto and web skills
- **proxyd**: unknown paths redirect to /pub/ prefix (public fallback)
- **eval**: checks 17-20 for skill seeding, dispatch discovery, consistency, resolve wiring
- **specs**: user-centric identity model (28), local CLI (29)

### Fixed

- **ant**: drain stale IPC nudges after query to prevent duplicate responses
- **ant**: only discard self-generated nudges, preserve gateway steers
- **ant**: progress nudge thresholds raised (200→500 msgs, 10→15 min)
- **ant**: prevent agents from self-creating or modifying SOUL.md without sign-off
- **proxyd**: /pub/\* always routes to vite (was broken when webd upstream set)
- **gateway**: replace groupForJid with per-message resolveGroup
- **gateway**: mark unrouted JIDs errored to stop drain loop
- **gateway**: skip unrouted JIDs in recoverPendingMessages
- **gateway**: filter silent refusal outputs (No response requested, etc)
- **gateway**: replace silent refusal regex with \<think\> block approach
- **skills**: compact-memories date-filters transcripts, globs all project dirs
- **skills**: web skill enforces /pub/ only, documents all proxyd routes
- **whapd**: Dockerfile COPY paths for repo-root build context

## [v0.26.1] — 2026-04-13

### Fixed

- **gateway: cursor advances once on delivery, not twice**: steer path
  records timestamps in `steeredTs` map; `advanceAgentCursor` merges
  `max(batch, steered)` into a single cursor write on container completion
- **gateway: auto-migrate message starts with /migrate**: ensures the
  `/migrate` skill dispatches correctly instead of being treated as plain text
- **ant: silent means silent**: agents produce no output when declining
  to respond, preventing empty reply messages
- **container: WEB_PREFIX uses full folder path**: `pub/<world>/<child>`
  matching the actual web route hierarchy
- **store: PendingChatJIDs SQL**: replaced brute-force 7-platform recovery
  loop with single SQL query (-180 lines)
- **hello skill**: rewritten to lead with use cases, not mechanics

## [v0.26.0] — 2026-04-13

### Added

- **auto-migrate on startup**: gateway checks agent MIGRATION_VERSION on
  boot, injects `/migrate` system message to outdated root groups
- **`/resolve` skill**: gateway-nudged task classification, context recall,
  and skill dispatch on every prompt (replaces /dispatch which had 0%
  compliance). Migration 054 cleans stale dispatch refs
- **`/root` gateway command**: delegates messages to instance root group
  with grants-based auth (tier <= 1)
- **migration 055 — bookkeeping cron tasks**: seeds the 5 compact-memories
  scheduled tasks for groups missing them
- **mcpc in agent image**: `@apify/mcpc` MCP CLI for ad-hoc scripts to
  call MCP tools. Migration 052 documents usage
- **agent-generated status messages**: `<status>` blocks in agent output
  are stripped and delivered as interim progress messages via IPC nudge
  (replaces generic heartbeat)
- **session inactivity reset**: sessions idle >2 days reset to fresh
  instead of resuming stale context
- **fact staleness check**: `/resolve` recall checks `verified_at` on
  facts, triggers re-research if stale (>14 days)
- **skill 'Use when' triggers**: 9 skill descriptions now include explicit
  trigger conditions for better semantic dispatch matching
- **agent container tools**: xh, websocat, hurl, age, sops added to image
- **eval skill**: episodic + knowledge memory checks across all instances

### Changed

- **`/research` skill renamed to `/hub`**: avoids shadowing Claude's
  built-in `research` tool. Migration 053 cleans stale overlays
- **gated runs as uid 1000**: no longer runs as root inside the container
- **IPC user-message drain**: moved from poll timer to PostToolUse hook
  for lower-latency mid-loop message injection

### Fixed

- **gateway: auto-migrate recovery bugs**: mount path mismatch
  (/srv/app/arizuko vs HostAppDir), parent field check for root detection,
  recoverPendingMessages LIMIT bug (replaced with route-based per-chat check)
- **gateway: @prefix router dropped messages with @handles**: anchored
  prefix regexes to start-of-message; fall through on non-existent child
- **gateway: strip @botname suffix from Telegram commands**: `/new@botname`
  was silently ignored
- **gateway: late-bind channel in makeOutputCallback**: fixes race when
  channel connects after container starts
- **gateway: chown .git to 1000:1000 after git init**: fixes permission
  errors when gated runs as uid 1000
- **whapd: typing indicator across long runs**: ported TypingRefresher
  (15s refresh, 10min cap), closes last adapter typing gap
- **whapd: extract reply metadata from Baileys contextInfo**: inbound
  replies now populate reply_to/reply_to_text/reply_to_sender
- **typing: call clear on maxTTL expiry**: indicator would not stop after
  10min runs in both Go and TS adapters
- **typing: log/validate silent failures** in handler, discd, httpchan
- **store: write sticky-resolved topic on inbound messages**
- **dashd: resolve symlinks in renderMemorySection**
- **compose: add host.docker.internal extra_hosts to gated**
- **ipc: purge legacy file-based IPC dirs**
- **ant: raise progress count threshold from 100 to 200 messages**

### Removed

- **arizuko-mcp CLI**: custom Python MCP client replaced by mcpc
- **backwards-compat shims and band-aid fixups**: dead code cleanup
- **`arizuko create` chownTree and subdir mkdirs**: unnecessary post-seed ops
- **Makefile: dead per-daemon Dockerfile build targets**

## [v0.25.1] — 2026-04-09

### Fixed

- **gateway**: `pollOnce` steering branch now advances `agentCursor` for the
  full steered batch via `SendMessages`. Previously the cursor was left
  behind, so after the container exited `drainGroupLocked` saw the same
  rows as unprocessed and respawned a new container on the same inputs
  (duplicate delivery). Success is now logged at Info:
  `"poll: steered messages into running container" count=N`.

### Changed

- **ant**: true mid-loop steering via a `PostToolUse` hook
  (`createIpcDrainHook`) wired into `query()` options. The hook drains the
  IPC input dir between tool calls and returns queued messages as
  `hookSpecificOutput.additionalContext`, appended to the tool result
  Claude is about to read — injecting follow-ups inside the active
  agentic loop instead of waiting for the next turn. `pollIpcDuringQuery`
  remains as a `stream.push` fallback for text-only turns. A
  `drainIpcInputMutex` flag shared with the poll timer prevents
  double-draining the same files.
- **queue**: `SendMessage(jid, text)` renamed to
  `SendMessages(jid, []string)`. Loops `writeIpcFile` per message and
  signals the container once per batch. Success log at Info level.
- **store**: `messages.source` is now the canonical adapter-of-record per
  message. Inbound messages stamp the receiving adapter; outbound delivery
  resolves the adapter via `store.LatestSource(jid)` (latest non-bot inbound).
  Replaces three stacked layers of channel-pin hotfixes.
- **api/handleMessage**: stamps `messages.source` with the registered adapter
  name on every inbound delivery (was previously a no-op write of `''`).
- **api/handleOutbound**: resolution order is now (1) explicit `channel`
  field, (2) `LatestSource(jid)`, (3) `chanreg.ForJID(jid)`.
- **onbod**: dropped per-onboarding `channel` pin — outbound delivery uses
  `/v1/outbound`'s `LatestSource` lookup instead of explicit channel routing.
- **whapd**: dropped `@lid` -> phone-number translation entirely. Baileys
  removed `makeInMemoryStore` so the contacts/LID discovery paths no longer
  worked; arizuko now treats `@lid` as the canonical opaque WhatsApp identifier.
  Removed `whapd/src/lid.ts` and the dead `normalizeJID` helper in `ipc/`.
- **specs**: scrubbed stale routes/outbound/delegation references, updated
  WhatsApp examples to `@lid` form, and rewrote audit-log + JID-format +
  worlds-rooms specs to reflect post-0023 schema and source semantics.

### Removed

- **store schema (migration 0023)**: dropped dead columns —
  - `chats.name`, `chats.channel`, `chats.is_group`, `chats.last_message_time`
    (chats now `(jid, errored, agent_cursor, sticky_group, sticky_topic)`)
  - `messages.group_folder` (only ever written, never read)
  - `onboarding.sender`, `onboarding.world_name`, `onboarding.channel`
    (onboarding now `(jid, status, prompted_at, created)`)
- **store**: `Store.PutChat` removed — chats rows are no longer pre-created
  per message. `MarkChatErrored` now upserts.

---

## [v0.25.0] — 2026-04-08

### Changed

- **routes**: collapsed routes table to `(id, seq, match, target, impulse_config)` —
  dropped `jid` and `type` columns. Replaced route types (command/verb/pattern/
  keyword/sender/prefix/default) with a single match expression language:
  space-separated `key=glob` pairs over platform/room/chat_jid/sender/verb,
  using Go `path.Match` globs. Empty match = wildcard. See specs/1/F-group-routing.md.
- **gateway**: three-layer pipeline — sticky → command → prefix → routing. Only
  the routing layer reads the routes table; commands and prefixes are in-code.
- **gateway**: `pollOnce` no longer pre-filters by registered JIDs — fetches all
  new messages, resolves each via `DefaultFolderForJID` (routes table). The old
  `RegisteredChatJIDs`/`RegisteredRooms` helpers are removed.
- **gateway**: unified inbound/outbound message paths — agent output now written
  to messages table via `PutMessage` instead of separate `StoreOutbound`.
- **gateway**: delegation is now message-based — `delegateViaMessage` writes to
  `local:targetFolder` with `forwarded_from` as return address. No more closures.
- **gateway**: `#topic` prefix route converted from `EnqueueTask` closure to
  `PutMessage` + `EnqueueMessageCheck`.
- **ipc**: `delegate_group` and `escalate_group` write messages to DB directly
  instead of calling gateway closures.
- **ipc**: `send_message`/`send_reply` record output via `PutMessage` to unified
  messages table.
- **queue**: removed `EnqueueTask`, `taskFn`, `queuedTask`, `runTask` — all work
  flows through messages, no more task closures.

### Removed

- **core**: `OutboundEntry` type.
- **store**: `StoreOutbound()` function.
- **ipc**: `DelegateToChild`/`DelegateToParent` from `GatedFns`.
- **ipc**: `StoreOutbound` from `StoreFns`.

---

## [v0.24.2] — 2026-04-07

### Fixed

- **ant**: output style (e.g. telegram.md) now injected into custom system
  prompts — SDK only injects it for the preset prompt, which we don't use.
- **ant**: progress interval 5min → 10min to reduce noise.

### Changed

- **queue**: DB-implicit pending — removed in-memory `pendingMessages` boolean,
  drain now queries `store.HasPendingMessages` via callback. SendMessage race
  fixed (single lock).
- **container**: hard deadline 30min → 60min; soft deadline warns agent 2min
  before kill via IPC message + SIGUSR1.
- **ant**: time-based progress updates — agent sends status every 10min or 100
  SDK messages, whichever first.

---

## [v0.24.1] — 2026-04-07

### Fixed

- **teled**: use `Request` instead of `Send` for `sendChatAction` — Telegram
  returns `bool`, not `Message`. Was spamming WARN every 4s on every active chat.
- **migration**: onboarding simplification migration now skips JIDs that already
  have routes, preventing re-onboarding of existing users.

### Changed

- **ant**: PreCompact hook names vital files (SOUL.md, CLAUDE.md, diary/, facts/,
  users/) by reference so the summarizer preserves them across compaction.

---

## [v0.24.0] — 2026-04-06

### Fixed

- **gateway**: reply-to always targets triggering user message, not stale bot
  reply from previous run. Steering messages (follow-ups mid-run) now update
  reply-to target so subsequent bot chunks reply to the latest user message.
- **file send**: preserve original filename through temp dir + chanreg multipart
  header. MCP `send_file` tool description updated — caption IS the message.
- **teled**: log typing API errors at warn level instead of silently swallowing.
- **whapd**: resolve LID JIDs via `WHATSAPP_LID_MAP` env + `onWhatsApp` fallback.
- **chanreg**: `CreateFormFile` uses `name` param when non-empty instead of
  `filepath.Base(path)` which sent temp filenames.

### Changed

- **onbod**: simplified from 4-step hierarchical flow to 2-step — greeting +
  leave message, admin picks folder on `/approve <jid> <folder>`.
  `ONBOARDING_GREETING` env var added to compose + all instance configs.
- **gateway**: output callback takes channel directly, eliminating duplicate
  `findChannel` per output chunk. `replyTo` is a local var, no DB read per
  chunk. `SetLastReplyID` persists for IPC consumers only.
- **emaid**: re-fetch attachments from IMAP on demand, no local storage.
- **adapters**: all 6 channels now have consistent file proxy (`GET /files/{id}`
  auth-gated) and inbound media extraction.

### Refactored

- **core**: `MsgID(prefix)` utility replaces 9 scattered `fmt.Sprintf` ID
  generation patterns across 8 packages.
- **groupfolder**: `IpcInputDir`, `IpcSocket`, `IpcSidecars`, `GroupMediaDir`
  helpers replace hardcoded path joins across container/queue/gateway.

### Docs

- Updated stale onboarding refs in ARCHITECTURE.md, specs/4/21-onboarding.md,
  docs/arizuko.html. Routing guide added to docs/routing.md. History backfill
  spec added.

---

## [v0.23.2] — 2026-04-06

### Changed

- **onbod**: redesigned onboarding from single "pick a workspace" to 4-step
  hierarchical flow: pick a world → pick a house → pick a room → leave a
  message for the admin. Name steps validate `[a-z0-9_-]`, message step
  accepts any text. `approveInTx` auto-creates parent groups in the
  hierarchy.
- **container**: unified group filesystem setup into `container.SetupGroup`.
  CLI, IPC, and onbod all use one function for mkdir + prototype copy + seed.
  Removed duplicate `copyDir` from onbod, dead `seedGroupDir` helper from CLI.

---

## [v0.23.1] — 2026-04-06

### Fixed

- **gateway**: canonical file extensions for inbound attachments — pin `.jpg`,
  `.png`, `.gif`, `.webp`, `.ogg`, `.mp3`, `.m4a`, `.mp4` so agents can read
  photos regardless of OS mime table (`mime.ExtensionsByType` returned `.jfif`
  on Debian, breaking Claude Read).
- **gateway**: single-write agent output — `makeOutputCallback` no longer
  dual-writes `unsent-*` + `out-unsent-*` rows; `StoreOutbound` now carries
  `topic` + `routed_to` so `MessagesByTopic` finds bot replies.
- **proxyd**: forward WebSocket upgrades on `/` to vited instead of 302
  redirecting to `/pub/` — Vite HMR client opens `wss://host/` for live reload.
- **vite**: enable `watch.usePolling` (docker bind-mount inotify unreliable)
  and `hmr.clientPort: 443, protocol: 'wss'` for proxy setup.
- **gateway**: onboarding no longer triggers for JIDs that already have a
  default route in the DB.

### Changed

- **gateway**: removed all 4 in-memory DB caches (`groups`, `jidToFolder`,
  `jidAdapters`, `agentCursors`). All lookups now query SQLite directly.
  Route/group changes take effect on next poll cycle without restart. -99 LOC.
- **ant**: added tenancy model section to CLAUDE.md — tier 0 root, tier 1
  world, tier 2 building, tier 3 room, isolation boundaries, threads.

---

## [v0.23.0] — 2026-04-05

### Fixed

- **store**: `StoreOutbound` now sets `is_bot_message=1`. Commit 6cf0f10 added
  `sender='bot'` but left the flag at 0, so `MessagesSince`'s
  `is_bot_message=0 AND sender NOT LIKE botName%` filter kept matching the
  agent's own output — every agent reply was re-ingested as inbound, producing
  a self-reply loop across REDACTED and REDACTED. 71 poisoned rows repaired in-place.
  Regression test `TestStoreOutbound_ExcludedFromMessagesSince` pins the fix.
- **gateway**: `downloadFile` now sends `Authorization: Bearer <CHANNEL_SECRET>`
  when fetching attachments. teled `/files/` is wrapped in `chanlib.Auth`, so
  unauthenticated downloads 401'd silently; `enrichAttachments` swallowed the
  error and the agent received the raw `[Document: …]` placeholder, leading to
  hallucinated "I can't access the document" responses.
- **onbod**: `/v1/outbound` accepts an optional `channel` field and onbod
  threads `onboarding.channel` through every `sendReply` call site (prompt,
  invalid, taken, waiting). Fixes the REDACTED 502 where messages arriving via
  `telegram-REDACTED` were routed via `reg.ForJID` to primary `telegram`, which
  wasn't a member of that chat.
- **onbod**: name-taken branch no longer leaks an enumeration oracle for
  registered worlds; collapsed into the invalid-name path.
- **proxyd**: logging middleware now wraps the whole mux. Previously only `/`
  was wrapped, so `/auth/*` and `/pub/*` routes bypassed logging entirely.
- **ipc**: `register_group fromPrototype` now passes the parent folder instead
  of the child JID. The child's JID was unregistered so `SpawnGroup(jid, jid)`
  always returned "parent group not found". Contract updated to
  `SpawnGroup(parentFolder, childJID)`.
- **ipc**: guard against deleting a tier-0 default route from under a running
  agent.
- **gateway**: persist and seed adapter pinning from `chats.channel` so
  cross-adapter replies keep flowing through the originating adapter.
- **gateway**: advance agent cursor after prefix-route handoff — `@nobody` and
  other non-matching prefix routes no longer reprocess on restart.
- **gateway/store**: `session_log` now records every container run.
  `RecordSession` takes a caller-provided start time for true duration,
  `EndSession` always runs (not gated on a new session id), and continued
  sessions log per-run rows with COALESCE backfill when the session id is
  learned mid-run.
- **store**: `StoreOutbound` no longer silently drops rows on the NOT NULL
  `sender` constraint; synthesizes a unique `out-unsent-<nano>` ID when
  `PlatformMsgID` is empty so failed sends don't collide on the `out-` PK.
- **whapd**: `registerWithRetry` with backoff instead of `process.exit(1)` on
  router register failure. Also `recoverCredsIfEmpty` + atomic `backupCreds`
  so Baileys' non-atomic `writeFile` can no longer corrupt `creds.json` across
  restart loops.
- **proxyd**: fail closed on empty `AUTH_SECRET`; redirect bare `/` to `/pub/`
  and bare `/pub` → `/pub/` so trailing-slash is optional.
- **vited**: bake MPA mode + trailing-slash 301 plugin into the image.
- **auth**: add policy case for `get_grants`/`set_grants`.

### Added

- **chanlib**: `TypingRefresher` wired into teled (4s refresh) and discd (8s
  refresh) via `BotHandler.Typing` → `typing.Set`. Telegram/Discord native
  typing expires in 5–10s, so long agent runs were losing the indicator.
- **auth**: `CheckSpawnAllowed(parent, groups)` helper unifies `MaxChildren`
  enforcement across [`gateway/spawn.go`](https://github.com/kronael/arizuko/blob/v0.23.0/gateway/spawn.go) and [`ipc/ipc.go`](https://github.com/kronael/arizuko/blob/v0.23.0/ipc/ipc.go) (logic was literally
  duplicated across two buckets).
- **tests**: 15 new regression tests. 9 in `chanreg` covering
  `ForJID`/`Resolve`/`Entry.Owns` (primary-over-variant preference, fallback
  chain, multi-prefix, no-match) and 6 in `api` covering `/v1/outbound`
  (channel-pinned regression test, ForJID fallback, stale-channel fallback,
  404, validation, auth). Plus `TestStoreOutbound_ExcludedFromMessagesSince`.
- **specs/6**: `6-workflows.md` (workflowd — declarative flows reading the
  shared SQLite bus) and HITL firewall + authoring product drafts.

### Refactored

Full refinement pass across 10 subsystem buckets. 58 `[refined]` commits,
~-155 LOC net. Selected highlights:

- **store**: `msgCols` constant + `scanMessage`, `routeCols` + `scanRoute`,
  COALESCE-flattened nullable scans, removed kanipi-era `seedFromPragma` shim,
  dropped unused `TaskCompleted`/`SpawnTTL`/`ArchiveDays` fields.
- **gateway**: `tryExternalRoute` dedupes poll/process routing, `logAgentError`
  flattens callbacks, `containsFold` helper, `strings.Cut` for command
  parsing, consolidated `cmdNew` branches.
- **container**: extracted `prepareInput`, unexported `BuildMounts`/
  `VolumeMount`/`ReadonlyMountArgs`, dropped dead last-line output fallback.
- **queue**: removed dead `idleWaiting` field and `closeStdinLocked` helper.
- **ipc**: `granted()` wrapper dedupes tool registration, folded `CheckAction`
  nil-gate into it, dropped `groupFolderByJid` (use `folderForJid` via routes
  table).
- **auth**: inlined single-use `getTier`, simplified `splitArgon2`, fixed
  login limiter eviction.
- **grants**: unified `matchGlob`/`matchValueGlob` via boundary function.
- **chanreg/api**: deduped auth + JID-owns checks, deduped `HealthCheck`.
- **chanlib**: `Run` helper collapses main.go boilerplate across adapters;
  adapters implement `BotHandler` directly, wrapper layer removed.
- **adapters**: bskyd/mastd/reditd dropped `router_client.go` alias wrappers;
  reditd merged `get`/`post` into single `do`; bskyd merged
  `xrpcAuth`/`xrpcWithAuth` and inlined `createSession`; teled replaced
  `stubHandler` reimpl with real handler + stub bot; whapd dropped unused
  `link-preview-js`/`form-data`/`thread_id`/`topic` fields.
- **onbod**: delegated schema to gated (dropped own migrations + `dbmig`
  dep); `sendReply` takes required channel; `approveInTx` owns timestamp +
  welcome construction; inlined `notify` (single-caller library removed).
- **dashd**: trust proxyd identity headers (dropped JWT reverify); `dash`
  methods own writer helpers; inlined single-use `writeGroupMessageCount`.
- **timed**: dropped `checkedSpawns` debug counter; `cleanupSpawns` via
  routes table.
- **proxyd/webd**: `davRoute` shares `X-User-Groups` parse; dropped dead
  `Description` field, trivial comments, and `fmt` dep for single Hijack
  error; simplified `XTopics`, inlined `hubKey`.
- **cmd/arizuko**: `die` helper, extracted `seedGroupDir` and
  `requireCompose`.
- **compose**: inlined `namedService`, moved `CHANNEL_SECRET` into
  `routerEnvKeys`, dropped dead `HOST_DATA_DIR` empty check.
- **template**: dropped unused `REDACTED_USERS` from `env.example`.
- **groupfolder**: unified `GroupPath` and `IpcPath` via `resolve` helper.
- **mountsec**: dropped `LoadAllowlist` and tests — [`container/runner.go`](https://github.com/kronael/arizuko/blob/v0.23.0/container/runner.go)
  always passes empty `Allowlist{}`, so the file loader was dead on arrival.
  ARCHITECTURE.md section corrected.

---

## [v0.22.0] — 2026-04-04

### Changed

- **schema**: `registered_groups` table renamed to `groups`, rekeyed by `folder` (PK) instead of `jid`. Migration 0020 handles the transform automatically.
- **schema**: `agent_cursor` moved from groups to `chats` table (per-JID, not per-folder)
- **schema**: all JID→folder mappings now stored as `type='default'` entries in `routes` table
- **gateway**: dual-map architecture (`groups` + `jidToFolder`) for folder-keyed group lookup with JID resolution via routes
- **cli**: `group rm` now takes folder (was JID); `group list` shows `folder\tname`

### Fixed

- **media**: use original filename for downloaded attachments when available
- **gateway**: `get_history` now checks routes table for JID→folder access (was checking only registered_groups which no longer has JID)
- **gateway**: advance agent cursor after delegation to prevent message replay on restart

### Refactored

- **store/groups.go**: full rewrite for folder-keyed CRUD, `JIDFolderMap()` for route-based JID resolution
- **gateway**: removed dead `isVoiceMime`, inlined `groupByFolderLocked` at 7 call sites, extracted `groupCols` const
- **onbod**: SQL updated for `groups` table; `isTier0` checks routes+groups join
- **timed**: `cleanupSpawns` queries routes for JIDs instead of groups table
- **dashd**: all queries updated for `groups` table
- **docs**: 20+ spec/architecture files updated for consistent `groups` naming

---

## [v0.21.1] — 2026-04-02

### Refactored

- **layout**: flattened `data/ipc/` to `ipc/` at project root; removed `DataDir`, added `IpcDir`
- **ipc**: removed legacy `/workspace/group/` path support (pre-v1, no compat needed)
- **gateway**: removed old cursor format migration in `loadState`
- **container**: removed NANOCLAW\_ env var cleanup loop (no old vars exist)
- **core**: removed dead `AuthUsername` config field

### Removed

- 7 nanoclaw/kanipi name references across Dockerfile, DEV.md, CLAUDE.md, TODO.md, docs
- TODO.md "remaining kanipi ports" section (all features already implemented)

### Changed

- **skills**: synced latest skills + CLAUDE.md to all deployed groups (REDACTED 5 + REDACTED 1)
- **docs**: updated ARCHITECTURE.md, MIGRATION.md, specs for new layout

---

## [v0.21.0] — 2026-04-02

Full daemon audit: 50+ bugs found and fixed across 25+ files. Skills audit and simplification.

### Fixed — Audit rounds 1-3

- **container**: parseBuf unbounded growth; large agent output could OOM the gateway
- **container**: seedSettings race condition; concurrent spawns for the same group could corrupt
  settings files
- **container**: copyFile did not check close error; silent data loss on full disk
- **container**: stdin.Write error swallowed; container could run with no/partial input
- **chanlib**: Chunk byte-split broke multi-byte Unicode sequences at chunk boundaries
- **auth**: extractBearer accepted any Authorization scheme, not just Bearer
- **store**: scanMessage ignored Scan errors, returning zero-value messages
- **onbod**: approve/reject not transactional; crash mid-operation left inconsistent state
- **timed**: fire race condition allowed duplicate task execution
- **store**: FlushSysMsgs not atomic; crash mid-flush could lose messages
- **teled**: `/files` endpoint had no auth; anyone could proxy Telegram files
- **gateway**: downloadFile had no HTTP timeout; slow upstream blocked enricher
- **chanreg**: All() returned shared pointers; callers could mutate registry state (data race)
- **proxyd**: per-IP rate limiter entries never evicted; memory leak over time
- **discd**: dropped attachment captions; made per-message API call instead of batching
- **router**: mdToHTML did not escape HTML entities; user input could inject HTML
- **gateway/spawn**: data race in spawnFromPrototype; `g.groups` map read without mutex
- **emaid**: SMTP header injection via unsanitized CRLF in `to` and `rootMsgID`
- **auth**: JWT injected into script tag without escaping (`%s` → `%q`)
- **gateway**: downloadFile leaves orphan file on error; also checked close error
- **emaid**: IMAP Store command result never awaited; `\Seen` flag could fail silently
- **auth**: loginLimiter memory leak; per-IP entries never evicted (added 10K cap)
- **compose**: yamlList doesn't escape single quotes; could produce invalid docker-compose.yml
- **emaid**: upsertThread tx.Exec errors discarded silently

### Fixed — Audit round 4

- **gateway**: silent delivery failure drops agent responses; now stores response on send error
- **proxyd**: raw AUTH_SECRET bypass removed; only JWTs accepted
- **gateway/spawn**: MaxChildren semantics unified with auth.IsDirectChild
- **container**: seedSettings wrote to wrong path (DataDir instead of GroupsDir); root agent
  never saw ARIZUKO_IS_ROOT
- **container**: stale NANOCLAW\_ env vars cleaned from settings.json on every spawn
- **proxyd**: vhosts rewrite path internally instead of 301 redirect; redirect caused infinite
  loop because browser keeps Host header

### Fixed — Skills audit (11 bugs across 9 skills)

- **skills/info**: migration version hardcoded as 1 instead of 51
- **skills/self**: MCP tools table missing 5 tools
- **skills/hello**: ARIZUKO_IS_WORLD_ADMIN env var never set by runner
- **skills/howto**: same ARIZUKO_IS_WORLD_ADMIN issue
- **skills/reload**: description said "gateway process" but kills container PID 1
- **skills/recall-messages**: get_history described as raw JSON IPC, is MCP tool
- **skills/compact-memories**: schedule_task examples used wrong param names
- **skills/web**: vite restart section referenced PID file inside another container
- **skills/infra**: referenced 301 redirect, now internal path rewrite
- **skills/acquire**: tilde in curl -F doesn't expand; relative Read path
- **skills/tweet**: referenced nonexistent examples/ directory

### Added

- **chanlib**: `NewAdapterMux` — shared adapter HTTP server (send, send-file, typing, health)
- **dbmig**: shared SQL migration framework extracted from onbod + timed
- **chanlib**: 13 handler tests
- **chanreg**: health endpoint test
- **discd**: bot/mentions tests
- **gateway**: impulse test, 8 makeOutputCallback/sendMessageReply tests
- **store**: sessions test
- **skills/migrate**: group discovery via `refresh_groups` MCP tool

### Changed

- **timed**: added SIGTERM handler for graceful shutdown
- **dashd**: added SIGTERM handler for graceful shutdown
- **proxyd**: added SIGTERM handler for graceful shutdown
- **teled, discd, mastd, bskyd, reditd**: converted to use `chanlib.NewAdapterMux`
- **grants**: uses `core.JidPlatform`, removed local duplicate

### Refined

- **skills**: 9 skills simplified — removed defensive checks, assume consistent state
  (recall-memories, recall-messages, self, info, hello, migrate, howto, web, infra)

### Removed

- **store**: dead code — `UnroutedMessages`, `RecentMessages`, `GroupMessages`,
  `SetMessageStatus` (unused)
- **auth**: dead code — `Middleware` function, `publicPrefixes`, `publicExact`

---

## [v0.20.2] — 2026-04-02

### Added

- **agent**: auto-recall on ambiguous tasks — agents run `/recall-memories` to disambiguate
  unclear references before asking the user to clarify

---

## [v0.20.1] — 2026-04-02

### Added

- **ipc/send_file**: `caption` param on `send_file` MCP tool; teled sends as native caption,
  whapd passes through, discd ignores
- **core**: `Channel.SendFile` takes `caption string` param (migration 050)
- **gateway**: inbound media attachment pipeline — enricher downloads attachments to
  `groups/<folder>/media/<YYYYMMDD>/` before container spawn; voice transcribed via Whisper
  when `VOICE_TRANSCRIPTION_ENABLED=true` and `WHISPER_BASE_URL` set
- **chanlib**: `InboundAttachment` struct; channel adapters populate `Attachments` field in
  inbound messages
- **teled**: serves `GET /files/{fileID}` proxy to Telegram CDN for attachment downloads
- **discd**: extracts attachment metadata from Discord message events
- **store**: migration 0019 adds `attachments TEXT` column to `messages`; `EnrichMessage(id, content)`
  updates content and clears attachments after enrichment
- **agent**: sees attachments as `<attachment path="..." mime="..." filename="..."/>` XML in
  message content (path is container-side `/home/node/media/...`)
- **skills**: `/dispatch` skill for task-level skill discovery and reconciliation
- **chanlib**: 17 tests covering RouterClient, Auth, Chunk, WriteJSON, WriteErr

### Fixed

- **container**: scope orphan cleanup and container names to instance; multi-instance deployments
  were killing each other's containers on startup
- **container**: mount GroupsDir at `/workspace/data/groups` for root containers; migrate skill
  was broken because path was never mounted
- **gateway**: log errors in `delegateToFolder` and `handlePrefixRoute` send paths; delivery
  callback tests added
- **gateway**: simplify message loop, retry logic, cache mention regex
- **gateway**: log `sendMessageReply` errors instead of discarding them
- **teled**: remove duplicate typing loop; gateway `keepTyping` already refreshes every 6s
- **teled**: capture reply-to threading from Telegram
- **vite**: bake `allowedHosts` config into Dockerfile; CLI flag not supported in Vite 8
- **skills**: remove dead `ARIZUKO_GROUP_FOLDER`/`TIER`/`CHAT_JID` env vars; fix NANOCLAW→ARIZUKO
  naming in skill files

---

## [v0.20.0] — 2026-03-27

### Fixed

- **router**: `chat_id` attr missing from `<message>` XML (spec N-memory-messages)
- **store**: `<system_message>` tag → `<system>` per spec Y-system-messages
- **ipc**: `once`/ISO-8601 schedule type in `schedule_task` MCP tool was silently broken
- **timed**: `task_run_logs.error` column never populated; `get_history` GetInt cast
- **webd**: anon sender was literal `"anon"` — now `anon:<ip-hash>` per spec W-slink
- **diary/episodes**: block-scalar YAML (`summary: |`, `summary: >`) parsed as empty — diary and episode context was silently dropped from agent prompts
- **mastd**: `follow`/`favourite`/`reblog` notifications were dropped; now mapped to correct verbs
- **bskyd**: all notifications delivered with empty verb; now set from `reason` field
- **reditd**: verb and topic not set; subreddit JID prefix wrong (`reddit:golang` → `reddit:r_golang`)
- **router**: `verb` route type never matched (missing `case "verb":` in routeMatches)
- **gateway**: sticky commands with embedded newlines now rejected

### Added

- **router**: `platform`, `verb`, `thread` attrs in FormatMessages XML per spec i-social-events
- **gateway**: `SEND_DISABLED_CHANNELS` / `SEND_DISABLED_GROUPS` env vars to suppress sends
- **ant/CLAUDE.md**: `<observed>` message guidance — watch-only routing context
- **dashd**: episodes, users, facts sections in memory dashboard
- **core**: migration 049 documenting `get_history` MCP tool for agents
- **specs**: phases 7+8 dissolved into correct phases; 88 files got frontmatter; LinkedIn channel specced

---

## [v0.19.2] — 2026-03-27

### Added

- **whapd: media inbound** — images, video, audio, voice notes, documents
  downloaded via Baileys `downloadMediaMessage` and forwarded to router as
  attachment fields. Media-only messages (no caption) deliver a description
  (`[Image]`, `[Voice Note]`, `[File: name]`).
- **whapd: LID→phone JID translation** — in-memory cache maps WhatsApp LID
  format to phone-based JIDs; required for modern WA accounts.
- **whapd: group metadata sync** — `groupFetchAllParticipating()` on connect
  - 24h refresh; group names passed to router on `sendChat`.
- **whapd: outbound message queue** — messages queued when disconnected,
  flushed on reconnect; `/send` returns `{ queued: true }` instead of 502.
- **whapd: `/send-file` endpoint** — send images, video, audio, documents
  back to users; accepts base64 `data` + `mime` + optional `filename`/`caption`.

---

## [v0.19.1] — 2026-03-27

### Fixed

- **whapd**: `saveCreds()` now awaited before closing socket on pairing —
  `creds.json` was 0 bytes on first pair, forcing repeated re-pair cycles.
- **whapd**: Bot loop guard — skip inbound messages whose `pushName` matches
  `ASSISTANT_NAME` (prevents agent self-reply loops in group chats).
- **whapd**: Read receipts — mark messages read after delivery so users don't
  see perpetual unread badges.
- **whapd**: Markdown→WhatsApp formatting on outbound send — `**bold**` →
  `*bold*`, `~~strike~~` → `~strike~`.
- **whapd**: `makeSocket()` now returns `saveCreds` for callers that need explicit flush.

---

## [v0.19.0] — 2026-03-27

### Changed

- **ant/ rename**: `container/agent-runner/` → [`ant/`](https://github.com/kronael/arizuko/tree/v0.19.0/ant); `container/skills/` →
  [`ant/skills/`](https://github.com/kronael/arizuko/tree/v0.19.0/ant/skills); `container/CLAUDE.md` → [`ant/CLAUDE.md`](https://github.com/kronael/arizuko/blob/v0.19.0/ant/CLAUDE.md). Go spawn code stays
  in `container/`. The in-container agent is now called "ant".

- **Image rename**: `arizuko-agent:latest` → `arizuko-ant:latest` throughout
  config defaults, env.example, and generated `.env` on `arizuko create`.

- **Sessions path collapsed**: `data/sessions/<folder>/.claude/` merged into
  `groups/<folder>/.claude/`. Group folder mount at `/home/node` already covers
  `.claude/`; separate mount removed. Matches kanipi model.

- **SeedGroupDir at creation time**: Skills seeding (`seedSkills`) moved from
  `container.Run()` (every message) to group creation. `container.SeedGroupDir()`
  is now called from `arizuko group add`, `onbod /approve`, and the
  `register_group` MCP tool. `seedSettings()` stays in `Run()` for runtime
  values (grants, session ID, socat MCP config).

- **Service catalog embedded**: `template/services/*.toml` now embedded in
  `arizuko:latest` at `/opt/arizuko/template/services/`. Ansible extracts from
  image — no duplicate TOML files in role.

- **gated.sock**: MCP socket renamed from `router.sock` → `gated.sock`
  throughout docs, specs, and skills.

### Fixed

- MCP socket permissions: `ipc.go` now sets mode `0666` so agent (uid=1000)
  can connect without being blocked.
- `RegisterGroup` error was silently dropped with `//nolint` in [`ipc/ipc.go`](https://github.com/kronael/arizuko/blob/v0.19.0/ipc/ipc.go);
  now logged as warn.
- Dead `sessions/` volume mount for root groups removed from `BuildMounts()`.
- `cmdCreate` now calls `SeedGroupDir` instead of writing a static [`CLAUDE.md`](https://github.com/kronael/arizuko/blob/v0.19.0/CLAUDE.md)
  that diverged from what `cmdGroup add` and onbod produce.
- `groupRunnerDir` (copying [`ant/src`](https://github.com/kronael/arizuko/tree/v0.19.0/ant/src) on first run) removed — source is baked
  into the container image.

### Added

- **emaid IMAP IDLE**: Replaced 30s poll loop with RFC 2177 IMAP IDLE push;
  28-min safety timer for RFC-compliant reconnect. Eliminates latency and
  reduces load.
- **whapd**: `--pair <phone>` flag for phone-number pairing; QR via
  `qrcode-terminal`; exponential backoff on reconnect; exit on 405.
- **teled-REDACTED**: Service template for second Telegram bot in merged instance.
- **ant/ant**: Standalone CLI script (like dockbox) wrapping `docker run
arizuko-ant` with correct mounts for use outside arizuko.

---

## [v0.18.0] — 2026-03-26

### Added

- **Impulse gate**: Weight-based event batching per JID before agent wake-up.
  Messages accumulate weight; agent fires when threshold (default 100) is
  reached or 5-minute max-hold timeout expires. Social verb events (join/edit/
  delete) carry weight 0 so they don't trigger agents alone. Config via
  `defaultImpulseCfg()` in [`gateway/impulse.go`](https://github.com/kronael/arizuko/blob/v0.18.0/gateway/impulse.go).

- **Verb field on messages**: `core.Message` and `chanlib.InboundMsg` now carry
  a `verb` field (`"join"`, `"edit"`, `"delete"`, etc.; default `""`).
  Stored in SQLite via migration 0017. Channel adapters set `verb` on
  non-standard events; the impulse gate weights by verb type.

- **WebDAV via dufs**: `WEBDAV_ENABLED=true` in `.env` adds a `davd` service
  (`sigoden/dufs:latest`) that mounts `groups/` read-only. `proxyd` exposes
  `/dav/` as an auth-gated reverse proxy with path prefix stripping.
  Controlled via `DAV_ADDR` env in proxyd and `WEBDAV_ENABLED` in compose.

- **Social adapter service templates**: [`template/services/mastd.toml`](https://github.com/kronael/arizuko/blob/v0.18.0/template/services/mastd.toml),
  `bskyd.toml`, `reditd.toml` — drop-in service definitions for Mastodon
  (port 9004), Bluesky (port 9005), and Reddit (port 9006) adapters.

- **Auth hardening**:
  - Login rate limiting: 5 attempts per 15 minutes per IP (sliding window,
    in-memory, resets on restart).
  - Secure cookie flag: `refresh_token` and OAuth state cookies set
    `Secure: true` when `WEB_HOST` (or `LISTEN_URL`) starts with `https://`.
  - Telegram replay protection: `auth_date` in widget payload must be within
    5 minutes of now; stale logins are rejected.
  - GitHub OAuth (`GITHUB_CLIENT_ID`/`GITHUB_CLIENT_SECRET`): login button
    shown when configured; optional org membership check via `GITHUB_ALLOWED_ORG`.
  - Discord OAuth (`DISCORD_CLIENT_ID`/`DISCORD_CLIENT_SECRET`): login button
    shown when configured.

- **Voice synthesis spec**: `ttsd` daemon design and `send_voice` MCP tool
  spec in [`specs/9/6-voice-synthesis.md`](https://github.com/kronael/arizuko/blob/v0.18.0/specs/9/6-voice-synthesis.md). Open questions resolved.

### Fixed

- **Agent container CWD**: working directory changed from `/workspace/group`
  to `/home/node` (the mounted group folder). Diary paths, conversation
  archive paths, and `cwd` in agent queries all corrected.
- **Diary skill path**: updated from `/workspace/group/diary/` to `~/diary/`
  to match the corrected mount point.
- **Dockerfile mkdir**: removed stale `/workspace/group` from `mkdir -p`
  (no longer a mount target).

### Changed

- **`containerHome` constant**: extracted `/home/node` to a named constant in
  [`container/runner.go`](https://github.com/kronael/arizuko/blob/v0.18.0/container/runner.go) and [`container/agent-runner/src/index.ts`](https://github.com/kronael/arizuko/blob/v0.18.0/container/agent-runner/src/index.ts) to avoid
  repeated string literals.
- **License**: public domain (Unlicense). No restrictions. If you build on
  arizuko, acknowledge it — not because you have to, because that's how
  good work compounds.
- **README**: removed Japanese subtitle, added "Why arizuko" section explaining
  the real Claude Code CLI approach vs SDK wrappers.

---

## [v0.17.0] — 2026-03-23

### Added

- **`arizuko generate`**: new subcommand that writes `docker-compose.yml`
  without running the stack. Systemd units now use
  `docker run arizuko:latest arizuko generate <name>` (ExecStartPre) +
  `docker compose up` (ExecStart) — no host binary required. Compose
  version always matches the image.

- **Agent dev tooling**: `gh`, `duckdb`, `grpcurl`, `delta`, `semgrep`, and
  15+ more tools added to the agent container image.

### Fixed

- **Delta install**: switched from `.deb` to tarball binary to avoid `dpkg`
  dependency errors on the agent container build.

### Changed

- **Compose generator**: deduplicated `writeEnv` helper (was copy-pasted
  three times); removed comments that restated code.
- **Renamed throughout**: `webd` → `proxyd` in compose generator, systemd
  Ansible template, and docs.

---

## [v0.16.0] — 2026-03-23

### Fixed

- **Queue**: messages delivered to a running container via stdin injection
  (`SendMessage`) were silently dropped if the container died before
  processing them. `SendMessage` now sets `pendingMessages=true` so the
  next drain spawns a retry. `processGroupMessages` returning no messages
  is now treated as success (was incorrectly incrementing failure counter).

### Added

- **Web chat**: `web:` JID routing in gateway, per-topic agent runs
  (`processWebTopics`), `user_groups` table + `Groups` field in JWT,
  proxyd slink token resolution with per-IP rate limiting (10 req/min),
  `requireFolder` middleware in webd.
- **Structured logging**: info/debug log coverage across `gated`, `timed`,
  `gateway`, `ipc`, `chanlib`, `container/runner` — all routing decisions,
  MCP tool calls, container lifecycle events, channel registration, and
  task scheduling are now traceable from logs alone.
- **Specs**: agent-managed services (`servd`, specs/8/28), self-improvement
  loop (specs/8/29).

### Changed

- **MCP server name**: renamed from `nanoclaw` to `arizuko` in
  [`ipc/ipc.go`](https://github.com/kronael/arizuko/blob/v0.16.0/ipc/ipc.go), [`container/runner.go`](https://github.com/kronael/arizuko/blob/v0.16.0/container/runner.go), and `agent-runner`. Tool names
  visible to agents are now `mcp__arizuko__*`.
- **Isolated container names**: `timed` now encodes the task ID in the
  sender field (`scheduler-isolated:<task_id>`); gateway builds container
  name as `arizuko-<folder>-task-<task_id>` instead of a timestamp.

---

## [v0.15.0] — 2026-03-21

### Changed

- **Build**: all daemons now build their binary in-place (own directory) via
  individual Makefiles. Root Makefile delegates uniformly via `DAEMONS` list.
  `gated`, `onbod`, `dashd`, `proxyd`, `timed` each gain their own `Makefile`.
- **CI**: workflow now sets up Go, installs and runs `pre-commit --all-files`,
  and runs `make lint` + `make test` across all packages.
- **`.gitignore`**: per-dir binary entries for all daemons (`onbod/onbod`,
  `dashd/dashd` were missing).

---

## [v0.14.0] — 2026-03-21

### Changed

- **Agent persona**: agents are now described as "unalive" — not alive, not
  alien. Removed ant/dead metaphors from bio, greeting, and README.
- **Howto skill**: replaced static 66 KB HTML template with `CONTENT.md`
  (20 sections as markdown) + `STYLE.md` (5-axis style generation guide).
  Agent now generates the page fresh each deployment with a unique visual
  style — palette, typography, density, decoration, and dark mode chosen
  from named archetypes or by imitating a given URL.

### Removed

- `.refs/` directory (175 files, ~8 MB of old nanoclaw and arizuka reference
  code) removed from repo and git history. Added to `.gitignore`.
- `docs/kanipi.html` — stale landing page from pre-rename.
- [`template/web/pub/howto/index.html`](https://github.com/kronael/arizuko/blob/main/template/web/pub/howto/index.html) — superseded by CONTENT.md + STYLE.md.

### Docs

- [`CLAUDE.md`](https://github.com/kronael/arizuko/blob/v0.14.0/CLAUDE.md): noted `mastd`, `bskyd`, `reditd`, `chanlib`; CGO requirement
  for `gated`; single-test command pattern.

---

## [v0.13.0] — 2026-03-21

### Added

- **Email channel** (`emaid/`): IMAP TLS polling (every 30s) + SMTP STARTTLS replies; thread
  tracking via local SQLite; JID `email:<thread_id>`. Config: `EMAIL_IMAP_HOST`,
  `EMAIL_SMTP_HOST`, `EMAIL_ACCOUNT`, `EMAIL_PASSWORD`.
- **Mastodon channel** (`mastd/`): WebSocket streaming for mention notifications; posts and
  replies via REST API. Config: `MASTODON_INSTANCE_URL`, `MASTODON_ACCESS_TOKEN`.
- **Bluesky channel** (`bskyd/`): Polls AT Protocol notifications (replies + mentions) every
  10s; creates posts/replies via XRPC; session persistence. Config: `BLUESKY_IDENTIFIER`,
  `BLUESKY_PASSWORD`.
- **Reddit channel** (`reditd/`): OAuth2 password grant; polls inbox + configured subreddits
  every 30s; replies via `/api/comment`. Config: `REDDIT_CLIENT_ID`, `REDDIT_CLIENT_SECRET`,
  `REDDIT_USERNAME`, `REDDIT_PASSWORD`, `REDDIT_SUBREDDITS`.

- **Reply-to threading** (`core/`, [`gateway/gateway.go`](https://github.com/kronael/arizuko/blob/v0.13.0/gateway/gateway.go)): `Channel.Send` signature
  is `Send(jid, text, replyTo string) (string, error)` — accepts a `replyTo`
  message ID and returns the sent message ID; gateway passes the last agent-sent
  message ID as reply context on each outbound send.
- **Chunk chaining** ([`gateway/gateway.go`](https://github.com/kronael/arizuko/blob/v0.13.0/gateway/gateway.go)): `Send` returns the sent message ID;
  gateway chains `lastSentID` per agent run so multi-chunk replies thread correctly.
- **recall-memories / recall-messages skills** ([`container/skills/`](https://github.com/kronael/arizuko/tree/v0.13.0/container/skills)): `recall`
  skill renamed to `recall-memories`; new `recall-messages` skill added for
  message history lookup.
- **Google OAuth workspace hint** ([`auth/oauth.go`](https://github.com/kronael/arizuko/blob/v0.13.0/auth/oauth.go)): `hd=` parameter appended to
  Google OAuth redirect when `GOOGLE_ALLOWED_EMAILS` patterns share a single domain
  (e.g. `*@example.com`), restricting the sign-in picker to that workspace. Supports
  multiple patterns — hint only added when all share one domain.
- **`register_group` fromPrototype** ([`ipc/ipc.go`](https://github.com/kronael/arizuko/blob/v0.13.0/ipc/ipc.go), [`gateway/gateway.go`](https://github.com/kronael/arizuko/blob/v0.13.0/gateway/gateway.go)): `register_group`
  now accepts `fromPrototype=true` to copy this group's `prototype/` directory into a new
  child folder (folder derived from jid); `name` is now optional (defaults to jid); merges
  the former `spawn_group` tool.
- **Agent-runner exits on empty IPC input** ([`container/agent-runner/src/index.ts`](https://github.com/kronael/arizuko/blob/v0.13.0/container/agent-runner/src/index.ts)):
  `waitForIpcMessage` (async Promise wrapper) replaced with synchronous
  `checkIpcMessage`; runner exits immediately when IPC input dir is empty,
  enabling L-chat-bound sessions.

### Changed

- [`gateway/gateway.go`](https://github.com/kronael/arizuko/blob/v0.13.0/gateway/gateway.go): `runAgentWithOpts` variadic `msgID ...string` collapsed
  to plain `msgID string`; 3 call sites updated. Removes optional-string ambiguity.
- [`ipc/ipc.go`](https://github.com/kronael/arizuko/blob/v0.13.0/ipc/ipc.go): `send_reply` handler nil-guard on `SendReply` removed; collapsed
  to single unconditional call (guard was dead — `SendReply` is never nil).
- [`grants/grants.go`](https://github.com/kronael/arizuko/blob/v0.13.0/grants/grants.go): `sortedKeys` uses `sort.Strings` instead of insertion sort;
  `nullStr` deduped to single definition.
- [`auth/jwt.go`](https://github.com/kronael/arizuko/blob/v0.13.0/auth/jwt.go), [`auth/identity.go`](https://github.com/kronael/arizuko/blob/v0.13.0/auth/identity.go): `mintJWT`, `isInWorld` unexported (internal only).
- [`router/router.go`](https://github.com/kronael/arizuko/blob/v0.13.0/router/router.go): `EscapeXml`, `TimeAgo`, `StripThinkBlocks`, `SenderToUserFileID`,
  `ExpandTarget` unexported (internal only).

### Removed

- `store/outbound.go`: deleted (was empty file).
- [`store/tasks.go`](https://github.com/kronael/arizuko/blob/v0.13.0/store/tasks.go): `LogTaskRun`, `ListTaskRuns`, `TaskRun` removed (dead code,
  unused since timed daemon uses direct SQL).
- [`core/config.go`](https://github.com/kronael/arizuko/blob/v0.13.0/core/config.go): `VitePort` field removed (unused).

---

## [v0.12.0] — 2026-03-19

### Added

- **Kanipi skill sync** ([`container/skills/`](https://github.com/kronael/arizuko/tree/v0.12.0/container/skills), [`container/output-styles/`](https://github.com/kronael/arizuko/tree/v0.12.0/container/output-styles)): 6 new
  agent skills (acquire, compact-memories, recall, specs, users, infra), 3 output
  style guides (discord, telegram, email). Agent migrations 015-043 added;
  `MIGRATION_VERSION` bumped 16 → 38. `hello` skill updated to comprehensive format.
  Sync head: fdbac9f.
- **REDACTED instance**: `REDACTED` running. Groups: root, REDACTED, happy.
  Port layout: gated 8081, dashd 8091, web 49165. Telegram bot: REDACTED.

### Changed

- **Compose container naming** ([`compose/compose.go`](https://github.com/kronael/arizuko/blob/v0.12.0/compose/compose.go)): all services named
  `<app>_<daemon>_<flavor>` (e.g. `arizuko_gated_REDACTED`, `arizuko_teled_REDACTED`).
  Applies to built-in services (gated, timed, dashd) and user-defined services
  from `services/*.toml`. Prevents container name conflicts when multiple instances
  run on the same host.
- **Onbod in compose**: `onbod` auto-included when `ONBOARDING_ENABLED=true`.
  Compose sets `ONBOD_LISTEN_ADDR=:8092` to avoid conflict with `dashd` (`:8090`).

### Infrastructure

- **Ansible role** (`core/ansible/roles/arizuko-service/`): systemd unit generation
  from template. Instances declared as `arizuko_instances: [{flavor: REDACTED}, {flavor: REDACTED}]`
  in `host_vars`. Data dir and secrets are NOT managed by Ansible.

---

## [v0.11.0] — 2026-03-19

### Added

- **Google OAuth** ([`auth/oauth.go`](https://github.com/kronael/arizuko/blob/v0.11.0/auth/oauth.go), [`auth/web.go`](https://github.com/kronael/arizuko/blob/v0.11.0/auth/web.go), [`auth/middleware.go`](https://github.com/kronael/arizuko/blob/v0.11.0/auth/middleware.go)):
  `/auth/google` and `/auth/google/callback` routes. Login page gains a
  Google button when `GOOGLE_CLIENT_ID` env is set.
- **Prototype spawning** ([`gateway/spawn.go`](https://github.com/kronael/arizuko/blob/v0.11.0/gateway/spawn.go), [`store/migrations/0010-prototype-spawn.sql`](https://github.com/kronael/arizuko/blob/v0.11.0/store/migrations/0010-prototype-spawn.sql)):
  when a route targets an unregistered folder and the parent group has a
  `prototype/` subdirectory, a child group is auto-created by copying the
  prototype. Groups gain `state`, `spawn_ttl_days`, `archive_closed_days`
  columns. Daily cleanup in `timed` marks idle spawns closed and archives
  them as `.tar.gz`.
- **Episode injection** ([`container/episodes.go`](https://github.com/kronael/arizuko/blob/v0.11.0/container/episodes.go), [`container/runner.go`](https://github.com/kronael/arizuko/blob/v0.11.0/container/runner.go)):
  `episodes/` YAML-frontmatter files in a group folder are read at session
  start and injected as `<episodes>` XML into the prompt.
- **Dashd** ([`dashd/main.go`](https://github.com/kronael/arizuko/blob/v0.11.0/dashd/main.go)): operator dashboard daemon (HTMX, read-only
  SQLite). Pages: status, tasks, activity, groups, memory browser. Auth via
  existing JWT session cookie. Added to Makefile and compose generation.
- **Bot-mention guidance** ([`container/CLAUDE.md`](https://github.com/kronael/arizuko/blob/v0.11.0/container/CLAUDE.md)): agents always respond
  when @mentioned by name, stay silent otherwise.

## [v0.10.0] — 2026-03-18

### Added

- **Topic sessions** ([`gateway/gateway.go`](https://github.com/kronael/arizuko/blob/v0.10.0/gateway/gateway.go), [`store/sessions.go`](https://github.com/kronael/arizuko/blob/v0.10.0/store/sessions.go),
  [`store/migrations/0008-topic-sessions.sql`](https://github.com/kronael/arizuko/blob/v0.10.0/store/migrations/0008-topic-sessions.sql)): `#topic` prefix routes
  messages to isolated sessions within a group. `/new #topic` resets only
  that topic. `sessions` table gains a `topic` column; PK is now
  `(group_folder, topic)`.
- **Prefix routing** ([`router/router.go`](https://github.com/kronael/arizuko/blob/v0.10.0/router/router.go)): new `prefix` route type. `@name`
  dispatches to a named group, `#topic` selects a topic session. Evaluated
  before `pattern` in tier order.
- **Grants engine** ([`grants/grants.go`](https://github.com/kronael/arizuko/blob/v0.10.0/grants/grants.go)): `CheckAction`, `NarrowRules`,
  `MatchingRules`, `DeriveRules`. Rules are derived at container spawn
  ([`container/runner.go`](https://github.com/kronael/arizuko/blob/v0.10.0/container/runner.go)) and injected into `start.json`.
- **IPC grants integration** ([`ipc/ipc.go`](https://github.com/kronael/arizuko/blob/v0.10.0/ipc/ipc.go)): MCP manifest filtered by grants
  rules so agents only see permitted tools. `set_grants`/`get_grants` tools
  added. `delegate_group` calls `NarrowRules` before persisting child rules.
- **Onboarding daemon** ([`onbod/main.go`](https://github.com/kronael/arizuko/blob/v0.10.0/onbod/main.go), [`store/onboarding.go`](https://github.com/kronael/arizuko/blob/v0.10.0/store/onboarding.go),
  [`store/migrations/0009-onboarding.sql`](https://github.com/kronael/arizuko/blob/v0.10.0/store/migrations/0009-onboarding.sql)): state machine
  `awaiting_name → pending → approved/rejected`. Poll loop prompts users,
  validates names, notifies tier-0 operators. `/approve` and `/reject`
  commands handled via `/send` HTTP endpoint. On approval, creates group dir,
  inserts routes, sends welcome system event.

### Changed

- [`gateway/commands.go`](https://github.com/kronael/arizuko/blob/v0.10.0/gateway/commands.go): `cmdText()` strips media placeholders and routing
  prefixes before command detection; `isGatewayCommand()` predicate added;
  `handleCommand()` uses `cmdText()` consistently.
- [`gateway/gateway.go`](https://github.com/kronael/arizuko/blob/v0.10.0/gateway/gateway.go): `processGroupMessages()` filters gateway commands
  from agent context (they are never forwarded to the container);
  `pollOnce()` includes unrouted JIDs when `ONBOARDING_ENABLED` is set;
  `insertOnboarding` hook seeds `onboarding` table for new unrouted JIDs.
- [`store/groups.go`](https://github.com/kronael/arizuko/blob/v0.10.0/store/groups.go): `UnroutedChatJIDs(since time.Time)` returns chat JIDs
  with recent messages that have no entry in the routes table.
- [`container/runner.go`](https://github.com/kronael/arizuko/blob/v0.10.0/container/runner.go): `seedSkills()` seeds `.claude.json` if missing
  (SDK requires it); takes `folder` param for stable userID hash.
- [`core/config.go`](https://github.com/kronael/arizuko/blob/v0.10.0/core/config.go): `OnboardingEnabled bool` field (`ONBOARDING_ENABLED` env).

## [v0.9.1] — 2026-03-17

Channel adapters, flat layout, dead code cleanup, container fix.

### Architecture

- **Flat layout**: services hoisted from `services/` to top-level dirs
  (`gated/`, `timed/`, `teled/`, `discd/`, `whapd/`). Each is a
  standalone program tree.
- **gated split**: gateway daemon is own binary at [`gated/main.go`](https://github.com/kronael/arizuko/blob/main/gated/main.go),
  no longer embedded in [`cmd/arizuko/`](https://github.com/kronael/arizuko/tree/main/cmd/arizuko). `arizuko run <instance>`
  generates compose and runs `docker compose up`.
- **Discord adapter** (`discd/`): Go, ~250 LOC. WebSocket events,
  mention rewriting, file sending. Registers via channel protocol.
- **WhatsApp adapter** (`whapd/`): TypeScript/baileys, ~270 LOC.
  QR auth, session persistence, reconnect. Shows multilang versatility.

### Fixed

- Container hangs 30min after output: timer resets to 5s after final
  output (identified by `newSessionId`), not the full idle timeout.

### Removed

- `mime/` package (never imported)
- `store.AllChats()`, `core.ChatInfo` (unused)
- `router.SpawnFolderName()` and related regexes (unused)

### Docs

- All docs updated for flat layout (no more `services/` prefix)
- Specs: discd/whapd status → running (was planned)
- ARCHITECTURE, README, CLAUDE.md aligned with current code

---

## [v0.9.0] — 2026-03-15

Docker compose orchestration, daemon isolation, comprehensive test
coverage, code refinement.

### Architecture

- **Docker compose deployment**: `arizuko compose <instance>` generates
  docker-compose.yml from `.env` + `services/*.toml`. Systemd runs
  `docker compose up` in foreground.
- **`arizuko run`**: gated-only gateway entrypoint. timed and teled are
  separate containers in the compose stack.
- **Single Docker image**: all five binaries (arizuko, gated, timed,
  teled, discd) built into one image, differentiated by entrypoint.
- **Daemon naming**: compose services use spec names (gated, timed, teled)
  with `container_name` for clean log prefixes.

### Changed

- `arizuko create` generates random CHANNEL_SECRET (was empty)
- `instanceDir()` helper replaces 4 repeated sprintf calls
- `delegateToChild`/`delegateToParent` collapsed into `delegateToFolder`
- `groupByFolder`/`groupJIDs` helpers extracted from duplicated loops
- Dead `"verb"` routing case removed from router
- ipc/auth reclassified as libraries (not daemons) in docs

### Tests

- 21 gateway tests (commands, routing, state, channels, system events)
- 20 container tests (sanitize, mounts, args, settings, output parsing)
- 15 timed tests (migration, fire, cron, concurrent dedup)
- Fixed concurrent test: shared-cache SQLite for in-memory multi-goroutine

### Docs

- CLAUDE.md, ARCHITECTURE.md, README.md aligned with deletions
- Service table shows type (daemon/library)
- Routing rules renumbered (verb tier removed)

---

## [v0.8.0] — 2026-03-15

Microservice architecture. Scheduler extracted to standalone daemon,
schema simplified, dead code removed, specs aligned with code.

### Architecture

- **services/timed/**: standalone scheduler daemon (~150 LOC), polls
  scheduled_tasks, inserts into messages. Zero dependencies on gateway.
  Own migration runner (service name: `timed`).
- **Daemon specs**: gated (9), timed (8), actid (10), auth (11) —
  one spec per daemon with clear table ownership.
- **0-architecture.md**: lean service overview replacing 579-line monolith.

### Breaking: scheduled_tasks schema

- `group_folder` → `owner`
- `schedule_type` + `schedule_value` → `cron` (nullable, NULL = one-shot)
- Removed: `context_mode`, `last_run`, `last_result`
- Removed: `task_run_logs` table
- Migration renumbered (0003-0004)

### Removed

- `scheduler/` package (embedded in gateway, replaced by services/timed/)
- `actions/` package (dead code, unused)
- `store.DueTasks()`, `store.LogRun()`, `store.AllTasks()`,
  `store.UnreportedRuns()`, `store.MarkRunsReported()` (old scheduler methods)
- `container.Input.IsTask` field (dead)
- `core.Task.SchedTyp`, `SchedVal`, `CtxMode` fields (old schema)
- `gateway.formatTaskRuns()` (used removed task_run_logs)

### Changed

- `schedule_task` MCP tool: takes `targetJid`, `prompt`, `cron` (optional).
  No more `schedule_type`/`schedule_value`/`context_mode` params.
- `store.UpdateTask`: consolidated from two SQL queries to one.
- `store.ListTasks`: replaced duplicate `AllTasks()`.

### Tests

- 10 timed daemon unit tests (migration, poll, cron, one-shot, paused, future)
- 12 microservice contract integration tests (schema compat, message insertion,
  task lifecycle, table ownership isolation)
- 16 store task edge case tests (duplicates, nonexistent, empty patch, filters)

### Specs

- Tool names aligned with code: `delegate_group`, `reset_session`,
  `get_routes`/`set_routes`/`add_route`/`delete_route`
- Parameter names: camelCase (`targetJid`, `taskId`)
- actid/auth marked as design (currently inline in gated)

---

## [v0.7.0] — 2026-03-07

Go rewrite. All core gateway functionality ported from TypeScript.
16 packages, ~4,700 LOC Go (vs ~9,400 LOC TS).

### Packages

- **core/** — Config, types (Message, Group, Task, Channel interface)
- **store/** — SQLite persistence (12 tables, WAL mode, PRAGMA user_version migrations)
- **gateway/** — Main loop, message routing, commands (/new, /ping, /chatid, /stop)
- **container/** — Docker spawn, 8 volume mount types, MCP sidecar lifecycle, skills seeding
- **queue/** — Per-group concurrency, stdin piping, circuit breaker (3 failures)
- **router/** — XML message formatting, 5-tier routing rules, outbound filtering
- **ipc/** — File-based request/reply + legacy fire-and-forget, SIGUSR1 wake
- **scheduler/** — Cron/interval/once task runner (robfig/cron), run logging
- **diary/** — YAML frontmatter diary annotations with age labels
- **groupfolder/** — Group path resolution and validation
- **mountsec/** — Mount allowlist validation (blocked patterns, read-only enforcement)
- **runtime/** — Docker binary abstraction, orphan cleanup
- **logger/** — slog JSON handler init
- **cmd/arizuko/** — CLI entrypoint (run, create, group subcommands)

### Features

- Per-chat error tracking with cursor rollback on agent failure
- Forward/reply message metadata (forwarded_from, reply_to_text, reply_to_sender)
- MCP sidecar management (start/stop/settings wiring via Unix sockets)
- Gateway capabilities manifest (.gateway-caps TOML)
- Per-channel output styling (outputStyle in settings.json)
- Diary annotations injected into agent context
- Docker-in-docker path translation via HOST_DATA_DIR/HOST_APP_DIR

### Not ported

- Channel adapters (telegram, discord, whatsapp, email) — Channel interface exists
- Action registry (unified action system with typed schemas)
- Web proxy + auth layer
- MIME enricher (attachment pipeline)
- Slink web channel

---

## TypeScript releases (pre-Go rewrite)

---

## [v0.6.3] — 2026-03-06

### Features

- Media-aware file sending: telegram routes photos/videos/audio/animations
  to native API methods (inline display); whatsapp routes by MIME type
- Diary spec: Stop hook nudge after 100 turns, task tracking in entries,
  terse summary format

### Fixes

- Replace agent error retry loop with circuit breaker (manual retry only,
  warns after 3 consecutive failures per group)
- Telegram: removed dead `method` variable in sendDocument

---

## [v0.6.2] — 2026-03-06

### Features

- Telegram: images (PNG/JPG/GIF/WEBP) sent via `sendPhoto` for inline
  display instead of `sendDocument` (file attachment)

### Fixes

- Agent CLAUDE.md: `send_file` no longer prompts follow-up text description

---

## [v0.6.1] — 2026-03-06

### Fixes

- Container stop: `exec()` → `execFileSync`/`spawn` (no shell anywhere)
- Command handlers: `await` instead of fire-and-forget (race condition)
- Cursor rollback: restore cursor on agent error when no output was sent
  (previousCursor was saved but never used — messages in DB but invisible)
- Routing schema: `.max(200)` on pattern/sender Zod fields (was only
  enforced at runtime, silent failure)
- Sidecar socket cleanup: catch only ENOENT (was `catch {}`)
- Agent container: use `bunx tsc` for build, validate-only compile step

---

## [v0.6.0] — 2026-03-06

### Fixes

- IPC: catch only ENOENT on file cleanup (was swallowing all errors)
- IPC: validate envelope id/type fields, reject malformed requests
- IPC: delete failed files instead of accumulating in errors/ dir
- Routing: cap regex pattern length at 200 chars (ReDoS mitigation)
- Config: validate TIMEZONE via Intl.DateTimeFormat, fallback to UTC
- Sidecar: use spawn() instead of exec() for lifecycle (shell injection fix)

### Features

- **Hierarchical group routing**: parent groups delegate to children via
  routing rules (command, pattern, keyword, sender, default). Authorization
  enforces same-world, direct parent-child only. Max delegation depth 3.
- **Sidecar isolation**: per-group MCP sidecars via `SIDECAR_<NAME>_IMAGE`
  env vars. Socket transport at `/workspace/ipc/sidecars/<name>.sock`.
  Gateway manages lifecycle (start, probe, reconcile settings, stop).
- **Action input validation**: Zod schemas on all actions; malformed
  IPC requests rejected with typed error replies.
- **New actions**: `delegate_group`, `set_routing_rules`
- **Session history**: `session_history` table replaces `sessions`;
  new-session injection includes last 2 previous sessions

---

## [v0.5.0] — 2026-03-06

### Features

- **Action registry**: unified action system — all IPC handlers, MCP
  tools, and commands reference a single `Action` interface with typed
  Zod schemas and authorization. `src/action-registry.ts` + `src/actions/`
- **Request-response IPC**: agents write to `requests/`, poll `replies/`.
  Gateway dispatches through action registry and writes typed replies.
  Fire-and-forget IPC retained for backwards compat during rollout.
- **Tool discovery**: gateway writes `action_manifest.json` at spawn
  time. Agent MCP server reads manifest for dynamic tool registration.
- **Agent MCP self-registration**: agent-written `mcpServers` in
  `settings.json` are merged with built-in `nanoclaw` server.
  Dynamic `allowedTools` includes `mcp__<name>__*` wildcards.
- **Message threading types**: `SendOpts { replyTo }` on Channel
  interface, `replyTo` field on `NewMessage`

### Breaking

- `processTaskIpc` moved from `ipc.ts` to `ipc-compat.ts`
- IPC handlers refactored into `src/actions/` modules

---

## [v0.4.0] — 2026-03-06

### Breaking

- `NANOCLAW_IS_MAIN` env var → `NANOCLAW_IS_ROOT`
- `/workspace/global` mount → `/workspace/share`
- `isMain` removed from `ContainerInput` interface

### Changes

- `isMain` → `isRoot(folder)` — structural check (`!folder.includes('/')`)
  replaces hardcoded `MAIN_GROUP_FOLDER = 'main'` comparison
- `groups/global/` → `groups/<world>/share/` — shared state lives inside
  world root, always mounted (rw for root, ro for children)
- Folder validation allows `/` separator for future hierarchy
- Reserved folder `global` → `share`

---

## [v0.3.0] — 2026-03-06

### Features

- **System messages**: `system_messages` and `sessions` DB tables. Gateway
  enqueues context annotations (new-session history, new-day marker, command
  context) and flushes them as XML before user messages in agent stdin.
- **Session recording**: every container spawn/exit recorded in `sessions`
  table with timing, message count, result, and error. New-session injection
  includes last 2 previous sessions as `<previous_session>` XML elements.
- **Command registry** (`src/commands/`): pluggable handlers replace
  hardcoded telegram commands. `/new` (session reset with continuity),
  `/ping`, `/chatid` shipped. Commands intercepted in message loop before
  agent routing.
- **`reset_session` IPC**: agent can clear its own session via IPC message.
- **Error notification**: on agent error, user receives retry prompt and
  message cursor rolls back. If output was already sent, cursor is preserved
  to prevent duplicate delivery.
- **Agent SKILL.md**: documents system message origins, session history
  access (`~/.claude/projects/`), group configuration files, whisper
  language config. Migrations 005-007.
- **agent-runner CLAUDE.md**: session layout documentation for in-container
  agent.

### Fixes

- System message format corrected (origin+event attributes, no colon).
- Voice transcription label now `[voice/auto→en: ...]` (was `[voice: ...]`).

---

## [v0.2.8] — 2026-03-05

### Features

- Agent self-skill documents session history access (`~/.claude/projects/`)
  and `.whisper-language` group configuration file.
- Migration 005: whisper language config docs. Migration 006: session history.

### Fixes

- System message format corrected in specs/SKILL.md (origin+event, no colon).
- Voice transcription label now `[voice/auto→en: ...]` (was `[voice: ...]`).

---

## [v0.2.7] — 2026-03-05

### Fixes

- **Voice transcription in active sessions**: second voice message in a
  running container session was missing transcription. Root cause: message
  objects fetched before `waitForEnrichments`, then used stale after wait.
  Both dispatch paths (new container + stdin pipe) now re-fetch from DB
  after enrichment completes, so voice/video content is always included.
- IPC drain race: concurrent `drainGroupMessages` calls for same group
  caused duplicate file sends. Fixed with per-group boolean lock.

### Features

- Whisper large-v3 model for better multilingual accuracy.
- Per-group language configuration via `.whisper-language` file.
- Parallel transcription passes: auto-detect + each configured language.
  Output labeled `[voice/auto→{detected}]` or `[voice/{forced}]`.
- Sidecar returns detected language in response; whisper.ts returns
  `WhisperResult { text, language }`.
- Whisper timeout increased to 60s for large-v3 multi-pass.

### Testing

- `src/mime-enricher.test.ts`: 7 tests covering enrichment pipeline,
  race condition (fast-settling enrichment before wait), error swallowing.
- `src/mime-handlers/voice.test.ts`: updated for multi-pass labels and
  `WhisperResult` return type.
- `src/mime-handlers/whisper.test.ts`: updated for `WhisperResult`,
  60s abort timeout.
- `specs/2/2-autotesting.md`: test strategy for all subsystems.

---

## [v0.2.6] — 2026-03-04

### Testing

- `vitest` added as devDependency; `make test` and npm scripts use bare
  `vitest run` (no npx/bunx wrapper)
- `src/config.test.ts`: live-binding assertions for config overrides;
  `_resetConfig()` restores defaults from env in `afterEach`
- `container-runner.ts`: `export let _spawnProcess = spawn` seam allows
  mocking docker without a running daemon
- Fixed container-runner test mocks: missing `HOST_APP_DIR`/`WEB_HOST`
  constants; `readFileSync` mock returning `''` now returns `'{}'`
- `specs/1/b-testing.md`: all testability gaps marked shipped

### Config

- 7 constants changed `const` → `let` in `config.ts`: `SLINK_ANON_RPM`,
  `SLINK_AUTH_RPM`, `WHISPER_BASE_URL`, `VOICE_TRANSCRIPTION_ENABLED`,
  `VIDEO_TRANSCRIPTION_ENABLED`, `MEDIA_ENABLED`, `MEDIA_MAX_FILE_BYTES`
- `_overrideConfig` mutates live bindings directly (was partial)
- `_resetConfig()` added to restore defaults from env; both gated behind
  `NODE_ENV=test`

---

## [v0.2.5] — 2026-03-04

### Gateway

- Fix `hostPath()` to replace `PROJECT_ROOT` instead of `APP_DIR`, fixing
  wrong host mount paths for IPC/session dirs when running inside Docker
- Fix `ipc.ts` file sending: use `HOST_GROUPS_DIR` (host path) instead of
  `GROUPS_DIR` (container-internal path), fixing ENOENT on `sendDocument`

### Skills

- Auto-migration nudge: gateway prepends annotation to agent prompt when
  group skills are behind `MIGRATION_VERSION`
- `MIGRATION_VERSION` bumped to 4

### Specs

- All [`specs/1/`](https://github.com/kronael/arizuko/tree/main/specs/1) marked with shipped/partial/open status
- `specs/1/X-sync.md` rewritten as solved

### Cleanup

- Delete stale `template/workspace/mcporter.json` artifact
- Fix stale template path in [`container/skills/howto/SKILL.md`](https://github.com/kronael/arizuko/blob/v0.2.5/container/skills/howto/SKILL.md)

---

## [v0.2.4] — 2026-03-04

### CLI

- `arizuko config <instance> user list|add|rm|passwd` for local user management;
  passwords hashed with argon2; values passed via env vars to prevent shell injection

### Auth

- `POST /auth/refresh`: token rotation — issues new access + refresh token pair,
  invalidates old refresh token
- `POST /auth/refresh` JWT now carries correct user name (was using sub string)
- OAuth providers deferred to `specs/v3/auth-oauth.md`

### Specs

- `specs/1/3-auth.md`: updated to reflect v1 implementation

---

## [v0.2.3] — 2026-03-04

### Gateway

- Email channel: IMAP IDLE loop with SMTP reply threading, routes to main
  group; enabled by `EMAIL_IMAP_HOST` config
- `send_file` Discord support: `sendDocument` via `AttachmentBuilder`
- `send_file` WhatsApp support: `sendDocument` via baileys document message
- `src/mime.ts`: shared `mimeFromFile()` helper using file-type (magic bytes)
- `email_threads` table in DB: `getEmailThread`, `getEmailThreadByMsgId`,
  `storeEmailThread` for SMTP reply threading
- Explicit `DATA_DIR`/`HOST_DATA_DIR`/`HOST_APP_DIR` env vars replace brittle
  `/proc/self/mountinfo` host-path detection; gateway cwd stays at `/srv/app`

### Agent skills

- Migration 004: enforce `send_file` for file delivery (CLAUDE.md rule);
  `send_file` accepts any `/workspace` path, not restricted to `media/`

---

## [v0.2.2] — 2026-03-04

### Gateway

- Outbound file sending: `send_file` MCP tool lets agents send files to users
  as document attachments (Telegram); IPC `type:'file'` handler with
  path-safety check against GROUPS_DIR
- Session error eviction: on agent error output, session ID is not persisted;
  on error status, the session pointer is removed from DB (JSONL kept on disk)
  so the next retry starts a fresh session rather than re-entering a corrupted one
- Inject `NANOCLAW_IS_MAIN` into agent `settings.json` on every spawn (was
  never set, so agents always saw it as empty)

### Agent skills

- `migrate` skill: replace `/workspace/global` dir-existence check with
  `NANOCLAW_IS_MAIN != 1` check — the dir always exists due to Dockerfile
  mkdir, making the old check unreliable for main-group detection

---

## [v0.2.1] — 2026-03-04

### Agent runner

- Progress updates: every 100 SDK messages, emits last assistant text snippet
  to the channel so users see activity on long runs
- `error_max_turns` recovery: resumes the session with `maxTurns=3` and asks
  Claude to summarise what was accomplished and what remains, then prompts the
  user to say "continue"

---

## [v0.2.0] — 2026-03-04

### Slink web channel

- Added `POST /pub/s/:token` endpoint — web channel for groups registered as `web:<name>`
- Served `REDACTED.js` client widget at `/pub/REDACTED.js`
- Verified JWT signatures (HS256) for authenticated senders
- Added anon/auth rate limiting via `SLINK_ANON_RPM` / `SLINK_AUTH_RPM` config
- Supported `media_url` attachments with MIME type guessing
- Added SSE stream at `/slink/stream` for agent-to-browser push
- Added `slink_token` column on `registered_groups`; added `generateSlinkToken` helper
- Fixed expired JWT treated as anon (now returns 401)
- Fixed slink deduplication and SSE error logging

### Auth layer

- Added auth DB schema: `users`, `sessions`, `oauth_accounts` tables
- Added auth query functions: `createUser`, `getUserByProvider`, `createSession`, etc.
- Added `AUTH_SECRET` config constant for JWT signing
- Added web UI auth spec at `specs/1/3-auth.md`

### Whisper sidecar

- Added self-contained `arizuko-whisper` docker image, deployed via Ansible
- Added `whisperTranscribe` helper with 30s abort timeout
- Updated voice and video handlers to use shared whisper endpoint

### Mime pipeline

- Added attachment enrichment before agent dispatch
- Added handler registry: voice, video, image handlers
- Dispatched handlers in parallel with `allSettled` (partial failure safe)
- Added MIME type detection, file save, and annotation lines

### Workspace and agent identity

- Mounted `/workspace/self` read-only to expose full arizuko source to agent
- Replaced `SOUL.md` with ElizaOS-style `character.json`
- Added per-query field randomisation and global override merge in `character.json`
- Split `web/pub/` as unauthenticated boundary; `/pub/` prefix is public

### Skills and migrations

- Added `self` skill: agent introspection — layout, skills, channels, migration version
- Added `migrate` skill: main-group skill sync + migration runner across all groups
- Added migration system: [`container/skills/self/migrations/`](https://github.com/kronael/arizuko/tree/v0.2.0/container/skills/self/migrations) with versioned files
- Added migration 001: move `web/` root files to `web/pub/` per new layout convention
- Added YAML frontmatter to `web/SKILL.md`
- Updated `info/SKILL.md` to report migration version and warn if migrations pending

### Build

- Added [`container/Makefile`](https://github.com/kronael/arizuko/blob/v0.2.0/container/Makefile) for `arizuko-agent` image builds
- Added [`sidecar/whisper/Makefile`](https://github.com/kronael/arizuko/blob/v0.2.0/sidecar/whisper/Makefile) for `arizuko-whisper` image builds
- Root `make image` now builds only the gateway (`arizuko`)

### Testing

- Added testability seams: `_initTestDatabase`, `setDatabase`, `_overrideConfig`
- Reached 306 tests across 22 files

---

## [v0.1.2] — 2026-03-01

### Added

- Signal-driven IPC: gateway sends SIGUSR1 after writing IPC file; agent
  wakes immediately, falls back to 500ms poll — eliminates busy-waiting

### Fixed

- Race condition in wakeup/timer assignment in agent IPC polling
- `cleanupOrphans` dual-filter restored to OR logic (AND regression in v0.1.1)
- Typing indicator now stops correctly when agent finishes responding
- Extracted `signalContainer` and `scanGroupFolders` helpers to deduplicate
  signal-sending logic

---

## [v0.1.1] — 2026-03-01

### Added

- Skills consolidated into [`container/skills/`](https://github.com/kronael/arizuko/tree/v0.1.1/container/skills); seeded once per group on
  first container run
- Vite web server integrated into gateway startup via IPC restart
- Web app template seeded from [`template/web/`](https://github.com/kronael/arizuko/tree/v0.1.1/template/web) on `arizuko create`
- Group management CLI (`arizuko group list|add|rm <instance>`)
- `hello` and `howto` skills bundled in agent image
- Pre-commit hooks: prettier, typecheck, hygiene ([`.pre-commit-config.yaml`](https://github.com/kronael/arizuko/blob/v0.1.1/.pre-commit-config.yaml))
- Makefile targets: `build`, `lint`, `test`
- Discord channel via discord.js (`channels/discord.ts`)
- Env-based channel toggling: Telegram by `TELEGRAM_BOT_TOKEN`, Discord by
  `DISCORD_BOT_TOKEN`, WhatsApp by `store/auth/creds.json` presence

### Changed

- `TELEGRAM_ONLY` flag removed; channel selection is token/credential-driven
- Unified `ChannelOpts` type across all three channel modules

### Fixed

- Render markdown as HTML in Telegram; keep typing indicator alive during
  long responses
- Agent-team subcontainers cleaned up on gateway startup
- Fallback to script-relative template dir when not running inside container
- Docker-in-docker mount paths and agent container write permissions
- Bootstrap chicken-and-egg: `group add` now creates DB schema if missing
- `appDir` used for skills source path instead of `process.cwd()`

---

## [v0.1.0] — 2026-03-01

Initial arizuko release — nanoclaw fork with Telegram support and
multitenant instance model.

### Added

- Fork of nanoclaw at upstream v1.1.3
- Telegram channel (`channels/telegram.ts` via grammy)
- `arizuko` bash entrypoint: `create`, `group`, and instance-run commands
- Per-instance data layout: `/srv/data/arizuko_<name>/`
- systemd unit file templating via `arizuko create <name>`
- [`container/agent-runner/`](https://github.com/kronael/arizuko/tree/v0.1.0/container/agent-runner) in-container Claude Code entrypoint
- Docker-in-docker host path translation (`detectHostPath()` via
  `/proc/self/mountinfo`)

### Inherited from nanoclaw v1.1.x

- Mount project root read-only (container escape prevention)
- Symlink and path-escape blocking in skills file ops
- `fetchLatestWaWebVersion` to prevent WhatsApp 405 failures
- Host timezone propagation to agent container
- `assistantName` passed to agent (was hardcoded as `'Andy'`)
- Idle preemption correctly triggered for scheduled tasks
