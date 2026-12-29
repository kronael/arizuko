# whapd

WhatsApp channel adapter (TypeScript, Baileys).

## Purpose

Bridges WhatsApp Web (Baileys socket) to the router. Only TypeScript
daemon in the repo — Baileys has no Go port. Persists pairing credentials
to `$WHATSAPP_AUTH_DIR`; a fresh install prints a QR code to the log
until scanned.

## Responsibilities

- Pair via QR, maintain Baileys websocket.
- Post inbound as `whatsapp:<jid>` to router; download media.
- Name a person by phone number. WhatsApp also uses a private id (`@lid`); when
  a message carries the number, or the library has stored it from an earlier one,
  whapd posts the number (`stableJid`, `withPhoneNumbers`, `src/inbound.ts`). A
  chat that began under the private id stays under it: messages after the number
  is known open a second chat.
- Handle social-action HTTP surface (see Verb support).
- Back up `creds.json`; recover from `.bak` on crash.
- Hold no outbound queue of its own: `/send` returns 502 when the socket is
  down or the send throws, and routd's durable retry sweep owns the retry.

## Verb support

| Verb        | Status      | Notes                                                                 |
| ----------- | ----------- | --------------------------------------------------------------------- |
| `send`      | native      | `sock.sendMessage(jid, {text})`; honours `reply_to` via `quoted` stub |
| `send_file` | native      | image/video/audio/document by mime sniff                              |
| `typing`    | native      | composing/paused presence with refresher                              |
| `like`      | native      | reaction; `reaction` field selects emoji (default 👍)                 |
| `edit`      | native      | own messages within the WhatsApp 15-min window                        |
| `delete`    | native      | own-message redaction via `{delete: <key>}`                           |
| `forward`   | best-effort | synthesizes a forwarded text (no source jid available to relay)       |
| `quote`     | 501 hint    | use `send` with `reply_to` (Baileys `quoted`)                         |
| `dislike`   | 501 hint    | use `like(reaction='👎')`                                             |
| `post`      | 501 hint    | no public-feed primitive; use `send`                                  |

## Limitations

- No `fetch_history`. Baileys' history sync is unreliable across LID/JID
  translation; the gateway falls back to its local-DB cache.
- `forward` cannot true-relay because Baileys delivers `source_msg_id` only.
- `edit` and `delete` only succeed on bot-authored messages; WhatsApp
  enforces a 15-minute edit window server-side.

## Entry points

- Binary: `whapd/dist/main.js` (built with `tsc`)
- Image: `whapd/Dockerfile`
- Listen: `$LISTEN_ADDR` (code default `:8080`)
- Router registration: `whatsapp:` prefix.

## Dependencies

- `@whiskeysockets/baileys`, `pino`, `qrcode-terminal`
- No Go imports; the `chanlib.Run` pattern is reimplemented in `server.ts`.

## Configuration

| Variable             | Code default                    | Meaning                                                                             |
| -------------------- | ------------------------------- | ----------------------------------------------------------------------------------- |
| `ROUTER_URL`         | required                        | routd URL, normally `http://routd:8080`.                                            |
| `LISTEN_ADDR`        | `:8080`                         | Code listener.                                                                      |
| `LISTEN_URL`         | `http://whapd:8080`             | Advertised callback.                                                                |
| `DATA_DIR`           | empty                           | Base for default auth and ledger directories.                                       |
| `WHATSAPP_AUTH_DIR`  | `/srv/data/store/whatsapp-auth` | With DATA_DIR set, defaults to `DATA_DIR/store/whatsapp-auth`; pairing credentials. |
| `WHAPD_STATE_DIR`    | `/srv/data/store/whapd`         | With DATA_DIR set, defaults to `DATA_DIR/store/whapd`; delivery ledgers.            |
| `AUTHD_URL`          | unset                           | JWKS verification and service-token exchange; unset opens the development gate.     |
| `AUTHD_SERVICE_NAME` | `whapd`                         | Base daemon principal for the exchange.                                             |
| `AUTHD_SERVICE_KEY`  | required with authd             | Bootstrap secret.                                                                   |

whapd does not read `CHANNEL_NAME`, `DYNAMODB_URL`, `LOG_LEVEL`, or OTLP settings.
The registration name is fixed to `whatsapp`. Mount both credential and ledger directories across recreation.

## Outbound dedup

routd re-sends a bot row that stays `pending`, so the same
`idempotency_key` arrives at `/send` and `/send-file` more than once by
design. whapd claims the key in a durable ledger BEFORE calling WhatsApp and
settles it after, so a resend of a delivered key returns the recorded id and
posts nothing.

The ledger is a DIRECTORY OF FILES, one per key, not a database: node:22 has
no stable `node:sqlite`, and the only operation that must be atomic is the
claim — which `open(path, 'wx')` (`O_CREAT|O_EXCL`) already is.

Failure handling is ordering, not error parsing. Baileys exposes no signal
separating "WhatsApp refused it" from "the ack was lost", so whapd never
guesses: it HOLDS the claim on any error after the call and answers `409` on
the next attempt, which routd dead-letters for an operator instead of
double-posting. The transient that would otherwise become a guaranteed
dead-letter is caught earlier — a socket that is not open refuses the send
BEFORE any claim exists, so a routd restart answers 502 with nothing
recorded and the sweep retries freely.

## Health signal

`GET /health` returns 503 while waiting for QR scan or when the Baileys
socket is disconnected. Operators check the container log for the QR
ascii art. whapd serves its own `/health`, and a channel quiet past 5 min
answers 200 `stale`, as chanlib's Go adapters do: a quiet chat is not a dead
link.

## Staying registered

