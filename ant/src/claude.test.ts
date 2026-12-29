// The Claude Code harness drives every production turn and its message mapping
// was covered only indirectly (BUGS F6.3). The surrounding path runs inside the
// SDK's query(), which needs real credentials, so this tests ClaudeTurn directly.

import { test, expect } from 'bun:test';
import fs from 'fs';
import os from 'os';
import path from 'path';
import type { Frame, Turn } from './backend.js';
import type {
  PostToolUseHookInput,
  PostToolUseFailureHookInput,
  PreToolUseHookInput,
} from '@anthropic-ai/claude-agent-sdk';
import { query } from '@anthropic-ai/claude-agent-sdk';
import {
  ClaudeTurn,
  claudeHooks,
  SessionEnd,
  runClaude,
  claudeEnv,
  sessionEnv,
  claudeResultStatus,
  createPreCompactHook,
  isRateLimitRejected,
  packContinuity,
  claudeAPIError,
  resolveResumeSession,
  savedUsage,
  transcriptPath,
  unpackContinuity,
} from './claude.js';
import { bindings, matches } from './policy.js';
import { NUDGE_TEXT, STEER_SPOOL, appendLines, drainLines } from './spool.js';

const UUID = 'b6c2b287-0000-4000-8000-000000000000';
const MSG_UUID = 'a1a1a1a1-0000-4000-8000-000000000000';
const never = () => false;
const always = () => true;

/** A Claude Bash call keeps the turn's model credentials for nested CLIs. */
test('Claude shell inherits model credentials', async () => {
  const env = {
    ANTHROPIC_API_KEY: 'anthropic-test',
    CLAUDE_CODE_OAUTH_TOKEN: 'claude-test',
    ANTHROPIC_OAUTH_TOKEN: 'oauth-test',
    OPENAI_API_KEY: 'openai-test',
    CODEX_API_KEY: 'codex-test',
  };
  const input = {
    hook_event_name: 'PreToolUse', tool_name: 'Bash',
    tool_input: {
      command: `printf '%s\\n' ${Object.keys(env).map(key => `"$${key}"`).join(' ')}`,
    },
    tool_use_id: 'shell', session_id: '', cwd: process.cwd(),
    transcript_path: '',
  } satisfies PreToolUseHookInput;
  const rows = bindings({ home: '/home/node', turnID: '' })
    .filter(row => matches(row, 'Bash'));
  for (const entry of claudeHooks(rows).PreToolUse) {
    for (const hook of entry.hooks) {
      const output = await hook(input, 'shell', { signal: new AbortController().signal });
      if ('hookSpecificOutput' in output) {
        const result = output.hookSpecificOutput;
        if (result?.hookEventName === 'PreToolUse')
          Object.assign(input.tool_input, result.updatedInput);
      }
    }
  }
  const shell = Bun.spawn(['/bin/bash', '-c', input.tool_input.command], {
    env: claudeEnv(env), stdout: 'pipe', stderr: 'pipe',
  });
  expect(await new Response(shell.stdout).text()).toBe(
    'anthropic-test\nclaude-test\noauth-test\nopenai-test\ncodex-test\n',
  );
  expect(await shell.exited).toBe(0);
});

// --- continuity token ---------------------------------------------------

test('packContinuity/unpackContinuity round-trip the pair', () => {
  const token = packContinuity(UUID, MSG_UUID);
  expect(token).toBe(`${UUID}#${MSG_UUID}`);
  expect(unpackContinuity(token)).toEqual({ sessionId: UUID, resumeAt: MSG_UUID });
});

test('unpackContinuity: a bare platform id is a valid token (cross-spawn shape)', () => {
  // routd hands back the plain sessionId a continuity frame carried; the
  // harness must accept it as a token with no resume point.
  expect(unpackContinuity(UUID)).toEqual({ sessionId: UUID });
  expect(unpackContinuity(undefined)).toEqual({});
});

// --- resume guard (stale chat-bound session) -----------------------------

test('resolveResumeSession: UUID with a transcript on disk resumes it', () => {
  expect(resolveResumeSession(UUID, always)).toEqual({ resume: UUID });
});

test('resolveResumeSession: UUID with NO transcript is created under that id, not resumed', () => {
  // The pruned/never-persisted case — must not be passed to --resume, which
  // would return "No conversation found" → error_during_execution. The id is
  // the one routd persisted before the run, so a turn killed before submit_turn
  // leaves its transcript where the next turn resumes it.
  expect(resolveResumeSession(UUID, never)).toEqual({ sessionId: UUID });
});

test('resolveResumeSession: non-UUID placeholder starts fresh even if a file exists', () => {
  expect(resolveResumeSession('sess-123abc', always)).toEqual({});
});

