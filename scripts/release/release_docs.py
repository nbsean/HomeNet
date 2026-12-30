# SPDX-License-Identifier: GPL-3.0-or-later
"""Render release-owned Markdown blocks in memory. No network or checkout writes."""
from __future__ import annotations

import json
import re
from pathlib import Path

from scripts.packages import catalog as registry

PACKAGES = ("packaging/homenet", "homenet-web", "luci-app-homenet")
DOCS = "https://github.com/nbsean/HomeNet-docs/blob/main/docs/"
INSTALL = ("README.md", "README.en.md")


def block(text, name, value):
    start = f"<!-- release:{name} -->"
    end = f"<!-- /release:{name} -->"
    before, _, rest = text.partition(start)
    content, stop, after = rest.partition(end)
    if (not stop or text.count(start) != 1 or text.count(end) != 1
            or "<!-- release:" in content or "<!-- /release:" in content):
        raise ValueError(f"Missing, duplicate or nested document markers: {name}")
    return f"{before}{start}\n\n{value}\n\n{end}{after}"


def install_block(root, packages, version, path):
    english = path == "README.en.md"
    rows = []
    for name in registry.BACKENDS:
        backend = registry.backend(name)
        example = [a.filename for a in registry.matrix(version)
                   if a.backend == name and a.arch in ("x86_64", backend.INDEPENDENT)
                   and a.description["source"] in packages]
        if len(example) != len(packages):
            raise ValueError("Incomplete package example")
        label = backend.FORMAT
        if hasattr(backend, "GUIDE"):
            label = f"[{label}]({DOCS}{backend.GUIDE})"
        rows.append(f"- **{label}** (`{name}`) · " + ", ".join(f"`{a}`" for a in backend.ARCHES))
        rows.append(f"  - `{registry.bundle(name, 'x86_64', version)}`")
        if name == "apk":
            rows.append(f"  - `homenet-v{version}-audit.tar`")
    text = ("For offline setup on x86_64, pick one group below. Copy those files and `sha256sums` from the same release to `/mnt/new`. Choose the matching archive for other CPUs. Leave the files intact.\n\n"
            "Each router bundle includes the core, Web, LuCI and optional Access. For APK, the installer also reads `payloads.tsv` from the audit archive and checks its built-in key, `homenet.pub`. Both `--offline` and `--previous` still accept older loose packages.\n\n"
            "Set `NEW_SUM` to the SHA-256 of `sha256sums` from a trusted record. Check the package selection, then remove `--dry-run` to verify and install." if english else
            "离线安装以 x86_64 为例。只选下面一组，把同版 `sha256sums` 和列出的文件原样放到 `/mnt/new`。其他机型请换成对应架构的包，不用解压。\n\n"
            "路由器包里有主程序、Web、LuCI 和可选的 Access。安装 APK 时，脚本会从 `-audit.tar` 结尾的文件读取 `payloads.tsv`，并核对内置公钥 `homenet.pub`。旧版散包仍可用于 `--offline` 和 `--previous`。\n\n"
            "把 `NEW_SUM` 设为你事先核实的清单文件 `sha256sums` 的 SHA-256。先看选包结果，确认后去掉 `--dry-run` 才会校验并安装。")
    return text + "\n\n" + "\n".join(rows) + (
        f'\n\n```sh\nsh install-openwrt.sh --version v{version} --offline /mnt/new "$NEW_SUM" --dry-run\n```')


def documentation(root, packages, version):
    outputs = {}
    acl = json.loads((root / "contracts/acl-groups.json").read_bytes())
    contract = acl["x-contract-version"]
    if type(contract) is not int or contract < 1:
        raise ValueError("Invalid ACL contract version")
    for path in INSTALL:
        text = (root / path).read_text(encoding="utf-8")
        text = block(text, "install", install_block(root, packages, version, path))
        text, count = re.subn(r"(?<=--version v)\d+\.\d+\.\d+(?:-rc\.\d+)?", version, text)
        if not count:
            raise ValueError(f"Expected an installer tag in {path}")
        text, count = re.subn(r"(?<=契约 )\d+|(?<=Contract )\d+", str(contract), text)
        if not count:
            raise ValueError(f"Missing contract reference in {path}")
        title = "功能版本" if path == "README.md" else "Feature availability"
        text = block(text, "version", f"**v{version}** · [{title}]({DOCS}homenet-web.md#feature-versions)")
        outputs[path] = text.encode()
    return outputs
