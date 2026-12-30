#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
"""Audit the attachments of one published release."""
from __future__ import annotations

import argparse
from contextlib import contextmanager, nullcontext
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile


sys.path.insert(0, str(Path(__file__).resolve().parents[2]))
from scripts.packages import bundles, catalog
from scripts.packages.build import PRIVATE, inspect, evidence, inventory, pin, sha
from scripts.release.prepare import installers
from scripts.ci.size_limits import limits, package_limits


def output(*args):
    return subprocess.check_output(args)


def require(condition, message):
    if not condition:
        raise ValueError(message)


EVIDENCE = {"stdlib-arm64.txt", "stdlib-amd64.txt", "router-binaries.txt",
            "go-version.txt", "mod-verify.txt", "changes.txt", "unsigned.txt"}


def checksums(path):
    result = {}
    for line in path.read_text(encoding="ascii").splitlines():
        digest, name = line.split("  ")
        require(name not in result, "Duplicate checksum entry")
        require(re.fullmatch("[0-9a-f]{64}", digest), "Invalid checksum")
        result[name] = digest
    return result


def unique_fields(pairs):
    fields = dict(pairs)
    require(len(fields) == len(pairs), "Duplicate release proof field")
    return fields


def verify_release_proof(folder, tag, manifest, local):
    from scripts.packages.apk import inputs

    proof = json.loads((folder / "release-proof.json").read_bytes(), object_pairs_hook=unique_fields)
    require(isinstance(proof, dict) and set(proof) == {"tag", "commit", "key_sha256", "signed", "unsigned"},
            "Invalid release proof fields")
    commit = proof["commit"]
    require(isinstance(commit, str) and (re.fullmatch("[0-9a-f]{40}", commit) or (local and not commit)),
            "Invalid release proof commit")
    expected = (os.environ.get("HN_BUILD_COMMIT") if local else
                output("git", "rev-parse", f"refs/tags/{tag}^{{commit}}").decode().strip())
    require((local and not expected) or commit == expected, "Release proof commit mismatch")

    if local and not commit and os.environ.get("HN_APK_KEYS"):
        # Local smoke builds use one disposable public key supplied out of band.
        keys = list(Path(os.environ["HN_APK_KEYS"]).glob("*.pub"))
        require(len(keys) == 1, "Expected one trusted local APK public key")
        key = keys[0]
        require(key.is_file() and not key.is_symlink(), "Missing trusted APK public key")
    else:
        key = inputs.trusted()
    trusted = key.read_bytes()
    require((folder / "homenet.pub").read_bytes() == trusted, "Untrusted APK public key")
    require(proof["tag"] == tag and proof["key_sha256"] == sha(trusted), "Release tag or key mismatch")
    signed = {a.filename: manifest[a.filename] for a in catalog.matrix(tag[1:]) if a.backend == "apk"}
    require(proof["signed"] == signed, "Signed APK digests differ from release proof")
    unsigned = proof["unsigned"]
    require(isinstance(unsigned, dict) and set(unsigned) == set(signed)
            and all(isinstance(d, str) and re.fullmatch("[0-9a-f]{64}", d) for d in unsigned.values()),
            "Invalid unsigned APK digests")
    source = folder / "unsigned.txt"
    if local and source.exists():
        require(source.is_file() and not source.is_symlink() and checksums(source) == unsigned,
                "Unsigned APK digests differ from build evidence")
    return trusted


@contextmanager
def isolated_keys(trusted):
    # The native verifier trusts every key in --keys-dir. Expose only the checked bytes.
    with tempfile.TemporaryDirectory() as keys:
        (Path(keys) / "homenet.pub").write_bytes(trusted)
        previous = os.environ.get("HN_APK_KEYS")
        os.environ["HN_APK_KEYS"] = keys
        try:
            yield
        finally:
            if previous is None:
                os.environ.pop("HN_APK_KEYS", None)
            else:
                os.environ["HN_APK_KEYS"] = previous


def package_difference(before, after):
    if before["data"]["files"] != after["data"]["files"]:
        return "installed files, links or permissions changed"
    if before["control"]["files"] != after["control"]["files"]:
        return "package control or installation hooks changed"
    if any(before[k]["times"] != after[k]["times"] for k in ("data", "control")):
        return "installed files and hooks match; archive timestamps differ"
    return "installed files and hooks match; outer packaging or compression differs"


def explain_build(proof, saved, current):
    # Supporting details are diagnostic only. A byte mismatch always fails.
    if not saved.is_file() or not current:
        return
    try:
        old = json.loads(saved.read_bytes())
        if old["manifest"] != proof.splitlines()[2].split()[0].decode("ascii"):
            return
        for package, after in sorted(current.items()):
            before = old["packages"].get(package)
            if before and before["sha256"] != after["sha256"]:
                print(f"{package}: {package_difference(before, after)}")
    except (ValueError, IndexError, KeyError, TypeError, AttributeError, OSError):
        print("Build details unavailable")


