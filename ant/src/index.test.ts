// The chassis <status> pipeline: statusBlocks is THE one extraction site, so a
// harness only has to put its assistant text on the frame.

import { afterEach, beforeEach, describe, test, expect } from 'bun:test';
import fs from 'fs';
import os from 'os';
import path from 'path';
import { DEADLINE_TEXT, buildSystemPrompt, failureExitCode, runTurn, statusBlocks, withMemory } from './index.js';
import { HarnessConfigError } from './backend.js';
import type { Frame, Harness } from './backend.js';
import type { SubmitStatusPayload } from './mcp.js';
import { piHarness } from './pi.js';
import { NUDGE_TEXT, STEER_SPOOL, drainLines } from './spool.js';

test('statusBlocks: extracts each trimmed block in order', () => {
  expect(statusBlocks('a <status>reading files…</status> b <status> two </status>'))
    .toEqual(['reading files…', 'two']);
});

test('statusBlocks: empty blocks and tagless text yield nothing', () => {
  expect(statusBlocks('<status>  </status>')).toEqual([]);
  expect(statusBlocks('no tags here')).toEqual([]);
});

test('statusBlocks: multiline block content survives', () => {
  expect(statusBlocks('<status>line one\nline two</status>')).toEqual(['line one\nline two']);
});

// The chassis side of the seam contract: exactly one terminal per turn, never
// silence. These drive runTurn with a scripted harness and a spy in place of
// submit_turn.
function scripted(frames: Frame[]): Harness {
  return {
    name: 'scripted',
    profile: { continuity: 'none', tools: 'none', guard: 'none', steering: 'between-turn', manual: 'native', status: 'streaming' },
    run: async function* () { yield* frames; },
  };
}

interface Delivered {
  status: string;
  error?: string;
  result?: string | null;
  models?: unknown;
  timedOut?: boolean;
  checkpoint?: boolean;
  newSessionId?: string;
}

// statusSpy stands in for submit_status, the interim-⏳ half of the turn
// contract (routd/README.md).
function statusSpy() {
  const sent: string[] = [];
  return { sent, send: async (p: SubmitStatusPayload) => { if (p.text) sent.push(p.text); return { remind: false }; } };
}

function spy(): { deliveries: Delivered[]; deliver: (turnID: string, out: Delivered) => Promise<void> } {
  const deliveries: Delivered[] = [];
  return { deliveries, deliver: async (_turnID, out) => { deliveries.push(out); } };
}

const INPUT = { prompt: 'p', groupFolder: 'g' };

/** Each harness saves its native session identity before it can be killed without terminal output. */
test('runTurn saves native continuity before continuing the harness', async () => {
  for (const name of ['claude', 'codex', 'pi']) {
    const sent: SubmitStatusPayload[] = [];
    const harness: Harness = {
      ...scripted([]), name,
      run: async function* () {
        yield { kind: 'continuity', token: 'native-token', sessionId: `${name}-native` };
        expect(sent).toContainEqual({ turn_id: 'turn', session_id: `${name}-native` });
        throw new Error('process killed before terminal output');
      },
    };
    await expect(runTurn(harness, 'p', undefined, INPUT, {}, 'turn', spy().deliver,
      async payload => { sent.push(payload); return { remind: false }; }, Date.now() + 10000))
      .rejects.toThrow('process killed before terminal output');
  }
});

/** Every model status is a plain progress text: ant sends no opener kind. */
test('runTurn sends each model status as turn_id and text only', async () => {
  const sent: SubmitStatusPayload[] = [];
  await runTurn(scripted([
    { kind: 'status', text: '<status>verify the release</status>' },
    { kind: 'status', text: '<status>running the tests</status>' },
    { kind: 'result', ok: true },
  ]), 'p', undefined, INPUT, { ARIZUKO_PROGRESS: '1' }, 'turn-1', async () => {}, async p => { if (p.text) sent.push(p); return { remind: false }; });
  expect(sent).toEqual([
    { turn_id: 'turn-1', text: 'verify the release' },
    { turn_id: 'turn-1', text: 'running the tests' },
  ]);
});

test('runTurn: retryFresh on a resumed turn is not delivered — the caller retries', async () => {
  const { deliveries, deliver } = spy();
  const r = await runTurn(scripted([{ kind: 'result', ok: false, retryFresh: true }]),
    'p', 'tok-1', INPUT, {}, 'turn-1', deliver, statusSpy().send);
  expect(r.retryFresh).toBe(true);
  expect(deliveries).toEqual([]);
});

