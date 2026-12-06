---
status: shipped
---

# specs/7/26 — consolidate work into the daemon that owns it

Consolidation removes a process when an existing daemon can reuse its work.
proxyd serves the web files; routd runs the task ticker.
The package lifecycle is [EXTENDING.md](../../EXTENDING.md#installing-packages).
There is no requirement for one binary or one core process.
Storage remains external (`INSTALL.md` § "The store server holds every table of the instance").

## Implementation status

vited and timed are gone. proxyd serves the web files (`proxyd/static.go`), and
routd runs the task ticker (`routd/schedule.go`). `proxyd/static_test.go` covers
the serving, redirect, containment and deny rules. `routd/schedule_test.go`
covers firing, retry, identity, shutdown and recovery order.
`TestScheduleRestartRefiresClaimedTask` kills the router between a claim and
its re-arm: the restarted router fires the task again under the same
`sched-<taskID>@<scheduled-time>` identity, keeps one message and completes
the task. The fire carries the scheduled instant, so the store drops the
repeat (BUGS `L819`, fixed).

Checks 1 to 3 have tests. Check 1: `TestGenerateHasNoViteOrTimedDeployment`
(`compose/compose_test.go`) finds no vite or timed name in the generated
deployment, and `Dockerfile`, `Makefile` and `.gitignore` name neither. Check 2:
`proxyd/static_test.go`, with `TestStaticFilesContentTypeAndRange` for MIME types
and ranges. Check 3: `TestStaticFilesChangeOnDiskWithoutReload`.

Checks 1 and 5 passed live on 2026-11-29, on the throwaway instance `p7test`
(release `v0.75.32`, `aa4c7b371492a91602391cc821198adebf5efbaa`, rootfs
`rootfs-d754d42218d1`, KVM guests, pi on `openai-codex/gpt-6.1-sol`):

- Check 1, same run. The generated compose holds authd, routd, runed, webd,
  proxyd, dashd, onbod and davd, and no vite or timed name. proxyd answered
  `GET /pub/p7check/` 200 `text/html` with the file written on disk, and
  `/pub/p7check` 301 to the slash form. The one-shot tasks `p7-oneshot` and
  `p7-oneshot-2` fired at their `next_run` (the second after a router
  restart) as `sched-p7-oneshot@2026-11-29T13:36:18Z` and
  `sched-p7-oneshot-2@2026-11-29T14:05:16Z`, status `completed`, and the
  fired turn ran in a guest that exited 0.
- Check 5. `arizuko package add /srv/data/p7test-pkgs/fake` installed an
  outside package whose `bin/fake` is the static handler of
  [57-group-handler](57-group-handler.md); a group with `agent: fake` ran it in
  a KVM guest and replied. The four items of
  [8/60-minimum-arizuko](../8/60-minimum-arizuko.md) passed: a pi turn in
  `main` wrote `~/p7-file.txt` and the operator read it with
  `GET /dav/main/p7-file.txt` (200, the same bytes); `send` to the granted
  `fake` returned `ok` and fake's handler ran (trigger `delegate`; the
  fixture then replies to its input chat, `main`, which has no route, so that
  turn exited 1 and retried), while
  `send` to `other` returned "forbidden: send on other is outside main's
  granted scope"; a skill the turn wrote was read by name in the next turn's
  fresh session, which replied its word `P7W-f5a95a0d`, a word the writing
  turn never saw.

**Decided 2026-12-01: no per-fold memory comparison, and no saving is
claimed.** § Contract asked for a before sample with identical packages, data
and build. No build with vited and timed (v0.75.4 or older) exists on the
host, and rebuilding one to sample it costs an old image, an old store schema
and a second throwaway instance for one number. The folds are accepted on what
they remove: two processes, their images, their service keys and their docs
(checks 1 to 6). The after sample on `p7test`, `docker stats` every 10 s over
two pi turns and three fake turns (51 samples): proxyd 6.6-8.5 MiB, routd
18.8-21.6 MiB, runed 18.5 MiB idle and 436 MiB with a guest, the other five
daemons 0.7-13.7 MiB each.

