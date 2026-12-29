---
name: oracle
description: >
  USE for "ask the oracle", "second opinion", or an independent check of a
  difficult design. NOT for a routine lookup (use recall-memories).
user-invocable: true
---

# Independent second opinion

For a read-only opinion, give Codex the question, evidence and constraints.
Ask what fails or is missing. Leave your proposed answer out of the brief.

```bash
mkdir -p ~/tmp
codex exec --ephemeral --skip-git-repo-check \
  --dangerously-bypass-approvals-and-sandbox -o ~/tmp/oracle.md - < ~/tmp/question.md
```

Use this invocation inside the turn sandbox, where Codex cannot start
its own nested sandbox. Tell the critic to read only. For a login
failure, follow the dashboard route in
`self/web-routing.md`. A successful `codex login status` does not prove
that a server accepts the login.

`agy -p "<question>"` asks a Gemini model the same way, in the turns of an
operator who signed in with `/login agy`. No spend limit of the instance counts
either call, so ask once and ask well.

Check cited evidence yourself. Share the result without raw logs, token
counts or cost diagnostics.
