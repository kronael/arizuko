package theme

import (
	"fmt"
	"html"
	"html/template"
	"net/http"
	"os"
	"strings"
)

// CSS is the shared arizuko stylesheet. All theme variables, resets,
// and component classes live here. Consumers embed it via Head() or
// Page(), or inline it directly inside <style> tags.
const CSS = `
:root {
  --bg: #0a0e1a;          /* deep navy, not pure black */
  --fg: #f0f0ea;          /* warm off-white */
  --bright: #f8f9fa;
  --dim: #a0a8b8;
  --accent: #d4af37;      /* arizuko gold — THE brand color */
  --accent2: #4a90e2;     /* secondary blue (use for info/links where gold would clash) */
  --accent3: #87ceeb;     /* sky blue — section headers, structural hierarchy */
  --card: #151b28;        /* dark navy card bg */
  --card-hover: #1c2436;
  --code-bg: #1a2332;
  --border: #1e2d42;      /* navy border */
  --danger: #e5484d;
  --warn: #fa0;
  --ok: #4ade80;
  --hover: rgba(212,175,55,.07);   /* subtle gold hover wash — used by the current nav link */
  --shadow: 0 1px 3px rgba(0,0,0,.5), 0 1px 2px rgba(0,0,0,.4);
  --shadow-lg: 0 4px 16px rgba(0,0,0,.6);
  --radius: 8px;
  --transition: .15s ease;
  --on-accent: #0a0e1a;   /* ink on the accent fill */
  --on-danger: #0a0e1a;
}
[data-theme=light] {
  --bg: #fafaf8;
  --fg: #1a1a1a;
  --bright: #0a0a0a;
  --dim: #404040;
  --accent: #8b6914;      /* darker gold for contrast on light bg */
  --accent2: #1d4ed8;
  --accent3: #1e40af;     /* deep blue for section headers on light bg */
  --card: #ffffff;
  --card-hover: #f5f4f0;
  --code-bg: #f0f0ec;
  --border: #d4d0c8;
  --danger: #cf222e;
  --warn: #a35200;
  --ok: #1a7f37;
  --hover: rgba(139,105,20,.06);
  --shadow: 0 1px 3px rgba(0,0,0,.08), 0 1px 2px rgba(0,0,0,.06);
  --shadow-lg: 0 4px 12px rgba(0,0,0,.1);
  --on-accent: #fff;
  --on-danger: #fff;
}

*, *::before, *::after { box-sizing: border-box; margin: 0; padding: 0; }

body {
  font-family: "SF Mono", "JetBrains Mono", "Fira Code", Consolas,
               "Liberation Mono", monospace;
  font-size: 14px;
  line-height: 1.55;
  color: var(--fg);
  background: var(--bg);
  -webkit-font-smoothing: antialiased;
}
code, pre, .mono, .id {
  font-family: inherit;
  font-size: .92em;
}
code, .id {
  background: var(--code-bg);
  padding: 1px 5px;
  border-radius: 3px;
  border: 1px solid var(--border);
}
pre code { background: none; padding: 0; border: 0; }

/* --- Layout --- */
.page-center {
  display: flex; justify-content: center; align-items: center;
  min-height: 100vh; padding: 1rem;
}
.page-wide {
  max-width: 1100px; margin: 0 auto;
  padding: 2rem 1.5rem;
}

/* --- Cards --- */
.card {
  background: var(--card);
  border: 1px solid var(--border);
  border-radius: var(--radius);
  box-shadow: var(--shadow);
  padding: 1.5rem;
}
.card-sm { max-width: 400px; width: 100%; }
.card-md { max-width: 520px; width: 100%; }
.card-lg { max-width: 680px; width: 100%; }
.card-full { width: 100%; }

/* --- Typography --- */
.brand { color: var(--accent); font-weight: 700; letter-spacing: -.02em; }
h1 { font-size: 1.5em; color: var(--fg); font-weight: 600; margin-bottom: .25em; }
h2 {
  font-size: 1.05em; color: var(--accent3); font-weight: 600;
  margin: 1.4em 0 .6em;
  padding-bottom: .3em;
  border-bottom: 1px solid var(--border);
}
h3 { font-size: .95em; color: var(--fg); font-weight: 600; margin: 1em 0 .4em; }
.crumbs { color: var(--dim); font-size: .85em; margin-bottom: .25em; }
.crumbs a { color: var(--dim); }
.crumbs a:hover { color: var(--accent); }
p { margin: .4em 0; }
.dim { color: var(--dim); font-size: .85em; }
.sub { color: var(--dim); font-size: .85em; text-align: center; margin: 0 0 1.2em; }

/* --- Links --- */
a { color: var(--accent); text-decoration: none; transition: color var(--transition); }
a:hover { text-decoration: underline; }

/* --- Forms --- */
input, select {
  width: 100%;
  padding: .55rem .75rem;
  margin: .25rem 0;
  border: 1px solid var(--border);
  border-radius: 6px;
  background: var(--bg);
  color: var(--fg);
  font-family: inherit;
  font-size: .9em;
  transition: border-color var(--transition), box-shadow var(--transition);
}
input:focus, select:focus {
  outline: none;
  border-color: var(--accent);
  box-shadow: 0 0 0 2px rgba(212,175,55,.2);
}
input::placeholder, textarea::placeholder { color: var(--dim); }
button:disabled, .btn:disabled { opacity: .5; cursor: not-allowed; }

/* --- Buttons --- */
button, .btn {
  display: inline-block;
  padding: .55rem 1.2rem;
  background: var(--accent);
  color: var(--on-accent);
  border: none;
  border-radius: 6px;
  cursor: pointer;
  font-family: inherit;
  font-weight: 600;
  font-size: .9em;
  transition: opacity var(--transition);
  text-decoration: none;
  text-align: center;
}
button:hover, .btn:hover { opacity: .88; }
.btn-danger { background: var(--danger); color: var(--on-danger); }
.btn-secondary {
  background: transparent;
  color: var(--fg);
  border: 1px solid var(--border);
}
.btn-secondary:hover { border-color: var(--accent); color: var(--accent); }
.btn-primary { background: var(--accent); color: var(--on-accent); }

/* --- OAuth buttons --- */
.sep { color: var(--dim); text-align: center; margin: 1em 0 .5em; font-size: .8em; }
.oauth-btn {
  display: block; width: 100%;
  padding: .55rem; margin-top: .4em;
  background: var(--bg); color: var(--fg);
  border: 1px solid var(--border); border-radius: 6px;
  text-align: center; text-decoration: none; font-size: .9em;
  transition: border-color var(--transition), color var(--transition);
}
.oauth-btn:hover { border-color: var(--accent); color: var(--accent); text-decoration: none; }

/* --- Tables --- */
table { border-collapse: collapse; width: 100%; font-size: .9em; margin: .5rem 0; }
th, td { text-align: left; padding: .5rem .75rem; border-bottom: 1px solid var(--border); }
th {
  color: var(--dim); font-weight: 600;
  font-size: .8em;
  background: var(--bg);
  position: sticky; top: 0;
  border-bottom: 1px solid var(--border);
}
tbody tr:nth-child(even) td { background: rgba(127,127,127,.04); }
tbody tr:hover td { background: var(--card-hover); }
td:first-child { white-space: nowrap; }
.num { text-align: right; font-variant-numeric: tabular-nums; font-family: "SF Mono", monospace; }
.empty { color: var(--dim); font-style: italic; padding: 1.5rem; text-align: center; }

/* --- Status dots --- */
.dot {
  display: inline-block; width: 8px; height: 8px;
  border-radius: 50%; margin-left: .4em; vertical-align: middle;
}
.dot-ok { background: var(--ok); }
.dot-warn { background: var(--warn); }
.dot-err { background: var(--danger); }
.dot-unknown { background: var(--dim); }
.ok, .tile.ok { color: var(--ok); }
.warn, .tile.warn { color: var(--warn); }
.err, .tile.err { color: var(--danger); }

/* --- Grid tiles (dashd portal) --- */
.tiles {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
  gap: .8rem; margin-top: 1em;
}
.tile {
  background: var(--card); border: 1px solid var(--border);
  border-radius: var(--radius); padding: 1em; color: var(--fg);
  transition: border-color var(--transition), box-shadow var(--transition);
}
.tile:hover { border-color: var(--accent); box-shadow: var(--shadow); text-decoration: none; }
.tile h2 { margin: 0 0 .3em; font-size: .95em; color: var(--fg); border: none; padding: 0; font-weight: 600; }
.tile p { color: var(--dim); font-size: .85em; margin: 0; }

/* --- Services hub (dashd) --- */
.services-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(220px, 1fr));
  gap: 1rem; margin: 1rem 0;
}
.service-tile {
  border: 1px solid var(--border); border-radius: var(--radius);
  padding: 1rem; background: var(--card);
}
.service-tile h3 { margin: 0 0 .25rem; font-size: 1rem; border: none; padding: 0; }
.service-tile .desc { color: var(--dim); font-size: .85em; margin: .25rem 0; }
.status-ok { color: var(--ok); }
.status-err { color: var(--danger); }
.status-unknown { color: var(--dim); }

/* --- Code --- */
pre, code { background: var(--code-bg); border-radius: 3px; }
code { padding: .15em .4em; font-size: .9em; }
pre { padding: 1em; overflow: auto; max-height: 400px; border: 1px solid var(--border); }

/* --- Details/Accordion --- */
details { margin: .3em 0; }
details summary { cursor: pointer; padding: .3em 0; color: var(--fg); }
details summary:hover { color: var(--accent); }
.group-detail {
  margin: .5em 0 .5em 1em; font-size: .9em;
  padding-left: .8em; border-left: 1px solid var(--border);
}

/* --- Banners --- */
.banner-ok, .banner-warn, .banner-err {
  padding: .6em 1em; margin: 1em 0; border-radius: 6px; border: 1px solid;
}
.banner-ok { background: color-mix(in srgb, var(--ok) 7%, var(--bg)); border-color: var(--ok); color: var(--fg); }
.banner-warn { background: color-mix(in srgb, var(--warn) 8%, var(--bg)); border-color: var(--warn); color: var(--fg); }
.banner-err { background: color-mix(in srgb, var(--danger) 8%, var(--bg)); border-color: var(--danger); color: var(--fg); }

/* --- Nav (dashd) --- */
nav { gap: .5rem; padding: .6rem 0 .8rem; border-bottom: 1px solid var(--border); margin-bottom: 1.2rem; }
nav a { font-size: .87em; padding: .25em .5em; border-radius: 4px; color: var(--dim); transition: color var(--transition), background var(--transition); }
nav a:hover { color: var(--fg); text-decoration: none; }
nav a[aria-current="page"] { color: var(--accent); font-weight: 600; background: var(--hover); }
nav a:first-child { color: var(--accent); font-weight: 700; font-size: .95em; }  /* brand link */

/* --- Theme toggle --- */
.theme-toggle {
  position: fixed; top: 1em; right: 1em;
  background: var(--card); border: 1px solid var(--border);
  border-radius: 50%; width: 2.2em; height: 2.2em;
  cursor: pointer; font-size: 1em; color: var(--fg);
  transition: transform .3s;
}
.theme-toggle:hover { transform: rotate(20deg); }

/* --- Two-column responsive layout --- */
.cols {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 1.2rem;
  margin: 1rem 0;
}
.cols > .card-full { grid-column: 1 / -1; }
.cols-3 {
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  gap: 1.2rem;
  margin: 1rem 0;
}

/* --- Section cards (onbod dashboard) --- */
.section {
  background: var(--card);
  border: 1px solid var(--border);
  border-radius: var(--radius);
  padding: 1.2rem 1.4rem;
  box-shadow: var(--shadow);
}
.section h3 {
  margin: 0 0 .6em;
  padding-bottom: .3em;
  border-bottom: 1px solid var(--border);
}
.section table { margin: 0; }

/* --- User header --- */
.user-header {
  display: flex; align-items: center; gap: .8rem;
  margin-bottom: 1.2rem;
}
.user-avatar {
  width: 2.8rem; height: 2.8rem;
  border-radius: 50%;
  background: var(--accent);
  color: var(--bg);
  display: flex; align-items: center; justify-content: center;
  font-size: 1.2em; font-weight: bold;
  flex-shrink: 0;
}
.user-meta .dim { margin-top: .1em; }

/* --- Empty states --- */
.empty {
  color: var(--dim); font-size: .85em;
  padding: .6rem .7rem;
  font-style: italic;
}

/* --- Responsive --- */
@media (max-width: 768px) {
  body { font-size: 13px; }
  .page-wide { padding: 1.5rem 1rem; }
  .cols { grid-template-columns: 1fr; }
  .cols-3 { grid-template-columns: 1fr; }
  .card { padding: 1.2rem; }
}
@media (max-width: 480px) {
  body { font-size: 12px; }
  .page-wide { padding: 1rem .8rem; }
  .card { padding: 1rem; }
}

/* --- htmx indicators --- */
.htmx-indicator { display: none; }
.htmx-request .htmx-indicator { display: inline; }
#global-spinner.htmx-indicator { display: none; }
.htmx-request#global-spinner { display: block; }

/* --- Form rows --- */
.form-row { margin: 0.5em 0; }
.form-row label { display: flex; align-items: baseline; gap: 0.5em; }

/* --- Utility --- */
.form-narrow { max-width: 420px; }
.form-inline { display: inline; }
.filter-row { display: flex; gap: .5rem; flex-wrap: wrap; align-items: center; margin-bottom: 1rem; }
.plain-list { list-style: none; padding: 0; }
.code-xl { font-size: 1.4em; }

/* --- Tool browser --- */
.tool-card { margin: 0.6em 0; border: 1px solid var(--border); border-radius: 4px; padding: 0.4em 0.8em; }
.tool-card summary { cursor: pointer; font-family: "SF Mono", "JetBrains Mono", Consolas, "Liberation Mono", monospace; font-weight: 600; }
.tool-card p { margin: 0.4em 0 0.2em; }
.tool-card pre { margin: 0.4em 0; font-size: 0.85em; }
`

