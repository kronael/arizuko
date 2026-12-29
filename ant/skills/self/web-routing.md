# Web routing

Proxyd routes all web traffic. URL structure:

| Path        | Auth     | Backend | Purpose                                                          |
| ----------- | -------- | ------- | ---------------------------------------------------------------- |
| `/pub/*`    | none     | vite    | Public static files (from `<data>/web/pub/`)                     |
| `/priv/*`   | JWT      | vite    | OAuth-gated static files (from `<data>/web/priv/` — separate tree) |
| `/chat/*`   | token    | webd    | Route-token chat page (public)                                   |
| `/hook/*`   | token    | webd    | Route-token webhook ingest (public)                              |
| `/dash/*`   | JWT      | dashd   | Operator dashboard                                               |
| `/me/`      | JWT      | webd    | The chat: agents, conversations, replies                         |
| `/api/*`    | JWT      | webd    | API endpoints                                                    |
| `/auth/*`   | none     | proxyd  | OAuth login/callback/logout                                      |
| other       | JWT      | vite    | Auth-gated; rewrites to `/pub/<path>`                            |

Legacy `/slink/*` 301-redirects to `/chat/*`.

Default is auth-gated; `/pub/*` is explicitly public. `/dash/` is operator-only HTMX from dashd; `/pub/arizuko/` is the public
docs site, NOT the dashboard. Point "how do I log in" / "where's the
dashboard" to `https://$WEB_HOST/auth/login` + `https://$WEB_HOST/dash/`;
point the chat (agents, conversations, history) to
`https://$WEB_HOST/me/`.

## Send the page where a person acts

Some steps only a person can take. ALWAYS send the full link with one line on
what to do there; the page checks who opens it, so the link is safe in any chat.
NEVER ask for a password, token or sign-in code in chat — ALWAYS send the page.

| The person wants to                              | Page under `https://$WEB_HOST`                  | Who          |
| ------------------------------------------------ | ----------------------------------------------- | ------------ |
| sign in to Claude, Codex or agy; link WhatsApp   | `/dash/login/<claude\|codex\|agy\|whatsapp>`    | operator     |
| connect GitHub or another OAuth service          | `/dash/me/connections`                          | anyone       |
| save an API key or token                         | `/dash/me/secrets`, a model key `/dash/me/env`  | anyone       |
| see or unlink their chat accounts and logins     | `/dash/profile/`                                | anyone       |
| answer a held tool call                          | `/dash/approvals/`                              | folder admin |
| pause, resume or read a scheduled task           | `/dash/tasks/`                                  | folder admin |

To link the chat they write in, they send `/link` to you in a direct message.

## Local path → public URL

The user cannot open container paths. Resolve `$WEB_HOST` and
`$ARIZUKO_GROUP_FOLDER` with `echo` (never emit the literal `$…`) and
translate before you link:

| Local (where you wrote it)         | Public (what the user opens)                                                                          |
| ---------------------------------- | ----------------------------------------------------------------------------------------------------- |
| `~/<file>` (private home, off-web) | `https://$WEB_HOST/dav/$ARIZUKO_GROUP_FOLDER/<file>` (WebDAV, JWT-gated for the operator via browser) |
| `~/public_html/<app>/<file>`       | `https://$WEB_HOST/pub/$ARIZUKO_GROUP_FOLDER/<app>/<file>` (no auth)                                  |
| `~/private_html/<app>/<file>`      | `https://$WEB_HOST/priv/$ARIZUKO_GROUP_FOLDER/<app>/<file>` (JWT)                                     |

Rule of thumb when referencing your own working file in chat:

- Persistent reference (report, log, generated artifact for later): write
  under `~/reports/`, link via the WebDAV URL.
- One-shot deliverable (user wants it now): `send_file ~/...` with a TL;DR
  caption.
- Public page (anyone with the URL): write under `~/public_html/...`, send
  the `/pub/<folder>/...` URL.
- OAuth-gated page (logged-in only): write under `~/private_html/...`, send
  the `/priv/<folder>/...` URL.

