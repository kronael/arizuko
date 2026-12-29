// codex.ts — the codex harness: drives `codex exec --json` as a subprocess
// (EXTENDING.md § Swapping the agent harness). codex resumes layer 1 natively: `codex exec resume <thread_id>`
// continues a rollout under CODEX_HOME, verified against codex-cli 0.147.0.
// arizuko tools reach it through its native MCP client — turn.tools is rendered
// into -c mcp_servers.* overrides, so every call still crosses the MCP socket.
// Skills arrive as a prompt index (skills-scan.ts).

import {
  driveCli,
  Frame,
  Harness,
  ResultFrame,
  Turn,
  type Bridge,
  providerFailure,
  isBudgetRefusal,
  isProviderFailurePermanent,
  type ProviderFailure,
} from './backend.js';
import { renderSkillsIndex, scanSkills } from './skills-scan.js';
import { Binding, PolicyEvent, Verdict, bindings, hookOutput } from './policy.js';
import { DEADLINE_TEXT, POLICY_LOG_SPOOL, drainLines } from './spool.js';
import fs from 'fs';
import path from 'path';
import type { ModelUsage } from './mcp.js';
import { GATEWAY_KEY_ENV, modelGateway } from './gateway.js';
import { claudeConfigDir, codexHomeDir } from './harness-paths.js';

function log(message: string): void {
  console.error(`[ant:codex] ${message}`);
}

// tomlValue renders one -c override value. codex parses the value side as TOML
// and falls back to a literal string on parse failure, so an object must be a
// TOML inline table — JSON's `:` would silently become a literal string.
export function tomlValue(v: string | string[] | Record<string, string>): string {
  if (typeof v === 'string') return JSON.stringify(v);
  if (Array.isArray(v)) return `[${v.map((s) => JSON.stringify(s)).join(', ')}]`;
  const entries = Object.entries(v).map(([k, val]) => `${JSON.stringify(k)} = ${JSON.stringify(val)}`);
  return `{${entries.join(', ')}}`;
}

type ArgsTurn = Pick<Turn, 'cwd' | 'model' | 'effort' | 'continuity' | 'tools' | 'env'>;

function codexFlags(turn: ArgsTurn) {
  const args = [
    // The container is the perimeter (gVisor sandbox + egress proxy + MCP socket); codex's
    // own bwrap sandbox fails on no-userns kernels and guards nothing extra.
    '--dangerously-bypass-approvals-and-sandbox',
    // Without this the hooks in $CODEX_HOME/hooks.json do not run and codex prints
    // NOTHING — no warning, no error (measured 2026-08-21).
    '--dangerously-bypass-hook-trust',
    // A ChatGPT login brings the apps and plugins of its account, and their tools
    // reach the model without arizuko's socket, so no grant covers them.
    '--disable', 'apps', '--disable', 'plugins',
    '-c', 'tools.update_plan.enabled=true',
    '-c', `project_doc_fallback_filenames=${tomlValue(['CLAUDE.md'])}`,
    // Nested model CLIs use the same credentials as this turn.
    '-c', 'shell_environment_policy.inherit="all"',
    '-c', 'shell_environment_policy.ignore_default_excludes=true',
  ];
  if (turn.model) args.push('-m', turn.model);
  if (turn.effort) args.push('-c', `model_reasoning_effort=${tomlValue(turn.effort)}`);
  // The gateway pair (gateway.ts) becomes a model provider named `gateway`.
  // Measured 2026-09-04 with codex-cli 0.153.2: `wire_api=chat` is rejected
  // outright as "no longer supported", so it is `responses`. With a key, codex reads
  // it from the named env var; without one, requires_openai_auth makes codex
  // send its own ChatGPT bearer to base_url instead.
  const gw = modelGateway(turn.env);
  if (gw) {
    args.push('-c', `model_provider=${tomlValue('gateway')}`);
    args.push('-c', `model_providers.gateway.name=${tomlValue('gateway')}`);
    args.push('-c', `model_providers.gateway.base_url=${tomlValue(`${gw.url}/v1`)}`);
    args.push('-c', `model_providers.gateway.wire_api=${tomlValue('responses')}`);
    if (gw.key) args.push('-c', `model_providers.gateway.env_key=${tomlValue(GATEWAY_KEY_ENV)}`);
    else args.push('-c', 'model_providers.gateway.requires_openai_auth=true');
  }
  return args;
}

