---
name: find
description: >
  Research a topic via subagents, verify against primary sources, write
  to `~/facts/`. USE when `/recall-memories` returns no match, when
  facts are stale (>14 days), or "research X". NOT for live chat history
  (use recall-messages) or stored knowledge lookup (use recall-memories).
user-invocable: true
argument-hint: "<question or topic to research>"
---

# Find

Research → verify → write to `facts/` for future recall via `/recall-memories`.
ALWAYS use subagents — never research in main context.

## Step 1: Research (subagent)

Tools: Read, Glob, Grep, WebSearch, WebFetch, Write.

- Search existing `facts/` for related knowledge first
- Search the web / codebase / DB as appropriate
- Prefer primary sources (official docs, source code, DB queries) over
  blog posts. Two corroborating primary sources > ten secondary ones.
- Write new fact files to `facts/` with YAML frontmatter:
  ```yaml
  ---
  topic: <specific topic>
  category: <top-level category>
  verified_at: <set in step 2, once every check passes>
  sources:
    - <URL or file:line or commit SHA — required, ≥1>
  summary: >
    <one sentence — used by /recall-memories for fast grep>
  ---
  <full content: claim, supporting evidence, direct quotes or excerpts>
  ```
- One fact per file, named by topic slug
- Include at least one inline citation per non-trivial claim in the body
- Stop after 3–10 new facts

## Step 2: Verify (subagent per batch of 5)

Tools: Read, Glob, Grep, WebSearch, WebFetch, Bash.

Each fact must pass **all** of these before `verified_at` is set:

1. **Shape** — frontmatter has `topic`, `verified_at`, `sources` and
   `summary`. `/recall-memories` greps `summary:`; a file without it is
   found by its name only.
2. **Source accessible** — every URL in `sources:` returns 200. Every
   file:line exists. Every commit SHA resolves.
3. **Claim matches source** — open the source, read it, confirm the
   fact's body is what the source actually says. Paraphrase drift is
   the most common failure mode. Then argue against the source: who wrote
   it, what it gains, what a second source says against it.
4. **No contradiction** with other facts in `facts/`. If two facts
   disagree, one is wrong — investigate, delete the loser.
5. **Numbers recomputed** — any quantity, rate, size, or date in the
   body must be recomputed from source, not copied from a summary.
   Use `bash`/`python`/`jq` for arithmetic; don't trust head math.
6. **Volatile claims flagged** — version numbers, prices, API shapes,
   third-party service behaviour, security advisories. These decay
   fast; note the volatility in the body so future readers know to
   re-verify sooner than the default 14 days.

Delete facts that fail any check. Update `verified_at` on passing.
If a fact can't be verified at all, **do not write it** — an unverified
fact is worse than no fact.

## Stale

`/find stale` runs in the weekly `/compact-memories episodes week` task. It
is silent: no chat output, no `<status>` block, no Step 1 and no Step 3.

1. List the files of `~/facts/` that hold both `verified_at` and `sources` in
   their frontmatter and whose `verified_at` is older than 14 days, oldest
   first, at most 10. NEVER touch another file there: the operator wrote it
   (preferences, a team list, an escalation target), and nobody can restore it.
2. Run Step 2 on them.
3. A source that the egress proxy refuses (403 on every path of its host,
   or a failed connect, curl `000`) is unverifiable, not a fail. ALWAYS
   keep that file unchanged, `verified_at` included, and add one `/diary`
   line that names the host and the files kept. NEVER delete or rewrite a
   fact for that reason. When every source of the run is refused, report it
   once through `/issues` with the hosts, so an operator can allow them.
4. A pass sets `verified_at` to today. A fail is corrected from the source
   and checked again, or deleted.

## Step 3: Answer

Read surviving fact files, answer the user's original question. Cite
the fact file(s) as CLAUDE.md § Rigor says. A part of the question that no
surviving fact covers is answered "not verified", with the sources tried.
The main point comes first, in at most five lines. A risk or a condition stands
next to the point it limits. In a chat write points, not a table.
Before sending, run a minimality check. Cut any paragraph, caveat or citation
that does not change the answer.
