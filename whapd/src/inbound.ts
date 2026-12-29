// Pure inbound-dispatch helpers, factored out of main.ts so they can be
// unit-tested without spinning up a Baileys socket. The runtime in
// main.ts is the only sink; tests are the second consumer.
//
// Two paths converge here:
//   - messages.upsert  -> buildMessagePayload  -> RouterClient.sendMessage
//   - messages.reaction-> buildReactionPayload -> RouterClient.sendMessage
// Both produce the same shape (RouterMessage), keeping the gateway's
// inbound contract identical for text/media and reactions.

import {
  jidNormalizedUser,
  type WAMessage,
  type WAMessageKey,
} from '@whiskeysockets/baileys';
import { extractReplyMeta } from './reply.js';

// Mirror chanlib.ClassifyEmoji: only negatives are listed; everything
// else (including unknown emoji) defaults to "like".
const NEGATIVE_EMOJI = new Set(['👎', '💩', '😡', '🤬', '💔', '🤮', '😢']);

export function classifyEmoji(emoji: string): 'like' | 'dislike' {
  return NEGATIVE_EMOJI.has(emoji) ? 'dislike' : 'like';
}

export interface RouterMessage {
  id: string;
  chat_jid: string;
  sender: string;
  sender_name: string;
  content: string;
  timestamp: number;
  is_group: boolean;
  verb?: string;
  reaction?: string;
  reply_to?: string;
  reply_to_text?: string;
  reply_to_sender?: string;
  attachment?: string;
  attachment_mime?: string;
  attachment_name?: string;
}

export interface ExtractedContent {
  content: string;
  mediaMime?: string;
  mediaFilename?: string;
  isVoiceNote: boolean;
}

// Build the textual representation + media metadata from a raw WAMessage.
// Media bytes are NOT downloaded here; the caller provides them via
// buildMessagePayload's mediaBuffer arg, because downloads need the
// live socket. This split keeps the function pure & testable.
export function extractContent(msg: WAMessage): ExtractedContent {
  const m = msg.message;
  if (!m) return { content: '', isVoiceNote: false };

  const text = m.conversation || m.extendedTextMessage?.text;
  if (text) return { content: text, isVoiceNote: false };

  // A press arrives as its own message kind carrying the id set on the button;
  // reading the id, never the display text, makes it the typed command it
  // stands for (EXTENDING.md).
  const press = pressedID(msg);
  if (press) return { content: press, isVoiceNote: false };

  const img = m.imageMessage;
  const vid = m.videoMessage;
  const aud = m.audioMessage;
  const doc =
    m.documentMessage ?? m.documentWithCaptionMessage?.message?.documentMessage;
  const sticker = m.stickerMessage;
  if (!img && !vid && !aud && !doc && !sticker)
    return { content: '', isVoiceNote: false };

  const caption = img?.caption || vid?.caption || doc?.caption || '';
  let description = '';
  if (img) description = '[Image]';
  else if (vid) description = '[Video]';
  else if (aud) description = aud.ptt ? '[Voice Note]' : '[Audio]';
  else if (doc)
    description = doc.fileName ? `[File: ${doc.fileName}]` : '[File]';
  else if (sticker) description = '[Sticker]';

  return {
    content: caption || description,
    mediaMime:
      img?.mimetype ||
      vid?.mimetype ||
      aud?.mimetype ||
      doc?.mimetype ||
      undefined,
    mediaFilename: doc?.fileName || undefined,
    isVoiceNote: !!aud?.ptt,
  };
}

// pressedID reads the option id back out of a button press, or '' when the
// message is not one. The four shapes are WhatsApp's, not ours: buttonsMessage
// and templateMessage are the older renders, interactiveMessage the current
// one, and a list picker answers with the row id.
export function pressedID(msg: WAMessage): string {
  const m = msg.message;
  if (!m) return '';
  const direct =
    m.buttonsResponseMessage?.selectedButtonId ||
    m.templateButtonReplyMessage?.selectedId ||
    m.listResponseMessage?.singleSelectReply?.selectedRowId;
  if (direct) return direct;
  const params =
    m.interactiveResponseMessage?.nativeFlowResponseMessage?.paramsJson;
  if (!params) return '';
  try {
    const parsed = JSON.parse(params) as { id?: string };
    return parsed.id ?? '';
  } catch {
    // A press we cannot read is a press the user made and nothing answered.
    console.warn('whapd: unreadable button response', params);
    return '';
  }
}

// True when this is a group JID (suffix @g.us). Broadcast lists and
// 1:1 chats land on the false branch.
export function isGroupJid(jid: string): boolean {
  return jid.endsWith('@g.us');
}

