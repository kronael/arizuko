# discd

discd connects Discord gateway events and REST actions to routd. It owns `discd.*` delivery, attachment, and retention entities.
The gateway replays nothing across a new session, so discd keeps its own catch-up cursor and retains failed inbound deliveries in its own store.

[Architecture](../ARCHITECTURE.md) covers the system; [channel protocol](../chanlib/README.md) defines the shared wire format.

```text
Discord gateway ──► discd ──► routd:8080
routd ──► discd:8080 ──► Discord REST
discd ──► authd:8080 and the store
```

## HTTP interfaces

| Method and path                                                                                          | Caller and behavior                                                           |
| -------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------- |
| `POST /send`, `/send-file`                                                                               | routd; text or multipart file delivery with an optional `idempotency_key`.    |
| `POST /send-voice`, `/typing`                                                                            | routd; audio upload or activity indicator.                                    |
| `POST /post`, `/like`, `/delete`, `/forward`, `/quote`, `/dislike`, `/edit`, `/pin`, `/unpin` | routd; platform actions. Unsupported actions return 501.                      |
| `GET /health`                                                                                            | Public platform status and pending inbound count.                             |
| `GET /dash/<daemon>/`                                                                                    | Operator page; compose supplies the daemon name through `AUTHD_SERVICE_NAME`. |
| `GET /files/<id>`                                                                                        | routd bearer; resolves `file_urls` and proxies the Discord attachment.        |
| `GET /v1/history?jid=<jid>&before=<RFC3339>&limit=<n>`                                                   | routd bearer; Discord history. Default limit 100.                             |

The standard adapter routes use `chanlib.Auth`: only `service:routd` passes when `AUTHD_URL` is set.
The dashboard accepts the proxyd-attested operator identity.
The Go entry point requires `AUTHD_URL` and `AUTHD_SERVICE_KEY` even though the shared handler supports an open development gate.
This daemon mounts no resreg resources, MCP socket, `/openapi.json`, or `/metrics`.
Agent messaging tools run in routd and call these HTTP routes.

Startup registration, store setup, or listener failure exits the process.
The router client registers again every 3 minutes and tries inbound delivery twice, with a 500 ms wait between attempts.
Each router HTTP call has a 60 s timeout. Graceful HTTP shutdown allows 10 s.
`/health` returns 503 for a disconnected platform and 200 for connected or `stale` status.
A failed pending-count read logs `health: pending inbound count failed`; it does not change the HTTP status.
A healthy adapter does not prove routd accepted messages.

## State and delivery

`StoreReach["discd"]` opens only `discd`. The persistent attachment mapping survives restarts.
Multipart uploads use temporary files; discd owns no persistent workspace directory.
JIDs are `discord:<guild>/<channel>` or `discord:dm/<channel>`.
A message in a public, private or announcement thread carries the parent channel JID and the thread ID as `topic`.

| Entity            | Contents                                                                 |
| ----------------- | ------------------------------------------------------------------------ |
| `outbound_dedup`  | Delivery key, inflight claim, settled platform ID.                       |
| `inbound_pending` | Retained inbound payload and retry schedule, where retention is enabled. |
| `file_urls`       | Opaque attachment IDs and platform download URLs, where used.            |
| `ack_marks`       | Per-chat acknowledgement reaction and expiry, where used.                |
| `inbound_cursors` | Per channel or thread JID, the newest Discord message ID routd accepted. |

The adapter creates the first four through `chanlib.OpenAdapterStore` and `inbound_cursors` from [`discstore`](discstore/discstore.go).
`/send` and `/send-file` deduplicate keyed deliveries. Other verbs do not use that ledger.
An uncertain platform outcome keeps the claim; another attempt returns 409 for operator review.
A proven non-delivery can release the claim. Store failure refuses a keyed send before a platform call.

## Configuration

Defaults below come from the Go code. Container fragments set `LISTEN_ADDR=:8080` and advertise the compose service on port 8080.

