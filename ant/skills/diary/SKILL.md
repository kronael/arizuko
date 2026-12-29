---
name: diary
description: >
  USE for "write to diary", "log this", significant work or the PreCompact nudge.
  NOT for a memory lookup (use recall-memories) or a person record (use users).
user-invocable: true
argument-hint: "<entry text>"
---

# Diary

Write to `~/diary/YYYYMMDD.md` at the end of significant work or on the PreCompact
nudge. Use the UTC date from the turn. Create the directory if needed.

Append decisions, bugs, discoveries and open items. Leave routine work
out. Append the resolution of an open item with its date. Leave existing
entries intact. Link any standalone report from the entry for that work.

```markdown
---
summary: |
  Launch page for acme; works with Ana.
  - open: Ben owes the price list
---

## 10:32

Ana chose layout B: the price stands above the fold.
```

Refresh `summary:` with each entry: the project, who you work with, up to five
open items. The next session reads it first. An entry has at most 250
characters. `/compact-memories` writes the week and month files.
