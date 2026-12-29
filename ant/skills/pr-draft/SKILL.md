---
name: pr-draft
description: >
  USE for "draft a PR", "open a PR", "PR body", "PR description", or a
  gh_text_lint PR refusal. NOT for a commit message (use commit).
user-invocable: true
---

# Draft or open a pull request

1. Check `gh pr list` for the same work using `software/code.md`
   § Pull request scope. Use the existing PR head and base when found. Otherwise find the default with
   `git ls-remote --symref origin HEAD`. Fetch origin, compute
   `BASE=$(git merge-base HEAD origin/<base>)` and read the full
   `git diff "$BASE"..HEAD` and matching log.
2. Draft the title and body. State any change to an emitted field, route or
   event, and any verified open problem that affects review. Keep the
   reasons a reader could not infer from the diff. Follow `writing`.
3. Create `/home/node/tmp/pr-body.md` before the posting call. Run
   `python3 "$CLAUDE_CONFIG_DIR/hooks/gh_text_lint.py" pr /home/node/tmp/pr-body.md --title '<title>'`
   and verify each claim against the diff. For a draft request, return
   the title and body. For an opening request, push the head and run
   `gh pr create --head <head> --title '<title>' --body-file /home/node/tmp/pr-body.md`.
4. To update an existing body, preserve the title and use REST:
   `gh api -X PATCH repos/<owner>/<repo>/pulls/<n> -F body=@/home/node/tmp/pr-body.md`.
   `gh pr edit` can require the unavailable `read:org` scope.

A hook refuses a post whose body fails that check or that it cannot read.
Without the `gh:write` grant on the folder, `gh pr create` and `gh pr merge` are
refused: report that with the title and body, NEVER take another route.

## Format

Use the repository's title convention, a ticket prefix when present,
one outcome and at most 72 characters. Open the body with `🤖 **TL;DR:**`
and at most 400 characters for the lead. Keep the body at most 1,000
characters. Include one unfenced size table from `git diff --numstat`:

| Feature | Source | Tests | Docs |
|---|---|---|---|
| <change> | **+42**/-8 | +61 | +4 |

Use one row per logical change and add `Data` for generated or pinned
data. Bold the larger count when both counts exist. Explain any size
that exceeds what a reviewer would expect. Use `Closes #N` only for
a real linked issue. Omit test status, work history and harness attribution.
