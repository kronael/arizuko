---
name: readme
description: >
  USE for "update the docs", "sync README", "docs drift", or placing a project
  README, ARCHITECTURE or CHANGELOG entry. NOT for writing rules (use wisdom).
user-invocable: true
---

# Sync project documentation

Read the governing repo rules, existing docs and changed code. Use
`topology.md` to place a fact when the project leaves its location open.

## Verify

Trace every changed claim to a source, test or command output. Check paths,
anchors, declarations and generated examples. Run buildable examples through
the project's checks. When an example already has a source, include or link
that source rather than copying it to another file.

Use `writing` for prose and `humanize` for the final edit. Preserve the
project's public description verbatim unless the user asks to change it.

For a broad docs pass with Claude Agent, use `subagent_type: "readme"`.
Run a small edit inline, or do so when the role is unavailable.
