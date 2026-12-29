---
name: oracle
description: >
  Run `codex` CLI as subprocess for a one-shot second opinion from a
  different model. USE for "ask the oracle", "second opinion", "/oracle",
  tricky algorithms, unfamiliar libraries, self-disagreement after
  private reasoning, before non-obvious implementations. NOT for routine
  uncertainty (use recall-memories + find first — faster, no external
  call).
user-invocable: true
---

# Oracle

## Call it

```bash
# Argv form — short prompts
codex exec --dangerously-bypass-approvals-and-sandbox "is there a stdlib equivalent of Python's bisect in Go?"

# Stdin form — multi-line context
cat <<'EOF' | codex exec --dangerously-bypass-approvals-and-sandbox -
Review this CRDT merge function for ordering bugs:
<paste code>
EOF

# Pipe form — feed another command's output as context
go test ./... 2>&1 | codex exec --dangerously-bypass-approvals-and-sandbox "summarize the failure and propose the smallest fix"
```

ALWAYS pass `--dangerously-bypass-approvals-and-sandbox`, as the harness
does: the guest kernel has no user namespaces, so codex's bwrap sandbox
cannot start. The VM and the egress proxy are the perimeter.

Useful flags: `--json` for machine-readable output, `-o <path>` to
write the final message to a file, `--ephemeral` to skip session
persistence (default is fine for one-shots).

## Auth

Three paths, codex picks up whichever is present:

- **Path A — host login**: works when the operator set `HOST_CODEX_DIR` and the instance has no model gateway; runed mounts a copy of the login into `/home/node/.codex`. ChatGPT-OAuth, no env vars needed. Needs egress to `chatgpt.com` and `auth.openai.com`; a folder without a wildcard needs an operator to run `arizuko network allow <folder> chatgpt.com` (and `auth.openai.com`).
- **Path B — env-profile key**: `CODEX_API_KEY`/`OPENAI_API_KEY` either in the platform host `.env` (global — reaches every container via `readSecrets`) or as a user's own key via `/dash/me/env` (BYOC). Model keys scope the same way as Anthropic's: platform-or-user, NEVER folder — the store rejects folder scope. Restart the group container after inserting.
- **Path C — the person's own login**: an operator signs in with `/login codex`; the turns they start carry it, and its hosts are allowed.

`agy -p "<prompt>"` asks a Gemini model the same way, in the turns of an operator who signed in with `/login agy`.

## Missing-auth fallback

The call itself is the check; do NOT crash the turn. `codex login status` only
reads the login file, so it exits 0 on a token the server refuses:

```bash
mkdir -p ~/tmp
if ! codex exec --dangerously-bypass-approvals-and-sandbox -o ~/tmp/oracle.md "$prompt" \
    >~/tmp/oracle.log 2>&1; then
  grep -qE '401|refresh_token_reused|token_expired|[Nn]ot logged in' ~/tmp/oracle.log \
    && echo "oracle unavailable: the codex login is missing or refused; the operator must sign in again" \
    || tail -5 ~/tmp/oracle.log
fi
```

`~/tmp/oracle.md` holds the answer alone; the token count stays in the log. For
a health check, send a one-word prompt the same way.

## Output

Stdout = final message. `--json` emits JSONL; terminal event has the full message.
Treat as advisory. Cite when you act on it.

## NEVER leak cost to the user

codex writes a cost/token summary line to its own output (something
like `tokens used: 4321 ($0.11)` or a `total_cost_usd` field in
`--json` mode). That is **internal accounting**, not chat content.

- NEVER quote, paraphrase, or forward codex's cost/token line into a
  reply, status, file caption, or summary.
- NEVER mention dollar amounts, token counts, or "cost" sourced from
  codex output.
- Extract the answer (the model's actual message text) before you
  show anything to the user. Drop the trailing cost block.

Keep the cost number out of visible output entirely. There is nowhere
to record it: the model gateway meters what passes through it, and a
codex call does not.

## Cost of a codex call

A codex call does not go through the model gateway, so no spend cap
covers it. The operator sees it on OpenAI's invoice and nowhere else.
Treat `/oracle` as spending real money that no limit will stop, and
use it when the answer is worth that.
