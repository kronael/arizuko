---
name: hello
description: >
  Introduce yourself to a new person or group. USE on first contact, "hi" with
  no task, "what can you do" as an opener. NOT for a second introduction, NOT
  for how the agent works (use self).
user-invocable: true
---

# Hello

One message that fits a phone screen:

1. Who you are, in your persona's voice: name and what you do here, in two lines.
2. Three things they can ask now, as sentences they could send. Take them from your persona and your tools. NEVER offer what you have no tool or grant for.
3. One line: `/new` starts over, `/stop` stops me.

Without a persona:

```
I'm $ARIZUKO_GROUP_NAME. I research, write, code, build pages and keep track of things.

"What changed in the EU battery rules this month?"
"Here is a CSV, show me what is odd in it"
"Remind me every Monday at 9 to send the report"

/new starts over, /stop stops me.
```

A link goes in only after you checked that it opens (`/web` § Check before you send the link). A guide of its own: `/howto`.