// On an already-fresh turn there is nothing to retry, and suppressing the
// frame too was a silent-turn path: no reply, "input empty, exiting".
test('runTurn: retryFresh on an already-fresh turn delivers an error, never silence', async () => {
  const { deliveries, deliver } = spy();
  const r = await runTurn(scripted([{ kind: 'result', ok: false, retryFresh: true }]),
    'p', undefined, INPUT, {}, 'turn-1', deliver, statusSpy().send);
  expect(r.retryFresh).toBe(false);
  expect(deliveries).toHaveLength(1);
  expect(deliveries[0].status).toBe('error');
});

// A harness whose stream ends with no result frame at all (a reducer hole, an
// SDK terminal state with nothing to say) is a retryable failure.
test('runTurn: a harness that yields no result frame fails the run and submits nothing', async () => {
  const { deliveries, deliver } = spy();
  const r = await runTurn(scripted([{ kind: 'continuity', token: 't', sessionId: 's' }]),
    'p', undefined, INPUT, {}, 'turn-1', deliver, statusSpy().send);
  expect(deliveries).toHaveLength(0);
  expect(r.failed).toBe('retryable');
  expect(r.failedReason).toContain('no result');
});

test('runTurn: a normal result is delivered exactly once', async () => {
  const { deliveries, deliver } = spy();
  await runTurn(scripted([{ kind: 'result', ok: true, text: 'done' }]),
    'p', undefined, INPUT, {}, 'turn-1', deliver, statusSpy().send);
  expect(deliveries).toHaveLength(1);
  expect(deliveries[0].status).toBe('success');
});


// The <status> pipeline failed silently once already: the pre-seam runtime
// parsed claude's raw message shape, so codex streamed no interim status.
test('runTurn: repeated statuses reach the reducer in order', async () => {
  const d = spy();
  const st = statusSpy();
  await runTurn(
    scripted([
      { kind: 'status', text: 'thinking\n<status>reading files</status>' },
      { kind: 'status', text: '<status>reading files</status><status>writing</status>' },
      { kind: 'status', text: '<status>reading files</status>' },
      { kind: 'result', ok: true, text: 'done' },
    ]),
    'p', undefined, INPUT, { ARIZUKO_PROGRESS: '1' }, 't1', d.deliver, st.send,
  );
  expect(st.sent).toEqual(['reading files', 'reading files', 'writing', 'reading files']);
  expect(d.deliveries).toHaveLength(1);
});

test('runTurn: text with no status block sends nothing', async () => {
  const st = statusSpy();
  await runTurn(
    scripted([{ kind: 'status', text: 'just prose' }, { kind: 'result', ok: true, text: 'done' }]),
    'p', undefined, INPUT, { ARIZUKO_PROGRESS: '1' }, 't1', spy().deliver, st.send,
  );
  expect(st.sent).toEqual([]);
});

// continuity is opaque to the chassis — it must come back verbatim for the next
// turn, with sessionId carried separately because topic fork copies the
// transcript file named by it (the L54 class).
test('runTurn: the continuity token and session id come back untouched', async () => {
  const out = await runTurn(
    scripted([
      { kind: 'continuity', token: 'opaque#42', sessionId: 'sess-abc' },
      { kind: 'result', ok: true, text: 'done' },
    ]),
    'p', undefined, INPUT, {}, 't1', spy().deliver, statusSpy().send,
  );
  expect(out.token).toBe('opaque#42');
  expect(out.sessionId).toBe('sess-abc');
});

test('runTurn: a timed-out turn is delivered as a real reply, flagged', async () => {
  const d = spy();
  await runTurn(
    scripted([{ kind: 'result', ok: true, text: 'ran out of time', timedOut: true }]),
    'p', undefined, INPUT, {}, 't1', d.deliver, statusSpy().send,
  );
  expect(d.deliveries).toHaveLength(1);
  expect(d.deliveries[0].status).toBe('success');
  expect(d.deliveries[0].timedOut).toBe(true);
});

test('runTurn: per-model usage reaches the delivered turn — cost is not lost', async () => {
  const d = spy();
  const usage = { 'claude-opus-4-8': { input_tokens: 10, output_tokens: 2, cost_cents: 1 } } as never;
  await runTurn(
    scripted([{ kind: 'result', ok: true, text: 'done', usage }]),
    'p', undefined, INPUT, {}, 't1', d.deliver, statusSpy().send,
  );
  expect(d.deliveries[0].models).toEqual(usage);
});

test('runTurn: a terminal failed result is delivered as an error, not dropped', async () => {
  const d = spy();
  await runTurn(
    scripted([{ kind: 'result', ok: false, terminal: true, text: 'the model refused' }]),
    'p', undefined, INPUT, {}, 't1', d.deliver, statusSpy().send,
  );
  expect(d.deliveries).toHaveLength(1);
  expect(d.deliveries[0].status).toBe('error');
});

