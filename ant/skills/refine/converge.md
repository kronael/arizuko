# Converge

## Lenses

- **Feature and correctness**: list each requested case. Trace normal
  entry points, sibling inputs, every exit and tests of the changed
  behavior. Check for an untested branch or a changed contract.
- **Minimality**: justify each hunk from the goal. Look for an unused
  result, repeated rule, unnecessary fallback or added setting.
- **Structure**: map changed and moved symbols. Check for a single owner
  of each fact, state transition and boundary error.
- **Reviewability**: read commits in order. Check that the subjects,
  edits and tests describe the same change. Use `git show --color-moved`
  to find behavior edits inside a move.

Use `sub` for an independent read-only review when available. Give it
the goal and range, withhold tentative findings, then verify its evidence
in the parent. See `brief.md`.

## Rounds

Review the current head, run the gates and record the confirmed findings
each round. Each round takes a new reviewer who has not seen the earlier
findings: one who has read them only confirms them. After a fix, review the new SHA again. Convergence means a
round applies no fixes and has no open finding. Stop at three rounds.
On the third round, report confirmed findings as open and leave the
audited SHA intact.
