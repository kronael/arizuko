---
name: acquire
description: >
  Download video, audio and subtitles (yt-dlp), read static pages.
  USE for "download this video", "transcribe this", "scrape that page",
  gathering source material — also URLs to youtube/twitter/reddit/podcast
  pages, audio files, static HTML. NOT for JS-rendered/auth pages (use
  browse).
user-invocable: true
---

# Acquire

## Video (yt-dlp + ffmpeg)

```bash
# download video
yt-dlp -o '~/tmp/%(title)s.%(ext)s' '<url>'

# audio only (smaller, faster)
yt-dlp -x --audio-format mp3 -o '~/tmp/%(title)s.%(ext)s' '<url>'

# subtitles/transcript (no download)
yt-dlp --write-subs --write-auto-subs --sub-lang en --skip-download \
  -o '~/tmp/%(title)s' '<url>'

# metadata
yt-dlp --dump-json '<url>' | jq '{title, duration, description}'

# key frames
ffmpeg -i ~/tmp/video.mp4 -vf "fps=1/30" ~/tmp/frame_%03d.jpg
```

YouTube, Twitter/X, Reddit, TikTok, Vimeo, 1000+ more sites.
`yt-dlp --list-extractors` to check.

"Sign in to confirm you're not a bot" means that the site refuses this server's
address. NEVER retry and NEVER ask for the person's cookies: ask for the file or
the transcript, and say which site refused.

## Audio transcription

A voice or video message in the chat already carries its text in
`transcript=`. For a file from the web, take the subtitles. You have no
transcriber for the rest: ask the person to send the audio in the chat.

## Images

Claude reads images natively via Read tool:

```bash
curl -o ~/tmp/img.jpg '<url>'
```

## Web content

- Static: `curl -s '<url>'`
- JS-rendered / auth-required: `browse` skill

A 403 on every path of a site is your own network: `self/egress.md`.

## Rules

- ALWAYS prefer transcripts over raw media
- ALWAYS save intermediate files to `~/tmp/` (sendable via `send_file`)
- ALWAYS try `yt-dlp --dump-json` first — description/comments often suffice
- NEVER download full video when subtitles exist
