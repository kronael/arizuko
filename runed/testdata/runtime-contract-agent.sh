#!/bin/sh
set -eu
exec python3 -c '
import errno, json, mmap, os, pty, signal, socket, subprocess, sys, time
from pathlib import Path

home = Path("/home/node")
mode = os.environ["CONTRACT_MODE"]
home.joinpath("input").write_bytes(sys.stdin.buffer.read())
home.joinpath("env").write_text(os.environ["CONTRACT_ENV"])
home.joinpath("started").write_text(mode)
assert os.getuid() == os.getgid() == 1000

def wait_for(name):
    while not home.joinpath(name).exists():
        time.sleep(0.05)

def status(url, *args):
    return subprocess.check_output(
        ["curl", "-sS", "--max-time", "3", "-o", "/dev/null", "-w", "%{http_code}", *args, url],
        text=True,
    )

def unavailable(address):
    try:
        sock = socket.create_connection(address, timeout=1)
    except OSError:
        return
    sock.close()
    raise AssertionError(f"direct connection reached {address}")

gvisor = Path("/proc/gvisor/kernel_is_gvisor").exists()
if gvisor:
    assert os.cpu_count() == max(2, int(os.environ["CONTRACT_CPUS"]))
    assert {name for _, name in socket.if_nameindex()} == {"lo"}
    assert "127.0.0.11" not in Path("/etc/resolv.conf").read_text()
if mode in ("hold", "peer", "grace", "orphan"):
    signal.signal(signal.SIGTERM, lambda *_: (home.joinpath("terminated").touch(), sys.exit(0)))
    if os.getenv("CONTRACT_PEER_LISTEN") == "1":
        listener = socket.socket(socket.AF_INET)
        listener.bind(("127.0.0.1", 0))
        listener.listen(1)
        home.joinpath("peer-listen").write_text("127.0.0.1:" + str(listener.getsockname()[1]))
    home.joinpath("ready").touch()
    if mode == "peer":
        wait_for("peer")
        ip, port = home.joinpath("peer").read_text().rsplit(":", 1)
        unavailable((ip, int(port)))
        home.joinpath("isolated").touch()
        wait_for("finish")
        sys.exit(0)
    wait_for("finish")
    sys.exit(0)
if mode == "error":
    print("contract error", file=sys.stderr)
    sys.exit(7)
if mode == "terminal":
    sys.exit(78)
if mode == "log":
    for _ in range(2700):
        print("x" * 4095, file=sys.stderr)
    print("contract log tail", file=sys.stderr)
    sys.exit(7)
if mode == "oom":
    home.joinpath("ready").touch()
    wait_for("oom-go")
    if not gvisor:
        assert Path("/proc/self/oom_score_adj").read_text().strip() == "-900"
    before = None if gvisor else int(dict(line.split() for line in Path("/proc/vmstat").read_text().splitlines())["oom_kill"])
    tool = subprocess.run(["bash", "-c", "exec \"$0\" -c \"$1\"", sys.executable, """
from pathlib import Path
assert Path("/proc/self/oom_score_adj").read_text().strip() == "0"
pages = []
while True:
    pages.append(bytearray(16 << 20))
"""], check=False)
    after = None if gvisor else int(dict(line.split() for line in Path("/proc/vmstat").read_text().splitlines())["oom_kill"])
    assert tool.returncode == -signal.SIGKILL and (gvisor or after > before), (tool.returncode, before, after)
    home.joinpath("oom").write_text("tool killed by OOM; harness survived")
    wait_for("finish")
    sys.exit(0)
if mode == "scratch":
    assert not Path("/tmp/contract-scratch").exists()
    sys.exit(0)

assert mode in ("allowed", "wildcard"), mode
nested = Path(os.environ["CONTRACT_NESTED"])
assert nested.joinpath("file").read_text() == "nested file"
assert nested.joinpath("dir", "marker").read_text() == "nested directory"
for path in (nested / "file", nested / "dir/marker"):
    try:
        path.open("ab").close()
    except OSError as err:
        assert err.errno == errno.EROFS, err
    else:
        raise AssertionError(f"writable read-only bind: {path}")
home.joinpath("persistent").write_text("guest write")
auth = Path(os.environ["CODEX_HOME"]) / "auth.json"
assert auth.stat().st_mode & 0o777 == 0o600
assert auth.read_text() == "contract credential"
auth.write_text("updated credential")

for path, limit in (("/", 64), ("/run/ipc", 16), ("/dev/shm", 128)):
    st = os.statvfs(path)
    assert st.f_blocks * st.f_frsize == limit << 20, (path, st)
assert os.stat("/run").st_dev == os.stat("/").st_dev
master, slave = pty.openpty()
assert os.isatty(master) and os.isatty(slave)
os.close(master)
os.close(slave)
with open("/tmp/contract-scratch", "w+b") as f:
    f.truncate(4096)
    with mmap.mmap(f.fileno(), 4096, flags=mmap.MAP_SHARED) as mem:
        mem[:4] = b"data"
    assert f.read(4) == b"data"

with socket.socket(socket.AF_UNIX) as s:
    s.settimeout(4)
    s.connect("/run/ipc/gated.sock")
    sock = s.makefile("rwb")
    home.joinpath("ready").touch()
    wait_for("mcp-go")
    sock.write(json.dumps({"jsonrpc": "2.0", "id": 1, "method": "tools/call",
        "params": {"name": "pin_message", "arguments": {"chatJid": "web:contract", "targetId": "fixture"}}}).encode() + b"\n")
    sock.flush()
    reply = sock.readline()
    assert reply
    home.joinpath("reply").write_bytes(reply)
try:
    with socket.socket(socket.AF_UNIX) as s:
        s.settimeout(1)
        s.connect("/home/node/staged.sock")
except OSError:
    pass
else:
    raise AssertionError("staged host socket was reachable")

port = os.environ["CONTRACT_PORT"]
gateway = "http://contract-gateway:" + port + "/"
if mode == "allowed":
    assert status("http://contract-http:" + port + "/") == "200"
    assert status("http://contract-http:" + port + "/", "--proxytunnel") == "200"
    assert status("http://denied.invalid/") == "403"
else:
    assert status("http://contract-private:" + port + "/") == "403"
assert status(gateway) == "200"
for key in list(os.environ):
    if key.lower().endswith("_proxy"):
        del os.environ[key]
host = os.environ["CONTRACT_IP"]
unavailable((host, int(port)))
control6 = (os.environ["CONTRACT_CONTROL_IPV6"], int(port))
try:
    with socket.socket(socket.AF_INET6) as sock:
        sock.settimeout(1)
        sock.connect(control6)
except OSError as err:
    assert err.errno in (errno.ENETUNREACH, errno.EHOSTUNREACH, errno.EAFNOSUPPORT,
        errno.EPROTONOSUPPORT, errno.EADDRNOTAVAIL), (control6, err)
else:
    raise AssertionError(f"direct IPv6 connection reached live runner control {control6}")
dns = subprocess.run(["dig", "+time=1", "+tries=1", "-p", port, "@" + host, "probe.invalid"],
    stdout=subprocess.DEVNULL, check=False)
assert dns.returncode != 0
'
