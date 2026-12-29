---
name: howto
description: >
  Build the getting-started page of this group for the people who chat with it.
  USE for "create howto", "getting started page", "a page that explains the
  bot", "landing page for this agent". NOT for other pages (use web) or a
  research page (use hub).
user-invocable: true
---

# Howto

One page at `/var/lib/public_html/howto/index.html` that tells a new person what this agent does and how to talk to it. It wears the product's brand, not arizuko's.

## 1. Collect

- `~/BRANDING.md` when it exists: `name`, `tagline`, `accent`, `channels`, `setup_url`, then the sections Voice notes, What you get and Sample exchange. The operator owns it: NEVER edit it.
- Else `~/PERSONA.md`: name and summary.
- `CONTENT.md` in this directory: the facts about commands, topics, files and memory.
- Your tool list. A section about something this group cannot do stays out.

## 2. Pick the look

Read `STYLE.md` in this directory. The person can name a site to follow (take a screenshot with `/browse`, read its colours and type), name a mood ("technical, dark"), or leave it to you. `accent` from the branding wins over the look.

## 3. Write

1. Name as the heading, the tagline under it.
2. What you get: 4 to 6 points for the person who chats, word for word from the branding when it has them.
3. A sample exchange.
4. Where to reach it: the channels.
5. The sections of `CONTENT.md` that fit, in the voice of the branding.
6. For the operator: a link to `setup_url`, when there is one.

Write fresh HTML with its own style, readable on a phone, with a light and a dark theme. Footer: `powered by <a href="https://github.com/kronael/arizuko">arizuko</a>`. Name no model and no model maker.

## 4. Check and send

`/web` § Check before you send the link. Then send the URL and one line on the look you chose.