// WhatsApp names a person twice: by phone number (`@s.whatsapp.net`) and by a
// private id (`@lid`). Routes, links and stored chats hold the number, so a
// message that carries both goes by the number.
export function stableJid(jid: string, alt?: string | null): string {
  return jid.endsWith('@lid') && alt?.endsWith('@s.whatsapp.net')
    ? jidNormalizedUser(alt)
    : jid;
}

// A message can name a person by private id alone although the library has
// stored their number from an earlier one; phoneOf reads that store.
export async function withPhoneNumbers(
  key: WAMessageKey,
  phoneOf: (lid: string) => Promise<string | null>,
) {
  async function alternate(jid?: string | null, alt?: string) {
    if (alt || !jid?.endsWith('@lid')) return alt;
    return (await phoneOf(jid)) ?? undefined;
  }
  return {
    ...key,
    remoteJidAlt: await alternate(key.remoteJid, key.remoteJidAlt),
    participantAlt: await alternate(key.participant, key.participantAlt),
  };
}

// Build the RouterMessage for a regular (non-reaction) inbound message.
// mediaBuffer is passed in from the caller (main.ts) so the pure
// function stays free of Baileys socket plumbing.
export function buildMessagePayload(
  msg: WAMessage,
  extracted: ExtractedContent,
  mediaBuffer: Buffer | null,
  nowSec: () => number,
): RouterMessage | null {
  const { key } = msg;
  if (!key.remoteJid || key.remoteJid === 'status@broadcast') return null;
  if (key.fromMe) return null;
  if (!extracted.content && !mediaBuffer) return null;

  const jid = stableJid(key.remoteJid, key.remoteJidAlt);
  const rawSender = key.participant
    ? stableJid(key.participant, key.participantAlt)
    : jid;
  const senderName = msg.pushName || rawSender.split('@')[0];
  const ts = Number(msg.messageTimestamp) || nowSec();

  const payload: RouterMessage = {
    id: key.id || '',
    chat_jid: `whatsapp:${jid}`,
    sender: `whatsapp:${rawSender}`,
    sender_name: senderName,
    content: extracted.content,
    timestamp: ts,
    is_group: isGroupJid(jid),
  };

  if (mediaBuffer) {
    payload.attachment = mediaBuffer.toString('base64');
    if (extracted.mediaMime) payload.attachment_mime = extracted.mediaMime;
    if (extracted.mediaFilename)
      payload.attachment_name = extracted.mediaFilename;
  }

  const replyMeta = extractReplyMeta(msg);
  if (replyMeta) {
    payload.reply_to = replyMeta.replyTo;
    payload.reply_to_text = replyMeta.replyToText;
    if (replyMeta.replyToSender)
      payload.reply_to_sender = replyMeta.replyToSender;
  }

  return payload;
}

interface ReactionKey {
  remoteJid?: string | null;
  remoteJidAlt?: string | null;
  id?: string | null;
  participant?: string | null;
  participantAlt?: string | null;
}

export interface ReactionEvent {
  key: ReactionKey;
  reaction?: {
    text?: string | null;
    key?: ReactionKey;
    senderTimestampMs?: number | bigint;
  };
}

// Build the RouterMessage for a reaction. `verb` is set from
// classifyEmoji; the emoji itself is mirrored into the reaction field
// so the agent can render fidelity beyond the like/dislike split.
export function buildReactionPayload(
  ev: ReactionEvent,
  nowSec: () => number,
): RouterMessage | null {
  const text = ev.reaction?.text;
  if (!text) return null;
  if (!ev.key.remoteJid || ev.key.remoteJid === 'status@broadcast') return null;
  const jid = stableJid(ev.key.remoteJid, ev.key.remoteJidAlt);
  const targetId = ev.key.id || '';
  const by = ev.reaction?.key?.participant ? ev.reaction.key : ev.key;
  const senderJid = by.participant
    ? stableJid(by.participant, by.participantAlt)
    : jid;
  const tsMs = Number(ev.reaction?.senderTimestampMs ?? 0);
  const ts = tsMs > 0 ? Math.floor(tsMs / 1000) : nowSec();

  return {
    id: `${targetId}:r:${text}`,
    chat_jid: `whatsapp:${jid}`,
    sender: `whatsapp:${senderJid}`,
    sender_name: senderJid.split('@')[0],
    content: text,
    timestamp: ts,
    verb: classifyEmoji(text),
    reaction: text,
    reply_to: targetId,
    is_group: isGroupJid(jid),
  };
}
