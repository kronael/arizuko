---
name: recall-messages
description: >
  Search what people wrote in the chats. USE for "what did X say", "what was
  discussed", "find that conversation", "when did we agree on this". NOT for
  stored knowledge such as facts and the diary (use recall-memories).
user-invocable: true
argument-hint: "<question>"
---

# Recall messages

| You know | Call |
| --- | --- |
| words that were used | `find_messages(query="budget review")`: every word must be there; `"exact phrase"`, `-without`. No OR and no wildcard, so try one wording at a time |
| the chat | `fetch_history(chat_jid=…, limit=100)` |
| the chat and its topic | `get_thread(chat_jid=…, topic=…)` |
| that something was sent, or failed | `inspect_messages(chat_jid=…)` |

- `complete: false` from `find_messages` → call again with `before` = `searched_to`. NEVER say that a message does not exist before `complete: true`.
- For older messages pass `before` = the oldest time you have. After 200 messages without a match, ask the person how far back to go.
- For a long result, write it to `~/tmp/` and let a subagent read it when you have one.
- `access_denied` for a linked chat: look for the answer in the present thread, then say that the chat belongs to another group and that an operator must grant the read. NEVER try `send` to that group first, and NEVER ask the person to paste what the platform holds.

Answer with who said it, when, and the words. No match, or a refused read, is no proof that nothing was said: name the tool, the words and the chats you searched.
