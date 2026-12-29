// global-setup: build dashd + seed binary if missing, mint a fresh
// DATA_DIR, seed it, spawn dashd, write context (PID, DATA_DIR, port)
// to a state file for global-teardown.

import { spawn, spawnSync } from 'node:child_process';
import { mkdtempSync, writeFileSync, existsSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import * as net from 'node:net';
import * as readline from 'node:readline';
import { startStubUpstream } from './stub-upstream';

const repoRoot = resolve(__dirname, '..', '..');
const seedBin = join(repoRoot, 'tmp', 'dashd-seed');
const dashdBin = join(repoRoot, 'tmp', 'dashd-bin');
const routdBin = join(repoRoot, 'tmp', 'dashd-routd');
const storeBin = join(repoRoot, 'tmp', 'dashd-store');
const authdBin = join(repoRoot, 'tmp', 'dashd-authd');
const stateFile = join(__dirname, '.test-state.json');

function run(
  cmd: string,
  args: string[],
  cwd: string,
  env: NodeJS.ProcessEnv = process.env,
): void {
  const r = spawnSync(cmd, args, { cwd, stdio: 'inherit', env });
  if (r.status !== 0) throw new Error(`${cmd} ${args.join(' ')} → ${r.status}`);
}

async function freePort(): Promise<number> {
  return new Promise((res, rej) => {
    const s = net.createServer();
    s.listen(0, '127.0.0.1', () => {
      const port = (s.address() as net.AddressInfo).port;
      s.close(() => res(port));
    });
    s.on('error', rej);
  });
}

// start spawns a daemon and copies its output to the suite's under its name.
function start(name: string, bin: string, env: NodeJS.ProcessEnv, cwd: string) {
  const child = spawn(bin, [], { env, cwd, stdio: ['ignore', 'pipe', 'pipe'] });
  child.stdout!.on('data', (b) => process.stdout.write(`[${name}] ${b}`));
  child.stderr!.on('data', (b) => process.stdout.write(`[${name}] ${b}`));
  return child;
}

async function waitHealth(url: string, timeoutMs = 5000): Promise<void> {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    try {
      const r = await fetch(url);
      if (r.ok) return;
    } catch {
      /* not ready */
    }
    await new Promise((r) => setTimeout(r, 100));
  }
  throw new Error(`health timeout: ${url}`);
}

