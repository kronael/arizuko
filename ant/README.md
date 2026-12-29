# ant

The agent runtime for arizuko. Supports Claude Code, Codex and pi with the
same arizuko tools and explicit delivery. It supplies group identity, skills
and memory, and exposes MCP tools over routd's unix socket.

## What it does

Every turn runs in a fresh gVisor sandbox started from this image.
`ant/src/index.ts` is the entrypoint: it reads stdin for the prompt,
renders the persona and package manual, connects the `arizuko` MCP server
via socat to `gated.sock`, runs the configured harness, and reports the outcome
via `submit_turn` to `routd`. Third-party connectors use that same gated socket.

## TS runtime (`src/`)

The shipping runtime declares `@anthropic-ai/claude-agent-sdk` in
[package.json](package.json), with the resolved dependency in [bun.lock](bun.lock). MCP servers are assembled in
`src/mcp-servers.ts`:

### The harness

`ARIZUKO_HARNESS` contains the group's complete harness document:
`{"backend":"codex","model":"gpt-6-astra","effort":"high"}`.
Ant validates the document before starting the adapter. Backend is required;
model and effort are optional. A present document replaces instance defaults
as a whole. Omitted optional fields use the adapter's native defaults.
Without the document, ant reads `ARIZUKO_BACKEND`, `ARIZUKO_MODEL` and
`ARIZUKO_EFFORT`. An absent instance backend selects Claude. Empty instance
model or effort uses native defaults.

The group document never inherits from a parent folder. Top-level group
`model` and `effort` settings do not select the harness. Omitted optional
fields use native defaults even when the group and instance backend match.
`parseHarness` in `src/backend.ts` requires an object and nonempty strings.
It rejects null, arrays, unknown fields, unknown backends and unsupported
effort. Model IDs pass verbatim; the adapter reports a vendor rejection.
An empty env value or `{}` is invalid, not a request for instance defaults.

Validation runs inside the error-reporting boundary before adapter startup.
Invalid configuration submits a visible terminal failure and enters no
transient retry loop. Codex forwards effort on both new and resumed runs
through its TOML argument renderer. Pi writes native MCP configuration for
the same routd socket.

