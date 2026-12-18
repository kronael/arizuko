# theme

Shared CSS, theme-toggle JS, and minimal HTML page scaffolding for every
HTML page a Go daemon serves.

## Purpose

arizuko serves HTML from several Go daemons that all need to look the
same: the login and OAuth pages in `auth`, onbod's onboarding flow, dashd's
console, and the `/dash/<daemon>/` page of `authd`, `onbod`, `proxyd`,
`routd`, `runed`, `webd` and every Go channel adapter
through `chanlib`. Rather than ship a template engine, all of
them pull a single CSS blob + a one-shot page wrapper from this
package. Dark/light theming, layout primitives (`page-center`,
`page-wide`, `cols`), card/button/table/form styles, and operator-grid
tiles are all defined once here.

No template engine. Pages are string-concatenated; callers escape user
input themselves (`html.EscapeString`) before wrapping with
`template.HTML(...)` and passing to `Page`.

## Public API

- `Head(title string) string` — `<head>` with charset, viewport,
  title (escaped + `arizuko — ` prefix), inlined `<style>{CSS}</style>`,
  and the pre-body `ThemeScript` so the saved theme is applied before
  first paint
- `Page(title string, body template.HTML) string` — full HTML document.
  Wraps `body` in a centered single-card layout (`page-center` +
  `card-md`) with the `arizuko` brand label and an escaped `<h2>` of
  the title. Use for the simple single-card screens (login, onboarding
  steps, confirmation pages).
- `CSS` — the raw stylesheet, exposed so callers building richer pages
  (dashd's multi-column console) can inline it inside their own
  `<style>` block without going through `Head`
- `ThemeScript` — inline `<script>` that reads `localStorage.hub-theme`
  (falling back to `prefers-color-scheme`) and sets
  `data-theme=dark|light` on `<html>` **before** body renders.
  Prevents flash-of-wrong-theme
- `ToggleScript` — `<script>` that wires `window.toggleTheme` to a
  `button.theme-toggle` element and renders the moon/sun glyph based
  on current theme. Include once at end of body when a page exposes
  the toggle button

- `ShellCSS` — appended after `CSS`, restyles the signed-in shell: a fixed
  icon rail on the left, flat surfaces, a system font; at 640 px the rail
  becomes a scrolling top row. dashd and the chat page share it
- `Shell(title, urlPath, operator, body)` — a full signed-in page for a daemon
  other than dashd: `Head`, `ToggleScript`, the rail, the content column.
  `Crumb(daemon)` and `Figs(...figs)` build its opening lines
- `LabelScript` — the phone layout's cell labels (see below)
- `NavLink`, `NavLinks` — the rail items in order (home, status, tasks,
  activity, **chat**, groups, …); `Desc` is the line under the item on dashd's hub. `Operator` hides a link from non-operators;
  `External` marks a link that leaves the htmx-boosted dash shell (`chat`
  → `/me/`, served by webd). The first link is the brand: callers copy the
  slice to relabel it
- `Rail(links, urlPath, operator, profile) string` — the `<nav class="rail">`
  for the page at `urlPath`: the visible links with `aria-current` on the
  current one, the profile link when `profile` is non-empty, the theme toggle

## When to use which

- Single-card login/confirmation page → call `Page(title, body)` and
  you're done.
- Multi-section dashboard with custom layout → write the HTML
  yourself; inline `Head(title)` then `<body>...</body>` and append
  `ToggleScript` if you render the toggle button.

## The cockpit convention

The hub is tiles and a daemon is tables. dashd's `/dash/services/` renders
one tile per daemon with a status dot. A daemon's own `/dash/<daemon>/` page
renders in dashd's shell through `Shell(title, urlPath, operator, body)`: the
icon rail, the wide content column, the same type and controls. The body opens
with `Crumb(daemon)` (the link back to the services hub), then the `<h1>`, then
`Figs(...)`: the page's counts in one row (a `Fig` can link, warn or err), then
tables. `routd`, `runed`, `authd`, `proxyd`, `webd`, `onbod` and the `chanlib`
adapter page all render this way.

At 640 px and below a table inside `.page-wide` stacks its cells: the header row
is hidden and `LabelScript` copies each header's text onto the cells below it as
`data-label`, so no page scrolls sideways. Checkboxes keep their natural width
and sit left of their label (`.check`).

## Dependencies

Standard library only (`html`, `html/template`).

## Files

- `theme.go` — `CSS`, `ShellCSS`, `NavLinks`, `Rail`, `ThemeScript`,
  `ToggleScript`, `Head`, `Page`.
  Single source of theme variables; if a daemon hand-rolls colours,
  it has drifted and should be ported back here.

## Related

- `auth/web.go`, `dashd/main.go`, `onbod/main.go`, `chanlib/dash.go` and
  each daemon's `dash.go` — consumers
- `template/web/CLAUDE.md` — voice/style for operator-facing web docs
  (separate surface; that's the static site, this is the dynamic
  operator pages)