whapd never exits on a failed registration: it retries. A restart loop would
race Baileys' non-atomic writes of `creds.json` and corrupt the session.
whapd copies `creds.json` to `creds.json.bak` and restores the copy when a
crash left the live file empty. After more than 10 failed reconnects in a row it exits,
and the container restart takes over.

## Re-pairing without the log

`POST /v1/pair/start {phone}` links the account to a new device by a pairing
code instead of a QR scan. `GET /v1/pair/status` reports the state: `idle`,
`requesting`, `pending` or `unauthenticated`. Both admit only
`service:dashd`, which serves the operator's page (`verifyPair`,
`src/auth.ts`); every other endpoint admits `service:routd` only.

- **The old link stands until the phone takes the code.** The flow runs on its
  own credentials in `<auth dir>/pairing`. WhatsApp then closes that socket with
  515; whapd moves the new credentials over the old ones and connects, with no
  restart. A refused or expired code changes nothing.
- **The code is returned once**, by `start`. `status` never carries it,
  because anyone who can read `status` could then link a device.
- **One flow at a time.** A second `start` while one is `requesting` or
  `pending` gets 429 at once. The code is valid for 60 s, and the reconnect loop
  is suspended while a flow runs.
- **A start answers within 12 s**, before the dashboard stops waiting at 15 s.
  A code that has not come by then is an error, the attempt's socket ends, and a
  new `start` works.
- **A refusal is an error, not a code.** `start` waits for WhatsApp to accept
  the request, so a code that it returns can link.
- **The number is digits only.** `start` drops a plus sign and spaces.
- **At most 5 starts per rolling hour** per process, then 429 "too many
  attempts". WhatsApp bans a number that makes too many link attempts.
  The count is in memory, and a whapd restart resets it.

The dashboard shows the pair-flow state as its own section (`src/dash.ts`).

## Files

- `src/main.ts` — Baileys socket, creds backup, listen wiring
- `src/server.ts` — HTTP adapter surface
- `src/inbound.ts` — pure inbound-dispatch helpers (unit-testable, sink in main.ts)
- `src/bot.ts` — pair-flow state machine
- `src/client.ts` — router client (register/inject)
- `src/dedup.ts` — outbound dedup ledger (file-per-key claim/settle)
- `src/reply.ts` — reply metadata extraction
- `src/typing.ts` — typing refresh
- `src/log.ts` — slog-style structured logging
- `src/auth.ts` — the ES256 service-token boundary, both halves. Mirrors the Go
  `chanlib.Auth` path: exchange `AUTHD_SERVICE_KEY` at authd for a short-TTL
  `service:whapd` JWT outbound, verify routd's token offline inbound
- `src/dash.ts` — `/dash/whapd/`. The Go adapters get this page from
  `chanlib/dash.go` for free; whapd cannot import chanlib, so this is a second
  implementation of the same page, not a second design. Its capability list
  is declared (`supportedVerbs`), not probed, so keep it in step

## Related docs

- [`chanlib/README.md`](../chanlib/README.md) — the channel protocol and the delivery contract whapd keeps by hand

## HTTP routes and retained inbound

```text
WhatsApp socket ──► whapd ──► routd:8080
routd ──► whapd:8080 ──► WhatsApp socket
whapd ──► authd:8080; credentials and ledgers on disk
```

| Method and path                                         | Access and behavior                                     |
| ------------------------------------------------------- | ------------------------------------------------------- |
| `POST /send`, `/send-file`, `/send-voice`               | `service:routd`; text, multipart attachments, or audio. |
| `POST /typing`, `/like`, `/delete`, `/edit`, `/forward` | `service:routd`; socket actions.                        |
| `POST /quote`, `/dislike`, `/post`                      | `service:routd`; 501 hints.                             |
| `POST /v1/pair/start`, `GET /v1/pair/status`            | `service:dashd`; pairing flow.                          |
| `GET /health`                                           | Public; socket liveness and inbound age.                |
| `GET /dash/whapd/`                                      | Proxyd-attested operator.                               |

There are no store tables, resreg resources, MCP socket, `/openapi.json`, or `/metrics` endpoint.
Baileys auth files, `creds.json`, and `creds.json.bak` live in `WHATSAPP_AUTH_DIR`.
`WHAPD_STATE_DIR/outbound-dedup` holds one JSON record per delivery key.
`WHAPD_STATE_DIR/inbound-pending` holds message payloads before WhatsApp receives the read receipt.
Startup reads retained files once. Successful retain writes maintain an ordered
pending set. Live sends and retries share one serialized transport; each drain
selects the current oldest payload and stops on failure. Pending work retries
after 30 s; an empty ledger owns no timer. Accepted messages leave the ledger
only after successful file removal. A stale acknowledgment cannot remove a
replacement payload. Unreadable recovery data fails startup. Failed retention
withholds the receipt and logs the failure.
Reaction events use the same inbound ledger.

Registration retries forever with a linear 2 s delay per failure capped at 30 s.
The TypeScript client has no periodic registration heartbeat or explicit fetch timeout.
Socket reconnect waits 3 s, doubling to 60 s; successful connection resets the count.
A logged-out session or status 405 keeps the process up and suspends reconnect until re-pairing.
Typing refreshes every 15 s with a 10 minute backstop.

Grep `session invalidated`, `router registration failed, retrying`, `inbound sweep stopped`,
`retaining an inbound message failed`, and `the inbound ledger is unreadable`.
Application logs use the local JSON logger; Baileys logs through pino at warn level.
The health probe does not verify ledger readability or routd delivery.
A live invalidated pairing needs the operator's phone ([BUGS L63 and L42](../BUGS.md)).

Sources: [runtime and env](src/main.ts), [HTTP and health](src/server.ts), [router client](src/client.ts),
[inbound ledger](src/retain.ts), [pair flow](src/bot.ts), [service fragment](../template/services/whapd/whapd.yml).
