---
status: queued
---

# specs/7 — single-world deployment

One operator runs one world: consolidate processes where existing owners reuse their work and save measured memory.

Enterprise hardening remains in [phase 8](../8/index.md).

| Spec                                                           | Status  | Summary                                                                                                                                                                                                                                                                   |
| -------------------------------------------------------------- | ------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| [26-single-world-deployment.md](26-single-world-deployment.md) | shipped | vited and timed folded; checks 1 to 3 and router restart tested; checks 1 and 5 passed live on p7test (2026-11-29); no per-fold memory comparison (no pre-fold build on the host), the after sample is recorded; onbod/dashd stay separate (L688, L689).                  |
| [57-group-handler.md](57-group-handler.md)                     | shipped | `agent` setting, Bun ant and terminal handler failure (exit 78) built; the static handler and the missing handler have tests; the gateway refuses the model call, routd reconciles caps before the mint; acceptance 1 passed in a real guest on p7test (2026-11-29).      |
| [60-pi-bridge.md](60-pi-bridge.md)                             | partial | Pi MCP tools and native providers implemented; the borrowed Codex login is written back to the host; a real pi turn on p7test delivered through `gated.sock` (2026-11-29); open: live turn-bound audit evidence, the local-model privacy measurement and the step 6 gates |
| [61-smaller-orthogonal-core.md](61-smaller-orthogonal-core.md) | shipped | Turn-control cuts 1 to 3 and two hot-path passes built; ant environment integration (phase 8), a required Dex and the three core cuts declined with reasons.                                                                                                              |
