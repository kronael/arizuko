---
name: specs
description: >
  USE for "write a spec", design contract, spec status or specs/index.md.
  NOT for day-to-day execution (use ship) or repo docs (use readme).
---

# Design specs

Read the project's spec rules and index. In the arizuko repository,
use `specs/<phase>/<sequence>-<topic>.md` and update `specs/index.md`.
Follow existing sequence names when adding a spec.
Use the project's `status:` values. In arizuko they include `draft`,
`spec`, `partial`, `shipped` and `reference`.

Record the problem, requested behavior, constraints, owned interfaces
and acceptance checks. Name paths and symbols when they settle a contract.
Before writing code, resolve a mismatch between the intended contract
and the spec. Verify the contract against callers and tests. When
behavior ships, update the status and links and keep the design rationale.