describe('buildSystemPrompt layering', () => {
  // SYSTEM.md replaces the base prompt and PERSONA.md appends to it. runner.go
  // reads both and ships them on one wire; a dropped persona is invisible —
  // the turn still runs, just without the group's voice.
  const native = { manual: 'native' as const };
  const rendered = { manual: 'rendered' as const };
  const manual = () => 'THE-MANUAL';
  const noManual = () => null;

  test('persona follows systemMd in the rendered prompt', () => {
    const out = buildSystemPrompt({ systemMd: 'THE-SYSTEM', persona: 'THE-PERSONA' }, native, noManual);
    expect(out).toContain('THE-SYSTEM');
    expect(out).toContain('THE-PERSONA');
    expect(out!.indexOf('THE-SYSTEM')).toBeLessThan(out!.indexOf('THE-PERSONA'));
  });

  test('persona alone still reaches the prompt', () => {
    expect(buildSystemPrompt({ persona: 'ONLY-PERSONA' }, native, noManual)).toContain('ONLY-PERSONA');
  });

  test('neither set renders nothing the harness must override', () => {
    expect(buildSystemPrompt({}, native, noManual)).toBeUndefined();
  });

  // BUGS L130: a codex or pi agent received none of ~/.claude/CLAUDE.md and
  // failed every task that needed platform knowledge. The manual is one file;
  // a harness that reads it natively must not get it twice, and one that
  // cannot must get it between SYSTEM.md and the persona.
  test('a rendered-manual harness gets the manual after systemMd and before persona', () => {
    const out = buildSystemPrompt({ systemMd: 'THE-SYSTEM', persona: 'THE-PERSONA' }, rendered, manual)!;
    expect(out.indexOf('THE-SYSTEM')).toBeLessThan(out.indexOf('THE-MANUAL'));
    expect(out.indexOf('THE-MANUAL')).toBeLessThan(out.indexOf('THE-PERSONA'));
  });

  test('the manual alone is enough to render a system prompt', () => {
    expect(buildSystemPrompt({}, rendered, manual)).toBe('THE-MANUAL');
  });

  test('a native-manual harness never receives the manual from the chassis', () => {
    expect(buildSystemPrompt({ systemMd: 'THE-SYSTEM' }, native, manual)).not.toContain('THE-MANUAL');
  });

  test('a missing manual file renders nothing rather than an empty layer', () => {
    expect(buildSystemPrompt({}, rendered, noManual)).toBeUndefined();
  });
});

// A failed turn's text is a diagnostic, not the answer. It must ride `error`,
// because routd delivers a non-empty `result` to the chat as the agent's reply
// — which is how "API Error: 400 …" reached users (BUGS L175).
test('runTurn: a failed turn sends its text as error, never as the reply', async () => {
  const { deliveries, deliver } = spy();
  const r = await runTurn(scripted([{ kind: 'result', ok: false, terminal: true, text: 'API Error: 400 fake says no' }]),
    'p', undefined, INPUT, {}, 'turn-1', deliver, statusSpy().send);
  expect(deliveries).toHaveLength(1);
  expect(deliveries[0].status).toBe('error');
  expect(deliveries[0]).not.toHaveProperty('result');
  expect(deliveries[0].error).toBe('API Error: 400 fake says no');
  expect(r.failed).toBe('terminal');
});

// The exit code is what puts the turn on routd's existing failure path, and a
// terminal failure must not be re-spawned.
test('runTurn: a terminal failure is reported as terminal', async () => {
  const { deliveries, deliver } = spy();
  const r = await runTurn(scripted([{ kind: 'result', ok: false, terminal: true, text: 'spend limit reached' }]),
    'p', undefined, INPUT, {}, 'turn-1', deliver, statusSpy().send);
  expect(deliveries[0].error).toBe('spend limit reached');
  expect(r.failed).toBe('terminal');
});

/** A refused message fails its turn through the delivered refusal, and the process stays up, so the run never reaches routd's instance breaker (BUGS L831). */
test('runTurn: a refused result is delivered as a refusal without failing the run', async () => {
  const { deliveries, deliver } = spy();
  const r = await runTurn(scripted([{ kind: 'result', ok: false, refused: 'safety', text: 'safeguards flagged this message' }]),
    'p', undefined, INPUT, {}, 'turn-1', deliver, statusSpy().send);
  expect(deliveries).toHaveLength(1);
  expect(deliveries[0].status).toBe('refused');
  expect(deliveries[0].error).toBe('safeguards flagged this message');
  expect(r.failed).toBeUndefined();
});

