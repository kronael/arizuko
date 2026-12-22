import { test, expect } from 'bun:test';
import net from 'net';
import { mkdtempSync } from 'fs';
import { tmpdir } from 'os';
import path from 'path';
import { bridgeTty, decodeFrames, encodeFrame } from './tty.js';
import type { TtyFrame } from './tty.js';

const fixture: { kind: 'd' | 'w'; body: string; wire: string }[] =
  await Bun.file(
    path.join(import.meta.dir, '../testdata/tty-frames.json'),
  ).json();

const env = { PATH: process.env.PATH ?? '' };

function windowSize(rows: number, cols: number) {
  const body = new Uint8Array(4);
  new DataView(body.buffer).setUint16(0, rows);
  new DataView(body.buffer).setUint16(2, cols);
  return encodeFrame('w', body);
}

async function listen() {
  const sock = path.join(mkdtempSync(path.join(tmpdir(), 'tty-')), 's.sock');
  let conn!: net.Socket;
  const connected = Promise.withResolvers<void>();
  const server = net.createServer((c) => {
    conn = c;
    connected.resolve();
  });
  await new Promise<void>((ok) => server.listen(sock, ok));
  return { sock, server, connected: connected.promise, conn: () => conn };
}

function collect(conn: net.Socket) {
  const frames: TtyFrame[] = [];
  const closed = Promise.withResolvers<void>();
  let rest: Uint8Array = new Uint8Array(0);
  conn.on('data', (chunk) => {
    const decoded = decodeFrames(Buffer.concat([rest, chunk]));
    rest = decoded.rest;
    frames.push(...decoded.frames);
  });
  conn.on('close', () => closed.resolve());
  const text = () =>
    frames
      .filter((f) => f.kind === 'd')
      .map((f) => Buffer.from(f.body).toString())
      .join('');
  async function until(part: string) {
    for (let i = 0; i < 200 && !text().includes(part); i++) await Bun.sleep(10);
    return text();
  }
  return { until, text, closed: closed.promise };
}

/**
 * Each fixture entry encodes to its wire bytes and decodes back to its kind
 * and body, whole or fed one byte at a time.
 */
test('codec matches the shared fixture', () => {
  for (const { kind, body, wire } of fixture) {
    const bodyBytes = Buffer.from(body, 'hex');
    const wireBytes = Buffer.from(wire, 'hex');
    expect(Buffer.from(encodeFrame(kind, bodyBytes))).toEqual(wireBytes);
    const whole = decodeFrames(wireBytes);
    expect(whole.rest.length).toBe(0);
    expect(whole.frames.map((f) => [f.kind, Buffer.from(f.body)])).toEqual([
      [kind, bodyBytes],
    ]);
  }
});

/**
 * A stream of every fixture entry split into 7-byte reads decodes to the same
 * frames in order, with no bytes left over.
 */
test('decodeFrames reassembles split reads', () => {
  const stream = Buffer.concat(fixture.map((f) => Buffer.from(f.wire, 'hex')));
  const frames: TtyFrame[] = [];
  let rest: Uint8Array = new Uint8Array(0);
  for (let at = 0; at < stream.length; at += 7) {
    const decoded = decodeFrames(
      Buffer.concat([rest, stream.subarray(at, at + 7)]),
    );
    rest = decoded.rest;
    frames.push(...decoded.frames);
  }
  expect(rest.length).toBe(0);
  expect(frames.map((f) => Buffer.from(f.body).toString('hex'))).toEqual(
    fixture.map((f) => f.body),
  );
});

/**
 * A d header whose length needs more than 16 bits waits for its body: the
 * truncated frame decodes to nothing and all 5 bytes stay unread.
 */
test('decodeFrames keeps a truncated wide-length frame', () => {
  const decoded = decodeFrames(Uint8Array.of(0x64, 0, 1, 0x18, 0));
  expect(decoded.frames).toEqual([]);
  expect(decoded.rest.length).toBe(5);
});

/**
 * An unknown kind byte fails loudly instead of desynchronising the stream.
 */
test('decodeFrames rejects an unknown kind', () => {
  expect(() => decodeFrames(Uint8Array.of(0x78, 0, 0))).toThrow(
    'unknown frame kind',
  );
});

/**
 * stty prints the size of the first w frame, input echoes back as d frames, a
 * later w resizes, and the exit code returns when the socket closes.
 */
