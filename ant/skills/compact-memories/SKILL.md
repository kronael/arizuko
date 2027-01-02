---
name: compact-memories
description: >
  USE for the memory cron, "compact", "roll up the week", or "summarize last
  month". NOT for writing today's diary (use diary) or searching past work
  (use recall-memories).
user-invocable: true
argument-hint: "<lens> <level> [period]"
---

# Compact memories

With `sender="timed…"` this is a nightly job that nobody waits for: end it
without `reply` and without a `<status>`, also after a skip or a failure. The
file and the log line are the whole result. Only a person who asked for it in
the chat gets one line.

| Lens | Read for a day | Write |
| --- | --- | --- |
| diary | Daily files written by `diary` | `~/diary/<period>.md` |
| episodes | Group transcripts listed by `recall-memories` | `~/episodes/<period>.md` |

1. Use the last completed UTC day, ISO week or calendar month before the
   `time` of the message that asks. A retry can run a day later: NEVER count
   from the clock. Accept an
   explicit period in `YYYYMMDD`, `YYYY-WNN` or `YYYY-MM` form.
   Replace an existing output only for an explicitly named period.
2. For an episode day, use records timestamped within the day even if a
   session spans midnight. For a week, read the seven daily summaries.
   For a month, read every week file whose seven days fall wholly inside
   the calendar month, plus the daily files (`YYYYMMDD.md`) for every day
   of that month in a partial boundary week or a week with no week file
   yet. `diary` owns the daily diary.
3. Keep user corrections verbatim, accepted results and open blockers.
   Cut routine calls and unsupported conclusions. End with the next
   action if one is known.
4. Write only YAML frontmatter with `summary` (nonempty), `period`,
   `type` (day, week, month), `store` (lens), `sources` (unique bare
   file names), and `aggregated_at` (UTC timestamp).
5. Append one object to `<lens dir>/.compact-log.jl` with `ts` (now, as
   `2026-01-31T03:00:00Z`), `level`, `store`, `target_period`,
   `sources_found`, `outcome` and `output`.
   Use `WRITE`, `SKIP_NO_SOURCES`, `SKIP_EXISTS` or
   `SKIP_VALIDATION_FAIL`. Record the failed rule for a validation error.

## Upkeep

The two scheduled `episodes` runs also keep the memory that no other task keeps.
Do the step after the compaction, also after a skip.

- `episodes day`: the newest `~/diary/YYYYMMDD.md` before today without
  `summary:` gets that frontmatter above its first line. Keep its entries
  unchanged and log the write under diary.
- `episodes week`: run `/users sweep`, then `/find stale`.
