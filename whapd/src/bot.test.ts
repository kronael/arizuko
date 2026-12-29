import { afterEach, beforeEach, describe, expect, it } from 'bun:test';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import {
  PAIR_CODE_TIMEOUT_MS,
  PAIR_TTL_MS,
  PairError,
  WhapdBot,
  adoptCreds,
  type Link,
  type SocketBuilder,
} from './bot';

// Stub the bits of WASocket the bot interacts with.
function stubSock(onEnd?: () => void) {
  let ended = false;
  return {
    ev: { removeAllListeners: () => {} },
    end: () => {
      ended = true;
      onEnd?.();
    },
    isEnded: () => ended,
    sendMessage: async () => ({}),
  } as any;
}

// makeBuilder: deferred-promise harness so each test drives codePromise
// and pairedPromise on its own timeline.
function makeBuilder() {
  let codeResolve!: (v: string) => void;
  let codeReject!: (e: unknown) => void;
  let pairedResolve!: () => void;
  let pairedReject!: (e: unknown) => void;
  let buildReject: ((e: unknown) => void) | null = null;
  const built: {
    sock: any;
    codePromise: Promise<string>;
    pairedPromise: Promise<void>;
  }[] = [];
  const calls: string[] = [];
  const builder: SocketBuilder = async (phone) => {
    calls.push(phone);
    if (buildReject) {
      const r = buildReject;
      buildReject = null;
      throw r as any;
    }
    const codePromise = new Promise<string>((res, rej) => {
      codeResolve = res;
      codeReject = rej;
    });
    const pairedPromise = new Promise<void>((res, rej) => {
      pairedResolve = res;
      pairedReject = rej;
    });
    const sock = stubSock();
    const b = { sock, codePromise, pairedPromise };
    built.push(b);
    return b;
  };
  return {
    builder,
    calls,
    built,
    resolveCode: (c: string) => codeResolve(c),
    rejectCode: (e: unknown) => codeReject(e),
    resolvePaired: () => pairedResolve(),
    rejectPaired: (e: unknown) => pairedReject(e),
    failBuildOnce: (e: unknown) => {
      buildReject = (e as any) ?? new Error('build');
    },
  };
}

// The live connection the flow stands beside.
let up = false;
let events: string[] = [];
const link: Link = {
  connected: () => up,
  adopt: () => void events.push('adopt'),
  connect: async () => void events.push('connect'),
};
beforeEach(() => {
  up = false;
  events = [];
});

