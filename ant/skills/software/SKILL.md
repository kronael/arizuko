---
name: software
description: "Router for engineering knowledge — the language-agnostic code baseline plus engineering runbooks. NOT for language idioms (use go/rs/py/ts/sh/sql) or terse Docker/systemd rules (ops)."
when_to_use: "writing or reviewing code in any language, naming, comments policy, file layout; writing tests, test failure diagnosis, testcontainers, which tests to run; Python uv Dockerfile, .dockerignore; Makefile for uv, CI targets; Ansible docker-service role; logging format, Prometheus metrics, SLO alerts; PEP 723 script, uvx; strict typing config, ban Any; race detector, sanitizers, fuzzing, Miri, mutation testing, mutmut; fast JS for V8; money as float, checked overflow; NOTICE file, attribution, port upstream code; CLI tool, argparse/click/clap, --instance, exit codes; REST API, /health endpoint; scraper, ETL pipeline, real-time feed, trading bot, exchange API"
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

NEVER duplicate these runbooks into ops or language skills — link here instead.
