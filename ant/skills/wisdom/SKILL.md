---
name: wisdom
description: >
  USE for "write a skill", "edit AGENTS.md", "add a rule to CLAUDE.md",
  "skill is not triggering", or skill frontmatter. NOT for mining
  session evidence (use learn).
user-invocable: true
---

# Edit agent instructions

1. Search packaged and local skills. Put a directive in the one skill
   that owns it. Keep project invariants in the closest applicable
   instruction file. Point to existing documentation for the rest.
2. Write reusable skills in `~/.claude/skills/<name>/SKILL.md`. For a
   needed fix to a read-only packaged skill, record the correction in
   `~/CLAUDE.md` and name the packaged skill it applies to.
3. Give the skill a `name` equal to its directory and a folded YAML
   `description`. Use `USE for` with words from a real request and
   `NOT for` with a nearby case. Put supporting material in sibling
   files reached from the main page.
4. Check each line changes a decision and is true in the turn. Keep a
   rule that prevents a measured failure. Remove duplicate manual rules.
   Repeat the triggering request against the skill descriptions and
   check every named file and executable in the target environment.
