import { mock } from 'bun:test';
import { EventEmitter } from 'node:events';
import fs from 'node:fs';

if (process.env['WHAPD_FIXTURE'] === 'pair') {
  // WhatsApp as the pair flow meets it: dead credentials close with 401, a new
  // identity gets a code and closes with 515 once the phone took it, and the
  // credentials of that identity then open. As in the library, end() emits
  // `close` only after its shutdown, and once.
  type Creds = { dead?: boolean; me?: string };
  const make = ({ auth }: { auth: { creds: Creds } }) => {
    const ev = new EventEmitter();
    let closed = false;
    const close = (statusCode?: number) => {
      if (closed) return;
      closed = true;
      ev.emit('connection.update', {
        connection: 'close',
        lastDisconnect: { error: { output: { statusCode } } },
      });
    };
    setTimeout(
      () => {
        if (auth.creds.dead) close(401);
        else if (auth.creds.me && !closed)
          ev.emit('connection.update', { connection: 'open' });
      },
      Number(process.env['WHAPD_FIXTURE_OPEN_MS'] ?? 10),
    );
    return {
      ev,
      end: () => void setTimeout(close, 20),
      sendPresenceUpdate: async () => {},
      requestPairingCode: async (phone: string) => {
        if (auth.creds.dead) throw new Error('Connection Closed');
        setTimeout(() => {
          auth.creds.me = phone;
          close(515);
        }, 300);
        return 'ABCD1234';
      },
    };
  };
  mock.module('@whiskeysockets/baileys', () => ({
    default: make,
    Browsers: { macOS: () => [] },
    DisconnectReason: { loggedOut: 401, restartRequired: 515 },
    downloadMediaMessage: async () => Buffer.alloc(0),
    fetchLatestWaWebVersion: async () => ({}),
    makeCacheableSignalKeyStore: (keys: unknown) => keys,
    useMultiFileAuthState: async (dir: string) => {
      // One line per connection, naming the credentials it was opened with.
      fs.appendFileSync(
        `${process.env['WHAPD_STATE_DIR']}/connections`,
        `${dir}\n`,
      );
      const file = `${dir}/creds.json`;
      const creds: Creds = fs.existsSync(file)
        ? JSON.parse(fs.readFileSync(file, 'utf-8'))
        : {};
      return {
        state: { creds, keys: {} },
        saveCreds: async () => fs.writeFileSync(file, JSON.stringify(creds)),
      };
    },
  }));
  await import('./main.js');
} else if (process.env['WHAPD_FIXTURE']) {
  const ev = new EventEmitter();
  mock.module('@whiskeysockets/baileys', () => ({
    default: () => ({ ev, readMessages: async () => {}, end: () => {} }),
    Browsers: { macOS: () => [] },
    DisconnectReason: { loggedOut: 401 },
    downloadMediaMessage: async () => Buffer.alloc(0),
    fetchLatestWaWebVersion: async () => ({}),
    makeCacheableSignalKeyStore: (keys: unknown) => keys,
    useMultiFileAuthState: async () => ({
      state: { creds: {}, keys: {} },
      saveCreds: async () => {},
    }),
  }));
  ev.on('newListener', (event) => {
    if (
      event === 'messages.reaction' &&
      process.env['WHAPD_FIXTURE'] === 'reaction'
    )
      queueMicrotask(() =>
        ev.emit('messages.reaction', [
          {
            key: { remoteJid: 'human@s.whatsapp.net', id: 'target-1' },
            reaction: { text: '👍' },
          },
        ]),
      );
    if (
      event === 'messages.upsert' &&
      process.env['WHAPD_FIXTURE'] !== 'reaction'
    )
      queueMicrotask(() =>
        ev.emit('messages.upsert', {
          messages: [
            {
              key: {
                remoteJid: 'human@s.whatsapp.net',
                id: 'human-1',
                fromMe: false,
              },
              pushName: 'Hermes',
              message: { conversation: 'hello' },
            },
          ],
        }),
      );
  });
  await import('./main.js');
}
