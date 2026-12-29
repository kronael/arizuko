# Channel facts

One Markdown file for each topic: `pricing.md`, `runbook.md`, `oncall.md`, `customers.md`, `glossary.md`. The agent reads these first and cites `facts/<file>.md:<line>`.

- One claim on each line, exact and short.
- Put `verified_at: YYYY-MM-DD` in the frontmatter. After 14 days the agent checks the fact again with `/find`.
- Long documents, such as API descriptions and manuals, go to `~/refs/`.
