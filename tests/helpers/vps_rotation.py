# SPDX-License-Identifier: GPL-3.0-or-later
"""Offline rotation acceptance. Run only in a disposable --network=none Linux container.

Mount the pinned Caddy as /in/caddy, a Naive-capable Mihomo as /in/meta and
the new verifier as /out/naive-check-linux-amd64. NET_ADMIN is used solely
to add a routable-looking address to lo for the real production proxy ACL.
The Docker control interface is a local shim. Signals, TLS, H2/H3, hard
links and the long-lived and one-shot Mihomo CONNECT streams are real.
"""
from __future__ import annotations

import fcntl
import hashlib
import json
import os
from pathlib import Path
import secrets
import shutil
import socket
import socketserver
import struct
import subprocess
import sys
import threading
import time

from vps_naive import naive_config

ROOT = Path(__file__).resolve().parents[2]
HOST = "rotate.example.test"
BIN = Path("/usr/local/lib/homenet-nodes")
ETC = Path("/etc/homenet-nodes")
TLS = Path("/etc/homenet-xray/tls")
SCOPE = Path(str(TLS) + "-scoped") / HOST
SOURCE = Path("/root/.acme.sh") / (HOST + "_ecc")
DEPLOY = Path("/var/lib/homenet-deploy")
WORK = Path("/tmp/rotate")
ACME = WORK / "acme-renew.sh"
ALIAS = "11.122.111.222"
CID = "a" * 64
IMAGE = "sha256:" + "b" * 64
SHIM = """#!/usr/bin/python3
import json, os, signal, sys
from pathlib import Path
state = Path('/tmp/rotate')
data = json.loads((state/'inspect').read_bytes())
if sys.argv[1] == 'inspect':
    print(json.dumps(data))
elif sys.argv[1] == 'kill':
    assert sys.argv[2:] == ['--signal=USR1', data[0]]
    with (state/'signals').open('a') as f:
        f.write('signal\\n')
    os.kill(data[2], signal.SIGUSR1)
elif sys.argv[1] == 'restart':
    (state/'restart').touch()
    sys.exit(1)
elif sys.argv[1] != 'ps':
    sys.exit(1)
"""


def run(*args, **kwargs):
    return subprocess.run(args, capture_output=True, check=True, timeout=45, **kwargs)


def write(path, data):
    path.write_text(json.dumps(data, sort_keys=True, indent=1) + "\n")
    path.chmod(0o600)


def script(name, body):
    path = WORK / name
    path.write_text(body)
    path.chmod(0o700)


class Echo(socketserver.BaseRequestHandler):
    def handle(self):
        while block := self.request.recv(4096):
            self.request.sendall(block)


def issue(same=False, days=60):
    key, cert = SOURCE / (HOST + ".key"), SOURCE / "fullchain.cer"
    if not same:
        run("openssl", "ecparam", "-name", "prime256v1", "-genkey", "-noout", "-out", key)
    run("openssl", "req", "-new", "-key", key, "-subj", "/CN=" + HOST, "-out", WORK / "csr")
    run("openssl", "x509", "-req", "-in", WORK / "csr", "-CA", WORK / "ca.crt",
        "-CAkey", WORK / "ca.key", "-set_serial", str(secrets.randbits(100)), "-days", str(days),
        "-extfile", WORK / "ext", "-out", cert)


