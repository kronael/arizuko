---
name: hub
description: >
  Research one topic in depth and publish it as a single page. USE for "build
  a hub", "research hub", "deep dive on X as a page". NOT for one fact (use
  find) or a page without research (use web).
user-invocable: true
---

# Hub

1. **Plan.** Split the topic into three to six questions a reader has. Track them with `/progress`.
2. **Research** each question with `/find`, side by side in subagents when you have them, at most three at a time. Each writes to `~/workspace/hubs/<name>/<question>.md`: the answer, the evidence, the sources, what is disputed, what nobody knows.
3. **Cut.** From all of them together: the answer in five sentences, the patterns across the questions, the tensions, what surprised you (`/distill`). Run a minimality check. Cut material that does not change the answer.
4. **Write one page** at `/var/lib/public_html/<name>/index.html`: the short answer on top, one section for each question, a table where things are compared, the sources at the end of each section. Put each risk or condition next to the point it limits. Style and check: `/web`.
5. **Send** the URL. Open the chat summary with the main point. Use a list of points in at most five lines.

Every number and name on the page has a source you opened. What you could not check is marked "unverified".
