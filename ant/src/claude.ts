// claude.ts — the claude harness (EXTENDING.md § Swapping the agent harness), and the default occupant. Drives
// Claude Code via the agent SDK's query(): model calls, tool execution, retries
// and session state all live in the harness; this module spawns it and
// normalizes its message stream into frames.

import fs from 'fs';
import os from 'os';
import path from 'path';
import {
  query,
  EffortLevel,
  HookCallback,
  Options,
  PreCompactHookInput,
} from '@anthropic-ai/claude-agent-sdk';
import { Binding, PolicyEvent, ToolEvent, bindings, hookOutput, renderSteering, runRow } from './policy.js';
import { STEER_SPOOL, drainLines } from './spool.js';
import type { ModelUsage } from './mcp.js';
import { timeoutFrame, providerFailure, isBudgetRefusal, isProviderFailurePermanent, withPromptFile, type ProviderFailure } from './backend.js';
import { httpFailure } from '../../retry/retry.mjs';
import type { Bridge, Frame, Harness, Turn } from './backend.js';
import { modelGateway } from './gateway.js';
import { AGENTS } from './agents.js';
import { claudeConfigDir } from './harness-paths.js';

const HOME = '/home/node';

// A resumable Claude Code session id is a UUID. arizuko's lineage placeholders
// (sess-<nano>, fork hex) are not, and `claude --resume` rejects them.
const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

// The continuity token is claude's own pack: a bare session UUID, or
// sessionId#resumeAt intra-run so the next inner-loop turn resumes at the last
// assistant message. '#' never appears in a UUID. The chassis never parses this.
export function packContinuity(sessionId: string, resumeAt?: string): string {
  return resumeAt ? `${sessionId}#${resumeAt}` : sessionId;
}

export function unpackContinuity(
  token: string | undefined,
): { sessionId?: string; resumeAt?: string } {
  if (!token) return {};
  const hash = token.indexOf('#');
  if (hash < 0) return { sessionId: token };
  return { sessionId: token.slice(0, hash), resumeAt: token.slice(hash + 1) };
}

// transcriptPath is the on-disk SDK transcript for a Claude session id. Every
// container mounts the group home at $HOME=/home/node, so Claude Code slugifies
// the projects dir to a fixed "-home-node" (matches runner.go CopySession).
export function transcriptPath(sessionId: string, dir = claudeConfigDir(HOME, process.env)): string {
  return path.join(dir, 'projects', '-home-node', `${sessionId}.jsonl`);
}

// resolveResumeSession maps a stored session id to the SDK's session options:
// `resume` when its transcript is on disk, else `sessionId`, so the fresh
// session is created under the id routd already persisted and a turn killed
// before submit_turn still leaves its transcript where the next turn resumes
// it. A non-UUID arizuko placeholder gets neither and the SDK picks its own id.
// Resuming an absent transcript returns "No conversation found" →
// error_during_execution and silent context loss.
export function resolveResumeSession(
  sessionId: string | undefined,
  hasTranscript: (id: string) => boolean,
): { resume?: string; sessionId?: string } {
  if (!sessionId) return {};
  if (!UUID_RE.test(sessionId)) {
    log(`session id ${sessionId} is not a resumable UUID (arizuko placeholder) — starting fresh`);
    return {};
  }
  if (!hasTranscript(sessionId)) {
    log(`session id ${sessionId} has no transcript on disk (pruned or never persisted) — starting fresh under it`);
    return { sessionId };
  }
  return { resume: sessionId };
}

// isRateLimitRejected reports whether an SDKRateLimitEvent means the turn is
// actually throttled (status 'rejected'), vs an informational usage update.
// rate_limit was the top failure signal (195/2d) and most of that volume is
// informational; only 'rejected' means the user's turn went silent.
export function isRateLimitRejected(raw: Record<string, unknown>): boolean {
  const info = raw.rate_limit_info as { status?: string } | undefined;
  return info?.status === 'rejected';
}

const MAX_QUEUE = 100;
const STEER_POLL_MS = 500;
// Standard-context Opus is the platform default — subscription-covered, never
// the 1M-context beta, which needs usage credits the subscription excludes.
// Leaving model undefined lets the SDK pick a 1M-context model → "Usage credits
// required for 1M context" on every turn.
const DEFAULT_MODEL = 'claude-opus-5';