// ThemeScript initializes the theme from localStorage or system preference.
// Must run before body renders to prevent flash of wrong theme.
const ThemeScript = `<script>(function(){var t=localStorage.getItem('hub-theme')||(matchMedia('(prefers-color-scheme: dark)').matches?'dark':'light');document.documentElement.setAttribute('data-theme',t)})();</script>`

// ToggleScript adds the theme toggle button behavior. Include after body
// content or at end of head. Requires a <button class="theme-toggle"> in
// the DOM.
const ToggleScript = `<script>(function(){function themeIcon(t){return t==='dark'?'☀️':'\u{1F319}'}window.toggleTheme=function(){var c=document.documentElement.getAttribute('data-theme')==='dark'?'light':'dark';document.documentElement.setAttribute('data-theme',c);localStorage.setItem('hub-theme',c);var b=document.querySelector('.theme-toggle');if(b)b.textContent=themeIcon(c)};document.addEventListener('DOMContentLoaded',function(){var c=document.querySelector('nav.rail a[aria-current]');if(c&&c.scrollIntoView)c.scrollIntoView({inline:'center',block:'nearest'});var b=document.querySelector('.theme-toggle');if(b){b.textContent=themeIcon(document.documentElement.getAttribute('data-theme'));b.addEventListener('click',toggleTheme)}})})();</script>`

