# SPDX-License-Identifier: GPL-3.0-or-later
"""The release workflow builds offline in the pinned image, twice, requires A == B,
only ever creates a DRAFT release, and uses the same build script as local releases."""
from __future__ import annotations

from fnmatch import fnmatchcase
import os
import re
import subprocess
import tempfile
import unittest
from pathlib import Path

from scripts import release_notes

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
WF = os.path.join(ROOT, ".github", "workflows", "release.yml")
SH = os.path.join(ROOT, "scripts", "release-build.sh")


class TestTrackedFilenames(unittest.TestCase):
    def test_only_the_generated_web_bundle_is_exempt(self):
        workflow = Path(WF).with_name("validate.yml").read_text(encoding="utf-8")
        step = workflow.split("name: Check sensitive filenames\n")[1].split("\n      - name:")[0]
        # Supply git ls-files output on stdin, including case variants on any filesystem.
        guard = 'git() { test "$*" = ls-files && cat; }\n' + step.split("run: |\n")[1]
        allowed = ["homenet-web/www/static.bin", ".env.example", "docs/config.example.yaml"]
        blocked = ["www/static.bin", "other/homenet-web/www/static.bin",
                   "HomeNet-web/www/static.bin", "homenet-web/www/Static.bin",
                   "homenet-web/www/static.BIN", "homenet-web/www/another.bin",
                   "homenet-web/www/static.bin.bak", "config.yaml", ".env"]
        for extra, status in (([], 0), (blocked, 1)):
            run = subprocess.run(["sh", "-ec", guard], input="\n".join(allowed + extra) + "\n",
                                 text=True, capture_output=True)
            self.assertEqual(run.returncode, status, run.stderr)
            self.assertEqual(run.stdout.splitlines(), extra)


