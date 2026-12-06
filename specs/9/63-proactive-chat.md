---
status: draft
---

# specs/9/63 — the agent joins a chat on its own and sizes each reply to the ask

A proactive chat is a group chat where the agent reads every message and
speaks when it has something the people lack, without an `@mention`. This
spec adds that as one route mode, `?lurk`, and makes the agent choose the
length of each reply from what the message asks: one line for a status
question, a paragraph for an explanation, long text only when the user asks
for detail.

## The agent speaks only when called, and every reply has one size

**No route lets the agent choose to speak.** A route either fires an
addressed turn, which owes a reply, or stores the row for later context
(`routd/loop.go:648-659`):

```go
// routd/loop.go:648-659 — current
		addressed := rt.Mode != "observe"
		if folder, ok := reads.engaged(engTopic, last); ok {
			return resolution{Folder: folder, Topic: last.Topic, TopicPinned: rt.HasTopic, ok: true, Addressed: addressed}
		}
		if rt.Mode == "observe" {
			return resolution{Observe: rt.Folder, Topic: last.Topic, TopicPinned: rt.HasTopic}
		}
		return resolution{Folder: rt.Folder, Topic: last.Topic, TopicPinned: rt.HasTopic, ok: true, Addressed: true}
```

An unaddressed turn, where silence is allowed, exists only inside an
engagement window: the 30 minutes after the agent's own reply
(`ENGAGEMENT_TTL`, ROUTING.md § "Engagement follows a person's message"). So
a channel that should not get an answer on every message routes plain rows to
`?observe`, and the agent never sees them until someone mentions it. Every
group chat on sloth is set up that way: routes 30, 32, 34, 38, 40, 90, 97 and
99 send plain rows to `?observe` (`arizuko route -i sloth list`,
2026-12-06). In the 14 days from 2026-11-22, sloth's transcripts hold 0
turns started by an unaddressed message, and 319 unaddressed human messages in
`sloth/discord` reached the agent only as `<observed>` context of a later
mention.

**Reply length does not follow the message.** The manual sets one ceiling for
every reply (`ant/CLAUDE.md:12`), and `ant/hooks/reply_lint.py` refuses a
`reply` or `send` over 500 characters or 6 lines. Measured on sloth over the
same 14 days (506 deliveries answering a person):

| Measure                                                  | Value      |
| -------------------------------------------------------- | ---------- |
| Rank correlation, inbound length to reply length (n=409) | 0.03       |
| Median reply to an inbound under 30 chars                | 438 chars  |
| Median reply to an inbound over 600 chars                | 398 chars  |
| pi replies between 400 and 500 chars                     | 31% of 134 |
| Users who asked for more detail after a short reply      | 3          |

"Any changes since the last check?" got 440 characters. A 1681-character
review comment with 6 open threads got one line. The ceiling works as a
target on pi and as noise on claude: in `sloth/trading` the agent resent one
2213-character text three times until the hook let it through, because the
hook passes a reply after two denials. It counts the denials from the
transcript (`ant/hooks/reply_lint.py:27-43`). The event that pi and codex
hand the hook carries no transcript path (`ant/src/policy.ts:20-33`), so on
those harnesses a long reply is never let through.

The length rules also sit in five places on sloth: the manual, `SOUL.md`
("Short by default"), `trading/PERSONA.md` ("2-3 punchy lines"),
`output-styles/discord*.md` ("Hard cap: 250 words") and
`discord/CLAUDE.md`, which also says to stay silent on questions addressed to
nobody, the opposite of the manual's rule at `ant/CLAUDE.md:85`.

## Where it fits

```
                         ┌───────────────────────┐ ?observe  ┌──────────────────────┐
 ┌──────────────┐  row   │ routd resolveFolder   ├──────────►│ stored, <observed>   │
 │ channel      ├───────►│ (changed)             │           └──────────────────────┘
 │ adapter      │        │                       │ ?lurk (new) ┌───────────────────────┐
 └──────────────┘        │                       ├────────────►│ turn, Addressed=false │
                         │                       │ trigger     │ turn, Addressed=true  │
                         └───────────────────────┴────────────►└───────────┬───────────┘
                                                                           │
                         ┌───────────────────────┐                         ▼
                         │ ipc reply / send      │ text, long (new) ┌────────────────────┐
                         │ (changed: long arg)   │◄─────────────────┤ agent, manual      │
                         └───────────▲───────────┘                  │ (changed)          │
                                     │ allow / deny                 └─────────┬──────────┘
                         ┌───────────┴───────────┐  PreToolUse                │
                         │ reply_lint (changed)  │◄───────────────────────────┘
                         └───────────────────────┘
```

The engagement window, the `<observed>` block, the turn controller and the
adapters do not change. A `?lurk` turn is an ordinary turn with
`Addressed=false`: it owes no reply, shows no typing indicator
(`routd/dispatch.go:619`) and triggers no "did not answer" notice.