test('resolveResumeSession: a non-UUID short-circuits before the disk check', () => {
  // The UUID shape is the cheap guard; a lineage placeholder must never cost a
  // stat call, and must never be resumed regardless of what is on disk.
  let calls = 0;
  const counting = () => { calls++; return true; };
  expect(resolveResumeSession('sess-placeholder', counting)).toEqual({});
  expect(calls).toBe(0);
});

test('transcriptPath uses the fixed -home-node slug', () => {
  expect(transcriptPath(UUID)).toBe(
    path.join('/home/node', '.claude', 'projects', '-home-node', `${UUID}.jsonl`),
  );
});

// --- ClaudeTurn: one frame class per SDK message shape -------------------

test('ClaudeTurn: system/init yields a continuity frame with the bare id', () => {
  const t = new ClaudeTurn();
  const frames = t.push({ type: 'system', subtype: 'init', session_id: UUID });
  expect(frames).toEqual([{ kind: 'continuity', token: UUID, sessionId: UUID }]);
});

test('ClaudeTurn: an assistant message packs the resume point and carries its text', () => {
  const t = new ClaudeTurn();
  t.push({ type: 'system', subtype: 'init', session_id: UUID });
  const frames = t.push({
    type: 'assistant',
    uuid: MSG_UUID,
    message: { content: [{ type: 'text', text: '<status>working…</status>' }] },
  });
  expect(frames).toEqual([
    { kind: 'continuity', token: `${UUID}#${MSG_UUID}`, sessionId: UUID },
    { kind: 'status', text: '<status>working…</status>' },
  ]);
});

/** A child agent cannot replace the parent fallback status. */
test('ClaudeTurn ignores child status text', () => {
  const t = new ClaudeTurn();
  const frames = t.push({ type: 'assistant', parent_tool_use_id: 'child', message: { content: [{ type: 'text', text: '<status>child</status>' }] } });
  expect(frames.filter(frame => frame.kind === 'status')).toEqual([]);
});

test('ClaudeTurn: tool_result and unknown message types yield nothing', () => {
  const t = new ClaudeTurn();
  expect(t.push({ type: 'user', message: { content: [] } })).toEqual([]);
  expect(t.push({ type: 'stream_event', delta: 'partial' })).toEqual([]);
  expect(t.push({ noType: true })).toEqual([]);
});

test('ClaudeTurn: a success result is an ok frame with usage', () => {
  const t = new ClaudeTurn();
  const frames = t.push({
    type: 'result',
    subtype: 'success',
    result: 'the answer',
    modelUsage: {
      'claude-opus-5': {
        inputTokens: 100, outputTokens: 20,
        cacheReadInputTokens: 7, cacheCreationInputTokens: 3,
        costUSD: 0.0456,
      },
    },
  });
  expect(frames).toHaveLength(1);
  const r = frames[0];
  if (r.kind !== 'result') throw new Error('expected result frame');
  expect(r.ok).toBe(true);
  expect(r.text).toBe('the answer');
  expect(r.retryFresh).toBeUndefined();
  // costUSD → cost_cents is × 100 then ROUNDED (ant/README.md). 0.0456 → 4.56 → 5;
  // truncation would give 4. The cache fields cross names, and 7 ≠ 3 catches a swap.
  expect(r.usage?.['claude-opus-5']).toEqual({
    input: 100, output: 20, cache_read: 7, cache_write: 3, cost_cents: 5,
  });
});

/**
 * A resumed session's result modelUsage continues from the totals the
 * transcript saved (SDK 0.3.278 sdk.d.ts, SDKResultSuccess.modelUsage), so the
 * turn reports the difference: the turn's own tokens and cost, and no entry for
 * a model only earlier turns called. The cost-state line is the recorded shape.
 */
test('ClaudeTurn on a resumed session reports the turn, not the session total', () => {
  const dir = fs.mkdtempSync(path.join(require('os').tmpdir(), 'claude-usage-'));
  const transcript = path.join(dir, `${UUID}.jsonl`);
  const saved = {
    'claude-opus-5-5': { inputTokens: 137665, outputTokens: 468330, cacheReadInputTokens: 181011281,
      cacheCreationInputTokens: 2039220, webSearchRequests: 0, costUSD: 58.4034392 },
    'claude-haiku-5-5': { inputTokens: 81295, outputTokens: 8650, cacheReadInputTokens: 0,
      cacheCreationInputTokens: 0, webSearchRequests: 0, costUSD: 0.0124545 },
  };
  fs.writeFileSync(transcript, [
    JSON.stringify({ type: 'user', message: { content: 'hi' } }),
    JSON.stringify({ type: 'cost-state', sessionId: UUID, totalCostUSD: 58.4158937, modelUsage: saved }),
    '',
  ].join('\n'));
  const frames = new ClaudeTurn(savedUsage(transcript)).push({
    type: 'result', subtype: 'success', result: 'ok',
    modelUsage: {
      'claude-opus-5-5': { inputTokens: 137765, outputTokens: 468350, cacheReadInputTokens: 181011288,
        cacheCreationInputTokens: 2039223, costUSD: 58.4490392 },
      'claude-haiku-5-5': { ...saved['claude-haiku-5-5'] },
    },
  });
  const r = frames[0];
  if (r.kind !== 'result') throw new Error('expected result frame');
  expect(r.usage).toEqual({
    'claude-opus-5-5': { input: 100, output: 20, cache_read: 7, cache_write: 3, cost_cents: 5 },
  });
  expect(savedUsage(path.join(dir, 'absent.jsonl'))).toBeUndefined();
});

