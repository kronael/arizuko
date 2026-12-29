import { expect, it } from 'bun:test';
import http from 'node:http';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import type { RouterMessage } from './inbound';

// Runs whapd over these library events until the router has `count` messages,
// and returns them with what the inbound ledger still holds.
async function deliver(
  events: [string, unknown][],
  count: number,
  { pairs = [] as { lid: string; pn: string }[], status = 200 } = {},
) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'whapd-main-'));
  const received: RouterMessage[] = [];
  const router = http.createServer(async (req, res) => {
    let body = '';
    for await (const chunk of req) body += chunk;
    if (req.url === '/v1/messages') {
      received.push(JSON.parse(body));
      res.statusCode = status;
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
      WHAPD_FIXTURE: 'events',
      WHAPD_FIXTURE_EVENTS: JSON.stringify(events),
      WHAPD_FIXTURE_PAIRS: JSON.stringify(pairs),
      AUTHD_URL: '',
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
    for (let i = 0; i < 50 && received.length < count; i++)
      await Bun.sleep(100);
    const pending = path.join(dir, 'inbound-pending');
    const held: RouterMessage[] = fs
      .readdirSync(pending)
      .map((f) => JSON.parse(fs.readFileSync(path.join(pending, f), 'utf8')));
    return { received, held };
  } finally {
    child.kill();
    await child.exited;
    router.close();
  }
}

function upsert(...messages: object[]): [string, unknown] {
  return ['messages.upsert', { messages }];
}

/** A human whose display name matches the assistant reaches routd. */
it('accepts a human with the assistant display name', async () => {
  const { received } = await deliver(
    [
      upsert({
        key: { remoteJid: 'human@s.whatsapp.net', id: 'human-1' },
        pushName: 'Hermes',
        message: { conversation: 'hello' },
      }),
    ],
    1,
  );
  expect(received.map((m) => m.id)).toEqual(['human-1']);
}, 10000);

/** A reaction remains on disk when routd rejects delivery. */
it('retains a reaction after a router failure', async () => {
  const { held } = await deliver(
    [
      [
        'messages.reaction',
        [
          {
            key: { remoteJid: 'human@s.whatsapp.net', id: 'target-1' },
            reaction: {
              text: '👍',
              key: { remoteJid: 'human@s.whatsapp.net', id: 'reaction-1' },
            },
          },
        ],
      ],
    ],
    1,
    { status: 503 },
  );
  expect(held.map((row) => row.id)).toContain('reaction-1');
}, 10000);

/** A message named by private id alone joins the chat of the stored phone number, without the device part. */
it('keeps one chat per person when a message lacks the phone number', async () => {
  const { received } = await deliver(
    [
      upsert(
        {
          key: { remoteJid: '111@lid', id: 'direct' },
          message: { conversation: 'hi' },
        },
        {
          key: { remoteJid: '1-2@g.us', participant: '111@lid', id: 'group' },
          message: { conversation: 'hi' },
        },
        {
          key: { remoteJid: '999@lid', id: 'unknown' },
          message: { conversation: 'hi' },
        },
      ),
    ],
    3,
    { pairs: [{ lid: '111@lid', pn: '222@s.whatsapp.net' }] },
  );
  expect(received.map((m) => [m.chat_jid, m.sender])).toEqual([
    ['whatsapp:222@s.whatsapp.net', 'whatsapp:222@s.whatsapp.net'],
    ['whatsapp:1-2@g.us', 'whatsapp:222@s.whatsapp.net'],
    ['whatsapp:999@lid', 'whatsapp:999@lid'],
  ]);
}, 10000);

/** Text and media inside a disappearing, view-once or captioned-file wrapper reach routd. */
it('reads a wrapped message like a bare one', async () => {
  const image = { mimetype: 'image/jpeg' };
  const wrapped = {
    text: { ephemeralMessage: { message: { conversation: 'soon gone' } } },
    image: { ephemeralMessage: { message: { imageMessage: image } } },
    once: { viewOnceMessageV2: { message: { imageMessage: image } } },
    file: {
      documentWithCaptionMessage: {
        message: {
          documentMessage: {
            fileName: 'bill.pdf',
            mimetype: 'application/pdf',
            caption: 'the bill',
          },
        },
      },
    },
  };
  const { received } = await deliver(
    [
      upsert(
        ...Object.entries(wrapped).map(([id, message]) => ({
          key: { remoteJid: 'human@s.whatsapp.net', id },
          message,
        })),
      ),
    ],
    4,
  );
  expect(
    received.map((m) => [m.id, m.content, m.attachment_mime, !!m.attachment]),
  ).toEqual([
    ['text', 'soon gone', undefined, false],
    ['image', '[Image]', 'image/jpeg', true],
    ['once', '[Image]', 'image/jpeg', true],
    ['file', 'the bill', 'application/pdf', true],
  ]);
}, 10000);

// Starts whapd over the pair fixture with these credentials in its auth dir.
async function startPairing(creds: string, env: Record<string, string> = {}) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'whapd-pair-'));
  fs.writeFileSync(`${dir}/creds.json`, creds);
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
      ...env,
    },
    stdout: 'inherit',
    stderr: 'inherit',
  });
  const until = async (want: string, read: () => Promise<string>) => {
    let last = '';
    for (let i = 0; i < 80; i++) {
      last = await read().catch(() => 'down');
      if (last === want) return;
      await Bun.sleep(50);
    }
    throw new Error(`got ${last}, want ${want}`);
  };
  return {
    dir,
    state: (want: string) =>
      until(want, async () => {
        const r = await fetch(`${base}/v1/pair/status`);
        return ((await r.json()) as { state: string }).state;
      }),
    health: (want: number) =>
      until(String(want), async () =>
        String((await fetch(`${base}/health`)).status),
      ),
    pair: async () => {
      const r = await fetch(`${base}/v1/pair/start`, {
        method: 'POST',
        body: JSON.stringify({ phone: '+420 735 544 891' }),
      });
      return (await r.json()) as { code: string };
    },
    stop: async () => {
      child.kill();
      await child.exited;
      router.close();
    },
  };
}

