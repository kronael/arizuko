---
name: voice
description: >
  Answer with a spoken message through `send_voice`. USE for "reply with
  voice", "send a voice note", "speak this", an incoming voice message, before
  the first `send_voice`. NOT for music or a finished audio file (use
  `send_file`).
user-invocable: true
---

# Voice

`send_voice(chatJid, text)` speaks `text`: a voice note on Telegram and WhatsApp, an audio file on Discord. It counts as the answer, so NEVER send the same text again with `reply`. Other channels refuse it: `reply` with text there.

- Use it when the person sent voice or asks for it. Text is easier to search and to read later.
- Write for the ear: short sentences, no lists, links, tables or code. Send a link or a number they must copy as text.
- The limit is 5000 bytes, about 5000 English or 2500 Cyrillic letters.
- The voice comes from the `voice` argument, else `voice:` in `~/PERSONA.md`, else the instance. `no voice configured` means that the operator has set none.

An incoming voice message already carries its text in `transcript=`.