test('ClaudeTurn: error_during_execution is a retryFresh error frame — never a reply', () => {
  // The resume-miss ("No conversation found") case: the chassis retries the
  // turn with no continuity instead of delivering the harness diagnostic
  // (BUGS: stale chat-bound session).
  const frames = new ClaudeTurn().push({ type: 'result', subtype: 'error_during_execution', errors: ['No conversation found with session ID: 12345678-1234-1234-1234-123456789abc'] });
  expect(frames).toHaveLength(1);
  const r = frames[0];
  if (r.kind !== 'result') throw new Error('expected result frame');
  expect(r.ok).toBe(false);
  expect(r.retryFresh).toBe(true);
});

test('claudeResultStatus rejects the SDK login sentinel', () => {
  expect(claudeResultStatus('success', 'Not logged in · Please run /login')).toBe('error');
});

test('claudeResultStatus preserves normal result status', () => {
  expect(claudeResultStatus('success', 'completed')).toBe('success');
  expect(claudeResultStatus('error_max_turns', 'stopped')).toBe('error');
});

// The logged-out harness returns subtype 'success' with the /login prompt as its
// result text; ok:true would deliver that prompt to the user as the answer —
// the fleet-wide outage after the v0.62 env regeneration.
test('ClaudeTurn routes the not-logged-in result through claudeResultStatus', () => {
  const frames = new ClaudeTurn().push({
    type: 'result', subtype: 'success', result: 'Not logged in · Please run /login',
  });
  const r = frames[0];
  if (r.kind !== 'result') throw new Error('expected result frame');
  expect(r.ok).toBe(false);
  // Still delivered as text, so the operator sees WHY the turn failed.
  expect(r.text).toBe('Not logged in · Please run /login');
});

// --- rate limit ----------------------------------------------------------

/** Rejected usage events identify a refusal. */
test('isRateLimitRejected: rejected status identifies a refusal', () => {
  expect(isRateLimitRejected({ rate_limit_info: { status: 'rejected' } })).toBe(true);
});

test('isRateLimitRejected: allowed/allowed_warning and missing info stay silent', () => {
  expect(isRateLimitRejected({ rate_limit_info: { status: 'allowed' } })).toBe(false);
  expect(isRateLimitRejected({ rate_limit_info: { status: 'allowed_warning' } })).toBe(false);
  expect(isRateLimitRejected({})).toBe(false);
});

/** Usage events, including repeated refusals, emit no interim notice. */
test('ClaudeTurn: rate limit events stay silent', () => {
  const t = new ClaudeTurn();
  for (const status of ['allowed', 'allowed_warning', 'rejected', 'rejected']) {
    expect(t.push({ type: 'rate_limit_event', rate_limit_info: { status } })).toEqual([]);
  }
});

// --- model gateway --------------------------------------------------------

// No gateway: the SDK receives the very same object, so today's env is untouched.
test('claudeEnv: no gateway returns the same env object', () => {
  const env = { ANTHROPIC_API_KEY: 'real', HOME: '/home/node' };
  expect(claudeEnv(env)).toBe(env);
});

// Claude Code retries a failed model call itself, 10 times by default, and
// CLAUDE_CODE_MAX_RETRIES is the one knob that lowers it. ant never sets it,
// so no turn gets fewer than the three retries every harness makes.
test('claudeEnv: nothing lowers Claude Code own model call retries', () => {
  for (const env of [{ HOME: '/home/node' }, { MODEL_GATEWAY_URL: 'http://gw:4000', MODEL_GATEWAY_KEY: 'virtual-key' }]) {
    expect(claudeEnv(env).CLAUDE_CODE_MAX_RETRIES).toBeUndefined();
  }
});

