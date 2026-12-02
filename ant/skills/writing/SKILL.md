---
name: writing
description: Copywriting rules for tooltips, help text, UI strings, captions, labels, microcopy, prose in docs. NOT for tweets (use tweet), diary entries (use diary), AI-tells (use humanize), or syncing existing docs (use readme).
when_to_use: "write a doc, doc prose, headers as claims, writing a tooltip, help text, label, caption, microcopy, UI string, button text, link text, error message, empty-state text, make this clearer, simpler wording, 13yo style, rewrite this copy, explaining a metric or formula in plain English, plain English, ASD-STE100, Simplified Technical English"
---

# Writing

Copy rules for any user-facing string and every piece of doc prose.

## Language — ASD-STE100 Simplified Technical English

The STE rules in the manual's § Response Style apply to every informational or
technical document, page, README and description too. For creative work,
ALWAYS follow an explicitly requested voice or style. NEVER claim ASD-STE100
compliance without checking the standard and its approved dictionary. Added
for written prose:

- Every term a project's docs use comes from its Glossary, the project's dictionary. A needed technical term stays, with its meaning stated at first use.
- One main clause per sentence, plus at most one short if, when or because clause. NEVER nest clauses or insert asides: split them into sentences.
- Noun stacks of at most 3 words: "container spawn timeout" is the limit.
- ALWAYS keep articles and full grammar: "run the test", not "run test".
- ALWAYS repeat the noun where "it", "this" or "they" could point at more than one thing.
- ALWAYS keep technical names, code and quotations as written, and keep the technical meaning and every stated uncertainty when you split or rewrite a sentence.

## Rules

- ALWAYS make a heading, a box or card header and a figure title state the most
  important fact under it as a short claim ("One program per deployment", "Only
  the owner can collect") — NEVER a generic label ("Overview", "Details",
  "Notes"), a vague directive ("Change something"), an "X: Y" colon title
  ("The program: one per deployment") or a bold lead-in label (humanize #31).
  In a doc set with navigation, a heading may instead be the reader's
  question ("What it costs", "Run it") when its first sentence answers it.
- ALWAYS introduce a program, account, role or term before the prose uses it —
  a plain definition at first use — and ALWAYS use one name for it throughout;
  NEVER cycle synonyms (humanize #11).
- ALWAYS order a list the way the reader meets its items — by index, in the
  user's flow — and keep one order for the same items in every doc.
- NEVER use jargon when a 13yo could read the plain version. ALWAYS test: would
  a smart non-expert understand this in one read?
- NEVER preamble ("It is important to note that…", "This section shows…") —
  ALWAYS start with the noun or verb the reader cares about.
- NEVER write "this X" referring to the page, card or section you are on — the
  reader knows where they are. ALWAYS name what the thing does.
- ALWAYS prefer plain verbs ("keep stake", "grow stake") over Latinate nouns
  ("retention", "expansion").
- NEVER stack qualifying nouns ("bond coverage reserve guarantee") — ALWAYS pick
  the one noun that does the work.
- Parentheses are a style smell in ALL writing. Strength of the rule by genre:
  - Prose, sentences, help text, tooltips, captions, titles — NEVER. ALWAYS
    replace with a comma, two sentences, or at most one em-dash. Parens here
    signal a draft that was not edited down.
  - Deeply technical docs (ARCHITECTURE, SPEC, reference tables) — TOLERATED
    for dense asides, but still prefer the comma rewrite when it reads cleanly.
  - EXCEPTION — leave untouched: compact data tokens and inline UI annotations
    where the parens ARE the formatting, not a sentence aside — `(5ep)` runway,
    `(capped)` tag, `(+2)` rank delta, `(N)` counts.
- NEVER chain em-dashes — at most one in a sentence (humanize #14). NEVER chain
  clauses with semicolons, stand a symbol in for a word ("+" for "and"), or mix
  curly quotes into source — ALWAYS separate sentences, the plain word,
  straight quotes (humanize #19, #32, #33).
- A link is not an aside. NEVER a parenthesised link after a sentence,
  "(queue test)", "(SDK README)". ALWAYS give a link short visible text in
  square brackets, "[queue test]" as the reader sees it, so adjacent links
  read as separate items, and put the full path or test name in the href or
  title.
- ALWAYS make a link or button name what the reader gets on the click,
  "[Read the disclosures]"; NEVER "Learn more" or "Click here".
- ALWAYS finish longer prose with the `humanize` pass: it strips AI-isms and
  restores voice. For informational and technical prose, ALWAYS keep the
  language rules above when that pass suggests fragments, idioms, or slang.