interface SDKUserMessage {
  type: 'user';
  message: { role: 'user'; content: string };
  parent_tool_use_id: null;
  session_id: string;
}

function log(message: string): void {
  console.error(`[ant] ${message}`);
}

// MessageStream is the async-iterable prompt source the SDK consumes. Steering
// pushes new user turns; end() closes the turn.
class MessageStream {
  private queue: SDKUserMessage[] = [];
  private waiting: (() => void) | null = null;
  private done = false;

  push(text: string): void {
    if (this.queue.length >= MAX_QUEUE) {
      log(`MessageStream queue full (${this.queue.length}); dropping message`);
      return;
    }
    this.queue.push({
      type: 'user',
      message: { role: 'user', content: text },
      parent_tool_use_id: null,
      session_id: '',
    });
    this.waiting?.();
  }

  // A push after end() is lost: the iterator has returned.
  get ended(): boolean {
    return this.done;
  }

  end(): void {
    this.done = true;
    this.waiting?.();
  }

  async *[Symbol.asyncIterator](): AsyncGenerator<SDKUserMessage> {
    while (true) {
      while (this.queue.length > 0) {
        yield this.queue.shift()!;
      }
      if (this.done) return;
      await new Promise<void>(r => { this.waiting = r; });
      this.waiting = null;
    }
  }
}

interface ParsedMessage {
  role: 'user' | 'assistant';
  content: string;
}

function parseTranscript(content: string): ParsedMessage[] {
  const messages: ParsedMessage[] = [];
  for (const line of content.split('\n')) {
    if (!line.trim()) continue;
    try {
      const entry = JSON.parse(line);
      const c = entry.message?.content;
      if (!c) continue;
      if (entry.type === 'user') {
        const text = typeof c === 'string' ? c : c.map((p: { text?: string }) => p.text || '').join('');
        if (text) messages.push({ role: 'user', content: text });
      } else if (entry.type === 'assistant') {
        const text = c.filter((p: { type: string }) => p.type === 'text').map((p: { text: string }) => p.text).join('');
        if (text) messages.push({ role: 'assistant', content: text });
      }
    } catch { /* skip malformed line */ }
  }
  return messages;
}

function formatTranscriptMarkdown(messages: ParsedMessage[], title?: string | null, assistantName?: string): string {
  const when = new Date().toLocaleString('en-US', {
    month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit', hour12: true,
  });
  const body = messages.map(m => {
    const sender = m.role === 'user' ? 'User' : (assistantName || 'Assistant');
    const content = m.content.length > 2000 ? m.content.slice(0, 2000) + '...' : m.content;
    return `**${sender}**: ${content}\n`;
  }).join('\n');
  return `# ${title || 'Conversation'}\n\nArchived: ${when}\n\n---\n\n${body}`;
}

interface SessionEntry {
  sessionId: string;
  summary: string;
}

function getSessionSummary(sessionId: string, transcriptPath: string): string | null {
  const indexPath = path.join(path.dirname(transcriptPath), 'sessions-index.json');
  try {
    const index = JSON.parse(fs.readFileSync(indexPath, 'utf-8')) as { entries: SessionEntry[] };
    return index.entries.find(e => e.sessionId === sessionId)?.summary ?? null;
  } catch {
    return null;
  }
}

// assistantNameFromSettings reads the name the PreCompact archival hook signs
// transcripts with. seedSettings writes it into the settings env block, which is
// NOT real container env, so process.env never carries it.
function assistantNameFromSettings(dir: string): string | undefined {
  try {
    const s = JSON.parse(fs.readFileSync(`${dir}/settings.json`, 'utf-8'));
    const name = s?.env?.ARIZUKO_ASSISTANT_NAME;
    return typeof name === 'string' && name !== '' ? name : undefined;
  } catch {
    return undefined;
  }
}

