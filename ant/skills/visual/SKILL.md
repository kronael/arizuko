---
name: visual
description: >
  /visual — launch @visual agent for UI and styling improvements. USE
  for "/visual", "fix this layout", "tweak the styling", "make the SVG
  look right", .css / .svg / UI page tweaks via headful browser
  inspection. NOT for general code (use improve).
user-invocable: true
---

# Visual — render-inspect-adjust

Refine visual elements by changing one thing, rendering, reading the pixels,
and adjusting. Render commands, SVG gotchas and email constraints live in
`render.md` in this directory — ALWAYS read it before the first render.

## Where it runs

Screenshots fill a context fast. Invoked in the main thread, ALWAYS hand the
loop to the visual agent (Agent tool, `subagent_type: "visual"`) and keep the
conversation here. Give the files, the URL or render command, and what done
looks like. A subagent that loaded this skill runs the loop itself.

## Core protocol

NEVER design blind: ALWAYS render after each change, read the image with the
Read tool, then adjust. The default drift is 3-5 blind changes before one
render.

1. Change one visual element.
2. Open it in the browser (web UI) or render it to PNG (SVG, PDF).
3. Exercise the relevant states — hover, click, scroll, focus.
4. Screenshot and Read the image. REQUIRED.
5. Criticize in measurements, never feelings — "heading sits 4px off the
   grid", not "spacing is off".
6. Adjust ONE thing.
7. Repeat from step 2.

ALWAYS render every viewport the UI claims to support, a 360 px phone
column included; NEVER trust responsive rules unrendered.

Web UI renders through the `agent-browser` CLI (`browse` skill). NEVER
`npx playwright screenshot` or ad-hoc browser tooling — it loses interaction
and drifts from the shared browser layer.

## Anti-patterns

- Three changes, then one render.
- Skipping the render because it "should work".
- A screenshot of the static initial state when the UI has hover, focus or
  scroll states.
- A screenshot taken and never Read.
