---
status: planned
---

# 14/10 — `arizuko ant` opens a terminal on a topic's session

## What it is

`arizuko ant [-i instance] <folder> [--topic|-T <topic>] [--harness claude|codex|pi]`
opens the folder's harness in its terminal UI (TUI), in the gVisor sandbox a
chat turn gets, resumed on the topic's chat session. With no `--topic`, the
topic is the main topic `""`.

## The problem

Today the agent is reachable only by chat message: `arizuko send` injects one
and polls for the reply (`cmd/arizuko/send.go:118-184`). The terminal launcher
`ant/ant` runs plain `docker run` with no gVisor, mounts, credentials or
session, and passes a `--prompt` ant never reads (`ant/ant:58-64`,
`ant/src/index.ts:370-372`). Nothing on the host can start a turn's sandbox:
`POST /v1/runs` admits only `service:routd` (`runed/server.go:53`), and
routd, which the host reaches on loopback (`compose/compose.go:1110-1121`),
has no endpoint that starts one.

## Where it fits

```
operator terminal ── docker run (removed) ──► ant/ant (removed)
        │
┌───────┴───────────┐  POST /v1/interactive_runs (new)  ┌─────────────────┐
│ arizuko ant (new) ├──────────────────────────────────►│ routd (changed) │
└───────▲───────────┘                                   └────────┬────────┘
        │ t-<hash>/gated.sock,                                   │ POST /v1/runs,
        │ bound by the CLI (changed)                             │ interactive (changed)
┌───────┴───────────┐                                   ┌────────▼────────┐
│ relay             │◄──────────── starts ──────────────┤ runed (changed) │
└───────▲───────────┘                                   └────────┬────────┘
        ║ MCP stream                                             │ starts
┌───────╨────────────────────────────────────────────────────────▼─────────┐
│ gVisor sandbox: turn-init ─► ant (changed) ─ pty (new) ─► harness TUI    │
└──────────────────────────────────────────────────────────────────────────┘
```

routd builds the run as it builds a chat turn, so the sandbox gets the turn's
mounts, env, egress, packages and credentials. The CLI binds the turn's
`gated.sock` in routd's place, as runed's boot preflight binds its own
(`runed/gvisorhost.go:417-445`). runed's relay, the host process that carries
the guest's socket connections, bridges that socket to ant unchanged, so
runed's gVisor code does not change. The socket carries the terminal, not
MCP, so the TUI has no arizuko tools.

