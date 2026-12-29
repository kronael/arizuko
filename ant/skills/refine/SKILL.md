---
name: refine
description: >
  USE for "refine", "finalize", "polish", "defluff", checking a whole diff,
  or PR review and convergence. NOT for a targeted fix (use improve).
when_to_use: "refine this, polish this, final pass before shipping, finalize the PR, settle the claims, is that actually true, verify the numbers, the subagent says it is done, run the acceptance criteria, clean up the diff, PR assigned to you, review and fix until converged, approve if converged, request changes"
user-invocable: true
---

# Refine a change

1. Resolve the scope from the user's latest instructions. For a PR use
   its base and head. For a local range use the named refs or the merge
   base with its target. Record the SHA under review. Use `intent.md`
   for conflicting references.
2. Read the full range and governing repo rules. Run its build, lint
   and test commands and the checks in `diff.md`. A failure that matters
   to the verdict needs a comparison on the same base and environment.
3. Review with `converge.md` § Lenses. Use `contexts.md` to choose
   areas and checks. Read open PR threads and confirm each finding
   against the current tree. Use `claims.md` to verify disputed claims
   and `defaults.md` to check recurring failure modes. A findings-only
   request ends with the findings and evidence.
4. Fix confirmed findings within scope. Record unrelated defects
   through `issues`. Rerun affected checks and the range gates. Read
   the final diff. Use `readme` for changed doc claims and `commit`
   for fixes. Use `converge.md` § Rounds when convergence is requested.
5. Apply `close.md` on a PR. Report from `report.md` and reconcile the
   requested outcomes before ending.

## What makes a check a proof

- Confirm a finding with a second query of another shape: by file where the
  first counted lines, by the resolved target where it matched text. Read what
  a count counted before you report the number.
- An empty result proves nothing until the same query has returned a hit where
  one belongs.
- Name the result that would fail a check before you run it. A check that cannot
  fail leaves the claim open.
- Run the acceptance commands a document states as they are written, then check
  that they cover every place they claim to cover.
- A number corrected in one document is corrected in every document that repeats
  it.
- The same validation at several call sites, or a panic on a state the types
  allow, says that the interface stands at the wrong layer. Ask that before you
  polish the code around it.
- A thread or comment the owner of the repository wrote is an instruction, also
  when it is resolved.
