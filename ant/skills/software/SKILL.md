---
name: software
description: >
  USE for engineering rules, naming, code layout, test design, build or
  runtime checks, differential testing, TigerStyle rewrites, strict typing,
  profiling, exact money arithmetic, CLI
  and REST conventions, collectors or attribution. NOT for language
  syntax or deployment (use ops).
when_to_use: "engineering rules, differentially test this against a reference, close all gaps, TigerStyle, reimplement in another language"
---

# Software — runbook router

Only this file preloads. ALWAYS read exactly ONE matched file below.
Paths are relative to this directory.

| If you need | Read |
|---|---|
| the language-agnostic baseline every language skill sits on: naming, layout, comments policy, design and abstraction limits, system-change discipline, boring-code and grug rules | `code.md` |
| a Dockerfile: Python+uv two-layer deps/source split, m4-generated monorepo images, what `.dockerignore` must exclude | `docker.md` |
| the Makefile every Python+uv repo gets — `prepare`/`build`/`test`/`right`/`image`/`clean` targets and what CI calls | `ci.md` |
| to write or fix tests: naming, the three kinds, reading a failure down to its cause, which tests to run per edit and what a focused run proves, testcontainers, hangs, gates | `testing.md` |
| to compare an implementation with a reference or do a TigerStyle rewrite | `differential-testing.md` |
| to deploy a service: the Ansible docker-service role, per-deployable subdir layout | `deploy.md` |
| to make a running service legible: log format, Prometheus metrics, SLO burn-rate alerts, the error-handling hierarchy | `observe.md` |
| to hand someone a Python tool: PEP 723 single-file scripts run by uvx, when a package layout is needed instead | `uvx-tools.md` |
| lint/type config a future edit cannot loosen — exact strict flags per language (py basedpyright+ruff, ts biome or eslint, go golangci-lint) and the holes config cannot close | `strict-typing.md` |
| to catch bugs no type checker sees, wired as make targets: race detector, sanitizers, Miri, fuzzing, leak and property testing, mutation testing (`mut_changed.py`) | `dynamic-analysis.md` |
| JS/TS that must be fast under V8: hidden classes, inline caches, elements kinds, deopts, typed arrays, Wasm/N-API boundary cost | `js-perf.md` |
| exact arithmetic for money/token amounts: integer vs fixed-point, the overflow bound, round once at the edge, checked add | `money.md` |
| a CLI tool: short flags with long aliases, `-i/--instance`, config precedence, exit codes, stdout vs stderr, `--json`/`--yes`/`--dry-run` | `cli.md` |
| an HTTP service or REST API: `/health` and `/ready`, versioned paths, request-ID logs, the error shape | `service.md` |
| a data collector, scraper or ETL pipeline: collectors, resume state, idempotent writes; a trading bot also reads `trader.md` | `data.md` |
| to port or adapt upstream code: the `NOTICE` file, per-file headers and LICENSE retention, license compatibility | `credits.md` |
