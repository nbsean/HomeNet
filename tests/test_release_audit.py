# SPDX-License-Identifier: GPL-3.0-or-later
"""Release invariants shared by all registered package formats."""
from __future__ import annotations
import contextlib
import hashlib
import io
import json
import os
from pathlib import Path
import runpy
import shutil
import subprocess
import tempfile
import unittest
from unittest.mock import patch

from scripts.packages import bundles, catalog
from scripts.packages.build import evidence, inspect, inventory, pin, sha
from packaging.common.files import payload, hooks

SCRIPT = catalog.ROOT / "scripts/release/audit-release.py"
TAG = "v9.8.7"
REPO = "example/test"
COMMIT = "c" * 40
PUBLIC_KEY = catalog.ROOT / "packaging/apk/keys/homenet.pub"


def apk_proof(root, tag, key, commit=COMMIT):
    signed = {a.filename: sha((root / a.filename).read_bytes()) for a in catalog.matrix(tag[1:])
              if a.backend == "apk"}
    unsigned = {name: sha(("unsigned:" + name).encode()) for name in signed}
    proof = dict(tag=tag, commit=commit, key_sha256=sha(key), signed=signed, unsigned=unsigned)
    (root / "homenet.pub").write_bytes(key)
    (root / "release-proof.json").write_bytes(json.dumps(proof).encode())
    return proof