`ant/src/harness-main.test.ts` exercises configuration failures at the entry
point. `src/backend.test.ts` covers whole-document selection and native
optional defaults; Codex tests cover effort on exec and resume.
[Store settings](../store/README.md#group-settings-preserve-the-harness-document)
own the raw value. [runed](../runed/README.md#what-runed-does) owns credential
delivery, egress independence and the procedure for switching active topics.

ant does not implement an agent loop; it wraps one. `src/claude.ts`
drives Claude Code via `@anthropic-ai/claude-agent-sdk` — spawn the
harness, reduce its message stream to frames (`ClaudeTurn`), report the
turn over `submit_turn`. Only delivery tools send an answer; printed prose
stays in the transcript. A nonempty `nudge` response resumes the same turn ID
and continuity token before completion. Claude and Codex Stop hooks ask the
same `check_turn` decision. Pi uses the submission nudge through `submit_turn`.
Model calls, tool execution, retries and
session state are all the harness's, never ant's.

A retryable failure makes no `submit_turn`: ant exits 1, and routd retries
from the run's outcome. A submitted `error` closes the turn, so ant submits one
only for a failure it will not have retried (exit 78) and for a provider
refusal, which holds the turn.

A claude run is one session, and the session ends when Claude Code says so,
not at the first `result`. The prompt stream stays open until Claude Code
reports `session_state_changed: idle` after a result. It reports `idle` only
when no background Agent runs and no notification waits, so a
`task-notification` that arrives after the main turn is handled with working
tools. A background shell or Monitor does not hold `idle`, so ant tracks the
running set from `background_tasks_changed` (ambient tasks excluded). The first
session end with tasks running pushes one `<background-tasks>` prompt that names
them, says the end stops them, and says how to wait for them or stop them with
`TaskStop`. The next session end closes the query and the SDK stops the CLI and
every shell, so no notification turn runs without the stream its tools' hooks
need. ant asks for the state
events with `CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS`; a Claude Code that
sends none ends the session at its first result. ant holds each `result`
frame and delivers the last one, so `submit_turn` runs once per run, at the
end of the session. While the session waits on a task, ant moves the steer
spool into the prompt stream as `<user-steering>`, because no tool hook runs
then. A Stop that lists a running background Agent skips `check_turn`, because
the session stays open and a later Stop runs it; every other Stop runs the
reply-owed check, a Stop with only a shell or Monitor running included.

Harness independence lives at the **process boundary**: the agent tool
surface + `submit_turn` on the unix socket routd serves is a wire
protocol, so a different harness replaces ant as its own process without
touching arizuko. Inside ant, `src/backend.ts` is the harness seam,
stated as arizuko's requirements: `Turn` in, `Frame`s out
(continuity / status / result), one `run()` per harness plus a
`HarnessProfile` declaring its capabilities. Continuity is an opaque
token each harness packs (claude a `sessionId#resumeAt` pair, codex its
thread id); a result with `retryFresh` retries the turn fresh instead of
delivering a resume-miss diagnostic. One file per harness — `claude.ts`
(default), `codex.ts` (`codex exec --json`, MCP via `-c mcp_servers.*`),
`pi.ts` (`pi -p --mode json`, native skills and `builtin:mcp`).
`ARIZUKO_BACKEND` selects; unknown values fail the turn loudly. Skills
reach codex/pi through the load-time guard in `src/skills-scan.ts` — the
same skillguard table, a different hook point.

Any pi provider works, including a local model, through the operator's normal
provider setup and a `network_rules` row for the provider host. Custom native
configuration comes from a read-only mount at `/mnt/pi/models.json`. With a model
gateway, a provider there must set `baseUrl` to the gateway URL or a path under
it, or the turn stops and names the provider. Only the `anthropic` and `openai`
providers get the gateway key, so a provider with another name needs its own
`apiKey`. When pi uses the borrowed Codex login, ant writes the token pi
refreshed into the staged `~/.codex/auth.json` when the turn ends.
Extension recipe in `EXTENDING.md` § "Swapping the agent harness".

- **`arizuko` core server** — socat bridge to `/run/ipc/gated.sock`,
  `alwaysLoad: true` so `send`/`reply`/`inspect_*`/`send_file` stay
  eager every turn.
- **Third-party connectors** — served over that SAME socket as arizuko
  tools (`ipc.StoreFns.Connectors`: built-in providers plus the
  operator's `connectors.toml`), so a connector call meets the grant
  check, the audit row and `CheckHold` like every other. A server the
  agent declares in `~/.claude/settings.json` is NOT read: that path
  handed tools straight to the harness and the agent writes that file
  itself. routd remains the tool authorization boundary.

No arizuko tool is deferred: one server, `alwaysLoad`, so a turn's tool
list holds every arizuko and connector tool the turn may call. Claude Code
defers its own `TaskStop`; the agent loads it with `ToolSearch`.

## The resident file

The turn renderer combines the selected packages' `CLAUDE.md` files, starting
with core's `ant/CLAUDE.md`, once at read-only `~/.claude/CLAUDE.md`.
Claude Code reads it as user
memory through `settingSources: ['project', 'user']` with the cwd at the
guest's home (`src/claude.ts:512`); codex and pi receive the same file rendered into
their system prompt. The repo-root `CLAUDE.md` is the maintainers' file and
never reaches a guest.

Codex receives `project_doc_fallback_filenames=["CLAUDE.md"]` for fresh and
resumed turns. Codex checks the group's `/home/node/CLAUDE.md` after
`AGENTS.override.md` and `AGENTS.md` in that directory. User config stays disabled.

Every line of the resident file is read on every turn whether the turn
needs it or not, and the cost of growth is attention spread over more text.
So a section stays resident only when one of four tests holds:

1. the agent needs it before it can know to ask for it;
2. breaking it fails silently inside the turn;
3. it is a pointer whose trigger is not a phrase a user says;
4. a workflow skill reads it from there.

A silent failure earns residency until a mechanism reports it to the agent.
A visible error points to the on-demand explanation. A pointer for an envelope
tag, mount state or error code names its owner in one row; it carries no copy
of the content. A workflow's override stays at the file the workflow reads:
a project skill with the same name as a global skill can be shadowed.

Anything else is a skill body, a tool description or the
doc that owns it. A commit that adds a section names the test it passes.
The sections that stay are the ones that fail with no error and no user
phrase to load a skill: the envelope tags, the delivery contract (answers use
delivery tools, printed prose stays private, a `<status>` reports progress and
owes an answer, a mention must produce visible output), authority (a folder
isolates and confers nothing; the tool list is the grant set), the register
floor, the map of `/self`, the memory stores and storage, and rigor.

`tests/resident` holds the resident file to that shape.
`TestAgentFilePointersResolve` fails when a `/skill` or a `.md` the file
names does not exist, because a dangling pointer routes the agent to
nothing and no other check notices. `TestAgentFileCarriesTheCarveOut` fails
when one of the carve-out strings leaves the file.

### Residency guards

A behavior rule moves out of the resident file only with an anteval case that
exercises the behavior. [BUGS L188](../BUGS.md) owns the accepted unmeasured
rules and the operator mount procedure outside anteval's scope. Static
pointer checks prove discoverability, not that a model reads the pointer.
The answer rule for an unknown `@name` stays in `ant/CLAUDE.md`, under
When to respond; `self/chat-routing.md` points there.

The maintainer's root `CLAUDE.md` has no model conformance harness. Its
invariant sentences stay resident; explanations belong to owning docs.
`TestMaintainerFilePointersResolve` checks its targets, and
`TestMaintainerFileCarriesTheSkillReadSections` preserves the sections that
refine and release skills read as project overrides.

Prompt caching discounts a stable prefix but does not prove attention to its
rules. Token savings require gateway cache-read usage measurements;
[anteval acceptance](../anteval/README.md#measured-on-a-disposable-instance)
records capability evidence and its limits.

## The system prompt

`buildSystemPrompt` (`src/index.ts:49`) joins the text layers in this
order: `SYSTEM.md`, the resident file for a harness that cannot read it
natively (codex, pi), then `PERSONA.md`. runed reads `SYSTEM.md` and `PERSONA.md`
off the group folder and ships them on the turn frame (`runed/render.go`).
When any layer exists, the joined text is the whole system prompt and the
harness's own preset is not used: for claude, a string `systemPrompt`
replaces the `claude_code` preset (`src/claude.ts:495`). When none exists,
the harness keeps its default. `SYSTEM.md` therefore replaces the base
prompt outright and nothing merges into it; a half-overridden prompt cannot
be debugged.

## The model gateway, per harness

`src/gateway.ts` reads `MODEL_GATEWAY_URL` and `MODEL_GATEWAY_KEY` once,
and each harness translates the pair into its own shape. An unset URL leaves
every harness unchanged.

| Harness | Redirect | Key |
| --- | --- | --- |
| claude | `ANTHROPIC_BASE_URL` in the SDK subprocess env (`claudeEnv`) | sent as `ANTHROPIC_AUTH_TOKEN` |
| codex | `-c model_provider=gateway` with `base_url=<url>/v1` and `wire_api="responses"`; codex rejects `chat` | `env_key=MODEL_GATEWAY_KEY`; with no key, `requires_openai_auth=true` sends codex's own ChatGPT bearer |
| pi | `registerProvider` re-points `anthropic` at the URL and `openai` at `<url>/v1` (`src/pi-extension.ts`) | the key is a fallback pi uses only when no real credential is present |

## Usage is the difference from the session start

A usage record covers one turn and never the session. Claude: the result `modelUsage` less the last
`cost-state` entry of the transcript that the turn resumes, and `costUSD` the same way. Codex:
`turn.completed` less the last `total_token_usage` of the rollout before the turn, with no cost, and
`credits_spent` is the balance drop. pi: the sum of the `message_end` usages of the run, with the
`cost.total` of each message. A round that routd answers with a nudge records no usage, so ant
carries the usage into the next submission of the same turn.

## The turn deadline

A turn has one ceiling: `RUNED_RUN_TIMEOUT`, default 40m.
runed passes it unchanged as `ARIZUKO_QUERY_TIMEOUT_MS`.
At half the ceiling, ant sends the checkpoint note from `src/spool.ts`.
Claude and pi receive it through steering. Codex interrupts and resumes its
thread with the same note. When a person waits, the agent uses `reply` to
post completed and remaining work to the source chat. It saves work notes and
ends the turn.

routd queues a continuation behind waiting chats after the guest returns.
A ceiling kill takes the same path. The continuation resumes the topic's
session from its last summary and work notes. ant saves each native session
ID through `submit_status` as soon as the harness supplies it, so a killed
fresh turn retains its transcript identity. A checkpoint note cannot start
another round in the same guest.

After eight continuations without a new non-bot message in that topic,
routd posts a stop notice. A new message resumes the work.

## An interactive frame opens the harness's own terminal UI

`arizuko ant` sends a frame with `interactive: true`
([ARCHITECTURE.md](../ARCHITECTURE.md#a-terminal-session-runs-in-a-turns-sandbox-and-holds-the-folder)).
`runInteractive` (`src/index.ts`) selects the harness as a turn does and calls
`Harness.tui`. The harness writes its first-run files and gives its argv and
env to `bridgeTty` (`src/tty.ts`). `bridgeTty` connects to
`/run/ipc/gated.sock` and waits for the first `w` frame. It then starts the UI
on a Bun pty of that size, in `/home/node`, with `TERM=xterm-256color`. When
the socket closes, it sends the UI SIGTERM, then SIGKILL after 1 s. ant exits
with the UI's exit code and calls neither `submit_turn` nor `submit_status`.

| Harness | UI argv, with a stored session id |
| --- | --- |
| claude | `claude --resume <id>`, or `--session-id <id>` when the transcript is gone, then the `--model`, `--effort`, `--system-prompt-file`, `--add-dir` and `--agents` of a turn (`claudeOptions`) and `--strict-mcp-config` with no servers |
| codex | `codex resume <id>` with the flags a turn shares (`codexFlags`) and `-c check_for_update_on_startup=false` |
| pi | `pi --session-dir /home/node/.pi/sessions --session <id>` with the flags of a turn (`piFlags`), without `builtin:mcp` |

Without a session id, each harness starts a fresh session.

- **claude** gets `$CLAUDE_CONFIG_DIR/.claude.json`, which marks onboarding
  done, the bypass warning accepted and `/home/node` trusted. With
  `ANTHROPIC_API_KEY` set, the file approves the last 20 characters of the key.
- **codex** gets `$CODEX_HOME/auth.json` with `OPENAI_API_KEY` or
  `CODEX_API_KEY` when no `auth.json` is staged and no gateway is set. With
  none of these, codex opens on its sign-in screen. Its hooks are written as
  for a turn.
- **pi** gets the agent dir of a turn: the models, the Codex login and the
  retry settings. The login pi refreshed goes back when the UI ends.
- The codex UI runs without `SYSTEM.md` and `PERSONA.md`: a codex turn carries
  them inside its prompt, and the UI starts with no prompt.
- A stored id the harness cannot open fails in the UI. A turn retries fresh,
  and the UI does not.

## Contracts with the Go side

Where Go produces a value and TypeScript reads it, a test reads both sources
and fails when either side moves. The contract tests check both sources in one assertion.

| Contract | Go side | TS side | Test |
|---|---|---|---|
| guest stdin fields | `runed/render.go` `payload` | `src/index.ts` `ContainerInput` | `runed/contract_test.go` `TestStdinFieldsMatchAnt` |
| spawn env keys | `runed/render.go` `turnEnv` | `process.env` reads in `src/` | `runed/env_contract_test.go` `TestSpawnEnvCarriesEveryKeyAntReads`, `TestSpawnEnvEmitsNothingAntIgnores` |
| `submit_turn` payload | `ipc.TurnResult` | `src/mcp.ts` | `tests/contract_ant_test.go` `TestSubmitTurnPayloadFieldsMatchAcrossLanguages`, `TestSubmitTurnDecodeKeepsEveryField` |
| provider refusal | `routd/api/v1.ProviderFailure` | `src/backend.ts` | `tests/contract_ant_test.go` `TestProviderFailureFieldsMatchAcrossLanguages` |
| per-turn usage record | `routd/api/v1.ModelUsage` | `src/mcp.ts` `ModelUsage` | `tests/contract_ant_test.go` `TestModelUsageFieldsMatchAcrossLanguages` |
| `submit_status` snapshot and reminder | `ipc.TurnStatus`, `ipc.TurnStatusAck` | `src/mcp.ts` | `tests/contract_ant_test.go` `TestSubmitStatusPayloadFieldsMatchAcrossLanguages`, `TestTurnStatusAckFieldsMatchAcrossLanguages` |
| terminal frames | `cmd/arizuko/ant.go` `writeFrame`, `readFrame` | `src/tty.ts` `encodeFrame`, `decodeFrames` | both read `testdata/tty-frames.json`: `cmd/arizuko/ant_test.go` `TestFrameCodecFixture`, `src/tty.test.ts` "codec matches the shared fixture" |
| `<status>` block grammar | `ipc.StatusBlock` (refused in a delivery text) | `src/index.ts` `STATUS_RE` (extracted from the turn's text) | `tests/contract_ant_test.go` `TestStatusBlockGrammarMatchesAcrossLanguages` |

## Folder layout (agent view)

The guest mounts the group folder at `/home/node/`:

```
/home/node/
  PERSONA.md          operator-owned identity overlay
  CLAUDE.md           operator-owned runbook overlay
  .claude/
    CLAUDE.md         read-only core manual
    settings.json     runtime environment and permissions
    skills/           read-only packaged skills and writable custom skills
  diary/              session log
  facts/              researched knowledge
  users/              per-user memory
  workspace/          working files
  public_html/        bind-mount → /pub/<folder>/ (no auth)
  private_html/       bind-mount → /priv/<folder>/ (JWT)
```

Packaged skills mount read-only at `$CLAUDE_CONFIG_DIR/skills/<name>/`.
Custom skills remain writable. Package selection and updates follow
[EXTENDING.md](../EXTENDING.md#installing-packages).

## Skills

`scripts/curate-skills.sh` classifies every skill by its SKILL.md content:
arizuko-only when it mentions `@gated`, `@arizuko` or `gated.sock`,
portable otherwise. Every skill ships in `ant/skills/`; the classification does not move files.

## Build

```sh
make image      # docker build → arizuko-ant:latest (TS runtime)
```

The image uses `node:22-slim` and copies the `ant/` build context to `/app`.
The build checks TypeScript and removes `dist`. `/usr/local/bin/ant` links
to `/app/src/index.ts`, whose shebang runs Bun. `turn-init` starts that executable
when the group selects the default handler.
`runed` mounts installed packages and selected skills read-only into the guest.

`ant/Dockerfile` is the one inventory of what else the agent can reach —
chromium and `agent-browser` for the web, `ffmpeg` and `yt-dlp` for media,
`gh`, `git`, `jq`, `ripgrep`, `imagemagick`, `pandoc` and the build
toolchains. Read it there; a second list in prose drifts. Media the platform
receives is transcribed before the turn starts, by routd rather than by the
agent: `chanlib/README.md` § Inbound media is appended to the transcript and kept.

## Layout

```
ant/
  src/index.ts           Entrypoint (stdin → SDK → submit_turn)
  src/mcp-servers.ts     MCP server assembly: one server, alwaysLoad
  src/claude.ts          Claude Code harness driver + event normalization
  src/codex.ts, src/pi.ts  the other two harness drivers
  src/gateway.ts         the model-gateway pair every harness translates
  src/tty.ts             the frame codec and pty bridge of an interactive frame
  CLAUDE.md              the resident file (§ The resident file)
  PERSONA.md             Default persona
  skills/                Stock skills
  Dockerfile             Builds arizuko-ant:latest (TS)
```

## Process interfaces and configuration

```text
runed stdin payload ──► ant ──► Claude Code or Codex harness
                         │
                         ├──► /run/ipc/gated.sock ──► routd MCP
                         └──► group home, transcripts, steering spool
```

ant is a per-turn process, not an HTTP daemon. It owns no store entities, resreg resources, metrics route, or health listener.
The process reads its one JSON input from stdin and exits when the turn ends.
MCP uses JSON-RPC over the routd Unix socket. `submit_turn`, `submit_status`, and `check_turn` are lifecycle calls, not delivery tools.
Only explicit delivery tools publish a reply. Standard output and harness text do not establish successful delivery.
runed supplies credentials and configuration; ant calls the model provider through the selected harness or gateway.

| Variable | Default | Meaning |
| --- | --- | --- |
| `ARIZUKO_HARNESS` | absent | Complete group harness JSON; replaces instance selection as a whole. |
| `ARIZUKO_BACKEND` | `claude` | Backend when no harness document exists: claude, codex, pi. |
| `ARIZUKO_MODEL`, `ARIZUKO_EFFORT` | native harness defaults | Model and effort without a group harness document. |
| `ARIZUKO_QUERY_TIMEOUT_MS` | `900000` | Process deadline in milliseconds; runed normally supplies its derived ceiling. |
| `ARIZUKO_IS_ROOT` | false | Literal `1` enables elevated prompt behavior; runed supplies it. |
| `ARIZUKO_GH_WRITE` | false | Literal `1` allows the guarded GitHub write path. |
| `ARIZUKO_PROGRESS` | false | Literal `1` forwards harness status text to routd. |
| `MODEL_GATEWAY_URL`, `MODEL_GATEWAY_KEY` | unset | Gateway base and per-turn virtual credential; a configured gateway needs a key. |
| `CODEX_HOME` | `/home/node/.codex` | Codex auth, rollout, and hook location. |
| `CLAUDE_CODE_OAUTH_TOKEN`, `ANTHROPIC_OAUTH_TOKEN`, `ANTHROPIC_API_KEY` | unset | Anthropic credentials from the rendered model profile. |
| `CODEX_API_KEY`, `OPENAI_API_KEY` | unset | OpenAI credentials from the rendered model profile. |

Pi maps `CLAUDE_CODE_OAUTH_TOKEN` to `ANTHROPIC_OAUTH_TOKEN` and `CODEX_API_KEY` to `OPENAI_API_KEY` only when the destination is absent.
`ARIZUKO_ASSISTANT_NAME` is read from generated Claude settings for conversation export naming, not from ant's process env.
Claude receives `CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS=1` and `CLAUDE_CODE_ENABLE_TODO_TOOLS=1` from the adapter (`sessionEnv`, `src/claude.ts`). Claude Code leaves `TaskCreate`, `TaskUpdate`, `TaskList` and `TaskGet` out of a session whose model is outside its own list unless the session sets the second key; the progress checklist reads those calls.
Provider SDKs can consume their own environment variables; the table covers ant's explicit reads and credential mapping.
The fixed ant home is `/home/node`; changing HOME does not move its explicit paths.

## Timers and failure diagnosis

Claude's task-wait steering polling runs every 500 ms.
The checkpoint note is scheduled at half the process ceiling, once across attempts of the turn.
Status reminders use the `reminder_after_ms` value returned by routd, not a second fixed timer.
The steering spool is the batch-file directory `/tmp/arizuko-steer`; policy logs use `/tmp/arizuko-policy`.
Readers claim batches by rename; unclaimed batches stay for a later read.
Transcripts and exported conversations live in the group home. runed owns the temporary guest filesystem and persistent mounts.

A disconnected MCP socket prevents tools and terminal reporting. ant owns no durable result retry queue.
Recognized provider refusals can carry a structured `provider_failure` report. Ant uses the shared
`retry/policy.json` reader to select retryable or terminal outcomes; routd owns retry timing and the
instance breaker. The image copies the reader to `/retry`, and development mounts it there
read-only. An unclassified failure is retryable; the turn budget bounds the retries. A permanent
provider refusal, a non-transient HTTP status, `HarnessConfigError` and a canceled turn are
terminal. A model call that the gateway refuses over a spent cap (`budget_exceeded`, HTTP 422 or
429) is none of these: every backend ends the turn as a result refused as `budget`
(`isBudgetRefusal` in `src/backend.ts`), and the chassis submits `submit_turn` status `budget`.
A content refusal ends the turn refused as `safety`, and the chassis submits status `refused`, which
routd never retries: Claude's `stop_reason: refusal`, and Codex's `This request was blocked by our
safety systems` (`SAFETY` in `src/codex.ts`, BUGS `L982`).
Only an attempt-ending SDK rejection, a structured provider error or an anchored CLI error
envelope reports a provider failure. The texts `Monthly spend limit reached` and
`You've hit your individual spend limit` count only as the whole message of such a rejection.
Usage events, quotations, tool errors, generic 403 answers and unknown errors stay per-turn.
Exit code 78 alone never pauses, because an HTTP 400 content error also produces it.
Malformed harness JSON fails before a backend starts. Pi uses the same MCP boundary through its native mcp.json configuration.
Grep `submit_status failed` and `Query timeout: process deadline reached, aborting`.
There is no obs.Setup or OTLP exporter in ant; runed captures per-turn logs and routd records lifecycle results.
Model credentials remain readable inside a direct-mode guest ([BUGS L131](../BUGS.md)).
Codex and pi shell tools inherit the turn's model credentials for nested
`claude` and `codex` commands; on a claude turn, Claude Code deletes its own
token from its environment, so nested `claude` has no login (BUGS `L914`).
Codex also reads its mounted `auth.json` login.
Codex runs with `shell_environment_policy.inherit="all"` and
`shell_environment_policy.ignore_default_excludes=true`. A configured model
gateway withholds raw model keys at spawn; shells receive only the credentials
the turn holds.
Local docs checks do not exercise a paid model turn; harness and contract tests provide separate behavior coverage.

Sources: [entry point](src/index.ts), [harness selection](src/backend.ts), [Claude](src/claude.ts),
[Codex](src/codex.ts), [pi](src/pi.ts), [gateway](src/gateway.ts), [rendered env](../runed/render.go).
