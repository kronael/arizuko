"""Stub runed: answers POST /v1/runs by driving routd's per-turn MCP socket
the way an agent would (submit_status, reply, submit_turn), with no model.

Keywords in the newest user text pick the behaviour:
  slow   -> progress for ~15 s, then a reply
  fail   -> the turn ends with status error, no reply
  crash  -> HTTP 500 from /v1/runs, no MCP call
  long   -> a long markdown reply
  twice  -> two replies
  silent -> success with no reply
  (any)  -> a message with attachments gets "File received: <names>" appended
  flaky  -> the first run of a text fails, the next run of the same text answers
POST /v1/runs/stop ends the live runs of a folder, or the one named by turn_id:
the run stops at its next step and answers with outcome "stopped".
"""
import hashlib, http.server, json, os, re, socket, sys, threading, time, uuid

DATA = os.environ.get("DATA_DIR", "/srv/app/home")
PORT = int(os.environ.get("STUB_PORT", "8080"))
RUNS = {}  # turn_id -> (folder, threading.Event set by /v1/runs/stop)
RUNS_LOCK = threading.Lock()
FLAKY_SEEN = set()
LOG = open(os.environ.get("STUB_LOG", "/dev/stdout"), "a", buffering=1)


def log(*a):
    print(time.strftime("%H:%M:%S"), *a, file=LOG, flush=True)


class MCP:
    def __init__(self, path):
        self.s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        for _ in range(50):
            try:
                self.s.connect(path)
                break
            except OSError:
                time.sleep(0.1)
        else:
            raise RuntimeError("no socket " + path)
        self.f = self.s.makefile("rb")
        self.n = 0

    def call(self, method, params):
        self.n += 1
        msg = {"jsonrpc": "2.0", "id": self.n, "method": method, "params": params}
        self.s.sendall(json.dumps(msg).encode() + b"\n")
        line = self.f.readline()
        resp = json.loads(line) if line else {}
        log("mcp", method, json.dumps(resp)[:300])
        return resp

    def tool(self, name, args):
        return self.call("tools/call", {"name": name, "arguments": args})

    def close(self):
        self.s.close()


def last_text(batch):
    with open(os.path.join(DATA, "stub-last-batch.txt"), "w") as f:
        f.write(batch)
    msgs = re.findall(r"<message\s[^>]*>([^<]*)(?:\s*<attachment [^>]*/>)*</message>", batch, re.S)
    text = (msgs[-1] if msgs else batch[-300:])
    return re.split(r"\s*&lt;attachment ", text)[0].strip()


LONG = """Here is a longer answer so the page has to lay out real content.

## What the stub checked

1. The message arrived through routd.
2. The turn opened its MCP socket.
3. This reply went back through `reply`.

| Step | Owner | Result |
| --- | --- | --- |
| ingest | webd | ok |
| route | routd | ok |
| run | stub runed | ok |

```go
func main() {
\tfmt.Println("a code block wide enough to test horizontal overflow on a phone screen at 375 px")
}
```

A long unbreakable token: 0x9f2c4e1b7a3d5c8e6f0a1b2c3d4e5f60718293a4b5c6d7e8f9a0b1c2d3e4f5a6b7c8d9e0f1a2b3c4d5e6f7a8b9c0d1e2f3

> A quoted line, then a final paragraph of ordinary prose that runs long enough to wrap twice at desktop width and five times on a phone, so line length and spacing are visible in the screenshot."""


def run_turn(req):
    folder, turn_id, jid = req["folder"], req["turn_id"], req["chat_jid"]
    text = last_text(req.get("message_batch", ""))
    low = text.lower()
    log("run", folder, req.get("topic"), jid, turn_id, repr(text[:80]))
    if "crash" in low:
        return 500, {"error": "stub_crash", "message": "stub runed crashed on purpose"}
    stop = threading.Event()
    with RUNS_LOCK:
        RUNS[turn_id] = (folder, stop)
    try:
        return drive(req, folder, turn_id, jid, text, low, stop)
    finally:
        with RUNS_LOCK:
            RUNS.pop(turn_id, None)