```yaml
- path: cmd/arizuko/main.go (changed)
  job: registers `ant` in the command table
- path: cmd/arizuko/ant.go (new)
  job: binds the turn socket, asks routd for the run, bridges the terminal in frames
  names:
    - "cmdAnt(args []string)  // SIGINT, SIGHUP and SIGTERM cancel the POST; SIGWINCH sends a size frame"
    - "terminal{fd int, in io.Reader, out io.Writer, sizes <-chan winsize}; winsize{Rows, Cols uint16}"
    - "runAnt(ctx, base, token string, req InteractiveRunRequest, ipcRoot, turnDir string, uid int, t terminal) error"
    - "bindTurnSocket(dir *os.File, uid int) (*net.UnixListener, error)  // binds through the pinned turn dir, socket 0600 from birth, Fchownat without following"
    - "attach(ln *net.UnixListener, uid int, t terminal, runEnded <-chan struct{})  // drops the empty dial, bridges one run-uid peer in raw mode, closes later ones; runAnt closes the bridged one when it ends the run"
    - "writeFrame(w io.Writer, kind byte, body []byte) error"
    - "readFrame(r io.Reader) (kind byte, body []byte, err error)  // a `d` frame over maxFrame, 16 MiB, fails"
  never: builds a RunRequest, calls runed or Docker, unlinks an existing path, or reads a model credential
- path: safefs/safefs.go (changed)
  job: `MkdirAllPin` is `MkdirAll` returning the made directory as an O_PATH handle
- path: cmd/arizuko/send.go (changed)
  job: shares routd's loopback URL with `ant`
  names:
    - "routdURL(dataDir string) string"
- path: cmd/arizuko/ant_test.go (new)
  job: the codec against the fixture; attach against a fake relay and a fake ant; the exit code against a fake routd
- path: go.mod, go.sum (changed)
  job: add `golang.org/x/term` for the CLI's raw mode and window size
- path: ipc/ipc.go (changed)
  job: exports the peer credential read for the CLI and runed's boot probe
  names:
    - "PeerCred(c net.Conn) (*unix.Ucred, error)"
- path: runed/gvisorhost.go (changed)
  job: the boot probe reads its peer with ipc.PeerCred
- path: routd/server.go (changed)
  job: mounts POST /v1/interactive_runs
  never: registers it as a resreg resource, which would make it an agent MCP tool (`routd/server.go:234-238`)
- path: routd/interactive.go (new)
  job: serves POST /v1/interactive_runs and sends the run to runed
  names:
    - "(s *Server) handleInteractiveRun(w, r)"
  never: binds a socket, mints a session, or writes a turn row
- path: routd/interactive_test.go (new)
  job: each answer of the endpoint's table; the request equals a chat turn's but for the session, the harness and the flag; no row written; the key revoked after a disconnect
- path: routd/dispatch.go (changed)
  job: moves request assembly, cap reconcile and gateway-key minting out of dispatchRun and runBoundTurn, shared by both callers
  names:
    - "(l *Loop) runRequest(folder, topic, chatJID, turnID, trigger string, elevated, progress bool) (runedv1.RunRequest, error)"
    - "groupAgentError{error}  // the group's `agent` setting does not parse"
    - "(l *Loop) mintTurnKey(ctx, folder, turnID, caller string) (turnKey, error)  // SetTurnGatewayKey stays in runBoundTurn"
    - "(l *Loop) revokeTurnKey(folder, turnID string, key turnKey)  // on a background context"
  never: changes what a chat turn sends
- path: routd/api/v1/types.go (changed)
  job: the endpoint's request body
  names:
    - "InteractiveRunRequest{Folder, Topic, Harness, TurnID string}"
  never: carries mounts, secrets or egress
- path: runed/api/v1/types.go (changed)
  job: marks a run interactive
  names:
    - "RunRequest.Interactive bool  // json:\"interactive,omitempty\""
  never: carries a harness; that is RunRequest.Harness
- path: runed/render.go (changed)
  job: renders the flag into the stdin frame
  names:
    - "payload.Interactive bool  // json:\"interactive,omitempty\""
- path: runed/manager.go (changed)
  job: runs the interactive kind like an agent turn, with a folder-wide claim
  names:
    - "startsContainer(kind string) bool  // every kind but a hold"
    - "isFolderWide(kind string) bool  // a hold or an interactive run"
  never: mints a session id for it, opens a session_log row, or detaches it from its request context
- path: runed/runstore/spawns.go (changed)
  job: names the kind beside KindAgent
  names:
    - "KindInteractive = \"interactive\""
- path: runed/runstore/state_index.go (changed)
  job: counts interactive spawns in the live agent index the cap reads
- path: runed/interactive_test.go (new)
  job: the admission table, the cap, no minted session or session_log row, the claim freed on cancel, timeout and orphan expiry, the frame's flag
- path: ant/src/index.ts (changed)
  job: an interactive frame runs the harness TUI instead of a turn
  names:
    - "ContainerInput.interactive?: boolean"
    - "runInteractive(input: ContainerInput, env, sock = MCP_SOCK, cwd = '/home/node'): Promise<number>"
  never: calls submit_turn or submit_status
- path: ant/src/mcp.ts (changed)
  job: exports the socket path runInteractive bridges to
  names:
    - "MCP_SOCK = '/run/ipc/gated.sock'"
- path: ant/src/tty.ts (new)
  job: spawns the TUI on a Bun pty and bridges it to the socket in frames; Bun 1.4.5's terminal cannot pause the pty read, so output the socket has not taken is bounded at 8 MiB and past it the run ends
  names:
    - "bridgeTty(argv: string[], cwd: string, env: Record<string, string>, sock: string): Promise<number>  // socket close: SIGTERM, SIGKILL after 1 s"
    - "encodeFrame(kind: 'd' | 'w', body: Uint8Array): Uint8Array"
    - "decodeFrames(buf: Uint8Array): { frames: { kind: 'd' | 'w'; body: Uint8Array }[]; rest: Uint8Array }"
- path: ant/testdata/tty-frames.json (new)
  job: the frame fixture the Go and TypeScript codec tests both read, `[{"kind","body","wire"}]` with body and wire in hex
- path: ant/src/tty.test.ts (new)
  job: the codec against the fixture; bridgeTty on a stub TUI (`sh -c 'stty size; cat'`) and a test socket
- path: ant/src/interactive.test.ts (new)
  job: each harness's TUI argv, the first-run files, and runInteractive with a stub harness, never calling submit_turn or submit_status
- path: ant/testdata/harness-main.ts (changed)
  job: its mcp.ts mock exports MCP_SOCK
- path: ant/src/backend.ts (changed)
  job: the harness seam gains the TUI
  names:
    - "Bridge = (argv: string[], env: Record<string, string>) => Promise<number>"
    - "Harness.tui(turn: Turn, bridge: Bridge): Promise<number>  // first-run files, then the TUI argv and env through bridge"
    - "withPromptFile(text, fn)  // the system prompt in a private file for the call: one argv element holds at most 128 KiB"
  never: adds an MCP server
- path: ant/src/claude.ts (changed)
  job: claudeHarness.tui, and the `.claude.json` that skips claude's first-run screens
  names:
    - "claudeOptions(turn: Turn)  // model, effort, systemPrompt, additionalDirectories, agents: the SDK options of a turn, the flags of the TUI"
- path: ant/src/codex.ts (changed)
  job: codexHarness.tui, and the `auth.json` codex's sign-in screen needs; a turn and the TUI share codexFlags
- path: ant/src/pi.ts (changed)
  job: piHarness.tui; a turn and the TUI share piFlags and the agent dir, with the refreshed login carried back
- path: ant/package.json, ant/bun.lock, ant/package-lock.json (changed)
  job: add `@types/bun` for the types of `Bun.spawn` with `terminal`
- path: ant/Dockerfile (changed)
  job: pins `bun@1.4.5`, on which `Bun.spawn` with `terminal` was measured 2026-12-18 under `runsc release-20261207.4`
- path: ant/ant (removed)
- path: README.md, ARCHITECTURE.md, SECURITY.md, CHANGELOG.md (changed)
  job: the command beside the turn, the terminal flow and the turn socket row, the terminal's trust boundary, the release bullet
- path: cmd/arizuko/README.md, routd/README.md, runed/README.md, ant/README.md (changed)
  job: `arizuko ant`, POST /v1/interactive_runs, the interactive kind and its admission row, the interactive frame and the TUI argv
```

