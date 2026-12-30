<div align="center">

# HomeNet

**Declarative OpenClash / Mihomo operations toolkit for OpenWrt home routers**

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

---

**HomeNet** brings **declarative intent management** to OpenClash (Mihomo core) on OpenWrt routers. Describe the policy you want; `homenet` compiles and verifies it, then publishes it to your router inside a **snapshot-backed, probed, auto-rolling-back transaction**.

> [!IMPORTANT]
> Built for individuals running OpenClash on low-memory OpenWrt routers. It is **not** a proxy core, subscription service, or general firewall manager: it never replaces OpenClash or Mihomo, and **leaves the router firewall unchanged by default**. The optional [`homenet-access` package](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md#dedicated-access) manages Tailscale exit forwarding after confirmation (VPS node management only adds/removes the port rules it created for its Docker and host nodes, leaving SSH and all other rules untouched).

## ✨ Highlights

- **Custom routes**. Use a direct VPS or a subscription as a single first hop. Choose fallback or blocking separately for the first hop and the exit. Quick recheck schedules earlier checks on failure.

- **Streaming routes and recovery**. Choose and order exit pools, subscriptions or regions separately for YouTube, Netflix and other streaming services. Choose whether to fall back or block traffic when all candidates fail. Site-specific checks are opt-in for each group. [Configure streaming routes](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md#media-exits)

- **Routing diagnostics and bulk editing**. Preview the first traffic and DNS matches when adjusting rule priorities. Compare running rules, test DNS, review subscription changes and organize local nodes in batches. [Console guide](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md)

- **Declarative Compilation, Zero Hand-Edited YAML**: Maintain `intent.json` and `secrets.yaml` only. The compiler verifies cycle-free graphs, dialer constraints, and sensitive-group isolation before staging an immutable generation.
- **Per-service routing**. Start in **Services → Presets** with Balanced. In **My services**, give games, payments or calls their own exits and DNS policies. [Routing and failover guide](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md#service-routing)
- **Transactional Apply & Auto-Rollback**: `apply` locks, takes an allowlisted snapshot (with `.sha256`), publishes atomically, and probes health. Failed health checks trigger a rollback attempt. Routine subscription and rule edits use hot reload when possible. Some connections may need to reconnect.
- **Lightweight Standalone Console (`homenet-web`)**: Prebuilt offline SPA served by a LAN-only `uhttpd` instance (default port `8090`). Requires **no Python, Node.js, or bash** on the router; supports Light/Dark themes and Chinese/English UI.
- **Adopt or create**. Preview an existing OpenClash configuration before adopting it. For a new configuration, choose a subscription or a self-hosted node, then select a service preset independently.

---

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

---

<a id="quick-start"></a>

## 🚀 Quick Start

> This is a HomeNet prerelease. There is no stable release yet. We recommend OpenWrt 25.12.7 with `apk`. We test 24.10.8 and 23.05 for legacy compatibility only. Check vendor patches and package architecture separately.

### Requirements

| Item | Requirement |
|---|---|
| OpenWrt | 25.12.7 · `apk` recommended |
| Architectures | `aarch64_cortex-a53` · `aarch64_generic` · `x86_64`. See the format matrix below for older builds. No armv7 or mipsel. |
| OpenClash & Mihomo | Required. `/etc/openclash` and `/etc/openclash/core/clash_meta` (`>= v1.19.2`; Trojan inbound requires `v1.19.3`, AnyTLS requires `v1.19.34`, Naive outbound requires a verified compatible build such as `v1.19.36`) |
| Runtime tools | HomeNet uses `curl` for probes and Nezha. It requires no Python, Node.js, Ruby or bash. Check [OpenClash prerequisites](https://github.com/nbsean/HomeNet-docs/blob/main/docs/bootstrap-openclash.md) separately. |

### 1. Download & Install (Recommended)

Use the installer and packages from the same candidate. Back up packages, configuration and credentials and verify a separate management path. If package names conflict, [stop the affected services and uninstall conflicting packages](https://github.com/nbsean/HomeNet-docs/blob/main/docs/legacy-migration.md) first. Never force an overwrite.

Download matching packages from [GitHub Releases](https://github.com/nbsean/HomeNet/releases) once available. For APK, use a trusted installer from the same release. It checks the embedded [HomeNet public key](packaging/apk/keys/homenet.pub) against a pinned SHA-256 by default, leaving the system trust store unchanged. If OpenClash cannot be verified, stop and prepare a compatible trusted installation separately. See the [installation guide](https://github.com/nbsean/HomeNet-docs/blob/main/docs/getting-started.md).

<!-- release:install -->

Offline example for x86_64. Choose one format and the exact device architecture. Keep the tar files below intact alongside `sha256sums`. The APK installer also reads `payloads.tsv` from the audit archive. Each router bundle includes core, Web, LuCI and optional Access. The installer checks the archive and selected packages, then removes its temporary tar before installation. Older loose packages still work with `--offline` and `--previous`. Set `NEW_SUM` to the independently verified SHA-256 of the manifest. For APK, the installer verifies its embedded `homenet.pub` against a pinned SHA-256. Review the dry run before removing `--dry-run`.

- **APK** (`apk`) · `aarch64_cortex-a53`, `aarch64_generic`, `x86_64`
  - `homenet-v1.0.0-rc.7-openwrt-apk-x86_64.tar`
  - `homenet-v1.0.0-rc.7-audit.tar`
- **[IPK](https://github.com/nbsean/HomeNet-docs/blob/main/docs/legacy-opkg.md)** (`opkg`) · `aarch64_cortex-a53`, `aarch64_generic`, `aarch64_cortex-a53_neon-vfpv4`, `x86_64`
  - `homenet-v1.0.0-rc.7-openwrt-ipk-x86_64.tar`

```sh
sh install-openwrt.sh --version v1.0.0-rc.7 --offline /mnt/new "$NEW_SUM" --dry-run
```

<!-- /release:install -->

> [!TIP]
> **Automatic selection.** Get `install-openwrt.sh` from the [matching release](https://github.com/nbsean/HomeNet/releases). Verify the manifest independently and check the script before running it. For older tags without this asset, use the trusted source of that exact tag. It checks the architecture and `sha256sums`. Append `--dry-run` to preview package selection without verifying checksums or dependencies.
> ```sh
> sh install-openwrt.sh --version v1.0.0-rc.7
> ```

The installer takes a release tag. Keep original filenames for `sha256sums`. The `homenet_version` field reports the installed native version, such as `1.0.0_rc4-r1` for this APK candidate. Intent schema v5 and the RPC contract have independent version numbers. If assets are unavailable, use trusted source and follow the [offline guide](https://github.com/nbsean/HomeNet-docs/blob/main/docs/getting-started.md#独立备份和离线续装).

**Optional integrations**

- [Nezha V2](https://github.com/nbsean/HomeNet-docs/blob/main/docs/nezha-export.md) sync uses a dedicated PAT and a server allowlist. New dashboards require both `nezha:server:read` and `nezha:server:write` for file reads. The PAT grants actual write access. [VPS management](https://github.com/nbsean/HomeNet-docs/blob/main/docs/vps-nodes.md) uses a separate one-time deployment PAT and can run remote commands. Check the target OS, ports and recovery plan first.
- [ACME](https://github.com/nbsean/HomeNet-docs/blob/main/docs/acme-renew.md) requires a domain you control and a configured acme.sh or lego client on the VPS. The router does not perform domain validation.
- [Tailscale exit management](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md#dedicated-access) requires system Tailscale and the matching `homenet-access` package. Add `--with-access` to install it. Sign in, advertise the exit, approve it in the admin console, then select it on the client.

- **`homenet`** (required): static Go single binary (CLI + rpcd ubus backend), zero extra dependencies.
- **`homenet-web`** (recommended): standalone full console at `http://<router LAN IP>:8090/` (see [homenet-web.md](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md)).
- **`luci-app-homenet`** (optional): embedded full console on LuCI 2, status card + launcher on LuCI 1; clears LuCI caches and reloads `rpcd` automatically.

<details>
<summary>Build router packages from source</summary>

Use Go 1.24+ from [go.mod](go.mod), Python 3.9+, POSIX sh, GNU tar and gzip. For signed APKs use the pinned ImageBuilder tool and independently verified signature inputs. See [build instructions](scripts/README.md#离线构建与签名). For a standalone ARM64 binary run `sh scripts/release/build-core.sh arm64 ./homenet-arm64`.

For Web and LuCI packages, use the GitHub CLI to [verify the frontend release](scripts/README.md#离线生成-vps安装器和-web) pinned in [frontend.lock.json](frontend.lock.json). The remaining build runs offline.

Individual builds omit the companion digest. Local access builds default to revision 0. The complete [release workflow](scripts/release/release-build.sh) binds the final signed companion bytes into the core and uses revision 1. Two offline builds use the same `SOURCE_DATE_EPOCH` and pinned Go 1.26.11 environment. The workflow compares unsigned companion packages before signing, then builds and compares the remaining packages before final APK signing and audit.

</details>

### 2. Adopt or Create

- **Already running OpenClash**. Choose **Adopt the existing configuration**, review and confirm. If a switch fails, check the recovery result. For pending recovery, preserve the backup and transaction records and retry only that recovery. The same process is available in the terminal.
  ```sh
  homenet adopt preview                     # read-only migration preview + confirmation code
  homenet adopt apply --confirm "$CONFIRM_CODE"  # set CONFIRM_CODE to the code from preview first
  # Only run homenet adopt restore to undo adoption.
  ```
- **Starting from scratch**. Choose **Create configuration**, then **Subscription** or **Self-hosted only**. The first self-hosted node connects without a first hop and is the sole member of the default landing pool. Pick **Balanced**, **Dedicated** or **Blank**. Review the draft and check which services reject connections when dedicated pools are empty. Choose **Save and check**, review the result and confirm application separately.

**First setup.** Even when `intent.json` is missing, HomeNet blocks setup and adoption if it finds a previous `HomeNet-v4.yaml` source or running copy, an `applied.json` or `active.json` record, or a stray `adopt-active` marker. Check which files OpenClash uses, review pending recovery and back up the original installation separately. Never delete active files or transaction markers to bypass this check. If ownership is unclear, start in an isolated environment.

After a successful `homenet adopt restore`, `adopt-last` still points to the backup. It cannot authorize a second restore. To adopt again, start with a fresh preview and confirmation.

### 3. Everyday Commands

```sh
homenet                 # interactive menu when invoked without arguments
homenet doctor          # read-only diagnostics (memory, ports, DNS, nodes, rules, security)
homenet doctor --env    # environment and core capability probe (JSON)
homenet sync            # compile intent → invariant checks → stage generation g4-…
homenet apply --generation "$GENERATION_ID"  # set GENERATION_ID from sync first
# If a restart is required, add --window only during a maintenance window.
homenet rollback --dry-run  # preview only. Omit --dry-run to perform the rollback.
homenet tidy                # preview only. Use homenet tidy --apply to save, then sync and apply.
```

---

<a id="key-features"></a>

## 🧩 Key Features

| Area | Capabilities |
|---|---|
| **Optional routing** | All three service presets use layered routing. Disable individual services or download categories to continue to later rules. Blank turns off default services and keeps personal services, custom rules, priorities and independent DNS settings. See [routing settings](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md#按需启用规则). |
| **Declarative Compiler & Vault** | Zero plaintext secrets in `intent.json` (references `secrets.yaml` only); 3-color DFS invariant checks (I-1..I-5) and C1–C10 rule ordering; `.cfg.lock` + `base_revision` optimistic concurrency; stale-generation guard (`E_STALE`); Reality nodes default to `X25519MLKEM768` (configurable per node), and alpha/Smart cores without standard version numbers are verified via in-memory config probes |
| **Transactional Apply & Rollback** | Allowlisted snapshots (with `.sha256`), pending markers, and health probes; hot reload when possible and a maintenance window when a restart is needed; clear exit codes (`0` ok, `1` preflight/error, `2` rolled back, `3` rollback failed) |
| **Subscription Status & Failover** | Live node counts, update timestamps, traffic/expiry warnings, and per-subscription manual hot-refresh; relay failover across subscriptions; direct fallback for core rule-set/geo downloads when all proxies are down |
| **Rule Sets & Geo/Model Updates** | Custom rule sets with add, batch import, disable, and ordering (private URLs stored in vault); weekly hot updates for GeoIP/GeoSite and Smart-core LightGBM models without restart |
| **Controlled rule updates** | Use **Updates & checks → Rule updates → Local review** to compare service ownership, traffic and DNS. Scheduled checks cannot authorize a switch. [Scope and recovery](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md#local-review) |
| **Isolated Inbound Listeners** | `local` and `public` (encrypted-only) listeners with per-listener `sub-rules` and 3-stage LAN/router isolation; `inbound rotate` & `export` (never exports server private keys) |
| **Nezha V2 & Unified VPS Node Management** | Daily sync limited to four read-only MCP tools and a server allowlist; a separate one-time PAT for management tasks; unified management for Docker-hosted nodes (one container per node, shared port (default 443) with read-only SNI routing, adopt/edit/restore, rolling core upgrades), host nodes as systemd services (all six protocols, no Docker), and existing third-party node discovery (`homenet vps discover`) — see [vps-nodes.md](https://github.com/nbsean/HomeNet-docs/blob/main/docs/vps-nodes.md) |
| **Consoles & Diagnostics** | `homenet-web` (standalone LAN console, ZH/EN), `luci-app-homenet` (LuCI 1/2), optional `homenet-serve` (REST+SSE binary in Release assets); `homenet doctor` diagnostics and Smart/DNS drift detection |

> See [CHANGELOG.md](CHANGELOG.md) for candidate notes.

---

<a id="architecture"></a>

## 🏗️ Architecture

```mermaid
flowchart TD
    UI1["Browser · homenet-web<br/>Dedicated uhttpd (LAN :8090)"] --> UBUS
    UI2["Browser · LuCI 1 / LuCI 2<br/>luci-app-homenet"] --> UBUS
    UBUS["/ubus → rpcd<br/>ACL: read / diag / admin"] --> BIN
    SSH["SSH Terminal"] --> BIN["/usr/bin/homenet<br/>Static Go Binary (CLI + rpcd)"]

    BIN --> ETC["/etc/homenet/<br/>intent.json + secrets.yaml<br/>→ Compiler → Generation g4-…"]
    BIN --> ADOPT["Unmanaged Mode<br/>Preview / Adopt / Create"]
    BIN --> NEZHA["Nezha V2 Panel<br/>Read-only Sync / VPS Deploy"]

    ETC --> TXN["Transaction Engine<br/>Snapshot → Stop/Hot-Reload → Publish → Probe → Commit / Rollback"]
    ADOPT --> TXN
    TXN --> OC["OpenClash + Mihomo Core (clash_meta)"]
```

| Component | Description |
|---|---|
| `homenet` | `CGO_ENABLED=0` static single binary at `/usr/bin/homenet`; also runs as the rpcd ubus backend when invoked via `/usr/libexec/rpcd/homenet` |
| `homenet-web` | Standalone offline SPA served by a LAN-only `uhttpd` over same-origin `/ubus`, independent of LuCI (see [homenet-web.md](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md)) |
| `luci-app-homenet` | Dual LuCI 1 (Lua) / LuCI 2 (JS) shell; embeds the full console on LuCI 2 and provides a status card + launcher on LuCI 1 |
| Interface Contract | Contract 4 defines the JSON `envelope` (`code` / `detail_code`) for ubus and CLI. See [contracts/](contracts/README.md). Web and LuCI derive their [minimum core dependency](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md#web-package) from their own major versions. |
| Managed Detection | Determined by `/etc/homenet/intent.json` (overridable via `HOMENET_ETC`): absent means unmanaged (`sync` / `apply` refuse to write; console offers Adopt or Create) |

<details>
<summary>View rpcd ACL groups and repository layout</summary>

#### rpcd ACL Groups (`luci-app-homenet` / `homenet-web`)

| ACL Group | Permissions |
|---|---|
| `luci-app-homenet` / `homenet-web` | Read-only: status, audit, snapshots, task status, intent & credential metadata, Nezha status, `homenet_web` port (`homenet-web` also includes `session.access` / `session.destroy`) |
| `*-diag` | Probes, Nezha pulls, data refreshes and subscription updates |
| `*-admin` | sync / apply / rollback tasks, intent & credential writes, inbound rotate/export, Nezha import, VPS node management |

#### Repository Layout & Boundaries

| Path | Contents |
|---|---|
| [cmd/](cmd) | Entry points for the core, standalone server and optional access component |
| [internal/](internal) | `surface`, `txn`, `policy`, `compiler`, `intent`, `vault`, `inbound`, `nezha`, `runtime`, `task`, `platform`, `redact`, `serve` |
| [contracts/](contracts/README.md) | Contract 4 JSON schemas, ubus method catalog, and ACL definitions |
| [HomeNet-web](https://github.com/nbsean/HomeNet-web) | Standalone offline console, packaging, and UI tests |
| [LuCI](https://github.com/nbsean/HomeNet-web/blob/main/luci-app-homenet/README.md) | LuCI 1 / LuCI 2 shell and packaging |
| [packaging](packaging) | Shared payload definitions, lifecycle hooks, native packaging and `keep.d` |
| [openclash/](openclash/README.md) | Compiler skeleton `HomeNet-v4.skeleton.yaml` |
| [Snapshot recovery](https://github.com/nbsean/HomeNet-docs/blob/main/docs/troubleshooting.md#snapshot-recovery) | Snapshot and rollback specification |
| [security/](security/README.md) | VPS-side TLS certificate utilities |
| [vps/](vps) | Run on the VPS only: `node-manager.sh` generated from `vps/node-manager/` (manages every node on the VPS: Docker, host, third party; see [vps-nodes.md](https://github.com/nbsean/HomeNet-docs/blob/main/docs/vps-nodes.md)), `discover-nodes.sh` (discover existing nodes), and `acme-renew.sh` (certificate renewal, see [acme-renew.md](https://github.com/nbsean/HomeNet-docs/blob/main/docs/acme-renew.md)) |
| [scripts/](scripts/README.md) | Release build, CI gates, and rootfs smoke scripts |
| [tests/](tests) | Repository tests. See [HomeNet-web](https://github.com/nbsean/HomeNet-web/tree/main/homenet-web/tests) for Web unit and browser tests. |
| [HomeNet-docs](https://github.com/nbsean/HomeNet-docs/blob/main/docs/index.md) | Roadmap, guides, and troubleshooting |

> README files and HomeNet-docs stay outside router packages. Installed files follow the package definitions and native metadata.

</details>

---

<a id="upgrading"></a>

## 🔄 Upgrading

These instructions cover matching packages within one major series. [Check the configuration requirements](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md#web-package) before upgrading.

> [!WARNING]
> For [standalone backups and offline upgrades](https://github.com/nbsean/HomeNet-docs/blob/main/docs/getting-started.md#独立备份和离线续装), use `--backup-only` or `--offline`. The installer backs up only the existing Web UCI, intent and secrets files alongside the packages. Check and back up Tailscale state and startup protection separately. The installer selects revision 1 of the specified tag. Choose a newer release to upgrade and avoid forcing an overwrite. Keep the original resume digest separately. Run `--check-only` for local checks and add `--check-network` for a one-time DNS and HTTPS check.
>
> Use the [protected upgrade](https://github.com/nbsean/HomeNet-docs/blob/main/docs/getting-started.md#受保护升级) to check space and keep a recovery copy. For manual installs, upgrade all installed components together and **never** use `--force-*` flags.


- **Firmware upgrades**. Check `sysupgrade -l`, `/lib/upgrade/keep.d/homenet`, `/etc/homenet/` and the Web UCI configuration. Keep an independent encrypted backup. When changing firmware families, reinstall native packages on a clean target and restore compatible settings. Never copy a package database.
- Back up the intent and credentials. Upgrade any installed access package together with the core and console, then sync and review the preview. See [protected upgrades](https://github.com/nbsean/HomeNet-docs/blob/main/docs/getting-started.md#受保护升级).
- The installer stops on a downgrade or a matching package version with different files. It verifies installed files, the core RPC link and any installed LuCI resource link. For manual installs, an “up to date” message from the package manager alone cannot confirm that an earlier candidate was replaced.
- **Rollback**: run `homenet rollback [snapshot-file]` to restore atomically. If a previous `apply` left a `pending` marker (`tx-state.json`), roll back before applying again.

---

<a id="security-and-backups"></a>

## 🛡️ Security and Backups

| Topic | Practice |
|---|---|
| Snapshots & Rollback | Stored under `/root/openclash_backups/openclash-backup-<time>-<pid>-<8hex>.tar.gz` (`.sha256`, mode `0600`, keeps 2 by default), never in `/tmp`; automatic rollback on error or `SIGINT/SIGTERM` |
| Credentials & Redaction | `/etc/homenet`, `sec_providers`, and Nezha cache are `0700`; credential files `0600` written atomically with symlink rejection. Secrets are never passed via CLI arguments; read/CLI outputs are redaction-checked |
| Network Boundaries | `public` inbound requires encrypted protocols with 3-stage isolation; `homenet doctor` checks management API bind/secret strength; the optional access package manages Tailscale exit forwarding after confirmation (VPS node management only manages port rules tagged `homenet:`) |
| Repository Hygiene | Real IPs, UUIDs, private keys, subscription URLs, passwords, and PATs are prohibited. Review the diff manually in addition to the checks in [.gitignore](.gitignore) and [validate.yml](.github/workflows/validate.yml). See [SECURITY.md](SECURITY.md) |

---

## 🤝 Contributing

- Keep text files UTF-8 (no BOM) with LF line endings and ensure all CI checks pass.
- See [CHANGELOG.md](CHANGELOG.md) for release notes and known issues, and [ROADMAP.md](https://github.com/nbsean/HomeNet-docs/blob/main/docs/ROADMAP.md) for supported environments and future plans.

---

## 📄 License & Third-Party Notices

- Licensed under **GPL-3.0-or-later** — see [LICENSE](LICENSE).
- The prebuilt `homenet` binary statically links the Go standard library (BSD-3-Clause) and `go.yaml.in/yaml/v3` (MIT AND Apache-2.0); full license and notice texts are provided in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) (installed to `/usr/share/doc/homenet/` by `homenet` and attached to every Release). See [NOTICE.md](https://github.com/nbsean/HomeNet-web/blob/main/homenet-web/NOTICE.md) for `homenet-web` licensing notes.

## 🙏 Acknowledgements

This project builds on or integrates with the following open-source projects (listed in gratitude; no endorsement or affiliation is implied):

- **Runtime & Ecosystem**: [OpenWrt](https://openwrt.org/) (rpcd / ubus), [LuCI](https://github.com/openwrt/luci), [OpenClash](https://github.com/vernesong/OpenClash), [Mihomo](https://github.com/MetaCubeX/mihomo), [meta-rules-dat](https://github.com/MetaCubeX/meta-rules-dat), [Nezha](https://github.com/nezhahq/nezha), [Xray-core](https://github.com/XTLS/Xray-core), [Go](https://go.dev/), [go-yaml](https://github.com/yaml/go-yaml), [GNU Bash](https://www.gnu.org/software/bash/), [curl](https://curl.se/).
- **Design Inspiration**: Thanks to [@hamster1963](https://github.com/hamster1963)'s [nezha-dash](https://github.com/hamster1963/nezha-dash) for inspiring the minimalist card dashboard aesthetic; the frontend is independently implemented in plain CSS and vanilla JavaScript with no reused upstream code or assets.
