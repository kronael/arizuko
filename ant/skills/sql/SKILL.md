---
name: sql
description: >
  SQL query, schema, and migration patterns — JOIN USING, RETURNING,
  CTEs, DDL. USE for "write a SQL query", "add a migration", "design
  this schema", JOIN patterns, .sql files, ALTER TABLE. NOT for
  ORM/model code (use the matching language skill).
user-invocable: true
---

# SQL

## Style

- No `AS` for column aliases: `MAX(rtime) max_rtime`
- `JOIN ... USING (col)` when columns share names
- Direct JOINs over `WHERE x IN (SELECT ...)` subqueries
- `WHERE enabled` not `WHERE enabled = true`
- `ON CONFLICT ... DO UPDATE SET` — each assignment on its own line
- `RETURNING` on its own line
- CTEs stacked before the main query

## Embedded SQL

- Clause keywords (SELECT, FROM, WHERE, GROUP BY) at the same indent
- Single column/condition: same line as the keyword
- Multiple: one per line, indented two spaces

## Migrations

- One migration per change, never modify existing
- User adds indexes (remind, don't add them)
- Stored-proc params suffix `_param`, locals suffix `_var`
- Dynamic SQL: `format()` with `%I` (identifiers), `%s` (values)

## Round trips

- ALWAYS count round trips, not statements: one call per unit of work,
  and a number that does not grow with the batch.
- ALWAYS pass a batch as one parameter: `jsonb` for heterogeneous records,
  read with `jsonb_to_recordset`; a SQL array for plain keys, read with
  `= ANY($1)` or `unnest`. NEVER one round trip per row.

## Concurrency

- NEVER an advisory or global lock for row concurrency — ALWAYS row locks:
  compare inside the write (`ON CONFLICT ... DO UPDATE ... WHERE t.hash IS
  DISTINCT FROM EXCLUDED.hash`, `UPDATE ... WHERE hash = $2`), sort a batch by
  its key before writing, and `SELECT ... FOR UPDATE` only where code must read
  before it decides.
- ALWAYS retry the whole call on a deadlock, a bounded number of times — NEVER
  one statement of it.
