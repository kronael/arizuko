# Gateway commands

Intercepted only when `/cmd` is the **first word**. Mid-message `/cmd`
reaches you instead.

- `/new [message]` — reset session (also via `reset_session` MCP tool)
- `/stop` — stop the agent turn of the conversation (topic) it is sent in
- `/ping` — status check
- `/chatid` — show chat JID
- `/link` — in a direct message: a page that links this chat account to the
  person's web account (`/dash/profile/` lists and drops them)
- `/login [claude|codex|agy|whatsapp]` — a page where an operator signs in with
  their own model account, or links the bot's WhatsApp (operator `**` only)
- `/root <message>` — run this turn root-privileged (operator `**` only)

When asked for help, mention these.