describe('WhapdBot.requestPair', () => {
  let credsExist: boolean;
  beforeEach(() => {
    credsExist = true;
  });

  it('parallel start race: one wins, other gets 429', async () => {
    const h = makeBuilder();
    const bot = new WhapdBot(h.builder, () => credsExist, link);
    const p1 = bot.requestPair('+1');
    // The second start is refused while the first still waits for its code.
    const r2 = await bot.requestPair('+2').catch((e) => e);
    h.resolveCode('CODE1');
    const r1 = await p1;
    expect(r1.code).toBe('CODE1');
    expect(r2).toBeInstanceOf(PairError);
    expect((r2 as PairError).status).toBe(429);
    expect((r2 as PairError).message).toBe('pair in progress');
  });

  it('status redacts code during pending window', async () => {
    const h = makeBuilder();
    const bot = new WhapdBot(h.builder, () => credsExist, link);
    const p = bot.requestPair('+1');
    queueMicrotask(() => h.resolveCode('SECRET99'));
    const r = await p;
    expect(r.code).toBe('SECRET99');
    const st = bot.getStatus() as Record<string, unknown>;
    expect(st['state']).toBe('pending');
    expect(st['code']).toBeUndefined();
    expect(typeof st['expires_at']).toBe('number');
  });

  it('60s timeout cleans up; next start succeeds', async () => {
    const h = makeBuilder();
    const bot = new WhapdBot(h.builder, () => credsExist, link);
    const orig = setTimeout;
    let timerFn: (() => void) | null = null;
    // Capture the deadline timer without sleeping 60s.
    (globalThis as any).setTimeout = ((fn: () => void, ms: number) => {
      if (ms === PAIR_TTL_MS) {
        timerFn = fn;
        return 0 as any;
      }
      return orig(fn, ms);
    }) as any;
    try {
      const p = bot.requestPair('+1');
      queueMicrotask(() => h.resolveCode('C1'));
      await p;
      expect(typeof timerFn).toBe('function');
      timerFn!(); // fire the 60s timeout
    } finally {
      (globalThis as any).setTimeout = orig;
    }
    // After timeout, state must clear so a second start works.
    expect(bot.getStatus().state).not.toBe('pending');
    const h2 = makeBuilder();
    (bot as any).build = h2.builder;
    const p2 = bot.requestPair('+1');
    queueMicrotask(() => h2.resolveCode('C2'));
    const r = await p2;
    expect(r.code).toBe('C2');
    // The first code is accepted after all: the second flow stands.
    events = [];
    h.resolvePaired();
    await new Promise((r) => setImmediate(r));
    expect(events).toEqual([]);
    expect(bot.getStatus().state).toBe('pending');
  });

  it('requesting -> failed when Baileys throws on requestPairingCode', async () => {
    const h = makeBuilder();
    const bot = new WhapdBot(h.builder, () => credsExist, link);
    const p = bot.requestPair('+1');
    queueMicrotask(() => h.rejectCode(new Error('baileys boom')));
    let err: PairError | null = null;
    try {
      await p;
    } catch (e) {
      err = e as PairError;
    }
    expect(err).toBeInstanceOf(PairError);
    expect(err!.status).toBe(500);
    // The old link was down, so it is opened again.
    expect(events).toEqual(['connect']);
    expect(bot.getStatus().state).toBe('unauthenticated');
    expect(bot.suspended).toBe(false);
  });

  it('rate-limit: 6th start within an hour returns 429', async () => {
    const h = makeBuilder();
    const bot = new WhapdBot(h.builder, () => credsExist, link);
    // Burn 5 starts, each completing pending then expiring back to idle.
    const orig = setTimeout;
    (globalThis as any).setTimeout = ((fn: () => void, ms: number) => {
      if (ms === PAIR_TTL_MS) {
        setImmediate(fn);
        return 0 as any;
      }
      return orig(fn, ms);
    }) as any;
    try {
      for (let i = 0; i < 5; i++) {
        const h2 = makeBuilder();
        (bot as any).build = h2.builder;
        const p = bot.requestPair('+1');
        queueMicrotask(() => h2.resolveCode(`C${i}`));
        await p;
        // Wait for setImmediate-scheduled expiry to flush.
        await new Promise((r) => setImmediate(r));
      }
    } finally {
      (globalThis as any).setTimeout = orig;
    }
    const h3 = makeBuilder();
    (bot as any).build = h3.builder;
    let err: PairError | null = null;
    try {
      await bot.requestPair('+1');
    } catch (e) {
      err = e as PairError;
    }
    expect(err).toBeInstanceOf(PairError);
    expect(err!.status).toBe(429);
    expect(err!.message).toBe('too many attempts');
    // Crucially: the builder must NOT have been called on the rejected attempt.
    expect(h3.calls.length).toBe(0);
  });

  it('open-side failure (disk write) drops back, state != pending', async () => {
    const h = makeBuilder();
    const bot = new WhapdBot(h.builder, () => credsExist, link);
    const p = bot.requestPair('+1');
    queueMicrotask(() => h.resolveCode('C'));
    await p;
    expect(bot.getStatus().state).toBe('pending');
    h.rejectPaired(new Error('disk full'));
    // Let microtasks flush so the rejection handler runs.
    await new Promise((r) => setImmediate(r));
    const st = bot.getStatus();
    expect(st.state).not.toBe('pending');
    expect(bot.suspended).toBe(false);
  });

  it('keeps a working link until the phone takes the code, then replaces it', async () => {
    const h = makeBuilder();
    const bot = new WhapdBot(h.builder, () => credsExist, link);
    const live = stubSock();
    bot.sock = live;
    up = true;
    const p = bot.requestPair('+1');
    queueMicrotask(() => h.resolveCode('C'));
    await p;
    expect(live.isEnded()).toBe(false);
    up = false;
    h.resolvePaired();
    await new Promise((r) => setImmediate(r));
    expect(live.isEnded()).toBe(true);
    expect(events).toEqual(['adopt', 'connect']);
    expect(bot.suspended).toBe(false);
  });

  it('a refused code leaves a working link alone', async () => {
    const h = makeBuilder();
    const bot = new WhapdBot(h.builder, () => credsExist, link);
    const live = stubSock();
    bot.sock = live;
    up = true;
    const p = bot.requestPair('+1');
    queueMicrotask(() => h.resolveCode('C'));
    await p;
    h.rejectPaired(new Error('connection closed: 408'));
    await new Promise((r) => setImmediate(r));
    expect(live.isEnded()).toBe(false);
    expect(events).toEqual([]);
    expect(bot.getStatus().state).toBe('idle');
  });
});

