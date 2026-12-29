---
name: go
description: >
  USE for Go, go.mod, goroutines, *_test.go, testing.Short or errcheck.
  NOT for shell scripts (use sh) or Docker (use ops).
user-invocable: true
---

# Go

Use `software/code.md` for the baseline. Read `concurrency.md` before
starting goroutines or adding an I/O syscall on a latency-sensitive path.

- Use the module's Go version. Preview `go fix -diff` when supported.
  Build to the project's artifact directory and run its lint and tests.
- Use explicit slices for input collections. Reserve variadic parameters
  for call-site convenience such as formatting or functional options.
- Use compact lowercase package names. Keep boundary types by the handler
  that owns them. Prefer a function over a wrapper type that holds only
  a dependency and has no invariant.
- For a deliberately ignored error, use an explicit discard and a short
  reason. Use an explained narrow `errcheck` suppression for a deferred
  close or rollback where its error cannot matter.
- Run race checks where supported. Use `testing/synctest` with Go 1.25+
  for timeouts and concurrent coordination. Avoid real sleeps as
  synchronization in tests. Use the project's goroutine leak check.
