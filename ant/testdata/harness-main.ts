// A subprocess-only harness fixture. The real entrypoint and MCP client run;
// filesystem paths are mapped into the Go test's private temporary directory.
import { mock } from 'bun:test';
import fs from 'fs';
import net from 'net';
import path from 'path';

const root = process.env.VOLUNTARY_FIXTURE_ROOT!;
const source = process.env.VOLUNTARY_FIXTURE_SOURCE!;
const originalFS = { ...fs };
const originalNet = { ...net };
function mapped(value: unknown) {
  if (typeof value !== 'string') return value;
  for (const prefix of ['/run/ipc', '/home/node', '/tmp/arizuko-steer', '/tmp/arizuko-policy', '/tmp/input.json']) {
    if (value === prefix || value.startsWith(prefix + '/')) return root + value;
  }
  return value;
}
const fixtureFS = { ...originalFS };
for (const name of ['existsSync', 'mkdirSync', 'readdirSync', 'readFileSync', 'writeFileSync', 'unlinkSync'] as const) {
  fixtureFS[name] = ((file: unknown, ...args: unknown[]) => Reflect.apply(originalFS[name], originalFS, [mapped(file), ...args])) as never;
}
fixtureFS.renameSync = (from, to) => originalFS.renameSync(mapped(from) as string, mapped(to) as string);
mock.module('fs', () => ({ ...fixtureFS, default: fixtureFS }));

const profile = { continuity: 'native', tools: 'mcp', guard: 'none', steering: 'between-turn', manual: 'rendered', status: 'streaming' };
function adapter(name: string) { return { name, profile, run: async function* (turn: {model?: string; effort?: string; prompt: string; continuity?: string}) {
  if (turn.prompt !== 'test') console.log('PROMPT ' + JSON.stringify(turn.prompt));
  console.log('ADAPTER ' + JSON.stringify({name, model: turn.model, effort: turn.effort}));
  const mode = process.env.VERDICT_FIXTURE;
  if (mode === 'missing' && turn.continuity) { yield { kind: 'result', ok: false, retryFresh: true }; return; }
  if (mode === 'transport') throw Object.assign(new Error('connection reset'), { code: 'ECONNRESET' });
  // Outlives half the run ceiling, so the failure lands after the checkpoint ask.
  if (mode === 'late') await new Promise(resolve => setTimeout(resolve, 300));
  if (mode === 'late') { yield { kind: 'result', ok: false }; return; }
  if (mode === 'unknown') throw new Error('unknown failure');
  if (mode === 'transient') yield { kind: 'result', ok: false, terminal: false };
  else if (mode === 'permanent') yield { kind: 'result', ok: false, terminal: true };
  else if (mode === 'budget') yield { kind: 'result', ok: false, refused: 'budget', text: 'spent' };
  else if (mode === 'opaque') yield { kind: 'result', ok: false };
  else yield { kind: 'result', ok: true };
} }; }
mock.module(path.join(source, 'claude.ts'), () => ({claudeHarness: adapter('claude')}));
mock.module(path.join(source, 'codex.ts'), () => ({codexHarness: adapter('codex')}));
mock.module(path.join(source, 'pi.ts'), () => ({piHarness: adapter('pi')}));
mock.module(path.join(source, 'mcp.ts'), () => ({
 MCP_SOCK: '/run/ipc/gated.sock',
 submitTurn: async (payload: unknown) => { console.log('SUBMIT ' + JSON.stringify(payload)); if (process.env.VERDICT_CALLBACK_FAIL) throw new Error('callback failed'); return {nudge: ''}; },
 submitStatus: async () => ({ remind: false }),
}));

const policy = await import(path.join(source, 'policy.ts'));
const runHook = policy.runHook;
mock.module(path.join(source, 'policy.ts'), () => ({
 ...policy,
 runHook: (home: string, script: string, input: object) => runHook(mapped(home), script, input),
}));

const taskCommand = await import(path.join(source, 'task-command.ts'));
const runTaskCommand = taskCommand.runTaskCommand;
mock.module(path.join(source, 'task-command.ts'), () => ({
 ...taskCommand,
 runTaskCommand: (command: string, seen: string, env: Record<string, string>, home: string, deadline: number, policy: unknown[]) => {
  originalFS.mkdirSync(mapped(home) as string, { recursive: true });
  return runTaskCommand(command, seen, env, mapped(home), deadline, policy);
 },
}));
