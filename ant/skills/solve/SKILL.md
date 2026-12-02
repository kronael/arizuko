---
name: solve
description: >
  Triage every incoming message — classify (new task vs continuation),
  recall context from diary/facts/users, match skills against the request,
  then act. USE on every prompt via gateway nudge. Continuations preserve
  the skill set from the prior turn — same skills still apply for follow-ups
  on the same entity. NOT for first-time skill authoring (use wisdom).
user-invocable: false
---

# Solve

Triage every incoming message. Internal only — never emit the section
headings below or words like "Classification:", "Continuation —", "New
task —".

## 1. Classify

**Continuation** — follow-up to current work (yes, ok, corrections,
references to something just discussed). Skip recall (step 2);
proceed to dispatch (step 3). The skills that fired on the prior turn
usually still apply for follow-ups on the same entity.

**New task** — distinct request, or first message in session. If unsure,
treat as new task.

**Already known** — the context holds everything the answer needs: go
straight to step 4.

## 2. Recall (new task only)

**First the channel, then your files.** Call `fetch_history` on this chat
before anything else — it is the tool for "reconstruct context before
replying, especially on first contact". A new topic starts from the
channel's conversation, not from nothing: a thread forked off a busy
channel inherits the transcript of turns that RAN there, which is not
what people actually said. Never answer "I don't see the history" — read it.

```bash
ls -t ~/diary/*.md 2>/dev/null | head -2 | xargs cat 2>/dev/null
ls ~/facts/ 2>/dev/null | head -20
```

Read the 2 most recent diary files. Scan fact filenames; read any
relevant to the topic. If the user references an unrecognized name:

```bash
grep -ril "<term>" ~/diary/ ~/facts/ ~/users/ 2>/dev/null | head -5
```

Delete a fact that is wrong; refresh a stale one as CLAUDE.md § Memory
stores says.

## 3. Dispatch (every turn — new task AND continuation)

```bash
for d in ~/.claude/skills/*/; do
  n=$(basename "$d")
  desc=$(awk 'NR>1 && /^---$/{exit} /^(description|when_to_use):/{f=1; sub(/^[a-z_]*:[[:space:]]*/,""); print; next} f && /^[^ ]/{f=0} f{print}' "$d/SKILL.md" 2>/dev/null | tr '\n' ' ' | sed 's/^[>[:space:]]*//')
  [ -n "$desc" ] && echo "$n: $desc"
done
```

Match each skill's `description` and `when_to_use` against the request. If a skill matches, read its
SKILL.md and follow its workflow. On continuations, the same skills
that matched the prior turn typically still match — keep using them
unless the entity has clearly changed.

## 4. Act

ALWAYS apply /progress when the remaining work has several meaningful steps.

Respond to the user. Apply matched skill workflows. Do not mention this
skill. Before you send, check and cite each claim as CLAUDE.md § Rigor says.
