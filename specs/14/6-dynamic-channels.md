---
status: draft
---

# Daemon settings

Daemon settings are operator-managed startup overrides. An adapter with missing
credentials must serve its dashboard so an operator can connect it. The host
CLI must also work with every daemon stopped, while the store is available.

## Where it fits

```text
daemon boot ── self-read ──► authd ◄── management ── dashd
                               │
                               ▼
                            writer ◄──────────────── host CLI
                               │
                               ▼
                       settings row + audit row
```

Authd owns the table. The host operator can access its prefix. Adapters use
their service tokens to read through authd. Bootstrap keys, store addresses,
ports, mail hosts and ports, and mail OAuth client settings stay in env.
WhatsApp keeps its pairing flow. A second account requires a host Compose
fragment.

## Management writes pair a checked value with its audit event

```text
read revision ──► check candidate ──► seal secret ──► guarded commit
                                                     ├─ settings
                                                     └─ audit
```

One row per Compose service holds the override map and revision. A missing row
has revision zero. The writer validates the declared key and candidate, then
commits the changed row and one audit event in a revision-guarded batch. The
event records actor, service, key and action. Unset removes the override and
retains the revision even when the map is empty. Unset of an absent override
leaves the row and audit alone.

Telegram calls `getMe`, Discord calls `users/@me`, and Slack calls `auth.test`
before a nonempty bot token is saved. The shared writer uses bounded HTTP
requests. Rejection, platform unavailability and revision conflict leave the
stored row untouched. Email uses local format checks. Emaid reports login
refusals on its page. Authd and the CLI use the instance keyring to seal
secrets.

`arizuko config [-i instance] list [service] | get <service> <KEY> |
set <service> <KEY> [VALUE] | unset <service> <KEY>` opens authd storage
directly. Secret input is stdin. Management output shows source and help, and
shows only whether a secret is set.

The REST resource `daemon_settings` exposes GET on
`/v1/daemon_settings/{service}` and GET, PUT and DELETE on its `/{key}` child.
Only `service:dashd` holds management access. It attests the operator's bare
subject in `X-Operator-Sub` on writes. PUT accepts a JSON string field `value`
of at most 8 KiB. Management errors, response schemas and audit events omit secret values. The resource has
no MCP, export or apply surface.

## Compose identity binds the runtime read

`GET /internal/daemon_settings/{service}` returns the revision and overrides
for that service to its own daemon principal. A variant `<adapter>-<label>`
shares the base adapter's principal and key. Each variant keeps its own row,
`CHANNEL_NAME` and env file. The internal read stays off OpenAPI and ingress
and sets `Cache-Control: no-store`.

One declaration gives daemon, key, secrecy, help, check and default. Compose
delivers every declared key, with the variant suffix taking precedence in the
env file. Compose fragments keep their inline environment precedence. The
env files include `SECRETS_KEY` for authd. Proxyd receives `TRUSTED_PROXIES`
for forward auth. Dashd receives `AUTH_BASE_URL` for the connect redirect.

## Startup resolves values and drains on a saved revision

```text
stored override → startup env → code default
                       revision changes
running process ───────────────────────► drain → exit → Compose restarts
```

S2 resolves stored presence, startup env and code default in that order. An
empty credential override masks env. The four adapters bind HTTP before waiting
for authd, its store or routd. Missing credentials yield HTTP 200 and
`not connected`, with no registration or worker. Slack returns 503 on inbound
webhooks until configured. Configured instances retry unavailable dependencies
with bounded backoff. Only a standalone invocation with neither authd URL nor
service identity uses local env without a self-read.

Every 15 seconds the daemon checks its exact service revision. A changed
revision drains the process and exits nonzero so Compose starts it again.
A failed read keeps the applied settings in use. A failed activation keeps
the HTTP shell running and reports a sanitized fault. Stored secrets stay in
the daemon's configuration in memory. Telegram binds its cursor to
the authenticated bot ID and channel name. It uses a legacy cursor only when
same-bot adoption can be established.

