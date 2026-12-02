---
name: wisdom
description: >
  Write or edit SKILL.md, CLAUDE.md — skill descriptions, ALWAYS/NEVER
  rules, frontmatter. USE for creating a new skill, refining an
  existing one, debugging why a skill won't trigger, writing
  ALWAYS/NEVER statements. NOT for general code (use the matching
  language skill).
user-invocable: true
---

# Wisdom

## SKILL.md anatomy (canonical)

```yaml
---
name: short-name        # kebab-case, ≤20 chars
description: >          # one-sentence what-it-does + USE/NOT triggers
  Deploy web apps to ~/public_html/. USE for "build a page",
  "deploy a site", dashboards. NOT for /howto pages (use howto).
user-invocable: true    # default true — user can /slash it
disable-model-invocation: true  # optional — user-only, Claude never auto-triggers
argument-hint: "<spec>"  # optional — shown after /name
---
```

`description` is the entire matching surface. arizuko's `solve` and
`dispatch` scans and the codex skill index read ONLY this field — a
`when_to_use:` field reaches Claude Code's own listing and nothing else.
The Agent Skills spec lists `description` as canonical; arizuko's reading
matches.

NEVER invent a key — Claude Code reads `name`, `description`,
`when_to_use`, `user-invocable`, `disable-model-invocation`,
`argument-hint`, `arguments`, `allowed-tools`, `disallowed-tools`, `model`,
`effort`, `shell`, `context`, `agent`, `background`, `paths`, `hooks`,
`metadata`, `license`, `compatibility`. Any other key (`arg:`) is silently
ignored. ALWAYS put provenance (author, version) under `metadata`.

## Description shape: USE / NOT

- One factual sentence about what it does.
- `USE for <triggers / phrases / file types>.`
- `NOT for <near-miss skill> (use <other>).` — points at the
  disambiguation neighbour, prevents wrong-skill matches.
- Keyword density matters — include 2–4 literal phrases users type
  ("verify this", "build a hub", "where is X defined") plus 1–2 file
  types or contexts (`.py files`, `Cargo.toml`, "scheduled task").
- Max 1024 chars; aim for 1–3 sentences.

## user-invocable default

`user-invocable: true` on almost every skill. Set `false` ONLY for
internal-only skills invoked by other skills (e.g. `dispatch` runs
inside `solve`; a core `UserPromptSubmit` hook nudges `solve` on every prompt).
If a human might ever type `/<skillname>`, it's `true`.

## Body rules

- ALWAYS use ALWAYS/NEVER for every directive, NEVER the soft "should"
  form; pair them: "NEVER X — ALWAYS Y instead."
- Concrete steps with code, not prose explaining concepts
- One skill = one capability. If it does two things, split it.
- ALWAYS extend the right existing skill over adding a near-duplicate —
  grep the skill list first; two skills on one concern race in `/solve`
  and drift apart.
- ALWAYS keep SKILL.md under 200 lines: it loads in full on every
  invocation. Overflow goes to sibling files the SKILL.md links.
- NEVER "This skill helps you..." marketing prose
- NEVER duplicate logic between skills or with the manual
  (`~/.claude/CLAUDE.md`) — one rule lives in the file that owns it; the
  others point
- NEVER store transient info in skills (releases, dates, in-flight work) — use diary/memory
- Minimality may be violated by examples that pinpoint a real past failure mode — those earn their lines because they re-anchor the rule to a concrete cost. Hypothetical examples don't earn lines.

## Creating a skill

```bash
mkdir -p ~/.claude/skills/myskill
cat > ~/.claude/skills/myskill/SKILL.md << 'EOF'
---
name: myskill
description: >
  One sentence about what it does. USE for X, Y, Z.
  NOT for <other-skill> (use <other>).
---

# My Skill

## Steps
1. Do this
2. Then this
EOF
```

ALWAYS test reachability: write the request the way a user types it and
`grep -il '<its key word>' ~/.claude/skills/*/SKILL.md` — the hit is this
skill and no sibling's primary trigger. If `/solve` does not match it,
sharpen `description` — that's the only field solve reads.

## Common problems

| Symptom               | Fix                                         |
| --------------------- | ------------------------------------------- |
| Never triggers        | Vague description — add keywords, USE phrases |
| Triggers wrong        | Description too broad — add a NOT clause    |
| Rules ignored         | Buried in prose — convert to ALWAYS/NEVER   |
| Agent does extra work | Add explicit NEVER rules                    |
| Too long              | Split into focused skills                   |

## Debugging

```bash
ls ~/.claude/skills/
grep -E '^description:' ~/.claude/skills/*/SKILL.md
```

## Canonical location

- Installed packages: `/opt/arizuko/packages/<name>/`, read-only.
- Effective skills: `~/.claude/skills/`, selected package mounts and writable custom skills.
- Update packaged instructions in their maintained source, then ask the operator to run `arizuko package sync`.
