---
status: partial
---

# 9/65 — graded replies: the reply ceiling follows the question

## What it is

The reply ceiling that `ant/hooks/reply_lint.py` enforces becomes three grades.
A short question gets a short ceiling, an explicit ask for detail gets a long
one, and everything else keeps today's ceiling. The ceiling counts the whole
turn, not each `reply` call.

Each `reply` and `send` also declares an `output_type`, and the same hook checks
the text against it:

| type         | the text must                                               |
| ------------ | ----------------------------------------------------------- |
| `plain`      | pass the ceiling only                                       |
| `factual`    | name its source, or say what is unverified                  |
| `correction` | say what was wrong, and name the source of what is true     |
| `decision`   | state one recommendation or decision, and name its source   |

A missing or unknown type is refused with the list of types. A failed check is
refused with a one-time key, because a pattern can miss a good reply; the key
lifts the check and leaves the ceiling. A `send` to a group folder or to
`#issues` passes `plain`; its type is not checked, and the ceiling counts it. The checks and their fixtures
are `CHECKS` in `ant/hooks/reply_lint.py` and `runed/reply_lint_test.go`.

## The problem

Today one ceiling holds for every reply: 500 characters and 6 lines
(`ant/hooks/reply_lint.py:15-16`, `ant/CLAUDE.md:12`). About 80 words fit under
it, so a four-word question gets a 60–80-word answer and the hook never fires.

Measured on 2026-12-06 over the sloth/discord and krons transcripts
(2026-09-07 to 2026-12-06, 171 human turns; one turn is a human message and
every `reply` and `send` text the agent sent before the next one):

| measure                                       | last 14 days | sloth/discord, Sep–Nov |
| --------------------------------------------- | -----------: | ---------------------: |
| median reply words, simple question           |           70 |                     73 |
| simple-question replies over 40 words         |     10 of 10 |               34 of 35 |
| median reply words, explicit "explain"        |          194 |                    111 |
| median reply / question words                 |          8.2 |                    6.7 |
| largest turn total (3 replies to one message) |          599 |                    269 |

In each of the six worst cases the first sentence was the whole answer:
"is tsa broken now?" (4 words) got 60 words, "do you have caveman?" got 61,
"i menat rsa broken" got 76. The rest was verification detail, caveats and a
link. The group rule "80% caveman" in the sloth/discord group CLAUDE.md changed
nothing measurable: weekly medians stayed between 62 and 98 words. A rule the
agent reads does not shorten replies; the hook does, and its one ceiling is set
for the longest common case.

The turn is the unit the user reads, but the hook measures each call
(`ant/hooks/reply_lint.py:47-50`), so three replies of 500 characters pass.

## Where it fits

```
human message ─► routd ─► turn prompt (<messages>)
                               │
                 ┌─────────────▼──────────────┐
                 │ agent: reply / send        │
                 └─────────────┬──────────────┘
                               │ PreToolUse
                 ┌─────────────▼──────────────┐ reads the trigger and the
                 │ reply_lint.py (changed)    │ turn's earlier replies from
                 │ grade(trigger) → ceiling   │ the transcript
                 │ turn total vs ceiling      │
                 └─────────────┬──────────────┘
                     deny with the grade, or allow
```

```yaml
- path: ant/hooks/reply_lint.py (changed)
  job: denies a reply when the turn's replies pass the ceiling of the
    trigger's grade
  names:
    - 'grade(trigger: str) -> str   # short | normal | asked'
    - 'CEILINGS = {short: (30, 2), normal: (80, 6), asked: (300, 20)}   # words, lines'
    - 'read_turn(path) -> (trigger, earlier)   # replies since the trigger or the last override'
  never: blocks a send_file, or denies without naming a one-time override key
- path: ant/CLAUDE.md (changed)
  job: § Response Style states the three grades and the stop rule
- path: runed/reply_lint_test.go (changed)
  job: checks that the manual states each ceiling the hook enforces
- path: ant/src/policy.test.ts (changed)
  job: one case per grade, and a turn whose second reply passes the total
```

## The grade comes from the trigger

The hook already reads the transcript to count its own denials
(`ant/hooks/reply_lint.py:27-43`). It reads the turn prompt there too: the
last `user` entry with string content, the `<messages>` block routd wrote. The
trigger is the text of the `<message>` elements in it, without `<observed>`
rows.