## routd builds a chat turn's request, marked interactive

```
InteractiveRunRequest (new)       RunRequest to runed
  folder, topic   ──────────────► everything runRequest (new) renders for a chat turn
  (none)          ──────────────► session_id: the topic's stored session, or 409
  harness h       ──────────────► harness {"backend": h}, session_id ""
  turn_id         ──────────────► turn_id
                                  interactive: true (new)
```

Proposed: `routd/dispatch.go:918-981` moves into `runRequest`; each caller
keeps its own session read. `handleInteractiveRun`, after `s.authz` and
`s.loop.db.GroupExists(folder)` (`routd/db.go:110`):

```go
req, err := s.loop.runRequest(folder, topic, "", turnID, sub, false, false) // trigger: the bearer's sub
req.Interactive = true
if body.Harness != "" {
	req.Harness = json.RawMessage(`{"backend":"` + body.Harness + `"}`) // session_id stays ""
} else {
	req.SessionID = s.loop.db.SessionID(folder, topic)
	if req.SessionID == "" { // 409, nothing written
	}
}
key, err := s.loop.mintTurnKey(r.Context(), folder, turnID, sub)
defer s.loop.revokeTurnKey(folder, turnID, key)
req.ModelGatewayKey = key.Key
return s.loop.runner.Run(r.Context(), req)
```

