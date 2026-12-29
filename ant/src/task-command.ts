// task-command.ts — a scheduled task's shell command, run before its prompt. The
// model is called only when the output or the exit code differs from the last run
// that the agent has seen. The command passes the policy rows of a Bash call; a
// refused one does not run and reports the reason with exit code 126.

import { spawn } from 'child_process';
import { createHash } from 'crypto';
import { runRows, type Binding, type ToolEvent } from './policy.js';

export interface TaskCommand {
  exit: number;
  changed: boolean;
  output: string;
  first: boolean;
  // seen is the exit code and output digest; routd keeps it on the task once the
  // agent has dealt with the change, and the next run is compared with it.
  seen: string;
}

const MAX_OUTPUT = 64 * 1024;

const REFUSED = 126;
const KILLED = 137;

async function runShell(command: string, env: Record<string, string>, home: string, deadline: number) {
  // One stream: two pipes would interleave differently on every run.
  const child = spawn('sh', ['-c', `exec 2>&1\n${command}`], { cwd: home, env, stdio: ['ignore', 'pipe', 'ignore'], detached: true });
  const hash = createHash('sha256');
  const head: Buffer[] = [];
  let size = 0;
  child.stdout.on('data', (chunk: Buffer) => {
    hash.update(chunk);
    if (size < MAX_OUTPUT) head.push(chunk.subarray(0, MAX_OUTPUT - size));
    size += chunk.length;
  });
  const stop = setTimeout(() => {
    try {
      process.kill(-child.pid!, 'SIGKILL');
    } catch {
      // the group ended by itself
    }
  }, Math.max(0, deadline - Date.now()));
  const exit = await new Promise<number>((resolve, reject) => {
    child.on('error', reject);
    child.on('close', (code) => resolve(code ?? KILLED));
  }).finally(() => clearTimeout(stop));
  const cut = size > MAX_OUTPUT ? `\n[cut: ${size} bytes in all]` : '';
  return { exit, digest: hash.digest('hex'), output: Buffer.concat(head).toString('utf-8') + cut };
}

export async function runTaskCommand(
  command: string,
  lastSeen: string,
  env: Record<string, string>,
  home: string,
  deadline: number,
  policy: Binding[],
): Promise<TaskCommand> {
  const call = { tool_name: 'Bash', tool_input: { command }, tool_use_id: 'task-command', session_id: '', cwd: home };
  const gate = await runRows(policy, 'PreToolUse', { ...call, hook_event_name: 'PreToolUse' } satisfies ToolEvent);
  const run = gate.kind === 'deny'
    ? { exit: REFUSED, digest: createHash('sha256').update(gate.reason).digest('hex'), output: gate.reason }
    : await runShell(command, env, home, deadline);
  await runRows(policy, 'PostToolUse', { ...call, hook_event_name: 'PostToolUse', tool_response: { exit: run.exit } } satisfies ToolEvent);

  const seen = `${run.exit} ${run.digest}`;
  return { exit: run.exit, changed: seen !== lastSeen, first: lastSeen === '', output: run.output, seen };
}

export function renderTaskCommand(command: string, run: TaskCommand): string {
  // The agent cannot see the last output, so without this it looks for one.
  const why = run.first
    ? 'This is the first run of the task\'s command. There is no earlier output to compare with.'
    : 'The output or the exit code of the task\'s command has CHANGED since its last run. Do now what the task asks for on a change.';
  return `<task-command exit="${run.exit}">\n${why}\n<command>${command}</command>\n<output>\n${run.output}\n</output>\n</task-command>`;
}