// `codex exec resume` REJECTS --cd ("unexpected argument '--cd' found"): the
// rollout records its own working root. The child is spawned with cwd either way.
function codexSession(turn: ArgsTurn) {
  return turn.continuity ? [turn.continuity] : ['--cd', turn.cwd];
}

// codexArgs builds one turn's argv. The prompt travels on stdin (`-`), never
// argv — an envelope with episodes + diary can exceed the per-arg kernel cap.
// The continuity token IS codex's thread id.
export function codexArgs(turn: ArgsTurn) {
  const args = [
    'exec',
    ...(turn.continuity ? ['resume'] : []),
    ...codexFlags(turn),
    '--skip-git-repo-check',
    // The agent writes $HOME, so $HOME/.codex/config.toml is agent-authored config —
    // an [mcp_servers] block there would be dialled straight from codex, never
    // crossing ipc.serveConn (BUGS J14). auth still resolves from CODEX_HOME.
    '--ignore-user-config',
    '--json',
  ];
  for (const [name, s] of Object.entries(turn.tools ?? {})) {
    args.push('-c', `mcp_servers.${name}.command=${tomlValue(s.command)}`);
    args.push('-c', `mcp_servers.${name}.args=${tomlValue(s.args ?? [])}`);
    if (s.env && Object.keys(s.env).length > 0) {
      args.push('-c', `mcp_servers.${name}.env=${tomlValue(s.env)}`);
    }
  }
  return [...args, ...codexSession(turn), '-'];
}

// codexPrompt joins the system text, the skills index and the envelope. The
// envelope itself is untouched — it IS the contract.
export function codexPrompt(
  turn: Pick<Turn, 'prompt' | 'systemPrompt'>,
  skillsIndex: string,
): string {
  const parts: string[] = [];
  if (turn.systemPrompt) parts.push(turn.systemPrompt);
  if (skillsIndex) parts.push(skillsIndex);
  parts.push(turn.prompt);
  return parts.join('\n\n');
}

interface CodexUsage {
  input_tokens?: number;
  cached_input_tokens?: number;
  cache_write_input_tokens?: number;
  output_tokens?: number;
}

// CodexTurn reduces the `codex exec --json` JSONL stream to frames. Recorded
// shape (codex-cli 0.147.0): thread.started {thread_id} · turn.started ·
// item.completed {item:{type,text}} · turn.completed {usage}. Pure, so fixture
// tests cover the mapping without spawning the CLI.
//
// RESUME_MISS matches codex's stderr when the requested rollout is gone.
const RESUME_MISS = /no rollout found for thread id/;

// codex answers an unreachable model host (egress refuses the CONNECT with 403)
// with `Reconnecting... waiting for network` events, forever: no retry knob bounds
// that loop (measured 2026-11-08, codex-cli 0.167.0; BUGS L717). The turn would run
// to runed's timeout, so WAITING_LIMIT such events in a row end it here instead.
const WAITING = /^Reconnecting\.\.\. waiting for network/;
export const WAITING_LIMIT = 3;

// SAFETY matches the provider's content refusal (BUGS L982, sloth 2026-11-30).
// The same request is refused again, so the turn ends refused and never retries.
const SAFETY = /blocked by our safety systems/i;
const DEFAULT_MODEL_HOST = 'api.openai.com or chatgpt.com';

export class CodexTurn {
  private lastText: string | undefined;
  private lastError: string | undefined;
  private terminal = false;
  private failure: ProviderFailure | undefined;
  private budget = false;
  private safety = false;
  private waiting = 0;

