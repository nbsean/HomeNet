#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
"""Compare audited packages from the same offline build environment."""
from __future__ import annotations

import argparse
import hashlib
import sys
import json
import os
from pathlib import Path
import re
import statistics
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[2]
VERSION = re.compile(r"(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)", re.ASCII)
TASKS = ("sync", "list", "audit_v4")
sys.path.insert(0, str(ROOT))
from scripts.packages import bundles, catalog
from scripts.ci.size_limits import package_limits, limits


def check(ok, why):
    if not ok:
        raise ValueError(why)


def stable(version, tags):
    base, sep, rc = version.partition("-rc.")
    check(VERSION.fullmatch(base) and (not sep or re.fullmatch("[1-9][0-9]*", rc)), "invalid VERSION")
    def key(v):
        return tuple(map(int, v.split(".")))
    candidates = [t[1:] for t in tags if t.startswith("v") and VERSION.fullmatch(t[1:])
                  and (key(t[1:]) < key(base) or (not sep and t[1:] == base))]
    return "v" + max(candidates, key=key) if candidates else ""


def read_build(folder, exe, version=catalog.VERSION):
    # This runs after the full package and license audit, never on downloads.
    hashes = {}
    for line in (folder / "sha256sums").read_text().splitlines():
        digest, name = line.split("  ")
        check(name not in hashes, "duplicate manifest entry")
        hashes[name] = digest
    if any(name.endswith(".tar") for name in hashes):
        with bundles.unpacked(folder, version) as flat:
            return measure(flat, exe, version)
    return measure(folder, exe, version, hashes)


def measure(folder, exe, version, hashes=None):
    sizes = {}
    for asset in catalog.matrix(version):
        pkg, arch, name = asset.package, asset.arch, asset.filename
        path = folder / name
        check(path.is_file() and not path.is_symlink() and 0 < path.stat().st_size <= 16 << 20, "invalid package")
        raw = path.read_bytes()
        if hashes is not None:
            check(hashlib.sha256(raw).hexdigest() == hashes.get(name), "package checksum mismatch")
        sizes[f"{pkg} {arch} {catalog.backend(asset.backend).FORMAT}"] = len(raw)
        if arch not in ("x86_64", "aarch64_generic") and pkg != "homenet-web":
            continue
        files = asset.handler.inspect(asset, path)[0]
        if pkg == "homenet-web":
            size = sum(len(v) for k, (_, _, v) in files.items() if k.startswith("usr/share/homenet/www/"))
            check(size > 0, "missing web assets")
            sizes["Web www"] = size
        else:
            binary = files["usr/bin/" + pkg][2]
            sizes[f"{pkg} {'arm64' if arch == 'aarch64_generic' else arch}"] = len(binary)
            if pkg == "homenet" and arch == "x86_64":
                exe.write_bytes(binary)
                exe.chmod(0o700)
    return {"version": version, "bytes": sizes}


def package_budget(name):
    if name.startswith("homenet ") and len(name.split()) == 3:
        return "HOMENET_" + name.split()[-1] + "_MAX"
    return ""


def stats(data):
    check(len(data) == 20 and all(type(x) is int and 0 < x < 10**9 for x in data), "invalid samples")
    return {"median": statistics.median(data), "p95": sorted(data)[18], "max": max(data)}


def summarize(builds, run):
    check(re.fullmatch("[a-f0-9]{64}", run["fixture"]), "invalid fixture hash")
    for group, build in builds.items():
        points = run["samples"][group]
        check(len(points) == len(TASKS), "incomplete benchmark")
        build["tasks"] = {k: {"time_us": stats(p["us"]), "rss_kib": stats(p["rss"])}
                          for k, p in zip(TASKS, points)}
    return {"schema": 1, "pairs_per_task": 20, "fixture_sha256": run["fixture"],
            "platform": "linux/amd64", **builds}


