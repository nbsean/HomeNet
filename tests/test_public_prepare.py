# SPDX-License-Identifier: GPL-3.0-or-later
"""Offline preparation from synthetic receipts. No live rule or device directory."""
from __future__ import annotations

import argparse
from contextlib import redirect_stderr, redirect_stdout
import io
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

from scripts.public_rules import prepare
from scripts.public_rules.local_index import local_catalog, receipt_digest
from scripts.public_rules.match import Pause, digest
from scripts.public_rules.pack import capture
from test_public_rules import ADS, NEW, OLD, TG, decode, fixture


class Prepare(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        root = Path(work.name).resolve()
        self.model = local_catalog()
        self.store = root/"store"
        tool, geo = root/"converter", root/"geosite"
        tool.write_bytes(b'#!/bin/sh\nset -eu\ntail -n +2 "$4" > "$5"\n')
        tool.chmod(0o700)
        geo.write_bytes(b"geo.example\n")
        self.args = argparse.Namespace(
            store=self.store, current=self.capture(OLD), candidate=self.capture(NEW, {ADS: "new.example"}),
            tool=tool, tool_sha256=digest(tool.read_bytes()), geosite=geo, geosite_sha256=digest(geo.read_bytes()),
            current_services=None, candidate_services=None, expected=root/"retained", out=root/"delivery")

    def capture(self, revision, changes=None):
        return capture(self.model, revision, fixture(self.model, changes), self.store).stem

    def pair(self):
        # Only the MRS decoder interface is substituted. Lock verification,
        # parsing, paging, scope restrictions and receipt generation are real.
        with patch("scripts.public_rules.local_index.convert", side_effect=lambda _, __, b: decode(b)):
            return prepare._pair(self.args)

    def test_final_label_first_key_and_later_page(self):
        # Reversed keys starting with 0a. sort before both 1-a. and 1-2.
        for count, prefix in ((0, ""), (1600, "+.")):
            filler = "".join(f"a{i:04}.0a\n" for i in range(count))
            text = filler + prefix + "sample."
            self.args.candidate = self.capture(NEW, {ADS: text+"1-A"})
            data = self.pair()[1]
            end = 8 + int(data[:8], 16)
            pages = [line.split(b"\t") for line in data[8:end].splitlines() if line.startswith(b"P\t")]
            offset = data[end:].index(b"1-a.sample.\t")
            if count:
                self.assertGreater(len(pages), 1)
                self.assertGreater(offset, int(pages[0][2]))
            else:
                self.assertEqual(offset, 0)
                self.assertEqual(pages[0][1], b"1-a.sample.")
            for label in ("1-2", "12"):
                with self.subTest(count=count, label=label):
                    self.args.candidate = self.capture(NEW, {ADS: text+label})
                    with self.assertRaisesRegex(Pause, "INDEX_DOMAIN"):
                        self.pair()
        self.assertFalse(self.args.out.exists())

    def test_bootstrap_update_and_private_selection(self):
        a = self.args
        a.candidate = a.current
        first, second, raw, _ = self.pair()
        self.assertEqual(first, second)
        self.assertEqual(raw, ((receipt_digest(first)+"\n")*2).encode())
        a.candidate_services = self.store/"services"
        a.candidate_services.write_bytes(b"signal whatsapp\n")
        with self.assertRaisesRegex(Pause, "UNBOUND_INVENTORY"):
            self.pair()
        private = local_catalog(("signal", "whatsapp"))
        a.candidate = capture(private, NEW, fixture(private), self.store).stem
        current, new, updated, options = self.pair()
        self.assertEqual(current, first)
        self.assertEqual(len(updated), 130)
        self.assertEqual(updated[:65], raw[:65])
        self.assertEqual(updated[65:], (receipt_digest(new)+"\n").encode())
        self.assertNotEqual(updated[65:], raw[65:])
        self.assertEqual(options["services"], ("signal", "whatsapp"))
        self.assertEqual(new.count(b"\tMETA\t"), 23)

    def test_no_untrusted_or_incomplete_inputs(self):
        a = self.args
        with patch.object(a, "tool", None), self.assertRaisesRegex(Pause, "CONVERTER_UNAVAILABLE"):
            self.pair()
        with patch.object(a, "tool_sha256", "a"*64), self.assertRaisesRegex(Pause, "CONVERTER_MISMATCH"):
            self.pair()
        with patch.object(a, "geosite", None), self.assertRaisesRegex(Pause, "GEOSITE_REQUIRED"):
            self.pair()
        with patch.object(a, "geosite_sha256", "b"*64), self.assertRaisesRegex(Pause, "GEOSITE_CHANGED"):
            self.pair()
        with patch("scripts.public_rules.local_index.convert", side_effect=OSError("private-path")):
            with self.assertRaisesRegex(Pause, "INCOMPLETE_PROJECTION"):
                prepare._pair(a)
        a.candidate = self.capture(OLD, {TG: "mutated.example"})
        with self.assertRaisesRegex(Pause, "REVISION_MUTATED"):
            self.pair()

    def test_missing_never_becomes_observation(self):
        good = fixture(self.model)
        for name, fake in (("sk_download", "FLOATING_REFERENCE"), ("cn_ip", "IP_SCOPE"),
                           (TG, "UNAVAILABLE")):
            def missing(spec, rev):
                if spec == self.model["sources"][name]:
                    raise Pause(fake)
                return good(spec, rev)
            self.args.candidate = capture(self.model, NEW, missing, self.store, partial=True).stem
            with self.subTest(name=name), self.assertRaisesRegex(Pause, "INCOMPLETE_BATCH"):
                self.pair()

    def test_require_independent_pair_and_fresh_output(self):
        a = self.args
        raw = self.pair()[2]
        with patch.object(prepare, "stage_locked") as stage, \
                patch("scripts.public_rules.local_index.convert", side_effect=lambda _, __, b: decode(b)):
            with self.assertRaises(Pause):
                prepare._pack(a)
            a.expected.write_bytes(raw[:-1])
            with self.assertRaisesRegex(Pause, "BAD_RECEIPT"):
                prepare._pack(a)
            a.expected.write_bytes(raw[65:]+raw[:65])
            with self.assertRaisesRegex(Pause, "STALE_PROJECTION"):
                prepare._pack(a)
            self.assertFalse(a.out.exists())
            a.expected.write_bytes(raw)
            a.out.mkdir()
            with self.assertRaisesRegex(Pause, "OUTPUT_EXISTS"):
                prepare._pack(a)
            stage.assert_not_called()
            self.assertEqual(list(a.out.iterdir()), [])

    def test_partial_or_stale_output_is_never_published(self):
        a = self.args
        raw = self.pair()[2]
        a.expected.write_bytes(raw)
        def interrupt(_, __, stream, **kw):
            stream.write(b"HNR1")
            raise OSError("interrupted")
        def replace(_, __, stream, **kw):
            a.expected.write_bytes(raw[65:]+raw[:65])
        with patch("scripts.public_rules.local_index.convert", side_effect=lambda _, __, b: decode(b)), \
                patch.object(prepare, "stage_locked"):
            with patch.object(prepare, "emit_batch", side_effect=interrupt), self.assertRaises(OSError):
                prepare._pack(a)
            self.assertFalse(a.out.exists())
            with patch.object(prepare, "emit_batch", side_effect=replace), self.assertRaisesRegex(Pause, "STALE_PROJECTION"):
                prepare._pack(a)
            self.assertFalse(a.out.exists())
        self.assertFalse(list(a.out.parent.glob(".prepare-*")))

    @unittest.skipUnless(sys.platform == "linux", "production staging requires Linux")
    def test_linux_cli_and_existing_hnr1(self):
        a = self.args
        opts = [str(self.store), a.current, a.candidate, "--geosite", str(a.geosite),
                "--geosite-sha256", a.geosite_sha256]
        tool = ["--tool", str(a.tool), "--tool-sha256", a.tool_sha256]
        stdout, stderr = io.StringIO(), io.StringIO()
        with redirect_stdout(stdout), redirect_stderr(stderr):
            self.assertEqual(prepare.main(["inspect", *opts]), 2)
            self.assertEqual(stdout.getvalue(), "")
            self.assertEqual(prepare.main(["inspect", *opts, *tool]), 0)
            # The retained input comes independently from the synthetic fixture.
            expected = self.pair()[2]
            self.assertEqual(stdout.getvalue().encode(), expected)
            a.expected.write_bytes(expected)
            argv = ["pack", *opts, *tool, "--expected", str(a.expected), "--out", str(a.out)]
            self.assertEqual(prepare.main(argv), 0)
            self.assertEqual(prepare.main(argv), 2)
        self.assertNotIn(str(a.store), stderr.getvalue())
        ready = a.out/"ready"
        self.assertEqual(ready.stat().st_mode & 0o777, 0o700)
        self.assertEqual({f.name for f in ready.iterdir()}, {
            "public-current.rules", "public-candidate.rules", "public-review.lock", "candidate.hnr1"})
        for item in ready.iterdir():
            self.assertEqual(item.stat().st_mode & 0o777, 0o600)
        self.assertEqual((ready/"public-review.lock").read_bytes(), expected)
        for i, role in enumerate(("current", "candidate")):
            data = (ready/f"public-{role}.rules").read_bytes()
            self.assertEqual(receipt_digest(data), expected.splitlines()[i].decode())
        candidate = (ready/"public-candidate.rules").read_bytes()
        end = 8 + int(candidate[:8], 16)
        rows = [line.split("\t") for line in candidate[8:end].decode("ascii").splitlines()]
        self.assertEqual(rows[0][:2], ["HND2", a.candidate])
        sources = [(row[1], row[3]) for row in rows if row[0] == "S" and row[4] == "META"]
        self.assertEqual([key for key, _ in sources], sorted(
            key for key, spec in self.model["sources"].items()
            if spec["origin"] == "meta" and spec["format"] == "domain"))
        with (ready/"candidate.hnr1").open("rb") as stream:
            self.assertEqual(stream.read(68), b"HNR1"+expected[65:129])
            sizes = [int.from_bytes(stream.read(4), "big") for _ in sources]
            for (key, sha), size in zip(sources, sizes):
                self.assertGreater(size, 0)
                self.assertLessEqual(size, 8 << 20)
                payload = stream.read(size)
                self.assertEqual(len(payload), size, key)
                self.assertEqual(digest(payload), sha, key)
            self.assertEqual(stream.read(), b"")
