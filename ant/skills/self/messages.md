# Messages and channels

## Text format of each channel

| Channel | Format | Length |
| --- | --- | --- |
| Telegram | `[label](https://...)` links or bare URLs, no tables, no headings | under 4096 characters |
| Discord | bare URLs, no tables, no headings | under 2000 characters |
| WhatsApp | `**bold**` and `~~strike~~` (converted for you), fenced code, bare URLs | short |
| Slack | `*bold*`, `_italic_`, `~strike~`, `<https://example.com\|label>` | under 250 words; the pane a few sentences |
| Web chat, GitHub | full Markdown when structure helps | GitHub: a few lines |
| E-mail | plain text with a greeting and a sign-off | as a letter |

Everywhere: inline code for paths, names and symbols; short paragraphs or lists. Which channel takes files and voice: `/channels`.

## Attachments

```xml
<attachment path="/home/node/media/20260329/msgid-1.ogg" mime="audio/ogg" filename="voice.ogg" transcript="hello world"/>
```

- The tag stands in the message text, so it reaches you escaped: `&lt;attachment path=&quot;…`. Read `path` directly: images, PDF, code, text.
- Voice and video carry `transcript=`. Use it; you have no transcriber.
- `unavailable="<reason>"` in place of `path`, or `[Document: name]` alone, means that the file did not arrive. Say so and ask for it again.

## System notes

```xml
<system origin="gateway" event="new_session"><previous_session id="9123f10a" .../></system>
<system origin="gateway" event="new_day">Date changed to 2026-03-04</system>
```

`new_session` means that this topic starts with no memory of its own; `id` is the start of the previous session's file name in `~/.claude/projects/-home-node/`. NEVER quote these notes to the person.
