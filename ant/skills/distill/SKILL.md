---
name: distill
description: >
  Cut a long text to its core in rounds. USE for "/distill", "summarize this",
  "compress this transcript", "extract the essence", a long document. NOT for
  making a skill from past sessions (use learn).
user-invocable: true
---

# Distill

1. Split the text into parts of about 2000 words, on its own headings where it has them.
2. Write the five points of each part that a reader would miss most. Keep numbers, names, dates and who said it.
3. Put the points of all parts together, merge those that say the same, and keep the three that matter most of each group.
4. Repeat step 3 until it fits the length asked for; without one, 10 lines.
5. Check each line against the text. What the text does not say goes out.

Name what the text leaves open or contradicts. A long text goes to a subagent when you have one, with these steps in its brief; do not start another from there. Save the result only when someone will need it again.