/** A bot whose link is dead gets a new one through /v1/pair, with no restart. */
it('links again with a code after a logout', async () => {
  const whapd = await startPairing('{"dead":true}');
  const { dir } = whapd;
  try {
    await whapd.state('unauthenticated');
    expect(await whapd.pair()).toMatchObject({ code: 'ABCD1234' });
    await whapd.state('idle');
    await whapd.health(200);
    expect(JSON.parse(fs.readFileSync(`${dir}/creds.json`, 'utf-8'))).toEqual({
      me: '420735544891',
    });
    expect(fs.existsSync(`${dir}/session-old.json`)).toBe(false);
  } finally {
    await whapd.stop();
  }
}, 15_000);

/** Replacing a working link opens one new connection, and health reads down until that one is open. */
it('replaces a working link with exactly one new connection', async () => {
  const whapd = await startPairing('{"me":"420000000000"}', {
    WHAPD_FIXTURE_OPEN_MS: '500',
  });
  try {
    await whapd.health(200);
    await whapd.pair();
    await whapd.health(503);
    await whapd.health(200);
    // Longer than the 3 s wait before a first reconnect.
    await Bun.sleep(3600);
    const connections = fs
      .readFileSync(`${whapd.dir}/state/connections`, 'utf-8')
      .split('\n')
      .filter((dir) => dir === whapd.dir);
    expect(connections).toHaveLength(2);
    expect(JSON.parse(fs.readFileSync(`${whapd.dir}/creds.json`, 'utf-8')).me).toBe(
      '420735544891',
    );
    await whapd.health(200);
  } finally {
    await whapd.stop();
  }
}, 20_000);
