import fs from 'node:fs';
import type { WASocket } from '@whiskeysockets/baileys';
import { log } from './log.js';

// State of the pair-flow. `idle` = normal socket or no creds yet.
// `requesting` = waiting on Baileys to mint a code. `pending` = code
// in operator hands, waiting for phone-side entry to fire `open`.
export type PairState = 'idle' | 'requesting' | 'pending' | 'unauthenticated';

export interface PairStatus {
  state: PairState;
  since?: number; // unix sec the state was entered
  expires_at?: number; // unix sec the pending code expires
}

export interface StartResult {
  code: string;
  expires_at: number;
}

// Thrown by requestPair when the call is rate-limited or racing another
// pair. Carries an HTTP-status hint the server layer maps directly.
export class PairError extends Error {
  constructor(
    public status: number,
    message: string,
  ) {
    super(message);
  }
}

// PAIR_TTL_MS: how long the operator has to type the code into the
// phone before we wipe state. WhatsApp's UI typically shows the code
// for ~60s; matching keeps the agent's "expired" message honest.
export const PAIR_TTL_MS = 60_000;

// dashd drops a start after 15 s (fetchPairStart, dashd/channels.go), and a code
// that arrives later reaches nobody.
export const PAIR_CODE_TIMEOUT_MS = 12_000;

// RATE_WINDOW_MS / RATE_MAX: WhatsApp bans the account on excess
// link-device attempts; 5/hr is a self-imposed guard well under that.
const RATE_WINDOW_MS = 60 * 60 * 1000;
const RATE_MAX = 5;

// A socket that asks for a new link, beside the live one and with credentials of
// its own. The build path is injected to keep WhapdBot testable without Baileys.
export type SocketBuilder = (phone: string) => Promise<{
  sock: WASocket;
  codePromise: Promise<string>;
  pairedPromise: Promise<void>; // resolves once the phone took the code and the new credentials are on disk
}>;

// Link is the live connection the pair flow stands beside.
export interface Link {
  connected: () => boolean;
  adopt: () => void; // put the new credentials in place of the live ones
  connect: () => Promise<void>; // open the live connection from the credentials in place
}

export class WhapdBot {
  sock: WASocket | null = null;
  suspended = false; // connect() reconnect loop checks this
  private pairing: PairStatus = { state: 'idle' };
  private attempt = 0; // the running or the last pair flow
  private starts: number[] = []; // unix-ms timestamps of recent starts
  private deadline: ReturnType<typeof setTimeout> | null = null;
  private build: SocketBuilder;
  private authDirExists: () => boolean;
  private link: Link;

  constructor(build: SocketBuilder, authDirExists: () => boolean, link: Link) {
    this.build = build;
    this.authDirExists = authDirExists;
    this.link = link;
  }

  // Mark the bot unauthenticated once the connect() loop has detected a
  // 401-style invalidation (or never had creds). The status endpoint
  // reads this so dashd can render "session lost".
  markUnauthenticated(): void {
    this.pairing = { state: 'unauthenticated', since: nowSec() };
  }

  markIdle(): void {
    if (this.deadline) {
      clearTimeout(this.deadline);
      this.deadline = null;
    }
    this.pairing = { state: 'idle' };
  }

  getStatus(): PairStatus {
    if (this.pairing.state === 'idle' && !this.authDirExists()) {
      return { state: 'unauthenticated' };
    }
    // Redact the code: only requestPair() returns it.
    const { state, since, expires_at } = this.pairing;
    const out: PairStatus = { state };
    if (since !== undefined) out.since = since;
    if (expires_at !== undefined) out.expires_at = expires_at;
    return out;
  }

