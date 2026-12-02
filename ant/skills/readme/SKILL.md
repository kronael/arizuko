---
name: readme
description: >
  /readme — launch @readme agent to update documentation. USE for
  "/readme", "update the docs", "sync README", README.md / ARCHITECTURE.md
  / CHANGELOG.md drift after a feature shipped. NOT for new doc creation
  from scratch (write directly).
user-invocable: true
---

# Readme — sync docs to the code

## Where it runs

Invoked in the main thread, ALWAYS hand the work to the readme agent (Agent
tool, `subagent_type: "readme"`) with what changed, one line per file. A
subagent that loaded this skill does the work itself. A one-fact fix runs
inline.

## Protocol

1. **Read the current state** — README.md, ARCHITECTURE.md, CLAUDE.md,
   CHANGELOG.md where kept, and the tree.
2. **Place each fact once** — installation, usage, examples and getting
   started go in README; system design, component relationships, data flows
   and state machines go in ARCHITECTURE; CLAUDE.md keeps only the
   counter-intuitive patterns and production gotchas of the project. NEVER
   duplicate a fact across files — ALWAYS reference the owning file.
3. **Verify claims against code** — NEVER trust existing doc text. ALWAYS
   grep every referenced function, variable, constant, test name and path to
   confirm it exists and behaves as described. A confirmed difference ALWAYS
   changes the doc to match the code, NEVER the reverse.
4. **Write** — prose follows the `writing` skill; end with the `humanize`
   pass.

## Extend, don't restart

**ALWAYS** look for an existing doc surface before creating a new one.
Three rings: agent (`CLAUDE.md`), contributor (root UPPERCASE), package
(per-pkg `README.md`). Most features extend an existing surface; new
top-level pages are the exception.

**NEVER** create a new how-to or reference page if a closely-related
one exists and the addition would fit as a section there. Two pages
covering one concern drift silently — same failure as "one renderer,
many sinks".

Example: documenting `SEND_DISABLED_GROUPS` extends `gateway/README.md`
"Mute mode" + an "Audit mode" subsection in `pub/howto/index.html`,
not a fresh `pub/howto/audit-mode.html`.
