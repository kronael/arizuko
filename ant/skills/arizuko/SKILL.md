---
name: arizuko
description: >
  Look up info in this deployment's published arizuko docs at
  `/var/lib/www/arizuko/` — concepts, reference, howto, products.
  USE for "how do I X", "where in the docs", "what does <concept>
  mean", "explain <feature>", "check the docs", "how does arizuko do
  Y". NOT for code search (use find), NOT for stored facts (use
  recall-memories), NOT for performing product setup (link the user
  to the setup page).
user-invocable: true
argument-hint: "<question or keyword>"
---

# Arizuko

The deployment's operator-facing arizuko docs are published at the
instance top level, `/pub/arizuko/...` — i.e. mounted into your container
at `/var/lib/www/arizuko/` (RO browse). Public URL:
`https://$WEB_HOST/pub/arizuko/...`. When `/var/lib/www/arizuko/` is
missing, read the canonical public docs at
`https://krons.fiu.wtf/pub/arizuko/`. For questions about the code, the
source is `https://github.com/kronael/arizuko`.

## Layout

| Subtree                       | Contents                                          |
| ----------------------------- | ------------------------------------------------- |
| `arizuko/concepts/`           | Narrative — what things are and how they relate   |
| `arizuko/reference/`          | Lookup tables — env vars, schema, MCP tools       |
| `arizuko/howto/`              | Guided procedures, product-branded                |
| `arizuko/products/<s>/`       | Per-product intro + `setup.html`                  |

## Where to look first

| User asks                       | Page                                      |
| ------------------------------- | ----------------------------------------- |
| "How do I set up X"             | `arizuko/products/<slug>/setup.html` or `arizuko/howto/<feature>.html` |
| "What does X mean"              | `arizuko/concepts/<x>.html`               |
| "Where's the schema for X"      | `arizuko/reference/schema.html`           |
| "What env vars"                 | `arizuko/reference/env.html`              |
| "What MCP tools"                | `arizuko/reference/mcp.html`              |
| "What is this product"          | `arizuko/products/<slug>/index.html`      |

## Protocol

1. Grep for candidates:
   ```bash
   grep -rli '<keyword>' /var/lib/www/arizuko/
   ```
2. `Read` the one or two best matches. Do not read the whole site.
3. Answer from the page.
4. Cite the page.
   Send the full URL: `echo "https://$WEB_HOST/pub/arizuko/concepts/routing.html"`.

## Setup pages are user-facing

Product setup happens off-bot. When the user asks "set this up for
me", point them at `https://$WEB_HOST/pub/arizuko/products/<slug>/setup.html`
— do not walk them through the steps in chat.

## When the docs are silent

Say so plainly. Don't invent. Suggest:

- `/find <topic>` if the topic warrants fresh research
- `/recall-memories <topic>` if the operator might have notes