def verify_proof(folder, tag, commit, proof):
    """The authenticated manifest binds every payload, including both licenses."""
    manifest = (folder / "sha256sums").read_bytes()
    digest = hashlib.sha256(manifest).hexdigest()
    expected = f"{tag}\n{commit}\n{digest}  sha256sums\n".encode("ascii") + manifest
    require(proof == expected, "Tag, commit or attachments differ from the verified build")


def match_build(repo, tag, commit, folder, details=None):
    require(re.fullmatch("[0-9a-f]{40}", commit), "Invalid commit")
    require(output("git", "rev-parse", f"refs/tags/{tag}^{{commit}}").decode().strip() == commit,
            "Published tag moved")
    runs = json.loads(output("gh", "run", "list", "-R", repo, "--workflow", "release.yml",
                             "--event", "push", "--commit", commit, "--limit", "50",
                             "--json", "databaseId,headSha,headBranch,conclusion,event"))
    ids = [r["databaseId"] for r in runs if r["headSha"] == commit and r["headBranch"] == tag
           and r["event"] == "push" and r["conclusion"] == "success"]
    require(len(ids) == 1 and type(ids[0]) is int, "Expected one successful build of the exact tag")
    with tempfile.TemporaryDirectory() as dest:
        subprocess.run(["gh", "run", "download", str(ids[0]), "-R", repo,
                        "-n", "build-proof-" + tag, "-D", dest], check=True)
        proof = (Path(dest) / "build-proof.txt").read_bytes()
        try:
            verify_proof(folder, tag, commit, proof)
        except ValueError:
            explain_build(proof, Path(dest) / "package-details.json", details)
            raise


def verify(repo, tag, folder, commit=None):
    release = json.loads(output("gh", "release", "view", tag, "-R", repo,
                                "--json", "tagName,isDraft,isPrerelease,assets"))
    require(release["tagName"] == tag and not release["isDraft"] and release["isPrerelease"] is ("-rc." in tag),
            "Published release type differs from tag")
    subprocess.run(["gh", "release", "download", tag, "-R", repo, "-D", str(folder)], check=True)
    details = {} if commit else None
    count = verify_files(folder, tag, release["assets"], details)
    if commit:
        match_build(repo, tag, commit, folder, details)
        print(f"{tag}: all {count} attachments match the offline builds at {commit}.")
    return count


def check_sizes(caps, packages, sizes, backend=None):
    for pkg, value in packages.items():
        remaining = package_limits(backend) - value
        require(value > 0 and remaining >= 0, "Size limit: " + pkg)
        print(f"SIZE {pkg}: {value} bytes ({remaining} bytes free)")
        if remaining < caps["WARN_FREE_BYTES"]:
            print(f"::warning::{pkg} has only {remaining} bytes of size headroom")
    for name, value in sizes.items():
        limit = caps["WWW_SHIPPED_CAP" if name == "www" else "GO_BIN_HARD"]
        require(0 < value <= limit, "Size limit: " + name)
        print(f"SIZE {name}: {value} bytes ({limit-value} bytes free)")
        if name != "www":
            warn = caps["GO_BIN_WARN_AMD64" if name == "x86_64" else "GO_BIN_WARN_ARM64"]
            if value > warn:
                print(f"::warning::{name} stripped {value} B exceeds the warning line {warn} B")
        if name in ("www", "x86_64") and limit - value < caps["WARN_FREE_BYTES"]:
            print(f"::warning::{name} has only {limit-value} bytes of size headroom")


