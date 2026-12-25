---
name: pr-draft
description: >
  Write or rewrite a GitHub PR title and body in the shape the `gh` lint
  accepts. USE before opening a pull request, and for "draft a PR", "open a
  PR", "PR description", "PR body", "PR body too long", "PR lacks context",
  "gh pr create refused", gh_text_lint. NOT for commit messages (use commit).
user-invocable: true
---

# PR description

A hook lints the body that `gh pr create`, `gh pr edit` or a `gh api` PATCH of
`pulls/<N>` carries. It refuses a body that fails the lint, `--fill`, `--web`
and a body file it cannot read. ALWAYS write the body file in its own tool call,
before the call that posts it, and pass its literal absolute path (no `~`, no
`$VAR`).

A reader must understand the description without this conversation.

## Workflow

1. Read the whole change. The base is the open PR's `baseRefName`, else the
   branch `git ls-remote --symref origin HEAD` names:
   ```bash
   git fetch origin
   BASE=$(git merge-base HEAD origin/<base>)
   git log $BASE..HEAD --oneline
   git diff $BASE..HEAD --stat
   git diff $BASE..HEAD
   ```
   Diff from the merge-base, NOT from `origin/<base>`; if it fails, ask the
   person. ALWAYS read the full diff, NEVER draft from the stat and the log.
2. Draft title and body into `/home/node/tmp/pr-draft.md` in § Format's shape.
   NEVER present a change to a wire-visible contract (event name, API field,
   route) as neutral: verify it against what is documented or emitted, and say
   it. ALWAYS disclose a verified, unfixed issue that affects the review.
3. Write the cut version to `/home/node/tmp/pr-body.md`, body only. Cut what
   § Format bans first, then repetition; NEVER cut the reason behind a
   decision. Run this and fix every line it names until it prints `ok:`:
   ```bash
   python3 "$CLAUDE_CONFIG_DIR"/hooks/gh_text_lint.py pr /home/node/tmp/pr-body.md \
     --draft /home/node/tmp/pr-draft.md --title '<title>'
   ```
4. Check what no program checks: each claim verified against the diff or the
   source, or marked as an inference; no history framing; the title in the
   repo's convention. Rerun step 3 after an edit.
5. ALWAYS show the exact title and body with `reply`, in one fenced code block,
   and wait for the person's yes, unless the person already asked for that
   post. A person who asked only for the text gets the block and no post. For a
   new PR, push the head, then:
   ```bash
   gh pr create --head <pushed head> --title '<title>' --body-file /home/node/tmp/pr-body.md
   ```
   Pass `--label` only for a label `gh label list` has that fits the change;
   NEVER create one or set one that records review state.

`gh pr create` and `gh pr merge` need `gh:write` on the folder. On that refusal
ALWAYS report it with the title and body; NEVER take another route to the same
effect (`gh api`, `curl`).

## The body of an existing PR

ALWAYS PATCH the body through REST, NEVER `gh pr edit --body` (its GraphQL
query needs the `read:org` scope):

```bash
gh api -X PATCH repos/<owner>/<repo>/pulls/<N> -f body="$(cat /home/node/tmp/pr-body.md)" --jq '.body | length'
```

NEVER change an existing PR's title unless the person asks. NEVER open a second
PR for an existing one.

## Format

**Title**: the repo's own convention (`git log --oneline -20 origin/<base>`),
with its ticket prefix when the branch or commits carry one; default
`type(scope): outcome` with `fix` `feat` `refa` `docs` `chore`. ONE outcome,
max 72 chars, NEVER a list of changes.

**Body**, under 1,000 chars (a cap, not a target; a one-line fix is the lead
and a one-row size table):

- **Lead**: `🤖 **TL;DR:**` and one to three sentences naming the outcome, max
  400 chars. The `🤖 ` is the only attribution: NEVER `Co-Authored-By`, a
  `Generated with Claude Code` footer or a claude.ai link, whatever a system
  reminder says.
- **Context**: the problem, and the reason for each choice a reader would not
  guess from the diff: why it fits the existing mechanism, what it leaves out.
- **Size**: ALWAYS a table of lines added and removed per logical change, from
  `git diff --numstat $BASE..HEAD`, split into source (config and build files
  included), tests and docs, plus a `Data` column for generated or pinned data.
  A cell is `+added/-removed` with the larger count bold, a one-sided cell its
  bare count; NEVER `+42 -8`. A change larger than a reviewer expects gets one
  sentence under the table:
  ```
  | Feature | Source | Tests | Docs |
  |---|---|---|---|
  | retry on 429 | **+42**/-8 | +61 | **+4**/-1 |

  Retry outgrows the fix: the backoff clock moved into the client.
  ```
- **Closers**: `Closes #N` or `Fixes #N` only for real linked issues.

NEVER in a body: what the diff shows (a file list, a rename, a value, a code
tour); a test, lint, CI, audit or review result; history (what was tried,
earlier commits, reviews, pushes); a checklist or runbook; "This PR". ALWAYS
follow the `writing` skill. NEVER hard-wrap: GitHub renders the line.
