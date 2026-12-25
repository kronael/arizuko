import http from 'node:http';
import { handleDash } from './dash.js';
import Busboy from 'busboy';
import type { WAMessage, WASocket } from '@whiskeysockets/baileys';
import { verifyPair, verifyRoutd, type RoutdVerifier } from './auth.js';
import { PairError, type WhapdBot } from './bot.js';
import { DedupLedger, DeliveryUnresolvedError, deliverOnce } from './dedup.js';
import { log } from './log.js';

class BadRequest extends Error {}

function stringField(
  body: Record<string, unknown>,
  key: string,
  optional = false,
) {
  const value = body[key];
  if (optional && value === undefined) return '';
  if (typeof value !== 'string' || (!optional && !value))
    throw new BadRequest(`${key} required`);
  return value;
}

function booleanField(body: Record<string, unknown>, key: string) {
  const value = body[key];
  if (typeof value !== 'boolean')
    throw new BadRequest(`${key} must be boolean`);
  return value;
}

function mdToWa(text: string): string {
  return text.replace(/\*\*(.*?)\*\*/g, '*$1*').replace(/~~(.*?)~~/g, '~$1~');
}

function toWaJid(jid: string): string {
  const bare = jid.replace(/^whatsapp:/, '');
  return bare.includes('@') ? bare : `${bare}@s.whatsapp.net`;
}

function quotedStub(remoteJid: string, id: string): WAMessage {
  return {
    key: { remoteJid, id, fromMe: false },
    message: { conversation: '' },
  } as WAMessage;
}

function parseMultipart(req: http.IncomingMessage): Promise<{
  chatJid: string;
  filename: string;
  caption: string;
  idempotencyKey: string;
  fileBytes: Buffer | null;
}> {
  return new Promise((resolve, reject) => {
    const bb = Busboy({ headers: req.headers as Record<string, string> });
    const fields: Record<string, string> = {};
    const chunks: Buffer[] = [];
    bb.on('field', (name, val) => {
      fields[name] = val;
    });
    bb.on('file', (_name, stream) => {
      stream.on('data', (d: Buffer) => chunks.push(d));
      stream.on('error', reject);
    });
    bb.on('finish', () =>
      resolve({
        chatJid: fields['chat_jid'] ?? '',
        filename: fields['filename'] ?? '',
        caption: fields['caption'] ?? '',
        idempotencyKey: fields['idempotency_key'] ?? '',
        fileBytes: chunks.length > 0 ? Buffer.concat(chunks) : null,
      }),
    );
    bb.on('error', reject);
    req.pipe(bb);
  });
}

const MIME_BY_EXT = {
  '.jpg': 'image/jpeg',
  '.jpeg': 'image/jpeg',
  '.png': 'image/png',
  '.gif': 'image/gif',
  '.webp': 'image/webp',
  '.mp4': 'video/mp4',
  '.mov': 'video/quicktime',
  '.mp3': 'audio/mpeg',
  '.ogg': 'audio/ogg',
  '.m4a': 'audio/mp4',
  '.pdf': 'application/pdf',
} satisfies Record<string, string>;

function extToMime(filename: string): string {
  const ext = filename.slice(filename.lastIndexOf('.')).toLowerCase();
  return (
    (MIME_BY_EXT as Record<string, string>)[ext] ?? 'application/octet-stream'
  );
}

// 5-min staleness matches the chanlib Go default.
const STALE_THRESHOLD_SECONDS = 5 * 60;

function json(res: http.ServerResponse, code: number, body: unknown) {
  res.writeHead(code, { 'Content-Type': 'application/json' });
  res.end(JSON.stringify(body));
}

function unsupported(res: http.ServerResponse, tool: string, hint: string) {
  json(res, 501, {
    ok: false,
    error: 'unsupported',
    tool,
    platform: 'whatsapp',
    hint,
  });
}

function isObject(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}

async function readBody(
  req: http.IncomingMessage,
): Promise<Record<string, unknown>> {
  const chunks: Buffer[] = [];
  for await (const chunk of req) chunks.push(chunk as Buffer);
  let value: unknown;
  try {
    value = JSON.parse(Buffer.concat(chunks).toString());
  } catch {
    throw new BadRequest('invalid JSON');
  }
  if (!isObject(value)) throw new BadRequest('object required');
  return value;
}

