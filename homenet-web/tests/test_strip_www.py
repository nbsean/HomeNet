# SPDX-License-Identifier: GPL-3.0-or-later
"""homenet-web ships its www/ files stripped at build time.

The shipped (stripped) bytes stay within the standalone package cap, every stripped JS
file still parses, the strip only ever removes comment / blank text, and the
guards fail closed on input the line rules could corrupt.
"""
from __future__ import annotations

import base64
import hashlib
import os
import re
import shutil
import subprocess
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
PKG = os.path.dirname(HERE)
GENERATED = os.path.join(os.environ["HN_GENERATED_ROOT"], "homenet-web")
WWW = os.path.join(GENERATED, "www")
AWK = os.path.join(PKG, "strip-www.awk")
import sys
sys.path.insert(0, os.path.dirname(PKG))
from packaging.common import files
SHIPPED_CAP = files.limits()["WWW_SHIPPED_CAP"]
FILES = ["index.html", "asset.txt", "app.css", "app.js", "page-overview.js", "page-routes.js", "page-inbound.js", "page-vps.js", "page-maintenance.js", "api.js", "qr.js", "lang.js", "lang-en.js", "static.bin"]


def strip(path: str, mode: str) -> tuple[int, str, str]:
    p = subprocess.run(["awk", "-v", "mode=" + mode, "-v", "rel=www/" + os.path.basename(path), "-f", AWK, path],
                       capture_output=True, text=True, encoding="utf-8")
    return p.returncode, p.stdout, p.stderr


def mode_of(name: str) -> str | None:
    return {"js": "js", "css": "css"}.get(name.rsplit(".", 1)[-1])


def tokens(text: str) -> list[str]:
    """Code tokens with comments removed (string-unaware but enough to prove
    that stripping never removed or reordered anything but comments/blanks)."""
    text = re.sub(r"/\*[\s\S]*?\*/", " ", text)
    text = re.sub(r"(?m)^\s*//.*$", " ", text)
    return text.split()


