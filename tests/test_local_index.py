# SPDX-License-Identifier: GPL-3.0-or-later
"""Offline generation from synthetic immutable captures."""
from __future__ import annotations

from functools import partial
import tempfile
import unittest
from pathlib import Path

from scripts.public_rules.local_index import (OPTIONAL_SERVICES, local_catalog, project_index,
                                              project_locked, receipt_digest)
from scripts.public_rules.match import Pause, digest, fingerprint
from scripts.public_rules.export import ROOT, catalog
from scripts.public_rules.pack import capture, open_lock
from scripts.public_rules.watch import Upstream, scan
from public_fixture import OLD, NEW, TG, ADS, HOST, decode, fixture


project_index = partial(project_index, converter_sha256=digest(b"fixture"))


class LocalProjection(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.model = catalog()
        self.key = capture(self.model, OLD, fixture(self.model, {TG: HOST}), self.root).stem

    def test_keeper_wire_replay_matches_locked_projection(self):
        from keeper_replay import batch
        import struct

        tool = self.root/"tool"
        tool.write_bytes(b"fixture")
        geo = b"region.example\n"
        inputs = dict(tool=tool, checksum=digest(tool.read_bytes()), geosite=(geo, digest(geo)))
        changes = {TG: "+.msg.example\n"+HOST, ADS: "pay.audit.example\n"+HOST+"\n+.other.example",
                   "sk_download": "+.files.example\n+.msg.example"}
        source, gen, wire = batch(self.root, changes, NEW, inputs)
        key = capture(self.model, NEW, fixture(self.model, changes), self.root).stem
        expected, _ = project_index(self.root, key, decode, geosite=inputs["geosite"])
        self.assertEqual(source, expected)
        blobs = [fixture(self.model, changes)(s, NEW) for _, s in sorted(self.model["sources"].items())
                 if s["origin"] == "meta" and s["format"] == "domain"]
        self.assertEqual(gen, receipt_digest(expected))
        self.assertEqual(wire, b"HNR1"+gen.encode()+b"".join(struct.pack(">I", len(b)) for b in blobs)
                         + b"".join(blobs))

    def test_catalog_binding_and_local_geosite(self):
        tag = fingerprint(self.model)
        self.assertIn(f'const PublicCatalog = "{tag}"',
                      (ROOT/"internal/compiler/public_catalog.go").read_text())
        base, gaps = project_index(self.root, self.key, decode)
        self.assertTrue(base[8:].startswith(f"HND2\t{self.key}\t{OLD}\t{tag}\t".encode()))
        self.assertIn("GEOSITE:paypal@cn", gaps)
        self.assertEqual(gaps["sk_download"], "FLOATING_REFERENCE")
        raw = b"pay.example\n"
        result, gaps = project_index(self.root, self.key, decode, geosite=(raw, digest(raw)))
        self.assertNotIn("GEOSITE:paypal@cn", gaps)
        self.assertIn(b"example.pay.\t", result)
        with self.assertRaisesRegex(Pause, "GEOSITE_CHANGED"):
            project_index(self.root, self.key, decode, geosite=(raw, digest(base)))

    def test_single_label_suffix_only_in_meta(self):
        changes = {ADS: "+.A\n+.sample", TG: "+.sample"}
        key = capture(self.model, NEW, fixture(self.model, changes), self.root).stem
        data, _ = project_index(self.root, key, decode)
        end = 8 + int(data[:8], 16)
        sources = [s.split(b"\t")[1].decode() for s in data[8:end].splitlines() if s.startswith(b"S\t")]
        mask = 1 << sources.index(ADS)
        self.assertIn(f"a.\t0\t{mask:x}\n".encode(), data[end:])
        mask |= 1 << sources.index(TG)
        self.assertIn(f"sample.\t0\t{mask:x}\n".encode(), data[end:])
        for source, text in ((ADS, "a"), (ADS, "+.sample\nsample"), (TG, "+.1-2"),
                             ("sk_download", "+.sample"), ("sk_reject", "+.sample")):
            with self.subTest(source=source, text=text):
                key = capture(self.model, NEW, fixture(self.model, {source: text}), self.root).stem
                with self.assertRaisesRegex(Pause, "INDEX_DOMAIN"):
                    project_index(self.root, key, decode)
        raw = b"+.sample\n"
        with self.assertRaisesRegex(Pause, "INDEX_DOMAIN"):
            project_index(self.root, self.key, decode, geosite=(raw, digest(raw)))

    def test_private_service_selection(self):
        tag = fingerprint(self.model)
        self.assertEqual(local_catalog(), self.model)
        approved = "gitlab line notion signal slack whatsapp".split()
        self.assertEqual(list(OPTIONAL_SERVICES), approved)
        signature = " ".join(name+"_domain" for name in approved)
        self.assertIn(f'const PublicOptionalDomains = "{signature}"',
                      (ROOT/"internal/compiler/public_catalog.go").read_text())
        for invalid in ("signal", ["telegram"], ["discord"], ["unknown"], ["../../line"],
                        ["whatsapp", "whatsapp"], ["signal", "Signal"]):
            with self.subTest(invalid=invalid), self.assertRaises(Pause):
                local_catalog(invalid)
        ids = set()
        for services in ([], *([name] for name in approved), ["signal", "whatsapp"], approved):
            model = local_catalog(services)
            extra = {k+"_domain" for k in services}
            rows = model["sources"]
            self.assertEqual(set(rows), self.model["sources"].keys() | extra)
            self.assertEqual(model["profiles"], self.model["profiles"])
            self.assertEqual(model["dns"], self.model["dns"])
            key = capture(model, OLD, fixture(model), self.root).stem
            raw, gaps = project_index(self.root, key, decode, services=services[::-1])
            self.assertNotIn(receipt_digest(raw), ids)
            ids.add(receipt_digest(raw))
            self.assertTrue(raw[8:].startswith(f"HND2\t{key}\t{OLD}\t{tag}\t".encode()))
            self.assertEqual(raw.count(b"\nS\t"), 27+len(extra))
            self.assertEqual(raw.count(b"\tMETA\t"), 21+len(extra))
            for name in services:
                self.assertNotIn(name+"_domain", gaps)
                self.assertIn(f"S\t{name}_domain\tgeo/geosite/{name}.mrs\t".encode(), raw)
            if services:
                with self.assertRaisesRegex(Pause, "UNBOUND_INVENTORY"):
                    project_index(self.root, key, decode, services=services[:-1])
                with self.assertRaisesRegex(Pause, "UNBOUND_INVENTORY"):
                    project_index(self.root, self.key, decode, services=services)
        self.assertEqual(fingerprint(catalog()), tag)

    def test_local_selection_cannot_feed_watcher(self):
        private = local_catalog(OPTIONAL_SERVICES)
        forbidden = lambda *_: self.fail("Unexpected external request")
        with self.assertRaisesRegex(Pause, "PRIVATE_INVENTORY"):
            Upstream(private, forbidden)
        changed = catalog()
        changed["sources"][TG]["path"] = "geo/geosite/other.mrs"
        with self.assertRaisesRegex(Pause, "PRIVATE_INVENTORY"):
            Upstream(changed, forbidden)
        public = Upstream(self.model, forbidden)
        for name in OPTIONAL_SERVICES:
            with self.assertRaisesRegex(Pause, "UNKNOWN_ORIGIN"):
                public(private["sources"][name+"_domain"], NEW)
        key = capture(private, OLD, fixture(private), self.root).stem
        with self.assertRaisesRegex(Pause, "MEMBER_COVERAGE"):
            scan(self.model, self.root, public, baseline=key)

    def test_optional_sources_are_independent_per_generation(self):
        # Equal provider counts or payloads cannot substitute for an exact selection.
        options = ((), ("signal",), ("whatsapp",), OPTIONAL_SERVICES)
        for i, services in enumerate(options):
            model = local_catalog(services)
            same = {name+"_domain": HOST for name in services}
            key = capture(model, OLD if i < 2 else NEW, fixture(model, same), self.root).stem
            data, _ = project_index(self.root, key, decode, services=services)
            self.assertEqual(data.count(b"\tMETA\t"), (21, 22, 22, 27)[i])
            for other in options:
                if other != services:
                    with self.assertRaisesRegex(Pause, "UNBOUND_INVENTORY"):
                        project_index(self.root, key, decode, services=other)

    def test_recheck_blobs(self):
        entry = open_lock(self.root, self.key, self.model)["sources"][TG]
        path = self.root / "blobs" / entry["sha256"]
        path.write_bytes(path.read_bytes()+b"x")
        with self.assertRaisesRegex(Pause, "CONTENT_CHANGED"):
            project_index(self.root, self.key, decode)

    def test_bounded_and_partial(self):
        def fail(_):
            raise OSError()
        raw, gaps = project_index(self.root, self.key, fail)
        self.assertEqual(gaps[TG], "CONVERSION_FAILED")
        self.assertIn(b"CONVERSION_FAILED", raw)
        huge = "\n".join(f"s{i}.example" for i in range(15000))
        key = capture(self.model, NEW, fixture(self.model, {ADS: huge}), self.root).stem
        raw, _ = project_index(self.root, key, decode)
        self.assertTrue(len(raw) > 65536)
        self.assertIn(b"example.s14999.", raw)
        self.assertEqual(len(receipt_digest(raw)), 64)
        with self.assertRaisesRegex(Pause, "CONVERTER_ID"):
            project_index(self.root, key, decode, converter_sha256="")

    def test_missing_tool_is_explicit(self):
        raw, gaps = project_locked(self.root, self.key)
        self.assertIn(b"CONVERTER_UNAVAILABLE", raw)
        self.assertEqual(gaps[TG], "CONVERTER_UNAVAILABLE")
        self.assertEqual(gaps["sk_download"], "FLOATING_REFERENCE")
        self.assertIn(b"IP_SCOPE", raw)
        self.assertNotEqual(receipt_digest(raw), receipt_digest(
            project_index(self.root, self.key, decode)[0]))

    def test_ip_scope_requires_runtime_literal_or_verified_ip_blob(self):
        literals = {k for k, v in self.model["sources"].items()
                    if v["origin"] == "runtime" and v["format"] == "IP-CIDR"}
        self.assertEqual(len(literals), 6)
        locked = open_lock(self.root, self.key, self.model)["sources"]
        self.assertTrue(literals.isdisjoint(locked))
        raw, gaps = project_index(self.root, self.key, decode)
        expected = literals | {"cn_ip", "telegram_ip"}
        self.assertEqual({k for k, v in gaps.items() if v == "IP_SCOPE"}, expected)
        for name in literals:
            self.assertNotIn(name.encode(), raw)
        self.assertEqual(gaps["GEOSITE:paypal@cn"], "RUNTIME_DATA")

        normal = fixture(self.model)

        def missing(spec, revision):
            if spec["path"] in ("geo/geoip/cn.mrs", self.model["sources"][TG]["path"]):
                raise Pause("IP_SCOPE")
            return normal(spec, revision)

        key = capture(self.model, NEW, missing, self.root, partial=True).stem
        raw, gaps = project_index(self.root, key, decode)
        self.assertEqual({k for k, v in gaps.items() if v == "IP_SCOPE"}, expected - {"cn_ip"})
        self.assertEqual(gaps[TG], "UNAVAILABLE")
        self.assertEqual(gaps["cn_ip"], "UNAVAILABLE")
        self.assertIn(b"I\tcn_ip\tgeo/geoip/cn.mrs\t-\tUNAVAILABLE\n", raw)

        def invalid_domain(_):
            raise Pause("IP_SCOPE")

        _, gaps = project_index(self.root, self.key, invalid_domain)
        self.assertIn("sha256", locked[TG])
        self.assertEqual(gaps[TG], "UNAVAILABLE")

    def test_partial_ip_and_domain_error_vocabulary(self):
        normal = fixture(self.model)
        for error in ("BAD_MRS", "INVALID_SIZE", "TREE_SIZE", "BLOB_MISMATCH",
                      "SHORT_RESPONSE", "OTHER_FAILURE"):
            def get(spec, revision):
                if spec["path"] in ("geo/geoip/cn.mrs", self.model["sources"][TG]["path"]):
                    if error == "BAD_MRS":
                        return b"bad"
                    if error == "INVALID_SIZE":
                        return b""
                    raise Pause(error)
                return normal(spec, revision)
            key = capture(self.model, NEW, get, self.root, partial=True).stem
            raw, gaps = project_index(self.root, key, decode)
            expected = "UNAVAILABLE" if error == "OTHER_FAILURE" else error
            self.assertEqual(gaps[TG], expected)
            self.assertEqual(gaps["cn_ip"], expected)
            self.assertIn(f"I\tcn_ip\tgeo/geoip/cn.mrs\t-\t{expected}\n".encode(), raw)
            self.assertNotIn(b"OTHER_FAILURE", raw)
