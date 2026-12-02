---
name: improve
description: >
  /improve — launch @improve agent on a single concern. USE for
  "/improve", "improve this", "clean up this function", "make this
  better", targeted code quality fix on one file or symbol. NOT for
  full ship-ready cleanup (use refine).
user-invocable: true
---

# Improve — iterative criticism

Systematic improvement of code, docs, tests, configs, data models or APIs
through one loop: DO → CRITICIZE → EVALUATE → IMPROVE → VERIFY → REPEAT.
Requires the `software` skill's `code.md` for naming, style, comments and
design — ALWAYS load it first.

## Where it runs

Invoked in the main thread, ALWAYS hand the work to the improve agent
(Agent tool, `subagent_type: "improve"`) and keep the conversation here.
ALWAYS quote the user's request in the brief, NEVER summarize it, and name
the files to modify and the read-only context. A subagent that loaded this
skill does the work itself.

## Protocol

1. **DO** — read or run the current state; note what exists.
2. **CRITICIZE** — specific and measured: what is broken, slow (measure it),
   duplicated, missing, or against the conventions in `code.md`.
3. **EVALUATE** — Critical: blocks functionality (errors, test failures,
   security holes). Important: degrades quality (performance, duplication,
   missing docs, comments `code.md` bans left standing). Minor: naming,
   style. Ignore: bikeshedding.
4. **IMPROVE** — one issue at a time, Critical first.
5. **VERIFY** — build, test, measure again.
6. **REPEAT** from 2 until every Critical is resolved, every Important is
   fixed or documented, and criticism turns subjective. 3-5 iterations is
   typical; track them ("Iteration 1: 5 critical, 3 important → Iteration 2:
   0 critical …").

## Minimality

ALWAYS remove dead code, unused imports, unnecessary abstractions,
over-engineered solutions, comments `code.md` bans, unnecessary nesting and
single-use helpers. ALWAYS prefer three similar lines over a premature
abstraction. NEVER add features beyond scope, docstrings, comments or types
to unchanged code, abstractions for one-time operations, or error handling
for impossible scenarios.

## Anti-patterns

- Criticizing without measuring — "feels messy" is not a finding.
- Several changes before one verification.
- Minor fixes before Critical ones.
- No stopping criterion.
