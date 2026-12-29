import { mock } from 'bun:test';
import { EventEmitter } from 'node:events';
import fs from 'node:fs';
import pino from 'pino';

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
      // The library can save the credentials once more while it shuts down.
      ev.emit('creds.update');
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
  const { jidNormalizedUser, normalizeMessageContent } =
    await import('@whiskeysockets/baileys');
  mock.module('@whiskeysockets/baileys', () => ({
    jidNormalizedUser,
    normalizeMessageContent,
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
  // One connection that hands whapd the events of WHAPD_FIXTURE_EVENTS, and
  // the library's own store of private ids and phone numbers, filled from
  // WHAPD_FIXTURE_PAIRS.
  const { jidNormalizedUser, normalizeMessageContent } =
    await import('@whiskeysockets/baileys');
  const { LIDMappingStore } =
    await import('@whiskeysockets/baileys/lib/Signal/lid-mapping.js');
  const rows: Record<string, string | null> = {};
  const lidMapping = new LIDMappingStore(
    {
      get: async (_, ids) => {
        if (ids.some((id) => id.startsWith('666'))) throw new Error('corrupt');
        return Object.fromEntries(ids.map((id) => [id, rows[id]])) as never;
      },
      set: async (data) => void Object.assign(rows, data['lid-mapping']),
      transaction: async (work) => work(),
      isInTransaction: () => false,
    },
    pino({ level: 'silent' }),
  );
  await lidMapping.storeLIDPNMappings(
    JSON.parse(process.env['WHAPD_FIXTURE_PAIRS'] ?? '[]'),
  );
  const events: [string, unknown][] = JSON.parse(
    process.env['WHAPD_FIXTURE_EVENTS']!,
  );
  const ev = new EventEmitter();
  mock.module('@whiskeysockets/baileys', () => ({
    default: () => ({
      ev,
      signalRepository: { lidMapping },
      readMessages: async () => {},
      end: () => {},
    }),
    Browsers: { macOS: () => [] },
    DisconnectReason: { loggedOut: 401 },
    downloadMediaMessage: async () => Buffer.from('media'),
    fetchLatestWaWebVersion: async () => ({}),
    jidNormalizedUser,
    makeCacheableSignalKeyStore: (keys: unknown) => keys,
    normalizeMessageContent,
    useMultiFileAuthState: async () => ({
      state: { creds: {}, keys: {} },
      saveCreds: async () => {},
    }),
  }));
  ev.on('newListener', (name) => {
    for (const [event, payload] of events) {
      if (event === name) queueMicrotask(() => ev.emit(event, payload));
    }
  });
  await import('./main.js');
}