| Variable                                     | Code default          | Meaning                                                                                          |
| -------------------------------------------- | --------------------- | ------------------------------------------------------------------------------------------------ |
| `DISCORD_TOKEN`                              | required              | `Bot <token>` for a bot; a bare token selects user mode.                                         |
| `ROUTER_URL`                                 | required              | routd base URL.                                                                                  |
| `CHANNEL_NAME`                               | `discord`             | Registration name; prefix stays `discord:`.                                                      |
| `LISTEN_ADDR`                                | `:8080`               | Code listener.                                                                                   |
| `LISTEN_URL`                                 | `http://discord:8080` | Advertised address; compose uses `http://discd:8080`.                                            |
| `ASSISTANT_NAME`                             | empty                 | Name substituted for bot mentions in inbound text.                                               |
| `MEDIA_MAX_FILE_BYTES`                       | `20971520`            | Maximum proxied attachment size in bytes.                                                        |
| `AUTHD_URL`                                  | required              | authd URL, normally `http://authd:8080`; JWKS and service-token exchange.                        |
| `AUTHD_SERVICE_KEY`                          | required              | Bootstrap secret exchanged for a service JWT.                                                    |
| `AUTHD_SERVICE_NAME`                         | channel name          | Exchange as the base daemon name; compose sets this explicitly. Also selects the dashboard path. |
| `DYNAMODB_URL`                               | required              | Store endpoint; tables use the daemon's fixed prefix.                                            |
| `AWS_REGION`                                 | `us-east-1`           | Store signing region.                                                                            |
| `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` | required              | This daemon's store identity.                                                                    |
| `STORE_CA`                                   | unset                 | Base64 PEM certificate for the store endpoint; unset uses system trust.                          |
| `ARIZUKO_INSTANCE`                           | unset                 | Observability instance label.                                                                    |
| `LOG_LEVEL`                                  | `info`                | JSON stderr log level: debug, info, warn, error.                                                 |
| `OTEL_EXPORTER_OTLP_ENDPOINT`                | unset                 | Optional OTLP log export; see [obs](../obs/README.md).                                           |

## Loops and failure diagnosis

Inbound retention sweeps every 15 s, up to 50 due rows per sweep.
The shared retry policy
sets failure classification, count, deadline and notice.
Permanent or exhausted failures remain held without a due pointer.
The health backlog count includes those stopped payloads.
If the router and retention store both fail, no durable queue holds that event.
Grep `Retry scheduled`, `Automatic retries stopped`, and `inbound retention unavailable`.

Discordgo manages gateway reconnection. A disconnected gateway makes `/health` return 503.

### Catch-up

Each inbound message routd accepts advances its channel's cursor; a thread is its own channel, keyed `discord:<guild>/<thread>`.
The cursor never moves back. A resumed session gets its missed events from Discord, so only a new session catches up.
`Ready` covers the guilds it carries and every DM with a cursor; each `GuildCreate` covers that guild's channels and active threads.
A channel with a cursor and a newer `last_message_id` gets one page (100) of messages after the cursor, oldest first, through the live inbound path.
routd drops a `(chat, id)` it already holds, so an overlap is harmless. A channel without a cursor is never fetched, so old history never arrives as new.
More than 100 missed messages in one channel lose the rest. A thread created during the outage has no cursor and is not caught up.
Grep `discord catch-up`, `discord catch-up fetch failed` and `cursor not advanced`.

Typing refreshes every 4 s and stops after 10 minutes. The request's `topic` is
the thread, so typing shows in the thread channel for a thread turn and in the
parent channel for a root turn; each is its own indicator.
Connected inbound silence over 5 minutes reports `stale` with HTTP 200.
Grep `discord auth failed`, `discord connect failed`, and `adapter store open failed`.
Group mentions and replies to the bot carry `mention`; other group messages carry `message`.
Text sends split at 2000 characters. A thread send can create a thread from `thread_root`.

## Limits and verification

Advertised verbs: text, file, voice, typing, history, edit, quote, delete, pin, reaction, buttons, thread root, thread ID, and thread title (a new thread needs a title).
Forward, post, and dislike return 501 hints. Bulk unpin returns a hint.
User mode omits gateway intents. Platform permissions and live reconnection behavior need a real Discord account.
Per-chat session partitioning remains a design question ([BUGS L86](../BUGS.md)).

Sources: [entry point](main.go), [gateway and actions](bot.go), [file proxy](server.go), [retention](../chanlib/inbound.go); [shared runtime](../chanlib/run.go), [router client](../chanlib/chanlib.go),
[HTTP handlers](../chanlib/handler.go), [store reach](../store/schema/owner_reach.go).
