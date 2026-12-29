---
name: issues
description: >
  USE for "log this bug", "what is open", "is this known", "similar
  bugs", "publish an issues board" or a platform fault. NOT for a
  feature plan (use specs) or completed work (use diary).
user-invocable: true
---

# Issues

A bug is one of a class. ALWAYS read `sweep.md` and check for siblings before you
move on from a bug you fixed or recorded, and to hunt one class across the
repository. For all else this file is enough.

## Where an issue goes

One defect, one place:

- **The code of a repository you work in** → its `BUGS.md`, in the directory of
  the component that owns the code. The root file takes what crosses components
  and names every component file in its opening lines.
- **The arizuko platform you run in** (your prompt opens with `<autocalls>`) →
  `~/issues.md`: a platform fault, a missing capability, a feature request.
  NEVER a finding about the person's own project.
- **Another repository** → a GitHub issue there, NEVER a note in your queue. Use
  the target `owner/repo`. Write the symptom, smallest repro, expected and
  actual to a file beginning with `🤖 `. Check with
  `python3 "$CLAUDE_CONFIG_DIR/hooks/gh_text_lint.py" issue <file>`.
  Use `gh issue create --repo <owner/repo> --title <title> --body-file <file>`
  when asked to file it.
- **A feature of your own project** → `TODO.md` or a spec, not a queue.

ALWAYS search before you record or answer "is it known": `git ls-files
'*BUGS.md' '*bugs.md'`. An open entry with the same root cause takes the new
context. Keep the file name's case and the entry shape a queue already has;
NEVER convert it.

## Record, do not fix

A bug found during a check is recorded; it is fixed when the person asks. When
the person is driving a fix, fix it and record nothing. Record a redesign
nobody asked for as an open decision.

## Entry

```markdown
- **GW-REPLY-CROSSES-THREAD** (MED, correctness, 2026-08-14) — A Discord reply
  from the channel root to a thread is answered in the thread. `gateway/inbound.go:62`
  takes the parent's topic. **Expected:** the answer stands where the person wrote.
  **Measured:** `inbound_test.go::TestReplyKeepsItsSurface`.
```

- **ID**: component first, names the root cause, unique in the file. In
  `~/issues.md` it is `<instance>/<folder>/<YYYYMMDD>/<slug>`, the first two from
  `<autocalls>`, so a search finds one instance or one day.
- **Tag**: severity (`CRITICAL`, `HIGH`, `MED`, `LOW`), one word for the class
  (`correctness`, `perf`, `docs`, `design`, `ops`, `request`), the date first
  seen. In `~/issues.md` add `platform` or `deployment`.
- **Text**: the first sentence is the title on the board. Then where, why and
  what you saw, with the exact message; then `**Expected:**`. A fix sketch is
  welcome as `**Fix:**`. In `~/issues.md` name the chat and the time.
- **Measured**: a test that drives the real path and asserts the correct
  behaviour, seen to fail, then skipped with the entry's ID in the skip reason.
  NEVER let writing it become writing the fix. Without one, write
  `no test — <why>`: docs, ops, design, or a fault the suite cannot build.
- **A decision the owner owes**: record the alternatives and the current behavior.

Group entries by subject, never by date or by the review that found them. A
queue holds no account of what you checked; that goes to the diary.

Two sections are permanent. `## Not a defect` has one line per ruling: what was
reported and the evidence that it is right, so the next audit does not report it
again. `## Long-term technical debt` has each accepted cost with a `**Trigger:**`
that would make it worth paying. NEVER delete a ruling, and NEVER prune a debt
because it has no failing test.

## Remove

A fixed entry leaves with the commit that fixes it, and its test loses the skip.
`prune` checks every open entry against today's code first: an entry's own
status is a claim. The operator empties `~/issues.md`; only append to it.

## Report a platform issue

After an append to `~/issues.md`, `send` the new lines once, with `chatJid:
"#issues"`, `output_type: "plain"` and the same text. A hook may remind you of
them; one send is enough. `ok:false` means that no destination is set: the entry
stands, do not retry. Tell the person that you recorded it with `reply` and the
`chat_id` of their message, NEVER in another chat.

## Board

One page of the open entries, readable on a phone:

```bash
python3 "$CLAUDE_CONFIG_DIR/skills/issues/board.py" \
  --title '<project> — open issues' BUGS.md > index.html
```

It takes several files, and it renders `## <ID> — <title> (<date>, <status>)`
entries as well as bullets. ALWAYS read the page before you publish it: anyone
with the address can. Take a name, a token or a private path out of the entry,
then rebuild; NEVER edit the page. ALWAYS publish it at an address nobody can
guess, unless the person asks for a public one: with the `web` skill in arizuko,
else in the web root the person names. With neither, hand over the file.
