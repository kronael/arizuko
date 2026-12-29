import { expect, test } from 'bun:test';
import fs from 'fs';
import os from 'os';
import path from 'path';
import { loginAdapters, type LoginAdapter } from './login-adapters.js';
import { findChallenge, findOutcome, plainText, runLogin, type LoginFrame } from './login.js';

const { claude, codex, agy } = loginAdapters;

test('a link counts only once something follows it', () => {
  const link = 'https://accounts.google.com/o/oauth2/auth?client_id=1&state=ab';
  expect(findChallenge(agy, `Open:\n  ${link}`)).toBeUndefined();
  expect(findChallenge(agy, `Open:\n  ${link}cd\r\n`)).toEqual({ kind: 'challenge', url: `${link}cd` });
});

test('codex waits for both the link and the one-time code', () => {
  const text = plainText('1. Open\r\n   \x1b[94mhttps://auth.openai.com/codex/device\x1b[0m\r\n');
  expect(findChallenge(codex, text)).toBeUndefined();
  expect(findChallenge(codex, `${text}2. Enter\r\n   ${plainText('\x1b[94mSTMO-RNW65\x1b[0m')}\r\n`)).toEqual({
    kind: 'challenge', url: 'https://auth.openai.com/codex/device', code: 'STMO-RNW65',
  });
});

test('claude prints its token, or a refusal, and stays open', () => {
  expect(findOutcome(claude, 'Paste code here if prompted\r\n')).toBeUndefined();
  expect(findOutcome(claude, 'Your token:\r\nsk-ant-oat01-ab_C-d')).toBeUndefined();
  expect(findOutcome(claude, 'Your token:\r\nsk-ant-oat01-ab_C-d\r\n')).toEqual({ kind: 'done', credential: 'sk-ant-oat01-ab_C-d' });
  expect(findOutcome(claude, "OAuth error: That code wasn't accepted.\r\nPress Enter to retry")).toEqual({
    kind: 'failed', error: "OAuth error: That code wasn't accepted.",
  });
});

async function login(script: string, adapter: Partial<LoginAdapter>, code?: string) {
  const home = fs.mkdtempSync(path.join(os.tmpdir(), 'login-test-'));
  const frames: LoginFrame[] = [];
  let enter = (_: string) => {};
  try {
    await runLogin(
      { argv: ['sh', '-c', script], url: /https:\/\/\S+/, credential: { file: 'login.json' }, ...adapter },
      home,
      (frame) => {
        frames.push(frame);
        if (frame.kind === 'challenge' && code) enter(code);
      },
      (write) => { enter = write; },
    );
  } finally {
    fs.rmSync(home, { recursive: true, force: true });
  }
  return frames;
}

test('a pasted code reaches the CLI and its login file comes back', async () => {
  expect(await login('echo https://x.test/a; read code; printf %s "$code" > login.json', {}, 'c0de#st')).toEqual([
    { kind: 'challenge', url: 'https://x.test/a' },
    { kind: 'done', credential: 'c0de#st' },
  ]);
});

test('a CLI that fails reports its last line', async () => {
  const [, last] = await login('echo https://x.test/a; echo token exchange failed; exit 1', {});
  expect(last).toEqual({ kind: 'failed', error: 'token exchange failed' });
});

test('a CLI that stays open ends when it has printed its token', async () => {
  const frames = await login('echo https://x.test/a; echo tok-1; sleep 60', { credential: { printed: /tok-\d+/ } });
  expect(frames.at(-1)).toEqual({ kind: 'done', credential: 'tok-1' });
});

test('output that arrives in pieces is never read short', () => {
  const link = 'https://auth.openai.com/codex/device\r\n';
  expect(findChallenge(codex, `${link}STMO-RNW6`)).toBeUndefined();
  expect(findOutcome(claude, 'OAuth error: That co')).toBeUndefined();
});

test('a cursor move separates words', () => {
  expect(plainText('sk-ant-oat01-ab\x1b[6;1HStore this token')).toBe('sk-ant-oat01-ab Store this token');
  expect(plainText('\x1b[38:2::9:9:9mlink\x1b[0m')).toBe('link');
});

test('a token printed as the last bytes is stored, not shown as an error', async () => {
  const frames = await login('echo https://x.test/a; printf tok-1', { credential: { printed: /tok-\d+/ } });
  expect(frames.at(-1)).toEqual({ kind: 'done', credential: 'tok-1' });
});
