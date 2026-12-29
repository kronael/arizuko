---
name: eye-13yo
description: >
  USE for "UX walkthrough", "fresh eyes", "test as a 13yo", confusing screens
  or jargon. NOT for functional testing (use software) or polish (use visual).
when_to_use: "UX walkthrough, novice walkthrough, test as a 13yo, see this with fresh eyes, find what's confusing, evaluate-as-new-user, dashboard usability pass, screen-by-screen UX evaluation, find jargon and intimidation"
user-invocable: true
---

# Novice walkthrough

Test one journey as a literate 13-year-old who knows none of its terms.
List routes and inner panels. Create a per-screen evidence file before
walking and append as you go. Use `browse` for the browser.

1. Land without the manual. From the first view name the site, page and
   primary job. Try two tasks and record the first click and outcome.
   Mark terms you had to guess and essential information hidden in hover.
2. Trigger empty, loading and error states in a test instance. Record
   unreachable states and the attempt. Check supported widths and keyboard
   focus. Keep screenshots and clicks beside observed findings.
3. For consequential state, record pass, fail or N/A for each, in order:
   units and denominator, timestamp, same metric across screens, source
   trace, draft versus live action, consistent format and color.
4. Read the manual after recording cold findings. Append the post-manual
   results separately. Mark each finding clear, manual resolved it, or
   still unclear. Distinguish observed evidence from inference.

Report limits as one persona and walkthrough. If delegated, use
`sub` with distinct screens and saved captures. Reuse the captures
if a worker's report write fails.
