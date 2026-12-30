# SPDX-License-Identifier: GPL-3.0-or-later
"""The deployed VPS helper must stay reproducible without any runtime modules."""
from __future__ import annotations
import ast
import io
from pathlib import Path
import json
import os
import runpy
import shutil
import subprocess
import sys
import tempfile
import tokenize
import unittest
from unittest.mock import patch

from packaging.common.files import source_bytes
from scripts.release.prepare import MANAGER, manager_path, prepare


VPS = Path(__file__).resolve().parents[1] / "vps"


class TestNodeManagerBundle(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.work = Path(work.name)
        self.root = self.work / "src/vps"
        self.src = self.root / "node-manager"
        shutil.copytree(VPS / "node-manager", self.src)
        self.lock = self.root / "caddy.lock.json"
        shutil.copyfile(VPS / "caddy.lock.json", self.lock)
        self.acme = self.root / "acme-renew.sh"
        shutil.copyfile(VPS / "acme-renew.sh", self.acme)
        self.script = self.root / "node-manager.sh"

    def build(self, *flags, success=True):
        r = subprocess.run([sys.executable, "-B", str(self.src / "build.py"), *flags],
                           cwd=self.root, capture_output=True, timeout=10)
        self.report = r.stderr.decode()
        self.assertEqual(r.returncode == 0, success, self.report)
        if not success:
            self.assertEqual(r.stdout, b"")
        return r.stdout

    def test_upload_budget_and_clean_stdout(self):
        data = self.build("--stdout")
        left = (128 << 10) - len(data)
        self.assertIn(f"{len(data)}/131072 bytes, {left} bytes remaining", self.report)
        self.assertGreaterEqual(left, 3 << 10)
        self.assertNotIn("::warning::", self.report)
        wrapper = self.src / "wrapper.sh.in"
        original = wrapper.read_bytes()
        for free in (1024, 1023, 0, -1):
            # Vary only shell padding, independent of the current Python payload size.
            padding = b"#" + b"x" * (left - free - 2) + b"\n"
            wrapper.write_bytes(original.replace(b"\n", b"\n" + padding, 1))
            result = self.build("--stdout", success=free >= 0)
            self.assertIn(f"{free} bytes remaining", self.report)
            if free >= 0:
                self.assertEqual(len(result), 131072 - free)
                self.assertEqual("::warning::" in self.report, free < 1024)
            else:
                self.assertIn("limit exceeded", self.report)

    def test_stripped_python_preserves_strings_and_ast(self):
        with (self.src / "host.py").open("a", encoding="ascii") as f:
            f.write('''
# top level
def example():
    """Docstring with # and blank lines.


# literal
    """
    # indented
    return "# value"  # trailing



example()
''')
        build = runpy.run_path(str(self.src / "build.py"))
        source = "\n\n".join((self.src / (name + ".py")).read_text(encoding="ascii")[len(build["HEADER"]):]
                             for name in build["PARTS"])
        data = self.build("--stdout").decode("ascii")
        body = data.split("<<'PY'\n", 1)[1].removesuffix("PY\n")
        self.assertEqual(ast.dump(ast.parse(source)), ast.dump(ast.parse(body)))
        tokens = tokenize.generate_tokens(io.StringIO(body).readline)
        self.assertFalse(any(t.type == tokenize.COMMENT for t in tokens))
        self.assertIn('return "# value"\n\nexample()', body)
        self.assertIn("blank lines.\n\n\n# literal", body)

    def test_independent_stages_never_read_or_replace_checkout_copy(self):
        source = self.root.parent
        expected = self.build("--stdout")
        a, b = self.work / "a", self.work / "b"
        a.mkdir()
        prepare(source, a, "vps")
        self.assertFalse(self.script.exists())
        self.script.write_bytes(b"stale checkout")
        prepare(source, b, "vps")
        self.assertEqual(self.script.read_bytes(), b"stale checkout")
        for dest in (a, b):
            self.assertEqual((dest / MANAGER).read_bytes(), expected)
            with patch.dict(os.environ, HN_GENERATED_ROOT=str(dest)):
                self.assertEqual(manager_path(source), dest / MANAGER)
                with patch("packaging.common.files.ROOT", source):
                    self.assertEqual(source_bytes(MANAGER), expected)
        for invalid in (source, source / "output", self.work, a):
            with self.assertRaises(ValueError):
                prepare(source, invalid, "vps")
        self.assertFalse((source / "output").exists())
        self.script.write_bytes(expected)
        staged = a / MANAGER
        with patch.dict(os.environ, HN_GENERATED_ROOT=str(a)), patch("packaging.common.files.ROOT", source):
            staged.write_bytes(b"stale")
            with self.assertRaises(ValueError):
                source_bytes(MANAGER)
            staged.unlink()
            with self.assertRaises(ValueError):
                source_bytes(MANAGER)
            staged.symlink_to(self.script)
            with self.assertRaises(ValueError):
                source_bytes(MANAGER)

    def test_stdout_checks_both_pins_even_when_template_agrees(self):
        artifacts = self.src / "artifacts.py"
        original, renewal = artifacts.read_bytes(), self.acme.read_bytes()
        for name, digest in json.loads(self.lock.read_bytes())["sha256"].items():
            with self.subTest(name=name):
                artifacts.write_bytes(original.replace(digest.encode(), b"0" * 64))
                self.acme.write_bytes(renewal.replace(digest.encode(), b"0" * 64))
                self.build("--stdout", success=False)
                self.assertIn("caddy.lock.json", self.report)
                self.build("--write", success=False)
                self.assertFalse(self.script.exists())

    def test_source_check_and_renewal_do_not_materialize_manager(self):
        expected = self.build("--stdout")
        self.build()
        self.build("--write")
        self.assertFalse(self.script.exists())
        with (self.src / "host.py").open("ab") as f:
            f.write(b"\n# test-only edit\n")
        updated = self.build("--stdout")
        self.assertNotEqual(updated, expected)
        self.assertNotIn(b"# test-only edit", updated)
        self.assertEqual(updated.split(b"<<'PY'\n")[1], expected.split(b"<<'PY'\n")[1])
        self.assertFalse(self.script.exists())

    def test_invalid_input_does_not_replace_last_script(self):
        expected = self.build("--stdout")
        self.script.write_bytes(expected)
        target = self.src / "actions.py"
        valid = target.read_bytes()
        target.write_bytes(valid.replace(b"from __future__ import annotations\n", b"", 1))
        self.build("--write", success=False)
        self.assertEqual(self.script.read_bytes(), expected)
        for invalid in (b"PY\n", b"PY  # stripped\n", b"if True:\n", b"#\x7f\n",
                        b'value = "' + b"x" * (128 << 10) + b'"\n'):
            target.write_bytes(valid + invalid)
            self.build("--write", success=False)
            self.assertEqual(self.script.read_bytes(), expected)
        target.write_bytes(valid)
        (self.src / "unlisted.py").write_bytes(b"# unlisted code must not be silently skipped\n")
        self.build("--write", success=False)
        self.assertEqual(self.script.read_bytes(), expected)

    def test_renewal_renderer_sync(self):
        self.build("--write")
        expected = self.acme.read_bytes()
        self.acme.write_bytes(expected.replace(b"def naive_config(", b"def drift("))
        self.build(success=False)
        self.build("--stdout", success=False)
        self.assertIn("Stale acme-renew.sh", self.report)
        broken = self.work / "broken"
        with self.assertRaises(subprocess.CalledProcessError):
            prepare(self.root.parent, broken)
        self.assertFalse((broken / MANAGER).exists())
        self.build("--write")
        self.assertEqual(self.acme.read_bytes(), expected)
        self.assertEqual(expected, (VPS / "acme-renew.sh").read_bytes())
