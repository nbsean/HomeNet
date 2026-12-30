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

请使用同批组件，先备份原包、配置和凭据，并确认能够恢复。跨系统升级需要在目标系统上使用对应格式重装。

从本版附件获取[安装脚本](https://github.com/{repo}/releases/download/v{version}/install-openwrt.sh)或 `bootstrap-openclash.sh`。先独立核验 `sha256sums` 的 SHA-256，再按清单校验脚本。自动选包请执行 `sh install-openwrt.sh --version v{version}`。`--backup-only DIR` 可独立留档现有配置文件。仅在已有兼容安装时使用 `--protect DIR` 保护升级。离线安装和续装请先阅读[安装指南]({DOCS}getting-started.md)。

{block}

若存在同名冲突包，请先保留独立管理通道，按[冲突包与恢复]({DOCS}legacy-migration.md)停止相关服务并卸载冲突包。不要强制覆盖。

新装可选 `--with-access`，需已安装系统 Tailscale。同类接入包随安装脚本升级。使用出口前请登录、发布并在后台批准，再由客户端选择。

### 校验、许可与源码

独立服务端使用 `homenet-serve-v{version}-linux.tar.gz`，含 amd64 和 arm64 程序及校验清单。审计归档 `homenet-v{version}-audit.tar` 收录逐包清单、签名证明和许可文件。

两轮离线构建先比对未签名包。接入包签名后，将其最终摘要写入主程序，再完成其余 APK 的比对和签名。下载全部附件后可运行 `sha256sum -c sha256sums`。请独立核对清单摘要和[发布公钥]({base}packaging/apk/keys/homenet.pub)，保留 `release-proof.json` 供复核。

本项目采用 GPL-3.0-or-later。详见 [LICENSE]({base}LICENSE) 和 [THIRD_PARTY_NOTICES.md]({base}THIRD_PARTY_NOTICES.md)。对应源码见标签 `v{version}` 及本页的源码压缩包，附[构建脚本]({base}scripts/release/release-build.sh)。"""


if __name__ == "__main__":
    print(render(ROOT, sys.argv[1], Path(sys.argv[2]).read_text(encoding="utf-8")))