One assembly keeps the next capability added to a chat turn in the
interactive run too. `runRequest` returns a `groupAgentError` when the group's
`agent` setting is invalid. A chat turn makes that a terminal outcome
(`routd/dispatch.go:921-925`). The handler answers `409` for it, and for any
`agent` setting other than ant, because only ant has a TUI.

- The handler holds the topic's reservation in routd's turn engine
  (`WithIdleTopic`) from before it reads the stored session until the run
  returns. A chat turn of that topic cannot reserve it, so it parks in routd
  and wakes on release, as behind another turn, and no finishing turn can
  replace the session the attach resumes. A topic a turn already holds is
  refused with `409`.
- A topic with no stored session is refused. routd mints nothing and writes
  no row, so a later chat on that topic still starts from its parent topic's
  session (`routd/dispatch.go:571`).
- The run does not check `SESSION_IDLE_EXPIRY`: the chat's reset reads its
  chat's cursor (`routd/dispatch.go:600-605`) and no per-topic activity record
  exists, so an expired session resumes in the TUI and the next chat message
  may reset it.
- `--harness` opens a fresh session of that harness with its default model
  and leaves the topic's session untouched.
- The trigger and caller is `user:cli`: `cmdAnt` mints the bearer for that
  sub, as `arizuko token issue bearer` does by default
  (`cmd/arizuko/token.go:128`). authd grants `runs:run` only to
  `service:routd` (`authd/http.go:34`), so the CLI signs its own token with
  authd's key. `user:cli` owns no secret rows, so the sandbox holds the
  folder's `shell:env` grants and, only when no model gateway is configured,
  the operator's `.env` model keys; with a gateway it holds the turn's virtual
  key. The gateway user cap is keyed on `user:cli`.
- `mintTurnKey` reconciles caps before minting, as `runBoundTurn` does
  (`routd/dispatch.go:609-642`). With no turn row the spend is attributed to
  folder and caller, with no per-turn cost record. `revokeTurnKey` runs on a
  background context, so a CLI that disconnects still revokes the key.

| Part   | Value                                                                                                                                                                                                                                                                                                              |
| ------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| body   | `{"folder","topic","harness","turn_id"}`; `harness` is `claude`, `codex`, `pi` or empty; `turn_id` a UUID                                                                                                                                                                                                          |
| auth   | bearer with `runs:run`; the token must own `folder`                                                                                                                                                                                                                                                                |
| answer | `200` with runed's `RunOutcome` when the run ends; `400` bad field; `403` the token names another folder; `404` unknown folder; `409` no stored session, the group's agent is not ant, or busy (the topic or the folder runs a turn, or the agent cap is full); runed's own refusal with its status; `503` runed or gateway down |

## One run holds the folder until the TUI ends

| Run asked for     | live agent, other topic | live agent, same topic | live hold | live interactive (new) |
| ----------------- | ----------------------- | ---------------------- | --------- | ---------------------- |
| agent turn        | admit                   | busy                   | busy      | busy (new)             |
| hold              | busy                    | busy                   | busy      | busy (new)             |
| interactive (new) | busy (new)              | busy (new)             | busy      | busy (new)             |

`runed/manager.go`, current (`:84`, `:95`, `:144-146`, `:154`, `:168-171`, `:309`):