@unittest.skipUnless(shutil.which("awk"), "awk required")
class TestStripWWW(unittest.TestCase):
    def test_package_counts_raw_data_and_refuses_one_extra_byte(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = os.path.join(tmp, "homenet-web")
            os.mkdir(root)
            for name in ("root", "www"):
                shutil.copytree(os.path.join(GENERATED if name == "www" else PKG, name), os.path.join(root, name))
            os.mkdir(os.path.join(root, "assets"))
            for name in ("assets/NOTICE.md", "Makefile", "strip-www.awk"):
                shutil.copyfile(os.path.join(PKG, name), os.path.join(root, name))
            data = os.path.join(root, "www", "static.bin")
            from unittest.mock import patch
            from pathlib import Path
            spec = files.catalog.spec("homenet-web")
            with patch.object(files, "ROOT", Path(tmp)), patch.object(files, "web_root", return_value=Path(tmp)):
                normal = files.payload(spec, None)
                size = sum(len(v[2]) for k, v in normal.items() if k.startswith("usr/share/homenet/www/"))
                with open(data, "ab") as out:
                    out.write(bytes(SHIPPED_CAP - size))
                files.payload(spec, None)
                with open(data, "ab") as out:
                    out.write(b"x")
                with self.assertRaisesRegex(ValueError, str(SHIPPED_CAP + 1)):
                    files.payload(spec, None)

    def test_shipped_bytes_under_cap_and_smaller(self) -> None:
        total = 0
        for f in FILES:
            src = os.path.join(WWW, f)
            m = mode_of(f)
            if m is None:
                total += os.path.getsize(src)
                continue
            rc, out, err = strip(src, m)
            self.assertEqual(rc, 0, f + ": " + err)
            total += len(out.encode("utf-8"))
        self.assertLessEqual(total, SHIPPED_CAP)
        # The entry and the deferred editor share route sources. Compare
        # both outputs against their readable inputs, counting each once.
        staged = sum(os.path.getsize(os.path.join(WWW, f)) for f in FILES)
        self.assertLess(total, staged)
        raw = staged - sum(os.path.getsize(os.path.join(WWW, f)) for f in ("app.js", "page-routes.js"))
        assets = os.path.join(PKG, "assets")
        inputs = ["app.js", "page-routes.js", "draft-merge.js", "version-history.js", "predecessor.js"]
        inputs += [f for f in os.listdir(assets) if f.startswith(("public-", "business-")) and f.endswith(".js")]
        inputs += ["routes/" + f for f in os.listdir(os.path.join(assets, "routes")) if f.endswith(".js")]
        raw += sum(os.path.getsize(os.path.join(assets, f)) for f in inputs)
        self.assertLess(total, raw - 20000, f"build saved only {raw - total} B")
        self.assertLessEqual(total, 450 * 1024)
        lazy = ("qr.js", "page-inbound.js", "page-routes.js", "page-vps.js", "page-maintenance.js")
        self.assertLessEqual(staged - sum(os.path.getsize(os.path.join(WWW, f)) for f in lazy), 340000)
        with open(os.path.join(WWW, "index.html"), encoding="utf8") as index:
            html = index.read()
        rc, loader, err = strip(os.path.join(WWW, "lang-en.js"), "js")
        self.assertEqual(rc, 0, err)
        for name in lazy:
            self.assertNotIn(name, html)
            rc, body, err = strip(os.path.join(WWW, name), "js")
            self.assertEqual(rc, 0, err)
            sri = base64.b64encode(hashlib.sha256(body.encode()).digest()).decode()
            self.assertIn(f'"{name}":"sha256-{sri}"', loader)

    def test_only_comments_and_blanks_removed(self) -> None:
        # css: whitespace-split tokens unchanged (js is compacted inside lines,
        # see test_js_tokens_and_line_breaks_unchanged)
        for f in FILES:
            m = mode_of(f)
            if m != "css":
                continue
            with open(os.path.join(WWW, f), encoding="utf-8") as fh:
                src = fh.read()
            rc, out, err = strip(os.path.join(WWW, f), m)
            self.assertEqual(rc, 0, err)
            self.assertEqual(out.splitlines()[0], src.splitlines()[0], f + ": SPDX line kept")
            self.assertEqual(tokens(out), tokens(src), f + ": code tokens changed")

    @unittest.skipUnless(shutil.which("node"), "node required")
    def test_stripped_js_parses(self) -> None:
        with tempfile.TemporaryDirectory() as d:
            for f in FILES:
                if mode_of(f) != "js":
                    continue
                rc, out, err = strip(os.path.join(WWW, f), "js")
                p = os.path.join(d, f)
                with open(p, "w", encoding="utf-8", newline="\n") as fh:
                    fh.write(out)
                r = subprocess.run(["node", "--check", p], capture_output=True, text=True)
                self.assertEqual(r.returncode, 0, f + ": " + r.stderr)

    @unittest.skipUnless(shutil.which("node"), "node required")
    def test_js_tokens_and_line_breaks_unchanged(self) -> None:
        """the js compaction keeps every token and every line break
        before a token (ASI) exactly; scripts/ci/check-luci-strip.js --pair."""
        checker = os.path.join(os.path.dirname(PKG), "scripts", "ci", "check-luci-strip.js")
        with tempfile.TemporaryDirectory() as d:
            for f in FILES:
                if mode_of(f) != "js":
                    continue
                rc, out, err = strip(os.path.join(WWW, f), "js")
                self.assertEqual(rc, 0, err)
                p = os.path.join(d, f)
                with open(p, "w", encoding="utf-8", newline="\n") as fh:
                    fh.write(out)
                r = subprocess.run(["node", checker, "--pair", os.path.join(WWW, f), p], capture_output=True, text=True)
                self.assertEqual(r.returncode, 0, f + ": " + r.stderr)

    def test_js_compaction_edge_cases(self) -> None:
        cases = {
            "a = b + +c;": "a=b+ +c;",
            "a = b - -c;": "a=b- -c;",
            "x = i++ + 1;": "x=i++ +1;",
            "var s = 'a  b' + \"c // d\";": "var s='a  b'+\"c // d\";",
            "r = /a b\\/[/ ]c/g.test(s) ? 1 : 2;": "r=/a b\\/[/ ]c/g.test(s)?1:2;",
            "return /x/.test(y);": "return/x/.test(y);",
            "q = a / b / c;": "q=a/b/c;",
            "z = (a) / 2; // tail": "z=(a)/2;",
            "f(1 /* note */, 2);": "f(1,2);",
            "if (a < !b) x = 1 .toString();": "if(a< !b)x=1 .toString();",
            "const 名 = typeof 值 === 'x';": "const 名=typeof 值==='x';",
        }
        with tempfile.TemporaryDirectory() as d:
            p = os.path.join(d, "x.js")
            with open(p, "w", encoding="utf-8", newline="\n") as fh:
                fh.write("// x\n" + "\n".join(cases) + "\n")
            rc, out, err = strip(p, "js")
            self.assertEqual(rc, 0, err)
            self.assertEqual(out.splitlines()[1:], list(cases.values()))

    def test_guards_fail_closed(self) -> None:
        bad = {
            "template": ("js", "// x\nconst a = `b`;\n"),
            "continuation": ("js", "// x\nconst a = 'b\\\n';\n"),
            "open comment in code": ("js", "// x\nconst a = 1; /* tail\nmore */\n"),
            "unterminated": ("js", "// x\n/* never closed\n"),
            "shared line": ("css", "/* x */\n/* a */ b { c: d; }\n"),
            "cr": ("js", "// x\nconst a = 1;\r\n"),
            "open regex": ("js", "// x\nconst a = /b[/;\n"),
            "open string": ("js", "// x\nconst a = 'b;\n"),
        }
        with tempfile.TemporaryDirectory() as d:
            for name, (m, body) in bad.items():
                p = os.path.join(d, "x." + m)
                with open(p, "w", encoding="utf-8", newline="") as fh:
                    fh.write(body)
                rc, _, err = strip(p, m)
                self.assertEqual(rc, 2, name + " must be refused")
                self.assertIn("strip-www guard", err, name)

    def test_build_and_makefile_use_the_strip(self) -> None:
        with open(files.__file__, encoding="utf-8") as fh:
            b = fh.read()
        with open(os.path.join(PKG, "Makefile"), encoding="utf-8") as fh:
            mk = fh.read()
        self.assertIn("strip-www.awk", b)
        for f in FILES:
            if mode_of(f):
                self.assertIn("HomeNetWebStrip," + mode_of(f) + "," + f, mk, f)


if __name__ == "__main__":
    unittest.main()
