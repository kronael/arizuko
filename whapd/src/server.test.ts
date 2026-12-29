import { describe, expect, it, beforeAll, afterAll } from 'bun:test';
import { SignJWT, createLocalJWKSet, exportJWK, generateKeyPair } from 'jose';
import { WhapdBot, type SocketBuilder } from './bot';
import { startServer } from './server';
import { extractReplyMeta } from './reply';
import type { WAMessage } from '@whiskeysockets/baileys';

// Minimal WASocket stub
function makeStub() {
  const calls: { method: string; args: unknown[] }[] = [];
  const sock = {
    sendMessage: (...args: unknown[]) => {
      calls.push({ method: 'sendMessage', args });
      return Promise.resolve({});
    },
    sendPresenceUpdate: (...args: unknown[]) => {
      calls.push({ method: 'sendPresenceUpdate', args });
      return Promise.resolve();
    },
  } as any;
  return { sock, calls };
}

const PORT = 19123;
const BASE = `http://127.0.0.1:${PORT}`;

let server: ReturnType<typeof startServer>;
let stub = makeStub();
let connected = true;
let typingCalls: { jid: string; on: boolean }[] = [];
let lastInboundAt = Math.floor(Date.now() / 1000);

// ES256 routd-token harness: sign service:routd JWTs against a local keypair and
// gate the server on a createLocalJWKSet verifier (same shape as the production
// RemoteJWKSet). routdToken is the only credential the gate admits.
let signKey: CryptoKey;
let routdToken = '';

async function signToken(
  sub: string,
  typ: string,
  claims: { aud?: string } = {},
): Promise<string> {
  return new SignJWT({ typ, ...claims })
    .setProtectedHeader({ alg: 'ES256' })
    .setSubject(sub)
    .setIssuer('authd')
    .setIssuedAt()
    .setExpirationTime('5m')
    .sign(signKey);
}

beforeAll(async () => {
  const { publicKey, privateKey } = await generateKeyPair('ES256', {
    extractable: true,
  });
  signKey = privateKey;
  const jwk = await exportJWK(publicKey);
  const verifier = createLocalJWKSet({ keys: [{ ...jwk, alg: 'ES256' }] });
  routdToken = await signToken('service:routd', 'service');
  server = startServer(
    `:${PORT}`,
    verifier,
    () => stub.sock,
    () => connected,
    (jid, on) => {
      typingCalls.push({ jid, on });
    },
    () => lastInboundAt,
  );
});

afterAll(() => {
  server.close();
});

function auth() {
  return { Authorization: `Bearer ${routdToken}` };
}

/** Invalid JSON and invalid fields return 400 without stopping the server. */
it('rejects invalid JSON request bodies', async () => {
  for (const [route, body] of [
    ['/typing', '{'],
    ['/typing', 'null'],
    ['/typing', '[]'],
    ['/typing', '{}'],
    ['/typing', '{"chat_jid":123,"on":true}'],
    ['/typing', '{"chat_jid":"x","on":"yes"}'],
    ['/send', '{"chat_jid":"x"}'],
    ['/like', '{"chat_jid":"x","target_id":4}'],
    ['/delete', '{}'],
    ['/edit', '{"chat_jid":"x","target_id":"y"}'],
    ['/forward', '{"target_jid":"x"}'],
  ]) {
    const r = await fetch(`${BASE}${route}`, {
      method: 'POST',
      headers: auth(),
      body,
    });
    expect(r.status).toBe(400);
  }
});