  // prior is the thread's running total when the turn started: codex reports
  // the thread total in turn.completed, so the turn's own usage is the difference.
  constructor(
    private readonly modelHost = DEFAULT_MODEL_HOST,
    private readonly prior?: CodexUsage,
  ) {}

  get done(): boolean {
    return this.terminal;
  }

  push(obj: Record<string, unknown>): Frame[] {
    const type = obj.type as string | undefined;
    // Any event that is not an error proves the model host answered again.
    if (type !== 'error') this.waiting = 0;
    if (type === 'thread.started') {
      const id = obj.thread_id as string | undefined;
      // The thread id is both the platform session id and the whole continuity token.
      return id ? [{ kind: 'continuity', token: id, sessionId: id }] : [];
    }
    if (type === 'item.completed') {
      const item = obj.item as { type?: string; text?: string } | undefined;
      if (item?.type === 'agent_message' && item.text) {
        this.lastText = item.text;
        // The chassis extracts <status> blocks from this text — before the seam
        // inversion it re-parsed claude's raw shape, so codex streamed no interim status.
        return [{ kind: 'status', text: item.text }];
      }
      return [];
    }
    if (type === 'turn.completed') {
      this.terminal = true;
      const usage = obj.usage as CodexUsage | undefined;
      return [{
        kind: 'result',
        ok: true,
        text: this.lastText,
        usage: usage ? { codex: usageOf(usageSince(usage, this.prior)) } : undefined,
      }];
    }
    if (type === 'turn.failed') {
      this.terminal = true;
      // turn.failed carries {error:{message}}; dropping it would deliver an error
      // result with no diagnostic when no assistant text preceded it.
      const err = (obj.error as { message?: string } | undefined)?.message ?? this.lastError;
      const failure = codexProviderFailure(obj.error) ?? this.failure;
      const error = obj.error as { code?: string; message?: string } | undefined;
      if (this.budget || isBudgetRefusal(error?.code ?? '', error?.message ?? ''))
        return [{ kind: 'result', ok: false, text: this.lastText ?? err, refused: 'budget' }];
      if (this.safety || SAFETY.test(error?.message ?? ''))
        return [{ kind: 'result', ok: false, text: this.lastText ?? err, refused: 'safety' }];
      return [{ kind: 'result', ok: false, text: this.lastText ?? err,
        providerFailure: failure, terminal: failure ? isProviderFailurePermanent(failure) : undefined }];
    }
    if (type === 'error') {
      this.lastError = (obj.message as string | undefined) ?? 'codex error';
      this.failure = codexProviderFailure(obj);
      this.budget = isBudgetRefusal((obj.code as string | undefined) ?? '', this.lastError);
      this.safety = SAFETY.test(this.lastError);
      if (WAITING.test(this.lastError) && ++this.waiting >= WAITING_LIMIT) {
        this.terminal = true;
        return [{
          kind: 'result',
          ok: false,
          text: `codex cannot reach its model host (${this.modelHost}): the connection keeps ` +
            'failing, most likely the egress proxy refuses it (add the host to network_rules). ' +
            `Last error: ${this.lastError}`,
        }];
      }
      return [];
    }
    return [];
  }

  // finish covers a stream that ended without a terminal event (auth failure,
  // crash, a resume target that is gone): the turn still produces exactly one
  // result.
  //
  // A missing rollout is the one case that must NOT be delivered. codex writes
  // `no rollout found for thread id <id>` to stderr, emits nothing on stdout and
  // **exits 0**, so the exit code cannot be the signal.
  finish(exitCode: number | null, stderrTail: string): ResultFrame | null {
    if (this.terminal) return null;
    if (RESUME_MISS.test(stderrTail)) {
      return { kind: 'result', ok: false, retryFresh: true };
    }
    const ok = exitCode === 0 && this.lastText !== undefined;
    const err = this.lastError ?? (stderrTail.trim() || `codex exited ${exitCode}`);
    if (!ok && this.budget) return { kind: 'result', ok, text: err, refused: 'budget' };
    if (!ok && (this.safety || SAFETY.test(stderrTail))) return { kind: 'result', ok, text: err, refused: 'safety' };
    return { kind: 'result', ok, text: ok ? this.lastText : err,
      providerFailure: ok ? undefined : this.failure,
      terminal: !ok && this.failure ? isProviderFailurePermanent(this.failure) : undefined };
  }
}

