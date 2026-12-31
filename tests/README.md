# tests

This file answers: how do I run the tests, and what does each suite need?
[README.md](../README.md) names the project, [INSTALL.md](../INSTALL.md)
builds it, and [FEATURES.md](../FEATURES.md) names the test that proves each
behaviour.

## A test that opens a store needs docker

Every store lives on a DynamoDB-protocol server, so a test that opens a store
needs an endpoint. `dyntest` (`objstore/dynstore/dyntest/dyntest.go`) gives
one to each test binary:

```text
go test ./routd/...
        │
        ▼
┌───────────────┐  ARIZUKO_TEST_DYNAMO_ENDPOINT set  ┌───────────────────┐
│ dyntest.Main  ├───────────────────────────────────►│ that endpoint     │
└───────┬───────┘                                    └───────────────────┘
        │ not set
        ▼
┌───────────────────────────────────────────────┐
│ extenddb-dev container, one per test binary,  │
│ removed when the binary exits                 │
└───────────────────────────────────────────────┘
```

- `dyntest` starts the container with `docker`, or with `sudo docker` when the
  test does not run as root. `sudo` must not ask for a password.
- `ARIZUKO_TEST_DYNAMO_ENDPOINT` points the suites at a running endpoint: the
  PostgreSQL deployment or Amazon's own service. `AWS_ACCESS_KEY_ID`,
  `AWS_SECRET_ACCESS_KEY` and `AWS_REGION` then come from the environment.
  `ARIZUKO_TEST_DYNAMO_CA` names the certificate of an endpoint that signed its
  own. The enrollment policy acceptance test also needs an isolated enforcing
  ExtendDB server and its `EXTENDDB_PASSWORD`; the default development fixture
  does not enforce IAM.
- A test without an endpoint fails. It does not skip, because a skip shows a
  suite that proved nothing as green.

## The make targets run the suites

| Target                             | Runs                                                                                                                                          | CI  |
| ---------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------- | --- |
| `make lint`                        | gofmt, go vet, golangci-lint, and the doc tests `tests/webdocs`, `tests/specrefs`, `tests/bugsindex`                                          | yes |
| `make test`                        | `go test ./... -count=1 -short -timeout 1800s`                                                                                                | yes |
| `make test-e2e`                    | `go test ./webd/... -run E2E`; fails when the selector matches no test                                                                        | yes |
| `make integration`                 | `./tests/...`, `./objstore/dynstore/...`, `./tests/dynamo/...` without `-short`                                                               | no  |
| `make test-race`                   | `-race` on runed, routd, store, authd and objstore                                                                                            | no  |
| `make play`                        | the Playwright suite in `tests/dashd-playwright/`                                                                                             | no  |
| `make smoke SMOKE_INSTANCE=<name>` | the `smoke` build tag against a deployed instance                                                                                             | no  |

One test:

```bash
go test ./routd/... -count=1 -run TestName
```

No make target runs the TypeScript suites. Run them in their directory:
`cd ant && bun test src/`, `cd whapd && bun run test`.

The chat page's own script runs in a real browser under the build tag
`browser`. The test starts webd in the test process and drives Chrome through
the `agent-browser` command, which must be on the `PATH`:

```bash
go test -tags browser ./webd -count=1 -run TestBrowserProgress
```

## productbench runs a product's cases without an instance

`tests/productbench` starts the real `ant` agent of this checkout on a
package's `eval/` cases. A recording socket takes routd's place, so the bench
proves what a product says and which tools it calls. `anteval` proves the
platform. The bench runs on Claude with the default model of `ant`, and spends the
quota of the token in `CLAUDE_CODE_OAUTH_TOKEN` (`claude setup-token` makes one).
`-backend codex` runs the same cases on the Codex login of `~/.codex`.

`-without` is the control run. It leaves out what the cases test: the product, or
for `core` the manual, the skills and the hook files; the reminders in the code
of `ant` stay. A product case that still passes proves nothing about the product:
give it a sharper check or delete it. Keep it only when it is the one check that
the product's own rules do not stop its main job. A core case may pass there when
it guards a tool's description, the message envelope or a safety rule. ALWAYS run
a new case both ways before you commit it.

