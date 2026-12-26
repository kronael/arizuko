import { expect, it } from 'bun:test';
import http from 'node:http';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

/** A human whose display name matches the assistant reaches routd. */
it('accepts a human with the assistant display name', async () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'whapd-main-'));
  let message = '';
  const router = http.createServer(async (req, res) => {
    if (req.url === '/v1/messages') {
      for await (const chunk of req) message += chunk;
    }
    res.setHeader('Content-Type', 'application/json');
    res.end(JSON.stringify({ ok: true, token: 'registration-token' }));
  });
  await new Promise<void>((resolve) => router.listen(0, '127.0.0.1', resolve));
  const address = router.address();
  if (!address || typeof address === 'string')
    throw new Error('missing address');
  const child = Bun.spawn(['bun', 'run', 'src/main_fixture.test.ts'], {
    env: {
      ...process.env,
      WHAPD_FIXTURE: '1',
      ASSISTANT_NAME: 'Hermes',
      WHAPD_STATE_DIR: dir,
      WHATSAPP_AUTH_DIR: dir,
      ROUTER_URL: `http://127.0.0.1:${address.port}`,
      LISTEN_ADDR: '127.0.0.1:0',
    },
    stdout: 'inherit',
    stderr: 'inherit',
  });
  try {
    for (let i = 0; i < 50 && !message; i++) await Bun.sleep(100);
    expect(JSON.parse(message).id).toBe('human-1');
  } finally {
    child.kill();
    await child.exited;
    router.close();
  }
}, 10000);

/** A reaction remains on disk when routd rejects delivery. */
it('retains a reaction after a router failure', async () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'whapd-reaction-'));
  let received = false;
  const router = http.createServer((req, res) => {
    if (req.url === '/v1/messages') {
      received = true;
      res.writeHead(503).end();
    } else {
      res.setHeader('Content-Type', 'application/json');
      res.end(JSON.stringify({ ok: true, token: 'registration-token' }));
    }
  });
  await new Promise<void>((resolve) => router.listen(0, '127.0.0.1', resolve));
  const address = router.address();
  if (!address || typeof address === 'string')
    throw new Error('missing address');
  const child = Bun.spawn(['bun', 'run', 'src/main_fixture.test.ts'], {
    env: {
      ...process.env,
      WHAPD_FIXTURE: 'reaction',
      WHAPD_STATE_DIR: dir,
      WHATSAPP_AUTH_DIR: dir,
      ROUTER_URL: `http://127.0.0.1:${address.port}`,
      LISTEN_ADDR: '127.0.0.1:0',
    },
    stdout: 'inherit',
    stderr: 'inherit',
  });
  try {
    for (let i = 0; i < 50 && !received; i++) await Bun.sleep(100);
    expect(received).toBe(true);
    const pending = path.join(dir, 'inbound-pending');
    const rows = fs
      .readdirSync(pending)
      .map((f) => JSON.parse(fs.readFileSync(path.join(pending, f), 'utf8')));
    expect(rows.map((row) => row.id)).toContain('target-1:r:👍');
  } finally {
    child.kill();
    await child.exited;
    router.close();
  }
}, 10000);

/** A bot whose link is dead gets a new one through /v1/pair, with no restart. */
it('links again with a code after a logout', async () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'whapd-pair-'));
  fs.writeFileSync(`${dir}/creds.json`, '{"dead":true}');
  fs.writeFileSync(`${dir}/session-old.json`, '{}');
  const router = http.createServer((_, res) => {
    res.setHeader('Content-Type', 'application/json');
    res.end(JSON.stringify({ ok: true, token: 'registration-token' }));
  });
  await new Promise<void>((resolve) => router.listen(0, '127.0.0.1', resolve));
  const probe = http.createServer();
  await new Promise<void>((resolve) => probe.listen(0, '127.0.0.1', resolve));
  const port = (a: ReturnType<typeof router.address>) =>
    (a as { port: number }).port;
  const base = `http://127.0.0.1:${port(probe.address())}`;
  probe.close();
  const child = Bun.spawn(['bun', 'run', 'src/main_fixture.test.ts'], {
    env: {
      ...process.env,
      WHAPD_FIXTURE: 'pair',
      AUTHD_URL: '',
      WHAPD_STATE_DIR: `${dir}/state`,
      WHATSAPP_AUTH_DIR: dir,
      ROUTER_URL: `http://127.0.0.1:${port(router.address())}`,
      LISTEN_ADDR: base.slice('http://'.length),
    },
    stdout: 'inherit',
    stderr: 'inherit',
  });
  const until = async (state: string) => {
    let last = '';
    for (let i = 0; i < 80; i++) {
      last = await fetch(`${base}/v1/pair/status`)
        .then(async (r) => ((await r.json()) as { state: string }).state)
        .catch(() => 'down');
      if (last === state) return;
      await Bun.sleep(50);
    }
    throw new Error(`state is ${last}, want ${state}`);
  };
  try {
    await until('unauthenticated');
    const r = await fetch(`${base}/v1/pair/start`, {
      method: 'POST',
      body: JSON.stringify({ phone: '+420 735 544 891' }),
    });
    expect(await r.json()).toMatchObject({ code: 'ABCD1234' });
    await until('idle');
    expect((await fetch(`${base}/health`)).status).toBe(200);
    expect(JSON.parse(fs.readFileSync(`${dir}/creds.json`, 'utf-8'))).toEqual({
      me: '420735544891',
    });
    expect(fs.existsSync(`${dir}/session-old.json`)).toBe(false);
  } finally {
    child.kill();
    await child.exited;
    router.close();
  }
}, 15_000);
