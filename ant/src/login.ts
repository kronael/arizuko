#!/usr/local/bin/bun
import fs from 'fs';
import net from 'net';
import os from 'os';
import path from 'path';
import { fileURLToPath } from 'url';
import { loginAdapters, loginEnv, type LoginAdapter } from './login-adapters.js';
import { MCP_SOCK } from './mcp.js';

export type LoginFrame =
  | { kind: 'challenge'; url: string; code?: string }
  | { kind: 'done'; credential: string }
  | { kind: 'failed'; error: string };

// A sign-in link wraps at the terminal's width, and no link is this long.
const COLUMNS = 4000;
// A terminal UI reads a code and its Enter in one chunk as pasted text.
const ENTER_DELAY_MS = 300;

export function plainText(output: string) {
  return output
    .replace(/\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)/g, '')
    .replace(/\x1b\[[0-9;]*[A-Hf]/g, ' ')
    .replace(/\x1b[[(][0-9:;<=>?]*[ -/]*[@-~]/g, '')
    .replace(/\x1b[78=>]/g, '');
}

export function findChallenge(adapter: LoginAdapter, text: string): LoginFrame | undefined {
  // The rest of a link can still be on its way until something follows it.
  const url = new RegExp(`(${adapter.url.source})\\s`).exec(text)?.[1];
  if (!url) return undefined;
  if (!adapter.code) return { kind: 'challenge', url };
  const code = new RegExp(`(${adapter.code.source})\\s`).exec(text)?.[1];
  return code ? { kind: 'challenge', url, code } : undefined;
}

// findOutcome reads what a CLI that stays open has already printed.
export function findOutcome({ credential, refused }: LoginAdapter, text: string): LoginFrame | undefined {
  const printed = 'printed' in credential && new RegExp(`(${credential.printed.source})\\s`).exec(text)?.[1];
  if (printed) return { kind: 'done', credential: printed };
  const error = refused && new RegExp(`(${refused.source})[\\r\\n]`).exec(text)?.[1];
  return error ? { kind: 'failed', error } : undefined;
}

function readOutcome(adapter: LoginAdapter, home: string, text: string, exit: number): LoginFrame {
  const printed = findOutcome(adapter, `${text}\n`);
  if (printed) return printed;
  const { credential } = adapter;
  const file = 'file' in credential && path.join(home, credential.file);
  if (exit === 0 && file && fs.existsSync(file)) return { kind: 'done', credential: fs.readFileSync(file, 'utf8') };
  return { kind: 'failed', error: text.trim().split(/[\r\n]+/).at(-1) || `exit ${exit}` };
}

export async function runLogin(
  adapter: LoginAdapter,
  home: string,
  send: (frame: LoginFrame) => void,
  onCode: (enter: (code: string) => void) => void,
) {
  let output = '';
  let isChallenged = false;
  let outcome: LoginFrame | undefined;
  const decoder = new TextDecoder();
  if ('file' in adapter.credential)
    fs.mkdirSync(path.dirname(path.join(home, adapter.credential.file)), { recursive: true });
  const child = Bun.spawn(adapter.argv, {
    cwd: home,
    env: loginEnv(home, process.env),
    terminal: {
      cols: COLUMNS,
      rows: 50,
      data: (_, bytes) => {
        output += decoder.decode(bytes, { stream: true });
        const text = plainText(output);
        const challenge = isChallenged ? undefined : findChallenge(adapter, text);
        if (challenge) {
          isChallenged = true;
          send(challenge);
        }
        outcome ??= findOutcome(adapter, text);
        if (outcome) child.kill();
      },
    },
  });
  onCode((code) => {
    child.terminal?.write(code);
    setTimeout(() => child.terminal?.write('\r'), ENTER_DELAY_MS);
  });
  const exit = await child.exited;
  output += decoder.decode();
  send(outcome ?? readOutcome(adapter, home, plainText(output), exit));
}

async function main() {
  const { service } = JSON.parse(await Bun.stdin.text()) as { service: string };
  const adapter = loginAdapters[service];
  if (!adapter) throw new Error(`unknown login service ${JSON.stringify(service)}`);
  const conn = net.createConnection(MCP_SOCK);
  const home = fs.mkdtempSync(path.join(os.tmpdir(), 'login-'));
  await runLogin(
    adapter,
    home,
    (frame) => conn.write(JSON.stringify(frame) + '\n'),
    (enter) => {
      let rest = '';
      conn.setEncoding('utf8');
      conn.on('data', (chunk) => {
        const lines = (rest + chunk).split('\n');
        rest = lines.pop() ?? '';
        for (const line of lines) enter((JSON.parse(line) as { code: string }).code);
      });
    },
  );
  await new Promise<void>((resolve) => conn.end(() => resolve()));
}

if (process.argv[1] && fs.realpathSync(fileURLToPath(import.meta.url)) === fs.realpathSync(process.argv[1])) {
  main().then(
    () => process.exit(0),
    (err) => {
      console.error(`login: ${err instanceof Error ? err.message : String(err)}`);
      process.exit(1);
    },
  );
}