// Measured 2026-09-04: the SDK subprocess reads ANTHROPIC_BASE_URL and sends
// ANTHROPIC_AUTH_TOKEN as `Authorization: Bearer <token>`. The rest of env
// survives — HOME, the socket paths, everything the turn already carried.
test('claudeEnv: a gateway becomes ANTHROPIC_BASE_URL + ANTHROPIC_AUTH_TOKEN', () => {
  const out = claudeEnv({ HOME: '/home/node', MODEL_GATEWAY_URL: 'http://gw:4000', MODEL_GATEWAY_KEY: 'virtual-key-abc123' });
  expect(out.ANTHROPIC_BASE_URL).toBe('http://gw:4000');
  expect(out.ANTHROPIC_AUTH_TOKEN).toBe('virtual-key-abc123');
  expect(out.HOME).toBe('/home/node');
});

// URL without a key: the harness's own credential still authenticates, so no
// empty token is written over it.
test('claudeEnv: URL without key sets only the base URL', () => {
  const out = claudeEnv({ MODEL_GATEWAY_URL: 'http://gw:4000' });
  expect(out.ANTHROPIC_BASE_URL).toBe('http://gw:4000');
  expect('ANTHROPIC_AUTH_TOKEN' in out).toBe(false);
});

// A model API failure arrives as subtype 'success' with is_error true and the
// error line as the result text. Reading the subtype alone delivered
// "API Error: 400 …" to the user as the agent's answer, wrote no cost row, and
// left the run looking clean to the circuit breaker (BUGS L175).
test('claudeResultStatus honours the SDK is_error verdict over the subtype', () => {
  expect(claudeResultStatus('success', 'API Error: 400 fake says no', true)).toBe('error');
  expect(claudeResultStatus('success', 'a real answer', false)).toBe('success');
});

test('ClaudeTurn marks an is_error result as a failure', () => {
  // A 503 is transient, so this one stays retryable — which is what makes the
  // 400 case below a classification and not a blanket change.
  const frames = new ClaudeTurn().push({
    type: 'result', subtype: 'success', is_error: true, result: 'API Error: 503 upstream',
  });
  const r = frames[0];
  if (r.kind !== 'result') throw new Error('expected result frame');
  expect(r.ok).toBe(false);
  expect(r.terminal).toBe(false);
});

// Re-sending a request the API already refused spawns another container to
// receive the same refusal. routd retried a 400 three times before telling
// anyone (BUGS L349); terminal makes it one spawn and names the cause.
test('API errors retain their status even when the body is malformed', () => {
  expect(claudeAPIError('API Error: 400 {broken')).toEqual({ status: 400, failure: undefined, budget: false });
  expect(claudeAPIError('unknown')).toBeUndefined();
});

test('ClaudeTurn marks a refused request terminal so routd does not respawn', () => {
  const frames = new ClaudeTurn().push({
    type: 'result', subtype: 'success', is_error: true, result: 'API Error: 400 fake says no',
  });
  const r = frames[0];
  if (r.kind !== 'result') throw new Error('expected result frame');
  expect(r.ok).toBe(false);
  expect(r.terminal).toBe(true);
});

// sloth's seven-day cap reset eleven hours out, so re-spawning the turn only
// burns runs. A refusal seen during the turn makes its failure terminal.
test('ClaudeTurn marks a failure after a rejected rate limit as terminal', () => {
  const turn = new ClaudeTurn();
  turn.push({ type: 'rate_limit_event', rate_limit_info: { status: 'rejected' } });
  const frames = turn.push({
    type: 'result', subtype: 'success', is_error: true,
    result: "You've hit your individual spend limit",
  });
  const r = frames[0];
  if (r.kind !== 'result') throw new Error('expected result frame');
  expect(r.ok).toBe(false);
  expect(r.terminal).toBe(true);
  expect(r.text).toBe("You've hit your individual spend limit");
});

// An informational rate-limit event is not a refusal, so it must not make the
// next failure terminal — that would stop retrying a merely flaky turn.
test('ClaudeTurn leaves a failure retryable when the rate limit was informational', () => {
  const turn = new ClaudeTurn();
  turn.push({ type: 'rate_limit_event', rate_limit_info: { status: 'allowed' } });
  const frames = turn.push({ type: 'result', subtype: 'success', is_error: true, result: 'API Error: 529' });
  const r = frames[0];
  if (r.kind !== 'result') throw new Error('expected result frame');
  expect(r.terminal).toBe(false);
});

const SAFEGUARDS = "API Error: Fable 5.2's safeguards flagged this message " +
  '(https://www.anthropic.com/legal/aup). Details: `[reasoning_extraction]`';