// claudeOptions are the options a turn and the terminal UI share; the turn
// passes them to the SDK, the TUI as flags. Absent effort means the CLI's own
// default. The agents are the subagent types ant/skills dispatch to; without
// them the dispatch silently runs at this turn's own model and effort (BUGS L77).
function claudeOptions(turn: Turn) {
  const dirs = extraDirs(turn.env);
  return {
    model: turn.model || DEFAULT_MODEL,
    effort: turn.effort as EffortLevel | undefined,
    systemPrompt: turn.systemPrompt,
    additionalDirectories: dirs.length > 0 ? dirs : undefined,
    agents: AGENTS,
  };
}

// claudeEnv is claude's translation of the gateway pair (gateway.ts): the SDK
// subprocess reads ANTHROPIC_BASE_URL and sends ANTHROPIC_AUTH_TOKEN as its
// bearer. Measured 2026-09-04 against a local sink: with no real credential
// set and ANTHROPIC_AUTH_TOKEN=virtual-key-abc123, the request carried
// exactly `Authorization: Bearer virtual-key-abc123`. No gateway returns the
// same object, so the SDK sees the env it sees today.
export function claudeEnv(env: Record<string, string>): Record<string, string> {
  const gw = modelGateway(env);
  if (!gw) return env;
  const out: Record<string, string> = { ...env, ANTHROPIC_BASE_URL: gw.url };
  if (gw.key) out.ANTHROPIC_AUTH_TOKEN = gw.key;
  return out;
}

// sessionEnv is the environment of the Claude Code process of one turn.
// Claude Code leaves TaskCreate, TaskUpdate, TaskList and TaskGet out of a
// session whose model is outside its own list unless the session opts in.
export function sessionEnv(env: Record<string, string>): Record<string, string> {
  return {
    ...claudeEnv(env),
    CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS: '1',
    CLAUDE_CODE_ENABLE_TODO_TOOLS: '1',
  };
}

// extraDirs lists the additional context directories for one turn: the shared
// read-only tree (skipped on an elevated /root turn) and every operator mount
// under /mnt.
function extraDirs(env: Record<string, string>): string[] {
  const dirs: string[] = [];
  // 4/R: root is an operator /root elevation, NOT a folder shape — a top-level
  // world has no slash but is NOT root. Read the marker, never derive it.
  const isRoot = env.ARIZUKO_IS_ROOT === '1';
  if (!isRoot && fs.existsSync('/var/lib/share')) dirs.push('/var/lib/share');
  try {
    for (const e of fs.readdirSync('/mnt')) {
      const p = path.join('/mnt', e);
      if (fs.statSync(p).isDirectory()) dirs.push(p);
    }
  } catch { /* /mnt absent */ }
  return dirs;
}

export function createPreCompactHook(assistantName?: string): HookCallback {
  return async (input, _toolUseId, _context) => {
    const { transcript_path: transcriptPath, session_id: sessionId } = input as PreCompactHookInput;
    try {
      const messages = parseTranscript(fs.readFileSync(transcriptPath, 'utf-8'));
      if (messages.length === 0) {
        log('No messages to archive');
      } else {
        const summary = getSessionSummary(sessionId, transcriptPath);
        const slug = summary
          ? summary.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 50)
          : `conversation-${new Date().toTimeString().slice(0, 5).replace(':', '')}`;
        const dir = `${HOME}/conversations`;
        fs.mkdirSync(dir, { recursive: true });
        const fp = path.join(dir, `${new Date().toISOString().split('T')[0]}-${slug}.md`);
        fs.writeFileSync(fp, formatTranscriptMarkdown(messages, summary, assistantName));
        log(`Archived conversation to ${fp}`);
      }
    } catch (err) {
      log(`Failed to archive transcript: ${err instanceof Error ? err.message : String(err)}`);
    }

    return {
      systemMessage:
        'Context is about to be compacted. Invoke /diary before continuing.\n\n' +
        'Preserve references to these in the summary:\n' +
        '- PERSONA.md (your identity and persona)\n' +
        '- CLAUDE.md (project instructions)\n' +
        '- diary/ entries (recent decisions and progress)\n' +
        '- facts/ (researched knowledge)\n' +
        '- users/ (user profiles and preferences)\n' +
        '- Any open tasks, pending work, or unresolved questions',
    };
  };
}