export function codexProviderFailure(value: unknown) {
  if (!value || typeof value !== 'object') return undefined;
  const error = value as { code?: string; message?: string; reset_at?: unknown };
  const match = /^unexpected status (\d{3})\b/.exec(error.message ?? '');
  return providerFailure(match ? Number(match[1]) : 0, error.code ?? '',
    error.message ?? '', error.reset_at);
}

// usageSince subtracts the thread total recorded before the turn. `codex exec
// --json` reports the thread's running total in turn.completed, and a resumed
// thread carries every earlier turn in it (BUGS L806).
function usageSince(total: CodexUsage, prior: CodexUsage | undefined): CodexUsage {
  if (!prior) return total;
  const less = (a?: number, b?: number) => Math.max(0, (a ?? 0) - (b ?? 0));
  return {
    input_tokens: less(total.input_tokens, prior.input_tokens),
    cached_input_tokens: less(total.cached_input_tokens, prior.cached_input_tokens),
    cache_write_input_tokens: less(total.cache_write_input_tokens, prior.cache_write_input_tokens),
    output_tokens: less(total.output_tokens, prior.output_tokens),
  };
}

// CodexLimits is the account state a rollout token_count event carries in
// `rate_limits`: the plan window's used share, the credit balance (a decimal
// string) and the plan.
interface CodexLimits {
  primary?: { used_percent?: number } | null;
  credits?: { balance?: string } | null;
  plan_type?: string | null;
}

// rolloutState reads the last token_count facts from a rollout under
// <codexHome>/sessions: the thread's running total and the account limits. With
// a thread id it reads that thread's rollout; without one, the newest rollout,
// whose limits are the latest account state this home has seen. Empty when no
// rollout or no count exists.
export function rolloutState(codexHome: string, threadID?: string): { total?: CodexUsage; limits?: CodexLimits } {
  const dir = path.join(codexHome, 'sessions');
  let names: string[];
  try {
    names = (fs.readdirSync(dir, { recursive: true }) as string[]).filter((n) => n.endsWith('.jsonl'));
  } catch {
    return {};
  }
  const name = threadID
    ? names.find((n) => n.endsWith(`-${threadID}.jsonl`))
    : names.sort((a, b) => fs.statSync(path.join(dir, b)).mtimeMs - fs.statSync(path.join(dir, a)).mtimeMs)[0];
  if (!name) return {};
  const state: { total?: CodexUsage; limits?: CodexLimits } = {};
  const lines = fs.readFileSync(path.join(dir, name), 'utf8').split('\n');
  for (let i = lines.length - 1; i >= 0 && !(state.total && state.limits); i--) {
    if (!lines[i].includes('"token_count"')) continue;
    const payload = JSON.parse(lines[i]).payload as {
      type?: string; info?: { total_token_usage?: CodexUsage } | null; rate_limits?: CodexLimits | null;
    };
    if (payload?.type !== 'token_count') continue;
    state.total ??= payload.info?.total_token_usage;
    state.limits ??= payload.rate_limits ?? undefined;
  }
  return state;
}

// creditsOf renders the account facts of one turn from the limits read before
// and after it. The spend is the balance drop, so a turn on the same account
// that overlaps this one lands in it too.
export function creditsOf(before: CodexLimits | undefined, after: CodexLimits | undefined): Partial<ModelUsage> {
  const out: Partial<ModelUsage> = {};
  const balanceBefore = before?.credits?.balance;
  const balanceAfter = after?.credits?.balance;
  if (balanceAfter != null) out.credits_balance = Number(balanceAfter);
  if (balanceBefore != null && balanceAfter != null)
    out.credits_spent = Math.round((Number(balanceBefore) - Number(balanceAfter)) * 1e6) / 1e6;
  if (after?.primary?.used_percent != null) out.window_used_percent = after.primary.used_percent;
  if (after?.plan_type) out.plan_type = after.plan_type;
  return out;
}

