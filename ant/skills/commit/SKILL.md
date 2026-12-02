---
name: commit
description: >
  Stage and commit with `[section] Message` format. USE when asked to
  commit, after completing a cohesive chunk of work, on hook auto-commit
  trigger. NOT for changes spanning unrelated
  concerns (split first).
user-invocable: true
---

# Commit

Finished, verified, user-directed work is committed by default — NEVER ask
"should I commit?" as a separate question. One commit = one logical change:
a fix and its test together, a fix and a refactor apart.

## Format

`[section] Message` — why not what, 1-2 sentences.
Sections: fix, feat, refactor, docs, test, chore, perf, style

ALWAYS read the repo's commit-msg gate and its recent `git log` before its
first commit (`commitlint.config.*`, `.commitlintrc*`, `.husky/commit-msg`);
where the repo uses another format, the repo wins. Under
`@commitlint/config-conventional`: `type(scope): subject`, lowercase subject,
body lines ≤100.

Markers: `[checkpoint]`, `[section] ... [refined]`

## Workflow

1. `git status` + `git diff` + `git log --oneline -5`
2. `git commit -m "msg" -- file1 file2` (no staging, commit whole files)
3. On pre-commit reformat, retry once
4. On `.git/index.lock`, remove and retry once

## Rules

- NEVER `git add`, `git commit -a`, `git stash`, `git commit --amend`
- NEVER skip pre-commit hooks, NEVER Co-Authored-By
- Ignore other agents' uncommitted changes