```go
case runstore.KindAgent: // executor
...
kind := runstore.KindAgent
...
if slices.ContainsFunc(active, func(sp runstore.Spawn) bool {
	return kind == KindHold || sp.Kind == KindHold || sp.Topic == req.Topic
}) {
...
if kind == runstore.KindAgent { // the cap check
...
if c.sessionID == "" {
	c.sessionID = core.NewSessionID()
}
...
if kind == runstore.KindAgent { // rendering, in execute
```

Proposed:

```go
case runstore.KindAgent, runstore.KindInteractive:
...
kind := runstore.KindAgent
if req.Interactive {
	kind = runstore.KindInteractive
}
...
if slices.ContainsFunc(active, func(sp runstore.Spawn) bool {
	return isFolderWide(kind) || isFolderWide(sp.Kind) || sp.Topic == req.Topic
}) {
...
if startsContainer(kind) { // the cap check
...
if c.sessionID == "" && kind != runstore.KindInteractive { // --harness: the frame carries no sessionId
	c.sessionID = core.NewSessionID()
}
...
if startsContainer(kind) { // rendering, in execute
```

An interactive run takes the hold's folder-wide claim in the one `admit`, so
no second lock exists. Everywhere else it is an agent turn: it runs on the
agent executor, which `spawn` and `Kill` both call, counts toward the agent
cap (`runed/runstore/state_index.go:22`), and gets a rendered frame.
`OpenSession` (`runed/manager.go:238`) stays agent-only, so no `session_log`
row opens.
Unlike a hold, it keeps its request context, so the folder frees when the
caller goes.

| How it ends                                     | What runs                                                                                                                                                                      |
| ----------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| the operator quits the TUI                      | ant exits with its code; `ok` on 0, else `error`                                                                                                                               |
| the terminal closes                             | the CLI closes the socket to ant and waits for the POST; ant sends the TUI SIGTERM, then SIGKILL after 1 s; the run returns                                                    |
| the CLI gets SIGINT, SIGHUP or SIGTERM          | the CLI cancels the POST, restores the terminal at once (a stalled stdout cannot hold it), and removes its socket and turn dir; runed removes the turn dir too when its own files were the last in it; the next row runs                                                                                                |
| CLI killed, routd restarts, `/dash/runed/` kill | the run returns at once and runed's reap kills the container (`runed/gvisor.go:393-398`, `runed/gvisorstate.go:131`); a CLI killed with SIGKILL leaves its socket and turn dir |
| `RUNED_RUN_TIMEOUT` (default `40m`)             | SIGTERM, then the kill after the grace; running the command again resumes                                                                                                      |
| runed restarts                                  | `ExpireOrphans` ends the row and the boot sweep reaps the container                                                                                                            |

A chat message of the attached topic during the session parks in routd
(above) and costs no retry. One of another topic of the folder reaches runed,
which refuses it as busy; routd keeps the typing indicator
(`routd/dispatch.go:728-731`) and defers the turn on a backoff that doubles
from 30 s (`retry/policy.json`). Each busy deferral spends the chat turn's
retry budget: after nine, the turn stops with "Execution capacity unavailable.
Automatic retries stopped." (`TestBusyExhaustionDoesNotTripControl`), so a
session long enough can exhaust it. `/stop` in the chat kills only spawns of turns it
cancels (`routd/steer.go:310-345`), so the session stays. The CLI exits 0
when the run's outcome is `ok`, else 1 with runed's error or routd's refusal.

## The terminal is the turn's own socket