class ReleaseAudit(unittest.TestCase):
    def test_independent_arch_and_version_rendering(self):
        for name in catalog.BACKENDS:
            self.assertEqual(catalog.minimum(name, "5.2.1"), "5.0.0")
            self.assertEqual(catalog.minimum(name, "5.2.1-rc.3"), catalog.backend(name).upstream("5.2.1-rc.3"))
            for version in ("2.3.4-r", "2.3.4-rc.0", "02.3.4", "../2.3.4"):
                with self.assertRaises(ValueError):
                    catalog.native(name, version)
            selected = subprocess.check_output([os.sys.executable, catalog.ROOT / "scripts/packages/catalog.py", "assets"],
                env=dict(os.environ, HN_PACKAGE_BACKENDS=name), text=True).splitlines()
            expected = [catalog.bundle(name, arch) for arch in catalog.backend(name).ARCHES]
            expected += [f"homenet-serve-v{catalog.VERSION}-linux.tar.gz", f"homenet-v{catalog.VERSION}-audit.tar",
                         *catalog.INSTALLERS]
            if name == "apk":
                expected.append("homenet.pub")
            self.assertEqual(selected, expected)

    @unittest.skipUnless("apk" in catalog.BACKENDS, "Requires signed packages")
    def test_assembly_rejects_substituted_public_key(self):
        from scripts.packages import assemble
        with tempfile.TemporaryDirectory() as tmp, patch.object(assemble, "ROOT", Path(tmp)):
            key = Path(tmp) / PUBLIC_KEY.relative_to(catalog.ROOT)
            key.parent.mkdir(parents=True)
            key.write_bytes(PUBLIC_KEY.read_bytes() + b" ")
            with self.assertRaisesRegex(SystemExit, "public key"):
                list(assemble.shell_outputs())

    def test_generated_inputs_reject_missing_and_changed_files(self):
        from scripts.release import prepare
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            scripts = prepare.installers(catalog.ROOT)
            self.assertEqual(set(scripts), {"install-openwrt.sh", "bootstrap-openclash.sh"})
            (root / "scripts").mkdir()
            for name, data in scripts.items():
                (root / "scripts" / name).write_bytes(data)
            stage = prepare.web_root(catalog.ROOT)
            for name in ("frontend", "homenet-web", "luci-app-homenet"):
                shutil.copytree(stage / name, root / name)
            shutil.copyfile(stage / "manifest.json", root / "manifest.json")
            with patch.dict(os.environ, HN_GENERATED_ROOT=str(root)):
                for read, name in [(prepare.installers, "scripts/" + n) for n in scripts] + [
                        (prepare.web_root, "homenet-web/www/app.js"),
                        (prepare.web_root, "homenet-web/assets/markup.json")]:
                    path = root / name
                    data = path.read_bytes()
                    read(catalog.ROOT)
                    path.unlink()
                    with self.assertRaises(ValueError):
                        read(catalog.ROOT)
                    path.write_bytes(bytes([data[0] ^ 1]) + data[1:])
                    with self.assertRaises(ValueError):
                        read(catalog.ROOT)
                    path.write_bytes(data)
                (root / "homenet-web/www/extra.js").write_bytes(b"extra")
                with self.assertRaises(ValueError):
                    prepare.web_root(catalog.ROOT)

    def test_payload_tampering_even_after_rehash(self):
        for a in catalog.matrix():
            source = payload(a.description, b"program")
            files = source.copy()
            a.handler.prepare(a, files)
            original = inventory(a, files, hooks(a.package))
            for name, (kind, mode, data) in files.items():
                for replacement in ((kind, mode, data + b"x"), (kind, mode ^ 1, data), None):
                    if name == "usr/bin/" + a.package and replacement and replacement[2] != data:
                        continue  # The binary itself is authenticated by the release proof and companion pins.
                    changed = files.copy()
                    if replacement:
                        changed[name] = replacement
                    else:
                        del changed[name]
                    self.assertNotEqual(original, inventory(a, changed, hooks(a.package)))
                    with patch("scripts.packages.build.payload", return_value=source.copy()), \
                            patch.object(a.handler, "inspect", return_value=(changed, {}, 1, {}, {})), \
                            self.assertRaises((KeyError, ValueError)):
                        inspect(a, Path("fixture"))

    def test_package_evidence_is_diagnostic_only(self):
        a = next(catalog.matrix())
        def summary(data=b"same", stamp=1, mode=0o644):
            item = evidence(a, {"fixture": ("file", mode, data)}, {}, 12, {"fixture": stamp}, {}, "hash")
            self.assertNotIn("fixture", json.dumps(item))
            return item["data"]
        original = {"data": summary(), "control": summary(), "sha256": "before"}
        copy = dict(original, sha256="after")
        diff = runpy.run_path(str(SCRIPT))["package_difference"]
        self.assertIn("compression", diff(original, copy))
        self.assertIn("timestamps", diff(original, dict(copy, data=summary(stamp=2))))
        self.assertIn("permissions changed", diff(original, dict(copy, data=summary(mode=0o755))))
        self.assertIn("installed files,", diff(original, dict(copy, data=summary(data=b"changed"))))
        self.assertIn("hooks changed", diff(original, dict(copy, control=summary(data=b"changed"))))

    def test_complete_and_published_inventory(self):
        # Fixture packaging is independent of host tools. Each backend also has native tests.
        audit = runpy.run_path(str(SCRIPT))
        real = {}
        version = TAG[1:]
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            rows, pins = [], ""
            for name in catalog.FIXED:
                (root / name).write_bytes((catalog.ROOT / name).read_bytes() if name in ("LICENSE", "THIRD_PARTY_NOTICES.md") else b"standalone")
            for cpu, machine in (("amd64", 62), ("arm64", 183)):
                (root / ("homenet-serve_linux_" + cpu)).write_bytes(b"\x7fELF\x02\x01" + bytes(12) + bytes([machine, 0]))
            from scripts.release.prepare import installers
            for name, data in installers(catalog.ROOT).items():
                (root / name).write_bytes(data)
            for a in catalog.matrix(version):
                path = root / a.filename
                path.write_bytes(a.filename.encode())
                binary = None
                if a.description["binary"]:
                    machine = 62 if a.cpu == "amd64" else 183
                    binary = b"\x7fELF\x02\x01" + bytes(12) + bytes([machine, 0]) + pins.encode() + b"\0"
                    if a.package == "homenet-access":
                        binary = binary[:20]
                files = payload(a.description, binary)
                scripts = hooks(a.package)
                real[a.filename] = files, scripts, 200, {}, {}
                rows.append(inventory(a, files, scripts))
                if a.package == "homenet-access":
                    pins += pin(a, path, files, 200)
            (root / "payloads.tsv").write_bytes("".join(rows).encode())
            if "apk" in catalog.BACKENDS:
                apk_proof(root, TAG, PUBLIC_KEY.read_bytes())
            bundles.pack(root, 123, version)

            def manifest():
                entries = {n: sha((root / n).read_bytes()) for n in catalog.assets(version)}
                (root / "sha256sums").write_text("".join(f"{h}  {n}\n" for n, h in entries.items()))
                return [dict(name=p.name, size=p.stat().st_size, digest="sha256:" + sha(p.read_bytes())) for p in root.iterdir()]

            fn = audit["verify_files"]
            def fake_inspect(a, path):
                if a.backend == "apk":
                    keys = Path(os.environ["HN_APK_KEYS"])
                    self.assertEqual(list(keys.iterdir()), [keys / "homenet.pub"])
                    self.assertEqual((keys / "homenet.pub").read_bytes(), PUBLIC_KEY.read_bytes())
                return real[a.filename]

            def git(*args):
                return COMMIT.encode() if args[1] == "rev-parse" else (catalog.ROOT / args[-1].split(":")[-1]).read_bytes()

            with patch.dict(fn.__globals__, {"inspect": fake_inspect, "output": git}), \
                    patch.dict(os.environ, HN_APK_KEYS="", HN_BUILD_COMMIT=COMMIT), \
                    contextlib.redirect_stdout(io.StringIO()):
                assets = manifest()
                self.assertEqual(fn(root, TAG), len(assets))
                with patch.dict(os.environ, HN_APK_KEYS=str(root / "untrusted")):
                    self.assertEqual(fn(root, TAG, assets), len(assets))
                    self.assertEqual(os.environ["HN_APK_KEYS"], str(root / "untrusted"))
                first = next(catalog.matrix(version))
                path = "usr/bin/" + first.package
                files = real[first.filename][0]
                kind, mode, binary = files[path]
                wrong = binary[:18] + b"\x00\x00" + binary[20:]
                with patch.dict(files, {path: (kind, mode, wrong)}), self.assertRaisesRegex(ValueError, "architecture"):
                    fn(root, TAG)
                for invalid in (assets[1:], assets + [assets[0]], [dict(assets[0], size=0)] + assets[1:]):
                    with self.assertRaises(ValueError):
                        fn(root, TAG, invalid)
                for name in catalog.assets(version):
                    p = root / name
                    old = p.read_bytes()
                    p.write_bytes(old + b"changed")
                    with self.assertRaises(ValueError):
                        fn(root, TAG)
                    with self.assertRaises(ValueError):
                        fn(root, TAG, manifest())
                    p.write_bytes(old)
                    manifest()

    @unittest.skipUnless("apk" in catalog.BACKENDS, "Requires signed packages")
    def test_audit_accepts_generated_proof(self):
        from scripts.packages.apk import inputs
        check = runpy.run_path(str(SCRIPT))["verify_release_proof"]
        with tempfile.TemporaryDirectory() as tmp, patch.dict(os.environ, HN_APK_KEYS=str(PUBLIC_KEY.parent),
                                                             HN_BUILD_COMMIT=COMMIT):
            os.environ.pop("HN_APK_TEST_KEY", None)
            root = Path(tmp)
            manifest = {}
            for a in catalog.matrix():
                if a.backend == "apk":
                    data = a.filename.encode()
                    (root / a.filename).write_bytes(data)
                    manifest[a.filename] = sha(data)
            (root / "unsigned.txt").write_bytes("".join(f"{sha(b'unsigned')}  {n}\n" for n in manifest).encode())
            inputs.proof(root)
            with patch.dict(check.__globals__, {"output": lambda *args: COMMIT.encode()}):
                for local in (True, False):
                    self.assertEqual(check(root, "v" + catalog.VERSION, manifest, local), PUBLIC_KEY.read_bytes())
            workflow = (catalog.ROOT / ".github/workflows/audit-published.yml").read_text()
            self.assertIn(inputs.PIN + "  packaging/apk/keys/homenet.pub", workflow)

    @unittest.skipUnless("apk" in catalog.BACKENDS, "Requires signed packages")
    def test_published_apk_proof_rejects_substitutions(self):
        audit = runpy.run_path(str(SCRIPT))
        check = audit["verify_release_proof"]
        tag = "v9.8.7-rc.4"
        with tempfile.TemporaryDirectory() as tmp, patch.dict(check.__globals__, {"output": lambda *args: COMMIT.encode()}):
            root = Path(tmp)
            for a in catalog.matrix(tag[1:]):
                if a.backend == "apk":
                    (root / a.filename).write_bytes(a.filename.encode())
            key = PUBLIC_KEY.read_bytes()
            proof = apk_proof(root, tag, key)
            signed = proof["signed"]
            target = root / "release-proof.json"
            self.assertEqual(check(root, tag, signed, False), key)
            for change in (dict(tag=TAG), dict(commit=""), dict(commit="d"*40), dict(key_sha256="f"*64),
                           dict(signed={}), dict(unsigned={}), dict(unsigned=dict.fromkeys(signed, "broken")),
                           dict(signed=dict.fromkeys(signed, "0"*64)), dict(extra="unrecognized")):
                with self.subTest(field=next(iter(change))), self.assertRaises(ValueError):
                    target.write_bytes(json.dumps(dict(proof, **change)).encode())
                    check(root, tag, signed, False)
            target.write_bytes(b'{"tag":"other",' + json.dumps(proof).encode()[1:])
            with self.assertRaisesRegex(ValueError, "Duplicate"):
                check(root, tag, signed, False)
            target.write_bytes(json.dumps(proof).encode())
            with patch("scripts.packages.apk.inputs.PIN", "0"*64), self.assertRaisesRegex(ValueError, "key mismatch"):
                check(root, tag, signed, False)

            # A complete, self-consistent release using the test key must stay local.
            temporary = b"disposable public key fixture"
            keys = root / "keys"
            keys.mkdir()
            (keys / "test.pub").write_bytes(temporary)
            with patch.dict(os.environ, HN_APK_KEYS=str(keys), HN_BUILD_COMMIT=""):
                apk_proof(root, tag, temporary)
                for local in (True, False):
                    with self.assertRaisesRegex(ValueError, "Untrusted"):
                        check(root, tag, signed, local)
                local = apk_proof(root, tag, temporary, "")
                evidence_file = root / "unsigned.txt"
                evidence_file.write_bytes("".join(f"{h}  {n}\n" for n, h in local["unsigned"].items()).encode())
                self.assertEqual(check(root, tag, signed, True), temporary)
                with patch.dict(os.environ, HN_BUILD_COMMIT=COMMIT), self.assertRaisesRegex(ValueError, "commit"):
                    check(root, tag, signed, True)
                evidence_file.write_bytes(b"")
                with self.assertRaisesRegex(ValueError, "Unsigned"):
                    check(root, tag, signed, True)
                (keys / "extra.pub").write_bytes(key)
                with self.assertRaisesRegex(ValueError, "one trusted"):
                    check(root, tag, signed, True)

    def test_proof_binds_tag_commit_and_every_asset(self):
        commit = "c" * 40
        manifest = b"0" * 64 + b"  LICENSE\n"
        proof = f"{TAG}\n{commit}\n{hashlib.sha256(manifest).hexdigest()}  sha256sums\n".encode() + manifest
        code = runpy.run_path(str(SCRIPT))
        with tempfile.TemporaryDirectory() as root:
            folder = Path(root)
            (folder / "sha256sums").write_bytes(manifest)
            for invalid in (proof.replace(b"v9.", b"v8."), proof.replace(commit.encode(), b"d"*40),
                            proof[:-1], b""):
                with self.assertRaises(ValueError):
                    code["verify_proof"](folder, TAG, commit, invalid)
            def fetch(args, check):
                self.assertEqual(args[1:4], ["run", "download", "101"])
                self.assertIn("build-proof-" + TAG, args)
                (Path(args[-1]) / "build-proof.txt").write_bytes(proof)
            event = dict(headSha=commit, headBranch=TAG, event="push", conclusion="success", databaseId=101)
            for runs in [[event], [], [event, event], [dict(event, headBranch="main")],
                         [dict(event, conclusion="failure")], [dict(event, event="pull_request")]]:
                with patch("subprocess.check_output", side_effect=[commit.encode(), json.dumps(runs).encode()]), \
                     patch("subprocess.run", fetch):
                    if runs == [event]:
                        code["match_build"](REPO, TAG, commit, folder)
                    else:
                        with self.assertRaises(ValueError):
                            code["match_build"](REPO, TAG, commit, folder)
            (folder / "sha256sums").write_bytes(manifest + b"\n")
            with self.assertRaises(ValueError):
                code["verify_proof"](folder, TAG, commit, proof)
