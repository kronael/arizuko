import { describe, expect, it } from 'bun:test';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import {
  cleanMessage,
  normalizeMessageContent,
  type BaileysEventMap,
  type WAMessage,
  type WAMessageKey,
} from '@whiskeysockets/baileys';
import processMessage from '@whiskeysockets/baileys/lib/Utils/process-message.js';
import pino from 'pino';
import {
  buildMessagePayload,
  buildReactionPayload,
  classifyEmoji,
  extractContent,
  isGroupJid,
} from './inbound';
import { InboundLedger } from './retain';

// Helper: build a WAMessage-shaped object with sensible defaults.
function wa(opts: {
  remoteJid?: string;
  id?: string;
  participant?: string;
  fromMe?: boolean;
  pushName?: string;
  messageTimestamp?: number;
  message?: Record<string, unknown> | null;
}): WAMessage {
  return {
    key: {
      remoteJid: opts.remoteJid ?? '12345@s.whatsapp.net',
      id: opts.id ?? 'MSG1',
      fromMe: opts.fromMe ?? false,
      ...(opts.participant ? { participant: opts.participant } : {}),
    },
    pushName: opts.pushName ?? 'Alice',
    messageTimestamp: opts.messageTimestamp,
    message:
      opts.message === undefined ? { conversation: 'hello' } : opts.message,
  } as unknown as WAMessage;
}

const FIXED_NOW = 1700_000_000;
const nowSec = () => FIXED_NOW;

// ---------- classifyEmoji ----------

describe('classifyEmoji', () => {
  it.each([
    ['👎', 'dislike'],
    ['💩', 'dislike'],
    ['😡', 'dislike'],
    ['🤬', 'dislike'],
    ['💔', 'dislike'],
    ['🤮', 'dislike'],
    ['😢', 'dislike'],
    ['👍', 'like'],
    ['❤️', 'like'],
    ['🎉', 'like'],
    ['🔥', 'like'],
    ['?', 'like'], // unknown emoji defaults to like
    ['', 'like'],
  ])('classifies %s as %s', (emoji, want) => {
    expect(classifyEmoji(emoji)).toBe(want as 'like' | 'dislike');
  });
});

// ---------- isGroupJid ----------

describe('isGroupJid', () => {
  it('treats @g.us as group', () => {
    expect(isGroupJid('123-456@g.us')).toBe(true);
  });
  it('treats @s.whatsapp.net as DM', () => {
    expect(isGroupJid('12345@s.whatsapp.net')).toBe(false);
  });
  it('treats status@broadcast as non-group', () => {
    expect(isGroupJid('status@broadcast')).toBe(false);
  });
});

// ---------- extractContent ----------

