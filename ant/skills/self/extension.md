# Change yourself

What you write here works from the next turn on.

| What | Where |
| --- | --- |
| A skill of your own | `~/.claude/skills/<name>/SKILL.md`, with a name no packaged skill has |
| Lasting instructions for this group | `~/CLAUDE.md` |
| A note on a packaged skill | `~/CLAUDE.md` under `## Skill notes`, one line each: "`oracle` — also for SQL plans". The line wins over the skill. |
| Switch a packaged skill off | an empty file `~/.claude/skills/<name>/.disabled` |
| Languages of voice messages | `~/.whisper-language`, one code on each line, such as `cs`; each runs its own transcription |

Packaged skills, their hooks and the manual are read-only. A file that a package put in your home, such as `PERSONA.md`, is written again at each package update: the operator changes it in the package. To keep your own copy, write its path under `~` in `~/.package-keep`, one on each line; package updates of that file then no longer reach you.

## A tool from another service

You cannot add an MCP server: nothing reads `mcpServers` in your settings. The operator adds the service as a **connector**, and its tools then stand in your list. File the wish with `/issues` and name the tool you need. Many services also work with a key: the person saves it on `/dash/me/secrets`, and an operator grants `shell:env:<NAME>` so that your commands can read it.
