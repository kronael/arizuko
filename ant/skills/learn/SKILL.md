---
name: learn
description: >
  /learn — launch @learn agent to extract patterns into new skills.
  USE for "/learn", "what did we learn", "make a skill from this",
  "extract a pattern", mining recent session history for repeatable
  patterns. NOT for writing skills from scratch (use wisdom).
user-invocable: true
---

# Learn — session history into skills

## Where it runs

Invoked in the main thread, ALWAYS hand the work to the learn agent (Agent
tool, `subagent_type: "learn"`) with the user's request quoted and the
period or topic to read. A subagent that loaded this skill does the work
itself.

## Sources

- `~/.claude/projects/*/*.jsonl` — this folder's session transcripts.
- `~/diary/` and `~/episodes/` — what was decided and what happened.
- `~/.claude/skills/` — the skills already installed; extend one before
  adding another.

## Protocol

1. ALWAYS locate the specific failure, correction or decision in the
   transcripts BEFORE drafting anything.
2. Collect candidates: user corrections, explicit rules, patterns that
   worked, workflow steps that were skipped.
3. ALWAYS check whether an installed skill already covers a candidate. If
   so, propose a repair to its trigger or workflow — NEVER a second copy of
   the rule.
4. For each new candidate, ALWAYS ask the user with the evidence and the
   proposed skill text: approve, reject or modify.
5. An agent that misused a tool, broke a rule its manual states, or hit a
   platform fault is a platform issue, not a skill: append one entry to
   `~/issues.md` in the entry form of `issues`, with the transcript and the
   tool call as evidence. The main agent is told of the new lines and sends
   them; the learn agent needs no `send`.
6. Write only what was approved, per `wisdom`: a new skill under
   `~/.claude/skills/<name>/SKILL.md`, a repair to a packaged (read-only)
   skill as a bullet under `## Skill notes` in `~/CLAUDE.md`. Report what
   was written.

## Rules

- NEVER promote a pattern from one session to a skill — ALWAYS require it in
  two distinct sessions. A single-session story goes to `/diary`.
- NEVER accept an assistant's claim alone as proof that a step ran — ALWAYS
  find the tool call in the transcript.
- NEVER save routine operations or one-off trivia. Facts and user details go
  to the stores the manual's § Memory stores names, never into a skill.