```
CLI (root, host)                    relay                  ant (guest)
mint turn_id; bind t-<hash>/gated.sock (new)
POST /v1/interactive_runs ─────────► runed launches as for a turn
accept 1 ◄───────────────────────── start-up dial, closes empty: dropped
accept 2 ◄───────────────────────── bridge ◄─────────────── connect /run/ipc/gated.sock (new)
w rows cols ──────────────────────────────────────────────► spawn the TUI on a pty (new)
d bytes ◄─────────────────────────────────────────────────► d bytes
close socket ─────────────────────────────────────────────► end the TUI, exit with its code
POST returns RunOutcome; the bridge drains to the relay's EOF for up to 3 s, then the CLI closes the peer, removes the socket and the turn dir
```

- The CLI binds before the POST, because runed pins the socket at launch
  (`runed/gvisor.go:174-183`).
- It creates the turn dir with `safefs.MkdirAllPin`, owned by the run uid, as
  runed's harness dirs are (`runed/gvisorlayout.go:21-23`), and keeps the
  returned directory handle until the run ends. It binds through
  `/proc/self/fd/<fd>/gated.sock` under umask `0177`, so the socket is `0600`
  from birth and the bind path stays short whatever the instance path, and
  `Fchownat`s it to the run uid with `AT_SYMLINK_NOFOLLOW`, as the preflight
  does (`runed/gvisorhost.go:417-427`). The empty turn dir is removed with
  `Unlinkat` on a pinned parent, and also when the bind fails.
- It drops the relay's empty start-up dial (`runed/gvisorrelay.go:162-165`).
- It accepts the next connection only from the run uid (`SO_PEERCRED`,
  `container.RunUID`) and closes every later one. Every hook call to the
  socket, `submit_status` and `check_turn` alike, then fails, and the policy
  allows the tool call (`ant/src/policy.ts:160-166`).

ant starts the TUI after the first size frame, so the TUI never draws at 0×0.

| Byte 0 | Then                                | Sent by  | Meaning                                    |
| ------ | ----------------------------------- | -------- | ------------------------------------------ |
| `d`    | big-endian uint32 length, bytes     | CLI, ant | terminal bytes                             |
| `w`    | big-endian uint16 rows, uint16 cols | CLI      | window size; first frame, then on SIGWINCH |

The codec has a Go twin in `ant.go` and a TypeScript one in `tty.ts`; both
test suites read `ant/testdata/tty-frames.json`. The relay bridges bytes and
parses none.

- `turn_id` is a UUID the CLI mints so it knows the socket path before the
  call returns (`groupfolder.TurnIpcDir`, `groupfolder/folder.go:196-202`). The
  CLI never unlinks an existing socket, so a collision fails the bind and
  starts nothing.
- Only root and the run uid can reach the socket. That is
  the boundary of every chat turn's socket today: routd accepts uid 1000 as a
  peer (`routd/mcp.go:735-741`). The command runs as root (`sudo arizuko
ant`), since it chowns the socket and reads authd's signing key.
- Harness bytes are untrusted on the operator's terminal; escape
  sequences reach it as they do through `docker attach`.
- A turn dir that is not empty stays for the operator, as with routd
  (`routd/dispatch.go:593-598`).

## ant opens the harness's own TUI on the stored session

| Harness | TUI argv, cwd `/home/node`                                                                                                                                                                                                                                                 |
| ------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| claude  | `claude --resume <id>`, or `--session-id <id>` when its transcript is gone (`resolveResumeSession`, `ant/src/claude.ts:62-80`); `--model`, `--effort`, `--system-prompt-file`, `--add-dir`, `--agents` for the SDK options the turn sets; `--strict-mcp-config` with no servers |
| codex   | `codex resume <id>` with the turn's flags minus `exec`, `--json`, `-`, `--skip-git-repo-check`, `--ignore-user-config` and the MCP servers, plus `-c check_for_update_on_startup=false`; no MCP server reaches it: runed stages no `config.toml` (below)                          |
| pi      | `pi --session-dir /home/node/.pi/sessions --session <id>` with the turn's flags minus `-p`, `--mode json`, `builtin:mcp` and the prompt file; `--system-prompt` names a file                                                                                                                               |

