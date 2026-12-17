// global-setup: build routd, webd, dashd and the stack launcher, start the
// stack (store container, routd, webd, dashd, stub runed, a front that routes
// like proxyd), and write where it listens for the specs and the teardown.

import { spawn, spawnSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import * as readline from 'node:readline';

const repoRoot = resolve(__dirname, '..', '..');
const binDir = join(repoRoot, 'tmp', 'chatpw');
export const stateFile = join(__dirname, '.test-state.json');

function build(out: string, pkg: string): void {
  const r = spawnSync('go', ['build', '-o', join(binDir, out), pkg], {
    cwd: repoRoot,
    stdio: 'inherit',
    env: { ...process.env, GOWORK: 'off' },
  });
  if (r.status !== 0) throw new Error(`go build ${pkg} → ${r.status}`);
}

export default async function globalSetup(): Promise<void> {
  mkdirSync(binDir, { recursive: true });
  build('routd', './routd/cmd/routd');
  build('webd', './webd');
  build('dashd', './dashd');
  build('stack', './tests/chat-playwright/stack');

  const dataDir = mkdtempSync(join(tmpdir(), 'arizuko-chat-pw-'));
  const child = spawn(
    join(binDir, 'stack'),
    ['-data', dataDir, '-bin', binDir, '-repo', repoRoot],
    { stdio: ['ignore', 'pipe', 'inherit'], env: { ...process.env, GOWORK: 'off' } },
  );
  child.on('exit', (code) => {
    if (code) console.error(`[setup] stack exited ${code}; logs are in ${dataDir}`);
  });

  const ready = await new Promise<{ url: string; token: string }>((res, rej) => {
    const rl = readline.createInterface({ input: child.stdout! });
    rl.on('line', (line) => {
      if (line.startsWith('{')) res(JSON.parse(line));
    });
    child.on('exit', () => rej(new Error(`stack exited before it was ready; logs in ${dataDir}`)));
  });

  writeFileSync(stateFile, JSON.stringify({ pid: child.pid, dataDir, ...ready }));
  process.env.CHAT_BASE_URL = ready.url;
  process.env.CHAT_GUEST_TOKEN = ready.token;
  console.log(`[setup] chat stack at ${ready.url}; logs in ${dataDir}`);
}
