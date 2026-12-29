---
name: merge
description: >
  USE for "merge the base", merge conflicts, "finish the rebase",
  cherry-pick conflicts, or rebasing after a squash merge.
  NOT for submitting a PR review (use gh-comment).
when_to_use: "git merge conflicts, resolve conflicts, fix merge conflicts, continue/finish the rebase, rebase conflict, cherry-pick conflict, continue cherry-pick, rebase onto squash-merged main, rebase --onto, update a pushed PR branch, merge the base forward"
user-invocable: true
---

# Merge and resolve conflicts

For a published PR, fetch origin and merge its remote base into the current
PR head. Use the PR's `baseRefName`, or discover the default with
`git ls-remote --symref origin HEAD`. A merge preserves a fast-forward
push to the PR head.

1. Use `git status` to identify the operation. In a linked worktree use
   `git rev-parse --git-path MERGE_HEAD` to locate merge state. During a
   rebase or cherry-pick, HEAD is the target and the incoming side is
   the commit being replayed.
2. List conflicts with `git diff --name-only --diff-filter=U`. Read the
   base and both sides before picking one. Inspect rename and delete
   conflicts for changes that would disappear. Preserve complementary work.
   Ask only when incompatible behavior remains unresolved by the request,
   tests or contract.
3. "Keep my work" is the incoming side of a rebase or cherry-pick, not HEAD.
   Stage each resolved path by name. Finish a merge with `git commit`
   using the staged resolutions. For a replay, run
   `GIT_EDITOR=true git rebase --continue`, `git cherry-pick --continue`
   or `git revert --continue` as appropriate. Repeat for later conflicts.
   Skip a commit only after establishing its change is already present
   or intentionally obsolete.
4. NEVER leave a half-finished operation: finish it, or `--abort` it and say so.
   Check for an empty conflict list and run the project's checks on the
   resulting tree. Deliver to the requested ref.

If a local line was squash-merged and has new commits, identify the
last incorporated commit from the merged PR. Check that the selected
range holds only new commits, then
`git rebase --onto origin/<base> <last-incorporated-sha> HEAD`.
Compare the old and new patch series with `git range-diff`.
