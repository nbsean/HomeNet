<div align="center">

# HomeNet

**在 OpenWrt 上管理 OpenClash，给不同应用选线路，改完先检查再生效。**

[![License](https://img.shields.io/github/license/nbsean/HomeNet?style=flat-square&color=blue)](LICENSE)
[![CI](https://img.shields.io/github/actions/workflow/status/nbsean/HomeNet/validate.yml?branch=main&style=flat-square&label=CI)](https://github.com/nbsean/HomeNet/actions/workflows/validate.yml)
[![OpenWrt](https://img.shields.io/badge/OpenWrt-25.12.7-00B5E2?style=flat-square)](https://openwrt.org/)
[![Go](https://img.shields.io/badge/Go-1.24%2B-00ADD8?style=flat-square&logo=go&logoColor=white)](go.mod)

**简体中文** · [English](README.en.md)

[在线文档](https://github.com/nbsean/HomeNet-docs/blob/main/docs/index.md) · [快速安装](#快速开始) · [控制台预览](#控制台预览) · [核心能力](#核心能力) · [架构概览](#架构概览) · [升级与回滚](#升级指南) · [安全与合规](#安全与备份)

<!-- release:version -->

**v1.0.0-rc.8** · [功能版本](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md#feature-versions)

<!-- /release:version -->

</div>

<a id="快速开始"></a>

## 快速开始

想让游戏走一条线路，视频走另一条？HomeNet 把这些设置放在一个网页里。你可以用订阅，也可以只用自己的节点。实际转发仍由 OpenClash 和 Mihomo 负责。

1. 推荐 OpenWrt 25.12.7 和 `apk`。先准备好 `curl`、[OpenClash 和 Mihomo](https://github.com/nbsean/HomeNet-docs/blob/main/docs/bootstrap-openclash.md)。备份原包、配置和凭据，确认能从局域网登录。已有 HomeNet 请先看[升级指南](#升级指南)。
2. 到[发布页](https://github.com/nbsean/HomeNet/releases)选附件齐全的候选版，下载同版 `install-openwrt.sh` 和 `sha256sums`。[核对清单和脚本](https://github.com/nbsean/HomeNet-docs/blob/main/docs/getting-started.md)后，把脚本传到路由器。
3. 用 SSH 登录路由器，在脚本目录运行下面这条命令。版本号换成你下载的标签。想先看选了哪些包，可以加 `--dry-run`。

```sh
sh install-openwrt.sh --version v1.0.0-rc.8
```

4. 打开 `http://<路由器 LAN 地址>:8090/`，或在 LuCI 2 点「服务 → HomeNet」。LuCI 1 提供控制台入口。已有 OpenClash 配置就点「接管现有配置」先预览。新建时填订阅或添加节点，看看哪些业务会因专用池为空而被拒绝。点「确认保存并检查」，通过后再确认生效。

<details>
<summary>离线安装、支持的机型和公钥</summary>

<!-- release:install -->

离线安装以 x86_64 为例。只选下面一组，把同版 `sha256sums` 和列出的文件原样放到 `/mnt/new`。其他机型请换成对应架构的包，不用解压。

路由器包里有主程序、Web、LuCI 和可选的 Access。安装 APK 时，脚本会从 `-audit.tar` 结尾的文件读取 `payloads.tsv`，并核对内置公钥 `homenet.pub`。旧版散包仍可用于 `--offline` 和 `--previous`。

把 `NEW_SUM` 设为你事先核实的清单文件 `sha256sums` 的 SHA-256。先看选包结果，确认后去掉 `--dry-run` 才会校验并安装。

- **APK** (`apk`) · `aarch64_cortex-a53`, `aarch64_generic`, `x86_64`
  - `homenet-v1.0.0-rc.8-openwrt-apk-x86_64.tar`
  - `homenet-v1.0.0-rc.8-audit.tar`
- **[IPK](https://github.com/nbsean/HomeNet-docs/blob/main/docs/legacy-opkg.md)** (`opkg`) · `aarch64_cortex-a53`, `aarch64_generic`, `aarch64_cortex-a53_neon-vfpv4`, `x86_64`
  - `homenet-v1.0.0-rc.8-openwrt-ipk-x86_64.tar`

```sh
sh install-openwrt.sh --version v1.0.0-rc.8 --offline /mnt/new "$NEW_SUM" --dry-run
```

<!-- /release:install -->

安装器不改系统信任库。验签失败就停下。[APK 公钥](packaging/apk/keys/homenet.pub)的 SHA-256 为 `2b9d3ca5296e156fd4d6e2fd977ffc379792f44b249d469995dc0a9ea8c836b3`。

OpenWrt 24.10.8 和 23.05 只做旧版兼容测试。厂商固件另查补丁和架构，不提供 armv7 / mipsel。`/etc/openclash/core/clash_meta` 最低 v1.19.2，Trojan 入站需 v1.19.3，AnyTLS 需 v1.19.34。Naive 出站建议正式版 v1.19.36 起，先检查内核是否支持。

</details>

<a id="控制台预览"></a>

## 🖥️ 控制台预览

以下模拟画面使用合成数据。请先核对[版本边界与安装要求](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md#web-package)。

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/nbsean/HomeNet-docs/main/docs/assets/console-overview-dark.png">
    <source media="(prefers-color-scheme: light)" srcset="https://raw.githubusercontent.com/nbsean/HomeNet-docs/main/docs/assets/console-overview.png">
    <img alt="总览与查询" src="https://raw.githubusercontent.com/nbsean/HomeNet-docs/main/docs/assets/console-overview.png" width="92%">
  </picture>
</p>

<details>
<summary>查看更多模拟界面（业务分流 · 出口与线路 · 更新与体检 · 系统与回连）</summary>
<br>
<p align="center">
  <img alt="业务分流（常用服务、个人业务与服务目录）" src="https://raw.githubusercontent.com/nbsean/HomeNet-docs/main/docs/assets/console-biz.png" width="92%">
</p>
<p align="center">
  <img alt="出口与线路（出口策略与落地池）" src="https://raw.githubusercontent.com/nbsean/HomeNet-docs/main/docs/assets/console-routes.png" width="92%">
</p>
<p align="center">
  <img alt="更新与体检（规则更新与版本复核）" src="https://raw.githubusercontent.com/nbsean/HomeNet-docs/main/docs/assets/console-maintenance.png" width="92%">
</p>
<p align="center">
  <img alt="系统与回连（连接与协议入口）" src="https://raw.githubusercontent.com/nbsean/HomeNet-docs/main/docs/assets/console-inbound.png" width="92%">
</p>
</details>

<a id="核心能力"></a>

## 核心能力

- **让应用走指定线路**。给游戏、支付或通话[单独选出口](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md#service-routing)，再[查流量和 DNS 先匹配哪条规则](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md#按需启用规则)。
- **断线时切换或停止**。给[视频服务](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md#media-exits)排好备用线路。更新规则前可以[先看影响](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md#local-review)。
- **管理自己的节点**。通过[哪吒 V2](https://github.com/nbsean/HomeNet-docs/blob/main/docs/nezha-export.md)导入，或用 `homenet vps discover` 查找已有节点。[部署到 VPS](https://github.com/nbsean/HomeNet-docs/blob/main/docs/vps-nodes.md)要单独提供能执行命令的令牌。[自动续证](https://github.com/nbsean/HomeNet-docs/blob/main/docs/acme-renew.md)需在 VPS 装好 acme.sh 或 lego。
- **外出时用家里的网络**。先装系统 Tailscale，再加 `--with-access` 安装[接入组件](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md#dedicated-access)。登录、发布出口、后台批准后，在客户端选用。

<details>
<summary>习惯用 SSH？展开看常用命令</summary>

接管前先预览。确认要接管，再把预览码填入 `CONFIRM_CODE` 执行第二条。仅在撤销接管时用 `homenet adopt restore`。

```sh
homenet adopt preview
homenet adopt apply --confirm "$CONFIRM_CODE"
```

下面的命令按需单独运行。`homenet` 打开菜单，`doctor` 做体检。`sync` 检查配置，把输出的编号填入 `GENERATION_ID` 再应用。提示要重启时，等可以短暂断网再加 `--window`。

```sh
homenet
homenet doctor
homenet doctor --env
homenet sync
homenet apply --generation "$GENERATION_ID"
homenet rollback --dry-run
homenet tidy
```

`homenet tidy` 只预览整理建议。确认后用 `homenet tidy --apply` 保存，再同步并生效。

</details>

<a id="升级指南"></a>

## 升级指南

同系列升级时把在用组件一起升。加 `--protect DIR` [保留旧包和配置](https://github.com/nbsean/HomeNet-docs/blob/main/docs/getting-started.md#受保护升级)。只备份用 `--backup-only`，断网安装用 `--offline`。中断后用首次保存的摘要[继续安装](https://github.com/nbsean/HomeNet-docs/blob/main/docs/getting-started.md#独立备份和离线续装)。装完可用 `--check-only` 检查，想测公网再加 `--check-network`。遇到[同名冲突](https://github.com/nbsean/HomeNet-docs/blob/main/docs/legacy-migration.md)先查来源，别用 `--force-*`。

刷机前用 `sysupgrade -l` 看哪些配置会留下，另存一份加密备份。换系统后用对应格式重装，恢复兼容配置，不要复制旧包数据库。

<a id="安全与备份"></a>

## 安全与备份

应用失败时 HomeNet 会尝试恢复。先跑 `homenet doctor`，有未完成的恢复就按[快照恢复指南](https://github.com/nbsean/HomeNet-docs/blob/main/docs/troubleshooting.md#snapshot-recovery)处理。先用 `homenet rollback --dry-run` 预览，确认后用 `homenet rollback [快照文件名]` 恢复配置。软件版本和 VPS 上的改动不会跟着退回。

8090 只留给局域网。备份、订阅链接、密钥和令牌别贴到网上。Tailscale 状态要另存。普通安装不改路由器防火墙，确认启用出口后才管理转发。VPS 只管理自己添加的节点端口规则。详见[安全说明](SECURITY.md)。

<a id="架构概览"></a>

## 架构概览

[Web 控制台](https://github.com/nbsean/HomeNet-web)和 LuCI 通过 rpcd 调用 `homenet`。`/etc/homenet/` 下的 `intent.json` 存设置，`secrets.yaml` 存凭据。[契约 4](contracts/README.md)说明接口，Schema v5 表示配置格式。`homenet_version` 显示包版本，例如 `1.0.0_rc4-r1`。

<details>
<summary>从源码构建</summary>

准备 [Go 1.24+](go.mod), Python 3.9+, POSIX sh, GNU tar, gzip。只构建 ARM64 主程序用 `sh scripts/release/build-core.sh arm64 ./homenet-arm64`。Web 和 LuCI 先按[前端核验步骤](scripts/README.md#离线生成-vps安装器和-web)取得 [frontend.lock.json](frontend.lock.json) 指定的文件。签名 APK 见[构建指南](scripts/README.md#离线构建与签名)。[完整发布构建](scripts/release/release-build.sh)使用 Go 1.26.11，把接入包的校验值写入主程序。

</details>

[更新记录](CHANGELOG.md) · [支持范围](https://github.com/nbsean/HomeNet-docs/blob/main/docs/ROADMAP.md) · [GPL-3.0-or-later](LICENSE) · [第三方声明](THIRD_PARTY_NOTICES.md) · [Web 声明](https://github.com/nbsean/HomeNet-web/blob/main/homenet-web/NOTICE.md)

## 🙏 致谢

- **运行时与生态**：[OpenWrt](https://openwrt.org/)（rpcd / ubus）、[LuCI](https://github.com/openwrt/luci)、[OpenClash](https://github.com/vernesong/OpenClash)、[Mihomo](https://github.com/MetaCubeX/mihomo)、[meta-rules-dat](https://github.com/MetaCubeX/meta-rules-dat)、[Nezha 哪吒监控](https://github.com/nezhahq/nezha)、[Xray-core](https://github.com/XTLS/Xray-core)、[Go](https://go.dev/)、[go-yaml](https://github.com/yaml/go-yaml)、[GNU Bash](https://www.gnu.org/software/bash/)、[curl](https://curl.se/)。
- **视觉灵感**：感谢 [@hamster1963](https://github.com/hamster1963) 的 [nezha-dash](https://github.com/hamster1963/nezha-dash) 为卡片式仪表盘提供设计灵感；前端以纯 CSS 与原生 JavaScript 独立实现，未复用上游任何源代码或素材。