```yaml
- path: core/route_target.go (changed)
  job: validates a route target
  names:
    - 'ValidateRouteTarget accepts the mode "lurk"'
  never: carries a setting for the mode
- path: routd/loop.go (changed)
  job: resolves the folder and the addressed flag of a row
  names:
    - 'routedFolder: a "lurk" target fires a turn with Addressed=false'
  never: keeps lurk state; engagement stays the only per-chat window
- path: router/describe.go (changed)
  job: explains each route to the agent's `inspect_routing` tool (`ipc/inspect.go:42`)
  names:
    - 'Mode "lurk": "fires a turn on every message; the agent speaks only when it adds something"'
- path: ipc/inspect.go (changed)
  job: the inspect_routing tool
  names:
    - 'description lists the modes: trigger, observe, engaged, lurk'
- path: ROUTING.md (changed)
  job: the route table reference
  names:
    - 'one row in "A target query sets the mode" for ?lurk'
- path: ipc/ipc.go (changed)
  job: the reply and send tools
  names:
    - 'reply, send: optional boolean `long`'
  never: reads `long`; the hook is its only reader
- path: ant/hooks/reply_lint.py (changed)
  job: denies a chat reply over the ceiling
  names:
    - 'verdict(data): allows when tool_input.long is true'
  never: reads the transcript or counts denials
- path: ant/CLAUDE.md (changed)
  job: the manual every harness reads
  names:
    - 'Response Style: three lengths keyed to the ask'
    - 'When to respond: what an unaddressed turn may say'
```

## `?lurk` fires an unaddressed turn on every message

```
 row on a ?lurk route ──► engaged? ──yes──► turn in the engaged folder, Addressed=false
                            │
                            no
                            ▼
                         turn in the route's folder, Addressed=false (new)
```

Proposed, `routd/loop.go:648-659`:

```go
		addressed := rt.Mode != "observe" && rt.Mode != "lurk"
		if folder, ok := reads.engaged(engTopic, last); ok {
			return resolution{Folder: folder, Topic: last.Topic, TopicPinned: rt.HasTopic, ok: true, Addressed: addressed}
		}
		if rt.Mode == "observe" {
			return resolution{Observe: rt.Folder, Topic: last.Topic, TopicPinned: rt.HasTopic}
		}
		return resolution{Folder: rt.Folder, Topic: last.Topic, TopicPinned: rt.HasTopic, ok: true, Addressed: addressed}
```

```go
// core/route_target.go:15-19 — current
	switch rt.Mode {
	case "", "observe", "engaged", "announce", "issues":
	default:
		return fmt.Errorf("invalid route mode %q", rt.Mode)
	}
```

Proposed:

```go
	switch rt.Mode {
	case "", "observe", "engaged", "lurk", "announce", "issues":
	default:
		return fmt.Errorf("invalid route mode %q", rt.Mode)
	}
```

A channel that answers mentions and joins on its own keeps its `verb=mention`
trigger and changes the catch-all from `?observe` to `?lurk`. An `@name` row
on a `?lurk` route stays addressed, because `resolveFolder` resolves it before
`routedFolder` (`routd/loop.go:617`).