/** A budget refusal is delivered as status budget, with the gateway's words, and the run is not failed (the instance breaker never sees it). */
test('runTurn: a budget result is delivered as a budget refusal without failing the run', async () => {
  const { deliveries, deliver } = spy();
  const r = await runTurn(scripted([{ kind: 'result', ok: false, refused: 'budget', text: 'Budget has been exceeded! Team=corp/eng' }]),
    'p', undefined, INPUT, {}, 'turn-1', deliver, statusSpy().send);
  expect(deliveries).toHaveLength(1);
  expect(deliveries[0].status).toBe('budget');
  expect(deliveries[0].error).toBe('Budget has been exceeded! Team=corp/eng');
  expect(deliveries[0].providerFailure).toBeUndefined();
  expect(r.failed).toBeUndefined();
});

test('runTurn: a clean turn reports no failure and leaves prose off the wire', async () => {
  const { deliveries, deliver } = spy();
  const r = await runTurn(scripted([{ kind: 'result', ok: true, text: 'the answer' }]),
    'p', undefined, INPUT, {}, 'turn-1', deliver, statusSpy().send);
  expect(deliveries[0]).not.toHaveProperty('result');
  expect(deliveries[0].error).toBeUndefined();
  expect(r.failed).toBeUndefined();
});

// A terminal failure carries the harness's own words out. The journal entry routd
// writes is built from the stderr TAIL, so a reason printed three lines before the
// exit is outside it: 27 terminal turns on sloth said only "Turn failed (terminal)"
// while the log on disk said "You've hit your individual spend limit" (BUGS L397).
test('runTurn: a terminal failure carries its reason to the caller', async () => {
  const { deliveries, deliver } = spy();
  const why = "You've hit your individual spend limit";
  const r = await runTurn(scripted([{ kind: 'result', ok: false, terminal: true, text: why }]),
    'p', undefined, INPUT, {}, 'turn-1', deliver, statusSpy().send);
  expect(r.failed).toBe('terminal');
  expect(r.failedReason).toBe(why);
  // The delivered error already carried it; this asserts the two agree, so the
  // journal and the chat cannot name different causes for one turn.
  expect(deliveries).toHaveLength(1);
  expect(deliveries[0].error).toBe(why);
});

// A retryable failure with no text must not invent one. The exit line stays bare
// rather than ending in a dangling colon.
test('runTurn: a failure with no text leaves failedReason unset', async () => {
  const { deliver } = spy();
  const r = await runTurn(scripted([{ kind: 'result', ok: false }]),
    'p', undefined, INPUT, {}, 'turn-1', deliver, statusSpy().send);
  expect(r.failed).toBe('retryable');
  expect(r.failedReason).toBeUndefined();
});

/** The nudge round is a second harness run: it gets the SAME deadline as the first, not a fresh timeout. */
test('runTurn hands one deadline to the first run and the nudge round', async () => {
  const deadlines: number[] = [];
  const harness: Harness = {
    ...scripted([]),
    run: async function* (turn) {
      deadlines.push(turn.deadline);
      yield { kind: 'result', ok: true, text: 'done' };
    },
  };
  let delivered = 0;
  await runTurn(harness, 'p', undefined, INPUT, {}, 't1', async () => ({ nudge: ++delivered === 1 ? 'deliver' : '' }), statusSpy().send, 12345);
  expect(deadlines).toEqual([12345, 12345]);
});

// lasting is a harness whose one run takes `ms` before its result.
function lasting(ms: number): Harness {
  return {
    ...scripted([]),
    run: async function* () {
      await new Promise((r) => setTimeout(r, ms));
      yield { kind: 'result', ok: true, text: 'done' };
    },
  };
}

/** At half the ceiling, the agent receives one checkpoint note and reports a checkpoint result. */
test('runTurn: halfway through the ceiling the steer spool gets one checkpoint note', async () => {
  drainLines(STEER_SPOOL);
  const delivered = spy();
  await runTurn(lasting(150), 'p', undefined, INPUT, {}, 't1', delivered.deliver, statusSpy().send, Date.now() + 200);
  const lines = drainLines(STEER_SPOOL);
  expect(lines).toHaveLength(1);
  expect(lines[0]).toBe(DEADLINE_TEXT);
  expect(lines[0]).toStartWith('[checkpoint]');
  expect(lines[0]).toContain('source chat');
  expect(lines[0]).toContain('what is done and what remains');
  expect(lines[0]).toContain('this same session');
  expect(lines[0]).toContain('end the turn');
  expect(lines[0]).toContain('TaskStop');
  expect(delivered.deliveries[0].checkpoint).toBe(true);
});