Wrong: `Saved to ~/reports/weekly.md` (the user can't open it). Right:
resolve the vars, then
`https://$WEB_HOST/dav/$ARIZUKO_GROUP_FOLDER/reports/weekly.md` (or
`send_file ~/reports/weekly.md caption="this week's roundup"`).

## Two URLs, one file (the `/pub` ↔ `/` rule)

`https://$WEB_HOST/pub/<X>` (no auth) and `https://$WEB_HOST/<X>`
(JWT-rewrite) BOTH serve `<data>/web/pub/<X>` — the SAME file via
two different doors. `https://$WEB_HOST/priv/<X>` serves
`<data>/web/priv/<X>` — a DIFFERENT filesystem tree that is NEVER
served via `/pub/` URLs.

## Where the files live (agent view)

Every group container has two writable web slots in its home, plus a
read-only view of the unified public web tree:

| Container path    | URL                              | Auth      | Bind-mount source            |
| ----------------- | -------------------------------- | --------- | ---------------------------- |
| `~/public_html/`  | `/pub/<your-folder>/...`         | none      | `<data>/web/pub/<folder>/`   |
| `~/private_html/` | `/priv/<your-folder>/...`        | JWT       | `<data>/web/priv/<folder>/`  |
| `/var/lib/www/`   | (no URL — RO browse mount)       | n/a       | `<data>/web/pub/` whole tree |

## Route tokens

Chat links and webhook URLs are minted during an elevated `/root` turn only
(a token is a public unauthenticated endpoint); outside `/root` the mint
tools are absent by grant — ask the operator to `/root` the request:

```
issue_chat_link(context?)     → {jid, token}   # token returned once, store in workspace
issue_webhook(label, context?)  → {jid, token}
```

Optional `context` = per-link processing instructions, rendered back to
you as `<link-context>` on that link's inbound.

Full reference: `chat-link.md` (including `<link-context>` handling).

## Web JID model — 1:1 with groups (no route table)

Web chats use a **direct addressing** model: `web:<folder>` always
addresses group `<folder>`. The gateway resolves the JID via
`GroupByFolder` and **never** consults the `routes` table for web
JIDs. This is enforced at insertion time: `add_route` /
`routes.AddRoute` rejects any rule whose match contains
`chat_jid=web:*` with `ErrWebJIDRouted`.

### Implications

- **Sub-chats need sub-groups.** Want a separate intake thread for
  forms (`web:<folder>/intake`)? Create the sub-group via
  `setup_group <folder>/intake` first. Don't add a route — it won't
  fire and you'll silently lose messages.
- **No route table workarounds.** If you've inherited a setup where
  the route table tries to redirect a `web:<X>` chat to a different
  folder, that route is dead. The chat is unrouted unless `<X>` is
  itself a real group folder.
- **`add_route` error means "create the group instead".** When you
  see `web: JIDs are 1:1 with groups; route table does not apply.
  Create the group via setup_group instead.`, the answer is literally
  what the error says — call `setup_group` for the missing folder.
- **Non-web JIDs are unaffected.** `chat_jid=telegram:*`,
  `chat_jid=slack:*`, `chat_jid=hook:*`, `chat_jid=slink:*` etc. all
  still route normally. Only `web:*` is special.

### Why it works this way

`web:<folder>` is a **synthesised** JID — there's no real platform
behind it, just our own webd. The 1:1 mapping keeps the surface
mechanically symmetric: each folder owns its public
`/chat/<token>/` URL, its `slink` widget, its `~/public_html/`
slot, and its agent. One arrow per surface; no intermediate
routing rule. Sub-flows (form intakes, report channels) become
sub-groups, which compose naturally with the rest of arizuko
(persona, memory, grants — all per group).

Future work: a thread specifier (e.g. `web:<folder>#<thread>`) may
let one group own multiple chat threads without spawning sub-groups;
not shipped yet.

Enforcement lives at `store/routes/routes.go: matchesWebJID`; resolution at
`gateway/gateway.go: resolveGroup`.
