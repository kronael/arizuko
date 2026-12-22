// backend.ts — the harness seam (EXTENDING.md § Swapping the agent harness), stated as arizuko's REQUIREMENTS of
// an occupant rather than one SDK's options object: Turn in, Frames out, one
// run() per harness, a profile declaring capabilities as data. One file per
// harness (claude.ts, codex.ts, pi.ts). The outer contract stays the process
// boundary: envelope on stdin, tools on routd's MCP socket, submit_turn.

import { spawn, ChildProcess } from 'child_process';
import fs from 'fs';
import os from 'os';
import path from 'path';
import type { Readable } from 'stream';
import type { ModelUsage } from './mcp.js';
import type { McpServerConfig } from './mcp-servers.js';
import { providerFailure as classifyProviderFailure } from '../../retry/retry.mjs';
import { claudeHarness } from './claude.js';
import { codexHarness } from './codex.js';
import { piHarness } from './pi.js';

// Turn is one arizuko turn, in chassis facts only. Anything a single harness
// needs beyond this is derived inside its own file.
export interface Turn {
  prompt: string; // the envelope, untouched — it IS the contract
  cwd: string; // the group home
  // turnID is arizuko's turn id, chassis-derived per inner-loop turn
  // (messageId:N); the routd/README.md TodoWrite hook keys the live checklist by it.
  turnID: string;
  model?: string; // backend-native id, verbatim
  // effort is the reasoning depth the harness asks for: low|medium|high|xhigh|max.
  // The instance sets it (ARIZUKO_DEFAULT_EFFORT) and claude passes it to the SDK;
  // a harness whose CLI has no effort knob ignores it rather than failing.
  effort?: string;
  continuity?: string; // opaque token from the last turn; undefined = fresh
  systemPrompt?: string; // rendered text; absent = the harness's own default
  // tools is the assembled MCP server map (the single declaration). claude renders
  // it into SDK options; codex and pi render their native configuration.
  tools?: Record<string, McpServerConfig>;
  env: Record<string, string>;
  // signal is the platform winding the turn down. The chassis keeps consuming frames.
  signal?: AbortSignal;
  // deadline is when the process must have reported, in epoch ms. One value for
  // every run in the guest: the chassis computes it once, each harness aborts
  // gracefully at it (timeoutFrame), never at its own start + the full timeout.
  deadline: number;
  checkpointAt?: number;
}

export interface ProviderFailure {
  reason: 'spend_limit' | 'rate_limit' | 'authentication' | 'outage';
  reset_at?: string;
}

// addUsage sums two reports of one model: tokens, cost and credits spent add,
// and the account state is the later report's.
export function addUsage(a: ModelUsage | undefined, b: ModelUsage): ModelUsage {
  if (!a) return b;
  const sum = {
    ...a,
    ...b,
    input: a.input + b.input,
    output: a.output + b.output,
    cache_read: a.cache_read + b.cache_read,
    cache_write: a.cache_write + b.cache_write,
    cost_cents: a.cost_cents + b.cost_cents,
  };
  if (a.credits_spent != null && b.credits_spent != null) sum.credits_spent = a.credits_spent + b.credits_spent;
  return sum;
}

export function isBudgetRefusal(code: string, message: string): boolean {
  return code === 'budget_exceeded' || /^(?:\d{3}\s+)?(Budget has been exceeded!|ExceededBudget:)|"type":\s*"budget_exceeded"/.test(message);
}