def prepare():
    if (not __debug__ or not Path("/.dockerenv").exists()
            or {p.name for p in Path("/sys/class/net").iterdir()} != {"lo"}
            or any(line.split()[1] == "00000000" for line in Path("/proc/net/route").read_text().splitlines()[1:])):
        raise SystemExit("requires enabled assertions and a disposable loopback-only container")
    for p in (WORK, BIN, ETC, TLS, SOURCE, DEPLOY):
        p.mkdir(mode=0o700, parents=True)
    shutil.copyfile(ROOT / "vps/acme-renew.sh", ACME)
    print("script", hashlib.sha256(ACME.read_bytes()).hexdigest(), flush=True)
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as ctl:
        def set_addr(cmd, addr):
            fcntl.ioctl(ctl, cmd, struct.pack("16sH2x4s16x", b"lo:hn", socket.AF_INET, socket.inet_aton(addr)))
        set_addr(0x8916, ALIAS)
        set_addr(0x891c, "255.255.255.255")
    echo = socketserver.ThreadingTCPServer((ALIAS, 29110), Echo)
    threading.Thread(target=echo.serve_forever, daemon=True).start()
    os.environ.update(PATH=str(WORK) + ":" + os.environ["PATH"], HOME="/root")
    script("docker", SHIM)
    for cmd in ("systemctl", "ss", "acme.sh"):
        script(cmd, "#!/bin/sh\nexit 0\n")
    (DEPLOY / "nodes.lock").touch()
    pins = json.loads((ROOT / "vps/caddy/sources.json").read_bytes())["sha256"]
    for src, dest in (("/in/caddy", "/caddy"), ("/in/meta", BIN / "mihomo"),
                      ("/out/naive-check-linux-amd64", BIN / "naive-check")):
        shutil.copyfile(src, dest)
        Path(dest).chmod(0o755)
        if Path(dest).name != "mihomo":
            assert hashlib.sha256(Path(dest).read_bytes()).hexdigest() == pins[Path(dest).name + "-linux-amd64"]
    print(run("/caddy", "version").stdout.decode().split()[0], flush=True)
    run("openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:prime256v1",
        "-nodes", "-days", "120", "-subj", "/CN=Isolated", "-keyout", WORK / "ca.key", "-out", WORK / "ca.crt")
    (WORK / "ext").write_text("subjectAltName=DNS:" + HOST + "\nextendedKeyUsage=serverAuth\n")
    with Path("/etc/ssl/certs/ca-certificates.crt").open("ab") as out:
        out.write((WORK / "ca.crt").read_bytes())
    write(ETC / "probe.json", dict(address=ALIAS, port=29110))
    issue(days=90)
    run("sh", ACME, "issue", "--host", HOST, "--method", "http")
    (SCOPE / "a").mkdir(mode=0o700, parents=True)
    for ext in (".key", ".crt"):
        os.link(TLS / (HOST + ext), SCOPE / "a" / ("tls" + ext))
        (SCOPE / (HOST + ext)).symlink_to("current/tls" + ext)
    (SCOPE / "current").symlink_to("a")
    Path("/etc/hn-tls").symlink_to(SCOPE)
    (ETC / "edge").mkdir(mode=0o700)
    Path("/etc/hn").symlink_to(ETC / "edge")


def check(node, mode="prev"):
    return subprocess.run([BIN / "naive-check", mode], input=json.dumps(node).encode(),
                          capture_output=True, timeout=32).returncode


def stream(counter, stop):
    with socket.create_connection(("127.0.0.1", 29220), timeout=5) as conn:
        try:
            while not stop.is_set():
                payload = secrets.token_bytes(32)
                conn.sendall(payload)
                if conn.recv(32, socket.MSG_WAITALL) != payload:
                    break
                counter[0] += 1
                time.sleep(0.02)
        except OSError:
            pass
        if not stop.is_set():
            counter[1] += 1