| grade    | when                                                                                                                                                                    | ceiling              |
| -------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------- |
| `asked`  | the trigger names a long answer: explain, why, how does, detail, deep dive, report, breakdown, compare, research, write, draft; vysvětli, proč, podrobně, rozbor, napiš | 300 words / 20 lines |
| `short`  | otherwise, a trigger of at most 15 words                                                                                                                                | 30 words / 2 lines   |
| `normal` | everything else, and a turn with no human trigger (cron, GitHub event)                                                                                                  | 80 words / 6 lines   |

The hook counts words, never characters. 30 words hold the measured good
answers: "No. RSA-2048 is not broken; RSA-896 was factored in September with
classical NFS on GPUs." is 15. 80 words is what fit under the 500-character
ceiling, and the `asked` ceiling is above the p90 of explicit explanations
(262 words).

The caveat: a keyword grade misreads some messages. On the 30 sampled turns a
keyword classifier was wrong on 5, mostly from typos. A misread costs one or
two denials, then the agent resends under the denial's override key, so a wrong
grade delays a long answer and never blocks it.

`ant/hooks/reply_lint.py:15-17`:

```python
CEILING_CHARS = 500
CEILING_LINES = 6
DENIALS = 2
```

Proposed:

```python
CEILINGS = {'short': (30, 2), 'normal': (80, 6), 'asked': (300, 20)}
SHORT_WORDS = 15
ASKED = re.compile(r'\b(explain|why|how does|details?|deep dive|report|breakdown|'
                   r'compare|research|write|draft|vysvětli|proč|podrobn\w*|rozbor|napiš)\b', re.I)
LIFT = 3
```

## A denial names an override key

The ceiling is soft. Each denial names a random one-time key, stored in the
per-session stamp `~/.claude/state/reply-key-<session_id>`. A resend whose first
line is `override with <key>` goes through with that line removed: the hook
answers `permissionDecision: allow` with `updatedInput`, which claude and codex
apply and pi takes as a mutation of the call's input. The first key lifts the
ceiling `LIFT` times; a resend over that gets a second key with no ceiling. A
key covers the next call only. A reply delivered under a key closes the turn's
count, so later replies count from zero. `kronael/tools` `hooks/caveman.py` uses
the same key line.

## The ceiling counts the turn

`verdict` adds the words and lines of every `reply` and `send` text sent
since the trigger to the outgoing text before it compares. The user reads one
answer per message; three calls are one answer.

`ant/hooks/reply_lint.py:47-50`:

```python
    text = (data.get('tool_input') or {}).get('text')
    if not isinstance(text, str):
        return None
    chars, lines = measure(text)
```

Proposed:

```python
    text = (data.get('tool_input') or {}).get('text')
    if not isinstance(text, str):
        return None
    trigger, earlier = read_turn(data.get('transcript_path') or '')
    words, lines = measure('\n'.join(earlier + [text]))
    max_words, max_lines = CEILINGS[grade(trigger)]
```

The denial text names the grade and its reason ("short question, 30 words"),
so the agent cuts to the first sentence instead of trimming words.

## The manual states the stop rule

`ant/CLAUDE.md:12`:

```
Ceiling ~500 chars / 6 lines per delivered reply, code fences excluded; a `reply` or `send` over it is denied until you shorten it.
```

Proposed:

```
The ceiling depends on the message you answer and counts every `reply` and `send` of the turn, code fences excluded: a short question (15 words or fewer) gets 30 words / 2 lines, an explicit ask to explain, compare or report gets 300 / 20, anything else 80 / 6. Over it the call is denied with a one-time key: shorten it, or resend with `override with <key>` as the first line, and the hook removes that line before delivery. Overriding is fine when the reply is somewhat over and every sentence carries a fact; NEVER spend round trips trimming a few words, cut only padding. The ceiling is a limit, not a target: when the first sentence answers the question, send only it. When the conversation shows the user follows the topic, add one line that names the detail you left out, so they can ask for it.
```

The second half is the same rule the `caveman` skill in kronael/tools gained
on 2026-12-06 (`199f9f884978d7ed90f598c05056fdbc1d8de123`): stop at the
shortest reply that answers, and keep the context one ask away.