The owner keeps onbod and dashd as separate processes (2026-11-15, BUGS `L688`, `L689` ruled
won't-do). Their folds need no measured saving, and nothing here builds them.

## Memory savings decide which processes to fold

The owner supplied these measurements from `sudo docker stats` on 2026-11-07:
krons used about 342 MiB; nine small Go daemons together used 112.6 MiB,
about 12.5 MiB each. Those were runed, proxyd, authd, timed, two teled,
onbod, webd and dashd. Merging all nine has an estimated saving of 60–80 MiB,
not a measured result.

The larger costs were routd at 103 MiB on krons and 389 MiB on sloth,
vited at 92 MiB and 44 MiB respectively, and shared extenddb.service at
4,076 MiB. The shared store figure is host-wide, not a per-instance saving.
The deployed revision was not supplied with these measurements.
Code pointers below were checked at `e3ff575308c94a162f3c7e961863b4880bf411fa`.

Vited supplies static serving and reload machinery (`ant/vite.config.js:1`).
The owner drops reload entirely. timed owns no database; its loop polls routd
at `timed/split.go:244`, while routd already claims tasks at `routd/server.go:697`.
These folds remove duplicated runtime overhead and keep the existing owners.
Optimizing extenddb or routd needs a separate measured cause, not a broad merge.

## Two folds preserve the useful process boundaries

```text
browser ──► proxyd (changed) ── read-only mount (new) ──► web files

startup / tick (changed) ──► routd (changed) ──► runed ──► isolated guest
                            due-task owner

vited process (removed)     timed process (removed)
```

proxyd stays: replacing its configuration and auth logic with Caddy or Traefik
has no demonstrated code saving. authd retains its independent issuer contract.
Its vited, timed and proxy-replacement recommendations are not decisions for this
composition. Process separation serves independent use, platform connection
lifecycles or execution isolation.
A Go package boundary alone does not require a process.

## Module map

```yaml
- path: proxyd/main.go (changed)
  job: replace the Vite upstream with a local file handler behind existing gates
  names: []
  never: replace proxyd or relax route and folder authorization
- path: proxyd/static.go (new)
  job: apply the three serving rules and deny rules around http.FileServer
  names: []
  never: watch files or inject browser code
- path: proxyd/static_test.go (new)
  job: prove serving, redirects, containment and deny behavior
  names: []
  never: require a Vite process
- path: proxyd/main_test.go (changed)
  job: run public and private route checks against local files
  names: []
  never: replace authorization checks with a stub
- path: compose/compose.go (changed)
  job: mount web read-only in proxyd and remove vited and timed services
  names: [Generate]
  never: add another supervisor
- path: compose/compose_test.go (changed)
  job: assert removed services and the proxyd file mount
  names: []
  never: keep a Vite healthcheck
- path: cmd/arizuko/packages.go (changed)
  job: remove vited and timed dependency claims from the existing core list
  names: []
  never: retain nonexistent services
- path: authd/http.go (changed)
  job: remove the timed service principal
  names: []
  never: widen routd's external scopes for its internal ticker
- path: store/schema/owner_reach.go (changed)
  job: remove the empty timed entry
  names: [StoreReach]
  never: move table ownership
- path: routd/schedule.go (new)
  job: reuse timed firing behavior through routd's existing task and message operations
  names: []
  never: poll itself over HTTP or add a second scheduler
- path: routd/schedule_test.go (new)
  job: move timed firing, retry and idempotency assertions to the owning process
  names: []
  never: weaken scheduled-time identity
- path: routd/cmd/routd/main.go (changed)
  job: start and stop one task ticker with the router context
  names: []
  never: leave the ticker alive after shutdown
- path: routd/server.go (changed)
  job: share task operations with the ticker and retain gated external APIs
  names: [Server]
  never: change the external task contract to fit an internal call
- path: routd/dash.go (changed)
  job: reuse the scheduler status view under the router dashboard
  names: []
  never: create a second task management surface
- path: dashd/services.go (changed)
  job: withdraw the timed tile and link scheduling to routd
  names: []
  never: advertise a removed process
- path: timed/main.go (removed)
  job: remove the scheduler process entrypoint
  names: []
  never: retain a runnable shell around routd
- path: timed/split.go (removed)
  job: move firing semantics into routd and delete the HTTP client
  names: []
  never: leave two firing loops
- path: timed/dash.go (removed)
  job: move useful scheduler status rendering into routd
  names: []
  never: preserve a separate timed server
- path: timed/Makefile (removed)
  job: remove the timed build target
  names: []
  never: build a removed daemon
- path: timed/*_test.go (removed after assertions move)
  job: transfer firing and dashboard coverage to routd and delete split-only checks
  names: []
  never: discard retry and idempotency coverage
- path: Makefile (changed)
  job: remove timed build and test enumeration
  names: [DAEMONS]
  never: keep dead targets
- path: Dockerfile (changed)
  job: remove the timed executable from the release image
  names: []
  never: change the agent image contract
- path: ant/Dockerfile.vite (removed)
  job: remove the Vite image
  names: []
  never: replace it with another static-server container
- path: ant/vite.config.js (removed)
  job: remove Vite serving and reload configuration
  names: []
  never: transfer the watcher
- path: template/web/package.json (removed)
  job: remove the Vite-only web dependency
  names: []
  never: add a build step for static pages
- path: template/web/vite.config.ts (removed)
  job: remove the second Vite configuration
  names: []
  never: preserve a development reload mode
- path: deploy/helm/arizuko/templates/vited.yaml (removed)
  job: remove the Vite workload
  names: []
  never: preserve a second deployment topology for it
- path: deploy/helm/arizuko/templates/timed.yaml (removed)
  job: remove the scheduler workload
  names: []
  never: duplicate routd's ticker
- path: deploy/helm/arizuko/templates/proxyd.yaml (changed)
  job: mount the web volume read-only
  names: []
  never: route static requests to vited
- path: deploy/helm/arizuko/values.yaml (changed)
  job: remove vited and timed settings
  names: []
  never: keep dead configuration
- path: vited/README.md (removed)
  job: retire Vite component instructions
  names: []
  never: claim reload support
- path: timed/README.md (removed)
  job: place scheduling documentation with routd
  names: []
  never: document a separate scheduler process
- path: template/web/pub/arizuko/components/vited.html (removed)
  job: withdraw the Vite component page
  names: []
  never: leave navigation pointing here
- path: template/web/pub/arizuko/components/timed.html (removed)
  job: move scheduling explanation into the router component page
  names: []
  never: advertise a separate daemon
```

Deployment and documentation references change with implementation: image builds,
environment examples, Helm ingress, component navigation and proxyd/routd docs.

## proxyd serves files without reload

```text
request ── existing route/auth/folder gates ──► local file handler (new)
                                                      │
                          directory/rewrite/301 rules │ (changed)
                                                      ▼
                                             http.FileServer (new)
watcher / reload / injected script (removed)
```

Current public file dispatch, `proxyd/main.go:539`:

```go
s.viteProxy.ServeHTTP(w, r)
```

Proposed at each existing static dispatch site:

```go
s.files.ServeHTTP(w, r)
```

The handler wraps `http.FileServer` rooted at `core.Config.WebDir`
(`core/config.go:236`). Compose mounts only the web tree read-only.
Keep the existing public-route checks, private folder checks, vhost behavior
and configured public redirect. Only the static origin changes.

Carry three rules from `ant/vite.config.js:23`:

- A directory request serves its `index.html` when present.
- A static-origin path outside `/pub/` and `/priv/` resolves under `/pub/`.
  Root files outside those trees never become public through a fallback.
- An existing directory without a trailing slash returns 301 with the query
  preserved. Files and missing paths do not receive invented directory redirects.

Deny `.env`, `.env.*`, `*.db` and `.git/**` at every depth, including encoded
paths and symlink targets. Resolved paths must stay inside the authorized tree;
private links cannot escape into another folder. These are containment checks,
not additional filename deny patterns.
There is no watcher, reload endpoint, SSE event, injected script, Vite client
or stylesheet swap. Pages update when the user reloads the browser.
The owner-supplied 44–92 MiB Vite footprint is gross process removal; net savings
must subtract any increase in proxyd's memory.

## routd owns the ticker and task effects

```text
startup / 60-second tick (changed) ──► DB.DueTasks ──► enqueue / log / reschedule
shutdown context (changed) ─────────► stop and join
```

Current tick at `timed/split.go:96` calls `fireSplit`, which claims through
HTTP at `timed/split.go:244`. The owning handler already calls the store,
`routd/server.go:697`:

```go
tasks, err := s.db.DueTasks(time.Now())
```

Proposed ticker body inside routd, schematic:

```go
tasks, err := db.DueTasks(now)
// Reuse the fire loop with direct enqueue, run-log and reschedule operations.
```

Run once at startup, then every 60 seconds under routd's cancellation context.
Keep one loop and wait for its exit before closing the store.
Reuse the existing claim, message ingress, dedup, run-log and reschedule logic.
The ticker does not construct HTTP requests or bypass message validation.
Existing external task endpoints retain their gates.

Preserve `sched-<taskID>@<scheduled-time>` identity, one-shot retry time,
cron advancement, isolated-context sender behavior and explicit failure reports
from `timed/split.go:176`. Move those tests with the behavior.
Show last tick, errors and firing counts in routd's existing dashboard.
Remove timed's service key, container, binary, route and tile.
This does not prescribe routd's internal organization; that is a separate review.

## Contract

The owner measurements above are a baseline, not an achieved saving. No
before sample with identical packages, data and build exists, so the folds are
accepted on the processes they remove and the after sample in
§"Implementation status" is the record. Measure the host-wide store
separately; do not sum shared memory as if each container owns it.

Acceptance checks:

1. Remove vited and timed from generated deployment and images. A fresh instance
   still serves files and fires scheduled tasks. Neither process restarts.
2. Serve nested indexes, bare directory 301s with queries, public fallback,
   missing files, MIME types and range requests. Deny the four filename patterns,
   traversal and symlink escapes. Preserve private-folder and route authorization.
3. Change HTML, CSS and JS on disk. A fresh request sees the files, but an open
   page receives no injected client, watcher event or automatic reload.
4. Exercise one-shot and cron tasks, failed enqueue and reschedule, a repeated
   claim, router restart and shutdown. Preserve fire identity and task state.
   No loop continues after store closure; no internal scheduler HTTP call remains.
5. Exercise an outside package under the existing install lifecycle, the isolated guest and the minimum
   behavior in [8/60-minimum-arizuko](../8/60-minimum-arizuko.md).
   Consolidation changes neither table authority nor package discovery.
6. Remove Vite and timed documentation, image hooks and stale links in the same
   implementation. Run build, lint, short tests, spec-reference and webdoc checks.
   Record the after-sample memory; leave onbod/dashd separate, the owner's ruling of
   2026-11-15 (BUGS `L688`, `L689`).
