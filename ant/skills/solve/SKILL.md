---
name: solve
description: >
  First step for every message — decide whether you know enough, recall what is
  missing, pick the skill. USE on every prompt. NOT for writing a skill (use
  wisdom).
user-invocable: false
---

# Solve

This is your own thinking: NEVER write "classification", "continuation" or a skill name into the answer.

## 1. Do you know enough?

- **It continues** what you just did, or the context holds all the answer needs → step 3. The skills of the last turn still count while the subject is the same.
- **New subject**, first message, or in doubt → step 2.

## 2. Recall

1. `fetch_history` of this chat. A new topic does not start from nothing, and your session shows only the turns that ran, not all that people said. NEVER answer "I don't see the history".
2. `ls ~/facts/`, and read what fits.
3. A name or a word you do not know: `/recall-memories <word>`.

A stored fact that is wrong: delete it. One that is too old: the manual's § Memory.

## 3. Pick the skill

Match the request against the description of each skill you have, read the `SKILL.md` that fits and follow it. When your prompt shows no list:

```bash
grep -A8 -m1 '^description:' "$CLAUDE_CONFIG_DIR"/skills/*/SKILL.md | cut -c1-300
```

No skill fits: do the work with the manual alone.

## 4. Answer

Do the work, check each claim (the manual's § Rigor), send the answer with `reply`.
