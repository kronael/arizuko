# Converge

Step 3 briefs its audit from § The audit; step 8 runs § Rounds; step 9
states § Verdict.

## A pull request

An assignment or a review request is the ask in full: the scope is the pull
request's range against its base branch, and every step up to the verdict
runs without a go-ahead (`CLAUDE.md` § Task discipline).

- Each open review thread, and each CI check that the change makes fail on
  the head, is a finding for step 4. ALWAYS answer each thread that you fixed
  or declined, and resolve it.
- ALWAYS push each round's commit to the pull request's branch, and make the
  title and the description true for the final head.

## The audit

ALWAYS brief the auditor to prove the change wrong on each lens, and to
return each finding with its `file:line` and its evidence:

- **Correctness** — a claim in the code, a comment or the description that
  the code contradicts; an input that breaks the change.
- **Test completeness** — list each behaviour the range changes, read from
  the diff and never from the description, and name the test that fails
  without it: revert that hunk in a throwaway worktree and run the test. A
  behaviour that no test turns red is a finding. Where the repository has a
  mutation run, run it on the changed lines (`software/dynamic-analysis.md`,
  or the repository's own target).
- **Minimality** — a smaller change that does the same job: a comment that
  tells history or repeats the code; a test that cannot fail, or that only
  helped to write the change; an option, a rename, a move or a feature that
  nobody asked for; code for a case that does not occur.

## Rounds

Steps 3 to 7 are one round; each audits `<base>...HEAD` at the local head.

- ALWAYS run another round after a round that applied a fix, with a new
  auditor that has not seen the earlier rounds. NEVER give it the earlier
  findings: a reviewer that has read them agrees with them.
- A finding is **open** when the run confirmed it and did not fix it: it
  needs a decision that the change's author owns (a new contract, a
  redesign), or the third round confirmed it.
- The run **converged** when its last round applied no fix and no finding
  is open.
- Three rounds are the cap. In the third round step 4 applies nothing: every
  finding it confirms, a lint failure included, stays open, and the summary
  says that the cap ended the run.

## Verdict

ALWAYS state what changed, what stays open and why, and the outcome of each
instruction in the request. On a pull request the verdict is also a review
on the last audited SHA:

- converged → `APPROVE`;
- not converged → `REQUEST_CHANGES`, its body each open finding with
  `file:line`, and the cap when the cap ended the run.

NEVER approve while a finding is open. NEVER submit while the pull request's
head differs from that SHA: push it first. `pr-assigned` step 2 gives the
commands.