// claudeHooks is the claude RENDERER (EXTENDING.md § Swapping the agent harness): it turns policy.ts's binding
// table into the SDK's hooks object. claude honours every verdict, so no row
// is refused here.
export function claudeHooks(rows: Binding[]): Record<PolicyEvent, Array<{ matcher?: string; hooks: HookCallback[] }>> {
  const forEvent = (event: PolicyEvent) =>
    rows
      .filter((b) => b.event === event)
      .map((b) => ({ ...(b.matcher ? { matcher: b.matcher } : {}), hooks: [asHookCallback(b)] }));
  return { PreToolUse: forEvent('PreToolUse'), PostToolUse: forEvent('PostToolUse'), PostToolUseFailure: forEvent('PostToolUseFailure'), Stop: forEvent('Stop') };
}

function asHookCallback(b: Binding): HookCallback {
  return async (input, _toolUseId, _context) => {
    const verdict = await runRow(b, input as unknown as ToolEvent);
    if (verdict.kind === 'inject') log(`policy ${b.id}: injecting context after a tool call`);
    return hookOutput(verdict, b.event);
  };
}

type SdkModelUsage = Record<string, {
  inputTokens?: number;
  outputTokens?: number;
  cacheReadInputTokens?: number;
  cacheCreationInputTokens?: number;
  costUSD?: number;
}>;

// savedUsage reads the per-model totals a session transcript saved last, in its
// `cost-state` entry. The SDK's result modelUsage on a resumed session
// continues from these totals, so they are what a turn's own usage is measured
// from. undefined when the transcript or the entry is absent.
export function savedUsage(transcript: string): SdkModelUsage | undefined {
  let lines: string[];
  try {
    lines = fs.readFileSync(transcript, 'utf-8').split('\n');
  } catch {
    return undefined;
  }
  for (let i = lines.length - 1; i >= 0; i--) {
    if (!lines[i].includes('"cost-state"')) continue;
    const entry = JSON.parse(lines[i]) as { type?: string; modelUsage?: SdkModelUsage };
    if (entry.type === 'cost-state') return entry.modelUsage;
  }
  return undefined;
}

// extractModelUsage converts the SDK's modelUsage record to the snake_case
// shape routd expects, less the totals the session started from. costUSD →
// cost_cents via × 100 + round, on the difference. A model the turn did not
// call carries no entry.
function extractModelUsage(modelUsage: unknown, prior: SdkModelUsage = {}): Record<string, ModelUsage> | undefined {
  if (!modelUsage || typeof modelUsage !== 'object') return undefined;
  const out: Record<string, ModelUsage> = {};
  const less = (a?: number, b?: number) => Math.max(0, (a ?? 0) - (b ?? 0));
  for (const [model, u] of Object.entries(modelUsage as SdkModelUsage)) {
    const p = prior[model] ?? {};
    const usage = {
      input: less(u.inputTokens, p.inputTokens),
      output: less(u.outputTokens, p.outputTokens),
      cache_read: less(u.cacheReadInputTokens, p.cacheReadInputTokens),
      cache_write: less(u.cacheCreationInputTokens, p.cacheCreationInputTokens),
      cost_cents: Math.round(less(u.costUSD, p.costUSD) * 100),
    };
    if (Object.values(usage).some((n) => n > 0)) out[model] = usage;
  }
  return Object.keys(out).length > 0 ? out : undefined;
}

// claudeResultStatus decides whether a harness result is an answer or a
// failure. `isError` is the SDK's own verdict and it is the one that matters:
// a model API failure arrives as subtype 'success' with is_error true and the
// error line as the result, so reading the subtype alone delivered
// "API Error: 400 …" to the user as the agent's reply (BUGS L175).
export function claudeResultStatus(
  subtype: string | undefined,
  result: string | undefined,
  isError?: boolean,
): 'success' | 'error' {
  if (isError) return 'error';
  if (subtype !== 'success') return 'error';
  return result?.trim() === 'Not logged in · Please run /login' ? 'error' : 'success';
}

// assistantText flattens an SDK assistant message's text parts. This is claude's
// raw shape — reading it anywhere outside this file was the <status> bug.
function assistantText(raw: Record<string, unknown>): string {
  const content = (raw as { message?: { content?: unknown } }).message?.content;
  if (!Array.isArray(content)) return '';
  return content
    .filter((p: { type?: string }) => p.type === 'text')
    .map((p: { text?: string }) => p.text || '')
    .join('');
}

