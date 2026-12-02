---
name: go
description: >
  Go code patterns — goroutines, modules, *_test.go, build tooling.
  USE for "write Go", "fix this Go function", .go files, go.mod,
  goroutines, Go tests, *_test.go, testing.Short. NOT for shell scripts
  (use bash) or Docker (use ops).
user-invocable: true
---

# Go

ALWAYS Read `../software/code.md` before the first edit — it owns naming,
comments, design and the boring-code rules. Also requires
`../software/strict-typing.md` (golangci-lint set) and
`../software/dynamic-analysis.md` (test-target checkers: `-race`, fuzzing,
sanitizers). Below are Go-specific additions.

## Toolchain

- ALWAYS modernize with `go fix -diff ./...`, then without `-diff` — NEVER
  hand-rewrite loops into `range n`, `slices.Contains` or `wg.Go`.
- ALWAYS `go vet ./...` before running tests, and `golangci-lint run ./...`
  where the project has it, before calling work done.
- ALWAYS `govulncheck ./...` after touching `go.mod`, where it is installed.

## Build output

- ALWAYS `go build -o dist/<name>` — NEVER leave a binary in the package dir or
  repo root. `dist/` (not `bin/`) matches GoReleaser's default, so dev and
  release builds share one gitignored dir.

## Slices

- Stdlib `slices` for insert/delete/sort/search — NEVER add a dep for those.
- `samber/lo` for filter/map/reduce/group: `lo.Filter`/`lo.Map` read as intent
  where a manual loop doesn't. Zero deps beyond stdlib.

## Concurrency

ALWAYS read `concurrency.md` before writing or reviewing anything that starts
a goroutine, and before putting a write syscall on a latency-sensitive path.
It carries the goroutine-sizing rule and the single-sink I/O pattern.

## Parsing and Types

- Parse at the boundary, pass typed values inward — never re-parse the same wire
  format in two places
- Platform-specific wire types (API response structs, DB row types) live in the
  package that owns that boundary; never leak to callers
- Shared domain types go in `core/` (or equivalent); adapters convert at entry
- DTOs (request/response bodies, MCP params) are defined adjacent to their
  handler — not in a global `types/` package unless ≥3 packages share them
- One canonical parse path per format: if cron parsing lives in `sched/`, the API
  package must import that function, not reimplement it

## Variadic parameters

- Reserve `...T` for sugar: formatting APIs (`Printf`-style), functional
  options (`...Option`), and convenience wrappers where an inline arg list
  reads naturally at the call site.
- For a normal collection of data, take an explicit `[]T` instead — a slice
  states "this is the set" and forbids the meaningless zero-arg call that
  variadic silently allows (`Middleware()` compiling to "no known paths" is a
  footgun).

## Wrapper types vs functions

- A struct whose only purpose is to hold one injected dependency so methods can
  hang off it (`type Client struct{ dep }` + `func (c *Client) Do()`) is optional
  ceremony. If the type carries no invariant of its own, prefer plain package
  functions taking the dependency as a parameter (`Do(ctx, dep, …)`) — one fewer
  type, dependency explicit. Go forbids methods on types from other packages, so
  wrapping a foreign type just to get method syntax is exactly when free functions
  win.

## Naming
`software/code.md` § Naming owns names. Go additions:
- Go's habit of abbreviating does not override it: `rateLimiter` not `rl`, `upstream` not `up`; `buf`, `err`, `ctx` are fine.
- **Package names**: single word, lowercase, no underscores (`httputil`, NOT
  `http_utils`). The `*_utils.*` project rule names FILES inside a package
  (`string_utils.go`), not packages.

## Error Suppression

Intentionally dropped errors must be explicit in code, not hidden in linter config.

**Non-defer**: use `_ =` with a short reason on the line above.
```go
// body fully read into buffer above
_ = resp.Body.Close()
```

**Defer**: `defer func() { _ = x.Close() }()` is uglier than the problem.
Use `//nolint:errcheck // <reason>` — `nolintlint` `require-explanation`
(`../software/strict-typing.md`) rejects any other form:
```go
defer resp.Body.Close() //nolint:errcheck // body drained; close error unactionable
defer tx.Rollback(ctx) //nolint:errcheck // commit already succeeded
```

**`_ =` in HTTP handlers** — `w.Write` failure means client disconnected;
response is already committed. The reason goes on the line above, as for
every suppression:
```go
// client disconnect; nothing to do
_, _ = w.Write([]byte(`{"status":"ok"}`))
```

NEVER write a suppression without a reason. The comment must answer WHY.

NEVER use a linter config exclusion for a specific symbol or call site — a reader
has to look up the config. Config exclusions are for structural cases only:
generated files, test path patterns, project-wide style choices (no-comment policy).

## Testing
- Skip slow tests: `if testing.Short() { t.Skip() }`
- ALWAYS `-race` on every test run.
- ALWAYS `testing/synctest` (GA in Go 1.25) for concurrency, timeout, and
  retry-backoff tests — each bubble gets its own fake clock, so the test is
  deterministic and instant. NEVER `time.Sleep` to sequence goroutines.
- ALWAYS `uber-go/goleak` in `TestMain` for any package that spawns goroutines
  — a leak is invisible to both the compiler and `-race`.