def drive(req, folder, turn_id, jid, text, low, stop):
    sid = req.get("session_id") or "stub-" + uuid.uuid4().hex[:8]
    sock = os.path.join(DATA, "ipc", folder, "t-" + hashlib.sha256(turn_id.encode()).hexdigest()[:12], "gated.sock")
    m = MCP(sock)
    try:
        m.call("initialize", {"protocolVersion": "2025-03-26", "capabilities": {},
                              "clientInfo": {"name": "stub-runed", "version": "0"}})
        steps = ["Reading your message", "Writing the answer"]
        pause = 1.5
        if "slow" in low:
            steps = ["Reading your message", "Looking through the files", "Comparing three options", "Writing the answer"]
            pause = 4
        for s in steps:
            m.call("submit_status", {"turn_id": turn_id, "session_id": sid, "text": s, "source": "status",
                                     "snapshot": None})
            if stop.wait(pause):
                return 200, {"run_id": "stub-" + turn_id[:8], "outcome": "stopped", "terminal": True}
        if "flaky" in low and low not in FLAKY_SEEN:
            FLAKY_SEEN.add(low)
            m.call("submit_turn", {"turn_id": turn_id, "session_id": sid, "status": "error",
                                   "error": "stub: the first try of a flaky request fails"})
            return 200, {"run_id": "stub-" + turn_id[:8], "outcome": "error", "error": "stub failure", "terminal": True}
        if "fail" in low:
            m.call("submit_turn", {"turn_id": turn_id, "session_id": sid, "status": "error",
                                   "error": "stub: the model refused this request"})
            return 200, {"run_id": "stub-" + turn_id[:8], "outcome": "error", "error": "stub failure", "terminal": True}
        if "silent" not in low:
            body = LONG if "long" in low else f"Stub reply in `{folder}`: you said “{text[:200]}”."
            files = re.findall(r'&lt;attachment [^>]*?filename=&quot;(.*?)&quot;', req.get("message_batch", ""))
            if files:
                body += " File received: " + ", ".join(files)
            m.tool("reply", {"chatJid": jid, "text": body})
            if "twice" in low:
                time.sleep(1)
                m.tool("reply", {"chatJid": jid, "text": "And a second reply in the same turn."})
        m.call("submit_turn", {"turn_id": turn_id, "session_id": sid, "status": "success", "harness": "stub"})
    finally:
        m.close()
    return 200, {"run_id": "stub-" + turn_id[:8], "outcome": "ok"}


def stop_runs(body):
    killed = False
    with RUNS_LOCK:
        for turn_id, (folder, ev) in RUNS.items():
            if folder == body.get("folder") and body.get("turn_id", turn_id) == turn_id:
                ev.set()
                killed = True
    return killed


class H(http.server.BaseHTTPRequestHandler):
    def send(self, code, body):
        b = json.dumps(body).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(b)))
        self.end_headers()
        self.wfile.write(b)

    def do_GET(self):
        if self.path == "/health":
            return self.send(200, {"ok": True, "stub": True})
        if self.path.startswith("/v1/spawn_sessions") or self.path.startswith("/v1/audit"):
            return self.send(200, [])
        return self.send(404, {"error": "stub runed: no route " + self.path})

    def do_POST(self):
        n = int(self.headers.get("Content-Length") or 0)
        raw = self.rfile.read(n)
        if self.path == "/v1/runs":
            try:
                code, body = run_turn(json.loads(raw))
            except Exception as e:  # report, never hang routd
                log("error", repr(e))
                code, body = 200, {"run_id": "stub-err", "outcome": "error", "error": repr(e)}
            return self.send(code, body)
        if self.path == "/v1/runs/stop":
            return self.send(200, {"killed": stop_runs(json.loads(raw or b"{}"))})
        return self.send(404, {"error": "stub runed: no route " + self.path})

    def log_message(self, *a):
        pass


http.server.ThreadingHTTPServer(("127.0.0.1", PORT), H).serve_forever()
