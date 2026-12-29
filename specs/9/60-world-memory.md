---
status: draft
---

# specs/9/60 — a world's shared memory is `/var/lib/share/facts/`

A world's shared memory is a directory of fact files that every folder of
the world can read. It lives at `/var/lib/share/facts/*.md`, in the share
that every guest already mounts, and each file has the shape of a file in
`~/facts/`. `/recall-memories` reads it after the folder's own facts, and
`/find` writes to it when a user asks to share a fact. No daemon, table,
index or embedding is added: the change is two skills and the manual.

## Every folder remembers alone

Each memory layer lives in one group home (`diary/README.md` § "The memory
layers"). Two folders of one world that learn the same thing each research it
and each keep a copy, and neither sees the other's copy.

The shared place already exists. runed mounts the world's
`groups/<world>/share` at `/var/lib/share` in every guest, writable unless a
`share_mount(readonly=true)` grant makes it read-only
(`runed/mounts.go:130-140`). `ant/skills/self/workspace.md:14` calls it
"shared group memory". Nothing gives it a memory shape:

- `/recall-memories` greps `~/facts/`, `~/diary/`, `~/users/` and
  `~/episodes/` only (`ant/skills/recall-memories/SKILL.md:22-24`).
- `/find` writes only to `facts/` in the home
  (`ant/skills/find/SKILL.md:25`).
- The manual's storage table lists no `/var/lib/share` row
  (`ant/CLAUDE.md:180-195`). Only the Claude harness adds `/var/lib/share`
  as a context directory (`ant/src/claude.ts:241-254`). The codex and pi
  harnesses read the same manual (`ant/src/codex.ts:491`,
  `ant/src/pi.ts:364`), so the manual is the one place all three learn the
  directory.

Measured on hel1v5 2026-11-30: 12 share directories across krons, sloth and
p7test hold 14 files in total, and none is under a `facts/` directory.
Eleven are tool state, three of them credential files such as
`.codex/auth.json` (BUGS `L980`), so the share serves as a scratch home, not
as memory.

## Where it fits

```
┌────────────────────────┐ writes on "share this" (new) ┌────────────────────────────┐
│ /find (changed)        ├─────────────────────────────►│ /var/lib/share/facts/*.md  │
│                        ├──────────┐                   │ (new), one per world       │
└────────────────────────┘          │ writes            └──────────────┬─────────────┘
                                    ▼                                  │ grep summary:,
                         ┌────────────────────┐                        │ label "world" (new)
                         │ ~/facts/*.md       │                        ▼
                         └─────────┬──────────┘         ┌────────────────────────────────┐
                                   └───────────────────►│ /recall-memories (changed)     │
                                     grep summary:,     │ home stores first, then world  │
                                     label "facts"      └────────────────────────────────┘
┌──────────────────────────────┐
│ manual ant/CLAUDE.md         │ names the directory for claude, codex and pi
│ Memory stores (changed)      │
└──────────────────────────────┘
```

runed's mount, the `share_mount` grant and Claude's context directory do not
change. The layer is pulled and never pushed into a prompt, like
`~/facts/`.

```yaml
- path: ant/skills/recall-memories/SKILL.md (changed)
  job: searches the stored knowledge of the folder, then of the world
  names:
    - 'stores: ~/facts, ~/diary, ~/users, ~/episodes, then /var/lib/share/facts'
    - 'each match carries its store; a /var/lib/share/facts match is labelled world'
  never: writes, and never reads the share outside facts/
- path: ant/skills/find/SKILL.md (changed)
  job: researches, verifies and writes facts
  names:
    - 'target ~/facts/ by default; /var/lib/share/facts/ only when the user asks to share the fact with the world'
    - 'Step 2 check 4 compares against both directories'
    - '/find stale lists ~/facts/ only'
  never: moves or deletes a world fact during /find stale
- path: ant/CLAUDE.md (changed)
  job: the manual every harness reads
  names:
    - 'Memory stores: one line for /var/lib/share/facts/'
    - 'Storage table: one row for /var/lib/share/facts/'
  never: tells the agent to write the share by hand
- path: ant/skills/self/workspace.md (changed)
  job: the mount table
  names:
    - "/var/lib/share: the world's shared files; facts/ holds its shared facts"
- path: ant/skills/self/workspace.md (changed)
  job: the storage table, same row as the manual
```

## Recall reads the folder first, then the world

```markdown
<!-- ant/skills/recall-memories/SKILL.md:22-26 — current -->

1. Greps `summary:` lines and file names in `*.md` across `~/facts/`,
   `~/diary/`, `~/users/`, `~/episodes/`; a file with no `summary:` is found
   by its name only
2. Reads each summary, judges relevance to the question
3. Returns matches: file path, store name, why it matches
```

Proposed:

```markdown
1. Greps `summary:` lines and file names in `*.md` across `~/facts/`,
   `~/diary/`, `~/users/`, `~/episodes/`, then `/var/lib/share/facts/`; a
   file with no `summary:` is found by its name only
2. Reads each summary, judges relevance to the question
3. Returns matches: file path, store name (`world` for
   `/var/lib/share/facts/`), why it matches
```

The "After results" rule of the same skill already says to re-derive a
conclusion and trust only a user's correction verbatim. A `world` label puts
every shared fact under that rule, because another folder wrote it.

## `/find` writes a shared fact only on request

```markdown
<!-- ant/skills/find/SKILL.md:25 — current -->

- Write new fact files to `facts/` with YAML frontmatter:
```

Proposed:

```markdown
- Write new fact files to `~/facts/` with YAML frontmatter. Write to
  `/var/lib/share/facts/` instead only when the user asks to share the fact
  with the world. A read-only share refuses the write: tell the user that
  the folder holds a `share_mount(readonly=true)` grant.
```

`/find stale` keeps listing `~/facts/` only (`ant/skills/find/SKILL.md:75`).
The weekly sweep runs once per folder, so a world of N folders would check
each shared fact N times. A shared fact is re-verified when a turn uses it
and finds `verified_at` older than 14 days, which is the manual's existing
rule for any fact (`ant/CLAUDE.md:133`).

**Why files, not a memory service.** mem0, Letta, Zep and the MCP reference
memory server keep memory as vectors or a graph behind an API. arizuko's
memory is files that the owner reads as a diff, and the part those services
add beyond that is search the grep already does. The one caveat is trust: a
shared fact is as reliable as the least trusted folder that can write the
share. The `world` label and the pull-only rule keep that fact out of every
prompt the agent did not ask for.

## Acceptance

1. `ant/src/manual.test.ts` asserts that the resident manual names
   `/var/lib/share/facts/`. codex and pi render that same manual.
2. A pi turn on sloth runs `/find` with "share this with the world" in
   folder A, and a turn in folder B of the same world answers from that
   fact through `/recall-memories`, with the `world` label in B's session
   transcript.
3. In a folder with a `share_mount(readonly=true)` grant, the same `/find`
   tells the user about the grant and writes nothing.

## Estimate

One to two days: four skill and manual edits, one ant test, the two live
checks, and the `diary/README.md` memory table row when the change ships.

## Open questions

1. **Who may write the world's facts.** Every folder of a world mounts the
   share writable today (`runed/mounts.go:136-140`); only a
   `share_mount(readonly=true)` grant makes it read-only. After this spec a
   write there reaches every folder's recall. Keep writable as the default,
   or make read-only the default and grant writing per folder?
   **Recommendation: keep the default.** The fact is pulled and labelled,
   never pushed, and a read-only default would change the mount for every
   folder that uses the share as scratch today.