// LabelScript copies each header cell's text onto the cells below it, so the
// phone layout, which stacks a row's cells, can name each value.
const LabelScript = `<script>(function(){function label(r){(r||document).querySelectorAll('table').forEach(function(t){var h=[];t.querySelectorAll('thead th').forEach(function(c){h.push(c.textContent.trim())});if(!h.length)return;t.querySelectorAll('tbody tr').forEach(function(tr){Array.prototype.forEach.call(tr.children,function(c,i){if(c.tagName==='TD'&&h[i]&&!c.hasAttribute('data-label'))c.setAttribute('data-label',h[i])})})})}document.addEventListener('DOMContentLoaded',function(){label()});document.addEventListener('htmx:afterSettle',function(){label()})})();</script>`

// Brand is the instance's name, ASSISTANT_NAME, on the page title and the
// first rail item.
func Brand() string {
	if v := os.Getenv("ASSISTANT_NAME"); v != "" {
		return v
	}
	return "arizuko"
}

// Accent is DASH_ACCENT_COLOR, or "" for the theme's own.
func Accent() string { return os.Getenv("DASH_ACCENT_COLOR") }

// Links is NavLinks with the first item labelled by Brand.
func Links() []NavLink {
	links := append([]NavLink(nil), NavLinks...)
	links[0].Label = Brand()
	return links
}

