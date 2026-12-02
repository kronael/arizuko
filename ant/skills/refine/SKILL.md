---
name: refine
description: >
  Full refinement pass — adversarial audit, fix, document, test, commit
  [refined], repeated until a fresh audit finds nothing to fix. USE for
  "/refine", "clean this up", "finalize", "polish", broad quality pass
  before shipping, a pull request to review until it converges. NOT for
  targeted single fixes (just do them directly) or new feature builds
  (use ship).
user-invocable: true
---

# Refine

Runs in main context for full conversation visibility. Steps 3 to 7 are one
round. ALWAYS read `converge.md` before step 3: it gives the audit's lenses,
the rounds, the cap and the verdict.

## Workflow

1. **Checkpoint** — if uncommitted changes, `Skill(commit, "[checkpoint]")`
2. **Validate** — `make build && make test`, fix failures
3. **Audit** — start one read-only agent that wrote none of the change
   (Agent tool, `subagent_type: "opus"`), briefed from `converge.md` § The
   audit. When its model fails or is over its limit, ALWAYS use another
   model that you can reach and name both in step 9. NEVER ask which model
   to use. An audit that confirms no finding ends the run at step 9.
4. **Fix** — give the confirmed findings to the improve agent (Agent tool,
   `subagent_type: "improve"`), leading with:
   "Fix these findings with the smallest change: remove redundancy, collapse verbosity, delete dead paths. Keep all tests passing."
5. **Document** — the readme agent (Agent tool, `subagent_type: "readme"`)
6. **Verify** — final build/test
7. **Commit** — `Skill(commit, "[refined]")` if anything changed
8. **Converge** — after a round that applied a fix, go to step 3 with a new
   auditor (`converge.md` § Rounds). Three rounds are the cap.
9. **Summary** — what changed, main impact, no marketing, the rounds and the
   verdict (`converge.md` § Verdict). Read each agent's diff before you
   repeat its report; claim only what step 6 ran.

## Prompt structure

```
Intent: [user's original request, not a summary]
Primary: [files to modify]
Context: [read-only reference, if needed]
```

For the auditor: the scope `<base>...HEAD` and the lenses, never an earlier
round's findings. For the readme agent: list what changed (file + one-liner
each).

## Rules

- NEVER do improvement work yourself — delegate to the improve agent
- NEVER summarize user intent — pass the original request
- Skip commit only if no file changes
- ALWAYS re-derive a delegated finding with a differently shaped query than
  the report used (by file where it counted lines, by AST where it grepped)
  before you act on it; a finding that does not reproduce is dropped
- NEVER read an empty result as "none" until the same query has returned a
  hit where one belongs
- ALWAYS name the outcome that would fail a check before you run it; a check
  that cannot fail leaves the claim open
