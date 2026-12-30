# SPDX-License-Identifier: GPL-3.0-or-later
"""Black-box tests of the shipped node manager using synthetic TLS pairs."""
from __future__ import annotations

import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest
from helpers.route_fixture import route_path
from helpers.vps_assets import SCRIPT


VPS = Path(__file__).resolve().parents[1] / "vps"
NAME = "edge.example.test"


@unittest.skipUnless(shutil.which("ip") and os.name == "posix", "requires Linux")
class Naive(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.nodes = self.root / "etc/homenet-nodes"
        self.export = self.root / "etc/homenet-export"
        self.env = dict(os.environ, HOMENET_DEPLOY_ROOT=tmp.name, HOMENET_NODES_FAKE="1", PATH=route_path(tmp.name))
        self.tls = self.root / "etc/homenet-xray/tls"
        self.tls.mkdir(parents=True)
        for ext in (".key", ".crt"):
            path = self.tls / (NAME + ext)
            path.write_text("generated-pair")
            path.chmod(0o600)
        self.profile = self.nodes / "artifacts/standard.json"
        self.profile.parent.mkdir(parents=True, mode=0o700)

    def manage(self, action="add", fail=False, **kwargs):
        args = ["sh", str(SCRIPT), action, "--vps-id", "29"]
        if action == "add":
            kwargs = dict({"name": "n", "region": "US", "proto": "naive", "sni": NAME}, **kwargs)
        for key, value in kwargs.items():
            args += ["--" + key, str(value)]
        result = subprocess.run(args, env=self.env, capture_output=True, text=True, timeout=30)
        self.assertEqual(bool(result.returncode), fail, result.stdout + result.stderr)
        self.assertNotIn("Traceback", result.stderr)
        return result.stdout + result.stderr

    def data(self, f):
        return json.loads((self.nodes / f).read_text())

    def spec(self, **fields):
        self.profile.write_text(json.dumps(fields))
        self.profile.chmod(0o600)

    def test_network_and_secrets(self):
        out = self.manage()
        self.manage(name="n2", backend="caddy", transport="quic")
        self.manage(name="n3", proto="hysteria2", fail=True)
        self.manage(name="n4", backend="caddy", fail=True)
        self.manage(name="n5", port="20000", fail=True)
        front = (self.nodes / "front/nginx.conf").read_text()
        self.assertEqual(front.count(NAME), 1)
        self.assertIn("ssl_preread on", front)
        for protocol in ("tcp", "udp"):
            self.assertTrue((self.nodes / ("fw-443-" + protocol)).exists())
        sb = self.data("n/config.json")
        self.assertEqual(sb["inbounds"][0]["network"], "tcp")
        self.assertEqual(sb["route"]["rules"][0], {"network": "udp", "action": "reject"})
        self.assertIn("169.254.0.0/16", sb["route"]["rules"][-1]["ip_cidr"])
        caddy = self.data("n2/config.json")
        server = caddy["apps"]["http"]["servers"]["node"]
        self.assertEqual(server["protocols"], ["h3"])
        self.assertTrue(caddy["admin"]["disabled"])
        self.assertTrue(server["automatic_https"]["disable"])
        self.assertEqual(server["routes"][0]["handle"][0]["acl"][0]["allow"], False)
        rows = json.loads((self.export / "nodes.v1.json").read_text())["nodes"]
        self.assertEqual([(r["backend"], r["transport"], r["uot_version"]) for r in rows],
                         [("sing-box", "https", "off"), ("caddy", "quic", "off")])
        status = (self.export / "status.v1.json").read_text()
        self.assertEqual([(r["shared"], r["transport"]) for r in json.loads(status)["nodes"]],
                         [(True, "tcp"), (False, "udp")])
        for r in rows:
            for key in ("username", "password", "sni"):
                self.assertFalse(r[key] in status + out)
        self.manage("remove", name="n2")
        self.assertFalse((self.nodes / "fw-443-udp").exists())
        self.assertTrue((self.nodes / "fw-443-tcp").exists())
        self.manage("remove", name="n")
        self.assertEqual(self.data("nodes.json")["version"], 1)

    def test_previous_sing_box_inventory_and_upgrade_failure(self):
        self.manage(method="host", proto="anytls", name="old", port=24443)
        current = self.data("nodes.json")
        previous = current["nodes"][0]
        previous["bin_version"] = previous["unit_version"] = "1.14.5"
        (self.nodes / "nodes.json").write_text(json.dumps(current))
        old = self.root / "usr/local/lib/homenet-nodes/sing-box-1.14.5/sing-box"
        old.parent.mkdir()
        old.write_bytes(b"existing")
        self.manage("list")
        self.assertEqual(self.data("nodes.json")["nodes"][0]["bin_version"], "1.14.5")
        self.env["HOMENET_NODES_FAKE_UNHEALTHY"] = "old"
        self.assertIn("upgrade_failed_rolled_back", self.manage("upgrade"))
        self.assertEqual(self.data("nodes.json")["nodes"][0]["bin_version"], "1.14.5")
        self.assertEqual(old.read_bytes(), b"existing")

    def test_firewall_failure_preserves_inventory_and_export(self):
        self.manage(port=24501)
        previous = self.data("nodes.json")
        data = (self.export / "nodes.v1.json").read_bytes()
        self.env["HOMENET_NODES_FAKE_FAIL"] = "ufw allow 24502/tcp"
        self.manage("edit", name="n", port=24502, fail=True)
        self.assertTrue((self.export / "nodes.v1.json").read_bytes() == data)
        self.assertTrue(self.data("nodes.json") == previous)
        self.assertTrue((self.nodes / "fw-24501-tcp").exists())
        self.assertFalse((self.nodes / "fw-24502-tcp").exists())

    def test_failed_content_publishes_nothing(self):
        self.env["HOMENET_NODES_FAKE_PROBE_FAIL"] = "n"
        self.manage(backend="caddy", fail=True)
        self.assertFalse((self.nodes / "n").exists())
        self.assertFalse((self.nodes / "front/nginx.conf").exists())
        self.assertFalse((self.export / "nodes.v1.json").exists())
        self.assertFalse((self.nodes / "fw-443-tcp").exists())
        self.assertFalse(self.data("nodes.json")["nodes"])

    def test_options_fail_closed(self):
        for version in ("1", "2"):
            for method in ("host", "docker"):
                err = self.manage(method=method, port=24501, uot_version=version, fail=True)
                self.assertIn("per-destination UDP ACL", err)
        for opts in (dict(backend="caddy", uot_version="2"), dict(site="local"), dict(backend="unknown"),
                     dict(artifact="standard"), dict(transport="http"), dict(host="example.test"),
                     dict(sni="unknown.example.test"), dict(backend="custom", artifact="../bad"), dict(uot_version="0")):
            with self.subTest(opts=opts):
                self.manage(fail=True, **opts)
        (self.tls / (NAME + ".key")).chmod(0o644)
        self.manage(fail=True)
        self.assertFalse((self.nodes / "n").exists())

    def test_custom_docker_requires_local_capability(self):
        opts = dict(backend="custom", artifact="standard", site="local", uot_version="2")
        for value in ("registry.invalid/lab:latest", "registry.invalid/lab@sha256:abc",
                      "user:secret@registry.invalid/lab@sha256:" + "d" * 64):
            self.spec(image=value, supports_uot=True)
            self.manage(fail=True, **opts)
        image = "registry.invalid/lab@sha256:" + "d" * 64
        for extra in ({}, {"supports_uot": "yes"}, {"supports_uot": True, "token": "sensitive"}):
            self.spec(image=image, **extra)
            self.manage(fail=True, **opts)
        self.spec(image=image, supports_uot=True)
        self.env["HOMENET_NODES_FAKE_PROBE_FAIL"] = "n"
        self.assertIn("Naive content verification failed", self.manage(fail=True, **opts))
        self.assertFalse((self.export / "nodes.v1.json").exists())
        self.assertFalse(self.data("nodes.json")["nodes"])
        self.env.pop("HOMENET_NODES_FAKE_PROBE_FAIL")
        self.manage(**opts)
        self.assert_custom_node("2")
        status = (self.export / "status.v1.json").read_text()
        self.assertNotIn(image, status)
        self.assertNotIn("standard.json", status)
        config = self.data("n/config.json")
        site = config["apps"]["http"]["servers"]["node"]["routes"][1]["handle"][0]
        self.assertEqual(site["upstreams"], [{"dial": "127.0.0.1:18080"}])
        self.assertIn("Proxy-Authorization", site["headers"]["request"]["delete"])
        self.assertIn("skipped_custom", self.manage("upgrade"))
        log = (self.root / "fake-calls.log").read_text()
        self.assertNotIn("docker login", log)
        self.assertIn("docker image inspect -f {{.Id}} " + image, log)
        self.assertIn(image + " run --config", log)

    def assert_custom_node(self, version):
        node = json.loads((self.export / "nodes.v1.json").read_text())["nodes"][0]
        self.assertEqual((node["backend"], node["uot_version"]), ("custom", version))
        routes = self.data("n/config.json")["apps"]["http"]["servers"]["node"]["routes"]
        acl = routes[0]["handle"][0]["acl"]
        self.assertEqual(len(acl), 1)
        self.assertFalse(acl[0]["allow"])
        for address in ("127.0.0.0/8", "169.254.0.0/16", "192.0.2.0/24", "fc00::/7"):
            self.assertIn(address, acl[0]["subjects"])

    def test_custom_host_immutable_copy_and_rollback(self):
        import platform
        machine = 183 if platform.machine().lower() in ("aarch64", "arm64") else 62
        exe = self.root / "custom"
        exe.write_bytes(b"\x7fELF\x02\x01" + bytes(12) + machine.to_bytes(2, "little"))
        exe.chmod(0o700)
        opts = dict(method="host", backend="custom", artifact="standard", port=443)
        self.spec(path="/custom", sha256="0" * 64)
        self.manage(fail=True, **opts)
        digest = hashlib.sha256(exe.read_bytes()).hexdigest()
        self.spec(path="/custom", sha256=digest)
        self.manage(**opts)
        self.assertEqual(self.data("nodes.json")["version"], 4)
        self.assert_custom_node("off")
        unit = (self.root / "etc/systemd/system/homenet-node-n.service").read_text()
        self.assertIn("caddy-custom-" + digest + "/caddy run --config", unit)
        self.manage(name="n2", fail=True)
        original = {p: p.read_bytes() for p in (self.nodes / "n/config.json", self.export / "nodes.v1.json",
                                                self.export / "status.v1.json", self.nodes / "nodes.json")}
        self.env["HOMENET_NODES_FAKE_PROBE_FAIL"] = "n"
        self.manage("edit", name="n", rotate="yes", port=23456, fail=True)
        for p, data in original.items():
            self.assertTrue(p.read_bytes() == data)
        self.assertFalse((self.nodes / "fw-23456-tcp").exists())

    def test_read_only_discovery(self):
        owners = self.root / "var/lib/homenet-deploy/discovered-owners.json"
        fixture = self.root / "caddy.json"
        fixture.write_text(json.dumps({"apps": {"http": {"servers": {"s": {"routes": [
            {"handle": [{"handler": "forward_proxy", "auth_credentials": ["unique-secret"]}]}]}}}}}))
        src = "caddy||" + str(self.root) + "|/caddy.json|/never-executed"
        self.env.update(HOMENET_DISCOVER_SOURCES=src, HOMENET_OWNERS=str(owners))
        result = subprocess.run(["sh", str(VPS / "discover-nodes.sh"), "--vps-id", "29", "--region", "US"],
                                env=self.env, capture_output=True, text=True, timeout=10)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.manage("list")
        status = (self.export / "status.v1.json").read_text()
        self.assertEqual(json.loads(status)["observations"], [{"engine": "caddy", "kind": "naive"}])
        self.assertFalse(json.loads(status)["nodes"])
        self.assertNotIn("unique-secret", result.stdout + result.stderr + status + owners.read_text())
        for action in ("edit", "remove", "takeover", "restore"):
            self.manage(action, name="n", fail=True)