class TestReleaseWorkflow(unittest.TestCase):
    def setUp(self) -> None:
        with open(WF, encoding="utf-8") as fh:
            self.wf = fh.read()
        with open(SH, encoding="utf-8") as fh:
            self.sh = fh.read()

    def test_pinned_image_and_offline_build(self) -> None:
        self.assertRegex(self.wf, r"IMAGE: golang@sha256:[0-9a-f]{64}")
        self.assertIn("--network none", self.wf)
        self.assertIn("GOPROXY=off", self.sh)
        self.assertIn("GOTOOLCHAIN=local", self.sh)
        self.assertIn("go mod verify", self.sh)

    def test_pr_bound_packages_and_separate_keeper(self):
        pr = self.wf.split("  pull_request:\n")[1].split("  workflow_dispatch:")[0]
        paths = re.findall(r"^      - '([^']+)'$", pr, re.M)
        for path in ("internal/compiler/public_sweep.go", "internal/business/business.go",
                     "cmd/homenet/main.go", "cmd/homenet-access/main.go", "cmd/homenet-keeper/main.go",
                     "packaging/homenet/build-ipk.sh", "packaging/homenet-access/Makefile",
                     "scripts/check-core-size.sh", "scripts/size_limits.py", "scripts/size-limits.conf",
                     "scripts/build-rule-keeper.sh", "scripts/check-keeper.sh", "scripts/audit-release.py",
                     "homenet-web/www/app.js", "go.mod", "go.sum"):
            self.assertTrue(any(fnmatchcase(path, pattern) for pattern in paths), path)
        self.assertIn('ACCESS_PACKAGE_PINS="$access_pins" sh scripts/build-core.sh', self.sh)
        self.assertIn('sh scripts/check-core-size.sh', self.sh)
        self.assertIn('if [ "$GITHUB_EVENT_NAME" = pull_request ] ||', self.wf)
        section = self.wf.split('name: Build A and B offline')[1].split("name: A == B")[0]
        for marker in ('--network none', 'sh scripts/build-rule-keeper.sh /keeper',
                       'cmp A/keeper/keeper.sha256 B/keeper/keeper.sha256',
                       'cmp "A/keeper/rule-keeper-$arch" "B/keeper/rule-keeper-$arch"',
                       'sh scripts/check-keeper.sh /tmp/A/keeper /tmp/A/out', 'test_size_limits.py'):
            self.assertIn(marker, section)
        smoke = section.split('tar -cf - src.tar A/keeper A/out |')[1]
        self.assertIn('--network none', smoke)
        self.assertIn('--read-only --cap-drop ALL --security-opt no-new-privileges', smoke)
        self.assertNotIn('--privileged', smoke)
        self.assertNotIn(' -v ', smoke)
        self.assertNotIn('--mount', smoke)
        self.assertNotIn('GH_TOKEN', section)
        self.assertNotIn("keeper", self.sh)
        self.assertNotIn("keeper", self.wf.split("name: A == B")[1])
        self.assertIn('persist-credentials: false', self.wf)

    def test_two_builds_must_match(self) -> None:
        self.assertRegex(self.wf, r"for n in A B")
        self.assertIn('cmp "A/out/$f" "B/out/$f"', self.wf)
        self.assertIn('cmp "pub/$f" "A/out/$f"', self.wf)
        self.assertIn('--package-details "$RUNNER_TEMP/package-details.json"', self.wf)
        self.assertIn('runner.temp }}/package-details.json', self.wf)
        self.assertNotIn('package-details.json', self.wf.split("\n  draft:\n")[1])

    def test_public_release_requires_matching_build(self):
        self.assertEqual(self.wf.count('sha256sum sha256sums; cat sha256sums'), 2)
        draft = self.wf.split("\n  draft:\n")[1]
        self.assertLess(draft.index('cmp - ../proof/build-proof.txt'), draft.index('gh release create'))
        audit = Path(WF).with_name("audit-published.yml").read_text()
        self.assertNotIn("!github.event.release.prerelease", audit)
        self.assertIn("(-rc[.][1-9][0-9]*)?", audit)
        self.assertIn('args=(--match-build "$GITHUB_SHA")', audit)
        self.assertIn('"${args[@]}"', audit)

    def test_offline_builds_fail_independently(self):
        section = self.wf.split("name: Build A and B offline")[1].split("name: A == B")[0]
        for marker in ('--network none', 'src.tar:/src.tar:ro', 'gomod:/gomod:ro',
                       '$t/$n/out:/out', 'pids+=("$!")', 'wait "$pid" || status=1', 'exit "$status"'):
            self.assertIn(marker, section)
        self.assertNotIn('/tmp/go-build:', section)
        self.assertIn('--notes-file changes.txt', self.wf)
        self.assertNotIn('release_notes.py', self.wf.split("\n  draft:\n")[1])

    def test_draft_matches_release_inputs(self):
        root = Path(ROOT)
        v = (root / "VERSION").read_text().strip()
        suffixes = ["x86_64", "aarch64_cortex-a53", "aarch64_cortex-a53_neon-vfpv4", "aarch64_generic"]
        files = [f"{pkg}_{v}-1_{a}.ipk" for pkg in ("homenet", "homenet-access") for a in suffixes]
        files.extend([f"homenet-web_{v}-1_all.ipk", f"luci-app-homenet_{v}-1_all.ipk",
                      "THIRD_PARTY_NOTICES.md", "LICENSE"])
        def draft(names):
            return release_notes.render(root, "example/project", "".join("0" * 64 + "  " + n + "\n" for n in names))
        text = draft(files)
        if "-rc." in v:
            for other in ("~rc", ".rc"):
                with self.assertRaises(ValueError):
                    draft([f.replace("-rc.", other) for f in files])
        for arch in suffixes:
            self.assertIn(arch, text)
        self.assertNotIn("](docs/", text)
        self.assertIn(f"/example/project/blob/v{v}/docs/getting-started.md", text)
        self.assertIn("GPL-3.0-or-later", text)
        for missing in ("LICENSE", f"homenet-access_{v}-1_x86_64.ipk", f"homenet-web_{v}-1_all.ipk"):
            with self.assertRaises(ValueError):
                draft([n for n in files if n != missing])

    def test_note_paths_and_anchors_in_crlf_source(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "guide.md").write_bytes("# 安装\r\n".encode())
            def changes(target):
                log = f"## 8.0.0\r\n\r\n- [文档]({target})\r\n## 7.0.0\r\n- older\r\n"
                (root / "CHANGELOG.md").write_bytes(log.encode())
                return release_notes.link_changes(root, "8.0.0", "https://example.org/v8/")
            self.assertEqual(changes("guide.md#安装"), "- [文档](https://example.org/v8/guide.md#安装)")
            for target in ("missing.md", "guide.md#missing", "../guide.md", "file:///tmp/guide"):
                with self.assertRaises(ValueError):
                    changes(target)

    def test_never_publishes(self) -> None:
        creates = re.findall(r"gh release create[^\n]*", self.wf)
        self.assertEqual(len(creates), 1)
        self.assertIn("--draft", creates[0])
        self.assertIn('if [[ "$TAG" == *-rc.* ]]; then flags=(--prerelease --latest=false)', self.wf)
        self.assertIn('"${flags[@]}"', creates[0])
        self.assertNotIn("gh release edit", self.wf)
        self.assertNotIn("--draft=false", self.wf)
        self.assertRegex(self.wf, r"permissions:\n  contents: read")

    def test_all_router_packages_built(self) -> None:
        for arch in ("aarch64_cortex-a53", "aarch64_generic", "aarch64_cortex-a53_neon-vfpv4", "x86_64"):
            self.assertIn("build-ipk.sh " + arch, self.sh)
        self.assertIn("homenet-web && sh build-ipk.sh", self.sh)
        self.assertIn("luci-app-homenet && sh build-ipk.sh", self.sh)
        self.assertIn('PKG_RELEASE=1 sh packaging/homenet-access/build-ipk.sh "$arch"', self.sh)
        access_build = Path(__file__).resolve().parents[1] / "packaging/homenet-access/build-ipk.sh"
        self.assertIn('rel=${PKG_RELEASE:-0}', access_build.read_text(encoding="utf-8"))
        self.assertIn("audit-release.py --local A/out", self.wf)


if __name__ == "__main__":
    unittest.main()