def markdown(report, caps):
    current, old = report["current"], report.get("previous")
    prev = "v" + old["version"] if old else "无历史基线"
    lines = [f"## 发布对照 · {prev} → v{current['version']}", "",
             "| 项目 | 上版 B | 本版 B | 变化 B | 硬上限余量 B |", "|---|---:|---:|---:|---:|"]
    for k, n in current["bytes"].items():
        prior = old["bytes"].get(k) if old else None
        cap = ("WWW_SHIPPED_CAP" if k == "Web www" else
               package_budget(k) if package_budget(k) else
               "GO_BIN_HARD" if k in ("homenet arm64", "homenet x86_64") else "")
        slack = f"{caps[cap]-n:,}" if cap else "—"
        diff = f"{n-prior:+,}" if prior is not None else "—"
        lines.append(f"| {k} | {prior if prior is not None else '—'} | {n} | {diff} | {slack} |")
    # Use the verified previous build when available. Keep an offline
    # fallback for the first release and size-gate.sh without tag history.
    for key, value in current["bytes"].items():
        if key == "homenet x86_64":
            if value > caps["GO_BIN_WARN_AMD64"]:
                lines += ["", f"x86_64 主程序超过增长预警线 {caps['GO_BIN_WARN_AMD64']:,} B。"]
            budget = "GO_BIN_HARD"
        elif key == "Web www":
            budget = "WWW_SHIPPED_CAP"
        elif package_budget(key):
            budget = package_budget(key)
        else:
            continue
        if caps[budget] - value < caps["WARN_FREE_BYTES"]:
            lines += ["", f"{key} 剩余空间低于 {caps['WARN_FREE_BYTES']:,} B。"]
    warn = caps["GO_BIN_WARN_ARM64"]
    if old:
        warn = old["bytes"]["homenet arm64"] + caps["WARN_FREE_BYTES"]
        if warn != caps["GO_BIN_WARN_ARM64"]:
            lines += ["", f"ARM64 离线预警线与上版不一致，发布对照按 {warn:,} B 预警。"]
    if current["bytes"]["homenet arm64"] > warn:
        lines += ["", "ARM64 主程序超过预警线。"]
    lines += ["", "同机 Linux x86_64 离线测试，每项预热 2 次后取 20 次，按上版 → 本版显示。耗时和内存只用于观察，不代替实机验收。", "",
              "| 任务 | 中位 ms | P95 ms | 峰值内存中位 KiB | 最高 KiB |", "|---|---:|---:|---:|---:|"]
    for task in TASKS:
        cells = []
        for unit, field in (("time_us", "median"), ("time_us", "p95"), ("rss_kib", "median"), ("rss_kib", "max")):
            def fmt(b):
                if not b:
                    return "—"
                n = b["tasks"][task][unit][field]
                return f"{n/1000:.2f}" if unit == "time_us" else f"{n:g}"
            cells.append(fmt(old) + " → " + fmt(current))
        lines.append("| " + " | ".join([task] + cells) + " |")
    return "\n".join(lines + ["", "合成配置 SHA-256 " + report["fixture_sha256"], ""])


def save(path, text):
    data = text.encode()
    if not path.exists() or path.read_bytes() != data:
        path.write_bytes(data)


def base_tag(version, root=ROOT):
    def tags(option, ref):
        return subprocess.check_output(["git", "tag", option, ref, "-l", "v*"],
                                       cwd=root, text=True).splitlines()

    # Only consider reachable tags on the checkout and origin/main.
    candidates = set(tags("--merged", "HEAD"))
    main = "refs/remotes/origin/main"
    if subprocess.run(["git", "show-ref", "--verify", "--quiet", main], cwd=root).returncode == 0:
        candidates.update(tags("--merged", main))
    if "v" + version in tags("--points-at", "HEAD"):
        candidates.discard("v" + version)
    return stable(version, candidates)


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--base-tag", action="store_true")
    p.add_argument("--current", type=Path)
    p.add_argument("--previous", type=Path)
    p.add_argument("--previous-tag")
    p.add_argument("--output", type=Path)
    args = p.parse_args()
    version = (ROOT / "VERSION").read_text().strip()
    if args.base_tag:
        print(base_tag(version))
        return
    if not args.current or not args.output:
        p.error("expected --current and --output")
    with tempfile.TemporaryDirectory() as tmp:
        work = Path(tmp)
        builds = {"current": read_build(args.current, work / "current")}
        check(builds["current"]["version"] == version, "wrong package version")
        if args.previous:
            base = args.previous_tag or base_tag(version)
            check(base and stable(version, [base]) == base, "invalid comparison version")
            builds["previous"] = read_build(args.previous, work / "previous", base[1:])
        subprocess.run(["go", "test", "-count=1", "-run", "^TestReleaseSample$", "./internal/compiler"],
                       cwd=ROOT, env=dict(os.environ, HOMENET_RELEASE_BENCH=tmp, CGO_ENABLED="0",
                                          GOTOOLCHAIN="local", GOPROXY="off", GOFLAGS="-mod=readonly"),
                       check=True, timeout=180)
        result = summarize(builds, json.loads((work / "samples.json").read_bytes()))
    caps = limits()
    for name in catalog.BACKENDS:
        caps["HOMENET_" + catalog.backend(name).FORMAT + "_MAX"] = package_limits(name)
    summary = markdown(result, caps)
    args.output.mkdir(parents=True, exist_ok=True)
    save(args.output / "metrics.json", json.dumps(result, indent=2, sort_keys=True) + "\n")
    save(args.output / "metrics.md", summary)


if __name__ == "__main__":
    main()
