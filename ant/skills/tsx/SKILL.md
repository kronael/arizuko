---
name: tsx
description: >
  USE for React, Next.js, .tsx, hooks, stale queries, themes, route
  fallbacks or frontend security headers. NOT for non-UI TypeScript (use ts).
when_to_use: "editing .tsx files or writing React components with JSX; web app security, CSP, response headers, Trusted Types, dangerouslySetInnerHTML, cookie flags, SES lockdown, harden, LavaMoat, supply chain"
---

# React and Next.js

Read `ts` and check the project's runtime and framework config.

- Keep React components as render functions, with typed props and
  derived values computed during render. Let the closest owner hold
  mutable state. Effects synchronize with external systems.
- Key a data request by every input that changes its response. Gate
  response, loading and error UI to the current identity. Refetch on
  invalidation. Test a stale response and a successful recovery.
- Reuse the app's semantic color tokens in each theme. Test focus order
  and labels on actual controls. Keep static asset misses as 404s when
  using a client-side route fallback. Keep fixture routes out of the
  production route table.
- Read `security.md` before changing the serving policy. Verify auth
  and access on the server for each request. Keep secrets server-side.

Use `visual` to verify the rendered states.