func Head(title string) string {
	css := CSS + ShellCSS
	if v := Accent(); v != "" {
		css += `:root{--accent:` + v + `}`
	}
	return `<head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>` +
		html.EscapeString(title) + ` — ` + html.EscapeString(Brand()) + `</title><style>` + css + `</style>` + ThemeScript + LabelScript + `</head>`
}

// body is template.HTML: callers MUST escape any user input
// (html.EscapeString / template.HTMLEscapeString) before wrapping with
// template.HTML(...).
func Page(title string, body template.HTML) string {
	return `<!DOCTYPE html><html>` + Head(title) +
		`<body><div class="page-center"><div class="card card-md"><p class="brand">arizuko</p><h2>` +
		html.EscapeString(title) + `</h2>` + string(body) +
		`</div></div></body></html>`
}

// ShellCSS follows CSS and restyles the shell of a signed-in page: a fixed icon
// rail on the left, flat surfaces, a system font. Phone width turns the rail
// into a scrolling top row.
const ShellCSS = `
:root { --rail: 52px; --muted: rgba(127,127,127,.14); }
body { font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, "Helvetica Neue", Arial, sans-serif; font-size: 14px; line-height: 1.5; }
code, pre, .mono, .id { font-family: "SF Mono", "JetBrains Mono", Consolas, "Liberation Mono", monospace; }
.page-wide { max-width: 1280px; margin: 0 0 0 var(--rail); padding: 1.75rem 2.5rem 3rem; }
h1 { font-size: 1.4em; margin-bottom: .5em; }
h2 { color: var(--fg); font-size: 1em; margin: 2em 0 .6em; }
.brand { color: var(--fg); }
input, select, textarea { border-radius: 4px; box-shadow: none; }
input:focus, select:focus, textarea:focus { box-shadow: none; border-color: var(--accent); }
textarea { padding: .5rem .7rem; border: 1px solid var(--border); background: var(--bg); color: var(--fg); font: inherit; }
button, .btn { border-radius: 4px; font-weight: 500; }
th { font-weight: 500; }
tbody tr:nth-child(even) td { background: transparent; }
tbody tr:hover td { background: var(--muted); }
.card, .section, .tile, .service-tile { box-shadow: none; border-radius: 4px; }
.tiles { gap: 0; border-top: 1px solid var(--border); }
.tile { border: 0; border-bottom: 1px solid var(--border); border-radius: 0; background: transparent; padding: .8em .2em; }
.tile:hover { border-color: var(--border); box-shadow: none; background: var(--muted); }
.banner-ok, .banner-warn, .banner-err { border-radius: 4px; }
input[type=checkbox], input[type=radio] { width: auto; margin: 0 .5em 0 0; flex: none; align-self: baseline; accent-color: var(--accent); }
.check { margin: .5em 0; max-width: 640px; }
.check label { display: flex; align-items: baseline; gap: 0; cursor: pointer; }
.check .dim { margin-left: .4em; }
.crumbs { margin-bottom: .6em; }
.figs { display: flex; flex-wrap: wrap; gap: .4rem 2rem; margin: 1em 0 1.4em; padding: .7em 0; border-top: 1px solid var(--border); border-bottom: 1px solid var(--border); }
.figs div { display: flex; align-items: baseline; gap: .5em; }
.figs dd { font-size: 1.3em; font-weight: 600; font-variant-numeric: tabular-nums; order: -1; }
.figs dt { color: var(--dim); }
.figs .warn dd { color: var(--warn); }
.figs .err dd { color: var(--danger); }
.filter-row input, .filter-row select { width: auto; margin: 0; }
td details { margin: 0; }
td dl { display: grid; grid-template-columns: auto 1fr; gap: .1em .8em; margin-top: .3em; }
td dt { color: var(--dim); }
td dd { overflow-wrap: anywhere; }
.dash-cols { display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1fr); gap: 0 3rem; align-items: start; }
.form-row { max-width: 640px; }
.form-row label { flex-direction: column; align-items: stretch; gap: .2em; }

nav.rail {
  position: fixed; top: 0; left: 0; bottom: 0; width: var(--rail);
  display: flex; flex-direction: column; align-items: center; gap: 2px;
  margin: 0; padding: .5rem 0; overflow-y: auto;
  background: var(--bg); border: 0; border-right: 1px solid var(--border);
}
nav.rail a, nav.rail .theme-toggle {
  display: flex; align-items: center; justify-content: center; flex: none;
  width: 36px; height: 36px; padding: 0; border-radius: 4px;
  color: var(--dim); background: transparent; font-size: 1em; font-weight: normal;
  border-left: 2px solid transparent;
}
nav.rail a:hover, nav.rail .theme-toggle:hover { color: var(--fg); background: var(--muted); text-decoration: none; transform: none; opacity: 1; }
nav.rail a[aria-current="page"] { color: var(--fg); background: var(--muted); border-left-color: var(--accent); }
nav.rail svg { width: 18px; height: 18px; fill: none; stroke: currentColor; stroke-width: 1.8; stroke-linecap: round; stroke-linejoin: round; }
nav.rail .rail-gap { flex: 1 0 .5rem; }
nav.rail .theme-toggle { position: static; border-top: 0; border-right: 0; border-bottom: 0; font-size: 0; cursor: pointer; }
nav.rail .theme-toggle::before {
  content: ""; width: 18px; height: 18px; background: currentColor;
  -webkit-mask: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='black' stroke-width='1.8'%3E%3Ccircle cx='12' cy='12' r='8.5'/%3E%3Cpath d='M12 3.5v17a8.5 8.5 0 0 0 0-17z' fill='black'/%3E%3C/svg%3E") center / contain no-repeat;
  mask: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='black' stroke-width='1.8'%3E%3Ccircle cx='12' cy='12' r='8.5'/%3E%3Cpath d='M12 3.5v17a8.5 8.5 0 0 0 0-17z' fill='black'/%3E%3C/svg%3E") center / contain no-repeat;
}
#global-spinner { position: fixed; top: 8px; right: 12px; }

@media (max-width: 640px) {
  nav.rail {
    position: sticky; bottom: auto; width: auto; height: 48px;
    flex-direction: row; padding: 0 .5rem; overflow-x: auto; overflow-y: hidden;
    border-right: 0; border-bottom: 1px solid var(--border); z-index: 1;
  }
  nav.rail a, nav.rail .theme-toggle { border-left: 0; border-bottom: 2px solid transparent; }
  nav.rail a[aria-current="page"] { border-bottom-color: var(--accent); }
  .page-wide { margin: 0; padding: 1.25rem 1rem 2rem; overflow-wrap: anywhere; }
  .page-wide :is(table, thead, tbody, tr, th, td) { display: block; }
  .page-wide table { overflow-wrap: anywhere; }
  .page-wide thead { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }
  .page-wide tr { padding: .5rem 0; border-bottom: 1px solid var(--border); }
  .page-wide :is(th, td, td:first-child) { padding: .1rem 0; border: 0; white-space: normal; background: transparent; }
  .page-wide td[data-label]::before { content: attr(data-label); display: inline-block; min-width: 6.5em; margin-right: .5em; color: var(--dim); font-size: .85em; }
  .page-wide td:empty { display: none; }
  .dash-cols { grid-template-columns: minmax(0, 1fr); }
  .figs { gap: .4rem 1.2rem; }
}
`

