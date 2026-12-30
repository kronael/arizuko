---
status: shipped
---

# specs/6 — split arizuko into parts

The end goal is that people run arizuko instead of their own agent
harness. The path (`ARCHITECTURE.md` § Decided, and why): **publish the environment, do not wrap the
harness.** Like Lambda, arizuko publishes contracts — the agent
environment and the component environment — and the value is what the
environment gives you for free: tenancy, egress, ACL, web, audit.
Conformance is measured, not declared: `anteval` per backend for the agent,
a probe against a live process for the component. Wrapping a foreign
harness stays an on-ramp.

The operator cockpit shipped: every daemon serves its own `/dash/<daemon>/`
from its own `/v1` (`dashd/README.md`, `chanlib/README.md`).

## Specs

| Spec                                               | Status    | Covers                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| -------------------------------------------------- | --------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| [44-delivery-contract.md](44-delivery-contract.md) | reference | **one delivery door**: a turn reaches a chat through a delivery tool call or reaches nothing; a turn that delivers nothing ends in silence, because whether a message needs an answer is the agent's decision; holds the measurements behind that and the designs it beat (a reminder, a hook the agent must persuade, a small model before the turn) |
| [46-turn-progress.md](46-turn-progress.md)         | shipped   | Shared reducer, native snapshots, bounded progress, one reminder and browser replay/deletion are tested, the page in Chrome. Measured: one temporary message works, and checklists reach Telegram and GitHub chats; 12 of 22 long Claude turns made one after v0.75.29. Codex adoption is declined (no Codex turns). Owner action: the Drive probe.                                                                                                                                                                                                                                                              |

The component boundaries live in `ARCHITECTURE.md`; `egress/README.md` owns
the per-turn proxy.

## Ties

`concepts/primitives.html` of the operator docs (positioning) · `anteval/README.md` (the agent conformance basis) · `chanlib/README.md` (channel protocol) · `USELESS.md` (the honest gaps this
closes) · the Agent Research Hub · self-learning (`ARCHITECTURE.md` § Decided, and why; the loop turned
outward).
