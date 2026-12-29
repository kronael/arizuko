# Render — commands and format gotchas

Read from `SKILL.md` in this directory before the first render.

## Web UI

Use `browse` for mode, viewport, waits and captures. Reload the edited
build. For a local file whose anchor changes, open `about:blank` before
reopening the file so the browser reads the new source. Compare viewport
images in matching browser modes. Capture a scrolled state for content below
the fold.

## Non-browser renders

```bash
convert -background none logo.svg -resize 400x400 ~/tmp/preview.png
pdftoppm -png -f 1 -l 1 file.pdf ~/tmp/out
```

## SVG gotchas

- NEVER use `<text>` elements — unreliable across contexts, favicons above
  all. Convert text to paths or skip it.
- NEVER use a gradient without a unique id — two SVGs on one page break each
  other. Prefer solid colours.
- NEVER use SVG for `og:image`/`twitter:image` — X's card crawler does not
  render SVG and drops the image silently, no error, just no card. Ship a
  rasterized PNG/JPG (1200x630), generated from the same SVG at build time so
  it cannot drift.
- Stroke widths for a 100x100 viewBox: thin details `stroke-width="2"`, main
  elements `4-5`, `stroke-linecap="round" stroke-linejoin="round"` for smooth
  joins.

## Email templates

- Inline CSS only, no external stylesheets.
- Table layouts, not flexbox or grid.
- Max 600px width.
- Touch targets 44px minimum.