`runInteractive` reads the frame as on a turn, overlays the secrets onto the
env, applies `modelGateway` (`ant/src/gateway.ts:18`) and, for claude and pi,
renders the system prompt with `buildSystemPrompt`. ant starts the TUI with
`TERM=xterm-256color`; `turnEnv` sets no `TERM` (`runed/render.go:86-119`). A
frame with no `sessionId` drops the resume argument and starts fresh. A
stored id is always the bare session id, never `id#resumeAt` (ant reports
`sessionId`, `ant/src/index.ts:228`, `:251`), so `Harness.tui` passes
`turn.continuity` as is. The cwd is `/home/node` for every harness, because
transcripts resolve only from there (`ant/src/claude.ts:47-53`).

- claude's `--strict-mcp-config` keeps an agent-written
  `/home/node/.mcp.json` out, the reason the turn sets it
  (`ant/src/claude.ts:641-646`). The rendered `settings.json` already sets
  `bypassPermissions` (`runed/settings.go:81`) and carries the package command
  hooks (`runed/settings.go:38-48`), so both apply. ant's in-process policy
  reaches claude only as SDK callbacks (`ant/src/claude.ts:650-653`), so the
  skill guard, the gh write gate, the tool log and `PreCompact` do not run in
  the TUI.
- claude 2.1.337 on a fresh `$CLAUDE_CONFIG_DIR`, measured 2026-12-18 under a
  pty, shows the theme screen, the API-key prompt (default No), the
  folder-trust screen and the bypass-permissions warning. `runInteractive`
  writes `$CLAUDE_CONFIG_DIR/.claude.json` with `hasCompletedOnboarding`,
  `bypassPermissionsModeAccepted`, `projects["/home/node"].hasTrustDialogAccepted`
  and, when `ANTHROPIC_API_KEY` is set, `customApiKeyResponses.approved`
  holding the key's last 20 characters; with these the TUI opens at its
  prompt. An OAuth token or the gateway pair raises no key prompt. The file
  is fresh image state on every run (`runed/gvisorlayout.go:16-18`).
- codex's `--skip-git-repo-check` and `--ignore-user-config` exist only on
  `codex exec`, and `-c mcp_servers={}` removes nothing (codex-cli 0.179.0,
  measured locally; the image's codex is unpinned). `$CODEX_HOME/config.toml`
  is where the operator's MCP servers live, and the TUI reads it. Measured
  against a scratch `$CODEX_HOME`: with a `config.toml` naming a server,
  `codex mcp list` shows it enabled; with the file absent, it shows none. So
  runed stages the operator's `auth.json` for an interactive run and no
  `config.toml` (`runed/mounts.go`, `stageCodexCreds`); the rest of
  `$CODEX_HOME` is image state with `sessions/` and `archived_sessions/`
  mounted (`runed/gvisorlayout.go:16-18`). A project config in the cwd adds no
  server (`codex mcp list`). `writeCodexHooks` runs as on a turn. A codex turn
  carries the system prompt inside its prompt (`ant/src/codex.ts:99-108`). The
  TUI starts with no prompt, so codex in the TUI runs without `PERSONA.md` and
  `SYSTEM.md`.
- codex 0.174.0 on a fresh `$CODEX_HOME`, measured 2026-12-18 under a pty,
  shows an update prompt and, with no `auth.json`, the sign-in screen even
  when `OPENAI_API_KEY` is set. The TUI argv adds
  `-c check_for_update_on_startup=false`. With no staged `auth.json` and no
  gateway, `runInteractive` writes `$CODEX_HOME/auth.json` as
  `{"OPENAI_API_KEY": <OPENAI_API_KEY or CODEX_API_KEY>}`; with it, or with the
  gateway provider, the TUI opens at its prompt.
- A stored id the harness cannot open fails in the TUI
  and the CLI exits 1; there is no fresh retry as on a turn
  (`ant/src/index.ts:409-413`).
