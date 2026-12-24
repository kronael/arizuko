import { test, expect } from 'bun:test';
import net from 'net';
import fs from 'fs';
import os from 'os';
import path from 'path';
import { runInteractive } from './index.js';
import { claudeHarness } from './claude.js';
import { codexHarness } from './codex.js';
import { PI_SETTINGS, piHarness } from './pi.js';
import { decodeFrames, encodeFrame } from './tty.js';
import type { Harness, Turn } from './backend.js';

const SESSION = '0b0d6a4e-1c1f-4b7e-9a55-0d8f3f1f4c11';
const KEY = 'sk-ant-api03-abcdefghijklmnopqrstuvwxyz';

function tmp() {
  return fs.mkdtempSync(path.join(os.tmpdir(), 'interactive-'));
}

function turnIn(dir: string, extra: Partial<Turn> & { env?: Record<string, string> } = {}): Turn {
  return {
    prompt: '',
    cwd: dir,
    turnID: 'tui-1',
    deadline: Infinity,
    ...extra,
    env: { CLAUDE_CONFIG_DIR: `${dir}/claude`, CODEX_HOME: `${dir}/codex`, ...extra.env },
  };
}

// bridgedBy also reads the system prompt file the argv names, which goes when the TUI ends.
async function bridgedBy(harness: Harness, turn: Turn) {
  let seen = { argv: [] as string[], env: {} as Record<string, string>, system: undefined as string | undefined };
  await harness.tui(turn, async (argv, env) => {
    const file = after(argv, '--system-prompt-file') ?? after(argv, '--system-prompt');
    seen = { argv, env, system: file && fs.existsSync(file) ? fs.readFileSync(file, 'utf8') : undefined };
    return 0;
  });
  return seen;
}

async function argvOf(harness: Harness, turn: Turn) {
  return (await bridgedBy(harness, turn)).argv;
}

function after(args: string[], flag: string) {
  const at = args.indexOf(flag);
  return at < 0 ? undefined : args[at + 1];
}

/** A turn that names no model runs Opus 5.6 at high effort, and the opus subagent is defined at xhigh. */
test('claude defaults to Opus 5.6 at high and defines the opus agent at xhigh', async () => {
  const args = await argvOf(claudeHarness, turnIn(tmp()));
  expect(after(args, '--model')).toBe('claude-opus-5-6');
  expect(after(args, '--effort')).toBe('high');
  const { opus } = JSON.parse(after(args, '--agents')!);
  expect(opus).toMatchObject({ model: 'claude-opus-5-6', effort: 'xhigh' });
});

/** Opus 5.6 named by hand also runs at high; a chosen effort wins; another model keeps the CLI's own. */
test('claude default effort yields to the turn', async () => {
  const named = await argvOf(claudeHarness, { ...turnIn(tmp()), model: 'claude-opus-5-6' });
  expect(after(named, '--effort')).toBe('high');
  const chosen = await argvOf(claudeHarness, { ...turnIn(tmp()), effort: 'low' });
  expect(after(chosen, '--effort')).toBe('low');
  const model = await argvOf(claudeHarness, { ...turnIn(tmp()), model: 'claude-sonnet-5' });
  expect(after(model, '--model')).toBe('claude-sonnet-5');
  expect(after(model, '--effort')).toBeUndefined();
});

/** A stored session id resumes under claude; the turn's SDK options become flags and no MCP server is added. */
test('claude resumes a stored session whose transcript exists', async () => {
  const dir = tmp();
  fs.mkdirSync(`${dir}/claude/projects/-home-node`, { recursive: true });
  fs.writeFileSync(`${dir}/claude/projects/-home-node/${SESSION}.jsonl`, '');
  const { argv: args, system } = await bridgedBy(claudeHarness, turnIn(dir, { continuity: SESSION, model: 'claude-x', effort: 'high', systemPrompt: 'be brief' }));
  expect(args.slice(0, 3)).toEqual(['claude', '--resume', SESSION]);
  expect(args).not.toContain('--session-id');
  expect(after(args, '--model')).toBe('claude-x');
  expect(after(args, '--effort')).toBe('high');
  expect(system).toBe('be brief');
  expect(args).not.toContain('--system-prompt');
  expect(Object.keys(JSON.parse(after(args, '--agents')!))).toContain('opus');
  expect(args).toContain('--strict-mcp-config');
});

/** A stored id with no transcript is created under that id; no stored id starts fresh. */
test('claude starts under the stored id when its transcript is gone, and fresh without one', async () => {
  const dir = tmp();
  const gone = await argvOf(claudeHarness, turnIn(dir, { continuity: SESSION }));
  expect(gone.slice(0, 3)).toEqual(['claude', '--session-id', SESSION]);
  expect(gone).not.toContain('--resume');
  const fresh = await argvOf(claudeHarness, turnIn(dir));
  expect(fresh).not.toContain('--resume');
  expect(fresh).not.toContain('--session-id');
});

