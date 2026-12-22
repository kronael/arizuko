import net from 'net';

export type TtyFrame = { kind: 'd' | 'w'; body: Uint8Array };

const DATA_HEAD_BYTES = 5;
const WINDOW_HEAD_BYTES = 1;
const WINDOW_SIZE_BYTES = 4;
const KILL_GRACE_MS = 1000;
// Bun's terminal API cannot pause the pty read, so output the socket has not
// taken is bounded here instead; past it the operator's terminal is too slow.
const MAX_BUFFERED_BYTES = 8 << 20;

export function encodeFrame(kind: 'd' | 'w', body: Uint8Array) {
  const head = kind === 'd' ? DATA_HEAD_BYTES : WINDOW_HEAD_BYTES;
  const wire = new Uint8Array(head + body.length);
  wire[0] = kind.charCodeAt(0);
  if (kind === 'd') new DataView(wire.buffer).setUint32(1, body.length);
  wire.set(body, head);
  return wire;
}

export function decodeFrames(buf: Uint8Array) {
  const frames: TtyFrame[] = [];
  const view = new DataView(buf.buffer, buf.byteOffset, buf.length);
  let at = 0;
  while (at < buf.length) {
    const kind = String.fromCharCode(buf[at]);
    let head: number;
    let size: number;
    if (kind === 'd') {
      if (buf.length - at < DATA_HEAD_BYTES) break;
      head = DATA_HEAD_BYTES;
      size = view.getUint32(at + 1);
    } else if (kind === 'w') {
      head = WINDOW_HEAD_BYTES;
      size = WINDOW_SIZE_BYTES;
    } else {
      throw new Error(`tty: unknown frame kind 0x${buf[at].toString(16)}`);
    }
    if (buf.length - at < head + size) break;
    frames.push({ kind, body: buf.slice(at + head, at + head + size) });
    at += head + size;
  }
  return { frames, rest: buf.slice(at) };
}

function windowSize(body: Uint8Array) {
  const view = new DataView(body.buffer, body.byteOffset, body.length);
  return { rows: view.getUint16(0), cols: view.getUint16(2) };
}

export function bridgeTty(
  argv: string[],
  cwd: string,
  env: Record<string, string>,
  sock: string,
): Promise<number> {
  return new Promise((resolve, reject) => {
    const conn = net.createConnection(sock);
    let rest: Uint8Array = new Uint8Array(0);
    let proc: Bun.Subprocess | undefined;

    function start({ rows, cols }: { rows: number; cols: number }) {
      const child = Bun.spawn(argv, {
        cwd,
        env,
        terminal: {
          rows,
          cols,
          data: (_, bytes) => {
            if (conn.writableLength > MAX_BUFFERED_BYTES) conn.destroy(new Error('tty: the operator terminal is too slow'));
            else conn.write(encodeFrame('d', bytes));
          },
        },
      });
      proc = child;
      void child.exited.then((code) => {
        if (conn.destroyed) resolve(code);
        else conn.end(() => resolve(code));
      });
    }

    conn.on('data', (chunk) => {
      try {
        const decoded = decodeFrames(Buffer.concat([rest, chunk]));
        rest = decoded.rest;
        for (const { kind, body } of decoded.frames) {
          if (kind === 'd') {
            proc?.terminal?.write(body);
            continue;
          }
          const size = windowSize(body);
          if (proc) proc.terminal?.resize(size.cols, size.rows);
          else start(size);
        }
      } catch (err) {
        conn.destroy(err as Error);
      }
    });
    conn.on('error', reject);
    conn.on('close', () => {
      if (!proc) return resolve(1);
      proc.kill();
      const stuck = setTimeout(() => proc?.kill('SIGKILL'), KILL_GRACE_MS);
      void proc.exited.then(() => clearTimeout(stuck));
    });
  });
}