  // requestPair allows one requesting/pending window at a time and refuses the
  // rest at once, so that no start waits past dashd's deadline. It returns the
  // code and its expiry once Baileys mints the code; what the phone does with it
  // settles in the background.
  async requestPair(phone: string): Promise<StartResult> {
    if (
      this.pairing.state === 'requesting' ||
      this.pairing.state === 'pending'
    ) {
      throw new PairError(429, 'pair in progress');
    }
    this.pruneStarts();
    if (this.starts.length >= RATE_MAX) {
      throw new PairError(429, 'too many attempts');
    }
    this.starts.push(Date.now());
    const attempt = ++this.attempt;

    this.pairing = { state: 'requesting', since: nowSec() };
    this.suspended = true;

    // The live link stays up until the phone takes the code. `suspended` holds
    // the reconnect loop, which would exit the process after ten tries.
    let timer: ReturnType<typeof setTimeout> | undefined;
    const late = new Promise<never>((_, reject) => {
      timer = setTimeout(
        () => reject(new Error('WhatsApp gave no pairing code in time')),
        PAIR_CODE_TIMEOUT_MS,
      );
    });
    const building = this.build(phone);
    let built;
    let code: string;
    try {
      built = await Promise.race([building, late]);
      // It rejects when the socket ends, also before the code: a rejection that
      // nobody handles ends the process.
      built.pairedPromise.catch(() => {});
      code = await Promise.race([built.codePromise, late]);
    } catch (e) {
      // An abandoned attempt ends its socket, also one that is still being built.
      building.then(
        ({ sock, codePromise, pairedPromise }) => {
          codePromise.catch(() => {});
          pairedPromise.catch(() => {});
          endSock(sock);
        },
        () => {},
      );
      this.resume();
      throw new PairError(500, String((e as Error).message ?? e));
    } finally {
      clearTimeout(timer);
    }

    const expiresAt = Math.floor((Date.now() + PAIR_TTL_MS) / 1000);
    this.pairing = {
      state: 'pending',
      since: nowSec(),
      expires_at: expiresAt,
    };
    this.deadline = setTimeout(
      () => this.expirePending(built.sock),
      PAIR_TTL_MS,
    );

    // Background: the phone took the code, so the new link replaces the old.
    built.pairedPromise.then(
      () => {
        if (!this.isPending(attempt)) return; // expired: a newer flow may run
        endSock(this.sock);
        this.sock = null;
        try {
          this.link.adopt();
        } catch (e) {
          log('error', 'new credentials not adopted', { err: String(e) });
        }
        log('info', 'pair completed; connecting with the new link');
        this.resume();
      },
      (err) => {
        if (!this.isPending(attempt)) return;
        log('error', 'pair failed', { err: String(err) });
        this.resume();
      },
    );

    return { code, expires_at: expiresAt };
  }

  private isPending(attempt: number): boolean {
    return this.pairing.state === 'pending' && this.attempt === attempt;
  }

  private expirePending(builtSock: WASocket): void {
    if (this.pairing.state !== 'pending') return;
    log('warn', 'pair expired without phone entry');
    this.resume();
    endSock(builtSock);
  }

  // resume ends the pair flow: the live link still stands, or it is opened again
  // from the credentials in place. A dead link reads `unauthenticated` until the
  // connection opens.
  private resume(): void {
    this.markIdle();
    if (this.sock && this.link.connected()) {
      this.suspended = false;
      return;
    }
    // Ended while suspended, so its close starts no reconnect of its own.
    endSock(this.sock);
    this.sock = null;
    this.suspended = false;
    this.markUnauthenticated();
    this.link.connect().catch((e) => {
      log('error', 'reconnect after pairing failed', { err: String(e) });
    });
  }

  private pruneStarts(): void {
    const cutoff = Date.now() - RATE_WINDOW_MS;
    this.starts = this.starts.filter((t) => t > cutoff);
  }
}

// end() finishes later, and a save the socket does then would overwrite the
// credentials that took the place of its own.
function endSock(sock: WASocket | null): void {
  sock?.ev.removeAllListeners('creds.update');
  try {
    sock?.end(undefined);
  } catch {}
}

// adoptCreds moves a new link's credential files over the old ones. creds.json
// goes last: a crash before it leaves the old one, which reads as a dead link.
export function adoptCreds(from: string, to: string): void {
  const files = (dir: string) =>
    fs
      .readdirSync(dir, { withFileTypes: true })
      .filter((e) => e.isFile())
      .map((e) => e.name);
  if (!authDirHasCreds(from)) throw new Error(`no credentials in ${from}`);
  for (const name of files(to)) {
    if (name !== 'creds.json') fs.rmSync(`${to}/${name}`);
  }
  for (const name of files(from)) {
    if (name !== 'creds.json')
      fs.renameSync(`${from}/${name}`, `${to}/${name}`);
  }
  fs.renameSync(`${from}/creds.json`, `${to}/creds.json`);
}

function nowSec(): number {
  return Math.floor(Date.now() / 1000);
}

// authDirExistsFn: utility used by main.ts to expose creds-presence to
// the bot without tying WhapdBot to a specific path.
export function authDirHasCreds(dir: string): boolean {
  try {
    return fs.statSync(`${dir}/creds.json`).size > 0;
  } catch {
    return false;
  }
}
