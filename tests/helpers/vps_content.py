# SPDX-License-Identifier: GPL-3.0-or-later
"""Opt-in offline content checks; disposable Linux mount + network namespaces only."""
from __future__ import annotations

import hashlib
import http.server
import ipaddress
import json
import os
from pathlib import Path
import secrets
import shutil
import socketserver
import subprocess
import sys
import threading
import time
from vps_naive import naive_config

HOST = "edge.example.test"
PORT = 29110
BODY = secrets.token_bytes(96)
LEAK = []


class Echo(socketserver.BaseRequestHandler):
    def handle(self):
        if isinstance(self.request, tuple):
            payload, channel = self.request
            channel.sendto(payload, self.client_address)
        else:
            self.request.sendall(self.request.recv(8192))


class Site(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        if self.headers.get("Proxy-Authorization") or self.headers.get("Authorization"):
            LEAK.append(True)
        self.send_response(200)
        self.send_header("Content-Length", str(len(BODY)))
        self.end_headers()
        self.wfile.write(BODY)

    def log_message(self, *args):
        pass


def run():
    if not Path("/.dockerenv").exists() or {p.name for p in Path("/sys/class/net").iterdir()} != {"lo"}:
        raise SystemExit("requires a disposable isolated container")
    if subprocess.run(["ip", "route", "show", "default"], capture_output=True, check=True).stdout:
        raise SystemExit("unexpected route")
    # A temporary address reachable only on lo. Keep the full production ACL.
    for _ in range(200):
        addr = ipaddress.IPv4Address(secrets.randbits(32))
        if (addr.is_global and not addr.is_multicast and not addr.is_reserved
                and not addr.is_private and 2 < addr.packed[0] < 190):
            echo = str(addr)
            break
    else:
        raise SystemExit("could not allocate a fixture address")
    subprocess.run(["ip", "addr", "add", echo + "/32", "dev", "lo"], capture_output=True, check=True)
    for server in [socketserver.ThreadingTCPServer((echo, PORT), Echo),
                   socketserver.ThreadingUDPServer((echo, PORT), Echo),
                   http.server.ThreadingHTTPServer(("127.0.0.1", 18080), Site)]:
        threading.Thread(target=server.serve_forever, daemon=True).start()
    bin_dir = Path("/usr/local/lib/homenet-nodes")
    bin_dir.mkdir(mode=0o700)
    nodes = Path("/etc/homenet-nodes")
    nodes.mkdir(mode=0o700)
    tls = Path("/etc/homenet-xray/tls")
    tls.mkdir(parents=True)
    crt, key = str(tls / (HOST + ".crt")), str(tls / (HOST + ".key"))
    subprocess.run(["openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:prime256v1",
                    "-nodes", "-days", "1", "-subj", "/CN=" + HOST, "-addext", "subjectAltName=DNS:" + HOST,
                    "-keyout", key, "-out", crt], capture_output=True, check=True)
    os.environ["SSL_CERT_FILE"] = crt
    shutil.copyfile(crt, "/usr/local/share/ca-certificates/test.crt")
    subprocess.run(["update-ca-certificates"], capture_output=True, check=True)
    (nodes / "probe.json").write_text(json.dumps(dict(address=echo, port=PORT, site_sha256=hashlib.sha256(BODY).hexdigest())))
    for src, dest in (("/up/meta", "mihomo"), ("/out/naive-check-linux-amd64", "naive-check"),
                      ("/out/caddy-linux-amd64", "caddy"), ("/up/sing-box-1.14.11", "sing-box")):
        shutil.copyfile(src, bin_dir / dest)
        (bin_dir / dest).chmod(0o755)
    cfg = nodes / "config.json"
    failures = []
    for backend, site, version in [("sing-box", None, "off"), ("caddy", "static", "off"), ("custom", "local", "off")]:
        for mode in ("https", "quic"):
            n = dict(backend=backend, sni=HOST, creds=dict(username=secrets.token_hex(12), password=secrets.token_hex(24)),
                     transport=mode, site=site, uot_version=version, port=27443)
            sb = backend == "sing-box"
            obj = naive_config(n, "127.0.0.1", n["port"], crt, key)
            cfg.write_text(json.dumps(obj))
            with subprocess.Popen([bin_dir / ("sing-box" if sb else "caddy"), "run", "-c" if sb else "--config", cfg],
                                  stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) as server:
                try:
                    time.sleep(2)
                    assert server.poll() is None, "server failed"
                    for v in ([version, "2"] if backend == "custom" else [version]):
                        n["uot_version"] = v
                        trial = subprocess.run([bin_dir / "naive-check"], input=json.dumps(n).encode(), capture_output=True, timeout=36)
                        expected_code = 0 if v == "off" else 4
                        print(backend, site, mode, v, "verified" if not trial.returncode else ("rejected", trial.returncode), flush=True)
                        if trial.returncode != expected_code or LEAK or trial.stdout or trial.stderr:
                            failures.append((backend, mode, v))
                finally:
                    server.terminate()
                    try:
                        server.wait(timeout=2)
                    except subprocess.TimeoutExpired:
                        # A disposable HTTP/3 server can drain live sessions
                        # longer than the fixture's entire grace period.
                        server.kill()
                        server.wait()
    if failures:
        raise SystemExit("unexpected proof or header exposure")


if __name__ == "__main__":
    run()