// NavLink is one rail item. Operator links show to operators only. External
// links leave the htmx-boosted shell and load as a full page.
type NavLink struct {
	Href, Label, Icon string
	Operator          bool
	External          bool
	// Desc is the line under the item on the hub page.
	Desc string
}

// NavLinks is the rail of the signed-in shell, in order. The first link is
// the brand: callers copy the slice to relabel it.
var NavLinks = []NavLink{
	{"/dash/", "arizuko", `<path d="M3 11l9-7 9 7"/><path d="M5 10v10h14V10"/>`, false, false, ""},
	{"/dash/status/", "status", `<path d="M3 12h4l3-8 4 16 3-8h4"/>`, false, false, "groups and chats that need attention"},
	{"/dash/tasks/", "tasks", `<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>`, false, false, "scheduled jobs"},
	{"/dash/activity/", "activity", `<path d="M4 6h16"/><path d="M4 12h10"/><path d="M4 18h13"/>`, false, false, "message flow"},
	{"/me/", "chat", `<path d="M4 5h16v11H9l-5 4z"/>`, false, true, "talk to an agent in the browser"},
	{"/dash/groups/", "groups", `<circle cx="9" cy="8" r="3.5"/><path d="M3 20c0-3.5 2.7-6 6-6s6 2.5 6 6"/><path d="M16 4.5a3.5 3.5 0 0 1 0 7"/><path d="M18 14c2 .7 3 2.8 3 6"/>`, false, false, "agents and their settings"},
	{"/dash/routes/", "routes", `<path d="M4 7h5l6 10h5"/><path d="M4 17h5l2-3.3"/><path d="M15 7h5"/><path d="M17 4l3 3-3 3"/><path d="M17 14l3 3-3 3"/>`, false, false, "where each chat goes"},
	{"/dash/github_sources/", "GitHub sources", `<path d="M8 6l-6 6 6 6"/><path d="M16 6l6 6-6 6"/>`, false, false, "connect repositories and GitHub Apps"},
	{"/dash/services/", "services", `<rect x="3" y="4" width="18" height="7" rx="1"/><rect x="3" y="13" width="18" height="7" rx="1"/><path d="M7 7.5h.01"/><path d="M7 16.5h.01"/>`, true, false, "daemon health"},
	{"/dash/packages/", "packages", `<path d="M3 7l9-4 9 4v10l-9 4-9-4z"/><path d="M3 7l9 4 9-4"/><path d="M12 11v10"/>`, true, false, "installed packages"},
	{"/dash/invites/", "invites", `<rect x="3" y="5" width="18" height="14" rx="1"/><path d="M3 7l9 6 9-6"/>`, true, false, "onboarding links"},
	{"/dash/approvals/", "approvals", `<circle cx="12" cy="12" r="9"/><path d="M8 12l3 3 5-6"/>`, false, false, "tool calls waiting for a yes or no"},
	{"/dash/audit/", "audit", `<path d="M6 3h9l4 4v14H6z"/><path d="M14 3v5h5"/><path d="M9 12h7"/><path d="M9 16h7"/>`, true, false, "who did what"},
	{"/dash/usage/", "usage", `<path d="M4 20V11"/><path d="M10 20V4"/><path d="M16 20v-7"/><path d="M3 20h18"/>`, true, false, "cost and volume per group"},
	{"/dash/engagement/", "engagement", `<path d="M10 14a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0-5.7-5.7l-1 1"/><path d="M14 10a4 4 0 0 0-5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1-1"/>`, true, false, "chats an agent is engaged in"},
	{"/dash/turn-control/", "waiting turns", `<path d="M6 3h12"/><path d="M6 21h12"/><path d="M7 3v3l5 6 5-6V3"/><path d="M7 21v-3l5-6 5 6v3"/>`, true, false, "turns held back, with retry"},
	{"/dash/memory/", "memory", `<path d="M4 4h6a2 2 0 0 1 2 2v14a2 2 0 0 0-2-2H4z"/><path d="M20 4h-6a2 2 0 0 0-2 2v14a2 2 0 0 1 2-2h6z"/>`, false, false, "what each agent remembers"},
}