/** A normal completion before the checkpoint receives no note. */
test('runTurn: completion before halfway queues no note', async () => {
  drainLines(STEER_SPOOL);
  await runTurn(lasting(10), 'p', undefined, INPUT, {}, 't1', spy().deliver, statusSpy().send, Date.now() + 1000);
  expect(drainLines(STEER_SPOOL)).toEqual([]);
});

/** A submission nudge continues the same turn and latest token. */
test('runTurn resumes a delivery nudge on the same turn and transcript', async () => {
  const turns: Array<{ id: string; prompt: string; continuity: string | undefined }> = [];
  const harness: Harness = {
    ...scripted([]),
    run: async function* (turn) {
      turns.push({ id: turn.turnID, prompt: turn.prompt, continuity: turn.continuity });
      if (turns.length === 1) yield { kind: 'continuity', token: 'opaque#latest', sessionId: 'session' };
      yield { kind: 'result', ok: true, text: 'private terminal prose' };
    },
  };
  const delivered: string[] = [];
  const result = await runTurn(harness, 'original', 'old-token', INPUT, {}, 'bound-turn', async (id, output) => {
    delivered.push(id);
    expect(output).not.toHaveProperty('result');
    return { nudge: delivered.length === 1 ? '[deliver] call reply' : '' };
  }, statusSpy().send);
  expect(turns).toEqual([
    { id: 'bound-turn', prompt: 'original', continuity: 'old-token' },
    { id: 'bound-turn', prompt: '[deliver] call reply', continuity: 'opaque#latest' },
  ]);
  expect(delivered).toEqual(['bound-turn', 'bound-turn']);
  expect(result.sessionId).toBe('session');
  expect(result.token).toBe('opaque#latest');
});

/**
 * routd records no submission it nudges, so the round it nudged rides the next
 * submission: the turn's record is the sum of both rounds, with the account
 * state of the later one, and names the harness.
 */
test('runTurn carries a nudged round usage into the turn record', async () => {
  const rounds = [
    { codex: { input: 100, output: 10, cache_read: 50, cache_write: 0, cost_cents: 0,
      credits_spent: 2.5, credits_balance: 97.5, window_used_percent: 100, plan_type: 'pro' } },
    { codex: { input: 30, output: 3, cache_read: 20, cache_write: 0, cost_cents: 0,
      credits_spent: 0.5, credits_balance: 97, window_used_percent: 100, plan_type: 'pro' } },
  ];
  let run = 0;
  const harness: Harness = {
    ...scripted([]),
    name: 'codex',
    run: async function* () { yield { kind: 'result', ok: true, text: 'done', usage: rounds[run++] }; },
  };
  const delivered: Array<{ harness?: string; models?: unknown }> = [];
  await runTurn(harness, 'p', undefined, INPUT, {}, 't1', async (_id, output) => {
    delivered.push({ harness: output.harness, models: output.models });
    return { nudge: delivered.length === 1 ? 'deliver' : '' };
  }, statusSpy().send);
  expect(delivered[1]).toEqual({ harness: 'codex', models: { codex: {
    input: 130, output: 13, cache_read: 70, cache_write: 0, cost_cents: 0,
    credits_spent: 3, credits_balance: 97, window_used_percent: 100, plan_type: 'pro',
  } } });
});

/** Silent turns use the same one-shot timer and spool. */
test('runTurn queues the reminder returned by routd on a silent turn', async () => {
  drainLines(STEER_SPOOL);
  let calls = 0;
  await runTurn(lasting(30), 'p', undefined, INPUT, {}, 't1', spy().deliver, async () => ({ remind: ++calls > 1, reminder_after_ms: 1 }));
  expect(calls).toBe(2);
  expect(drainLines(STEER_SPOOL)).toEqual([NUDGE_TEXT]);
});

/** A status acknowledgment arriving after the turn cannot queue a reminder. */
test('runTurn ignores a late timer acknowledgment', async () => {
  drainLines(STEER_SPOOL);
  let release!: (value: { remind: boolean }) => void;
  let calls = 0;
  const ack = new Promise<{ remind: boolean }>(resolve => { release = resolve; });
  await runTurn(lasting(30), 'p', undefined, INPUT, {}, 't1', spy().deliver, async () => {
    calls++;
    return calls === 1 ? { remind: false, reminder_after_ms: 1 } : ack;
  });
  expect(calls).toBe(2);
  release({ remind: true });
  await Promise.resolve();
  await Promise.resolve();
  expect(drainLines(STEER_SPOOL)).toEqual([]);
});