describe('extractContent', () => {
  it('returns empty for missing message body', () => {
    const r = extractContent(wa({ message: null }));
    expect(r).toEqual({ content: '', isVoiceNote: false });
  });

  it('reads plain conversation text', () => {
    const r = extractContent(wa({ message: { conversation: 'hi' } }));
    expect(r.content).toBe('hi');
    expect(r.isVoiceNote).toBe(false);
    expect(r.mediaMime).toBeUndefined();
  });

  it('reads extendedTextMessage.text', () => {
    const r = extractContent(
      wa({ message: { extendedTextMessage: { text: 'long form' } } }),
    );
    expect(r.content).toBe('long form');
  });

  it('image with caption uses caption', () => {
    const r = extractContent(
      wa({
        message: {
          imageMessage: { caption: 'sunset', mimetype: 'image/jpeg' },
        },
      }),
    );
    expect(r.content).toBe('sunset');
    expect(r.mediaMime).toBe('image/jpeg');
  });

  it('image without caption gets [Image] placeholder', () => {
    const r = extractContent(
      wa({ message: { imageMessage: { mimetype: 'image/png' } } }),
    );
    expect(r.content).toBe('[Image]');
    expect(r.mediaMime).toBe('image/png');
  });

  it('video with caption', () => {
    const r = extractContent(
      wa({
        message: {
          videoMessage: { caption: 'cat', mimetype: 'video/mp4' },
        },
      }),
    );
    expect(r.content).toBe('cat');
    expect(r.mediaMime).toBe('video/mp4');
  });

  it('video without caption', () => {
    const r = extractContent(
      wa({ message: { videoMessage: { mimetype: 'video/mp4' } } }),
    );
    expect(r.content).toBe('[Video]');
  });

  it('audio non-PTT marked [Audio]', () => {
    const r = extractContent(
      wa({
        message: { audioMessage: { ptt: false, mimetype: 'audio/mpeg' } },
      }),
    );
    expect(r.content).toBe('[Audio]');
    expect(r.isVoiceNote).toBe(false);
    expect(r.mediaMime).toBe('audio/mpeg');
  });

  it('audio PTT marked [Voice Note] and isVoiceNote=true', () => {
    const r = extractContent(
      wa({
        message: { audioMessage: { ptt: true, mimetype: 'audio/ogg' } },
      }),
    );
    expect(r.content).toBe('[Voice Note]');
    expect(r.isVoiceNote).toBe(true);
    expect(r.mediaMime).toBe('audio/ogg');
  });

  it('document with filename [File: name]', () => {
    const r = extractContent(
      wa({
        message: {
          documentMessage: {
            fileName: 'report.pdf',
            mimetype: 'application/pdf',
          },
        },
      }),
    );
    expect(r.content).toBe('[File: report.pdf]');
    expect(r.mediaMime).toBe('application/pdf');
    expect(r.mediaFilename).toBe('report.pdf');
  });

  it('document caption beats placeholder', () => {
    const r = extractContent(
      wa({
        message: {
          documentMessage: {
            fileName: 'a.pdf',
            caption: 'see attached',
            mimetype: 'application/pdf',
          },
        },
      }),
    );
    expect(r.content).toBe('see attached');
  });

  it('captioned document keeps caption, filename and MIME', () => {
    const r = extractContent(
      wa({
        message: normalizeMessageContent({
          documentWithCaptionMessage: {
            message: {
              documentMessage: {
                caption: 'Here is the invoice',
                fileName: 'invoice.pdf',
                mimetype: 'application/pdf',
              },
            },
          },
        }),
      }),
    );
    expect(r.content).toBe('Here is the invoice');
    expect(r.mediaFilename).toBe('invoice.pdf');
    expect(r.mediaMime).toBe('application/pdf');
  });

  it('document without filename [File]', () => {
    const r = extractContent(
      wa({
        message: { documentMessage: { mimetype: 'application/octet-stream' } },
      }),
    );
    expect(r.content).toBe('[File]');
  });

  it('sticker [Sticker]', () => {
    const r = extractContent(wa({ message: { stickerMessage: {} } }));
    expect(r.content).toBe('[Sticker]');
  });

  it('unknown message kind returns empty content', () => {
    const r = extractContent(wa({ message: { protocolMessage: {} } }));
    expect(r.content).toBe('');
    expect(r.mediaMime).toBeUndefined();
  });
});

// ---------- buildMessagePayload ----------

