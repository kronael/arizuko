# software/ — edit reference

Router for deep engineering runbooks extracted from `../ops/SKILL.md`
(which keeps only terse hot rules + a pointer table). Convention:
`../CLAUDE.md`.

## What lives where

The dispatch table in `SKILL.md` names every file and what it holds. Merged
from kronael/tools without its `lsp.md`, `serena.md`, `codemap.md` and
`refactor-stack.md`: they drive host tools (Serena, ripwire, stacked GitHub
PRs) that the agent image does not ship. Upstream's `data/trader.md` is
`trader.md` here: the repo `.gitignore` ignores every `data/` directory.

## Editing rules

- A runbook (>10 lines, code blocks, procedures) goes HERE; a one-line
  ALWAYS/NEVER rule goes in `../ops/SKILL.md`. NEVER both — no duplication.
- New runbook → new `<topic>.md` + dispatch row in `SKILL.md` + keywords in
  its `when_to_use` (trimmed — it preloads).
- ops' pointer table mirrors ONLY the devops runbooks (docker/ci/deploy/
  observe/uvx-tools) — ops was split off from software. A non-devops page
  (e.g. `code.md`, `strict-typing.md`) gets NO ops row; it routes via this
  SKILL.md only.
- When you do add/rename a devops runbook, keep ops' table in sync:
  ops links here as `../software/<topic>.md`.
