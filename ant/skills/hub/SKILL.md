---
name: hub
description: >
  Explore a subject as short linked pages with a clickable map that grows where
  the reader taps. USE for "build a hub", "research hub", "explore X", "map the
  field of X", "help me find a X to buy", and for a message that opens with
  "Hub request:". NOT for one fact (use find) or a page without research (use web).
user-invocable: true
---

# Hub

A hub starts with one page and grows where the reader taps. The reader's aim gets sharper on the way.

## Start

1. **Choose the flavour**: `field.md` for a subject to understand, `shopping.md` for a thing to buy. Read that file. It names what a page is, where facts come from and when the hub is done.
2. **Write the aim** in the map file as you understand it. Ask only when two readings lead to different first pages.
3. **Research the first page** with `/find`. Facts go to `~/facts/`, with date and source and without a judgement: "costs 120 €" is a fact, "too expensive" depends on the aim.
4. **Write one page** in the map file and up to eight tiles around it. Most tiles are not written yet.
5. **Build, check, send** the URL (§ Build).

## A page is short

Title, one-sentence TL;DR, one picture, two to five sentences with their sources, tiles. Nothing more. Each sentence holds one fact in at most 20 words: what does not fit is a `deeper` tile.

| Tile | Leads to | At most |
| --- | --- | --- |
| `broader` | the subject one level up | 1 |
| `deeper` | one part of this in detail | 3 |
| `similar` | the same kind of thing | 2 |
| `with` | what goes with it or fills what it lacks | 2 |
| `far` | another subject that shares one idea | 1 |
| `pick` | what you find worth a look | 2 |

- ALWAYS name the real topic on a tile, and say in one short sentence why to go there.
- A tile without `to` is shown dashed: the reader ticks it to ask for the page.

## The map file

`~/workspace/hubs/<name>/map.toml`, with its images beside it. The first `[[page]]` is the start page.

```toml
title = "Chairs"
url = "https://<host>/pub/<folder>/chairs/"
flavour = "shopping"
assets = "/pub/arizuko/assets/"     # the folder with the site's hub.css and hub.js
chat = "https://t.me/<bot name>"    # or https://wa.me/<number>; leave it out on other channels

[meta]                              # the page tags the site asks for, if any

[[aim]]                             # the newest is the last
date = 2027-01-02
text = "A chair for eight hours a day."
why = "First aim."

[[page]]
id = "chairs"
title = "Office chairs"
tldr = "Fit matters more than price."
image = "chair.jpg"
alt = "A mesh chair from the side"
text = """Two to five sentences with [a source](https://example.com)."""

[[page.tile]]
kind = "deeper"
title = "Mesh backs"
why = "Cooler in summer."
to = "mesh"                         # a page id, or a path or URL outside this hub
```

`chat` opens that chat with the request typed in. You cannot read the bot name or the number: take it from the map file of another hub, else ask the user. ALWAYS leave `chat` out until you have it, NEVER write a placeholder.

## Build

```bash
python3.14 "$CLAUDE_CONFIG_DIR/skills/hub/hub.py" ~/workspace/hubs/<name>/map.toml /var/lib/public_html/<name>
```

It writes each page and `map/`, the map of all places. It writes nothing and names each fault when the map file is wrong. NEVER edit the HTML: change the map file and build again. Check the URL and commit as `/web` says.

## A request comes back

The reader ticks tiles or writes, and you get a message:

```
Hub request: Chairs
Page: https://…/chairs/
Explore: Deeper: Mesh backs
Used is fine too, up to 200 €.
```

1. **Aim.** When the reader's words change what they look for, add an `[[aim]]` with the reason. NEVER change an old one. Facts stay. Look again at which tiles you offer.
2. **Research** all asked places side by side, at most three at a time. ALWAYS check `~/facts/` first.
3. **Write** one page for each, give every tile that names it a `to`, and put new tiles around it. Replace a tile that no longer serves the aim, unless its page is written.
4. **Check the links.** The `why` of a tile has to be true on the page it leads to: read each one with both pages and rewrite it where it is not. When two pages disagree, correct the fact first and then the page. Make small edits, at most three rounds: a page that is rewritten again and again loses content.
5. **Build and send** one message: the new pages with their URLs, and the aim when it changed.

A wish without a tile is a request too: find the page where it belongs.