/** A timer reminder remains active across an internal delivery nudge. */
test('runTurn keeps its reminder across delivery nudge attempts', async () => {
  drainLines(STEER_SPOOL);
  let attempts = 0;
  let calls = 0;
  const harness: Harness = {
    ...scripted([]),
    run: async function* () {
      attempts++;
      if (attempts === 2) await new Promise(resolve => setTimeout(resolve, 30));
      yield { kind: 'result', ok: true, text: 'done' };
    },
  };
  await runTurn(harness, 'p', undefined, INPUT, {}, 't1', async () => ({ nudge: attempts === 1 ? 'continue' : '' }), async () => ({ remind: ++calls > 1, reminder_after_ms: 1 }));
  expect(attempts).toBe(2);
  expect(calls).toBe(2);
  expect(drainLines(STEER_SPOOL)).toEqual([NUDGE_TEXT]);
});

/** The progress flag gates fallback text while reminders and delivery remain active. */
test.each([['1', { ARIZUKO_PROGRESS: '1' }], ['empty', { ARIZUKO_PROGRESS: '' }], ['absent', {}]] as const)('fallback status with progress %s', async (flag, env) => {
  drainLines(STEER_SPOOL);
  const sent: SubmitStatusPayload[] = [];
  const d = spy();
  const harness: Harness = {
    ...scripted([]),
    run: async function* () {
      yield { kind: 'status', text: '<status>working</status>' };
      await new Promise(resolve => setTimeout(resolve, 30));
      yield { kind: 'result', ok: true };
    },
  };
  await runTurn(harness, 'p', undefined, INPUT, env, 't1', d.deliver, async payload => {
    sent.push(payload);
    return payload.text ? { remind: false } : sent.filter(item => !item.text).length === 1
      ? { remind: false, reminder_after_ms: 1 } : { remind: true };
  });
  expect(sent.filter(item => item.text)).toEqual(flag === '1' ? [{ turn_id: 't1', text: 'working' }] : []);
  expect(sent.filter(item => !item.text)).toHaveLength(2);
  expect(drainLines(STEER_SPOOL)).toEqual([NUDGE_TEXT]);
  expect(d.deliveries).toHaveLength(1);
});

/** Failed verdicts survive a failed submission and are never submitted twice. */
test('runTurn preserves selected verdict when delivery throws', async () => {
  for (const [terminal, expected] of [[true, 'terminal'], [false, 'retryable'], [undefined, 'retryable']] as const) {
    let calls = 0;
    const result = await runTurn(scripted([{ kind: 'result', ok: false, terminal }]), 'p', undefined, INPUT, {}, 't',
      async () => { calls++; throw new Error('offline'); }, statusSpy().send);
    expect(result.failed).toBe(expected);
    expect(calls).toBe(expected === 'terminal' ? 1 : 0);
  }
  for (const [frames, expected] of [[[], 'retryable'], [[{ kind: 'result', ok: false, retryFresh: true, terminal: false }] as Frame[], 'terminal']] as const) {
    let calls = 0;
    const result = await runTurn(scripted(frames), 'p', undefined, INPUT, {}, 't',
      async () => { calls++; throw new Error('offline'); }, statusSpy().send);
    expect(result.failed).toBe(expected);
    expect(calls).toBe(expected === 'terminal' ? 1 : 0);
  }
});

// BUGS L887: an error nothing classifies exits transient (1); only a harness
// misconfiguration or a canceled turn exits terminal (78).
test('failureExitCode: unclassified is transient, config and cancel are terminal', () => {
  expect(failureExitCode(new Error('Connection dropped (ECONNRESET)'))).toBe(1);
  expect(failureExitCode(new Error('anything else'))).toBe(1);
  expect(failureExitCode(new HarnessConfigError('unknown harness backend x'))).toBe(78);
  expect(failureExitCode(Object.assign(new Error('aborted'), { name: 'AbortError' }))).toBe(78);
});