// ProfileIcon is the rail icon of the profile link.
const ProfileIcon = `<circle cx="12" cy="8" r="4"/><path d="M4 21c0-4 3.6-7 8-7s8 3 8 7"/>`

// Rail renders the icon rail for the page at urlPath. Operator links show
// when operator is true. A non-empty profile adds the profile link under that
// label. The theme toggle ends the rail.
func Rail(links []NavLink, urlPath string, operator bool, profile string) string {
	var b strings.Builder
	b.WriteString(`<nav class="rail" hx-boost="true" hx-target="#content" hx-swap="innerHTML" hx-indicator="#global-spinner">`)
	for _, l := range links {
		if l.Operator && !operator {
			continue
		}
		var active bool
		if l.Href == "/dash/" {
			active = urlPath == "" || urlPath == "/dash/" || urlPath == "/dash"
		} else {
			active = strings.HasPrefix(urlPath, l.Href)
		}
		railLink(&b, l.Href, l.Label, l.Icon, active, l.External)
	}
	b.WriteString(`<span class="rail-gap"></span>`)
	if profile != "" {
		railLink(&b, "/dash/profile/", profile, ProfileIcon, strings.HasPrefix(urlPath, "/dash/profile/"), false)
	}
	b.WriteString(`<button class="theme-toggle" title="theme" aria-label="theme"></button></nav>`)
	return b.String()
}

