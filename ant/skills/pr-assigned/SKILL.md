---
name: pr-assigned
description: >
  USE for "assigned PR", "review_requested PR", "adversarial review",
  "review, fix and merge this PR" or "approve if it converges".
  NOT for a local change (use refine).
user-invocable: true
---

# Handle an assigned pull request

An assignment or review request addressed to you starts the routine.
When a person names particular steps, run the steps they named.

1. Read the repo's rules and run `/refine` on the PR to convergence
   (`refine/converge.md`).
   If a version or changelog entry is required, include it before the
   final audited SHA. Use `release` when the repo calls for a release.
2. Push any fixes to the PR head. Submit the verdict described in
   `refine/close.md` § Verdict.
3. If the verdict is `APPROVE` and the instruction or repo allows merge,
   merge using the repo's method. Check the resulting PR state. Otherwise
   report the open finding, platform refusal or ready state.
4. `reply` with the PR link, audited SHA, verdict, rounds and checks that ran.