// requireSock returns the live socket or writes 502 and returns null.
function requireSock(
  res: http.ServerResponse,
  sock: () => WASocket | null,
  isConnected: () => boolean,
): WASocket | null {
  const s = sock();
  if (!s || !isConnected()) {
    json(res, 502, { ok: false, error: 'not connected' });
    return null;
  }
  return s;
}

// act runs the action and writes 200 ok / 502 error. Optional id is included on success.
async function act(res: http.ServerResponse, fn: () => Promise<string | void>) {
  try {
    const id = (await fn()) ?? '';
    json(res, 200, id ? { ok: true, id } : { ok: true });
  } catch (e) {
    json(res, 502, { ok: false, error: String(e) });
  }
}

// sendFailure answers a failed delivery. An unresolved claim is 409, not 502:
// routd's sweep retries a 502 and would get the same refusal every time until
// the budget ran out, whereas the message may already be on WhatsApp. 409 says
// "this is not retryable and not settled" — routd dead-letters it and an
// operator decides (whapd/README.md, BUGS D5). Everything else stays 502.
function sendFailure(res: http.ServerResponse, e: unknown) {
  if (e instanceof DeliveryUnresolvedError) {
    log('error', 'outbound delivery unresolved; refusing to guess', {
      err: e.message,
    });
    json(res, 409, { ok: false, error: e.message });
    return;
  }
  json(res, 502, { ok: false, error: String(e) });
}

