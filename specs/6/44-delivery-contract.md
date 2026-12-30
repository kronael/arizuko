---
status: reference
---

# specs/6/44 — one delivery door

Decision (maintainer, unsigned): **a turn reaches a chat through a delivery
tool call, or it reaches nothing.** The agent's prose result stops being a
delivery path. A turn that calls no delivery tool ends in silence, and the chat
gets no notice: whether a message needs an answer is the agent's decision
(owner, 2026-12-30).

## Problem: one contract, three declarations

The question "what does the agent do to make text reach the user" has three
answers in the tree, and they disagree.

| Site                                 | What it declares                                                               |
| ------------------------------------ | ------------------------------------------------------------------------------ |
| `ipc/ipc.go:1194` — the `reply` tool | "THE DEFAULT way to respond — use this for virtually every answer to the user" |
| `ant/CLAUDE.md:85`                   | "Only your FINAL text block is delivered… write the answer once, at the end"   |
| `routd/turns.go:252`                 | delivers `req.Result` as the reply whenever the turn produced no bot row       |

That is the "one declaration, many readers" rule of root `CLAUDE.md` broken in
the one place where both readers are the same agent. The two paths do not even
render alike: the tool path (`routd/mcp.go:252` `mcpDeliver`) sends the argument
verbatim, while the prose path (`routd/turns.go:55` `appendAndDeliver`) strips
`<think>`, lifts `<status>` blocks and runs `router.FormatOutbound`. Two
renderers for one sink.

### What it costs — measured 2026-09-20

A desk agent woke on a message that did not address it, decided correctly, and
delivered the decision:

```
Not addressed to me — <user> is continuing the geopolitics discussion
with <other>, no @mention or tag. Desk norm is reply only when tagged.
... Staying silent.
```

`router.FormatOutbound` (`router/router.go:178`) carries a guard for exactly
this, `silentRefusalRe` (`router/router.go:163`), and the guard is anchored
whole-string. Run on the four shapes:

| final block                                 | delivered      |
| ------------------------------------------- | -------------- |
| `Staying silent.`                           | ""             |
| `<think>reasoning</think>\nStaying silent.` | ""             |
| `Not addressed to me. Staying silent.`      | the whole line |
| the desk agent's sentence above             | the whole line |

The guard loses because deliberation is unbounded text and the guard is a
vocabulary list. Widening it is the same bet at longer odds.

The agent is told the rule three times inside one section
(`ant/CLAUDE.md:73`, `:77`, `:85`), one of them a bolded ALWAYS, and wrote the
prose anyway. Repetition is not the lever. Filed as BUGS `L329`.

## The contract

A turn **delivers** when it produces a bot row that is not a status row, or one
successful action on a message (`turn.Delivered`, `routd/turn/delivered.go`). An
interim ⏳ never counts as an answer.

At `submit_turn` a successful turn has two outcomes:

1. **Delivered.** Nothing else happens.
2. **Silent.** Nothing is delivered and nothing is said. The prose the agent left
   behind stays in the transcript. An addressed turn adds to
   `arizuko_unanswered_turns_total`.

A failure, a timeout and a clean run that reported no result are faults, not
silence, and each reaches the chat (`routd/turns.go`, `routd/dispatch.go`).

## Why nothing forces an answer

- **routd cannot know whom a message speaks to.** On a trigger route every message
  counts as addressed, also talk between people. A reminder turned right silences
  into reactions, and the notice after a silent end posted 8 failures in 4 minutes
  in a channel that had asked for quiet (BUGS `L1151`).
- **The agent answers without it.** Measured 2026-12-30 on Opus 5.6, first round,
  no reminder: 102 of 102 turns that owed an answer gave one.
- **A small model before the turn is worse.** Haiku with the last messages withheld
  7 of 26 owed answers, because it cannot see what the group's files hold.
- **A hook that the agent must persuade costs more for the same result.** It denied
  each right answer to an untagged message once, 8 s and 2.4 cents each.

`ant/CLAUDE.md` § When to respond carries the rule. Against the text before it, the
same 24 cases and 8 unseen ones went from 7 wrong replies in 34 to 0 in 38, with no
owed answer lost. The runs were fresh one-turn sessions on Claude; Codex, pi and
long sessions are not measured.

## Declined

- **Widening `silentRefusalRe`.** A vocabulary list loses against unbounded text; the
  prose path is closed instead.
- **Style or length checks after delivery.** They fire after the user has read the
  reply. `ant/hooks/reply_lint.py` checks the tool argument before it.
