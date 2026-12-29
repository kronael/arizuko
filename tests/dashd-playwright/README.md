# dashd-playwright

End-to-end Playwright coverage for the operator dashboard (`dashd`).
Drives the real HTML routes/groups/memory/activity/status surface — no
mocks, no proxyd in front.

## What it covers

Every `/dash/` surface dashd mounts. One spec per surface:

| spec                     | surface                                                                                     |
| ------------------------ | ------------------------------------------------------------------------------------------- |
| `read-only.spec.ts`      | portal, status, activity, memory (browse + PUT/DELETE `MEMORY.md`)                          |
| `nav.spec.ts`            | the top nav and the portal tiles — that every page is _reachable_, not just that it renders |
| `routes.spec.ts`         | `/dash/routes/` list, add, PATCH, delete, 404                                               |
| `groups.spec.ts`         | list, create, settings render/save/reload, delete                                           |
| `grants.spec.ts`         | per-group grants list, add, revoke                                                          |
| `tools.spec.ts`          | `/dash/groups/{folder}/tools` MCP tool browser                                              |
| `tasks.spec.ts`          | `/dash/tasks/` list, create, partial refresh                                                |
| `invites.spec.ts`        | one-time link on create, ref-only on read, revoke                                           |
| `tokens.spec.ts`         | route-token list + revoke (dashd does not mint)                                             |
| `approvals.spec.ts`      | `/dash/approvals/` HITL queue, verdict forwarding, `?id=` deep link                         |
| `operator-reads.spec.ts` | audit, usage, packages                                                                      |
| `engagement.spec.ts`     | engaged windows + force-disengage                                                           |
| `control-planes.spec.ts` | routd's own `/dash/routd/` page in the dash shell, its refusal, phone and dark rendering   |
| `services.spec.ts`       | the services hub and its built/unbuilt tile rules                                           |
| `secrets.spec.ts`        | `/dash/me/secrets` CRUD                                                                     |
| `env.spec.ts`            | `/dash/me/env` model-key CRUD + the allow-list                                              |
| `connections.spec.ts`    | `/dash/me/connections`                                                                      |
| `profile.spec.ts`        | `/dash/profile/`                                                                            |
| `davd.spec.ts`           | the `/dav/{folder}/` links                                                                  |
| `layout.spec.ts`         | phone reflow of every page (375 and 320 px), stacked table cells, contrast in both themes, focus, field labels |
| `shots.spec.ts`          | before/after screenshots (off unless `SHOTS_DIR` is set)                                    |
| `auth.spec.ts`           | unauth 401, signed non-admin 403, signed admin 200/303                                      |

Not covered here: the `/dash/<daemon>/` pages of runed, proxyd, onbod, webd and
the adapters. Those daemons are not booted; their pages render through
`theme.Shell` and have Go tests. proxyd's own page needs a signed-in user's
session, which the suite cannot make. `services.spec.ts` asserts a tile links
exactly when proxyd's route table (the stub's) names its `/dash/<daemon>/`.

## How auth works in tests

dashd trusts the `X-User-Sub` header — proxyd is the upstream signer in
production. Tests inject the header directly via Playwright's
`extraHTTPHeaders`. The seed binary writes a single operator grant
(`testadmin` → `admin` on scope `**`); any other sub (e.g. `testuser`)
is signed-in-but-unauthorised.

## Run

```bash
cd tests/dashd-playwright
npm ci                                     # one-time, pinned to the chat suite's Playwright
npx playwright install chromium            # one-time; PLAYWRIGHT_BROWSERS_PATH=$HOME/.cache/ms-playwright
npx playwright test                        # headless
npx playwright test --headed               # debug
```

Or, from the repo root: `make test-dash`.

## Infra

`global-setup.ts` does the heavy lifting per `npx playwright test` run:

1. Builds the seed, dashd, routd, authd and `store/` binaries into `./tmp/`.
2. Starts `store/`: the store tests' own container (`docker`, or `sudo docker`),
   and takes its endpoint environment from the one JSON line it prints.
3. `mkdtemp` a throwaway `DATA_DIR` under `$TMPDIR`.
4. Runs the seed binary: declares the owners' entities, inserts the `inbox`
   group + a sample route + a sample message + a `MEMORY.md`, grants
   `testadmin` operator (`acl.scope = '**'`).
5. Starts the real routd on that store: it owns the groups, routes, tasks,
   messages and grants every page reads.
6. Starts the real authd on that store and mints from it the `service:proxyd`
   token proxyd attaches to what it forwards.
7. Starts the stub upstream (`stub-upstream.ts`). dashd's `ROUTER_URL`,
   `RUNED_URL`, `PROXYD_URL` and `ONBOD_URL` point at it. It answers the
   fixtures a spec must control (held approvals, audit rows, engagement,
   proxyd's route table) and passes every other path to the real routd.
8. Spawns dashd with `DATA_DIR`, `HOST_DATA_DIR`, `HOST_APP_DIR=<repo>`,
   `ARIZUKO_DEV=true`, `DASH_PORT=:<free>`, polls `/health`, and stashes the
   pids, port and dataDir in `.test-state.json`.

`global-teardown.ts` reads the state file, SIGTERMs dashd, routd, authd and the store
(which removes its container), deletes the temp `DATA_DIR` and the state file.

`/dash/<daemon>/` pages are served by the daemons, not dashd: `control-planes.spec.ts`
opens routd's own page on `DASHD_ROUTD_URL` and authd's on `DASHD_AUTHD_URL`. The
other daemons' pages are covered by their Go tests.

### Screenshots

`shots.spec.ts` is off unless `SHOTS_DIR` is set:

```bash
SHOTS_DIR=/path/to/shots SHOTS_TAG=after npx playwright test shots
```

It writes every dash page at 1440 and 375 px, light and dark, as
`<tag>-<page>-<width>-<theme>-<who>.png`.

Tests run serial (`workers: 1`) — they share one dashd + sqlite, and
each writes/cleans its own rows.

## Known limits

- Folder names with `/` (e.g. `solo/inbox`) can't be addressed via the
  `/dash/groups/{folder}/...` handlers because Go's mux path-value
  matches a single segment. The suite uses flat `inbox` for that reason.
- **dashd's transit guard is off.** `AUTHD_URL` is left unset for dashd on
  purpose: setting it builds dashd's key set, which turns `guard` on, and every
  request would then need the `service:proxyd` bearer. So the suite exercises
  dashd's own authz (X-User-Sub / X-User-Groups) but not proxyd's transit proof,
  and `/dash/authd/`'s data on dashd's pages is covered on its unreachable path
  only. authd's own page runs with its guard on.
