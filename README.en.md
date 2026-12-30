<div align="center">

# HomeNet

**Pick routes for your apps and check your OpenClash settings on OpenWrt.**

[![License](https://img.shields.io/github/license/nbsean/HomeNet?style=flat-square&color=blue)](LICENSE)
[![CI](https://img.shields.io/github/actions/workflow/status/nbsean/HomeNet/validate.yml?branch=main&style=flat-square&label=CI)](https://github.com/nbsean/HomeNet/actions/workflows/validate.yml)
[![OpenWrt](https://img.shields.io/badge/OpenWrt-25.12.7-00B5E2?style=flat-square)](https://openwrt.org/)
[![Go](https://img.shields.io/badge/Go-1.24%2B-00ADD8?style=flat-square&logo=go&logoColor=white)](go.mod)

[简体中文](README.md) · **English**

[Docs](https://github.com/nbsean/HomeNet-docs/blob/main/docs/index.md) · [Quick Start](#quick-start) · [Console Preview](#console-preview) · [Key Features](#key-features) · [Architecture](#architecture) · [Upgrading](#upgrading) · [Security & License](#security-and-backups)

<!-- release:version -->

**v1.0.0-rc.7** · [Feature availability](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md#feature-versions)

<!-- /release:version -->

</div>

<a id="quick-start"></a>

## Quick start

HomeNet runs alongside OpenClash and Mihomo. Add a subscription or your own nodes, then pick which apps use each connection. You can preview changes without editing YAML.

1. Start with OpenWrt 25.12.7 and `apk`. Have `curl`, [OpenClash and Mihomo](https://github.com/nbsean/HomeNet-docs/blob/main/docs/bootstrap-openclash.md) ready. Older firmware? Check the formats below. Back up packages, settings and credentials and make sure you can still log in locally.
2. Pick a [prerelease](https://github.com/nbsean/HomeNet/releases) with matching assets. Download `install-openwrt.sh` and `sha256sums`. [Verify the list and script](https://github.com/nbsean/HomeNet-docs/blob/main/docs/getting-started.md), then copy the script to your router. For an existing installation, read [Upgrading](#upgrading) first.
3. Connect over SSH. Use the tag you downloaded. Add `--dry-run` for a preview of the package selection.

```sh
sh install-openwrt.sh --version v1.0.0-rc.7
```

4. Open `http://<router LAN address>:8090/` or **Services → HomeNet** in LuCI 2. LuCI 1 links to the console. Preview your current OpenClash setup before adopting it, or start fresh with a subscription or a node. Check which apps would be blocked if a pool is empty. Save, check, then confirm to apply.

<details>
<summary>Offline installation, CPU types and keys</summary>

<!-- release:install -->

For offline setup on x86_64, pick one group below. Copy those files and `sha256sums` from the same release to `/mnt/new`. Choose the matching archive for other CPUs. Leave the files intact.

Each router bundle includes the core, Web, LuCI and optional Access. For APK, the installer also reads `payloads.tsv` from the audit archive and checks its built-in key, `homenet.pub`. Both `--offline` and `--previous` still accept older loose packages.

Set `NEW_SUM` to the SHA-256 of `sha256sums` from a trusted record. Check the package selection, then remove `--dry-run` to verify and install.

- **APK** (`apk`) · `aarch64_cortex-a53`, `aarch64_generic`, `x86_64`
  - `homenet-v1.0.0-rc.7-openwrt-apk-x86_64.tar`
  - `homenet-v1.0.0-rc.7-audit.tar`
- **[IPK](https://github.com/nbsean/HomeNet-docs/blob/main/docs/legacy-opkg.md)** (`opkg`) · `aarch64_cortex-a53`, `aarch64_generic`, `aarch64_cortex-a53_neon-vfpv4`, `x86_64`
  - `homenet-v1.0.0-rc.7-openwrt-ipk-x86_64.tar`

```sh
sh install-openwrt.sh --version v1.0.0-rc.7 --offline /mnt/new "$NEW_SUM" --dry-run
```

<!-- /release:install -->

The installer checks the [APK key](packaging/apk/keys/homenet.pub) without changing system trust. Stop on a signature error. Key SHA-256 is `2b9d3ca5296e156fd4d6e2fd977ffc379792f44b249d469995dc0a9ea8c836b3`.

OpenWrt 24.10.8 and 23.05 have limited compatibility testing. Check vendor patches and CPU support. No armv7 or mipsel builds. Mihomo at `/etc/openclash/core/clash_meta` needs version `>= v1.19.2`, v1.19.3 for inbound Trojan and v1.19.34 for AnyTLS. For Naive outbound, try stable v1.19.36 or newer and check support.

</details>

<a id="console-preview"></a>

## 🖥️ Console Preview

These simulated screens use synthetic data. Check the [package requirements](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md#web-package) before installation.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/nbsean/HomeNet-docs/main/docs/assets/console-overview-dark.png">
    <source media="(prefers-color-scheme: light)" srcset="https://raw.githubusercontent.com/nbsean/HomeNet-docs/main/docs/assets/console-overview.png">
    <img alt="Overview &amp; search" src="https://raw.githubusercontent.com/nbsean/HomeNet-docs/main/docs/assets/console-overview.png" width="92%">
  </picture>
</p>

<details>
<summary>More simulated screens (Services · Exits &amp; routes · Updates &amp; checks · System &amp; access)</summary>
<br>
<p align="center">
  <img alt="Services (presets, personal services and catalog)" src="https://raw.githubusercontent.com/nbsean/HomeNet-docs/main/docs/assets/console-biz.png" width="92%">
</p>
<p align="center">
  <img alt="Exits &amp; routes (exit policies and landing pools)" src="https://raw.githubusercontent.com/nbsean/HomeNet-docs/main/docs/assets/console-routes.png" width="92%">
</p>
<p align="center">
  <img alt="Updates &amp; checks (rule updates and version review)" src="https://raw.githubusercontent.com/nbsean/HomeNet-docs/main/docs/assets/console-maintenance.png" width="92%">
</p>
<p align="center">
  <img alt="System &amp; access (connections and protocol listeners)" src="https://raw.githubusercontent.com/nbsean/HomeNet-docs/main/docs/assets/console-inbound.png" width="92%">
</p>
</details>

<a id="key-features"></a>

## Key features

- [Route an app](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md#service-routing) such as a game or a payment app. [Check which rule wins](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md#按需启用规则) for traffic and DNS.
- [Choose a streaming exit](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md#media-exits) and decide whether to switch or block on failure. [Review updates](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md#local-review) before changing rules.
- [Import nodes through Nezha V2](https://github.com/nbsean/HomeNet-docs/blob/main/docs/nezha-export.md) or [manage a VPS](https://github.com/nbsean/HomeNet-docs/blob/main/docs/vps-nodes.md). `homenet vps discover` looks for existing nodes. Deployment needs a separate token that can run commands. [Certificate renewal](https://github.com/nbsean/HomeNet-docs/blob/main/docs/acme-renew.md) needs acme.sh or lego on the VPS.
- For a [Tailscale exit](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md#dedicated-access), install system Tailscale first and add `--with-access`. Sign in, advertise the exit, approve it and select it on the client.

<details>
<summary>Using SSH instead of the console</summary>

Preview first. Set `CONFIRM_CODE` to the code you just received if you want to proceed. Use `homenet adopt restore` only to undo adoption.

```sh
homenet adopt preview
homenet adopt apply --confirm "$CONFIRM_CODE"
```

Run these individually. `sync` checks your changes. Set `GENERATION_ID` to the ID it prints before applying. Add `--window` only when a brief outage is OK.

```sh
homenet
homenet doctor
homenet doctor --env
homenet sync
homenet apply --generation "$GENERATION_ID"
homenet rollback --dry-run
homenet tidy
```

`homenet tidy --apply` saves the proposed cleanup. Sync and apply again to activate it.

</details>

<a id="upgrading"></a>

## Upgrading

Keep all components on the same release. Use [protected upgrades](https://github.com/nbsean/HomeNet-docs/blob/main/docs/getting-started.md#受保护升级) with `--protect DIR` for compatible installs. For [backup and offline recovery](https://github.com/nbsean/HomeNet-docs/blob/main/docs/getting-started.md#独立备份和离线续装), see `--backup-only` and `--offline`. Keep the original resume checksum. Check with `--check-only` and optionally `--check-network`. [Resolve conflicts](https://github.com/nbsean/HomeNet-docs/blob/main/docs/legacy-migration.md) before retrying. Avoid `--force-*`.

Before flashing firmware, run `sysupgrade -l` and save an encrypted copy elsewhere. When switching systems, reinstall native packages and restore compatible settings. Leave the old package database behind.

<a id="security-and-backups"></a>

## Security and backups

If applying fails, HomeNet tries to restore your settings. Check `homenet doctor` and [recovery instructions](https://github.com/nbsean/HomeNet-docs/blob/main/docs/troubleshooting.md#snapshot-recovery) before another change. Preview with `homenet rollback --dry-run`. Use `homenet rollback [snapshot-file]` to restore a configuration. This leaves software versions and VPS changes in place.

Keep port 8090 on your LAN. Protect backups, subscription links, keys and tokens. Back up Tailscale state separately. Only confirmed exit setup changes router forwarding. VPS management handles its own port rules. See [SECURITY.md](SECURITY.md).

<a id="architecture"></a>

## Architecture

[HomeNet Web](https://github.com/nbsean/HomeNet-web) and LuCI call `homenet` through rpcd. It reads settings from `intent.json` and secrets from `secrets.yaml` in `/etc/homenet/`. [Contract 4](contracts/README.md) describes the API. Schema v5 describes settings. `homenet_version` shows a native package version such as `1.0.0_rc4-r1`.

<details>
<summary>Build from source</summary>

Use [Go 1.24+](go.mod), Python 3.9+, POSIX sh, GNU tar, gzip. For ARM64 run `sh scripts/release/build-core.sh arm64 ./homenet-arm64`. [Verify the frontend](scripts/README.md#离线生成-vps安装器和-web) in [frontend.lock.json](frontend.lock.json). For signed APKs follow the [build guide](scripts/README.md#离线构建与签名). The [release build](scripts/release/release-build.sh) uses Go 1.26.11 and binds Access to the core.

</details>

[Changes](CHANGELOG.md) · [Roadmap](https://github.com/nbsean/HomeNet-docs/blob/main/docs/ROADMAP.md) · [GPL-3.0-or-later](LICENSE) · [Third-party notices](THIRD_PARTY_NOTICES.md) · [Web notices](https://github.com/nbsean/HomeNet-web/blob/main/homenet-web/NOTICE.md)

## 🙏 Acknowledgements

- **Runtime & Ecosystem**: [OpenWrt](https://openwrt.org/) (rpcd / ubus), [LuCI](https://github.com/openwrt/luci), [OpenClash](https://github.com/vernesong/OpenClash), [Mihomo](https://github.com/MetaCubeX/mihomo), [meta-rules-dat](https://github.com/MetaCubeX/meta-rules-dat), [Nezha](https://github.com/nezhahq/nezha), [Xray-core](https://github.com/XTLS/Xray-core), [Go](https://go.dev/), [go-yaml](https://github.com/yaml/go-yaml), [GNU Bash](https://www.gnu.org/software/bash/), [curl](https://curl.se/).
- **Design Inspiration**: Thanks to [@hamster1963](https://github.com/hamster1963)'s [nezha-dash](https://github.com/hamster1963/nezha-dash) for inspiring the minimalist card dashboard aesthetic; the frontend is independently implemented in plain CSS and vanilla JavaScript with no reused upstream code or assets.
