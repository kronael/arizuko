---
status: shipped
---

# specs/8/40 — every group runs a command

## What it is

Each turn of a group runs one command in the turn's guest. The default command
is `ant`. The group setting `agent` names a different command. No group is
without a command.

## The problem

The draft of this spec proposed `agent: 0`: a group that stores its messages
and starts no turn. The owner declined it on 2026-12-04: "the group should just
have ant and ant can really be any command". A mode with no turn is a second
dispatch path in `resolveRows`, a second writer of the folder feed and a
changed meaning of the `observed` flag, for a case no instance has.

The selection of a command already existed, from
[7/57-group-handler](../7/57-group-handler.md): routd reads `agent`, runed
puts it in the turn environment, and guest init executes it. Two encodings
from the draft's boolean binding remained:

- `ParseGroupAgent` refused `0` with "groups without agents are not built
  yet", a promise of the mode the owner declined.
- `ParseGroupAgent` read the number `1` as `ant`, and dashd's settings form
  wrote `1` for a blank Agent field: a second spelling of `ant`. No group on
  krons or sloth stored an `agent` key (measured 2026-12-05), so no row moves.

So this change adds no mechanism. It removes the two encodings and states the
contract that a command keeps.

## Where it fits

```
 dashd Agent field (changed)         PATCH /v1/groups/{folder}
 blank ► "ant"                       (routd/groups_resource.go)
        │                                     │
        └──────► groups.config "agent" ◄──────┘
                          │
                          ▼ ParseGroupAgent (changed): a name, or refused
 routd runTurn ── RunRequest.Agent ──► runed turnEnv ── ARIZUKO_AGENT
                                                           │
                                                           ▼
                       guest init agentCmd: exec /usr/local/bin/<name>
                       stdin frame, environment, mounts
                                                           │
                                                           ▼
                       the command ── JSON-RPC on /run/ipc/gated.sock ──► routd
                                      reply, send, submit_turn
```

## Module map

```yaml
- path: store/groups/groups.go (changed)
  job: reads and validates the `agent` key of the settings document
  names:
    - 'ParseGroupAgent(value json.RawMessage) (string, error)'
  never: maps a value to a group that starts no turn
- path: dashd/groups_admin.go (changed)
  job: the group settings form writes the command name
  names:
    - 'handleGroupSettingsSave: a blank Agent field writes "ant"'
  never: writes a number for `agent`
```

## The value is the name of a command

| `agent` value                                     | Command                                 |
| ------------------------------------------------- | --------------------------------------- |
| absent or `"ant"`                                 | `/usr/local/bin/ant`, running under Bun |
| a string matching `[A-Za-z0-9_][A-Za-z0-9_.-]*`   | `/usr/local/bin/<name>`                 |
| `0`, `1`, `null`, `true`, a path or another value | refused: `invalid group agent: <value>` |

`SetGroupSettings` refuses an invalid value, so neither writer stores one
(`store/groups/groups.go`). A row that holds one anyway fails its turn once, with a
notice and no runner call (`routd/dispatch.go` `runTurn`,
`TestInvalidGroupAgentFailsOnce`).

The value is a name and not a command line. A selected package installs an
executable as `bin/<name>`, and runed mounts it at `/usr/local/bin/`
(`runed/mounts.go`). An interpreter or an argument goes into that executable,
as a shebang or a wrapper script. A command-line value needs a parser and a
quoting rule, and it does nothing that a two-line wrapper does not. The caveat:
a command must come from a selected package or from the release rootfs.

`0` is refused with the error of every other non-name, because no group mode
gives it a meaning. A group that must stay quiet names a command that does what
the group needs: for example, one that calls `submit_turn` and sends nothing.
The caveat: each message to that group still boots a guest.

## The command keeps ant's contract

The command gets what ant gets, and nothing changes for ant. The contract is
the one that `ant/README.md` § "Contracts with the Go side" pins with tests:

- **stdin**: one JSON frame, `payload` in `runed/render.go`. `messageId` is
  the turn id; `prompt`, `chatJid`, `groupFolder`, `topic`, `sessionId`,
  `sender`, `persona`, `systemMd` and the model `secrets` are the others.
- **environment**: `turnEnv` in `runed/render.go` is the only source.
  `runed/env_contract_test.go` fails when it emits a key that ant does not
  read.
- **mounts**: the group folder at `/home/node`, the web directories and the
  selected packages, as for ant (`runed/mounts.go`).
- **socket**: JSON-RPC on `/run/ipc/gated.sock`. The delivery tools `reply`,
  `send`, `send_file` and `send_voice` send an answer, and `submit_turn`
  ends the turn ([ipc/README.md](../../ipc/README.md#submit_turn-ends-the-turn)).
  Stdout is discarded.
- **start failure**: guest init exits 78 when the name is invalid or the
  executable is missing, and runed reads 78 as terminal
  ([7/57-group-handler](../7/57-group-handler.md)).

The grants do not change with the command. routd checks the guest's peer
credential, not the program behind it, so a command calls exactly the tools
that ant in the same folder calls. `routd/testdata/fakehandler/main.go` is a
complete command in 74 lines: it reads the frame, calls `reply` and calls
`submit_turn` (`TestFakeHandlerRepliesAndSubmitsTheTurn`).

## What stays inside ant

These are parts of ant's process. Another command gets none of them and needs
none of them to run:

- the model backends Claude Code, Codex and pi, and the `harness` setting
  that selects one (`ARIZUKO_HARNESS`);
- session resume from `sessionId`, the skills listing, the core manual and the
  assembly of `PERSONA.md` into the system prompt;
- the `nudge` and `check_turn` loop, `submit_status` progress, the `<status>`
  block and the model usage report;
- the mapping of a gateway budget refusal to `submit_turn` status `budget`.
