import { expect, test } from 'bun:test';
import fs from 'fs';
import os from 'os';
import path from 'path';
import type { Binding } from './policy.js';
import { renderTaskCommand, runTaskCommand } from './task-command.js';

const home = () => fs.mkdtempSync(path.join(os.tmpdir(), 'task-command-'));
const run = (command: string, dir: string, seen = '', within = 10_000, policy: Binding[] = []) =>
  runTaskCommand(command, seen, { PATH: process.env.PATH! }, dir, Date.now() + within, policy);

/** The first run is a change; after it only another output or exit code is one. */
test('a run is compared with the last one the agent has seen', async () => {
  const dir = home();
  const first = await run('echo up; echo note >&2', dir);
  expect(first).toMatchObject({ exit: 0, changed: true, output: 'up\nnote\n' });
  expect((await run('echo up; echo note >&2', dir, first.seen)).changed).toBe(false);
  expect((await run('echo down', dir, first.seen)).changed).toBe(true);
  expect(await run('echo up; echo note >&2; exit 3', dir, first.seen)).toMatchObject({ exit: 3, changed: true });
});

/** A command past its deadline is killed with its children and reports 137. */
test('a command that hangs ends at the deadline', async () => {
  const started = Date.now();
  expect((await run('sleep 30 & sleep 30', home(), '', 300)).exit).toBe(137);
  expect(Date.now() - started).toBeLessThan(5_000);
});

/** The agent gets the head of a long output, and a change past the cut still counts. */
test('a long output is cut for the agent and compared whole', async () => {
  const dir = home();
  const long = (last: string) => `head -c 70000 /dev/zero | tr '\\0' x; echo ${last}`;
  const first = await run(long('a'), dir);
  expect(first.output.length).toBeLessThan(66_000);
  expect(first.output).toContain('[cut: 70002 bytes in all]');
  expect((await run(long('b'), dir, first.seen)).changed).toBe(true);
});

test('the prompt block names the command, its exit code and its output', () => {
  const block = renderTaskCommand('./check.sh', { exit: 2, changed: true, first: false, output: 'disk 91%', seen: '' });
  expect(block).toContain('has CHANGED since its last run');
  expect(renderTaskCommand('./check.sh', { exit: 0, changed: true, first: true, output: 'disk 40%', seen: '' })).toContain('no earlier output');
  expect(block.startsWith('<task-command exit="2">\n')).toBe(true);
  expect(block.endsWith('<command>./check.sh</command>\n<output>\ndisk 91%\n</output>\n</task-command>')).toBe(true);
});

/** The command passes the rows of a Bash call: a refused one does not run, and the rows after it still do. */
test('the policy rows of a Bash call govern the command', async () => {
  const dir = home();
  const seen: string[] = [];
  const rows: Binding[] = [
    { id: 'gate', event: 'PreToolUse', matcher: 'Bash', run: async (ev) => String(ev.tool_input.command).includes('merge') ? { kind: 'deny', reason: 'no merge' } : { kind: 'allow' } },
    { id: 'after', event: 'PostToolUse', run: async (ev) => { seen.push(String(ev.tool_input.command)); return { kind: 'allow' }; } },
  ];
  expect(await run('touch ran; echo merge', dir, '', 10_000, rows)).toMatchObject({ exit: 126, changed: true, output: 'no merge' });
  expect(fs.existsSync(path.join(dir, 'ran'))).toBe(false);
  expect(await run('touch ran', dir, '', 10_000, rows)).toMatchObject({ exit: 0 });
  expect(seen).toEqual(['touch ran; echo merge', 'touch ran']);
});