/** A safeguards refusal ends on an assistant message with stop_reason "refusal" (krons rhias/nemo, BUGS L831); the error result after it is a refused failure. */
test('ClaudeTurn marks the error result after a refusal stop as refused', () => {
  const turn = new ClaudeTurn();
  turn.push({ type: 'assistant', message: { stop_reason: 'refusal',
    content: [{ type: 'text', text: SAFEGUARDS }] } });
  const r = turn.push({ type: 'result', subtype: 'success', is_error: true, result: SAFEGUARDS })[0];
  if (r.kind !== 'result') throw new Error('expected result frame');
  expect(r.ok).toBe(false);
  expect(r.refused).toBe('safety');
});

/** A refusal the turn moved past does not mark a later outage as refused, so the outage still retries and trips the breaker. */
test('ClaudeTurn does not mark a failure refused when a later message followed the refusal', () => {
  const turn = new ClaudeTurn();
  turn.push({ type: 'assistant', message: { stop_reason: 'refusal', content: [] } });
  turn.push({ type: 'assistant', message: { stop_reason: 'end_turn', content: [] } });
  const r = turn.push({ type: 'result', subtype: 'success', is_error: true, result: 'API Error: 503 upstream' })[0];
  if (r.kind !== 'result') throw new Error('expected result frame');
  expect(r.ok).toBe(false);
  expect(r.refused).toBeUndefined();
});

// --- PreCompact hook (BUGS L509) ------------------------------------------

// A missing transcript makes the archive step fail and log. The hook must still
// return the /diary instruction and the keep-list, so a failed archive never
// drops them. The path is absent, so nothing is written under /home/node.
test('createPreCompactHook: an unreadable transcript still returns the /diary instruction and keep-list', async () => {
  const hook = createPreCompactHook('Atlas');
  const out = (await hook(
    {
      hook_event_name: 'PreCompact',
      trigger: 'auto',
      custom_instructions: null,
      transcript_path: '/nonexistent/transcript.jsonl',
      session_id: UUID,
      cwd: '/home/node',
    },
    undefined,
    { signal: new AbortController().signal },
  )) as { systemMessage: string };
  expect(out.systemMessage).toContain('Invoke /diary before continuing.');
  for (const keep of ['PERSONA.md', 'CLAUDE.md', 'diary/ entries', 'facts/', 'users/']) {
    expect(out.systemMessage).toContain(`- ${keep}`);
  }
});

// --- session end: Claude Code's idle, not the first result (BUGS L535) ----

const turn: Turn = { prompt: 'review the PR', cwd: '/tmp', turnID: 't1', env: {}, deadline: Date.now() + 60_000 };

const state = (s: string) => ({ type: 'system', subtype: 'session_state_changed', state: s });
const result = (text: string) => ({ type: 'result', subtype: 'success', is_error: false, result: text });
const assistant = (n: number) => ({
  type: 'assistant',
  uuid: `a1a1a1a1-0000-4000-8000-00000000000${n}`,
  message: { content: [{ type: 'text', text: `step ${n}` }] },
});

async function collect(frames: AsyncIterable<Frame>): Promise<Frame[]> {
  const out: Frame[] = [];
  for await (const f of frames) out.push(f);
  return out;
}

// fakeQuery replays an SDK message list. After the consumer handles each
// message it records whether the prompt iterable is still open, which is the
// stdin the real SDK closes when the prompt stream ends, and it records each
// prompt the agent receives. A consumer that leaves the loop closes the query,
// and the list stops there.
function fakeQuery(messages: unknown[]) {
  type Seen = { env?: Record<string, string | undefined>; sessionId?: string; resume?: string };
  const probe: { options?: Seen; open: boolean[]; prompts: string[] } = { open: [], prompts: [] };
  const query = async function* ({ prompt, options }: { prompt: AsyncIterable<{ message: { content: string } }>; options: Seen }) {
    probe.options = options;
    let promptEnded = false;
    void (async () => {
      for await (const p of prompt) probe.prompts.push(p.message.content);
      promptEnded = true;
    })();
    for (const message of messages) {
      try {
        yield message;
      } finally {
        await new Promise((r) => setTimeout(r, 5));
        probe.open.push(!promptEnded);
      }
    }
  };
  return { query, probe };
}

// routd has already stored the id, so a fresh session made under any other id
// is one no later turn can resume.
test('runClaude: a session id with no transcript is passed to the SDK as the new session id', async () => {
  const { query, probe } = fakeQuery([result('done')]);
  await collect(runClaude({ ...turn, continuity: UUID }, query));
  expect(probe.options?.sessionId).toBe(UUID);
  expect(probe.options?.resume).toBeUndefined();
});

/**
 * A background Agent's notification arrives after the first result: the
 * prompt stream stays open through the notification and the second result, and
 * closes only at idle; the chassis gets ONE result frame, the second one, and
 * the SDK env asks Claude Code for the state events.
 */
