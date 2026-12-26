---
status: shipped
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

Telegram calls `getMe`, Discord checks the current user, and Slack calls `auth.test`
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
of at most 8 KiB in the request body. Authd bounds the JSON body and refuses
query strings and unknown fields. Management errors, response schemas and audit
events omit secret values. The resource has no MCP, export or apply surface.
Dashd and the CLI check installed variants. Authd checks the daemon kind and key.

## Compose identity binds the runtime read

`GET /internal/daemon_settings/{service}` returns the revision and overrides
for that service to its own daemon principal. A variant `<adapter>-<label>`
shares the base adapter's principal and key. Each variant keeps its own row,
`CHANNEL_NAME` and env file. The adapter uses the Compose hostname in
`LISTEN_URL` to select its row. Compose passes installed variant names to dashd
for the settings index and applied reads. The internal read stays off OpenAPI and ingress
and sets `Cache-Control: no-store`.

One declaration gives daemon, key, secrecy, help, check and default. Compose
delivers every declared key, with the variant suffix taking precedence in the
env file. Compose fragments keep their inline environment precedence. The
env files include `SECRETS_KEY` for authd. Product manifests leave managed
credentials to the settings declaration. Proxyd receives `TRUSTED_PROXIES`
for forward auth. Dashd receives `AUTH_BASE_URL` for the connect redirect.

## Startup resolves values and restarts on a saved revision

```text
stored override → startup env → code default
                       revision changes
running process ───────────────────────► shutdown → nonzero exit → Compose restarts
```

The daemon resolves stored presence, startup env and code default in that order. An
empty credential override masks env. The CLI allows this with empty stdin.
Dashd refuses an empty secret on Save. Disable saves an empty override when
an env secret is in force. Clear removes the override. The four adapters bind
HTTP before waiting for authd, its store or routd. Missing credentials yield HTTP 200 and
`not connected`, with no registration or worker. Slack returns 503 on inbound
webhooks until configured. Configured instances retry unavailable dependencies
with bounded backoff. A failed self-read leaves the HTTP shell waiting for
authd. A successful read with revision zero uses the env and defaults. Authd has no
daemon startup dependency. Routd and onbod wait for authd's settings read
before opening their listeners. Runed reads `RUNED_SHUTDOWN_GRACE` from its
environment.

Every 15 seconds the daemon checks its exact service revision with a bounded
`HEAD /internal/daemon_settings/{service}` request. A changed revision
starts shutdown and the process exits nonzero so Compose starts it again.
Routd continues all work while it waits for the active turn count to reach
zero. It checks the count on a short tick and then uses the SIGTERM shutdown
path. Onbod finishes its poll and drains HTTP.
A failed read keeps the applied settings in use and logs once per outage.
An adapter deregisters and stops a failed start attempt before retrying with
bounded backoff. A refused credential waits for a new revision. The HTTP
shell reports the current wait. Stored secrets stay in
the daemon's configuration in memory. Telegram binds its cursor to
the authenticated bot ID and channel name. It uses a legacy cursor only when
the authenticated bot ID matches the bot ID in the host env token.

## The dashboard shows applied values

```text
                            ┌─ authd: saved revision and management writes
daemon page → dashd form ───┤
                            └─ daemon: applied revision, values and sources
```

Dashd serves `/dash/settings/` and `/dash/settings/{service}/`. The daemon page
and Services hub link to settings. The live instance operator role and a
matching Origin gate writes.
Dashd uses management for writes and reads the daemon's applied revision,
effective nonsecret values, source and secret set flags through a service-only
endpoint, `GET /internal/daemon_settings/applied`, open to `service:dashd`.
The page shows a pending revision when the saved and applied revisions differ.
Each field compares its own source and value. Secret fields compare only source
and presence. The page shows saved values or defaults when the daemon cannot
report applied settings. A rejected form shows the message at its field and
keeps the submitted text for non-secret fields. The routd page says a change
applies when no agent turn is running.

## Setting inventory

`arizuko config list` reads the inventory in `settings/definitions.go`.
Compose's guard verifies every declared key has a reader and delivery.

## Module map

| Step | Files | Responsibility |
| --- | --- | --- |
| S1 | `settings/definitions.go`, `settings/platform.go` | Declare 12 adapter keys and validate candidates. |
| S1 | `settings/store.go`, `store/schema/entities.go` | Prepare the entity, read snapshots and commit revision-guarded writes with audit. |
| S1 | `cmd/arizuko/config.go`, `cmd/arizuko/main.go`, `cmd/arizuko/store.go` | Open the store directly, read secret stdin and include settings in instance removal. |
| S1 | `authd/settings_resource.go`, `authd/http.go`, `authd/storage.go` | Bound and validate management requests. Serve internal self-read with the instance keyring. |
| S1 | `resreg/resources/daemon_settings.go`, `resreg/resources/names.go`, `resreg/resreg.go`, `resreg/openapi.go` | Mount REST requests and document their schemas. |
| S1 | `compose/compose.go`, `compose/daemon_env_test.go` | Deliver declared env keys and check variant precedence. |
| S1 | `settings/store_test.go`, `authd/settings_resource_test.go`, `cmd/arizuko/config_test.go` | Verify platform checks, revision fencing, audit, access and offline CLI operation. |
| R8 | `compose/daemon_env_test.go`, `compose/compose.go`, `template/services/` | Match Go daemon env readers to generated env files and Compose service environments. |
| S2 | `settings/runtime.go`, `settings/store.go`, `authd/settings_resource.go` | Resolve values and sources, expose the saved revision and watch it without returning secrets on each check. |
| S2 | `chanlib/run.go`, `chanlib/chanlib.go`, `chanlib/dash.go`, `chanlib/handler.go` | Bind HTTP, retry dependencies and start failures, report state and applied revision, and drain on a revision change. |
| S2 | `teled/main.go`, `teled/bot.go`, `discd/main.go`, `slakd/main.go`, `slakd/bot.go`, `emaid/main.go`, `emaid/imap.go`, `emaid/server.go`, `emaid/smtp.go`, `settings/platform.go` | Read the adapter keys, keep missing or refused credentials visible, and bind Telegram's cursor to the authenticated bot. |
| S2 | `dashd/settings.go`, `dashd/main.go`, `dashd/upstream.go`, `dashd/services.go`, `compose/compose.go`, adapter and atlas `arizuko.yml` manifests | Link routed status pages. Show saved and applied field states, and write through authd as the operator. |
| S2 | `settings/runtime_test.go`, `chanlib/settings_test.go`, `teled/bot_test.go`, `dashd/settings_test.go` | Verify value sources, waiting, refusal, restart, cursor isolation and operator forms. |
| S3 | `settings/definitions.go`, `settings/runtime.go`, `compose/daemon_env_test.go`, `compose/compose.go` | Declare, normalize and deliver the remaining settings. Guard readers and service identities. |
| S3 | `routd/cmd/routd/main.go`, `onbod/main.go`, `googd/main.go` and daemon pages | Load and report settings. Restart on change. |
| R9 | `routd/cmd/routd/main.go`, `routd/loop.go`, `routd/loop_shutdown_test.go`, `dashd/settings.go` | Keep dispatch running while a revision is pending, then restart when there are no active turns. Explain the wait on the settings page. |
| S3 | `dashd/settings.go`, `cmd/arizuko/config.go` | Block empty secret form saves and explain intentional empty CLI overrides. |
| S3 | `tests/components/daemon_settings_test.go`, `packages/` manifests, operator docs, `CHANGELOG.md` | Verify using fake Telegram and the test store. Document setup and env delivery. |
