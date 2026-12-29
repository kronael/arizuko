---
name: typed-jids
description: >
  The address format of chats and people — `<platform>:<rest>` — and the route
  patterns on it. USE for "what's a JID", `chatJid`, "add a route for this
  chat", "all Telegram groups". NOT for reading a chat (use recall-messages).
user-invocable: true
---

# Addresses

ALWAYS copy the chat address from `chat_id` of the message you answer. Build one only for a chat you have never seen.

| Platform | A chat | A person (`sender_id`) |
| --- | --- | --- |
| Telegram | `telegram:group/<id>`, direct `telegram:<bot_id>/user/<user_id>` | `telegram:user/<user_id>` |
| Discord | `discord:<guild>/<channel>`, direct `discord:dm/<channel>` | `discord:user/<id>` |
| WhatsApp | `whatsapp:<id>@<server>` | the same form |
| Slack | `slack:<workspace>/channel/<id>`, `…/dm/<id>`, `…/group/<id>` | `slack:user/<id>` |
| E-mail | `email:thread/<id>` | `email:address/<address>` |
| Web chat | `web:<folder>` | the account |
| GitHub | `github:<owner>/<repo>`, `…/pr/<n>`, `…/issue/<n>` | `github:<login>` |
| Google Drive | `gdrive:<file>/c/<comment>` | `gdrive:<display name>` |
| Webhook | `hook:<folder>/<source>[/<suffix>]` | `<source>` |
| Another group | its full folder, with no colon: `acme/support` | |

A person's address is no chat: `send` to `telegram:user/<id>` fails.

## Route patterns

A route matches `key=glob` pairs, and `*` stops at `/`:

```text
chat_jid=telegram:group/*     every Telegram group
chat_jid=telegram:*/user/*    every Telegram direct chat
chat_jid=discord:dm/*         every Discord direct chat
platform=telegram             all of Telegram
room=group/<id>               the part after the colon
```

The other keys and the modes: `self/chat-routing.md`.