describe('buildMessagePayload', () => {
  it('returns null when fromMe', () => {
    const msg = wa({ fromMe: true });
    const out = buildMessagePayload(msg, extractContent(msg), null, nowSec);
    expect(out).toBeNull();
  });

  it('returns null when remoteJid missing', () => {
    const msg = wa({});
    (msg.key as any).remoteJid = null;
    const out = buildMessagePayload(msg, extractContent(msg), null, nowSec);
    expect(out).toBeNull();
  });

  it('returns null for status@broadcast', () => {
    const msg = wa({ remoteJid: 'status@broadcast' });
    const out = buildMessagePayload(msg, extractContent(msg), null, nowSec);
    expect(out).toBeNull();
  });

  it('returns null when content empty and no media', () => {
    const msg = wa({ message: { protocolMessage: {} } });
    const out = buildMessagePayload(msg, extractContent(msg), null, nowSec);
    expect(out).toBeNull();
  });

  it('builds DM text payload with whatsapp: prefix', () => {
    const msg = wa({
      remoteJid: '12345@s.whatsapp.net',
      id: 'M1',
      messageTimestamp: 1600,
      message: { conversation: 'hi' },
    });
    const out = buildMessagePayload(msg, extractContent(msg), null, nowSec)!;
    expect(out.chat_jid).toBe('whatsapp:12345@s.whatsapp.net');
    expect(out.sender).toBe('whatsapp:12345@s.whatsapp.net');
    expect(out.sender_name).toBe('Alice');
    expect(out.content).toBe('hi');
    expect(out.id).toBe('M1');
    expect(out.is_group).toBe(false);
    expect(out.timestamp).toBe(1600);
    expect(out.attachment).toBeUndefined();
    expect(out.reply_to).toBeUndefined();
  });

  it('falls back to nowSec when messageTimestamp missing', () => {
    const msg = wa({ messageTimestamp: undefined });
    const out = buildMessagePayload(msg, extractContent(msg), null, nowSec)!;
    expect(out.timestamp).toBe(FIXED_NOW);
  });

  it('falls back to jid-prefix sender_name when pushName missing', () => {
    const msg = wa({
      remoteJid: '99999@s.whatsapp.net',
      pushName: '',
    });
    const out = buildMessagePayload(msg, extractContent(msg), null, nowSec)!;
    expect(out.sender_name).toBe('99999');
  });

  it('group jid: participant becomes sender, is_group true', () => {
    const msg = wa({
      remoteJid: '120363@g.us',
      participant: '67890@s.whatsapp.net',
      message: { conversation: 'group chat' },
    });
    const out = buildMessagePayload(msg, extractContent(msg), null, nowSec)!;
    expect(out.chat_jid).toBe('whatsapp:120363@g.us');
    expect(out.sender).toBe('whatsapp:67890@s.whatsapp.net');
    expect(out.is_group).toBe(true);
  });

  it('image with caption + media buffer fills attachment fields', () => {
    const msg = wa({
      message: { imageMessage: { caption: 'pic', mimetype: 'image/jpeg' } },
    });
    const buf = Buffer.from('binary data');
    const out = buildMessagePayload(msg, extractContent(msg), buf, nowSec)!;
    expect(out.content).toBe('pic');
    expect(out.attachment).toBe(buf.toString('base64'));
    expect(out.attachment_mime).toBe('image/jpeg');
    expect(out.attachment_name).toBeUndefined();
  });

  it('document includes attachment_name', () => {
    const msg = wa({
      message: {
        documentMessage: {
          fileName: 'spec.pdf',
          mimetype: 'application/pdf',
        },
      },
    });
    const buf = Buffer.from('%PDF');
    const out = buildMessagePayload(msg, extractContent(msg), buf, nowSec)!;
    expect(out.content).toBe('[File: spec.pdf]');
    expect(out.attachment_name).toBe('spec.pdf');
    expect(out.attachment_mime).toBe('application/pdf');
  });

  it('voice note: content [Voice Note], audio mime preserved', () => {
    const msg = wa({
      message: {
        audioMessage: { ptt: true, mimetype: 'audio/ogg; codecs=opus' },
      },
    });
    const buf = Buffer.from('ogg');
    const out = buildMessagePayload(msg, extractContent(msg), buf, nowSec)!;
    expect(out.content).toBe('[Voice Note]');
    expect(out.attachment_mime).toBe('audio/ogg; codecs=opus');
  });

  it('media buffer present but no mime: attachment_mime omitted', () => {
    const msg = wa({
      message: { stickerMessage: {} },
    });
    const buf = Buffer.from('sticker');
    const out = buildMessagePayload(msg, extractContent(msg), buf, nowSec)!;
    expect(out.attachment).toBe(buf.toString('base64'));
    expect(out.attachment_mime).toBeUndefined();
  });

  it('media download failed (mediaBuffer null) but caption present → text-only payload', () => {
    const msg = wa({
      message: {
        imageMessage: { caption: 'see image', mimetype: 'image/jpeg' },
      },
    });
    const out = buildMessagePayload(msg, extractContent(msg), null, nowSec)!;
    expect(out.content).toBe('see image');
    expect(out.attachment).toBeUndefined();
    expect(out.attachment_mime).toBeUndefined();
  });

  it('reply: extracts reply_to/text/sender from extendedTextMessage', () => {
    const msg = wa({
      message: {
        extendedTextMessage: {
          text: 'reply body',
          contextInfo: {
            stanzaId: 'STZ1',
            participant: '67890@s.whatsapp.net',
            quotedMessage: { conversation: 'parent' },
          },
        },
      },
    });
    const out = buildMessagePayload(msg, extractContent(msg), null, nowSec)!;
    expect(out.reply_to).toBe('STZ1');
    expect(out.reply_to_text).toBe('parent');
    expect(out.reply_to_sender).toBe('whatsapp:67890@s.whatsapp.net');
  });

  it('reply with no participant: reply_to_sender omitted', () => {
    const msg = wa({
      message: {
        extendedTextMessage: {
          text: 'r',
          contextInfo: {
            stanzaId: 'STZ2',
            quotedMessage: { conversation: 'p' },
          },
        },
      },
    });
    const out = buildMessagePayload(msg, extractContent(msg), null, nowSec)!;
    expect(out.reply_to).toBe('STZ2');
    expect(out.reply_to_text).toBe('p');
    expect(out.reply_to_sender).toBeUndefined();
  });

  it('empty id key becomes empty string id field', () => {
    const msg = wa({ id: undefined });
    (msg.key as any).id = undefined;
    const out = buildMessagePayload(msg, extractContent(msg), null, nowSec)!;
    expect(out.id).toBe('');
  });
});

