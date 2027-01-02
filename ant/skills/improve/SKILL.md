---
name: improve
description: >
  USE for "improve this", "clean up this function", a targeted quality fix,
  "improve find simplify|speed|tests", a measured 10x redesign or a
  codebase-wide refactor. NOT for full cleanup (use refine).
when_to_use: "improve, make this 10x faster, measure and redesign, codebase-wide change, implicit state machines"
user-invocable: true
---

# Improve one concern

For `improve find <aspect>`, read `find.md` and the matching file
(`simplify.md`, `speed.md` or `tests.md`).

For a 10x speed target, read `redesign.md`. For a codebase-wide change,
read `architecture.md`. Otherwise, for a named target, read `software/code.md`, reproduce the problem and
record the baseline. Fix the smallest cause. Run the same check and the
affected tests. Repeat while an evidenced problem remains in scope.
Use `sub` if delegating the edit.

When Claude exposes Agent, use `subagent_type: "improve"` for a
bounded target. On other harnesses or inside that worker, run inline.
