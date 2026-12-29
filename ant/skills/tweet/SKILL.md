---
name: tweet
description: >
  USE for "tweet", "write an X post", or "write a thread". NOT for long-form
  prose (use writing).
user-invocable: true
argument-hint: "<topic or draft>"
---

# Draft an X post or thread

Open with what the reader gets. For a thread, explain the need and show
distinct things the reader can do. Keep one idea per post and carry
material caveats into the copy. Follow the user's voice. Use plain text.

Verify against primary sources. Preserve denominators, dates, units and
uncertainty. For plain ASCII drafts count characters with `wc -m` and
count each URL as 23. For Unicode use a compatible weighted parser, such
as the `twitter-text` npm package's `parseTweet`. Keep each post within
280 weighted characters. Return each post in its own code fence with
the count and source notes outside the copy.