// ---------- buildReactionPayload ----------

describe('buildReactionPayload', () => {
  function reactEv(
    opts: {
      text?: string;
      senderTimestampMs?: number;
      remoteJid?: string;
      id?: string;
      participant?: string;
    } = {},
  ) {
    const remoteJid = opts.remoteJid ?? '12345@s.whatsapp.net';
    return {
      key: { remoteJid, id: opts.id ?? 'TARGET1' },
      reaction: {
        text: opts.text ?? '👍',
        senderTimestampMs: opts.senderTimestampMs,
        key: {
          remoteJid,
          id: 'REACTION1',
          ...(opts.participant ? { participant: opts.participant } : {}),
        },
      },
    } as BaileysEventMap['messages.reaction'][number];
  }

  it('returns null when reaction text is empty (removal)', () => {
    expect(buildReactionPayload(reactEv({ text: '' }), nowSec)).toBeNull();
    const ev = reactEv();
    ev.reaction.text = null;
    expect(buildReactionPayload(ev, nowSec)).toBeNull();
  });

  it('returns null when remoteJid missing', () => {
    const ev = reactEv();
    ev.reaction.key!.remoteJid = null;
    expect(buildReactionPayload(ev, nowSec)).toBeNull();
  });

  it('returns null for status@broadcast', () => {
    expect(
      buildReactionPayload(reactEv({ remoteJid: 'status@broadcast' }), nowSec),
    ).toBeNull();
  });

  it('positive emoji → verb=like, reply_to set to target', () => {
    const out = buildReactionPayload(
      reactEv({ text: '🎉', id: 'TGT99' }),
      nowSec,
    )!;
    expect(out.verb).toBe('like');
    expect(out.reaction).toBe('🎉');
    expect(out.content).toBe('🎉');
    expect(out.reply_to).toBe('TGT99');
    expect(out.id).toBe('REACTION1');
  });

  it('negative emoji → verb=dislike', () => {
    const out = buildReactionPayload(reactEv({ text: '👎' }), nowSec)!;
    expect(out.verb).toBe('dislike');
    expect(out.reaction).toBe('👎');
  });

  it('DM: sender derives from key.remoteJid when no participant', () => {
    const out = buildReactionPayload(
      reactEv({ remoteJid: '12345@s.whatsapp.net' }),
      nowSec,
    )!;
    expect(out.sender).toBe('whatsapp:12345@s.whatsapp.net');
    expect(out.sender_name).toBe('12345');
    expect(out.is_group).toBe(false);
  });

  it('group: the sender is the participant who reacted', () => {
    const out = buildReactionPayload(
      reactEv({
        remoteJid: '120363@g.us',
        participant: '222@s.whatsapp.net',
      }),
      nowSec,
    )!;
    expect(out.sender).toBe('whatsapp:222@s.whatsapp.net');
    expect(out.is_group).toBe(true);
  });

  it('timestamp: uses reaction.senderTimestampMs when > 0', () => {
    const out = buildReactionPayload(
      reactEv({ senderTimestampMs: 5_000_000 }),
      nowSec,
    )!;
    expect(out.timestamp).toBe(5000); // ms → sec
  });

  it('timestamp: falls back to nowSec when senderTimestampMs absent', () => {
    const out = buildReactionPayload(reactEv({}), nowSec)!;
    expect(out.timestamp).toBe(FIXED_NOW);
  });

  it('timestamp: falls back when senderTimestampMs is zero', () => {
    const out = buildReactionPayload(
      reactEv({ senderTimestampMs: 0 }),
      nowSec,
    )!;
    expect(out.timestamp).toBe(FIXED_NOW);
  });

  it('chat_jid prefixed with whatsapp:', () => {
    const out = buildReactionPayload(reactEv({}), nowSec)!;
    expect(out.chat_jid).toBe('whatsapp:12345@s.whatsapp.net');
  });
});