def verify_files(folder, tag, published=None, details=None):
    local = published is None
    require(re.fullmatch(r"v(0|[1-9][0-9]*)([.](0|[1-9][0-9]*)){2}(-rc[.][1-9][0-9]*)?", tag), "Invalid tag")
    version = tag[1:]
    expected = set(catalog.assets(version))
    licenses = ("LICENSE", "THIRD_PARTY_NOTICES.md")
    if local:
        assets = {p.name: None for p in folder.iterdir() if p.name not in EVIDENCE}
    else:
        assets = {a["name"]: a for a in published}
        require(len(assets) == len(published), "Duplicate attachment")
    require(set(assets) == expected | {"sha256sums"}, "Unexpected attachment inventory")
    for name in assets:
        p = folder / name
        require(p.is_file() and not p.is_symlink() and 0 < p.stat().st_size <= 32 << 20, name)
    manifest = checksums(folder / "sha256sums")
    require(set(manifest) == expected, "Incomplete checksum manifest")
    for name, asset in assets.items():
        data = (folder / name).read_bytes()
        digest = hashlib.sha256(data).hexdigest()
        if not local:
            require(len(data) == asset["size"] and "sha256:" + digest == asset["digest"], name)
        if name in expected:
            require(digest == manifest[name], name)
    for name, data in installers(catalog.ROOT).items():
        require((folder / name).read_bytes() == data and not PRIVATE.search(data), name)
    with bundles.unpacked(folder, version) as flat:
        for name in licenses:
            original = ((catalog.ROOT / name).read_bytes() if local else
                        output("git", "show", f"refs/tags/{tag}:{name}"))
            require((flat / name).read_bytes() == original, name)
        for cpu, machine in (("amd64", 62), ("arm64", 183)):
            data = (flat / ("homenet-serve_linux_" + cpu)).read_bytes()
            require(not PRIVATE.search(data) and data[:6] == b"\x7fELF\x02\x01" and
                    int.from_bytes(data[18:20], "little") == machine, "Invalid server: " + cpu)
        inner = {a.filename: sha((flat / a.filename).read_bytes()) for a in catalog.matrix(version)}
        keys = nullcontext()
        if "apk" in catalog.BACKENDS:
            (flat / "homenet.pub").write_bytes((folder / "homenet.pub").read_bytes())
            if local and (folder / "unsigned.txt").exists():
                source = folder / "unsigned.txt"
                require(source.is_file() and not source.is_symlink(), "Invalid build evidence")
                (flat / source.name).write_bytes(source.read_bytes())
            keys = isolated_keys(verify_release_proof(flat, tag, inner, local))
        with keys:
            verify_packages(flat, version, inner, details)
    return len(assets)


def verify_packages(folder, version, manifest, details):
    rows, pins, binaries = [], "", {}
    caps = limits()
    for asset in catalog.matrix(version):
        name = asset.filename
        path = folder / name
        files, scripts, installed, times, stamps = inspect(asset, path)
        rows.append(inventory(asset, files, scripts))
        if details is not None:
            details[name] = evidence(asset, files, scripts, installed, times, stamps, manifest[name])
        if asset.package == "homenet-access":
            pins += pin(asset, path, files, installed)
        if asset.description["binary"]:
            binary = files["usr/bin/" + asset.package][2]
            key = asset.package, asset.cpu
            require(binaries.setdefault(key, sha(binary)) == sha(binary), "Binary differs between formats or aliases")
            machine = 62 if asset.cpu == "amd64" else 183
            require(binary[:6] == b"\x7fELF\x02\x01" and int.from_bytes(binary[18:20], "little") == machine,
                    "Invalid binary architecture: " + name)
            if asset.package == "homenet":
                require(binary.count(pins.encode() + b"\0") == 1, "Companion pins mismatch: " + name)
                check_sizes(caps, {name: path.stat().st_size}, {asset.arch: len(binary)}, asset.backend)
        if asset.package == "homenet-web":
            size = sum(len(v) for p, (_, _, v) in files.items() if p.startswith("usr/share/homenet/www/"))
            check_sizes(caps, {}, {"www": size})
    require((folder / "payloads.tsv").read_bytes() == "".join(rows).encode(), "Payload inventory mismatch")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("repo", nargs="?")
    parser.add_argument("tag", nargs="?")
    parser.add_argument("--local", type=Path, help="Audit an offline release build against VERSION")
    parser.add_argument("--match-build", help="Also require the tag build proof for this commit")
    parser.add_argument("--package-details", type=Path, help="Save diagnostic hashes beside the CI build proof")
    args = parser.parse_args()
    if args.package_details and not args.local:
        parser.error("--package-details requires --local")
    if args.local:
        tag = "v" + (Path(__file__).resolve().parents[2] / "VERSION").read_text().strip()
        details = {} if args.package_details else None
        count = verify_files(args.local, tag, details=details)
        if args.package_details:
            manifest = hashlib.sha256((args.local / "sha256sums").read_bytes()).hexdigest()
            with args.package_details.open("x", encoding="utf-8") as dst:
                json.dump({"manifest": manifest, "packages": details}, dst, sort_keys=True)
        print(f"Local {tag}: {count} attachments verified")
        return
    if not args.repo or not args.tag:
        parser.error("expected REPO TAG or --local DIRECTORY")
    require(re.fullmatch(r"v(0|[1-9][0-9]*)([.](0|[1-9][0-9]*)){2}(-rc[.][1-9][0-9]*)?", args.tag), "Expected a version tag")
    with tempfile.TemporaryDirectory() as work:
        count = verify(args.repo, args.tag, Path(work), args.match_build)
    print(f"{args.tag}: {count} attachments verified, including checksums and licenses.")


if __name__ == "__main__":
    main()