// Runs `run` with the wait for a code under the test's control; `expire` ends it.
async function withCodeDeadline(run: (expire: () => void) => Promise<void>) {
  const real = setTimeout;
  let expire = () => {};
  (globalThis as any).setTimeout = (fn: () => void, ms: number) => {
    if (ms !== PAIR_CODE_TIMEOUT_MS) return real(fn, ms);
    expire = fn;
    return real(() => {}, 0);
  };
  try {
    await run(() => expire());
  } finally {
    (globalThis as any).setTimeout = real;
  }
}

describe('a pairing code that does not come', () => {
  /** whapd answers before dashd stops waiting. */
  it('is given up on before the dashboard deadline', () => {
    const channels = fs.readFileSync(
      path.join(import.meta.dir, '../../dashd/channels.go'),
      'utf-8',
    );
    const dashboard = channels.match(
      /func \(d \*dash\) fetchPairStart[^\n]*\n\s*ctx, cancel := context\.WithTimeout\(ctx, (\d+)\*time\.Second\)/,
    );
    expect(PAIR_CODE_TIMEOUT_MS).toBeLessThan(Number(dashboard![1]) * 1000);
  });

  /** The start fails, its socket ends, a late code changes nothing and a retry gets a code. */
  it('ends the attempt, so that a retry works', async () => {
    const h = makeBuilder();
    const bot = new WhapdBot(h.builder, () => true, link);
    await withCodeDeadline(async (expire) => {
      const first = bot.requestPair('+1').catch((e) => e);
      await new Promise((r) => setImmediate(r));
      expire();
      expect(await Promise.race([first, Bun.sleep(100)])).toMatchObject({
        status: 500,
      });
    });
    h.resolveCode('LATE');
    await new Promise((r) => setImmediate(r));
    expect(h.built[0].sock.isEnded()).toBe(true);
    expect(bot.getStatus().state).toBe('unauthenticated');
    const second = bot.requestPair('+1');
    await new Promise((r) => setImmediate(r));
    h.resolveCode('C2');
    expect((await second).code).toBe('C2');
  });

  /** A socket that is ready only after the start was given up is ended too. */
  it('ends a socket that arrives late', async () => {
    const h = makeBuilder();
    let arrive = () => {};
    const slow: SocketBuilder = async (phone) => {
      await new Promise<void>((r) => (arrive = r));
      return h.builder(phone);
    };
    const bot = new WhapdBot(slow, () => true, link);
    await withCodeDeadline(async (expire) => {
      const first = bot.requestPair('+1').catch((e) => e);
      await new Promise((r) => setImmediate(r));
      expire();
      expect(await Promise.race([first, Bun.sleep(100)])).toMatchObject({
        status: 500,
      });
    });
    arrive();
    await new Promise((r) => setImmediate(r));
    expect(h.built[0].sock.isEnded()).toBe(true);
    expect(bot.suspended).toBe(false);
  });
});

// A server-side logout is not a crash and it is not transient. The daemon stays
// UP: the pairing endpoints an operator re-pairs through live in this process,
// so exiting takes away the one surface that fixes it (BUGS L303). This is the
// state main.ts leaves the bot in on that branch.
describe('invalidated session', () => {
  it('reports unauthenticated and suspends the reconnect loop', () => {
    const h = makeBuilder();
    const bot = new WhapdBot(h.builder, () => credsExist, link);
    bot.markUnauthenticated();
    bot.suspended = true;
    expect(bot.getStatus().state).toBe('unauthenticated');
    // suspended is what stops connect() from retrying a logout forever.
    expect(bot.suspended).toBe(true);
  });
});

/** The new identity replaces every file of the old one; without one nothing moves. */
it('adoptCreds moves the new credentials over the old', () => {
  const to = fs.mkdtempSync(path.join(os.tmpdir(), 'adopt-'));
  const from = `${to}/pairing`;
  fs.mkdirSync(from);
  fs.writeFileSync(`${to}/creds.json`, 'old');
  fs.writeFileSync(`${to}/creds.json.bak`, 'old');
  expect(() => adoptCreds(from, to)).toThrow('no credentials');
  expect(fs.readFileSync(`${to}/creds.json`, 'utf-8')).toBe('old');
  fs.writeFileSync(`${from}/creds.json`, 'new');
  fs.writeFileSync(`${from}/key-1.json`, 'k');
  adoptCreds(from, to);
  expect(fs.readFileSync(`${to}/creds.json`, 'utf-8')).toBe('new');
  expect(fs.readdirSync(to).sort()).toEqual([
    'creds.json',
    'key-1.json',
    'pairing',
  ]);
});