export function startServer(
  addr: string,
  verifier: RoutdVerifier,
  sock: () => WASocket | null,
  isConnected: () => boolean,
  setTyping: (jid: string, on: boolean) => void,
  lastInboundAt: () => number,
  bot?: WhapdBot,
  // ledger is whapd's durable outbound dedup. null disables it (local dev with
  // no state dir); routd's resend of a still-pending row then double-posts,
  // which is why the container always has one.
  ledger: DedupLedger | null = null,
): http.Server {
  const srv = http.createServer((req, res) => {
    handle(req, res).catch((e: unknown) => {
      if (!res.headersSent)
        json(res, e instanceof BadRequest ? 400 : 500, {
          ok: false,
          error: String(e),
        });
      else res.destroy();
    });
  });
  async function handle(
    req: http.IncomingMessage,
    res: http.ServerResponse,
  ): Promise<void> {
    // The operator dashboard (chanlib/README.md), before the routd gate: it is reached
    // by an operator's browser through proxyd, not by routd's service token.
    if (
      await handleDash(req, res, {
        name: 'whapd',
        prefixes: ['whatsapp:'],
        enforce:
          process.env['AUTHD_URL'] !== undefined &&
          process.env['AUTHD_URL'] !== '',
        verifier,
        isConnected,
        lastInboundAt,
        // whapd's delta (chanlib/README.md): the pair-flow state. The shared page says
        // "disconnected"; only this says whether an operator must go and enter
        // a code on the phone. bot.getStatus() already redacts the code —
        // rendering it would put a live credential on an operator page.
        sections: () =>
          bot === undefined
            ? []
            : [
                {
                  title: 'Pairing',
                  rows: Object.entries(bot.getStatus()).map(
                    ([k, v]) => [k, String(v)] as [string, string],
                  ),
                },
              ],
      })
    ) {
      return;
    }
    if (req.method === 'GET' && req.url === '/health') {
      const last = lastInboundAt();
      const staleSec = Math.floor(Date.now() / 1000) - last;
      let status = 'ok';
      let code = 200;
      if (!isConnected()) {
        status = 'disconnected';
        code = 503;
      } else if (last > 0 && staleSec > STALE_THRESHOLD_SECONDS) {
        status = 'stale';
      }
      const body: Record<string, unknown> = {
        status,
        name: 'whatsapp',
        jid_prefixes: ['whatsapp:'],
        last_inbound_at: last,
      };
      if (status === 'stale') body['stale_seconds'] = staleSec;
      json(res, code, body);
      return;
    }

    // routd→adapter gate: ES256 service:routd JWT (verifier null in local dev →
    // open, mirroring Go chanlib.Auth's ks==nil). /health above stays public.
    // The pair endpoints also admit dashd, which serves the operator's page.
    const verify = req.url?.startsWith('/v1/pair/') ? verifyPair : verifyRoutd;
    if (!(await verify(req, verifier))) {
      json(res, 401, { ok: false, error: 'invalid service token' });
      return;
    }

    if (req.method === 'GET' && req.url === '/v1/pair/status') {
      if (!bot) {
        json(res, 501, { ok: false, error: 'pair flow not wired' });
        return;
      }
      json(res, 200, bot.getStatus());
      return;
    }

    if (req.method !== 'POST') {
      json(res, 404, { ok: false, error: 'not found' });
      return;
    }

    switch (req.url) {
      case '/send': {
        const input = await readBody(req);
        const body = {
          chat_jid: stringField(input, 'chat_jid'),
          content: stringField(input, 'content'),
          reply_to: stringField(input, 'reply_to', true),
          idempotency_key: stringField(input, 'idempotency_key', true),
        };
        const waJid = toWaJid(body.chat_jid);
        const text = mdToWa(body.content);
        // requireSock runs BEFORE the dedup claim on purpose: a link that is
        // down proves nothing was sent, so it must answer 502 with no record,
        // leaving routd's sweep free to retry (dedup.ts deliverOnce).
        const s = requireSock(res, sock, isConnected);
        if (!s) return;
        try {
          const opts = body.reply_to
            ? { quoted: quotedStub(waJid, body.reply_to) }
            : undefined;
          const id = await deliverOnce(
            ledger,
            body.idempotency_key ?? '',
            body.chat_jid,
            async () => {
              const sent = await s.sendMessage(waJid, { text }, opts);
              return (sent as { key?: { id?: string } })?.key?.id ?? '';
            },
          );
          json(res, 200, id ? { ok: true, id } : { ok: true });
        } catch (e) {
          sendFailure(res, e);
        }
        return;
      }

      case '/send-file': {
        const s = requireSock(res, sock, isConnected);
        if (!s) return;
        try {
          const { chatJid, filename, caption, idempotencyKey, fileBytes } =
            await parseMultipart(req);
          if (!chatJid) {
            json(res, 400, { ok: false, error: 'chat_jid required' });
            return;
          }
          if (!fileBytes) {
            json(res, 400, { ok: false, error: 'file required' });
            return;
          }
          const mime = extToMime(filename || 'file.bin');
          const cap = caption || undefined;
          const content: Record<string, unknown> = { mimetype: mime };
          if (mime.startsWith('image/')) {
            content['image'] = fileBytes;
            content['caption'] = cap;
          } else if (mime.startsWith('video/')) {
            content['video'] = fileBytes;
            content['caption'] = cap;
          } else if (mime.startsWith('audio/')) {
            content['audio'] = fileBytes;
          } else {
            content['document'] = fileBytes;
            content['fileName'] = filename || 'file';
            content['caption'] = cap;
          }
          const id = await deliverOnce(
            ledger,
            idempotencyKey,
            chatJid,
            async () => {
              const sent = await s.sendMessage(
                toWaJid(chatJid),
                content as any,
              );
              return (sent as { key?: { id?: string } })?.key?.id ?? '';
            },
          );
          json(res, 200, id ? { ok: true, id } : { ok: true });
        } catch (e) {
          sendFailure(res, e);
        }
        return;
      }

      case '/send-voice': {
        // WhatsApp's voice-note primitive: send_message({audio, ptt:true}).
        // Differs from /send-file's audio branch (which falls through to
        // music/document encoding); ptt renders the recipient bubble as
        // push-to-talk. Audio bytes must be ogg/opus.
        const s = requireSock(res, sock, isConnected);
        if (!s) return;
        try {
          const { chatJid, filename, fileBytes } = await parseMultipart(req);
          if (!chatJid) {
            json(res, 400, { ok: false, error: 'chat_jid required' });
            return;
          }
          if (!fileBytes) {
            json(res, 400, { ok: false, error: 'file required' });
            return;
          }
          const mime = extToMime(filename || 'voice.ogg');
          await s.sendMessage(toWaJid(chatJid), {
            audio: fileBytes,
            mimetype: mime,
            ptt: true,
          } as any);
          json(res, 200, { ok: true });
        } catch (e) {
          json(res, 502, { ok: false, error: String(e) });
        }
        return;
      }

      case '/typing': {
        const input = await readBody(req);
        const body = {
          chat_jid: stringField(input, 'chat_jid'),
          on: booleanField(input, 'on'),
        };
        const waJid = toWaJid(body.chat_jid);
        log('debug', 'typing', { jid: waJid, on: body.on });
        setTyping(waJid, body.on);
        json(res, 200, { ok: true });
        return;
      }

      case '/like': {
        const input = await readBody(req);
        const body = {
          chat_jid: stringField(input, 'chat_jid'),
          target_id: stringField(input, 'target_id'),
          reaction: stringField(input, 'reaction', true),
        };
        const s = requireSock(res, sock, isConnected);
        if (!s) return;
        const waJid = toWaJid(body.chat_jid);
        await act(res, async () => {
          await s.sendMessage(waJid, {
            react: {
              text: body.reaction || '👍',
              key: { remoteJid: waJid, id: body.target_id, fromMe: false },
            },
          } as any);
        });
        return;
      }

      case '/delete': {
        const input = await readBody(req);
        const body = {
          chat_jid: stringField(input, 'chat_jid'),
          target_id: stringField(input, 'target_id'),
        };
        const s = requireSock(res, sock, isConnected);
        if (!s) return;
        const waJid = toWaJid(body.chat_jid);
        await act(res, async () => {
          await s.sendMessage(waJid, {
            delete: { remoteJid: waJid, id: body.target_id, fromMe: true },
          } as any);
        });
        return;
      }

      case '/edit': {
        const input = await readBody(req);
        const body = {
          chat_jid: stringField(input, 'chat_jid'),
          target_id: stringField(input, 'target_id'),
          content: stringField(input, 'content'),
        };
        const s = requireSock(res, sock, isConnected);
        if (!s) return;
        const waJid = toWaJid(body.chat_jid);
        await act(res, async () => {
          await s.sendMessage(waJid, {
            text: mdToWa(body.content),
            edit: { remoteJid: waJid, id: body.target_id, fromMe: true },
          } as any);
        });
        return;
      }

      // Best-effort forward: Baileys needs the original WAMessage to relay
      // properly; we only have the id, so we synthesize an extendedTextMessage
      // tagged isForwarded.
      case '/forward': {
        const input = await readBody(req);
        const body = {
          source_msg_id: stringField(input, 'source_msg_id'),
          target_jid: stringField(input, 'target_jid'),
          comment: stringField(input, 'comment', true),
        };
        const s = requireSock(res, sock, isConnected);
        if (!s) return;
        const target = toWaJid(body.target_jid);
        const text = body.comment || `Forwarded message ${body.source_msg_id}`;
        await act(res, async () => {
          const sent = await s.sendMessage(target, {
            text,
            contextInfo: { isForwarded: true, forwardingScore: 1 },
          } as any);
          return (sent as any)?.key?.id ?? '';
        });
        return;
      }

      case '/v1/pair/start': {
        if (!bot) {
          json(res, 501, { ok: false, error: 'pair flow not wired' });
          return;
        }
        const body = await readBody(req);
        // WhatsApp takes the bare international number: no plus, no spaces.
        const phone = stringField(body, 'phone', true).replace(/\D/g, '');
        if (!phone) {
          json(res, 400, { error: 'phone required' });
          return;
        }
        try {
          const out = await bot.requestPair(phone);
          json(res, 200, { code: out.code, expires_at: out.expires_at });
        } catch (e) {
          if (e instanceof PairError) {
            json(res, e.status, { error: e.message });
          } else {
            json(res, 500, { error: String((e as Error).message ?? e) });
          }
        }
        return;
      }

      case '/quote':
        unsupported(
          res,
          'quote',
          'WhatsApp has no quote primitive. Use `reply(replyToId=...)` to thread, or `send` with quoted text.',
        );
        return;

      case '/dislike':
        unsupported(
          res,
          'dislike',
          'WhatsApp uses emoji reactions, not a downvote primitive. Use `like(target_id=..., emoji="👎")` to express disagreement.',
        );
        return;

      case '/post':
        unsupported(
          res,
          'post',
          'WhatsApp has no public-feed post primitive. Use `send(jid=<chat>, content=...)` to deliver to a specific chat.',
        );
        return;

      default:
        json(res, 404, { ok: false, error: 'not found' });
    }
  }

  const [host, port] = parseAddr(addr);
  srv.listen(parseInt(port), host, () => {
    log('info', 'http server starting', { addr });
  });
  return srv;
}

function parseAddr(addr: string): [string, string] {
  if (addr.startsWith(':')) return ['0.0.0.0', addr.slice(1)];
  const i = addr.lastIndexOf(':');
  return [addr.slice(0, i), addr.slice(i + 1)];
}