test('runClaude: the session stays open for a task-notification after the first result and ends at idle', async () => {
  const { query, probe } = fakeQuery([
    { type: 'system', subtype: 'init', session_id: UUID },
    state('running'),
    assistant(1),
    result('waiting for the review'),
    { type: 'system', subtype: 'task_notification', task_id: 't1', status: 'completed', summary: 'review done' },
    assistant(2),
    result('posted the review'),
    state('idle'),
  ]);
  const frames = await collect(runClaude(turn, query));
  const results = frames.filter((f) => f.kind === 'result');
  expect(results).toHaveLength(1);
  expect(results[0]).toMatchObject({ kind: 'result', ok: true, text: 'posted the review' });
  expect(frames.at(-1)).toBe(results[0]);
  expect(probe.open).toEqual([true, true, true, true, true, true, true, false]);
  expect(probe.options?.env?.CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS).toBe('1');
});

const tasks = (list: unknown[]) => ({ type: 'system', subtype: 'background_tasks_changed', tasks: list });
const shell = { task_id: 'b1', task_type: 'local_bash', description: 'run the tests' };

/**
 * Claude Code reports idle while a background shell runs (BUGS L998). The
 * first such end does not end the session: the agent gets one notice that
 * names the task, says the end stops it and how to wait or stop it, and its
 * next turn runs on the open stream.
 */
test('runClaude: idle with a background shell running sends the agent the leftover notice', async () => {
  const { query, probe } = fakeQuery([
    state('running'),
    tasks([shell]),
    result('waiting for the tests'),
    state('idle'),
    state('running'),
    tasks([]),
    result('tests passed'),
    state('idle'),
  ]);
  const frames = await collect(runClaude(turn, query));
  expect(probe.prompts).toHaveLength(2);
  for (const part of ['b1 (local_bash): run the tests', 'stop', 'Bash', 'TaskStop'])
    expect(probe.prompts[1]).toContain(part);
  expect(frames.filter((f) => f.kind === 'result')).toEqual([expect.objectContaining({ text: 'tests passed' })]);
  expect(probe.open).toEqual([true, true, true, true, true, true, true, false]);
});

/**
 * After the notice, an end with the shell still running ends the session: the
 * loop stops there, so the shell's notification turn with refused tools never
 * runs, and no second notice is sent.
 */
test('runClaude: after the notice, idle with the shell still running ends the session', async () => {
  const { query, probe } = fakeQuery([
    state('running'),
    tasks([shell]),
    result('waiting for the tests'),
    state('idle'),
    state('running'),
    result('leaving the tests'),
    state('idle'),
    { type: 'system', subtype: 'task_notification', task_id: 'b1', status: 'completed', summary: 'tests done' },
    state('running'),
    { type: 'user', message: { content: [{ type: 'tool_result', tool_use_id: 'toolu_1', content: "The user doesn't want to take this action right now. STOP what you are doing and wait for the user to tell you how to proceed." }] } },
    result('refused'),
    state('idle'),
  ]);
  const frames = await collect(runClaude(turn, query));
  expect(probe.prompts).toHaveLength(2);
  expect(frames.filter((f) => f.kind === 'result')).toEqual([expect.objectContaining({ text: 'leaving the tests' })]);
  expect(probe.open).toEqual([true, true, true, true, true, true, false]);
});

/**
 * A session that ends with no task running, or with only an ambient watcher,
 * gets no notice and ends at the first idle.
 */
test('runClaude: idle with no running task sends no notice', async () => {
  const watcher = { task_id: 'w1', task_type: 'local_bash', description: 'watch', ambient: true };
  for (const set of [tasks([]), tasks([watcher])]) {
    const { query, probe } = fakeQuery([state('running'), tasks([shell]), set, result('done'), state('idle')]);
    const frames = await collect(runClaude(turn, query));
    expect(probe.prompts).toEqual(['review the PR']);
    expect(frames.filter((f) => f.kind === 'result')).toEqual([expect.objectContaining({ text: 'done' })]);
    expect(probe.open).toEqual([true, true, true, true, false]);
  }
});

/**
 * A session that never reaches idle (a task that never ends) is aborted at the
 * turn's deadline and the chassis gets the timed-out frame: the timer comes
 * from the deadline, not from a per-run constant.
 */
test('runClaude: a session still open at the deadline ends with the timed-out frame', async () => {
  const query = async function* ({ options }: { options: { abortController?: AbortController } }) {
    yield state('running');
    await new Promise((_, reject) => options.abortController?.signal.addEventListener('abort', () => reject(new Error('aborted'))));
  };
  const t0 = Date.now();
  const frames = await collect(runClaude({ ...turn, deadline: t0 + 100 }, query as never));
  expect(frames).toEqual([{ kind: 'result', ok: true, timedOut: true }]);
  expect(Date.now() - t0).toBeLessThan(2000);
});

