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
        rows.extend(f"  - `{filename}`" for filename in example)
    text = ("Offline example for x86_64. Choose one format and the exact device architecture. "
            "Include `sha256sums` and `payloads.tsv`. Set `NEW_SUM` to the independently verified SHA-256 "
            "of the manifest. For APK, the installer verifies its embedded `homenet.pub` against a pinned SHA-256. "
            "Review the dry run before removing `--dry-run`." if english else
            "以下是 x86_64 的离线示例。选择与设备架构和包管理器匹配的一组文件，另备 `sha256sums` 与 `payloads.tsv`。"
            "将独立核实的清单 SHA-256 赋给 `NEW_SUM`。安装 APK 时，安装器自动核对内置公钥 `homenet.pub` 的 SHA-256，无需手动导入。先核对预演结果，再去掉 `--dry-run`。")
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
