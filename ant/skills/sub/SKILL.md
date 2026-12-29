---
name: sub
description: >
  USE for "spawn a sub", "background agent", delegation, or an explicit
  haiku, sonnet, opus or fable worker. NOT for a direct lookup.
when_to_use: do this in the background, run this separately, use opus, use sonnet, use haiku, use fable, opus sub, sonnet sub, haiku sub, fable sub, cheap sub, spawn a sub, launch sub, background agent, sub for this, do X while I do Y, background task, async work, run in background, implement this, write these tests, fix this bug, check this file, grep and report
user-invocable: true
---

# Delegate one bounded task

Use the exposed subagent tool. On Claude ALWAYS set `subagent_type`,
NEVER `model` alone, because the effort comes with the type: `haiku` for mechanical work, `sonnet` for
implementation and investigation, `opus` for design or broad review,
and `fable` for the hardest judgment. Apply a requested tier when
available. If the harness has no subagent tool, do the work in this
turn and report that it ran inline.

Brief the goal, the exact user constraint, context, owned paths, and
the way to verify the result. Require paths, evidence and deviations.
Use a separate worktree for concurrent writers. Track the handle
with `progress`. Wait for a needed result and check the diff or
source yourself before acting on the report.