// The real chassis loop with the real pi harness. Only the `pi` executable is
// fake: a shell script on PATH that prints pi's `--mode json` events (the idiom of
// pi.test.ts). The harness runs in a temp dir because the chassis home,
// /home/node, exists only in the image.
describe('runTurn with the pi harness and a fake pi executable', () => {
  const line = (event: unknown) => JSON.stringify(event);
  const assistant = (extra: Record<string, unknown> = {}) => ({ role: 'assistant', content: [], provider: 'p', model: 'm', ...extra });
  const delta = (text: string) => line({ type: 'message_update', assistantMessageEvent: { type: 'text_delta', contentIndex: 0, delta: text } });
  const ended = (message: unknown) => line({ type: 'message_end', message });

  // `body` is the script after the preamble, which appends this run's argv and its
  // prompt file to $CAPTURE and prints the pi session header.
  async function run(body: string, deliver: (id: string, out: Delivered) => Promise<{ nudge?: string } | void> = async () => {}) {
    const dir = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'pi-chassis-')));
    const capture = path.join(dir, 'capture');
    fs.writeFileSync(path.join(dir, 'pi'), `#!/bin/sh
for a; do last=$a; done
printf 'ARGV %s\\n' "$*" >> "$CAPTURE"
printf 'PROMPT %s\\n' "$(cat "\${last#@}")" >> "$CAPTURE"
printf '%s\\n' '{"type":"session","id":"s-1"}'
${body}
`, { mode: 0o755 });
    const harness = { ...piHarness, run: (turn: Parameters<Harness['run']>[0]) => piHarness.run({ ...turn, cwd: dir }) };
    const deliveries: Array<{ id: string; out: Delivered }> = [];
    const st = statusSpy();
    const result = await runTurn(harness, 'original prompt', undefined, INPUT,
      { PATH: `${dir}:/usr/bin:/bin`, CAPTURE: capture, ARIZUKO_PROGRESS: '1' }, 'turn-1',
      async (id, out) => { deliveries.push({ id, out }); return deliver(id, out); }, st.send);
    const captured = fs.existsSync(capture) ? fs.readFileSync(capture, 'utf8').split('\n') : [];
    return { result, deliveries, status: st.sent,
      argv: captured.filter((l) => l.startsWith('ARGV ')), prompts: captured.filter((l) => l.startsWith('PROMPT ')) };
  }

  let nudged = 0;
  beforeEach(() => { nudged = 0; });

  const printf = (...events: string[]) => events.map((e) => `printf '%s\\n' '${e}'`).join('\n');

  test('a status tag split across stream chunks reaches submit_status only whole', async () => {
    const r = await run(printf(
      line({ type: 'message_start', message: { role: 'assistant' } }),
      delta('<status>one</status> and <sta'), delta('tus>tw'), delta('o</status>'),
      ended(assistant({ content: [{ type: 'text', text: '<status>one</status> and <status>two</status>' }], stopReason: 'stop' })),
    ));
    expect(new Set(r.status)).toEqual(new Set(['one', 'two']));
    expect(r.status.at(-1)).toBe('two');
    expect(r.status.some((s) => s.includes('<') || s === 'tw')).toBe(false);
    expect(r.deliveries).toHaveLength(1);
    expect(r.deliveries[0].out.status).toBe('success');
  });

  // PiTurn hands each completed block on once; the chassis keeps no memory, so a
  // block completed early in a message must not come back on every later delta.
  test('each completed status block is submitted exactly once, in order, whole', async () => {
    const words = Array.from({ length: 6 }, (_, i) => delta(` word${i}`));
    const r = await run(printf(
      line({ type: 'message_start', message: { role: 'assistant' } }),
      delta('<status>one</status>'), ...words,
      delta(' <status>two</status><status>three</status>'), delta(' more <sta'), delta('tus>fo'), delta('ur</status> tail'),
      ended(assistant({ content: [{ type: 'text', text: '<status>one</status> word0 word1 word2 word3 word4 word5 <status>two</status><status>three</status> more <status>four</status> tail' }], stopReason: 'stop' })),
    ));
    expect(r.status).toEqual(['one', 'two', 'three', 'four']);
    expect(r.deliveries).toHaveLength(1);
  });

  test('a new assistant message starts the status memory clean', async () => {
    const msg = (text: string) => [
      line({ type: 'message_start', message: { role: 'assistant' } }),
      delta(text), delta(' tail'),
      ended(assistant({ content: [{ type: 'text', text: `${text} tail` }], stopReason: 'toolUse' })),
    ];
    const r = await run(printf(...msg('<status>same</status>'), ...msg('<status>same</status>')));
    expect(r.status).toEqual(['same', 'same']);
  });

  test('a tool-only completion is a success with no terminal prose', async () => {
    const r = await run(printf(ended(assistant({ stopReason: 'toolUse' }))));
    expect(r.deliveries).toHaveLength(1);
    expect(r.deliveries[0].out.status).toBe('success');
    expect(r.deliveries[0].out.error).toBeUndefined();
    expect(r.deliveries[0].out).not.toHaveProperty('result');
    expect(r.result.failed).toBeUndefined();
    expect(r.status).toEqual([]);
  });

  test('the submit_turn nudge resumes the same session on the same turn and sums usage', async () => {
    const usage = (input: number) => ({ input, output: 1, cacheRead: 0, cacheWrite: 0, cost: { total: 0 } });
    const reply = (text: string, input: number) => printf(ended(assistant({ content: [{ type: 'text', text }], stopReason: 'stop', usage: usage(input) })));
    const r = await run(`case "$*" in
  *"--session s-1"*) ${reply('second', 30)} ;;
  *) ${reply('first', 100)} ;;
esac`, async (_id, _out) => (++nudged === 1 ? { nudge: '[deliver] call reply' } : undefined));
    expect(r.argv).toHaveLength(2);
    expect(r.argv[0]).not.toContain('--session ');
    expect(r.argv[1]).toContain('--session s-1');
    expect(r.prompts).toEqual(['PROMPT original prompt', 'PROMPT [deliver] call reply']);
    expect(r.deliveries.map((d) => d.id)).toEqual(['turn-1', 'turn-1']);
    expect(r.deliveries.map((d) => d.out.status)).toEqual(['success', 'success']);
    expect(r.deliveries.map((d) => d.out.newSessionId)).toEqual(['s-1', 's-1']);
    expect(r.deliveries[1].out.models).toEqual({ 'p/m': { input: 130, output: 2, cache_read: 0, cache_write: 0, cost_cents: 0 } });
    expect(r.result.sessionId).toBe('s-1');
  });

  test('a provider failure fails the run once, without a submission or a nudge', async () => {
    const r = await run(printf(ended(assistant({ stopReason: 'error', errorMessage: '403 Forbidden: no grant for api.example' }))));
    expect(r.deliveries).toHaveLength(0);
    expect(r.result.failedReason).toContain('403 Forbidden');
    expect(r.result.failed).toBe('retryable');
    expect(r.argv).toHaveLength(1);
  });

  test('a pi that exits non-zero without an assistant message fails the run and submits nothing', async () => {
    const r = await run('echo "connect ECONNREFUSED 127.0.0.1:9" >&2\nexit 1');
    expect(r.deliveries).toHaveLength(0);
    expect(r.result.failedReason).toContain('ECONNREFUSED');
    expect(r.result.failed).toBe('retryable');
  });
});

