---
name: tweet
description: >
  Write X/Twitter threads — dense, narrative, product-focused, no
  emojis, no hashtags. USE for "/tweet", "write a thread about X",
  tweet drafting. NOT for other social content (use the platform's
  send tools directly).
user-invocable: true
argument-hint: "<topic or draft>"
---

# X/Twitter thread

## Voice

- Dense, personal "I built/needed" framing
- No emojis, no hashtags (except optionally 2-3 in the final tweet)

## Structure (4-8 tweets)

1. Hook: value prop + link, one line, then "Why?"
2. Motivation: personal need, specific
3. What it enables: distinct use cases as concrete activities
4. Closer: punchy one-liner

## Rules

- One idea per tweet, each under 280 chars
- No code, no implementation details, no architecture
- NEVER start with "I built this" — start with what the reader gets
- NEVER say "Thread", "Here's why", "Let me explain"
- Read aloud — if it sounds like a pitch deck, rewrite

## Claims

- ALWAYS verify every number, date and comparison against the primary source
  before drafting. For a project the primary source is the code or a run —
  the README and CHANGELOG state the intent, so NEVER take a number or an
  absolute from them alone.
- ALWAYS keep the source's denominator, date, causality, uncertainty and
  wording. NEVER a comparison, a rounding or a unit the source does not make.
- NEVER an absolute the source does not state in those words — "no escape",
  "cannot", "zero", "never fails". ALWAYS name the mechanism and let the
  reader draw the consequence.
- ALWAYS put the material caveat in a tweet the reader sees, NEVER only in
  the notes to the user.

## Platform

- Plain text only. NEVER markdown — backticks, bold, headers and bullets
  render literally on X.
- ALWAYS measure every tweet with `wc -m` on the text without its trailing
  newline, then count each URL as 23 and each emoji as 2 — X weighs
  characters that way. ALWAYS show the measured count with the copy; NEVER
  an estimate.
- ALWAYS return each tweet in its own fenced block with its count on the
  next line, then the source notes — claim, source, caveat — outside the
  copy.