// ClaudeTurn reduces the SDK message stream to frames. Pure — the surrounding
// path runs inside query(), which needs real credentials (BUGS F6.3).
export class ClaudeTurn {
  // sessionId is captured from system/init so continuity frames and the
  // max-turns summary subquery can name the session.
  sessionId: string | undefined;

  // rejected records that the account was refused during this turn, not merely
  // throttled. A refusal outlives a retry — sloth's seven-day cap reset eleven
  // hours out — so a result that errors after one is terminal (BUGS L175).
  private rejected: ProviderFailure | undefined;
  private refused: 'safety' | undefined;

  // prior is the per-model total the resumed session saved before this turn.
  constructor(private readonly prior?: SdkModelUsage) {}

  push(message: unknown): Frame[] {
    const m = message as { type?: string; subtype?: string; session_id?: string };
    const raw = message as Record<string, unknown>;

    if (m.type === 'system' && m.subtype === 'init') {
      this.sessionId = m.session_id;
      if (!this.sessionId) return [];
      return [{ kind: 'continuity', token: this.sessionId, sessionId: this.sessionId }];
    }
    if (m.type === 'assistant') {
      this.refused = (raw as { message?: { stop_reason?: string } }).message?.stop_reason === 'refusal' ? 'safety' : undefined;
      const frames: Frame[] = [];
      // Each assistant message advances the resume point: the packed token lets the
      // next inner-loop turn resume AT this message instead of after trailing tool
      // noise.
      const uuid = (raw as { uuid?: string }).uuid;
      if (uuid && this.sessionId) {
        frames.push({
          kind: 'continuity',
          token: packContinuity(this.sessionId, uuid),
          sessionId: this.sessionId,
        });
      }
      const text = assistantText(raw);
      if (text && !raw.parent_tool_use_id) frames.push({ kind: 'status', text });
      return frames;
    }
    if (m.type === 'rate_limit_event') {
      if (!isRateLimitRejected(raw)) return [];
      const info = raw.rate_limit_info as { resetsAt?: unknown };
      this.rejected = providerFailure(429, '', '', info.resetsAt);
      return [];
    }
    if (m.type === 'result') {
      const diagnostics = Array.isArray(raw.errors)
        ? raw.errors.filter((value): value is string => typeof value === 'string' && !!value.trim()) : [];
      const text = diagnostics.length ? diagnostics.join('\n') :
        typeof raw.result === 'string' ? raw.result : undefined;
      const isError = (raw as { is_error?: boolean }).is_error === true;
      const status = claudeResultStatus(m.subtype, text, isError);
      const single = diagnostics.length <= 1;
      const api = status === 'error' && single ? claudeAPIError(text) : undefined;
      if (api?.budget) return [{ kind: 'result', ok: false, text, refused: 'budget' }];
      const apiTerminal = api && httpFailure(api.status, '', undefined, Date.now()).kind === 'permanent';
      let failure = api?.failure;
      if (status === 'error' && single && !failure && !apiTerminal) {
        failure = this.rejected;
        if (failure && /^(Monthly spend limit reached|You've hit your individual spend limit)[.!]?$/.test(text?.trim() ?? ''))
          failure = { ...failure, reason: 'spend_limit' };
      }
      const missing = single && !api && !failure && m.subtype === 'error_during_execution' &&
        /^No (?:conversation found with session ID|message found with message\.uuid of): [0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(text ?? '');
      const terminal = failure ? isProviderFailurePermanent(failure) : apiTerminal;
      return [{
        kind: 'result',
        ok: status === 'success',
        text,
        usage: extractModelUsage((raw as { modelUsage?: unknown }).modelUsage, this.prior),
        retryFresh: missing || undefined,
        terminal,
        providerFailure: failure,
        refused: this.refused || undefined,
      }];
    }
    return [];
  }
}

export function claudeAPIError(text: string | undefined) {
  const match = /^API Error:\s*(\d{3})\b(?:\s+(.*))?$/s.exec((text ?? '').trim());
  if (!match) return undefined;
  const status = Number(match[1]);
  let failure: ProviderFailure | undefined;
  let budget = false;
  try {
    const body = JSON.parse(match[2] ?? '') as {
      error?: { type?: string; code?: string; message?: string }; reset_at?: unknown;
    };
    if (body.error && typeof body.error.message === 'string') {
      budget = isBudgetRefusal(body.error.type ?? '', body.error.message);
      failure = providerFailure(status, body.error.code ?? body.error.type ?? '', body.error.message, body.reset_at);
    }
  } catch { /* status remains available */ }
  return { status, failure, budget };
}

type BackgroundTask = { task_id: string; task_type: string; description: string; ambient?: boolean };

// renderLeftover is the one notice a session gets when it ends with background
// tasks still running: the agent can still wait for them or stop them.
function renderLeftover(tasks: BackgroundTask[]): string {
  return [
    '<background-tasks>',
    'You ended the turn, but these background tasks still run:',
    ...tasks.map((t) => `- ${t.task_id} (${t.task_type}): ${t.description}`),
    'When this turn ends, the session ends and these tasks stop. You get no notification and no output from them after that.',
    'To keep a result, wait for the task in this turn: run a foreground Bash command that returns when the task is done, then read its output file with Read.',
    'To stop a task, call TaskStop with its task_id (load it with ToolSearch, select:TaskStop).',
    'You get this notice once. If you end the turn again while a task runs, the session ends and the task stops.',
    '</background-tasks>',
  ].join('\n');
}

// SessionEnd decides when the prompt stream may close. The session is over when
// Claude Code has sent a result AND reported `idle`, in either order: it reports
// idle only once no background Agent runs and no notification waits, so a
// task-notification that arrives after the first result is still handled with
// working tools. A background shell or Monitor does not hold idle, so the
// running set comes from the last `background_tasks_changed`; leftover() hands
// it out once, for the notice. prompted() marks a new prompt in flight and
// clears both facts.
// A CLI that sent no state event before a result is not reporting, so that
// result ends the session.
export class SessionEnd {
  private resulted = false;
  private idle = false;
  private reporting = false;
  private tasks: BackgroundTask[] = [];
  private noticed = false;

  get sawState(): boolean {
    return this.reporting;
  }

  // waiting: a result is in, Claude Code is not idle, so a background task
  // still runs and only a prompt can reach the model.
  get waiting(): boolean {
    return this.reporting && this.resulted && !this.idle;
  }

  prompted(): void {
    this.resulted = false;
    this.idle = false;
  }

  // leftover: the running non-ambient tasks the first time it is asked while
  // any run, then none.
  leftover(): BackgroundTask[] {
    if (this.noticed || this.tasks.length === 0) return [];
    this.noticed = true;
    return this.tasks;
  }

  push(message: unknown): boolean {
    const m = message as { type?: string; subtype?: string; state?: string; tasks?: BackgroundTask[] };
    if (m.type === 'system' && m.subtype === 'background_tasks_changed') {
      this.tasks = (m.tasks ?? []).filter((t) => !t.ambient);
    } else if (m.type === 'system' && m.subtype === 'session_state_changed') {
      this.reporting = true;
      this.idle = m.state === 'idle';
    } else if (m.type === 'result') {
      this.resulted = true;
      if (!this.reporting) return true;
    }
    return this.reporting && this.resulted && this.idle;
  }
}

type QueryFn = (params: {
  prompt: AsyncIterable<SDKUserMessage>;
  options: Options;
}) => AsyncIterable<unknown>;

// runClaude is one run: unpack the continuity token, drive the query, reduce
// the SDK stream to frames. The prompt stream stays open until SessionEnd says
// the session is over, and result frames are held so the chassis sees exactly
// one, the last: submit_turn runs once, at the real end. A session that would
// end with background tasks running first gets the leftover notice as a prompt;
// the next end leaves the loop, which closes the query: the SDK stops the CLI
// and any background shell with it, so no notification turn runs after its
// hooks lost the stream.
export async function* runClaude(turn: Turn, run: QueryFn = query): AsyncGenerator<Frame> {
  const dir = claudeConfigDir(HOME, turn.env);
  const { sessionId, resumeAt } = unpackContinuity(turn.continuity);
  // A lineage placeholder or a pruned transcript starts fresh silently.
  const session = resolveResumeSession(sessionId, (id) => fs.existsSync(transcriptPath(id, dir)));

  const options = claudeOptions(turn);
  const stream = new MessageStream();
  stream.push(turn.prompt);
  const abortController = new AbortController();
  // Set only when the abort came from the process deadline, so the aborted
  // for-await delivers a graceful summary instead of a code-1 silent exit.
  let timedOut = false;
  const timer = Number.isFinite(turn.deadline) ? setTimeout(() => {
    log('Query timeout: process deadline reached, aborting');
    timedOut = true;
    abortController.abort();
    stream.end();
  }, Math.max(0, turn.deadline - Date.now())) : undefined;
  // The platform winding down (close sentinel) ends the prompt stream so the SDK
  // concludes gracefully.
  const onAbort = () => stream.end();
  turn.signal?.addEventListener('abort', onAbort, { once: true });

  const reducer = new ClaudeTurn(session.resume ? savedUsage(transcriptPath(session.resume, dir)) : undefined);
  const end = new SessionEnd();
  let held: Frame | undefined;
  // PostToolUse does not fire while no turn runs, so while the session waits on
  // a task this poll is the only reader that can reach the model. It stops
  // reading once the stream ends; unclaimed lines stay for the next read.
  const steerPoll = setInterval(() => {
    if (!end.waiting || stream.ended) return;
    const lines = drainLines(STEER_SPOOL);
    if (lines.length === 0) return;
    stream.push(renderSteering(lines));
    end.prompted();
  }, STEER_POLL_MS);
  try {
    for await (const message of run({
      prompt: stream,
      options: {
        abortController,
        cwd: turn.cwd,
        ...options,
        resume: session.resume,
        sessionId: session.sessionId,
        // resumeAt travels only inside the packed token, so a fresh start never carries
        // a stale resume point.
        resumeSessionAt: session.resume ? resumeAt : undefined,
        // The chassis renders the text layers; absent means claude's own preset.
        systemPrompt: options.systemPrompt ?? { type: 'preset' as const, preset: 'claude_code' as const },
        // No allowedTools allowlist: under bypassPermissions every tool is available
        // with no prompt (allowedTools is only an auto-approve hint, not a restriction).
        // arizuko gates side effects at routd's MCP socket and the egress proxy.
        // sandbox off for the same reason — the container IS the sandbox.
        sandbox: { enabled: false },
        env: sessionEnv(turn.env),
        permissionMode: 'bypassPermissions',
        allowDangerouslySkipPermissions: true,
        settingSources: ['project', 'user'],
        // strictMcpConfig: mcpServers below is the ONLY server map. Without it the SDK
        // also reads `.mcp.json` from the query cwd — which for a turn IS /home/node, a
        // directory the agent writes. That server would be dialled straight from the
        // SDK, never through ipc.serveConn, so no hold:mcp:<tool> rule could suspend it
        // and no audit row would exist (BUGS J14).
        strictMcpConfig: true,
        mcpServers: turn.tools ?? {},
        // PreCompact is a turn-boundary hook, not a tool policy. Everything tool-scoped
        // comes from policy.ts's one table.
        hooks: {
          PreCompact: [{ hooks: [createPreCompactHook(assistantNameFromSettings(dir))] }],
          ...claudeHooks(bindings({ home: os.homedir(), turnID: turn.turnID, source: 'claude' })),
        },
      },
    })) {
      const m = message as { type?: string; subtype?: string };
      if (m.type === 'system' && m.subtype === 'task_notification') {
        const tn = message as { task_id: string; status: string; summary: string };
        log(`Task notification: task=${tn.task_id} status=${tn.status} summary=${tn.summary}`);
      }
      const maxTurns = m.type === 'result' && m.subtype === 'error_max_turns';
      for (const frame of maxTurns ? [timeoutFrame()] : reducer.push(message)) {
        if (frame.kind === 'result') held = frame;
        else yield frame;
      }
      if (end.push(message)) {
        const tasks = stream.ended ? [] : end.leftover();
        if (tasks.length > 0) {
          log(`Session end with background tasks running (${tasks.map((t) => t.task_id).join(', ')}); sending the leftover notice`);
          stream.push(renderLeftover(tasks));
          end.prompted();
          continue;
        }
        if (!end.sawState) {
          log('ERROR: Claude Code sent no session_state_changed before its first result; ending the session at that result');
        }
        stream.end();
        break;
      }
    }
  } catch (err) {
    // The query-timeout abort surfaces here as a thrown AbortError. Without this
    // catch it propagated out of the runtime → container exit 1 → the user got NO
    // reply. A manual interrupt (no timedOut flag) re-throws; runed's hard kill
    // bounds it. A throw after a result delivers that result, as the chassis
    // does for any harness.
    if (timedOut) {
      log('Query timeout: submitting timed-out outcome');
      held = timeoutFrame();
    } else if (held) {
      log(`Query threw after a result (delivering the result): ${err instanceof Error ? err.message : String(err)}`);
    } else {
      const error = err as { status?: number; error?: { error?: {
        type?: string; message?: string;
      }; reset_at?: unknown }; message?: string };
      const envelope = error.error?.error;
      const api = claudeAPIError(error.message);
      if (api?.budget || envelope && typeof envelope.type === 'string' && typeof envelope.message === 'string' &&
          isBudgetRefusal(envelope.type, envelope.message)) {
        held = { kind: 'result', ok: false, text: error.message, refused: 'budget' };
      } else {
        const status = typeof error.status === 'number' ? error.status : api?.status;
        const failure = envelope && typeof envelope.type === 'string' &&
          typeof envelope.message === 'string'
          ? providerFailure(status ?? 0, envelope.type, envelope.message, error.error?.reset_at)
          : api?.failure;
        if (!failure && !status) throw err;
        const http = httpFailure(status ?? 0, '', err, Date.now());
        const terminal = http.kind === 'canceled' ||
          (failure ? isProviderFailurePermanent(failure) : http.kind === 'permanent');
        held = { kind: 'result', ok: false, terminal,
          text: error.message, providerFailure: failure };
      }
    }
  } finally {
    clearTimeout(timer);
    clearInterval(steerPoll);
    turn.signal?.removeEventListener('abort', onAbort);
    stream.end();
  }
  if (held) yield held;
}

// writeFirstRun answers the screens claude shows on a fresh $CLAUDE_CONFIG_DIR
// (theme, API-key prompt, folder trust, bypass warning) so the TUI opens at its prompt.
function writeFirstRun(env: Record<string, string>) {
  const dir = claudeConfigDir(HOME, env);
  const key = env.ANTHROPIC_API_KEY;
  fs.mkdirSync(dir, { recursive: true });
  fs.writeFileSync(path.join(dir, '.claude.json'), JSON.stringify({
    hasCompletedOnboarding: true,
    bypassPermissionsModeAccepted: true,
    projects: { [HOME]: { hasTrustDialogAccepted: true } },
    ...(key && { customApiKeyResponses: { approved: [key.slice(-20)], rejected: [] } }),
  }), { mode: 0o600 });
}

async function claudeTui(turn: Turn, bridge: Bridge) {
  writeFirstRun(turn.env);
  const session = resolveResumeSession(turn.continuity, (id) => fs.existsSync(transcriptPath(id, claudeConfigDir(HOME, turn.env))));
  const options = claudeOptions(turn);
  const args = ['claude'];
  if (session.resume) args.push('--resume', session.resume);
  if (session.sessionId) args.push('--session-id', session.sessionId);
  args.push('--model', options.model);
  if (options.effort) args.push('--effort', options.effort);
  if (options.additionalDirectories) args.push('--add-dir', ...options.additionalDirectories);
  args.push('--agents', JSON.stringify(options.agents), '--strict-mcp-config');
  return withPromptFile(options.systemPrompt, (file) =>
    bridge(file ? [...args, '--system-prompt-file', file] : args, sessionEnv(turn.env)));
}

// claudeHarness is the default occupant (EXTENDING.md § Swapping the agent harness).
export const claudeHarness: Harness = {
  name: 'claude',
  profile: {
    continuity: 'native',
    tools: 'mcp',
    guard: 'write-time',
    steering: 'mid-turn',
    // native: settingSources ['project','user'] makes Claude Code load
    // ~/.claude/CLAUDE.md itself; rendering it too would ship it twice.
    manual: 'native',
    status: 'streaming',
  },
  run: runClaude,
  tui: claudeTui,
};
