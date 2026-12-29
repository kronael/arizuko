import { test, expect } from 'bun:test';
import { mkdirSync, mkdtempSync, writeFileSync } from 'fs';
import { tmpdir } from 'os';
import path from 'path';

async function run(doc?: string, mode?: string, callbackFail = false, ceiling = '2400000', input: object = {}, files: Record<string, string> = {}) {
 const root = mkdtempSync(path.join(tmpdir(), 'harness-'));
 mkdirSync(path.join(root, 'home/node/diary'), { recursive: true });
 for (const [name, text] of Object.entries(files)) writeFileSync(path.join(root, 'home/node', name), text);
 const env: Record<string, string> = { ...process.env as Record<string,string>, VOLUNTARY_FIXTURE_ROOT: root, VOLUNTARY_FIXTURE_SOURCE: import.meta.dir, ARIZUKO_BACKEND:'claude', ARIZUKO_MODEL:'default-model', ARIZUKO_EFFORT:'high', CLAUDE_CONFIG_DIR: path.join(import.meta.dir, '..') };
 env.ARIZUKO_QUERY_TIMEOUT_MS = ceiling;
 if (mode) env.VERDICT_FIXTURE = mode;
 if (callbackFail) env.VERDICT_CALLBACK_FAIL = '1';
 if (doc !== undefined) env.ARIZUKO_HARNESS = doc; else delete env.ARIZUKO_HARNESS;
 const child = Bun.spawn(['bun', '--preload', path.join(import.meta.dir, '../testdata/harness-main.ts'), path.join(import.meta.dir, 'index.ts')], {env, stdin:'pipe', stdout:'pipe', stderr:'pipe'});
 child.stdin.write(JSON.stringify({ prompt: 'test', groupFolder: 'team', ...input })); child.stdin.end();
 const output = await new Response(child.stdout).text();
 return {output, code:await child.exited};
}

test('invalid harness submits terminal failure before any adapter', async () => {
 for (const value of ['', 'null', '[]', '{}', '{"backend":"unknown"}', '{"backend":1}', '{"backend":"claude","effort":"bad"}', '{"backend":"claude","extra":1}']) {
  const result = await run(value);
  expect(result.code).toBe(78); expect(result.output).toContain('"status":"error"'); expect(result.output).not.toContain('ADAPTER ');
 }
});

test('harness document replaces all defaults at the adapter', async () => {
 for (const backend of ['claude', 'codex', 'pi']) {
  const result = await run(JSON.stringify({backend}));
  expect(result.code).toBe(0); expect(result.output).toContain(`ADAPTER {"name":"${backend}"}`);
 }
 const result = await run();
 expect(result.output).toContain('ADAPTER {"name":"claude","model":"default-model","effort":"high"}');
});

test('missing prompt fails before starting a turn', async () => {
 const child = Bun.spawn(['bun', path.join(import.meta.dir, 'index.ts')], {stdin:'pipe', stdout:'pipe', stderr:'pipe'});
 child.stdin.write('{}'); child.stdin.end();
 const stderr = await new Response(child.stderr).text();
 expect(await child.exited).toBe(78);
 expect(stderr).toContain('prompt must be a string');
});

/** A retryable failure submits nothing, so the exit code alone reaches routd and it retries; a terminal one submits once. */
test('failure verdict controls exit and submission', async () => {
 for (const [mode, code, submits] of [['unknown', 1, 0], ['transport', 1, 0], ['opaque', 1, 0], ['transient', 1, 0], ['permanent', 78, 1]] as const) {
  const result = await run(undefined, mode);
  expect(result.code).toBe(code);
  expect(result.output.match(/SUBMIT /g) ?? []).toHaveLength(submits);
 }
});

/** A retryable failure past the checkpoint ask still fails the process, so routd retries it. */
test('late retryable failure exits as a failure', async () => {
 const result = await run(undefined, 'late', false, '400');
 expect(result.code).toBe(1);
 expect(result.output).not.toContain('SUBMIT ');
});

/** A failed callback cannot replace a terminal process verdict. */
test('callback failure preserves the terminal verdict', async () => {
 const result = await run(undefined, 'permanent', true);
 expect(result.code).toBe(78);
 expect(result.output.match(/SUBMIT /g)).toHaveLength(1);
});

/** A failed submission ends a successful harness run without submitting twice. */
test('successful result with failed submission fails the process once', async () => {
 const result = await run(undefined, undefined, true);
 expect(result.code).toBe(1);
 expect(result.output.match(/SUBMIT /g)).toHaveLength(1);
});

/** A scheduled command reaches the model only when its outcome is new; every turn reports the outcome it compared. */
test('a task command wakes the model on a change only', async () => {
 const task = (command: string, commandSeen = '', mode?: string) => run(undefined, mode, false, '2400000', { command, commandSeen });
 expect((await task('echo up', '', 'budget')).output).toContain('"status":"budget"');
 const first = await task('echo up');
 expect(first.output).toContain('PROMPT "test\\n\\n<task-command exit=\\"0\\">');
 const seen = first.output.match(/"command":{"exit":0,"changed":true,"seen":"(0 [0-9a-f]{64})"}/)![1];
 const same = await task('echo up', seen);
 expect(same.code).toBe(0);
 expect(same.output).not.toContain('ADAPTER ');
 expect(same.output).toContain(`"status":"success","command":{"exit":0,"changed":false,"seen":"${seen}"}`);
 expect((await task('echo up; exit 4', seen)).output).toContain('"command":{"exit":4,"changed":true');
});

/** routd names a session before the harness has one, so the first turn of a topic resumes nothing and still has to read the diary. */
test('a first turn under a named session gets the diary', async () => {
 const files = { 'diary/20261228.md': '---\nsummary: Ana chose layout B.\n---\n' };
 const first = await run(undefined, 'missing', false, '2400000', { sessionId: 'named-by-routd' }, files);
 expect(first.code).toBe(0);
 expect(first.output.match(/PROMPT .*Ana chose layout B/g) ?? []).toHaveLength(1);
 const resumed = await run(undefined, undefined, false, '2400000', { sessionId: 'known' }, files);
 expect(resumed.output).not.toContain('Ana chose layout B.');
});