func railLink(b *strings.Builder, href, label, icon string, active, external bool) {
	attrs := ""
	if active {
		attrs += ` aria-current="page"`
	}
	if external {
		attrs += ` hx-boost="false"`
	}
	e := html.EscapeString(label)
	fmt.Fprintf(b, `<a href=%q title="%s" aria-label="%s"%s><svg viewBox="0 0 24 24" aria-hidden="true">%s</svg></a>`,
		href, e, e, attrs, icon)
}

// ProfileLabel is the profile item's label: the signed-in name, with
// "(operator)" for an operator. "" when the proxy sent no identity.
func ProfileLabel(r *http.Request, operator bool) string {
	name := r.Header.Get("X-User-Name")
	if name == "" {
		sub := r.Header.Get("X-User-Sub")
		if _, after, ok := strings.Cut(sub, ":"); ok {
			name = after
		} else {
			name = sub
		}
	}
	if name != "" && operator {
		name += " (operator)"
	}
	return name
}

// Shell renders a signed-in page of a daemon other than dashd in dashd's shell:
// the rail, the wide content column, the same type and controls. urlPath marks
// the rail item that is current; operator shows the operator items.
func Shell(r *http.Request, title, urlPath string, operator bool, body template.HTML) string {
	return `<!DOCTYPE html><html>` + Head(title) + ToggleScript +
		`<body>` + Rail(Links(), urlPath, operator, ProfileLabel(r, operator)) +
		`<div class="page-wide"><div id="content">` + string(body) + `</div></div></body></html>`
}

// Crumb is the line above a daemon page's title: the services hub it hangs
// under, then the daemon.
func Crumb(daemon string) string {
	return `<p class="crumbs"><a href="/dash/services/">Services</a> › ` + html.EscapeString(daemon) + `</p>`
}

// Fig is one figure of a daemon page: a count and what it counts. Warn colours
// the count when the figure is something an operator should act on; Err when it
// is broken.
type Fig struct {
	Label string
	N     string
	Href  string // when set, the count links there
	Warn  bool
	Err   bool // wins over Warn
}

// Figs renders figures as one row.
func Figs(figs ...Fig) string {
	var b strings.Builder
	b.WriteString(`<dl class="figs">`)
	for _, f := range figs {
		class := ""
		switch {
		case f.Err:
			class = ` class="err"`
		case f.Warn:
			class = ` class="warn"`
		}
		n := html.EscapeString(f.N)
		if f.Href != "" {
			n = `<a href="` + html.EscapeString(f.Href) + `">` + n + `</a>`
		}
		fmt.Fprintf(&b, `<div%s><dt>%s</dt><dd>%s</dd></div>`, class, html.EscapeString(f.Label), n)
	}
	b.WriteString(`</dl>`)
	return b.String()
}
