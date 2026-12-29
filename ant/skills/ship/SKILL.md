---
name: ship
description: >
  USE for "ship this", "build this feature" or multi-step implementation.
  NOT for polishing an existing change (use refine).
user-invocable: true
---

# Ship a feature

1. Check the requested behavior against the code, repository rules and
   any existing spec. For each step, name the files, expected behavior
   and command that verifies it. Use `progress` for the steps. With more
   than two steps, let a `sub` that did not write the plan look for what
   breaks or is missing, and correct the plan before you start.
2. Implement one step at a time in the topic's worktree. Give any
   delegated step its own scope through `sub`. Read the diff and run
   its check before moving to work that depends on it.
3. Run the project's build, lint and tests. Use `refine` on the full
   change and `fin` to reconcile the user's acceptance criteria. A `sub`
   that did not write the change reviews the pull request before you hand
   it over.
4. Commit through `commit`. Use `pr-draft` for a requested PR and
   `release` for a requested release.
