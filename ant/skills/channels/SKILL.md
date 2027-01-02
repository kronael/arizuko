---
name: channels
description: >
  What each channel can show and do — files, images, video, voice, reactions.
  USE before you send media, for "send this image on X", "why did my picture
  arrive as a document", "does WhatsApp support video". NOT for the text format
  (use self) or speech (use voice).
user-invocable: true
---

# Channels

`send_file` picks the shape from the file name. Telegram takes an album, one message of 2 to 10
files: `send_file(files=[{filepath, caption}, …])`. Photos and videos mix; documents and audio go
only with their own kind.

| Channel | Files | Voice | Reactions |
| --- | --- | --- | --- |
| Telegram | `.png .jpg .jpeg .webp` photo; `.mp4 .mov .webm` video; `.gif` animation; `.mp3 .m4a .flac .ogg` music; the rest a document | voice note | yes |
| WhatsApp | by type | voice note | yes |
| Discord | shown inside the message for images, video and audio; the rest attached | audio file | yes |
| Slack | uploaded to the channel | no | yes |
| GitHub | text files only, as one long comment: link the commit instead | no | no |
| E-mail | no: put a link into the text | no | no |
| Web chat | no: publish the file and send its URL (`self/web-routing.md`) | no | no |

A call the channel cannot do answers `unsupported`. NEVER send it again; use what the table offers. A Slack reaction that fails usually means that the bot lacks the `reactions:write` scope: file it with `/issues`.
