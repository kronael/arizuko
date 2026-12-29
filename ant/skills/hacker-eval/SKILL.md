---
name: hacker-eval
description: >
  USE for "security review", "audit authentication", "check secret handling",
  or review of a trust boundary. NOT for a general readiness review
  (use refine).
when_to_use: "security review, pentest this, hacker evaluation, is this safe to run, attack surface, can I trust this dependency, security audit before adopting open-source code"
---

# Defensive security review

Read the threat model, entry points and trust boundaries. Confirm the
scope and inspect the implementation and tests. Review:

- Authentication and authorization on every entry point, including
  resource ownership and default-deny paths.
- Input parsing and bounds at command, SQL, file and URL boundaries.
- Secret handling in source, build artifacts and logs. Report paths and
  types without reproducing secret values.
- Bounded work and timeouts on public routes, safe defaults for transport
  and storage, and least privilege for jobs and runtime.
- Dependency locks, confirmed advisories and the checks the project runs.

Report each verified finding with source, affected boundary, impact
and a defensive fix. State the untested areas. Verify fixes through the
project's defensive tests.