export function providerFailure(status: number, code: string, message: string,
  reset?: unknown): ProviderFailure | undefined {
  let reason: ProviderFailure['reason'];
  if (isBudgetRefusal(code, message))
    return undefined;
  if (['spend_limit_reached', 'insufficient_quota', 'billing_hard_limit_reached'].includes(code) ||
      /^(Monthly spend limit reached|You've hit your individual spend limit)[.!]?$/.test(message))
    reason = 'spend_limit';
  else if (status === 429 || code === 'rate_limit_exceeded')
    reason = 'rate_limit';
  else if (status === 401 || code === 'authentication_error' || code === 'invalid_api_key')
    reason = 'authentication';
  else if (status >= 500 && status <= 599 || code === 'overloaded_error')
    reason = 'outage';
  else
    return undefined;
  const millis = typeof reset === 'number' ? reset * 1000 :
    typeof reset === 'string' ? Date.parse(reset) : NaN;
  return { reason, ...(Number.isFinite(millis) ? { reset_at: new Date(millis).toISOString() } : {}) };
}

export function isProviderFailurePermanent(failure: ProviderFailure, now = Date.now()) {
  return classifyProviderFailure(failure.reason, Date.parse(failure.reset_at ?? ''), now).kind === 'permanent';
}

// Frame is one normalized harness output. Nothing downstream parses a harness
// payload — the <status> bug lived exactly there.
export type Frame =
  // continuity: token is OPAQUE — the chassis hands it to the next run() and never
  // interprets it. sessionId is carried separately because the platform is NOT
  // opaque about it: topic fork copies the transcript file named by it (the L54
  // class), so a packed token in that field would fork every topic blind.
  | { kind: 'continuity'; token: string; sessionId: string }
  // status: interim assistant text. ONE extraction site for every harness.
  | { kind: 'status'; text: string }
  | {
      kind: 'result';
      ok: boolean;
      text?: string;
      usage?: Record<string, ModelUsage>;
      // retryFresh: the resume target was unusable. Never delivered as a reply; the
      // chassis retries the turn with no continuity.
      retryFresh?: boolean;
      // timedOut marks the graceful query-timeout summary, not a normal
      // completion. routd logs a WARN.
      timedOut?: boolean;
      // Only an explicit true forbids another execution after failure; an unmarked
      // failure is retried within the turn budget.
      terminal?: boolean;
      providerFailure?: ProviderFailure;
      refused?: 'safety' | 'budget';
    };

// ResultFrame is the terminal variant — what a reducer's finish() synthesizes
// and the chassis delivers.
export type ResultFrame = Extract<Frame, { kind: 'result' }>;

// HarnessProfile declares how an occupant meets each requirement, as a value —
// never a flag name. A capability that disappears becomes a named value change
// instead of a feature quietly not happening.
export interface HarnessProfile {
  continuity: 'native' | 'none'; // can a turn resume the last one
  tools: 'mcp' | 'none'; // how arizuko verbs arrive
  guard: 'write-time' | 'load-time' | 'none';
  steering: 'mid-turn' | 'between-turn';
  status: 'streaming' | 'terminal-only';
  // How the resident manual (~/.claude/CLAUDE.md, seeded from ant/CLAUDE.md)
  // reaches the model: 'native' when the harness reads that file itself,
  // 'rendered' when the chassis must put it in the system prompt. One file,
  // one reader per harness — never a per-harness copy (BUGS L130).
  manual: 'native' | 'rendered';
}

// withPromptFile runs fn with the system prompt in a private file for the length
// of the call. One argv element holds at most 128 KiB and a prompt can be a MiB.
export async function withPromptFile<T>(text: string | undefined, fn: (file: string | undefined) => Promise<T>) {
  if (!text) return fn(undefined);
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ant-prompt-'));
  try {
    const file = path.join(dir, 'system.md');
    fs.writeFileSync(file, text, { mode: 0o600 });
    return await fn(file);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
}

// Bridge runs a terminal UI's argv and resolves with its exit code.
export type Bridge = (argv: string[], env: Record<string, string>) => Promise<number>;

// Harness is the seam: one occupant. run() is one turn — it unpacks the
// continuity token, drives its process, and yields frames.
//
// There is no `steer` argument: a closure cannot cross into codex's hook
// subprocess, so the queue is a spool directory (spool.ts) and the `steering`
// policy row reaches it on every harness.
export interface Harness {
  name: string;
  profile: HarnessProfile;
  run(turn: Turn): AsyncIterable<Frame>;
  // tui readies the harness for its terminal UI — first-run files, and the env
  // translated for the model gateway as a turn does — then runs the UI's argv
  // and env through bridge, resumed on turn.continuity, and returns its exit
  // code. It adds no MCP server.
  tui(turn: Turn, bridge: Bridge): Promise<number>;
}

// timeoutFrame is the one reply a timed-out turn still delivers.
export function timeoutFrame(): ResultFrame {
  return {
    kind: 'result',
    ok: true,
    timedOut: true,
  };
}

// selectHarness maps ARIZUKO_BACKEND to an occupant. An unknown value throws so
// a misconfigured spawn fails loudly instead of running the wrong harness.
export function selectHarness(name: string | undefined): Harness {
  switch (name || 'claude') {
    case 'claude': return claudeHarness;
    case 'codex': return codexHarness;
    case 'pi': return piHarness;
    default:
      throw new Error(`unknown ARIZUKO_BACKEND ${JSON.stringify(name)} (claude|codex|pi)`);
  }
}

export class HarnessConfigError extends Error {}

export function parseHarness(env: Record<string, string>): { backend?: string; model?: string; effort?: string } {
  if (env.ARIZUKO_HARNESS === undefined) return {
    backend: env.ARIZUKO_BACKEND || undefined,
    model: env.ARIZUKO_MODEL || undefined,
    effort: env.ARIZUKO_EFFORT || undefined,
  };
  let value: unknown;
  try { value = JSON.parse(env.ARIZUKO_HARNESS); } catch { throw new HarnessConfigError('invalid harness JSON'); }
  if (!value || typeof value !== 'object' || Array.isArray(value)) throw new HarnessConfigError('harness must be an object');
  const doc = value as Record<string, unknown>;
  if (Object.keys(doc).some(key => !['backend', 'model', 'effort'].includes(key))) throw new HarnessConfigError('unknown harness field');
  for (const key of ['backend', 'model', 'effort']) {
    if ((key === 'backend' || key in doc) && (typeof doc[key] !== 'string' || !(doc[key] as string).trim())) throw new HarnessConfigError(`invalid harness ${key}`);
  }
  const backend = doc.backend as string;
  if (!['claude', 'codex', 'pi'].includes(backend)) throw new HarnessConfigError(`unknown harness backend ${backend}`);
  const levels = backend === 'codex' ? ['minimal', 'low', 'medium', 'high', 'xhigh'] : ['low', 'medium', 'high', 'xhigh', 'max'];
  if (doc.effort !== undefined && !levels.includes(doc.effort as string)) throw new HarnessConfigError('invalid harness effort');
  return { backend, model: doc.model as string | undefined, effort: doc.effort as string | undefined };
}

// jsonLines yields one parsed JSON object per stdout line. Unparseable lines are
// skipped (banners, partial flushes).
export async function* jsonLines(stream: Readable): AsyncGenerator<Record<string, unknown>> {
  let buf = '';
  stream.setEncoding('utf8');
  for await (const chunk of stream) {
    buf += chunk;
    let nl: number;
    while ((nl = buf.indexOf('\n')) >= 0) {
      const line = buf.slice(0, nl).trim();
      buf = buf.slice(nl + 1);
      if (!line) continue;
      try {
        yield JSON.parse(line) as Record<string, unknown>;
      } catch { /* not JSON — skip */ }
    }
  }
  const tail = buf.trim();
  if (tail) {
    try {
      yield JSON.parse(tail) as Record<string, unknown>;
    } catch { /* not JSON — skip */ }
  }
}

// CliReducer is the pure half of a subprocess harness: JSONL in, frames out, one
// synthesized terminal at process exit when the stream never produced one —
// exactly one result per turn, never silence.
export interface CliReducer {
  push(obj: Record<string, unknown>): Frame[];
  finish(exitCode: number | null, stderrTail: string): ResultFrame | null;
  readonly done: boolean;
}

// driveCli owns the process plumbing every subprocess harness shares: spawn,
// stderr tail, query timeout, abort signal, SIGKILL on the way out. The reducers
// stay per-harness because the stream shapes differ.
export async function* driveCli(
  command: string,
  args: string[],
  opts: { cwd: string; env: Record<string, string>; stdin?: string; signal?: AbortSignal; deadline: number },
  reducer: CliReducer,
  log: (msg: string) => void,
): AsyncGenerator<Frame> {
  const child: ChildProcess = spawn(command, args, {
    env: opts.env,
    cwd: opts.cwd,
    detached: true,
    stdio: [opts.stdin === undefined ? 'ignore' : 'pipe', 'pipe', 'pipe'],
  });
  let stderrTail = '';
  child.stderr?.setEncoding('utf8');
  child.stderr?.on('data', (chunk: string) => {
    stderrTail = (stderrTail + chunk).slice(-2000);
  });
  // A spawn failure (the CLI missing from the image) emits 'error', which is an
  // uncaught-exception crash without a listener. Fold it into the stderr tail and
  // resolve the exit wait, since 'close' is not guaranteed after 'error'.
  const exited = new Promise<number | null>((resolve) => {
    child.once('close', (code) => resolve(code));
    child.once('error', (err) => {
      stderrTail = (stderrTail + `\n${command}: ${err.message}`).slice(-2000);
      resolve(child.exitCode);
    });
  });
  if (opts.stdin !== undefined) {
    // A child that exits before draining a large prompt EPIPEs the write.
    child.stdin?.on('error', (err) => {
      stderrTail = (stderrTail + `\nstdin: ${err.message}`).slice(-2000);
    });
    child.stdin?.end(opts.stdin);
  }

  const signalGroup = (signal: NodeJS.Signals) => {
    if (!child.pid) return;
    try {
      process.kill(-child.pid, signal);
    } catch (err) {
      if (!(err instanceof Error && 'code' in err && err.code === 'ESRCH')) throw err;
    }
  };
  let timedOut = false;
  const timer = Number.isFinite(opts.deadline) ? setTimeout(() => {
    log(`process deadline reached, killing ${command}`);
    timedOut = true;
    signalGroup('SIGKILL');
  }, Math.max(0, opts.deadline - Date.now())) : undefined;
  const onAbort = () => signalGroup('SIGTERM');
  opts.signal?.addEventListener('abort', onAbort, { once: true });
  if (opts.signal?.aborted) onAbort();

  try {
    try {
      for await (const obj of jsonLines(child.stdout!)) {
        for (const f of reducer.push(obj)) yield f;
        if (reducer.done) break;
      }
    } catch (err) {
      // A failed spawn closes stdout mid-iteration (bun raises
      // ERR_STREAM_PREMATURE_CLOSE). The terminal still comes from finish().
      const msg = err instanceof Error ? err.message : String(err);
      stderrTail = (stderrTail + `\nstdout: ${msg}`).slice(-2000);
    }
    const exitCode = child.exitCode !== null ? child.exitCode : await exited;
    if (timedOut && !reducer.done) {
      yield timeoutFrame();
    } else {
      const tail = reducer.finish(exitCode, stderrTail);
      if (tail) yield tail;
    }
  } finally {
    clearTimeout(timer);
    opts.signal?.removeEventListener('abort', onAbort);
    signalGroup('SIGKILL');
  }
}