export default async function globalSetup(): Promise<void> {
  // Always rebuild; Go's incremental compiler makes this fast (<200 ms
  // when nothing changed) and avoids "stale binary" surprises when the
  // suite is run after editing seed/main.go or dashd handlers.
  console.log('[setup] building seed binary');
  run(
    'go',
    ['build', '-o', seedBin, './tests/dashd-playwright/seed/'],
    repoRoot,
  );
  console.log('[setup] building dashd binary');
  run('go', ['build', '-o', dashdBin, './dashd'], repoRoot);
  run('go', ['build', '-o', routdBin, './routd/cmd/routd'], repoRoot);
  run('go', ['build', '-o', storeBin, './tests/dashd-playwright/store/'], repoRoot);
  run('go', ['build', '-o', authdBin, './authd'], repoRoot);

  // The store endpoint (the store tests' own container). Its environment goes
  // to the seed and to dashd; the teardown stops it with the rest.
  const store = spawn(storeBin, [], { stdio: ['ignore', 'pipe', 'inherit'] });
  const storeEnv = await new Promise<Record<string, string>>((res, rej) => {
    const rl = readline.createInterface({ input: store.stdout! });
    rl.on('line', (line) => {
      if (line.startsWith('{')) res(JSON.parse(line));
    });
    store.on('exit', () => rej(new Error('store exited before it was ready')));
  });
  Object.assign(process.env, storeEnv);

  const dataDir = mkdtempSync(join(tmpdir(), 'arizuko-dashd-pw-'));
  console.log(`[setup] DATA_DIR=${dataDir}`);
  run(seedBin, ['-data', dataDir], repoRoot, process.env);

  // The sibling daemons dashd proxies to. See stub-upstream.ts for why they
  // are stubbed rather than booted.
  const stub = await startStubUpstream();
  console.log(`[setup] stub upstream at ${stub.url}`);

  // The real routd: it owns the groups, routes, tasks, messages and grants the
  // pages read. The stub answers only what a fixture must control and passes
  // the rest on.
  const routdPort = await freePort();
  const routdURL = `http://127.0.0.1:${routdPort}`;
  const routd = spawn(routdBin, [], {
    env: {
      ...process.env,
      DATA_DIR: dataDir,
      HOST_DATA_DIR: dataDir,
      HOST_APP_DIR: repoRoot,
      ARIZUKO_DEV: 'true',
      LISTEN_ADDR: `127.0.0.1:${routdPort}`,
      RUNED_URL: stub.url,
      SECRETS_KEY: 'playwrightplaywrightplaywright12',
    },
    cwd: dataDir,
    stdio: ['ignore', 'pipe', 'pipe'],
  });
  routd.stdout!.on('data', (b) => process.stdout.write(`[routd] ${b}`));
  routd.stderr!.on('data', (b) => process.stdout.write(`[routd] ${b}`));
  await waitHealth(`${routdURL}/health`, 20000);
  process.env.DASHD_ROUTD_URL = routdURL;

  // authd serves its own /dash/authd/ page behind the transit guard, which
  // admits only a request carrying proxyd's service token. The harness mints
  // that token the way proxyd does.
  const serviceKey = 'playwright-proxyd-service-key';
  const authdPort = await freePort();
  const authdURL = `http://127.0.0.1:${authdPort}`;
  const authd = start('authd', authdBin, {
    ...process.env,
    DATA_DIR: dataDir,
    HOST_DATA_DIR: dataDir,
    LISTEN_ADDR: `127.0.0.1:${authdPort}`,
    AUTHD_SERVICE_KEYS: `service:proxyd=${serviceKey}`,
  }, dataDir);
  await waitHealth(`${authdURL}/health`, 20000);
  const minted = await fetch(`${authdURL}/v1/service-token`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${serviceKey}` },
    body: JSON.stringify({ daemon: 'proxyd' }),
  });
  if (!minted.ok) throw new Error(`mint the transit bearer: ${minted.status}`);
  process.env.DASHD_TRANSIT_BEARER = (await minted.json()).token;
  process.env.DASHD_AUTHD_URL = authdURL;

  const port = await freePort();
  const baseURL = `http://127.0.0.1:${port}`;
  const env = {
    ...process.env,
    DATA_DIR: dataDir,
    HOST_DATA_DIR: dataDir,
    HOST_APP_DIR: repoRoot,
    ARIZUKO_DEV: 'true',
    DASH_PORT: `:${port}`,
    // 32 bytes of key material. Without it dashd refuses to write a secret in
    // plaintext and every /dash/me/secrets write test failed on a 500 that had
    // nothing to do with the surface under test.
    SECRETS_KEY: 'playwrightplaywrightplaywright12',
    ROUTER_URL: stub.url,
    RUNED_URL: stub.url,
    PROXYD_URL: stub.url,
    ONBOD_URL: stub.url,
    // AUTHD_URL is deliberately NOT set. It is the switch that builds dashd's
    // key set, and a non-nil key set turns `guard` on — every request would
    // then need the service:proxyd transit bearer and the whole suite would see
    // 303 /auth/login. authd's own page runs with its guard on.
  };
  const child = spawn(dashdBin, [], {
    env,
    cwd: dataDir,
    stdio: ['ignore', 'pipe', 'pipe'],
  });
  child.stdout!.on('data', (b) => process.stdout.write(`[dashd] ${b}`));
  child.stderr!.on('data', (b) => process.stdout.write(`[dashd] ${b}`));
  child.on('exit', (code) => {
    if (code !== 0 && code !== null)
      console.error(`[setup] dashd exited ${code}`);
  });

  await waitHealth(`${baseURL}/health`);
  console.log(`[setup] dashd up at ${baseURL}`);

  writeFileSync(
    stateFile,
    JSON.stringify({
      pid: child.pid,
      storePid: store.pid,
      routdPid: routd.pid,
      authdPid: authd.pid,
      dataDir,
      port,
      baseURL,
      stubURL: stub.url,
    }),
  );
  process.env.DASHD_BASE_URL = baseURL;
  process.env.DASHD_DATA_DIR = dataDir;
  process.env.DASHD_STUB_URL = stub.url;
}
