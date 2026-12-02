---
name: bugs
description: >
  Record open issues in `bugs.md` at project root. NOT for fixing — fixes happen on
  explicit request — and NOT for arizuko platform problems (use arizuko-issue).
when_to_use: "bug found, log this bug, open issues, debugging but not fixing now, audit-record-only, what's broken, what's the queue, prune bugs.md, ruled not a defect, deliberate limit, long-term technical debt"
---

# Bugs

`bugs.md` at the project root is the **open-issues queue**. Complementary to
`~/diary/`, the **resolution log**, and to `TODO.md`, the forward-looking
backlog (features, refactors). Match the case the project already uses:
`BUGS.md` where it exists.

It holds exactly three things:

1. **What is open** — defects still true of the code, and the decisions the
   user still owes (a redesign, a deliberate limit, a product call).
2. **Things reported as defects that are not** — so the next audit does not
   re-report them (§ Not-a-defect section).
3. **Long-term technical debt** — a structural cost the user accepts for now.

It is NOT a log of audits, reviews or sessions: no "Status — <date> — <what I
checked>" blocks, no counts of what was verified. That narrative belongs in
the diary.

## When to record

- During an audit or security review — record everything you find, fix
  nothing
- Mid-task when a real bug surfaces but the user hasn't authorized fixing
- After user-reported issues that didn't get an immediate fix

**Do NOT proactively fix** bugs found during a general check. Record, move
on, let the user prioritise.

ALWAYS search every queue before recording or answering "is it known":
`git ls-files '*bugs.md' '*BUGS.md'`.

## When NOT to record

- User is currently driving a fix — just fix
- Trivial / one-shot enough that a code comment is enough
- It's a feature request — goes in `TODO.md` or a new spec, not `bugs.md`
- Already an open entry covering the same root cause — append context to the
  existing entry instead of duplicating
- NEVER record what you did. An entry describes the defect, not the pass that
  found it; provenance is at most one clause (`confirmed at HEAD <date>`).

## Entry format

H2 heading per entry. Date in parens; optional status if resolved-in-place.
An existing `bugs.md` in another shape keeps it: ALWAYS add entries in the
file's own format, NEVER convert it.

```markdown
## <one-line title> (<YYYY-MM-DD>[, fixed | open | partial])

<paragraph: what's broken, observed impact, suspected root cause>

- **Severity:** high | medium | low
- **Scope:** platform | adapter | skill | group-config | docs | ops
- **Affected:** <instance/group(s)>
- **Source:** <file:line OR journal time>
- **Measured:** <test file::test name that fails today>
- **Status:** open | in-progress | resolved-not-yet-removed
- **Fix:** <commit SHA if fixed, else blank>
```

Resolved entries get a `**Fixed**` line (or a ✅ FIXED prefix on the title
line) carrying the commit SHA, before removal.

## Pin it with a failing test

Prose plus a `file:line` cite is a claim; a test the reader can run is
evidence. Every code defect gets one, in the project's own test idiom — grep
for an existing skipped test and match it.

- ALWAYS write the test to assert the CORRECT behavior, so it fails against
  today's code, and drive the real code path, faking only external systems.
- ALWAYS run it and watch it fail before the entry counts as recorded.
- ALWAYS mark it a known failure so the suite stays green: pytest
  `xfail`/`skip(reason=...)`, Go `t.Skip("...")`, Rust `#[ignore = "..."]`,
  or whatever the project already uses, with the entry title in the reason.
- NEVER let writing this test become writing the fix: the test stays red.

No test is needed for a docs, ops, config or design entry, or for a perf
finding that needs production-scale data. Say so in the entry:
`no test — <type>`.

## Not-a-defect section

A permanent `## Not a defect` section holds one line per ruling: what was
reported, and why it is correct behaviour. NEVER delete these lines; they stop
the same finding from coming back. A refuted finding goes here too, with the
evidence that refuted it.

## When to remove

After ALL three:

1. The bug is fixed in code OR closed as won't-fix; the fix un-skips the
   cited test
2. A one-line reference is in `~/diary/YYYYMMDD.md` (see `/diary` skill)
3. The fix is deployed to all affected instances (or marked as not-deployed)

Invoke this skill with `prune` to sweep ✅-marked entries. ALWAYS re-verify
against the current code before deleting — an entry's status line is a claim,
not evidence.

## Grooming cadence

Two motions:

- **Mark in place** — when a bug ships, prepend ✅ FIXED `<date>` to the
  title and add the commit SHA. Keep the entry; the next prune removes it.
- **Prune to diary** — periodically (per release, per refine pass) sweep
  ✅-marked entries; for each, write a one-line diary entry citing the bug
  title + commit SHA, then delete from `bugs.md`.