describe('GET /health', () => {
  it('returns ok without auth when connected', async () => {
    connected = true;
    const r = await fetch(`${BASE}/health`);
    expect(r.status).toBe(200);
    const b = await r.json();
    expect(b.status).toBe('ok');
    expect(b.name).toBe('whatsapp');
  });

  it('returns 503 disconnected when session not connected (e.g. QR pending)', async () => {
    connected = false;
    const r = await fetch(`${BASE}/health`);
    expect(r.status).toBe(503);
    const b = await r.json();
    expect(b.status).toBe('disconnected');
    expect(b.name).toBe('whatsapp');
    connected = true;
  });

  // A quiet chat is not a dead link: chanlib's Go adapters answer 200 `stale`,
  // and a reader of the status code alone must see the same verdict here.
  it('returns 200 stale when inbound has not flowed within the threshold', async () => {
    connected = true;
    lastInboundAt = Math.floor(Date.now() / 1000) - 10 * 60;
    const r = await fetch(`${BASE}/health`);
    expect(r.status).toBe(200);
    const b = await r.json();
    expect(b.status).toBe('stale');
    expect(typeof b.stale_seconds).toBe('number');
    lastInboundAt = Math.floor(Date.now() / 1000);
  });
});

describe('auth gate', () => {
  it('rejects missing token', async () => {
    const r = await fetch(`${BASE}/send`, {
      method: 'POST',
      body: '{}',
      headers: { 'Content-Type': 'application/json' },
    });
    expect(r.status).toBe(401);
  });

  it('rejects a non-JWT bearer', async () => {
    const r = await fetch(`${BASE}/send`, {
      method: 'POST',
      body: '{}',
      headers: {
        'Content-Type': 'application/json',
        Authorization: 'Bearer wrong',
      },
    });
    expect(r.status).toBe(401);
  });

  it('rejects a valid ES256 token whose sub is not service:routd', async () => {
    const wrongSub = await signToken('service:teled', 'service');
    const r = await fetch(`${BASE}/send`, {
      method: 'POST',
      body: '{}',
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${wrongSub}`,
      },
    });
    expect(r.status).toBe(401);
  });

  it('rejects a service:routd-sub token whose typ is not service', async () => {
    const wrongTyp = await signToken('service:routd', 'user');
    const r = await fetch(`${BASE}/send`, {
      method: 'POST',
      body: '{}',
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${wrongTyp}`,
      },
    });
    expect(r.status).toBe(401);
  });

  it('/send refuses a token made for another service', async () => {
    const otherService = await signToken('service:routd', 'service', {
      aud: 'webd',
    });
    const r = await fetch(`${BASE}/send`, {
      method: 'POST',
      body: '{}',
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${otherService}`,
      },
    });
    expect(r.status).toBe(401);
  });

  it('admits service:dashd on the pair endpoints and nowhere else', async () => {
    const dashd = {
      Authorization: `Bearer ${await signToken('service:dashd', 'service')}`,
    };
    const status = (path: string, method: string) =>
      fetch(`${BASE}${path}`, { method, headers: dashd }).then((r) => r.status);
    // 501: past the gate, and this server has no pair flow
    expect(await status('/v1/pair/status', 'GET')).toBe(501);
    expect(await status('/v1/pair/start', 'POST')).toBe(501);
    expect(await status('/send', 'POST')).toBe(401);
    const r = await fetch(`${BASE}/v1/pair/status`, { headers: auth() });
    expect(r.status).toBe(401);
  });

  it('admits a valid service:routd ES256 token', async () => {
    connected = true;
    stub = makeStub();
    const r = await fetch(`${BASE}/typing`, {
      method: 'POST',
      body: JSON.stringify({ chat_jid: 'whatsapp:1', on: false }),
      headers: { 'Content-Type': 'application/json', ...auth() },
    });
    expect(r.status).toBe(200);
  });
});

describe('POST /send', () => {
  it('returns 502 when not connected', async () => {
    connected = false;
    const r = await fetch(`${BASE}/send`, {
      method: 'POST',
      body: JSON.stringify({ chat_jid: 'whatsapp:12345', content: 'hello' }),
      headers: { 'Content-Type': 'application/json', ...auth() },
    });
    expect(r.status).toBe(502);
    const b = await r.json();
    expect(b.ok).toBe(false);
    connected = true;
  });

  it('sends when connected', async () => {
    stub = makeStub();
    const r = await fetch(`${BASE}/send`, {
      method: 'POST',
      body: JSON.stringify({ chat_jid: 'whatsapp:12345', content: 'hello' }),
      headers: { 'Content-Type': 'application/json', ...auth() },
    });
    expect(r.status).toBe(200);
    const b = await r.json();
    expect(b.ok).toBe(true);
    expect(b.queued).toBeUndefined();
    expect(stub.calls.some((c) => c.method === 'sendMessage')).toBe(true);
  });
});

/** Truncated file streams return 502 without an unhandled error or a send. */
it('rejects truncated multipart uploads', async () => {
  stub = makeStub();
  connected = true;
  for (const route of ['/send-file', '/send-voice']) {
    const r = await fetch(`${BASE}${route}`, {
      method: 'POST',
      headers: {
        ...auth(),
        'Content-Type': 'multipart/form-data; boundary=broken',
      },
      body: '--broken\r\nContent-Disposition: form-data; name="file"; filename="x.ogg"\r\n\r\ntruncated',
    });
    expect(r.status).toBe(502);
    expect((await r.json()).error).toContain('Unexpected end of form');
  }
  expect(stub.calls).toHaveLength(0);
  expect((await fetch(`${BASE}/health`)).status).toBe(200);
});

describe('POST /send-file', () => {
  it('returns 502 when not connected', async () => {
    connected = false;
    const fd = new globalThis.FormData();
    fd.append('chat_jid', 'whatsapp:12345');
    fd.append('filename', 'photo.jpg');
    fd.append('file', new Blob(['data']), 'photo.jpg');
    const r = await fetch(`${BASE}/send-file`, {
      method: 'POST',
      body: fd,
      headers: { ...auth() },
    });
    expect(r.status).toBe(502);
    connected = true;
  });

  it('sends image file when connected', async () => {
    stub = makeStub();
    const fd = new globalThis.FormData();
    fd.append('chat_jid', 'whatsapp:12345');
    fd.append('filename', 'photo.jpg');
    fd.append('file', new Blob(['imgdata']), 'photo.jpg');
    const r = await fetch(`${BASE}/send-file`, {
      method: 'POST',
      body: fd,
      headers: { ...auth() },
    });
    expect(r.status).toBe(200);
    const b = await r.json();
    expect(b.ok).toBe(true);
    const call = stub.calls.find((c) => c.method === 'sendMessage');
    expect(call).toBeTruthy();
  });

  it('returns 400 when chat_jid missing', async () => {
    const fd = new globalThis.FormData();
    fd.append('filename', 'photo.jpg');
    fd.append('file', new Blob(['data']), 'photo.jpg');
    const r = await fetch(`${BASE}/send-file`, {
      method: 'POST',
      body: fd,
      headers: { ...auth() },
    });
    expect(r.status).toBe(400);
  });
});

describe('POST /typing', () => {
  it('forwards on=true to setTyping with normalized jid', async () => {
    typingCalls = [];
    const r = await fetch(`${BASE}/typing`, {
      method: 'POST',
      body: JSON.stringify({ chat_jid: 'whatsapp:12345', on: true }),
      headers: { 'Content-Type': 'application/json', ...auth() },
    });
    expect(r.status).toBe(200);
    expect(typingCalls).toEqual([{ jid: '12345@s.whatsapp.net', on: true }]);
  });

  it('forwards on=false to setTyping', async () => {
    typingCalls = [];
    const r = await fetch(`${BASE}/typing`, {
      method: 'POST',
      body: JSON.stringify({ chat_jid: 'whatsapp:12345', on: false }),
      headers: { 'Content-Type': 'application/json', ...auth() },
    });
    expect(r.status).toBe(200);
    expect(typingCalls).toEqual([{ jid: '12345@s.whatsapp.net', on: false }]);
  });

  it('passes already-suffixed jids through unchanged', async () => {
    typingCalls = [];
    const r = await fetch(`${BASE}/typing`, {
      method: 'POST',
      body: JSON.stringify({
        chat_jid: 'whatsapp:12345@g.us',
        on: true,
      }),
      headers: { 'Content-Type': 'application/json', ...auth() },
    });
    expect(r.status).toBe(200);
    expect(typingCalls).toEqual([{ jid: '12345@g.us', on: true }]);
  });
});

describe('POST /send-file auth', () => {
  it('rejects missing token', async () => {
    const fd = new globalThis.FormData();
    fd.append('chat_jid', 'whatsapp:12345');
    fd.append('file', new Blob(['data']), 'photo.jpg');
    const r = await fetch(`${BASE}/send-file`, {
      method: 'POST',
      body: fd,
    });
    expect(r.status).toBe(401);
  });
});

describe('unknown route', () => {
  it('returns 404', async () => {
    const r = await fetch(`${BASE}/nope`, {
      method: 'GET',
      headers: { ...auth() },
    });
    expect(r.status).toBe(404);
  });
});

describe('POST /send-file document MIME', () => {
  it('sends pdf as document', async () => {
    stub = makeStub();
    connected = true;
    const fd = new globalThis.FormData();
    fd.append('chat_jid', 'whatsapp:12345');
    fd.append('filename', 'report.pdf');
    fd.append('file', new Blob(['pdfdata']), 'report.pdf');
    const r = await fetch(`${BASE}/send-file`, {
      method: 'POST',
      body: fd,
      headers: { ...auth() },
    });
    expect(r.status).toBe(200);
    const call = stub.calls.find((c) => c.method === 'sendMessage');
    expect(call).toBeTruthy();
    const content = call!.args[1] as Record<string, unknown>;
    expect(content['document']).toBeTruthy();
    expect(content['mimetype']).toBe('application/pdf');
    expect(content['fileName']).toBe('report.pdf');
  });
});

function makeThrowingStub() {
  const calls: { method: string; args: unknown[] }[] = [];
  const sock = {
    sendMessage: (...args: unknown[]) => {
      calls.push({ method: 'sendMessage', args });
      return Promise.reject(new Error('upstream boom'));
    },
    sendPresenceUpdate: (...args: unknown[]) => {
      calls.push({ method: 'sendPresenceUpdate', args });
      return Promise.resolve();
    },
  } as any;
  return { sock, calls };
}

describe('POST /send returns 502 on sendMessage error', () => {
  it('surfaces the failure instead of acking an unsent message', async () => {
    const throwing = makeThrowingStub();
    stub.sock = throwing.sock;
    connected = true;
    const r = await fetch(`${BASE}/send`, {
      method: 'POST',
      body: JSON.stringify({ chat_jid: 'whatsapp:12345', content: 'hi' }),
      headers: { 'Content-Type': 'application/json', ...auth() },
    });
    expect(r.status).toBe(502);
    const b = await r.json();
    expect(b.ok).toBe(false);
    expect(throwing.calls.some((c) => c.method === 'sendMessage')).toBe(true);
    stub = makeStub();
  });
});

describe('POST /typing auth', () => {
  it('rejects missing token', async () => {
    const r = await fetch(`${BASE}/typing`, {
      method: 'POST',
      body: JSON.stringify({ chat_jid: 'whatsapp:12345', on: true }),
      headers: { 'Content-Type': 'application/json' },
    });
    expect(r.status).toBe(401);
  });
});

describe('POST /send-file upstream error', () => {
  it('returns 502 when sendMessage throws', async () => {
    const throwing = makeThrowingStub();
    stub.sock = throwing.sock;
    connected = true;
    const fd = new globalThis.FormData();
    fd.append('chat_jid', 'whatsapp:12345');
    fd.append('filename', 'photo.jpg');
    fd.append('file', new Blob(['imgdata']), 'photo.jpg');
    const r = await fetch(`${BASE}/send-file`, {
      method: 'POST',
      body: fd,
      headers: { ...auth() },
    });
    expect(r.status).toBe(502);
    const b = await r.json();
    expect(b.ok).toBe(false);
    expect(b.error).toContain('upstream boom');
    stub = makeStub();
  });
});

function wa(message: Record<string, unknown>): WAMessage {
  return { key: { id: 'k1' }, message } as unknown as WAMessage;
}

describe('extractReplyMeta', () => {
  it('returns undefined when message body is missing', () => {
    expect(
      extractReplyMeta({ key: { id: 'k1' } } as WAMessage),
    ).toBeUndefined();
  });

  it('returns undefined for plain text without contextInfo', () => {
    expect(extractReplyMeta(wa({ conversation: 'hello' }))).toBeUndefined();
  });

  it('extracts reply fields for text reply to text', () => {
    const meta = extractReplyMeta(
      wa({
        extendedTextMessage: {
          text: 'reply body',
          contextInfo: {
            stanzaId: 'STANZA1',
            participant: '12345@s.whatsapp.net',
            quotedMessage: { conversation: 'original' },
          },
        },
      }),
    );
    expect(meta).toEqual({
      replyTo: 'STANZA1',
      replyToText: 'original',
      replyToSender: 'whatsapp:12345@s.whatsapp.net',
    });
  });

  it('uses image caption when replying to captioned image', () => {
    const meta = extractReplyMeta(
      wa({
        extendedTextMessage: {
          text: 'nice pic',
          contextInfo: {
            stanzaId: 'S2',
            participant: 'p@s',
            quotedMessage: { imageMessage: { caption: 'sunset' } },
          },
        },
      }),
    );
    expect(meta?.replyToText).toBe('sunset');
  });

  it('falls back to [Image] when quoted image has no caption', () => {
    const meta = extractReplyMeta(
      wa({
        extendedTextMessage: {
          text: 'cool',
          contextInfo: {
            stanzaId: 'S3',
            participant: 'p@s',
            quotedMessage: { imageMessage: {} },
          },
        },
      }),
    );
    expect(meta?.replyToText).toBe('[Image]');
  });

  it('omits replyToSender when participant is missing', () => {
    const meta = extractReplyMeta(
      wa({
        extendedTextMessage: {
          text: 'r',
          contextInfo: {
            stanzaId: 'S4',
            quotedMessage: { conversation: 'q' },
          },
        },
      }),
    );
    expect(meta).toEqual({ replyTo: 'S4', replyToText: 'q' });
    expect(meta?.replyToSender).toBeUndefined();
  });

  it('passes stanzaId through verbatim', () => {
    const meta = extractReplyMeta(
      wa({
        extendedTextMessage: {
          text: 'r',
          contextInfo: {
            stanzaId: '3EB0ABCDEF1234567890',
            quotedMessage: { conversation: 'q' },
          },
        },
      }),
    );
    expect(meta?.replyTo).toBe('3EB0ABCDEF1234567890');
  });

  it('reads contextInfo from imageMessage wrapper', () => {
    const meta = extractReplyMeta(
      wa({
        imageMessage: {
          caption: 'my reply',
          contextInfo: {
            stanzaId: 'S5',
            participant: 'p@s',
            quotedMessage: { conversation: 'parent' },
          },
        },
      }),
    );
    expect(meta?.replyTo).toBe('S5');
    expect(meta?.replyToText).toBe('parent');
  });
});

describe('POST /like and /dislike', () => {
  it('like: calls sendMessage with react payload using thumbs-up by default', async () => {
    stub = makeStub();
    connected = true;
    const r = await fetch(`${BASE}/like`, {
      method: 'POST',
      body: JSON.stringify({
        chat_jid: 'whatsapp:12345',
        target_id: 'MID1',
      }),
      headers: { 'Content-Type': 'application/json', ...auth() },
    });
    expect(r.status).toBe(200);
    const call = stub.calls.find((c) => c.method === 'sendMessage');
    expect(call).toBeTruthy();
    const content = call!.args[1] as Record<string, any>;
    expect(content.react.text).toBe('👍');
    expect(content.react.key.id).toBe('MID1');
  });

  it('like: honors custom reaction emoji', async () => {
    stub = makeStub();
    const r = await fetch(`${BASE}/like`, {
      method: 'POST',
      body: JSON.stringify({
        chat_jid: 'whatsapp:12345',
        target_id: 'MID2',
        reaction: '🎉',
      }),
      headers: { 'Content-Type': 'application/json', ...auth() },
    });
    expect(r.status).toBe(200);
    const call = stub.calls.find((c) => c.method === 'sendMessage');
    const content = call!.args[1] as Record<string, any>;
    expect(content.react.text).toBe('🎉');
  });

  it('dislike: returns 501 with hint pointing at like(emoji=👎)', async () => {
    stub = makeStub();
    const r = await fetch(`${BASE}/dislike`, {
      method: 'POST',
      body: JSON.stringify({
        chat_jid: 'whatsapp:12345',
        target_id: 'MID3',
      }),
      headers: { 'Content-Type': 'application/json', ...auth() },
    });
    expect(r.status).toBe(501);
    const body = (await r.json()) as Record<string, unknown>;
    expect(body['error']).toBe('unsupported');
    expect(body['tool']).toBe('dislike');
    expect(body['platform']).toBe('whatsapp');
    expect(String(body['hint'])).toContain('like');
    expect(String(body['hint'])).toContain('👎');
  });

  it('like: returns 502 when not connected', async () => {
    connected = false;
    const r = await fetch(`${BASE}/like`, {
      method: 'POST',
      body: JSON.stringify({ chat_jid: 'whatsapp:12345', target_id: 'X' }),
      headers: { 'Content-Type': 'application/json', ...auth() },
    });
    expect(r.status).toBe(502);
    connected = true;
  });
});

describe('POST /delete', () => {
  it('calls sendMessage with delete key for own message', async () => {
    stub = makeStub();
    connected = true;
    const r = await fetch(`${BASE}/delete`, {
      method: 'POST',
      body: JSON.stringify({ chat_jid: 'whatsapp:12345', target_id: 'MX' }),
      headers: { 'Content-Type': 'application/json', ...auth() },
    });
    expect(r.status).toBe(200);
    const call = stub.calls.find((c) => c.method === 'sendMessage');
    expect(call).toBeTruthy();
    const content = call!.args[1] as Record<string, any>;
    expect(content.delete.id).toBe('MX');
    expect(content.delete.fromMe).toBe(true);
  });

  it('returns 502 when not connected', async () => {
    connected = false;
    const r = await fetch(`${BASE}/delete`, {
      method: 'POST',
      body: JSON.stringify({ chat_jid: 'whatsapp:12345', target_id: 'X' }),
      headers: { 'Content-Type': 'application/json', ...auth() },
    });
    expect(r.status).toBe(502);
    connected = true;
  });
});

describe('POST /send with reply_to', () => {
  it('passes a quoted stub when reply_to is provided', async () => {
    stub = makeStub();
    connected = true;
    const r = await fetch(`${BASE}/send`, {
      method: 'POST',
      body: JSON.stringify({
        chat_jid: 'whatsapp:12345',
        content: 'reply body',
        reply_to: 'PARENT_ID',
      }),
      headers: { 'Content-Type': 'application/json', ...auth() },
    });
    expect(r.status).toBe(200);
    const call = stub.calls.find((c) => c.method === 'sendMessage');
    expect(call).toBeTruthy();
    const opts = call!.args[2] as Record<string, any>;
    expect(opts?.quoted?.key?.id).toBe('PARENT_ID');
  });
});
