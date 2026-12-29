---
name: create
description: >
  USE for a CV, resume, landing page, HTML mockup, sketch, slide deck,
  reveal.js, Google DESIGN.md, video script or render, Manim, logo,
  favicon, ASCII art or video, QR code, p5.js, pretext, Excalidraw, SVG
  architecture diagram or interactive explainer. NOT for refining a
  rendered screen (use visual) or doc box diagrams (use diagrams).
user-invocable: true
---

# Create — artifact router

Only this file preloads. ALWAYS read exactly ONE matched file below, then only
the subtree files it references (`<mode>/<slug>/references/...`, `scripts/`,
`templates/`). Paths are relative to this directory.

## Dispatch

| If the request is | Read |
|---|---|
| interactive explainer, HTML explanation, narrated explainer, 3b1b explanation | `explainer.md` |
| CV, resume, curriculum vitae, role-targeted application | `cv.md` |
| landing page, deck, HTML prototype, from-scratch design with taste | `web.md` § Claude Design |
| reveal.js slides / code talk from a feature-work doc for a knowledge session | `web/code-presentation.md` |
| throwaway mockups — 2-3 design variants to compare before building | `web.md` § Sketch |
| Google DESIGN.md, design tokens, WCAG/Tailwind/DTCG export | `web/design-md.md` |
| "look like Stripe/Linear/Vercel/Notion/..." — 54 real design systems | `web/popular-web-designs.md` |
| video script: shorts, reels, TikTok, X video, voiceover (45-75s) | `video.md` |
| render a script to MP4 — Remotion, Motion Canvas, Bevy, swarm, shaders | `video/render.md` |
| math/algorithm animation, 3Blue1Brown style, Manim CE | `video/manim.md` |
| logo, emblem, badge, brand mark, favicon, candidate sheet | `art/logo.md` |
| static ASCII art: figlet banners, cowsay, boxes, image-to-ascii | `art.md` |
| ASCII video/animation, audio-reactive ASCII, matrix effects | `art/ascii-video.md` |
| p5.js, generative art, shaders, canvas, interactive/3D/audio sketches | `art/p5js.md` |
| pretext demos: text flowing around obstacles, text-as-geometry games | `art/pretext.md` |
| hand-drawn-style diagram JSON for excalidraw.com | `diagram/excalidraw.md` |
| dark-themed SVG architecture/cloud/infra diagram as HTML | `diagram/architecture-diagram.md` |

## Review

Write criteria for the requested artifact before generating it. Review
the actual render and every interaction. For substantial design work,
use a fresh critic via `sub` when available. Ask which visible choice
fails the intended purpose. Verify the critique and rerender.

Publish a draft only when requested. Index only the files in the
draft's own directory. A shared-root index exposes other projects.