test('bridgeTty sizes, echoes, resizes and ends on socket close', async () => {
  const { sock, server, connected, conn } = await listen();
  const exited = bridgeTty(
    ['sh', '-c', 'stty size; cat; stty size'],
    process.cwd(),
    env,
    sock,
  );
  await connected;
  const seen = collect(conn());
  conn().write(windowSize(30, 100));
  expect(await seen.until('30 100')).toContain('30 100');

  conn().write(encodeFrame('d', Buffer.from('hello\n')));
  expect(await seen.until('hello\r\nhello')).toContain('hello\r\nhello');

  conn().write(windowSize(40, 120));
  conn().write(encodeFrame('d', Buffer.from([4])));
  expect(await seen.until('40 120')).toContain('40 120');
  expect(await exited).toBe(0);
  await seen.closed;
  server.close();
});

/**
 * A socket that closes while the TUI still runs kills the child, and the
 * bridge resolves non-zero instead of hanging.
 */
test('closing the socket ends the child', async () => {
  const { sock, server, connected, conn } = await listen();
  const exited = bridgeTty(['sh', '-c', 'echo up; cat'], process.cwd(), env, sock);
  await connected;
  const seen = collect(conn());
  conn().write(windowSize(24, 80));
  await seen.until('up');
  conn().destroy();
  expect(await exited).not.toBe(0);
  server.close();
});

/**
 * The TUI's own exit code comes back from bridgeTty.
 */
test('the exit code passes through', async () => {
  const { sock, server, connected, conn } = await listen();
  const exited = bridgeTty(['sh', '-c', 'exit 3'], process.cwd(), env, sock);
  await connected;
  conn().write(windowSize(24, 80));
  expect(await exited).toBe(3);
  server.close();
});

/**
 * A socket closed before any w frame returns 1 and spawns nothing.
 */
test('closing before the first size spawns nothing', async () => {
  const { sock, server, connected, conn } = await listen();
  const marker = path.join(path.dirname(sock), 'spawned');
  const exited = bridgeTty(['sh', '-c', `touch ${marker}`], process.cwd(), env, sock);
  await connected;
  conn().destroy();
  expect(await exited).toBe(1);
  expect(await Bun.file(marker).exists()).toBe(false);
  server.close();
});

/**
 * A TUI that prints and exits at once still delivers every byte before the
 * connection closes, on 20 runs in a row.
 */
test('output written just before exit is delivered', async () => {
  for (let i = 0; i < 20; i++) {
    const { sock, server, connected, conn } = await listen();
    const exited = bridgeTty(['sh', '-c', 'yes x | head -n 20000; echo last-words; exit 5'], process.cwd(), env, sock);
    await connected;
    const seen = collect(conn());
    conn().write(windowSize(24, 80));
    expect(await exited).toBe(5);
    await seen.closed;
    expect(seen.text()).toContain('last-words');
    server.close();
  }
});

/**
 * A reader that stalls while the TUI prints 2 MB and exits: bridgeTty resolves
 * only after the socket took every byte, and the last line arrives.
 */
test('a slow reader still receives the last line', async () => {
  const { sock, server, connected, conn } = await listen();
  const exited = bridgeTty(['sh', '-c', "head -c 2000000 /dev/zero | tr '\\0' x; echo; echo last-words"], process.cwd(), env, sock);
  await connected;
  const seen = collect(conn());
  conn().pause();
  conn().write(windowSize(24, 80));
  let resumed = false;
  setTimeout(() => {
    resumed = true;
    conn().resume();
  }, 500);
  expect(await exited).toBe(0);
  expect(resumed).toBe(true);
  await seen.closed;
  expect(seen.text()).toContain('last-words');
  server.close();
});

/**
 * A reader that never reads while the TUI prints 40 MB: the bridge gives up
 * once its buffered bytes pass the bound, and the TUI is killed.
 */
test('a reader that never drains ends the run instead of filling memory', async () => {
  const { sock, server, connected, conn } = await listen();
  const exited = bridgeTty(['sh', '-c', "head -c 40000000 /dev/zero | tr '\\0' x; sleep 30"], process.cwd(), env, sock);
  exited.catch(() => {});
  await connected;
  conn().pause();
  conn().write(windowSize(24, 80));
  await expect(exited).rejects.toThrow('too slow');
  server.close();
});

/**
 * A TUI that traps SIGTERM is killed after the grace once the socket closes,
 * and bridgeTty resolves with the kill's code.
 */
test('a TUI that ignores SIGTERM is killed after the socket closes', async () => {
  const { sock, server, connected, conn } = await listen();
  const exited = bridgeTty(['sh', '-c', 'trap "" TERM; echo up; while :; do sleep 1; done'], process.cwd(), env, sock);
  await connected;
  const seen = collect(conn());
  conn().write(windowSize(24, 80));
  await seen.until('up');
  conn().destroy();
  expect(await exited).toBe(137);
  server.close();
});