**Why a route mode and no clock.** The decision to speak is the agent's, made
in a turn that reads the message, as in the published agents that work in
group chats: the agent reads each message and speaks when its own judgment
passes a bar (Liu et al., "Proactive Conversational Agents with Inner
Thoughts", CHI 2025). routd adds no signal, score, timer or cooldown. A
clock-driven interjection scanner with seven settings and a dashd page shipped
off and no instance turned it on (CHANGELOG.md, v0.75.14 § Removed); a route
mode is the existing switch an operator already uses per chat. The load is
bounded by the turn controller: one turn per folder and topic
(`routd/README.md:95`), and a row that arrives meanwhile joins the running
turn as steering or waits for the next one.

**Caveat.** Each plain message in a `?lurk` chat costs one guest boot and one
model call, even when the agent stays silent. On `sloth/discord` that is about
23 turns a day (319 messages in 14 days). A chat with much more traffic stays
on `?observe`.

## The agent speaks unaddressed only to add what the chat lacks

```markdown
<!-- ant/CLAUDE.md:85 — current -->

In a group, a turn without `verb=mention` answers only when the message is addressed to you or to nobody in particular. When it is addressed to another person you know, a sender in this chat or a name in your records, stay silent: no reply, no status line. An `@name` you do not know names no such person: answer that message as written.
```

Proposed:

```markdown
In a group, a turn without `verb=mention` speaks only when it adds what the chat lacks: an answer to a question that nobody answered, a correction of a wrong fact that nobody corrected, or a result you hold that the people need. Read the `<observed>` messages for that question; you may answer one. Otherwise end the turn silent: no reply, no reaction, no status line. A message addressed to another person you know gets silence. When you speak, send one message of one or two lines and end the turn. An `@name` you do not know names no such person: answer that message as written.
```

**Why.** The bar is the one the published group-chat agents use: speak on a
missed answer or an uncorrected error, stay silent otherwise. The `<observed>`
rule at `ant/CLAUDE.md:87` stays for addressed turns. In an unaddressed turn
the open question is often an observed row, so the agent may answer it.

**Caveat.** The bar is model judgment with no mechanical check. The
acceptance below measures it on a live chat.

## Length follows the ask, and `long` lifts the ceiling

```markdown
<!-- ant/CLAUDE.md:12 — current -->

Ceiling ~500 chars / 6 lines per delivered reply, code fences excluded; a `reply` or `send` over it is denied until you shorten it. Thinking is exempt. A two-line answer that lands beats a six-bullet essay that hedges. Bulleted essays with bolded headers are "generating content" — NEVER reach for that shape (nested **bold:** + sub-bullets) on a question answerable in a sentence; that's drift — cut.
```

Proposed:

```markdown
Length follows what the message asks, never the ceiling:

- Thanks, yes/no, a status check or one fact → a reaction, or one line under 150 chars. "Any changes since the last check?" → "No new breaches."
- An action report or an explanation → under 500 chars / 6 lines, code fences excluded.
- An explicit ask for detail ("elaborate", "write more", "explain fully") or a content task → as long as the content needs. Pass `long: true` to `reply` or `send`. Over ~1500 chars, write a file and `send_file` it with the TL;DR as its caption.

A `reply` or `send` over 500 chars or 6 lines without `long: true` is denied. Bulleted essays with bolded headers are content: NEVER use that shape for a question one sentence answers.
```

```python
# ant/hooks/reply_lint.py:46-61 — current
def verdict(data):
    text = (data.get('tool_input') or {}).get('text')
    if not isinstance(text, str):
        return None
    chars, lines = measure(text)
    if chars <= CEILING_CHARS and lines <= CEILING_LINES:
        return None
    seen = denials(data.get('transcript_path') or '')
    if seen >= DENIALS:
        return None
    return (
        f'{MARK} {chars} chars / {lines} lines, ceiling {CEILING_CHARS} chars / '
        f'{CEILING_LINES} lines (code fences excluded). Rewrite it shorter, keeping every fact, '
        'link and number; or send the long part with send_file and keep a short reply. '
        f'Denial {seen + 1} of {DENIALS}: if the length is needed, the try after the last denial goes through.'
    )
```

Proposed, with `denials` and `DENIALS` deleted:

```python
def verdict(data):
    args = data.get('tool_input') or {}
    text = args.get('text')
    if not isinstance(text, str) or args.get('long') is True:
        return None
    chars, lines = measure(text)
    if chars <= CEILING_CHARS and lines <= CEILING_LINES:
        return None
    return (
        f'{MARK} {chars} chars / {lines} lines, ceiling {CEILING_CHARS} chars / '
        f'{CEILING_LINES} lines (code fences excluded). Rewrite it shorter, keeping every fact, '
        'link and number. When the user asked for detail or the task is content, '
        'resend it with long: true.'
    )
```

`ipc/ipc.go:1252` (`send`) and `ipc/ipc.go:1300` (`reply`) each gain
`mcp.WithBoolean("long", mcp.Description("Set only when the user asked for
detail or the task is content; lifts the reply length ceiling."))`. The
handlers ignore it.

**Why an argument and not a counter.** The lift becomes the agent's stated
choice, visible in the tool log, and the same on claude, codex and pi because
the hook no longer reads a transcript. The eval can count `long: true` calls
that answer no ask for detail. The manual owns length: a `PERSONA.md`,
`SOUL.md` or output style adds voice and never sets a length, which the
manual already says at `ant/CLAUDE.md:18`.

**Caveat.** The one-line tier has no hook. Only the manual and the
acceptance measurement hold it.

## Acceptance

1. A route write with target `f?lurk` succeeds, and `router.Describe` gives
   it the lurk explanation.
2. A plain message on a `?lurk` route fires one turn with `Addressed=false`.
   A turn that ends with no delivery tool gets no reminder and sends no "did
   not answer" notice. An `@name` message on the same route fires an addressed
   turn.
3. `reply_lint` denies a 600-character `text` and allows the same text with
   `long: true`. The verdict is the same on claude, codex and pi.
4. Live, on the sloth chat that the owner switches to `?lurk`, over 7 days,
   measured from the transcripts as on 2026-12-06: the rank correlation of
   inbound to reply length is above 0.3, the median reply to an inbound under
   30 characters is under 200 characters, and the share of `?lurk` turns that
   speak is reported.

## Open questions

1. **No gap between `?lurk` turns.** `sloth/discord` saw 319 unaddressed
   messages in 14 days, about 23 a day, and the turn controller runs one turn
   per folder and topic. Recommendation: ship no gap; add one setting when a
   measured `?lurk` chat shows a cost problem.
2. **The first chat.** Route 32 (`platform=discord
room=837270552959516682/*` → `sloth/discord?observe`) carries sloth's own
   Discord server. Recommendation: the owner changes that one route to
   `sloth/discord?lurk` after the release and leaves the others on
   `?observe` until acceptance 4 reads.
3. **sloth's own length and silence lines.** `groups/sloth/discord/CLAUDE.md`
   says to stay silent on questions addressed to nobody, and
   `output-styles/discord*.md`, `SOUL.md` and `trading/PERSONA.md` each set a
   length. Recommendation: the owner deletes those lines, so the manual is the
   one place that sets length and when to speak; the voice lines stay. This is
   operator data, so the platform change does not touch it.
