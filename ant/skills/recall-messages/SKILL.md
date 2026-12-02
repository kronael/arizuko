---
name: recall-messages
description: >
  Search live chat message history via `find_messages` (content search),
  `inspect_messages`, `get_thread`, or `fetch_history` MCP tools. USE for
  "what did X say", "what was discussed", "find that conversation",
  scrollback search. NOT for stored knowledge — facts/diary/episodes
  (use recall-memories).
user-invocable: true
argument-hint: "<question>"
---

# Recall Messages

## Protocol

1. Fetch history. Pick the right tool for the slice:
   - **Search by content** (you know what was said, not where):
     `find_messages({ query: "<terms>", scope: "<chat_jid or folder>", limit: 50 })`.
     Every term must appear; `"exact phrase"` matches adjacent words;
     `-word` excludes. There is no OR, no `prefix*` and no `NEAR`, so
     search one wording at a time. Returns snippets with `«match»`
     highlight, newest first. Without `scope` it covers your own folder.
     ALWAYS check `complete`: on `false` call again with `before` set to
     the returned `searched_to`. NEVER say a message does not exist before
     `complete: true`.
   - **Whole chat**: `inspect_messages({ chat_jid: "<jid>", limit: 200 })`
   - **One thread** (chat fans out to per-topic threads — Telegram forum
     topics, web-chat topics): `get_thread({ chat_jid: "<jid>", topic: "<topic>" })`
   - **Platform-side backfill** (DB is empty after `reset_session`, or
     scrollback predates the agent): `fetch_history({ chat_jid: "<jid>",
     limit: 200 })` — calls the adapter, caches into the local DB.

   On `access_denied` for a linked channel, ALWAYS read the current thread for an answer first.
   If the thread has no answer, ALWAYS tell the user plainly that the linked channel belongs to another group and reading it needs an operator grant.
   NEVER spend a turn on `send` to another group or `inspect_routing` with that jid first: the default policy refuses both.
   NEVER ask the user to paste messages the platform holds.

   Write the result to `~/tmp/messages.json`.

2. Spawn Explore subagent:

   > Search `~/tmp/messages.json` for messages related to: `<question>`.
   > Return matching messages with sender, timestamp, and content.
   > Summarize what you found and how it relates.

3. Report findings with message id and time. Do NOT fabricate matches or
   infer from partial text. No match, or a refused read, is not proof that
   nothing was said: report it as CLAUDE.md § When blocked says, naming the
   tool, scope and terms that returned nothing.

## Pagination

If no match in 200 messages, ask the user whether to go further back.
Each subsequent call uses `before: <oldest timestamp seen>`. For
`fetch_history`, the adapter pulls another page from the platform and
appends to the cache.