/** The first-run file carries the three onboarding answers, and the key suffix only when an API key is set. */
test('claude writes .claude.json with the key suffix only for an API key', async () => {
  const dir = tmp();
  await argvOf(claudeHarness, turnIn(dir));
  const bare = JSON.parse(fs.readFileSync(`${dir}/claude/.claude.json`, 'utf8'));
  expect(bare).toEqual({
    hasCompletedOnboarding: true,
    bypassPermissionsModeAccepted: true,
    projects: { '/home/node': { hasTrustDialogAccepted: true } },
  });
  await argvOf(claudeHarness, turnIn(dir, { env: { ANTHROPIC_API_KEY: KEY } }));
  const keyed = JSON.parse(fs.readFileSync(`${dir}/claude/.claude.json`, 'utf8'));
  expect(keyed.customApiKeyResponses.approved).toEqual([KEY.slice(-20)]);
  expect(fs.readFileSync(`${dir}/claude/.claude.json`, 'utf8')).not.toContain(KEY);
});

/** codex drops the exec-only flags and the MCP servers, keeps the turn's flags, and switches the update prompt off. */
test('codex resumes with the turn flags minus the exec ones', async () => {
  const dir = tmp();
  const tools = { arizuko: { command: 'x', args: [] } };
  const args = await argvOf(codexHarness, turnIn(dir, { continuity: 'thread-1', model: 'gpt-x', tools }));
  expect(args.slice(0, 2)).toEqual(['codex', 'resume']);
  expect(args).toContain('thread-1');
  expect(args).toContain('check_for_update_on_startup=false');
  expect(after(args, '-m')).toBe('gpt-x');
  for (const gone of ['exec', '--json', '-', '--skip-git-repo-check', '--ignore-user-config'])
    expect(args).not.toContain(gone);
  expect(args.join(' ')).not.toContain('mcp_servers');
});

/** A fresh codex session has no resume word and no stored id. */
test('codex starts fresh without a stored id', async () => {
  const dir = tmp();
  const args = await argvOf(codexHarness, turnIn(dir));
  expect(args[0]).toBe('codex');
  expect(args).not.toContain('resume');
  expect(after(args, '--cd')).toBe(dir);
});

/** The gateway becomes codex's model provider in the TUI as on a turn. */
test('codex points the TUI at the gateway', async () => {
  const args = await argvOf(codexHarness, turnIn(tmp(), { env: { MODEL_GATEWAY_URL: 'http://gw/', MODEL_GATEWAY_KEY: 'k' } }));
  expect(args).toContain('model_providers.gateway.base_url="http://gw/v1"');
});

/** auth.json is written from the API key only with no staged file and no gateway. */
test('codex writes auth.json only when nothing else supplies a login', async () => {
  const dir = tmp();
  const auth = `${dir}/codex/auth.json`;
  await argvOf(codexHarness, turnIn(dir, { env: { MODEL_GATEWAY_URL: 'http://gw', OPENAI_API_KEY: 'sk-1' } }));
  expect(fs.existsSync(auth)).toBe(false);
  await argvOf(codexHarness, turnIn(dir));
  expect(fs.existsSync(auth)).toBe(false);
  await argvOf(codexHarness, turnIn(dir, { env: { CODEX_API_KEY: 'sk-2' } }));
  expect(JSON.parse(fs.readFileSync(auth, 'utf8'))).toEqual({ OPENAI_API_KEY: 'sk-2' });
  fs.writeFileSync(auth, '{"staged":true}');
  await argvOf(codexHarness, turnIn(dir, { env: { OPENAI_API_KEY: 'sk-3' } }));
  expect(fs.readFileSync(auth, 'utf8')).toBe('{"staged":true}');
});

/** pi resumes in its group session dir, drops the print-mode flags and the MCP extension, and starts fresh without an id. */
test('pi resumes in the group session dir', async () => {
  const dir = tmp();
  const { argv: args, system } = await bridgedBy(piHarness, turnIn(dir, { continuity: 'pi-1', systemPrompt: 'sys' }));
  expect(args[0]).toBe('pi');
  expect(after(args, '--session-dir')).toBe(`${dir}/.pi/sessions`);
  expect(after(args, '--session')).toBe('pi-1');
  expect(system).toBe('sys');
  for (const gone of ['-p', '--mode', 'builtin:mcp']) expect(args).not.toContain(gone);
  expect(args.some((a) => a.startsWith('@'))).toBe(false);
  expect(await argvOf(piHarness, turnIn(dir))).not.toContain('--session');
});