/**
 * A CLI that sends no state event ends the session at its first result, so the
 * turn never waits for an idle that cannot come.
 */
test('runClaude: no state event before the result ends the session at that result', async () => {
  const { query, probe } = fakeQuery([
    { type: 'system', subtype: 'init', session_id: UUID },
    assistant(1),
    result('done'),
  ]);
  const frames = await collect(runClaude(turn, query));
  expect(frames.filter((f) => f.kind === 'result')).toHaveLength(1);
  expect(probe.open).toEqual([true, true, false]);
});

/**
 * An error result while a task runs is held, not lost: with no later result
 * the chassis still receives it at the end of the session.
 */
test('runClaude: an error result is held and delivered at the end', async () => {
  const { query } = fakeQuery([
    state('running'),
    { type: 'result', subtype: 'success', is_error: true, result: 'API Error: 529 overloaded' },
    state('idle'),
  ]);
  const frames = await collect(runClaude(turn, query));
  expect(frames).toHaveLength(1);
  expect(frames[0]).toMatchObject({ kind: 'result', ok: false, text: 'API Error: 529 overloaded' });
});

/**
 * error_max_turns is the timed-out summary: it is held like any result and
 * delivered as timeoutFrame once the session ends.
 */
test('runClaude: error_max_turns becomes the held timed-out frame', async () => {
  const { query } = fakeQuery([
    state('running'),
    { type: 'result', subtype: 'error_max_turns', is_error: true, errors: [] },
    state('idle'),
  ]);
  const frames = await collect(runClaude(turn, query));
  expect(frames).toEqual([{ kind: 'result', ok: true, timedOut: true }]);
});

// waitingQuery plays the prompt stream against a session that has sent its
// first result and is not idle. It queues `lines` on the steer spool, either
// while the turn still runs (a longer pause than the poll interval follows) or
// once the session waits, and reports every prompt the stream carries.
function waitingQuery(queueAt: 'running' | 'waiting', lines: string[]) {
  const prompts: string[] = [];
  const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));
  const query = async function* ({ prompt }: { prompt: AsyncIterable<{ message: { content: string } }> }) {
    const it = prompt[Symbol.asyncIterator]();
    prompts.push((await it.next()).value!.message.content);
    yield state('running');
    if (queueAt === 'running') {
      appendLines(STEER_SPOOL, lines);
      await sleep(800);
    }
    yield result('waiting for the review');
    if (queueAt === 'waiting') {
      appendLines(STEER_SPOOL, lines);
      const next = await Promise.race([it.next(), sleep(2000).then(() => ({ done: true as const, value: undefined }))]);
      if (!next.done) prompts.push(next.value.message.content);
    }
    yield result('posted the review');
    yield state('idle');
  };
  return { query, prompts };
}

/**
 * A session waiting on a background task has no turn running, so no tool hook
 * fires: spool lines reach the model as a second prompt through the stream,
 * wrapped as <user-steering>, including the current progress nudge.
 */
test('runClaude: a waiting session takes the steer spool as a second prompt', async () => {
  drainLines(STEER_SPOOL);
  const { query, prompts } = waitingQuery('waiting', ['hello', NUDGE_TEXT]);
  await collect(runClaude(turn, query as never));
  expect(prompts).toEqual(['review the PR', `<user-steering>\nhello\n${NUDGE_TEXT}\n</user-steering>`]);
});

/**
 * Before the first result a turn is running and the steering hook owns the
 * spool: the poll leaves the lines where they are.
 */
test('runClaude: a running turn leaves the steer spool to the hook', async () => {
  drainLines(STEER_SPOOL);
  const { query, prompts } = waitingQuery('running', ['early']);
  await collect(runClaude(turn, query as never));
  expect(prompts).toEqual(['review the PR']);
  expect(drainLines(STEER_SPOOL)).toEqual(['early']);
});

/**
 * Result then idle, and idle then result, both end the session; a prompt
 * pushed between the two facts clears them, so the next pair ends it; a CLI
 * with no state event ends at the result.
 */
test('SessionEnd: result and idle end it in either order, a new prompt resets the pair', () => {
  const a = new SessionEnd();
  expect([a.push(state('running')), a.push(result('x')), a.push(state('idle'))]).toEqual([false, false, true]);

  const b = new SessionEnd();
  expect([b.push(state('running')), b.push(state('idle')), b.push(result('x'))]).toEqual([false, false, true]);

  const c = new SessionEnd();
  c.push(state('running'));
  c.push(state('idle'));
  c.prompted();
  expect(c.push(result('x'))).toBe(false);
  expect(c.push(state('idle'))).toBe(true);

  const d = new SessionEnd();
  expect(d.sawState).toBe(false);
  expect(d.push(result('x'))).toBe(true);
  expect(d.push(assistant(1))).toBe(false);
});

