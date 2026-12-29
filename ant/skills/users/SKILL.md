---
name: users
description: >
  Read or update per-user memory in `~/users/<channel>-<id>.md`. USE
  for "remember this about me", "what do you know about <person>",
  recording durable user facts (role, expertise, preferences), looking
  up a user's profile. NOT for chat history (use recall-messages) or
  one-off events (use diary).
user-invocable: true
argument-hint: "<user-id or action>"
---

# User Context

`~/users/` stores per-user memory files. One file per sender, named by
channel + platform ID: `tg-123456.md`, `wa-5551234@s.whatsapp.net.md`, `dc-789.md`,
`em-user@example.com.md`. Use the `id` from the gateway's `<user>` tag.

## File format

```markdown
---
name: Alice
first_seen: 2026-03-06
summary: >
  Backend developer working on validator-bonds. Prefers concise
  answers with code refs.
---

Backend developer. Works on validator-bonds.
Prefers concise answers with code refs.

## Recent

- 2026-03-10: asked about antenna calibration
- 2026-03-08: debugging validator issue
```

- Frontmatter: `name`, `first_seen`, `summary` (1-2 sentence digest)
- Profile body: stable knowledge (<20 lines)
- Recent: meaningful interactions only (~50 lines; drop oldest when over)

## Usage

The gateway injects `<user id="tg-123456" />`. A hook adds the file as
`<user-memory id="tg-123456" path="~/users/tg-123456.md">…</user-memory>`
when it exists. Read it for role, preferences, history. No `<user-memory>`
block → no file yet.

```
/users tg-123456        # read user file
/users update tg-123456 # update with new knowledge
```

No args → list all user files. Update when you learn durable facts
(role, expertise, preferences) or log a notable interaction —
not every message.

## Sweep

`/users sweep` runs in the weekly `/compact-memories episodes week` task. It
is silent: no chat output, no `<status>` block.

1. Collect each `<user id="…" />` id from the session
   files that `/recall-memories` names,
   changed in the last 7 days. Skip `timed` and ids that start with `ti-`:
   those are the scheduler, not a person.
2. An id with no `~/users/<id>.md` gets one, in the format above, from what
   the transcripts show of that person.
3. A file without the frontmatter gets it. A profile under another name
   (`kron.md`) never reaches the turn: the hook reads only `<id>.md`. When
   the transcripts tie it to one id, move its text into `<id>.md`.

ALWAYS write only what a transcript shows. NEVER guess a role or a name.