```bash
sudo mkdir -p /home/node /app /retry /run/ipc /run/arizuko/.claude /run/arizuko/.codex /opt/arizuko/ant /var/lib/public_html /var/lib/private_html
for package in packages/*/; do sudo mkdir -p /opt/arizuko/$package; done
(cd ant && bun install)
export CLAUDE_CODE_OAUTH_TOKEN=<token>
go run ./tests/productbench -j 4 -o tmp/bench $(ls packages)
```

The two `sudo` lines make empty mount points: each case mounts its files there
in its own namespace. `-o` keeps the agent log and every tool call of a case.

## Two packages run longer than the Go default timeout

Go stops a test package after 10 minutes by default. On 2026-10-07, routd ran
601 s and store ran 601 s under `go test ./... -count=1 -short`, and both failed
on that default (BUGS `L398`). A package that reaches the timeout prints a goroutine dump and
`FAIL <pkg> 600s`, with no `--- FAIL:` line.

- `make test` passes `-timeout 1800s`. The Makefile also exports
  `GOFLAGS=-timeout=20m` for every `go test` it starts.
- A bare `go test ./...` outside make uses the 10-minute default.
- `make test` uses `-short`, so it skips each test that checks
  `testing.Short()`. `make integration` runs them.
- `tests/buildgate` checks that every gate target in the Makefile states a
  timeout.

## Each directory under tests/ checks one thing

| Path                                       | Checks                                                                                                                                                                                              | Needs                                                  |
| ------------------------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------ |
| `tests/*_test.go`                          | cross-daemon behaviour: `feat_*_test.go` (`TestFeature_*`), federation, onboarding, topic lineage, route tokens, media, MCP, the Go and TypeScript `submit_turn` contract                           | docker                                                 |
| `tests/integration_features_smoke_test.go` | a deployed instance: container health, egress; build tag `smoke`                                                                                                                                    | a live instance                                        |
| `tests/webdocs/`                           | the web docs: links, shell, sidebar, twin blocks, banned words                                                                                                                                      | nothing                                                |
| `tests/specrefs/`                          | every link, `depends:` entry and prose spec ID under `specs/`                                                                                                                                       | nothing                                                |
| `tests/bugsindex/`                         | the "What needs you" list in `BUGS.md` names the open entries                                                                                                                                       | nothing                                                |
| `tests/buildgate/`                         | the gate targets in the Makefile state their timeout                                                                                                                                                | nothing                                                |
| `tests/components/`                        | import rules: `egress/`, `substrate/` and `mcpfw/` import no arizuko package, `container/` does not import `ipc/`, no package imports `database/sql`; no package holds over 15,000 production lines | nothing                                                |
| `tests/resident/`                          | the pointers in the always-loaded `CLAUDE.md` files resolve                                                                                                                                         | nothing                                                |
| `tests/shutdown/`                          | each daemon arms its signal handler before it listens                                                                                                                                               | nothing                                                |
| `tests/dynamo/`                            | each daemon opens its store from its environment                                                                                                                                                    | docker                                                 |
| `tests/testutils/`                         | shared helpers in `testutils.go`; no tests                                                                                                                                                          | —                                                      |
| `tests/dashd-playwright/`                  | every `/dash/` page in a browser                                                                                                                                                                    | Node and `npx playwright install --with-deps chromium` |
| `tests/chat-playwright/`                   | the web chat in a browser, at 1440 and 375 px, against the real routd, webd and dashd and a stub runed                                                                                              | Node, Playwright's chromium and docker                 |
| `tests/lab/checklist_adoption.py`          | a manual measurement, not a gate: native checklist use in the closed parent turns of stored Claude, Codex and pi transcripts; `test_checklist_adoption.py` checks it                                | Python 3.11; read access to an instance's `groups/`    |

## A new test goes next to the boundary it crosses

- A daemon with an HTTP surface has one boundary test,
  `<daemon>/integration_test.go`: dashd, discd, onbod, proxyd, slakd, teled
  and webd have one. routd's is `routd/authd_integration_test.go`.
- A channel adapter tests its `chanlib.BotHandler` against a stub platform in
  `<adapter>/bothandler_test.go`: discd, emaid, slakd and
  teled have one.
- A test that crosses two or more daemons goes in `tests/`.