// codex reports no cost; tokens land, cost_cents stays 0 — honest, not derived.
// codex's input_tokens counts the cached share too, so input is the rest: the
// uncached input claude and pi report.
function usageOf(u: CodexUsage): ModelUsage {
  return {
    input: Math.max(0, (u.input_tokens ?? 0) - (u.cached_input_tokens ?? 0)),
    output: u.output_tokens ?? 0,
    cache_read: u.cached_input_tokens ?? 0,
    cache_write: u.cache_write_input_tokens ?? 0,
    cost_cents: 0,
  };
}

// modelHost names the host codex dials, for the failure text only.
function modelHost(env: Record<string, string>): string | undefined {
  const gw = modelGateway(env);
  try {
    return gw ? new URL(gw.url).host : undefined;
  } catch {
    return gw?.url;
  }
}

export async function* runCodexStream(turn: Turn, run: (turn: Turn, deadlineNote?: boolean) => AsyncIterable<Frame>): AsyncGenerator<Frame> {
  if (turn.signal?.aborted) return;
  const controller = new AbortController();
  const abort = () => controller.abort();
  if (turn.signal?.aborted) controller.abort();
  turn.signal?.addEventListener('abort', abort, { once: true });
  let token = turn.continuity;
  let interrupted = false;
  let finished = false;
  let due = false;
  const interrupt = () => {
    if (token && !controller.signal.aborted && !finished) {
      interrupted = true;
      controller.abort();
    }
  };
  const checkpointAt = turn.checkpointAt ?? (Date.now() + turn.deadline) / 2;
  const timer = Number.isFinite(checkpointAt)
    ? setTimeout(() => { due = true; interrupt(); }, Math.max(0, checkpointAt - Date.now()))
    : undefined;
  try {
    for await (const frame of run({ ...turn, signal: controller.signal })) {
      if (frame.kind === 'continuity') {
        token = frame.token;
        if (due) interrupt();
      }
      if (frame.kind === 'result') {
        finished = true;
        if (interrupted) continue;
      }
      yield frame;
    }
    if (interrupted && token && !turn.signal?.aborted) {
      yield* run({ ...turn, prompt: DEADLINE_TEXT, continuity: token }, true);
    }
  } finally {
    clearTimeout(timer);
    turn.signal?.removeEventListener('abort', abort);
  }
}

async function* runCodex(turn: Turn): AsyncGenerator<Frame> {
  const scan = scanSkills(path.join(claudeConfigDir(turn.cwd, turn.env), 'skills'));
  for (const x of scan.excluded) log(`skill excluded by load-time guard: ${x}`);
  writeCodexHooks(turn.cwd, turn.turnID, turn.env);
  // Read once: a deadline continuation resumes the same thread inside this turn.
  const home = codexHomeDir(turn.cwd, turn.env);
  const before = rolloutState(home, turn.continuity);
  const prior = turn.continuity ? before.total : undefined;
  let thread = turn.continuity;
  yield* runCodexStream(turn, async function* (current, deadlineNote) {
    let held: ResultFrame | undefined;
    for await (const frame of driveCli(
      'codex',
      codexArgs(current),
      {
        cwd: current.cwd,
        env: current.env,
        stdin: deadlineNote ? current.prompt : codexPrompt(current, renderSkillsIndex(scan.clean)),
        signal: current.signal,
        deadline: current.deadline,
      },
      new CodexTurn(modelHost(current.env), prior),
      log,
    )) {
      for (const line of drainLines(POLICY_LOG_SPOOL)) console.error(line);
      if (frame.kind === 'continuity') thread = frame.token;
      // Held until codex exits, so its rollout holds the turn's last token_count.
      if (frame.kind === 'result') held = frame;
      else yield frame;
    }
    for (const line of drainLines(POLICY_LOG_SPOOL)) console.error(line);
    if (held?.usage?.codex && thread) {
      const credits = creditsOf(before.limits, rolloutState(home, thread).limits);
      held = { ...held, usage: { codex: { ...held.usage.codex, ...credits } } };
    }
    if (held) yield held;
  });
}

