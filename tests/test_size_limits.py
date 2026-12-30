# SPDX-License-Identifier: GPL-3.0-or-later
"""scripts/ci/size-limits.conf is the one place for size limits; the copies that
cannot read it (homenet-web may not reference scripts/) must match it, and no
gate script or workflow may hard-code a limit again."""

from __future__ import annotations

from scripts.packages import catalog
from scripts.ci.size_limits import package_limits
import contextlib
import io
import os
import re
import runpy
import subprocess
import unittest
from unittest.mock import patch

REPO = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


budgets = runpy.run_path(os.path.join(REPO, "scripts", "ci", "size_limits.py"))
limits = budgets["limits"]


def read(rel: str) -> str:
    with open(os.path.join(REPO, rel)) as f:
        return f.read()


class TestSizeLimits(unittest.TestCase):
    def test_web_copies_match(self) -> None:
        caps = limits()
        cap = caps["WWW_SHIPPED_CAP"]
        self.assertEqual(caps["WWW_SOURCE_CAP"], 480 * 1024)
        self.assertEqual(caps["KEEPER_WARN_BYTES"], 4*1024*1024)
        baseline, = re.findall(r"(?m)^# (?:v[0-9.]+ shipped|Initial baseline) ([0-9,]+) B\.", read("scripts/ci/size-limits.conf"))
        self.assertEqual(caps["GO_BIN_WARN_ARM64"], int(baseline.replace(",", "")) + caps["WARN_FREE_BYTES"])
        self.assertLess(caps["GO_BIN_WARN_ARM64"], caps["GO_BIN_HARD"])
        test = read("homenet-web/tests/test_homenet_web_pkg.py")
        self.assertRegex(test, rf"(?m)^SIZE_CAP = {caps['WWW_SOURCE_CAP']//1024} [*] 1024$")
        workflow = read(".github/workflows/validate-ui.yml")
        self.assertIn('test "$www" -le "$WWW_SOURCE_CAP"', workflow)
        self.assertIn('test "$shipped" -le "$WWW_SHIPPED_CAP"', workflow)
        self.assertIn('python3 -B scripts/ci/size_limits.py', workflow)
        self.assertEqual(cap, 472 * 1024)
        self.assertIn('limits()["WWW_SHIPPED_CAP"]', read("packaging/common/files.py"))

    def test_reject_incomplete_ambiguous_or_invalid_configuration(self):
        text = read("scripts/ci/size-limits.conf")
        for k, v in limits().items():
            line = f"{k}={v}"
            for bad in ("", line+"\n"+line, k+"=0", k+"=010", k+"=-1", k+"=1 # ignored",
                        k+"=1.0", k+"=+1", k+"=1e3", k+"=1000000000", " "+line, line+" "):
                with self.subTest(key=k, invalid=bad), self.assertRaises(ValueError):
                    budgets["parse_limits"](text.replace(line, bad))
        with self.assertRaises(ValueError):
            budgets["parse_limits"](text+"\nUNKNOWN_KEY=1")

    def test_exact_headroom(self):
        check = runpy.run_path(os.path.join(REPO, "scripts", "release", "audit-release.py"))["check_sizes"]
        caps = limits()
        for free in (32769, 32768, 32767):
            with contextlib.redirect_stdout(io.StringIO()) as buf:
                check(caps, {"x": package_limits(catalog.BACKENDS[0])-free},
                      {"www": caps["WWW_SHIPPED_CAP"]-free, "x86_64": caps["GO_BIN_HARD"]-free}, catalog.BACKENDS[0])
            self.assertEqual(buf.getvalue().count("bytes of size headroom"), 3 if free < 32768 else 0)
            if os.name == "posix":
                out = subprocess.check_output(["sh","scripts/ci/check-core-size.sh","amd64",
                                               str(caps["GO_BIN_HARD"]-free)], cwd=REPO, text=True)
                self.assertEqual("size headroom" in out, free < 32768)

    @unittest.skipUnless(os.name == "posix", "shell gate")
    def test_generated_web_boundaries(self):
        wf = read(".github/workflows/validate-ui.yml")
        caps = limits()
        for name, key in (("www", "WWW_SOURCE_CAP"), ("shipped", "WWW_SHIPPED_CAP")):
            line, = [s.strip() for s in wf.splitlines() if f'test "${name}"' in s]
            cap = caps[key]
            for n in (0, cap, cap + 1):
                command = f". scripts/ci/size-limits.conf; {name}=$1; {line}"
                proc = subprocess.run(["sh", "-ec", command, "test", str(n)], cwd=REPO)
                self.assertEqual(proc.returncode == 0, n == cap, (name, n))

        start = wf.index("free=$((WWW_SHIPPED_CAP - shipped))")
        warning = "\n".join(wf[start:].splitlines()[:2])
        for free in (32769, 32768, 32767):
            out = subprocess.check_output(["sh", "-ec", ". scripts/ci/size-limits.conf; shipped=$1; " + warning,
                                           "test", str(caps["WWW_SHIPPED_CAP"] - free)], cwd=REPO, text=True)
            self.assertEqual("::warning::" in out, free < caps["WARN_FREE_BYTES"])

    @unittest.skipUnless(os.name == "posix", "shell gate")
    def test_keeper_warning_is_separate(self):
        script = read("scripts/ci/check-keeper.sh")
        block = script[script.index('    if [ "$size"'):script.index("done\n")]
        for n in (4194303, 4194304, 4194305):
            stdout = subprocess.check_output(["sh", "-ec", '. scripts/ci/size-limits.conf; arch=amd64; size=$1\n'+block,
                                              "test", str(n)], cwd=REPO, text=True)
            self.assertEqual("::warning::" in stdout, n >= 4194304)

    def test_no_hard_coded_go_limits(self) -> None:
        lim = limits()
        for rel in ("scripts/ci/g2-final-gates.sh", "scripts/ci/g3-final-gates.sh", "scripts/ci/size-gate.sh",
                    ".github/workflows/validate-go.yml", "tests/test_go_budget.py"):
            text = read(rel)
            for key in ("GO_BIN_HARD", "GO_BIN_WARN_AMD64", "GO_BIN_WARN_ARM64"):
                self.assertNotRegex(text, r"\b%d\b" % lim[key], "%s hard-codes %s" % (rel, key))

    def test_growth_and_hard_limits(self) -> None:
        caps = limits()
        self.assertEqual(caps["GO_BIN_HARD"], 8 * 1024 * 1024)
        for backend in catalog.BACKENDS:
            self.assertEqual(package_limits(backend), 3145728)
        self.assertEqual(caps["WWW_SHIPPED_CAP"], 483328)
        self.assertEqual(caps["WWW_SOURCE_CAP"], 491520)
        self.assertEqual(caps["GO_BIN_WARN_AMD64"], 6291456)
        self.assertEqual(caps["WARN_FREE_BYTES"], 32768)
        check = runpy.run_path(os.path.join(REPO, "scripts", "release", "audit-release.py"))["check_sizes"]
        for arch, pkg in (("amd64", "x86_64"), ("arm64", "aarch64_generic")):
            line = caps["GO_BIN_WARN_" + arch.upper()]
            for n in (line - 1, line, line + 1):
                with contextlib.redirect_stdout(io.StringIO()) as buf:
                    check(caps, {}, {pkg: n})
                self.assertEqual("warning line" in buf.getvalue(), n > line)
            if os.name == "posix":
                for n in (0, line - 1, line, line + 1, caps["GO_BIN_HARD"], caps["GO_BIN_HARD"] + 1):
                    run = subprocess.run(["sh", "scripts/ci/check-core-size.sh", arch, str(n)],
                                         cwd=REPO, capture_output=True, text=True)
                    ok = 0 < n <= caps["GO_BIN_HARD"]
                    self.assertEqual(run.returncode == 0, ok)
                    self.assertEqual("warning line" in run.stdout, ok and n > line)
        for rel in ("scripts/release/release-build.sh", "scripts/ci/size-gate.sh", ".github/workflows/validate-go.yml"):
            self.assertIn("check-core-size.sh", read(rel))

    def test_release_size_boundaries(self) -> None:
        check = runpy.run_path(os.path.join(REPO, "scripts", "release", "audit-release.py"))["check_sizes"]
        caps = limits()
        for backend in catalog.BACKENDS:
            self.verify_release_boundary(check, caps, backend)

    def verify_release_boundary(self, check, caps, backend):
        arches = catalog.backend(backend).ARCHES
        packages = {a + ".pkg": package_limits(backend) for a in arches}
        sizes = {a: caps["GO_BIN_HARD"] for a in arches}
        sizes["www"] = caps["WWW_SHIPPED_CAP"]
        with contextlib.redirect_stdout(io.StringIO()) as buf:
            check(caps, packages, sizes, backend)
            self.assertIn("::warning::x86_64.pkg", buf.getvalue())
            self.assertIn("::warning::x86_64 has", buf.getvalue())
            self.assertIn("::warning::www has", buf.getvalue())
            for group in (packages, sizes):
                for name, limit in list(group.items()):
                    for invalid in (0, limit + 1):
                        with self.subTest(name=name, size=invalid), patch.dict(group, {name: invalid}):
                            with self.assertRaises(ValueError) as failure:
                                check(caps, packages, sizes, backend)
                            self.assertEqual(str(failure.exception), "Size limit: " + name)

    def test_both_gates_share_gate_one(self) -> None:
        for rel in ("scripts/ci/g2-final-gates.sh", "scripts/ci/g3-final-gates.sh"):
            self.assertIn('scripts/ci/size-gate.sh"', read(rel), rel)


if __name__ == "__main__":
    unittest.main()