describe('a person with a private id', () => {
  const pn = '420123456789@s.whatsapp.net';
  const lid = '123456789012345@lid';
  const text = { content: 'hi', isVoiceNote: false };
  const build = (key: WAMessage['key']) =>
    buildMessagePayload(
      {
        key: { id: 'm1', ...key },
        message: { conversation: 'hi' },
      } as WAMessage,
      text,
      null,
      () => 1,
    );

  it('goes by the phone number when the message carries both', () => {
    const direct = build({ remoteJid: lid, remoteJidAlt: pn });
    expect([direct?.chat_jid, direct?.sender]).toEqual([
      `whatsapp:${pn}`,
      `whatsapp:${pn}`,
    ]);
    const group = build({
      remoteJid: '1-2@g.us',
      participant: lid,
      participantAlt: pn,
    });
    expect([group?.chat_jid, group?.sender]).toEqual([
      'whatsapp:1-2@g.us',
      `whatsapp:${pn}`,
    ]);
    const reaction = buildReactionPayload(
      {
        key: { remoteJid: '1-2@g.us', id: 'm1' },
        reaction: {
          text: '👍',
          key: {
            remoteJid: '1-2@g.us',
            participant: lid,
            participantAlt: pn,
          } as WAMessageKey,
        },
      },
      () => 1,
    );
    expect(reaction?.sender).toBe(`whatsapp:${pn}`);
  });

  it('goes by the private id when WhatsApp hides the number', () => {
    expect(build({ remoteJid: lid })?.chat_jid).toBe(`whatsapp:${lid}`);
  });
});

// What the library emits for reactions that arrive as messages.
async function fromLibrary(...messages: { key: WAMessageKey; on: string }[]) {
  const me = { id: '9:1@s.whatsapp.net', lid: '8@lid' };
  const emitted: BaileysEventMap['messages.reaction'] = [];
  for (const { key, on } of messages) {
    const message = {
      key,
      messageTimestamp: 1,
      message: {
        reactionMessage: {
          text: '👍',
          key: { remoteJid: me.id, fromMe: false, id: on },
        },
      },
    };
    cleanMessage(message, me.id, me.lid);
    await processMessage(message, {
      ev: {
        emit: (name: string, data: BaileysEventMap['messages.reaction']) => {
          if (name === 'messages.reaction') emitted.push(...data);
        },
      },
      creds: { me },
      signalRepository: { lidMapping: { getLIDForPN: async () => null } },
      logger: pino({ level: 'silent' }),
      options: {},
    } as never);
  }
  return emitted.map((ev) => buildReactionPayload(ev, () => 1));
}

describe('a reaction as the library reports it', () => {
  const pn = '420123456789@s.whatsapp.net';
  const lid = '123456789012345@lid';

  /** Chat and sender go by the number the reaction carries; reply_to names the message reacted to. */
  it('takes chat and sender from the reaction, not from its target', async () => {
    const [out] = await fromLibrary({
      key: { remoteJid: lid, remoteJidAlt: pn, id: 'R1', fromMe: false },
      on: 'TARGET',
    });
    expect([out?.chat_jid, out?.sender, out?.reply_to]).toEqual([
      `whatsapp:${pn}`,
      `whatsapp:${pn}`,
      'TARGET',
    ]);
  });

  /** A reaction of the linked account is not input. */
  it('drops the own reaction', async () => {
    const out = await fromLibrary({
      key: { remoteJid: pn, id: 'R1', fromMe: true },
      on: 'TARGET',
    });
    expect(out).toEqual([null]);
  });

  /** Two people who react alike to one message are both kept until routd takes them. */
  it('keeps one record for each person who reacts with the same emoji', async () => {
    const out = await fromLibrary(
      ...['1', '2'].map((person) => ({
        key: {
          remoteJid: '1-2@g.us',
          participant: `${person}@s.whatsapp.net`,
          id: `R${person}`,
          fromMe: false,
        },
        on: 'TARGET',
      })),
    );
    const ledger = new InboundLedger(
      fs.mkdtempSync(path.join(os.tmpdir(), 'whapd-reactions-')),
    );
    for (const payload of out) ledger.retain(payload!);
    expect(
      ledger
        .pending()
        .map((row) => row.sender)
        .sort(),
    ).toEqual(['whatsapp:1@s.whatsapp.net', 'whatsapp:2@s.whatsapp.net']);
  });
});
