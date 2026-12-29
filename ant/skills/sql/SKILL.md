---
name: sql
description: >
  USE for "SQL query", "add a migration", DDL, JOIN, schema or round-trip
  reduction. NOT for ORM or model code (use the language skill).
user-invocable: true
---

# SQL

Use `JOIN ... USING (col)` for names shared by both relations. Line up
clause keywords in embedded SQL and indent multiple conditions or
assignments one per line. Put `RETURNING` on its own line.

- Keep applied migrations intact. Add a new migration for a correction so
  an existing database takes the same path as a fresh one. Test both.
- Bind query values. In PostgreSQL dynamic SQL use `format('%I', ...)`
  for identifiers and `EXECUTE ... USING` for data.
- Use one call per unit of work. Pass batches as one array or `jsonb`
  parameter and expand with `unnest`, `= ANY($1)` or
  `jsonb_to_recordset`. Keep round trips independent of row count.
- Put the concurrency predicate in the write where possible. If a
  decision needs a prior read, lock the affected rows in a stable order.
  On deadlock, retry the full transaction a bounded number of times.
