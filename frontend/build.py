#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
"""Build both clients from a digest-pinned archive, without the Go checkout."""
from __future__ import annotations

import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import zipfile

if __package__:
    from . import web
else:
    import web

PACKAGES = ("homenet-web", "luci-app-homenet")


def sha(data):
    return hashlib.sha256(data).hexdigest()


def consume(archive, expected, dest):
    if sha(archive.read_bytes()) != expected:
        raise ValueError("Archive digest mismatch")
    with zipfile.ZipFile(archive) as z:
        manifest = json.loads(z.read("manifest.json"))
        files = manifest["sha256"]
        if sorted(z.namelist()) != sorted([*files, "manifest.json"]):
            raise ValueError("Archive inventory mismatch")
        for name, digest in files.items():
            if not re.fullmatch(r"VERSION|services\.json|contracts/(?:README\.md|[a-z0-9_.-]+\.json)", name):
                raise ValueError("Unexpected archive member")
            data = z.read(name)
            if sha(data) != digest:
                raise ValueError("Member digest mismatch")
            path = dest / name
            path.parent.mkdir(exist_ok=True)
            with path.open("xb") as out:
                out.write(data)
            path.chmod(0o444)
    policy = manifest["compatibility"]
    if not policy or policy != json.loads((dest / "contracts/compatibility.json").read_bytes()):
        raise ValueError("Compatibility declaration mismatch")
    current = manifest["contract"]
    if (policy["configuration"] != 5 or policy["envelope"] != 1 or
            type(current) is not int or not 4 <= current <= 4 or
            any(policy[k] != [4, 4] for k in ("read", "write"))):
        raise ValueError("Unverified contract")
    return manifest


def verify_static(root, installed):
    rows = json.loads((root / "frontend/static.json").read_bytes())["files"]
    actual = {p.relative_to(installed).as_posix(): p for p in installed.rglob("*")
              if p.is_symlink() or not p.is_dir()}
    if len(rows) != len(actual) or set(actual) != {row["path"] for row in rows}:
        raise ValueError("Unexpected installed Web inventory")
    for row in rows:
        p = actual[row["path"]]
        if (not p.is_file() or p.is_symlink() or p.stat().st_mode & 0o777 != int(row["mode"], 8)
                or sha(p.read_bytes()) != row["sha256"]):
            raise ValueError("Unexpected mode or digest for " + row["path"])


def stage(source, out, package, version):
    # Exercise the real SDK install recipes with a minimal local rules.mk.
    with tempfile.TemporaryDirectory() as tmp:
        sdk = Path(tmp)
        (sdk / "rules.mk").touch()
        (sdk / "package.mk").write_text("""INSTALL_DIR = install -d
INSTALL_DATA = install -m 0644
INSTALL_CONF = install -m 0600
INSTALL_BIN = install -m 0755
LN = ln -s
""")
        recipe = """include Makefile
stage:
\t$(call Build/Prepare)
\t$(call Package/$(PKG_NAME)/install,$(DEST))
"""
        subprocess.run(["make", "-f", "-", "stage", "TOPDIR=" + tmp, "INCLUDE_DIR=" + tmp,
                        "PKG_BUILD_DIR=" + tmp + "/build", "HN_VERSION=" + version,
                        "HN_GENERATED_ROOT=" + str(out), "DEST=" + str(out / package / "installed")],
                       input=recipe, text=True, cwd=source / package, check=True)


def build(source, out, archive, digest, sdk_version):
    if out.exists() or out.is_relative_to(source):
        raise ValueError("Use a new output outside the frontend source")
    if not re.fullmatch(r"[0-9][0-9.a-z_~-]* [0-9]+ [0-9][0-9.a-z_~-]*", sdk_version):
        raise ValueError("Invalid SDK version tuple")
    out.mkdir()
    inputs = out / "inputs"
    inputs.mkdir()
    manifest = consume(archive, digest, inputs)
    services = (inputs / "services.json").read_bytes()
    if services != (source / web.WEB / "assets/services.json").read_bytes():
        raise ValueError("Service snapshot mismatch")
    web.build_web(source, out, services)
    for package in PACKAGES:
        stage(source, out, package, sdk_version)
    verify_static(source, out / web.WEB / "installed")
    www = out / web.WEB / "www"
    rows = json.loads((source / "frontend/static.json").read_bytes())["files"]
    if {p.name for p in www.iterdir()} != {Path(r["path"]).name for r in rows if r["mime"]}:
        raise ValueError("Generated Web inventory mismatch")
    for folder, limit in [(www, 491520), (out / web.WEB / "installed/usr/share/homenet/www", 483328)]:
        size = sum(p.stat().st_size for p in folder.iterdir())
        if not 0 < size <= limit:
            raise ValueError("Web size exceeded")
        print(folder, size)
    env = dict(os.environ, HN_GENERATED_ROOT=str(out), HN_CONTRACTS=str(inputs / "contracts"),
               HN_FRONTEND_STATIC=str(source / "frontend/static.json"),
               HN_STRIP_CHECKER=str(source / "scripts/ci/check-luci-strip.js"),
               HN_VERSION_FILE=str(inputs / "VERSION"))
    grants = json.loads((inputs / "contracts/acl-groups.json").read_bytes())
    for package in PACKAGES:
        spec = grants["packages"][package]
        acl = source / package / "root/usr/share/rpcd/acl.d" / (package + ".json")
        if spec["acl_file"] != acl.relative_to(source).as_posix():
            raise ValueError("ACL path mismatch")
        installed = out / package / "installed/usr/share/rpcd/acl.d" / acl.name
        expected = {}
        for group, rule in grants["groups"].items():
            rights = grants["package_extras"][package].get(group, {})
            rights.setdefault("ubus", {})[grants["object"]] = rule["methods"]
            expected[spec["group_names"][group]] = {"description": spec["descriptions"][group], rule["acl_mode"]: rights}
        if json.loads(installed.read_bytes()) != expected:
            raise ValueError("ACL grant mismatch")
    tests = sorted((source / web.WEB / "tests").glob("*.test.*"))
    tests.extend([source / web.WEB / "tests/ui/check-suite.test.cjs", source / "tests/js/luci_console.test.js"])
    subprocess.run(["node", "--test", *tests], env=env, cwd=source, check=True)
    subprocess.run(["python3", "-B", "-m", "unittest", "discover", "-s", "tests", "-p", "test_luci1_views_lua.py"], env=dict(env, REQUIRE_LUA="1"),
                   cwd=source, check=True)
    subprocess.run(["python3", "-B", "-m", "unittest", "test_luci1_controller_lua.TestLuci1ControllerLua"],
                   env=dict(env, REQUIRE_LUA="1"), cwd=source / "tests", check=True)
    subprocess.run(["python3", "-B", "-m", "unittest", "discover", "-s", "homenet-web/tests"],
                   env=dict(env, REQUIRE_NODE="1"), cwd=source, check=True)
    print("Frontend verified", manifest["commit"] or "local candidate", digest)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source", type=Path, required=True)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--archive", type=Path, required=True)
    parser.add_argument("--sha256", required=True)
    parser.add_argument("--sdk-version", required=True)
    args = parser.parse_args()
    build(args.source.resolve(), args.output.resolve(), args.archive, args.sha256, args.sdk_version)