## The dashboard shows applied values

```text
                            ┌─ authd: saved revision and management writes
daemon page → dashd form ───┤
                            └─ daemon: applied revision, values and sources
```

Dashd serves `/dash/settings/{service}/` and links it from the daemon page and
Services hub. The live instance operator role and same-origin proof gate writes.
Dashd uses management for writes and reads the daemon's applied revision,
effective nonsecret values, source and secret set flags through a service-only
endpoint. Show pending when saved and applied revisions differ. Show applied
status unavailable when the daemon cannot report it.

## Setting inventory

| Daemon | Count | Keys |
| --- | ---: | --- |
| teled | 1 | `TELEGRAM_BOT_TOKEN` |
| discd | 1 | `DISCORD_TOKEN` |
| slakd | 3 | `SLACK_BOT_TOKEN`, `SLACK_SIGNING_SECRET`, `SLAKD_USERS_CACHE_TTL` |
| emaid | 7 | `EMAIL_ACCOUNT`, `EMAIL_PASSWORD`, `EMAIL_REFRESH_TOKEN`, `EMAIL_TRUSTED_AUTHSERV`, `EMAIL_TRUSTED_DOMAINS`, `EMAIL_STRICT_AUTH`, `EMAIL_UNVERIFIED_SUBJECT_PREFIX` |
| routd | 10 | `OBSERVE_WINDOW_MESSAGES`, `OBSERVE_WINDOW_CHARS`, `ENGAGEMENT_TTL`, `SEND_DISABLED_CHANNELS`, `SEND_DISABLED_GROUPS`, `ONBOARDING_PLATFORMS`, `TTS_ENABLED`, `TTS_VOICE`, `TTS_MODEL`, `TTS_TIMEOUT` |
| runed | 1 | `RUNED_SHUTDOWN_GRACE` |
| onbod | 2 | `ONBOARDING_GREETING`, `ONBOARD_POLL_INTERVAL` |
| googd | 1 | `GDRIVE_POLL_INTERVAL` |

## Module map

| Step | Files | Responsibility |
| --- | --- | --- |
| S1 | `settings/definitions.go`, `settings/platform.go` | Declare 12 adapter keys and validate candidates. |
| S1 | `settings/store.go`, `store/schema/entities.go` | Prepare the entity, read snapshots and commit revision-guarded writes with audit. |
| S1 | `cmd/arizuko/config.go`, `cmd/arizuko/main.go`, `cmd/arizuko/store.go` | Open the store directly, read secret stdin and include settings in instance removal. |
| S1 | `authd/settings_resource.go`, `authd/http.go`, `authd/storage.go` | Serve management and internal self-read with the instance keyring. |
| S1 | `resreg/resources/daemon_settings.go`, `resreg/resources/names.go`, `resreg/resreg.go`, `resreg/openapi.go` | Mount REST requests and document their schemas. |
| S1 | `compose/compose.go`, `compose/settings_env_test.go` | Deliver declared env keys and pin the env file delta. |
| S1 | `settings/store_test.go`, `authd/settings_resource_test.go`, `cmd/arizuko/config_test.go` | Verify platform checks, revision fencing, audit, access and offline CLI operation. |
| R8 | `compose/daemon_env_test.go`, `compose/compose.go`, `template/services/` | Match Go daemon env readers to generated env files and Compose service environments. |
| S2 | `settings/`, `chanlib/`, `teled/`, `discd/`, `slakd/`, `emaid/`, `template/services/` | Resolve and apply settings, serve idle adapters and bind Telegram cursor to bot ID. |
| S2 | `dashd/`, `chanlib/` | Serve the common settings page and link to it. |
| S3 | `settings/`, `routd/`, `runed/`, `onbod/`, `googd/` | Enroll the other 14 keys. |
| S3 | `tests/components/`, operator docs, `CHANGELOG.md` | Verify with fake platforms and the test store. Document setup and the env delivery change. |
