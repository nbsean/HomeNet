#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
"""Render the draft from the audited manifest and the tagged source tree."""
from __future__ import annotations

from pathlib import Path
import re
import sys
from urllib.parse import unquote

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT))
from scripts.packages.catalog import assets
from scripts.release.release_docs import DOCS, PACKAGES, install_block


def link_changes(root, version, base):
    log = (root / "CHANGELOG.md").read_text(encoding="utf-8")
    sections = re.findall(r"^## " + re.escape(version) + r"[ \t]*\n(.*?)(?=^## |\Z)", log, re.M | re.S)
    if len(sections) != 1 or not re.search(r"^- ", sections[0], re.M):
        raise ValueError("Missing or duplicate release notes for " + version)

    def link(match):
        target = match[1]
        if target.startswith("https://"):
            return match[0]
        path, _, fragment = target.partition("#")
        if not path:
            path = "CHANGELOG.md"
        doc = root / path
        if (not re.fullmatch(r"[\w./-]+", path) or ".." in path.split("/")
                or path.startswith("/") or not doc.resolve().is_relative_to(root.resolve()) or not doc.is_file()):
            raise ValueError("Invalid release note link: " + target)
        if fragment:
            headings = re.findall(r"^#{1,6} +(.+)$", doc.read_text(encoding="utf-8"), re.M)
            anchors = {re.sub(r"[^\w -]", "", h.strip().lower()).replace(" ", "-") for h in headings}
            if unquote(fragment) not in anchors:
                raise ValueError("Missing release note anchor: " + fragment)
        return "](" + base + path + ("#" + fragment if fragment else "") + ")"

    return re.sub(r"\]\(([^)]+)\)", link, sections[0].strip())


def render(root, repo, manifest):
    version = (root / "VERSION").read_text(encoding="utf-8").strip()
    if not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+(?:-rc\.[1-9][0-9]*)?", version) or not re.fullmatch(r"[\w.-]+/[\w.-]+", repo):
        raise ValueError("Invalid version or repository")
    base = f"https://github.com/{repo}/blob/v{version}/"
    changes = link_changes(root, version, base)
    guide = "README.md"
    block = install_block(root, PACKAGES, version, guide)
    if block not in (root / guide).read_text(encoding="utf-8"):
        raise ValueError("Update the generated installation guide")
    names = []
    for line in manifest.splitlines():
        match = re.fullmatch(r"[0-9a-f]{64}  ([A-Za-z0-9_.-]+)", line)
        if not match:
            raise ValueError("Malformed checksum manifest")
        names.append(match[1])
    if sorted(names) != sorted(assets(version)):
        raise ValueError("Release manifest differs from the package matrix")
    return f"""## HomeNet v{version}

### 本版更新

{changes}

### 安装与升级

1. 先备份原包、配置和凭据，确认还能从局域网登录。遇到同名包，先看[冲突处理]({DOCS}legacy-migration.md)，不要强制覆盖。换系统后请用新系统的包重装。
2. 下载本版[安装脚本](https://github.com/{repo}/releases/download/v{version}/install-openwrt.sh)和 `sha256sums`。对照可信记录核对清单本身的 SHA-256，再[照着清单检查脚本]({DOCS}getting-started.md)。刚刷好的设备可先用 `bootstrap-openclash.sh` 补依赖。
3. 在路由器上运行 `sh install-openwrt.sh --version v{version}`。升级兼容版本时加 `--protect DIR` 留好旧包和配置。只备份用 `--backup-only DIR`。
4. 打开 `http://<路由器 LAN 地址>:8090/`，预览现有配置或新建一份。保存并检查后，再确认生效。

需要 Tailscale 出口时先装系统 Tailscale，新装加 `--with-access`。已有同类接入包会一起升级。登录并发布出口后，在后台批准，再让客户端选用。

### 离线安装

{block}

### 其他下载和源码

- Linux 独立服务在 `homenet-serve-v{version}-linux.tar.gz`，含 amd64 和 arm64。
- `homenet-v{version}-audit.tar` 里有逐包清单、`release-proof.json` 和许可文件。下载全部附件后可运行 `sha256sum -c sha256sums`。另可核对[发布公钥]({base}packaging/apk/keys/homenet.pub)。
- 源码见标签 `v{version}` 和本页源码包。查看[构建脚本]({base}scripts/release/release-build.sh)、[GPL-3.0-or-later 许可]({base}LICENSE)和[第三方声明]({base}THIRD_PARTY_NOTICES.md)。"""


if __name__ == "__main__":
    print(render(ROOT, sys.argv[1], Path(sys.argv[2]).read_text(encoding="utf-8")))