// The image owns the policy code, outside the agent's writable home.
const POLICY_CLI = '/app/src/policy-cli.ts';

export function verdictToCodexJson(verdict: Verdict, event: PolicyEvent): string {
  return JSON.stringify(hookOutput(verdict, event));
}

export function codexRows(rows: Binding[]): Binding[] {
  return rows.filter(row => row.event !== 'PostToolUseFailure');
}

// codexHooksConfig renders the binding table into codex's hooks.json: ONE
// command per event, which loops the rows itself. One command per ROW would
// spawn a node process per row per tool call.
//
// The schema is Claude Code's, minus a version key — measured against codex-cli
// 0.147.0, which rejects any other top-level field. No matcher is emitted: the
// rows carry their own, and policy.ts applies them.
export function codexHooksConfig(rows: Binding[], turnID: string): unknown {
  const events = [...new Set(codexRows(rows).map((b) => b.event))];
  const hooks: Record<string, unknown[]> = {};
  for (const event of events) {
    hooks[event] = [{ hooks: [{ type: 'command', command: `/usr/local/bin/bun ${POLICY_CLI} ${event} ${turnID}`, timeout: 30 }] }];
  }
  return { description: 'arizuko policy — generated per turn, do not edit', hooks };
}

// writeCodexHooks puts the system layer in place before codex starts. Rewriting
// it every turn is what makes it authoritative: codex reads the file when its
// process starts, so an agent edit changes nothing for the turn it lands in.
export function writeCodexHooks(home: string, turnID: string, env: Record<string, string> = {}): void {
  const dir = codexHomeDir(home, env);
  const file = path.join(dir, 'hooks.json');
  const config = codexHooksConfig(bindings({ home, turnID }), turnID);
  try {
    fs.mkdirSync(dir, { recursive: true });
    fs.writeFileSync(file, JSON.stringify(config, null, 2));
  } catch (err) {
    // THROW, never log-and-continue. An unwritable hooks.json means the turn would
    // run with no guard, no tool log and no steering, and look healthy doing it.
    throw new Error(`cannot write ${file}: ${err} — refusing to run the turn with no policy gates`);
  }
}

// writeLogin gives the TUI the login its sign-in screen needs: with no staged
// auth.json and no gateway, the API key the turn has.
function writeLogin(home: string, env: Record<string, string>) {
  const file = path.join(codexHomeDir(home, env), 'auth.json');
  const key = env.OPENAI_API_KEY || env.CODEX_API_KEY;
  if (!key || modelGateway(env) || fs.existsSync(file)) return;
  fs.mkdirSync(path.dirname(file), { recursive: true });
  fs.writeFileSync(file, JSON.stringify({ OPENAI_API_KEY: key }), { mode: 0o600 });
}

// runed stages no config.toml for an interactive run, so $CODEX_HOME holds no
// MCP server for the terminal UI to start; codex's update prompt is switched off.
function codexTui(turn: Turn, bridge: Bridge) {
  writeCodexHooks(turn.cwd, turn.turnID, turn.env);
  writeLogin(turn.cwd, turn.env);
  return bridge([
    'codex',
    ...(turn.continuity ? ['resume'] : []),
    ...codexFlags(turn),
    '-c', 'check_for_update_on_startup=false',
    ...codexSession(turn),
  ], turn.env);
}

export const codexHarness: Harness = {
  name: 'codex',
  // continuity 'native': the stored thread id resumes verbatim — an id minted by
  // another backend fails as a missing rollout and retries fresh.
  profile: {
    continuity: 'native',
    tools: 'mcp',
    guard: 'load-time',
    steering: 'between-turn',
    // The resident manual lives below the working root and must be rendered.
    manual: 'rendered',
    status: 'streaming',
  },
  run: runCodex,
  tui: codexTui,
};
