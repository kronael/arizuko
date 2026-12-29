---
name: visual
description: >
  USE for "fix this layout", "tweak the styling", CSS or SVG polish, or
  before and after captures. NOT for code quality cleanup (use improve).
user-invocable: true
---

# Refine a rendered interface

Read `render.md` for the medium. Capture and read the baseline first.
Keep route, role, data, theme, viewport and scroll position for replay.

1. Fix one finding where its component or token is defined. Rerender
   a sibling that uses the same component or token.
2. Rerender affected widths and replay the real user flow. Exercise
   affected hover, focus, scroll, loading and error states.
3. Read the matching images and repeat the DOM check where relevant.
   Keep the evidence pair and observed result for each finding. If a
   report write fails, reuse saved evidence and replay only missing states.

For an explanatory page use `writing/page.md`.

With Claude Agent, use `subagent_type: "visual"` for a bounded render
loop. Run inline otherwise.