/** A 150,000-byte system prompt travels as a file: the argv stays small enough to exec, and the file goes with the TUI. */
test('a large system prompt is passed as a file and the argv still execs', async () => {
  const prompt = 'x'.repeat(150_000);
  for (const harness of [claudeHarness, piHarness]) {
    let file = '';
    await harness.tui(turnIn(tmp(), { systemPrompt: prompt }), async (argv, env) => {
      file = after(argv, '--system-prompt-file') ?? after(argv, '--system-prompt')!;
      expect(fs.readFileSync(file, 'utf8')).toBe(prompt);
      expect(argv.join(' ').length).toBeLessThan(20_000);
      expect(await Bun.spawn(['/bin/true', ...argv.slice(1)], { env }).exited).toBe(0);
      return 0;
    });
    expect(fs.existsSync(file)).toBe(false);
  }
});

/** The pi TUI runs in the agent dir a pi turn gets: PI_CODING_AGENT_DIR holds the retry settings. */
test('pi runs in the agent dir of a turn', async () => {
  let settings = '';
  await piHarness.tui(turnIn(tmp()), async (_, env) => {
    settings = fs.readFileSync(`${env.PI_CODING_AGENT_DIR}/settings.json`, 'utf8');
    return 0;
  });
  expect(JSON.parse(settings)).toEqual(PI_SETTINGS);
});

/** The pi TUI's agent dir is removed when the UI ends, whether it exits or throws. */
test('pi removes its agent dir after the TUI ends', async () => {
  const { env } = await bridgedBy(piHarness, turnIn(tmp()));
  expect(fs.existsSync(env.PI_CODING_AGENT_DIR)).toBe(false);
  let failingDir = '';
  await expect(piHarness.tui(turnIn(tmp()), async (_, env) => {
    failingDir = env.PI_CODING_AGENT_DIR;
    throw new Error('boom');
  })).rejects.toThrow('boom');
  expect(fs.existsSync(failingDir)).toBe(false);
});

async function runStub(env: Record<string, string>, sessionId?: string) {
  const dir = tmp();
  const cwd = `${dir}/home`;
  fs.mkdirSync(cwd);
  const bin = `${dir}/bin`;
  fs.mkdirSync(bin);
  for (const name of ['claude', 'codex', 'pi'])
    fs.writeFileSync(`${bin}/${name}`, '#!/bin/sh\necho "$0 $@ TERM=$TERM PWD=$(pwd)"\nexit 3\n', { mode: 0o755 });
  const sock = `${dir}/s.sock`;
  let raw = Buffer.alloc(0);
  const closed = Promise.withResolvers<void>();
  const server = net.createServer((conn) => {
    conn.on('close', () => closed.resolve());
    conn.on('data', (chunk) => { raw = Buffer.concat([raw, chunk]); });
    const size = new Uint8Array(4);
    new DataView(size.buffer).setUint16(0, 24);
    new DataView(size.buffer).setUint16(2, 80);
    conn.write(encodeFrame('w', size));
  });
  await new Promise<void>((ok) => server.listen(sock, ok));
  const code = await runInteractive(
    { prompt: '', groupFolder: 'f', chatJid: 'j', sessionId },
    { PATH: `${bin}:/usr/bin:/bin`, CLAUDE_CONFIG_DIR: `${dir}/claude`, CODEX_HOME: `${dir}/codex`, ...env },
    sock,
    cwd,
  );
  await closed.promise;
  server.close();
  const decoded = decodeFrames(raw);
  expect(decoded.rest.length).toBe(0);
  const text = decoded.frames.map((f) => Buffer.from(f.body).toString()).join('');
  return { cwd, code, text, kinds: new Set(decoded.frames.map((f) => f.kind)) };
}

/** runInteractive bridges the stub TUI: the socket carries only terminal frames, TERM is set, and the child's exit code returns. */
test('runInteractive returns the stub harness exit code over frames only', async () => {
  const { cwd, code, text, kinds } = await runStub({ ARIZUKO_BACKEND: 'claude' }, SESSION);
  expect(code).toBe(3);
  expect([...kinds]).toEqual(['d']);
  expect(text).toContain(`--session-id ${SESSION}`);
  expect(text).toContain('TERM=xterm-256color');
  expect(text).toContain(`PWD=${cwd}`);
});

/** The frame's harness selects the TUI, and a frame with no session id starts fresh. */
test('runInteractive runs the harness the frame names', async () => {
  const { text } = await runStub({ ARIZUKO_HARNESS: '{"backend":"codex"}' });
  expect(text).toContain('/bin/codex ');
  expect(text).not.toContain('resume');
});

/** The TUI's env gets the gateway pair as a turn's does: claude's base URL and token. */
test('claude translates the gateway pair into its env', async () => {
  const { env } = await bridgedBy(claudeHarness, turnIn(tmp(), { env: { MODEL_GATEWAY_URL: 'http://gw/', MODEL_GATEWAY_KEY: 'virt' } }));
  expect(env.ANTHROPIC_BASE_URL).toBe('http://gw');
  expect(env.ANTHROPIC_AUTH_TOKEN).toBe('virt');
});
