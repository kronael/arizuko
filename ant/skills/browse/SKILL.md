---
name: browse
description: >
  USE for browser automation, login flows, screenshots, form fills, DOM
  extraction, console or network debugging. NOT for a plain HTTP fetch.
when_to_use: "login flow, screenshot, fill form, click button, DOM extraction, scrape page, browser automation, headless browser, Playwright, console errors, network capture, UI freeze, heap growth"
allowed-tools: Bash(agent-browser:*)
---

# Browser automation

Run `agent-browser` in the shell. Use a named `--session` for isolated
runs and `--headed` on first launch when inspecting a visible browser.

Use `agent-browser skills get core` for the installed CLI command guide.

1. `agent-browser open <url>`. Wait for the route's element, text or URL
   with `wait <selector>`, `wait --text <text>` or `wait --url <pattern>`.
   A polling or streaming page may never reach network idle.
2. Use `find role button click --name '<label>'` or `snapshot -i` and
   the current refs. Use `click @e1`, `fill @e2 '<text>'` or another
   command from `agent-browser --help`. Wait for the result and
   resnapshot after navigation or a DOM change.
3. For reflow set `set viewport <width> <height>`. Check the applied size
   with `eval '[innerWidth, innerHeight]'` and compare the document's
   scrollWidth with clientWidth. Test focus with `press Tab` and inspect
   `document.activeElement`. Capture with `screenshot <path>`.
4. For coordinate targets, use `mouse move <x> <y>`, `mouse down` and
   `mouse up` so browser events carry trusted input.

Use `console`, `errors` and `network requests` when listed by the
installed version. For timed captures or memory see `debug.md`.
Capture unexpected failures when the output can be shared safely.
Use `state save` and `state load` only for an authorized login on the
same service. Keep state files and evidence with credentials out of
commits and reports.