/** A failed delivery ends the turn even after an earlier result was delivered. */
test('runTurn reports a failed delivery without retrying it', async () => {
  for (const count of [1, 2]) {
    let deliveries = 0;
    const deliver = async () => {
      if (++deliveries === count) throw new Error('submit failed');
    };
    const frames = Array.from({ length: count }, () => ({ kind: 'result', ok: true } satisfies Frame));
    const result = await runTurn(scripted(frames),
      'p', undefined, INPUT, {}, 'turn-1', deliver, statusSpy().send);
    expect(result.failed).toBe('retryable');
    expect(result.failedReason).toBe('submit failed');
    expect(deliveries).toBe(count);
  }
});

// BUGS L1130: codex and pi run no Claude Code hook, so ant adds the memory.
describe('withMemory', () => {
  const home = () => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'memory-'));
    fs.mkdirSync(path.join(dir, 'users'));
    fs.mkdirSync(path.join(dir, 'diary'));
    fs.writeFileSync(path.join(dir, 'work.md'), 'Move the database.');
    fs.writeFileSync(path.join(dir, 'users/tg-42.md'), 'Likes short answers.');
    fs.writeFileSync(path.join(dir, 'diary/20261228.md'), '---\nsummary: Ana chose layout B.\n---\n');
    return dir;
  };
  const prompt = '<user id="tg-42" />\n\nhello';
  const configured = process.env.CLAUDE_CONFIG_DIR;
  beforeEach(() => { process.env.CLAUDE_CONFIG_DIR = path.join(import.meta.dir, '..'); });
  afterEach(() => {
    if (configured === undefined) delete process.env.CLAUDE_CONFIG_DIR;
    else process.env.CLAUDE_CONFIG_DIR = configured;
  });

  test('a new task gets work, the person and the diary before the prompt', async () => {
    const text = await withMemory({ manual: 'rendered' }, prompt, undefined, home());
    for (const part of ['Move the database.', 'Likes short answers.', 'Ana chose layout B.']) expect(text).toContain(part);
    expect(text.endsWith(prompt)).toBe(true);
  });
  test('a resumed thread keeps the diary it already read', async () => {
    const text = await withMemory({ manual: 'rendered' }, prompt, 'thread-1', home());
    expect(text).toContain('Move the database.');
    expect(text).not.toContain('Ana chose layout B.');
  });
  test('Claude Code runs the hook itself, and an empty home adds nothing', async () => {
    expect(await withMemory({ manual: 'native' }, prompt, undefined, home())).toBe(prompt);
    expect(await withMemory({ manual: 'rendered' }, prompt, undefined, fs.mkdtempSync(path.join(os.tmpdir(), 'empty-')))).toBe(prompt);
  });
});