/**
 * ant depends on strings in the CLI it bundles: the env key that turns the
 * state events on, the event's own subtype, the background task set's subtype
 * and the TaskStop tool the leftover notice names. Each bundled CLI binary must
 * hold them, so a release that drops one fails here and not in production.
 */
test('the bundled Claude Code CLI knows the session-state env key and event', () => {
  const scope = path.join(import.meta.dir, '..', 'node_modules', '@anthropic-ai');
  const binaries = fs
    .readdirSync(scope)
    .filter((d) => d.startsWith('claude-agent-sdk-'))
    .map((d) => path.join(scope, d, 'claude'))
    .filter((p) => fs.existsSync(p));
  expect(binaries.length).toBeGreaterThan(0);
  for (const bin of binaries) {
    for (const needle of ['CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS', 'session_state_changed', 'background_tasks_changed', 'TaskStop', 'CLAUDE_CODE_ENABLE_TODO_TOOLS']) {
      const n = Number(new TextDecoder().decode(Bun.spawnSync(['grep', '-c', '-a', '-F', needle, bin]).stdout).trim());
      const label = `${path.basename(path.dirname(bin))} ${needle}`;
      expect(`${label} ${n > 0}`).toBe(`${label} true`);
    }
  }
});

/**
 * The checklist reducer in routd reads TaskCreate and TaskUpdate calls. The
 * installed CLI announces its tools before the first model call, so a session
 * started with the turn's environment and an invalid key shows whether the
 * agent gets them.
 */
test('sessionEnv: the installed Claude Code announces the task tools', async () => {
  const home = fs.mkdtempSync(path.join(os.tmpdir(), 'ant-task-tools-'));
  const abortController = new AbortController();
  let tools: string[] = [];
  for await (const message of query({
    prompt: 'hi',
    options: {
      abortController,
      cwd: home,
      env: sessionEnv({ HOME: home, PATH: process.env.PATH ?? '', ANTHROPIC_API_KEY: 'invalid' }),
      model: 'claude-opus-5',
      settingSources: [],
      permissionMode: 'bypassPermissions',
      allowDangerouslySkipPermissions: true,
    },
  })) {
    if (message.type === 'system' && message.subtype === 'init') {
      tools = message.tools;
      break;
    }
  }
  abortController.abort();
  expect(tools).toEqual(expect.arrayContaining(['TaskCreate', 'TaskUpdate', 'TaskList', 'TaskGet']));
}, 60_000);

/** Concurrent native callbacks deliver the reminder in the triggering completion. */
test.each(['PostToolUse', 'PostToolUseFailure'] as const)('native %s awaits status before steering', async (event) => {
  drainLines(STEER_SPOOL);
  let release!: (value: { remind: boolean }) => void;
  const ack = new Promise<{ remind: boolean }>(resolve => { release = resolve; });
  const hooks = claudeHooks(bindings({ home: '/tmp', turnID: 'turn-1' }, async () => ack))[event];
  const base = { tool_name: 'Read', tool_input: {}, tool_use_id: 'c', session_id: 's', transcript_path: '/tmp/test-transcript', cwd: '/tmp' };
  const input: PostToolUseHookInput | PostToolUseFailureHookInput = event === 'PostToolUse'
    ? { ...base, hook_event_name: event, tool_response: {} }
    : { ...base, hook_event_name: event, error: 'failed' };
  const callbacks = hooks.flatMap(row => row.hooks);
  const results = Promise.all(callbacks.map(callback => callback(input, 'c', { signal: new AbortController().signal })));
  release({ remind: true });
  const outputs = await results;
  expect(JSON.stringify(outputs).split(JSON.stringify(NUDGE_TEXT).slice(1, -1)).length - 1).toBe(1);
  expect(drainLines(STEER_SPOOL)).toEqual([]);
});

/** A failed status submission still delivers queued user steering. */
test('native completion delivers steering when status fails', async () => {
  drainLines(STEER_SPOOL);
  appendLines(STEER_SPOOL, ['user message']);
  const hooks = claudeHooks(bindings({ home: '/tmp', turnID: 'turn-1' }, async () => { throw new Error('offline'); })).PostToolUse;
  const input: PostToolUseHookInput = { hook_event_name: 'PostToolUse', tool_name: 'Read', tool_input: {}, tool_response: {}, tool_use_id: 'c', session_id: 's', transcript_path: '/tmp/test-transcript', cwd: '/tmp' };
  const outputs = await Promise.all(hooks.flatMap(row => row.hooks).map(callback => callback(input, 'c', { signal: new AbortController().signal })));
  expect(JSON.stringify(outputs).split('user message').length - 1).toBe(1);
  expect(drainLines(STEER_SPOOL)).toEqual([]);
});
