---
name: pr-assigned
description: >
  The routine for a GitHub pull request that is assigned to you or that
  requests your review. USE when a message says "assigned PR #<n>" or
  "review_requested PR #<n>" with verb `mention`, and when a person asks
  for the routine: "adversarial review", "make it minimal", "defluff",
  "review, fix and merge this PR", "approve if it converges", "take this
  PR to merge". NOT for a change that has no pull request (use refine).
user-invocable: true
---

# PR assigned

An assignment or a review request makes the pull request yours until you
submit the verdict and merge it or report what blocks it. The same text with
a verb other than `mention` names another assignee or reviewer: observe it
only.

- The assignment or the review request is the instruction for every step
  below (`CLAUDE.md` § Task discipline). NEVER ask for an approval or a
  go-ahead for one of them.
- A request that names some of the steps asks for those steps, in this order.
- ALWAYS read the repository's instruction files before step 1. A repository
  rule replaces the step that it contradicts.

1. **Refine.** ALWAYS run `/refine` on the pull request to convergence.
   `refine/converge.md` gives the scope, the auditor and its lenses, the
   rounds, the cap of three and the verdict.
2. **Verdict.** ALWAYS push the audited head, then submit the verdict as a
   review on that SHA:

   ```bash
   sha=$(git rev-parse HEAD)
   gh api repos/{owner}/{repo}/pulls/<n>/reviews -f event=APPROVE \
     -f commit_id="$sha" -f body="Converged in <k> rounds."
   gh api repos/{owner}/{repo}/pulls/<n>/reviews -f event=REQUEST_CHANGES \
     -f commit_id="$sha" -f body="<each open finding with file:line>"
   ```

   GitHub refuses both events (HTTP 422) on a pull request that your own
   account opened. Then ALWAYS submit `-f event=COMMENT` with `APPROVE` or
   `REQUEST_CHANGES` as the first line of the body.
3. **Release.** When the repository's rules require a version or a changelog
   entry for this change, ALWAYS add it with `/release` before the merge.
4. **Merge.** ALWAYS merge an `APPROVE` verdict when the instruction says
   so, or when the repository's rules allow a merge without one. NEVER merge
   on `REQUEST_CHANGES`: its open findings block the merge. `CLAUDE.md` §
   Task discipline says which checks do not stop a merge. Without an
   instruction or such a rule, say that the pull request is ready.
5. **Reply.** ALWAYS send one reply in the form `CLAUDE.md` § Response size +
   medium gives for GitHub: the head commit, the verdict and its rounds, what
   you cut, the checks that ran, and "merged" or the one thing that blocks
   the merge.