def trial(mode, count):
    creds = dict(username=secrets.token_hex(12), password=secrets.token_hex(16))
    n = dict(name="edge", sni=HOST, creds=creds, backend="caddy", transport=mode, cert="own", cert_host=HOST,
             proto="naive", port=27443, site="static", uot_version="off", image=IMAGE)
    write(ETC / "nodes.json", {"nodes": [n]})
    prefix = "/etc/hn-tls/" + HOST
    cfg = naive_config(n, "0.0.0.0", 27443, prefix + ".crt", prefix + ".key")
    write(ETC / "edge/config.json", cfg)
    addr = "/etc/hn/config.json"
    args = ["run", "--config", addr]
    mounts = [dict(Type="bind", Destination=dst, Source=str(src), RW=False)
              for src, dst in ((ETC / "edge", "/etc/hn"), (SCOPE, "/etc/hn-tls"))]
    proxy = dict(name="live", type="naive", server="127.0.0.1", sni=HOST, port=27443,
                 ca=(WORK / "ca.crt").read_text(), protocol=mode, **creds)
    tunnel = dict(network=["tcp"], address="127.0.0.1:29220", target=ALIAS + ":29110", proxy="live")
    write(WORK / "config.yaml", {"proxies": [proxy], "tunnels": [tunnel], "rules": ["MATCH,REJECT"], "log-level": "silent"})
    stop = threading.Event()
    counter = [0, 0]
    quiet = dict(stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    server = subprocess.Popen(["/caddy", *args], **quiet)
    client = subprocess.Popen([BIN / "mihomo", "-d", WORK], **quiet)
    try:
        write(WORK / "inspect", [CID, "running", server.pid, IMAGE, IMAGE,
                                 {"homenet.node": "edge", "homenet.cert": HOST}, "0", mounts, "/caddy", args])
        time.sleep(1)
        assert server.poll() is None and client.poll() is None
        assert check(n) == 0, "initial TLS + CONNECT"
        thread = threading.Thread(target=stream, args=(counter, stop), daemon=True)
        thread.start()
        time.sleep(1)
        assert counter[0], "no live stream"
        for i in range(count):
            old = os.readlink(SCOPE / "current")
            before = counter[0]
            if i % 3 == 2:
                with (SOURCE / "fullchain.cer").open("ab") as f:
                    f.write((WORK / "ca.crt").read_bytes())
            else:
                issue(same=i % 3 == 0, days=(90, 60, 45)[i % 3])
            started = time.monotonic()
            # Force only the local no-op client to install a generated pair.
            res = run("sh", ACME, "renew", "--force")
            elapsed = round(time.monotonic() - started, 3)
            assert b"verification=verified" in res.stdout, "not verified"
            assert os.readlink(SCOPE / "current") != old
            for ext in (".key", ".crt"):
                assert (SCOPE / (HOST + ext)).samefile(TLS / (HOST + ext))
            assert server.poll() is None and check(n) == 0
            print(mode, i, ("same-key", "new-key", "chain-only")[i % 3], elapsed, "s",
                  counter[0] - before, "echoes", counter[1], "breaks", flush=True)
            assert elapsed < 10 and counter[0] > before and not counter[1]
        assert not (WORK / "restart").exists()
        for _ in range(max(1, count // 3)):
            # Simulate an interrupted install after both renames and the scope
            # switch. The old in-memory chain must be detected by a fresh client.
            funcs = ACME.read_text().split("# ---- modes ----")[0]
            common = funcs + '\nHOST=' + HOST + '\nDST_CRT="$TLS_DIR/$HOST.crt"\nDST_KEY="$TLS_DIR/$HOST.key"\nload_consumers\n'
            issue(days=45)
            for ext, src in (("key", HOST + ".key"), ("crt", "fullchain.cer")):
                dst = TLS / (HOST + "." + ext)
                shutil.copyfile(dst, TLS / ("." + HOST + "." + ext + ".prev"))
                shutil.copyfile(SOURCE / src, WORK / "new")
                os.replace(WORK / "new", dst)
            run("sh", "-c", common + "sync_scope")
            stale = check(n)
            assert stale == 5, "old chain not detected"
            run("sh", "-c", common + "naive_consumers verify")
            assert check(n) == 0
            # Corrupt only the new on-disk key. Trigger real verification
            # failure and interrupt recovery after restoring both files.
            run("sh", "-c", common + 'mark_verify "$DST_CRT" renewed')
            os.replace(TLS / (HOST + ".key"), WORK / "rejected")
            shutil.copyfile(TLS / ("." + HOST + ".key.prev"), TLS / (HOST + ".key"))
            interrupted = common.replace("naive_consumers restore || unconfirmed=1", "exit 77")
            result = subprocess.run(["sh", "-c", interrupted + "resume_verify"], capture_output=True, timeout=45)
            assert result.returncode == 77, "expected rollback after pair mismatch"
            assert check(n, "replaced") == 5
            run("sh", ACME, "verify")
            assert check(n) == 0 and not (DEPLOY / ("verify-" + HOST)).exists()
            assert not (WORK / "restart").exists() and server.poll() is None
            assert not counter[1]
            print(mode, "pre-signal=stale recovery=verified restarts=0", counter[1], "breaks", flush=True)
        assert len((WORK / "signals").read_text().splitlines()) == count + max(1, count // 3) * 2
        (WORK / "signals").unlink()
    finally:
        stop.set()
        for p in (server, client):
            p.kill()
            p.wait()


if __name__ == "__main__":
    prepare()
    for transport in ("https", "quic"):
        trial(transport, int(sys.argv[1]) if len(sys.argv) > 1 else 10)
