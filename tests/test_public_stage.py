# SPDX-License-Identifier: GPL-3.0-or-later
"""Offline generation. No access to real rules, caches or devices."""
from __future__ import annotations

from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
import io
import os
import struct
import sys
import tempfile
import unittest
from unittest.mock import patch

from scripts.public_rules.bundle import emit_batch, main as bundle
from scripts.public_rules.local_index import (OPTIONAL_SERVICES, local_catalog, project_locked,
                                              receipt_digest)
from scripts.public_rules.match import Pause, digest
from scripts.public_rules.export import catalog
from scripts.public_rules.pack import capture
from scripts.public_rules.stage import stage_locked
from public_fixture import OLD, NEW, TG, fixture


@unittest.skipUnless(sys.platform == "linux", "pinned Linux converter")
class CandidateFiles(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.oc = self.root/"oc"
        self.oc.mkdir()
        self.tool = self.root/"mock"
        self.tool.write_bytes(b'#!/bin/sh\nset -eu\ntail -n +2 "$4" > "$5"\n')
        self.tool.chmod(0o700)
        self.params = dict(tool=self.tool, checksum=digest(self.tool.read_bytes()))
        self.model = catalog()
        self.first = self.project(OLD, "old.example")
        self.second = self.project(NEW, "new.example")

    def project(self, version, host):
        key = capture(self.model, version, fixture(self.model, {TG: host}), self.root).stem
        data, _ = project_locked(self.root, key, **self.params)
        return key, receipt_digest(data)

    def run_stage(self, pair):
        return stage_locked(self.root, pair[0], self.oc, pair[1], **self.params)

    def directory(self, pair):
        return self.oc/"rule_provider"/("hn5-"+pair[1])

    def test_only_bounded_private_derivatives(self):
        want = self.run_stage(self.first)
        folder = self.directory(self.first)
        def add(data):
            path = folder/f"ads_domain-cut-{digest(data)}.txt"
            path.write_bytes(data)
            path.chmod(0o600)
            return path
        a = add(b"one.example\n")
        self.assertEqual(self.run_stage(self.first), want)
        if os.name == "posix":
            a.chmod(0o640)
            with self.assertRaisesRegex(Pause, "GENERATION_MODE"):
                self.run_stage(self.first)
            a.chmod(0o600)
        a.write_bytes(b"two.example\n")
        with self.assertRaisesRegex(Pause, "GENERATION_CONTENT"):
            self.run_stage(self.first)
        a.write_bytes(b"one.example\n")
        add(b"two.example\n")
        self.assertEqual(self.run_stage(self.first), want)
        for src in ("sk_download", "sk_download_extra"):
            local = folder/f"{src}-local-{digest(b'local')}.txt"
            local.write_bytes(b"local")
            local.chmod(0o600)
        self.assertEqual(self.run_stage(self.first), want)
        extra = folder/f"sk_download-local-{digest(b'other')}.txt"
        extra.write_bytes(b"other")
        extra.chmod(0o600)
        with self.assertRaisesRegex(Pause, "GENERATION_CONTENT"):
            self.run_stage(self.first)
        extra.unlink()
        add(b"three.example\n")
        with self.assertRaisesRegex(Pause, "GENERATION_CONTENT"):
            self.run_stage(self.first)

    def test_distinct_generations_and_interruption(self):
        result = self.run_stage(self.first)
        self.assertFalse(result["controlled"])
        base = self.directory(self.first)
        snapshot = {p.name: p.read_bytes() for p in base.iterdir()}
        expected = {n for n, s in self.model["sources"].items()
                    if s["origin"] == "meta" and s["format"] == "domain"}
        self.assertEqual(expected, {p[:-69] for p in snapshot})
        self.assertTrue(all(p[-68:-4] == digest(v) for p, v in snapshot.items()))
        with self.assertRaisesRegex(Pause, "STALE_PROJECTION"):
            self.run_stage((self.second[0], self.first[1]))
        with patch("scripts.public_rules.stage.os.fsync", side_effect=OSError):
            with self.assertRaises(OSError):
                self.run_stage(self.second)
        self.assertFalse(self.directory(self.second).exists())
        with ThreadPoolExecutor(2) as pool:
            a, b = pool.map(self.run_stage, [self.second, self.second])
        self.assertEqual(a, b)
        self.assertEqual(self.run_stage(self.second), a)
        self.assertEqual({p.name: p.read_bytes() for p in base.iterdir()}, snapshot)
        self.assertNotEqual(self.directory(self.second), base)
        self.assertFalse(list(base.parent.glob(".hn5-*")))

    def test_optional_batch(self):
        for services in ((), ("signal",), ("whatsapp",), ("whatsapp", "signal"), OPTIONAL_SERVICES):
            model = local_catalog(services)
            key = capture(model, OLD, fixture(model), self.root).stem
            params = dict(self.params, services=services)
            raw, _ = project_locked(self.root, key, **params)
            gen = receipt_digest(raw)
            result = stage_locked(self.root, key, self.oc, gen, **params)
            self.assertEqual(result["files"], 21+len(services))
            self.assertFalse(result["controlled"])
            buf = io.BytesIO()
            emit_batch(self.oc, gen, buf, services=services[::-1])
            argv = [self.oc, gen]
            choices = " ".join(services).encode()
            actual = io.BytesIO()
            bundle(argv+["--services-stdin"], io.BytesIO(choices), actual)
            self.assertEqual(buf.getvalue(), actual.getvalue())
            if not services:
                plain = io.BytesIO()
                bundle(argv, None, plain)
                self.assertEqual(buf.getvalue(), plain.getvalue())
                for text in (b"signal", b"/src", b"signal signal", b" "*97, b"\xff"):
                    output = io.BytesIO()
                    with self.assertRaises(Pause):
                        bundle(argv+["--services-stdin"], io.BytesIO(text), output)
                    self.assertEqual(output.getvalue(), b"")
            buf.seek(0)
            self.assertEqual(buf.read(68), b"HNR1"+gen.encode())
            parts = sorted(self.directory((key, gen)).glob("*.mrs"))
            lengths = [struct.unpack(">I", buf.read(4))[0] for _ in parts]
            self.assertEqual(sum(lengths), sum(p.stat().st_size for p in parts))
            for path, size in zip(parts, lengths):
                self.assertEqual(buf.read(size), path.read_bytes())
            self.assertEqual(buf.read(), b"")
            if services:
                with self.assertRaisesRegex(Pause, "GENERATION_CONTENT"):
                    emit_batch(self.oc, gen, io.BytesIO())
                with self.assertRaisesRegex(Pause, "UNBOUND_INVENTORY"):
                    stage_locked(self.root, key, self.oc, gen, **self.params)

    def test_optional_missing_never_stages_partial(self):
        services = ("signal", "whatsapp")
        model = local_catalog(services)
        get = fixture(model)

        def missing(spec, revision):
            if spec["path"] == "geo/geosite/signal.mrs":
                raise KeyError
            return get(spec, revision)

        key = capture(model, NEW, missing, self.root, partial=True).stem
        params = dict(self.params, services=services)
        raw, gaps = project_locked(self.root, key, **params)
        self.assertEqual(gaps["signal_domain"], "UNAVAILABLE")
        self.assertNotIn("whatsapp_domain", gaps)
        gen = receipt_digest(raw)
        with self.assertRaisesRegex(Pause, "INCOMPLETE_META"):
            stage_locked(self.root, key, self.oc, gen, **params)
        self.assertFalse(self.directory((key, gen)).exists())

    def test_parent_post_write_limit(self):
        parent = self.oc/"rule_provider"
        parent.mkdir()
        for i in range(4095):
            (parent/f"cache-{i}").touch()
        self.run_stage(self.first)
        self.assertEqual(len(list(parent.iterdir())), 4096)
        with self.assertRaisesRegex(Pause, "STAGE_SCAN_LIMIT"):
            self.run_stage(self.second)
        self.assertFalse(self.directory(self.second).exists())
        self.run_stage(self.first)
        self.assertEqual(len(list(parent.iterdir())), 4096)

    def test_total_generation_admission(self):
        self.run_stage(self.first)
        parent = self.directory(self.first).parent
        foreign = parent/"hn5-foreign"
        foreign.mkdir()
        path = foreign/"manual"
        path.write_bytes(b"untouched")
        with patch.dict(os.environ, MIN_FREE_MIB=str(1 << 30)):
            with self.assertRaisesRegex(Pause, "GENERATION_SPACE"):
                self.run_stage(self.second)
            self.run_stage(self.first)
        interrupted = parent/".hn5-interrupted"
        interrupted.mkdir()
        for i in range(13):
            (parent/f"hn5-{i}").mkdir()
        with self.assertRaisesRegex(Pause, "GENERATION_LIMIT"):
            self.run_stage(self.second)
        self.assertFalse(self.directory(self.second).exists())
        self.assertEqual(path.read_bytes(), b"untouched")
        self.assertTrue(interrupted.exists())
        self.run_stage(self.first)

    def test_generation_bytes_and_links(self):
        self.run_stage(self.first)
        other = self.directory(self.first).parent/"hn5-manual"
        other.mkdir()
        entry = other/"other"
        entry.symlink_to(self.tool)
        with self.assertRaisesRegex(Pause, "UNSAFE_GENERATION"):
            self.run_stage(self.second)
        entry.unlink()
        with entry.open("wb") as f:
            f.truncate(64 << 20)
        with self.assertRaisesRegex(Pause, "GENERATION_BYTES"):
            self.run_stage(self.second)
        self.assertEqual(entry.stat().st_size, 64 << 20)
        self.assertFalse(self.directory(self.second).exists())

    def test_bad_reuse_never_repairs_in_place(self):
        self.run_stage(self.first)
        path = next(self.directory(self.first).glob(TG+"-*.mrs"))
        good = path.read_bytes()
        path.parent.chmod(0o770)
        with self.assertRaisesRegex(Pause, "GENERATION_MODE"):
            self.run_stage(self.first)
        path.parent.chmod(0o700)
        path.chmod(0o660)
        with self.assertRaisesRegex(Pause, "GENERATION_MODE"):
            self.run_stage(self.first)
        path.chmod(0o600)
        link = self.root/"alias"
        os.link(path, link)
        with self.assertRaisesRegex(Pause, "GENERATION_MODE"):
            self.run_stage(self.first)
        link.unlink()
        path.write_bytes(good[:-1]+b"!")
        with self.assertRaisesRegex(Pause, "GENERATION_CONTENT"):
            self.run_stage(self.first)
        self.assertNotEqual(path.read_bytes(), good)
        path.unlink()
        with self.assertRaises(Pause):
            self.run_stage(self.first)
        link.write_bytes(good)
        path.symlink_to(link)
        with self.assertRaises(Pause):
            self.run_stage(self.first)
        self.assertTrue(path.is_symlink())
        self.assertEqual(link.read_bytes(), good)

    def test_wrong_converter_or_parent(self):
        (self.oc/"rule_provider").symlink_to(self.root)
        with self.assertRaisesRegex(Pause, "UNSAFE_DIRECTORY"):
            self.run_stage(self.first)
        (self.oc/"rule_provider").unlink()
        self.params["checksum"] = "0"*64
        with self.assertRaises(Pause):
            self.run_stage(self.first)
        self.assertFalse(self.directory(self.first).exists())
