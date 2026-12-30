<div align="center">

# HomeNet

**面向 OpenWrt 家庭路由器的声明式 OpenClash / Mihomo 运维工具**

[![License](https://img.shields.io/github/license/nbsean/HomeNet?style=flat-square&color=blue)](LICENSE)
[![CI](https://img.shields.io/github/actions/workflow/status/nbsean/HomeNet/validate.yml?branch=main&style=flat-square&label=CI)](https://github.com/nbsean/HomeNet/actions/workflows/validate.yml)
[![OpenWrt](https://img.shields.io/badge/OpenWrt-25.12.7-00B5E2?style=flat-square)](https://openwrt.org/)
[![Go](https://img.shields.io/badge/Go-1.24%2B-00ADD8?style=flat-square&logo=go&logoColor=white)](go.mod)

**简体中文** · [English](README.en.md)

[在线文档](https://github.com/nbsean/HomeNet-docs/blob/main/docs/index.md) · [快速安装](#快速开始) · [控制台预览](#控制台预览) · [核心能力](#核心能力) · [架构概览](#架构概览) · [升级与回滚](#升级指南) · [安全与合规](#安全与备份)

<!-- release:version -->

**v1.0.0-rc.7** · [功能版本](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md#feature-versions)

<!-- /release:version -->

</div>

---

**HomeNet** 让你用**声明式意图**管理 OpenWrt 上的 OpenClash（Mihomo 内核）：只需描述想要的策略与分流，由 `homenet` 编译校验，并以**带快照、探活与自动回滚的事务方式**安全发布到路由器。

> [!IMPORTANT]
> 本项目适合在低内存 OpenWrt 路由器上自维护 OpenClash 的个人用户。它**不是**代理内核、订阅服务或通用防火墙管理器：既不替代 OpenClash / Mihomo，也**默认不修改路由器防火墙规则**。[可选接入组件](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md#dedicated-access)在确认后管理 Tailscale 出口转发（VPS 节点管理只增删自己添加的节点端口规则，包括 Docker 和宿主机节点，不碰 SSH 及其他规则）。

## ✨ 核心亮点

- **自定义线路**。直连自建节点或订阅可作一层前置。前置和出口分别选择回落或拒绝，「快速复测」可在断联后提前检查。

- **流媒体出口与自动恢复**。为 YouTube、Netflix 和海外流媒体单独排列落地池、订阅或地区。可选择断联回落或拒绝。真实站点探活默认关闭，按组开启。[设置流媒体策略](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md#media-exits)

- **分流诊断和批量管理**。调整规则优先级时可预览流量和 DNS 的首条命中。还可核对运行规则、实测 DNS、查看订阅增减，批量整理自建节点。[控制台操作说明](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md)

- **零手改 YAML · 声明式编译**：只维护 `intent.json` 与 `secrets.yaml`，编译前执行无环、拨号约束、敏感组隔离等不变量校验，生成带版本摘要的暂存代际。
- **按服务分流**。在「业务分流 → 常用服务」从日常均衡起步，在「个人业务」单独设置游戏、支付或通话，核对出口和独立 DNS。[操作与断联说明](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md#service-routing)
- **事务化发布 · 失败自动回滚**：`apply` 自动完成加锁 → 白名单快照（含 `.sha256`）→ 原子发布 → 探活，探活失败时尝试恢复原配置。日常修改订阅或规则优先热重载，切换期间部分连接可能需要重连。
- **独立低内存控制台 `homenet-web`**：预先打包的离线单页应用，专用 `uhttpd` 仅监听 LAN（默认端口 `8090`），路由器**无需 Python / Node.js / bash**，支持浅色/深色主题与中英双语。
- **接管或新建**。已有 OpenClash 配置可以先只读预览，再决定是否接管。新建配置时可以使用订阅或仅自建节点，两种来源都能单独选择业务预设。

---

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

---

<a id="快速开始"></a>

## 🚀 快速开始

> 当前为 HomeNet 预发布版本，仓库尚无稳定版。推荐 OpenWrt 25.12.7 与 `apk`。24.10.8 和 23.05 仅作历史兼容测试，厂商固件须另行核实补丁和包架构。

### 运行环境要求

| 项 | 要求 |
|---|---|
| OpenWrt | 推荐 25.12.7 · `apk` |
| 架构（`homenet`） | `aarch64_cortex-a53` · `aarch64_generic` · `x86_64`。旧版架构见下方格式清单，不提供 armv7 / mipsel。 |
| OpenClash & Mihomo | 必需。`/etc/openclash` 与 `/etc/openclash/core/clash_meta`（最低 `v1.19.2`，Trojan 入站需 `v1.19.3`，AnyTLS 需 `v1.19.34`，Naive 出站需通过能力检测，建议正式版 `v1.19.36` 起） |
| 系统工具 | HomeNet 通过 `curl` 探活和调用 Nezha。HomeNet 本身无需 Python、Node.js、Ruby 或 bash。OpenClash 的运行依赖请另按[初始化指南](https://github.com/nbsean/HomeNet-docs/blob/main/docs/bootstrap-openclash.md)核对。 |

### 1. 下载并安装（推荐）

从同一个候选版本取得安装器和所有组件。先备份原包、配置与凭据，确认可通过独立管理通道恢复。如有同名冲突包，先按[冲突处理](https://github.com/nbsean/HomeNet-docs/blob/main/docs/legacy-migration.md)停止相关服务并卸载冲突包。切勿强制覆盖。

附件可用后，从 [GitHub Releases](https://github.com/nbsean/HomeNet/releases) 下载匹配的原生包。使用可信的同版安装器安装 APK 时，默认按固定 SHA-256 核对内置的 [HomeNet 公钥](packaging/apk/keys/homenet.pub)，无需改动系统信任库。请先准备兼容且可信的 OpenClash，无法验签时停止安装。详见[安装指南](https://github.com/nbsean/HomeNet-docs/blob/main/docs/getting-started.md)。

<!-- release:install -->

以下是 x86_64 的离线示例。按设备架构和包管理器选择下列一组归档，与 `sha256sums` 放在同一目录，无需解包。APK 安装还会从审计归档读取 `payloads.tsv`。路由器套装内含核心、Web、LuCI 和可选的 Access。安装器依次核验归档和所选包，在安装前删除临时归档。`--offline` 和 `--previous` 也支持旧版散包。将独立核实的清单 SHA-256 赋给 `NEW_SUM`。安装 APK 时，安装器自动核对内置公钥 `homenet.pub` 的 SHA-256，无需手动导入。先核对预演结果，再去掉 `--dry-run`。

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
> **自动选包**。从[目标版本发布附件](https://github.com/nbsean/HomeNet/releases)取得 `install-openwrt.sh`，先按[安装指南](https://github.com/nbsean/HomeNet-docs/blob/main/docs/getting-started.md)独立核验清单及脚本。旧版缺少附件时只用该标签的可信源码。安装器核对架构和 `sha256sums`。可追加 `--dry-run` 仅预览选包，预览不验证摘要或依赖。
> ```sh
> sh install-openwrt.sh --version v1.0.0-rc.7
> ```

安装器接受发布标签，附件请保留原名以核对 `sha256sums`。状态字段 `homenet_version` 返回已安装的原生版本，例如本次 APK 候选版为 `1.0.0_rc4-r1`。意图格式 Schema v5 和接口契约独立编号。尚无附件时可从可信源码构建，按[离线安装说明](https://github.com/nbsean/HomeNet-docs/blob/main/docs/getting-started.md#独立备份和离线续装)校验。

**按需启用的进阶功能**

- [哪吒 V2](https://github.com/nbsean/HomeNet-docs/blob/main/docs/nezha-export.md) 日常拉取使用专用 PAT 和服务器白名单。新版面板读取文件同时要求 `nezha:server:read` 和 `nezha:server:write`，令牌具有实际写权限。[VPS 管理](https://github.com/nbsean/HomeNet-docs/blob/main/docs/vps-nodes.md)另需一次性部署 PAT，可在授权服务器上执行命令。请先检查系统依赖、端口占用和恢复方案。
- [ACME](https://github.com/nbsean/HomeNet-docs/blob/main/docs/acme-renew.md) 需自有域名，并在 VPS 上预装和配置 acme.sh 或 lego。路由器不代办域名验证。
- [Tailscale 出口](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md#dedicated-access)需预装系统 Tailscale 并加 `--with-access` 安装同版 `homenet-access`。登录后须另行发布、后台批准并由客户端选用。

- **`homenet`**（必需）：Go 静态单二进制后端（CLI + rpcd ubus 插件），无额外 依赖。
- **`homenet-web`**（推荐）：独立完整控制台，安装后浏览器打开 `http://<路由器 LAN 地址>:8090/`（配置见 [homenet-web.md](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md)）。
- **`luci-app-homenet`**（可选）：LuCI 2 内嵌完整控制台、LuCI 1 提供状态卡片与控制台入口；安装后自动清 LuCI 缓存并重载 `rpcd`。

<details>
<summary>自行从源码构建路由器包</summary>

需要 [go.mod](go.mod) 指定的 Go 1.24+、Python 3.9+、POSIX sh、GNU tar 和 gzip。构建 APK 还需固定摘要的 ImageBuilder 工具及独立核验的签名输入，详见[离线构建与签名](scripts/README.md#离线构建与签名)。若只需 ARM64 主程序，可运行 `sh scripts/release/build-core.sh arm64 ./homenet-arm64`。

构建 Web 和 LuCI 包前，请按[前端归档核验步骤](scripts/README.md#离线生成-vps安装器和-web)用 GitHub CLI 获取 [frontend.lock.json](frontend.lock.json) 指定的制品。核验后可断网构建。

单包构建不会为主程序绑定接入包摘要。本地接入包默认修订号为 0，正式构建为 1。[完整构建流程](scripts/release/release-build.sh) 先确定接入包最终字节，再将其摘要绑定到主程序。两轮离线构建使用相同的 `SOURCE_DATE_EPOCH` 和固定的 Go 1.26.11 环境。先逐字节比对未签名的接入包并签名，再构建、比对主程序和其余包，完成 APK 签名与审计后才可创建草稿。

</details>

### 2. 接管或新建配置

- **已经在用 OpenClash**。点「接管现有配置」，先预览再确认。切换后失败时先核对恢复结果，待恢复时保留备份和事务记录，只重试原恢复目标。也可在终端操作。
  ```sh
  homenet adopt preview                    # 只读预览每一项迁移结果并获取确认码
  homenet adopt apply --confirm "$CONFIRM_CODE"  # 先将预览确认码赋给 CONFIRM_CODE
  # 仅在需要撤销接管时执行 homenet adopt restore
  ```
- **全新配置**。点「新建配置」，选择「订阅」或「仅自建」。仅自建的第一个节点无前置，成为默认落地池的唯一成员。再选日常均衡、专线优先或空白起步。复核草稿时核对空专用池的拒绝项，点「确认保存并检查」。检查通过后还需另行确认生效。

**首次设置**时，即使缺少 `intent.json`，旧版同名配置或孤立的活动标记仍会阻止新建和接管。请按[入门指南](https://github.com/nbsean/HomeNet-docs/blob/main/docs/getting-started.md)核对在用配置并另行备份，切勿直接删除。成功撤销接管后，`adopt-last` 仅指向保留的备份，不能据此再次撤销。

### 3. 日常常用命令

```sh
homenet                 # 不带参数进入交互菜单
homenet doctor          # 只读体检（内存、端口、DNS、节点、规则集、数据更新、安全）
homenet doctor --env    # 运行环境与内核能力探测（JSON）
homenet sync            # 编译意图 → 不变量检查 → 生成暂存代际 g4-…
homenet apply --generation "$GENERATION_ID"  # 先将 sync 输出的代际编号赋给 GENERATION_ID
# 需要重启时，在确认维护窗口后再给 apply 加 --window
homenet rollback --dry-run  # 仅预演，确认需要回滚后再去掉 --dry-run
homenet tidy                # 仅预览。确认后用 homenet tidy --apply 写入，再同步并生效
```

---

<a id="核心能力"></a>

## 🧩 核心能力

| 领域 | 能力说明 |
|---|---|
| **按需分流** | 三种业务预设都按层匹配。可单独停用服务或下载分类，让流量继续匹配后续规则。「空白起步」关闭默认服务，保留个人业务、自定义规则、优先级和独立 DNS。详见[分流与个人例外](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md#按需启用规则)。 |
| **声明式编译与凭据隔离** | `intent.json` 零明文凭据，仅引用 `secrets.yaml`；三色 DFS 校验 I-1~I-5 不变量与 C1-C10 规则序；写入带 `.cfg.lock` 与 `base_revision` 乐观锁；`apply --generation` 检测意图/凭据漂移（`E_STALE`）；Reality 节点默认支持 `X25519MLKEM768`（可按节点开关），无标准版本号的 alpha / Smart 内核通过内存配置预检放行 |
| **事务发布、热重载与回滚** | 白名单快照（附 `.sha256`）+ pending 标记 + 探活；修改订阅、节点、策略组或规则时优先热重载，必要时另行确认维护窗口；退出码明确区分成功(`0`) / 预检失败(`1`) / 已回滚(`2`) / 回滚失败(`3`) |
| **订阅状态与故障切换** | 控制台实时展示订阅在线节点数、更新时间、流量与到期预警并支持单订阅手动热更新；中转节点自动经前置组故障切换；代理全挂时内核规则集/地理数据下载自动直连 |
| **规则集与地理数据更新** | 「自定义规则集」支持添加、批量导入、停用与排序（私密链接入凭据库）；每周自动热更新 GeoIP / GeoSite 及 Smart 内核 LightGBM 模型，失败保留旧文件不循环重试 |
| **受控规则更新** | 在「更新与体检 → 规则更新 → 本机复核」查看候选对业务、流量和 DNS 的影响。周期查新不授予切换许可。[核对范围与恢复](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md#local-review) |
| **外部回连与三段隔离** | `local` / `public`（强制加密）监听器各自独立 `sub-rules`，三段隔离私网与路由器地址；支持 `inbound rotate` / `export`（不含服务端私钥） |
| **Nezha V2 与 VPS 统一节点管理** | 日常拉取限定 4 个只读 MCP 工具与服务器白名单；部署任务使用单独的一次性 PAT，支持 Docker 托管（每节点独立容器、共享端口（默认 443）只读 SNI 分流、接管/编辑/还原、内核滚动升级）、宿主机方式（systemd 服务，六种协议，不需要 Docker）及已有第三方节点识别（`homenet vps discover`），详见 [vps-nodes.md](https://github.com/nbsean/HomeNet-docs/blob/main/docs/vps-nodes.md) |
| **多入口控制台与体检** | `homenet-web`（独立 LAN 控制台，中英双语）、`luci-app-homenet`（LuCI 1/2 双外壳）、`homenet-serve`（可选独立 REST+SSE 服务，随 Release 附件发布）；`homenet doctor` 只读体检与 Smart 改写 / DNS 跟随漂移检测 |

> 本版更新请查阅 [CHANGELOG.md](CHANGELOG.md)。

---

<a id="架构概览"></a>

## 🏗️ 架构概览

```mermaid
flowchart TD
    UI1["浏览器 · homenet-web<br/>独立 uhttpd (LAN :8090)"] --> UBUS
    UI2["浏览器 · LuCI 1 / LuCI 2<br/>luci-app-homenet"] --> UBUS
    UBUS["/ubus → rpcd<br/>ACL: read / diag / admin"] --> BIN
    SSH["SSH 终端"] --> BIN["/usr/bin/homenet<br/>Go 静态单二进制 (CLI + rpcd)"]

    BIN --> ETC["/etc/homenet/<br/>intent.json + secrets.yaml<br/>→ 编译器 → 暂存代际 g4-…"]
    BIN --> ADOPT["未接管模式<br/>只读预览 / 接管 / 新建"]
    BIN --> NEZHA["Nezha V2 面板<br/>只读拉取 / VPS 节点管理"]

    ETC --> TXN["事务引擎<br/>快照 → 停服/热重载 → 发布 → 探活 → 提交/自动回滚"]
    ADOPT --> TXN
    TXN --> OC["OpenClash + Mihomo 内核 (clash_meta)"]
```

| 组件 | 说明 |
|---|---|
| `homenet` | `CGO_ENABLED=0` 静态单二进制，安装为 `/usr/bin/homenet`，经 `/usr/libexec/rpcd/homenet` 软链同时提供 rpcd ubus 后端 |
| `homenet-web` | 独立离线 SPA 控制台，专用 uhttpd 仅监听 LAN，经同源 `/ubus` 调用 rpcd，不依赖 LuCI（见 [homenet-web.md](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md)） |
| `luci-app-homenet` | LuCI 1（Lua）与 LuCI 2（JS）双外壳；LuCI 2 内嵌完整控制台，LuCI 1 提供状态卡片与独立控制台入口 |
| 接口契约 | 契约 4 规定 ubus 和 CLI 的 JSON `envelope`（`code` / `detail_code`），见 [contracts/](contracts/README.md)。Web 和 LuCI 按自身主版本生成[核心包最低依赖](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md#web-package)。 |
| 托管判定 | 依据 `/etc/homenet/intent.json`（可用 `HOMENET_ETC` 覆盖）：不存在即「未接管」，`sync` / `apply` 拒绝写入，引导走接管或新建 |

<details>
<summary>查看 rpcd ACL 权限分组与仓库目录结构</summary>

#### rpcd ACL 分组（`luci-app-homenet` / `homenet-web` 同构）

| ACL 组 | 权限 |
|---|---|
| `luci-app-homenet` / `homenet-web` | 只读：状态、审计、快照、任务状态、意图与凭据元数据、Nezha 状态、`homenet_web` 端口配置（`homenet-web` 另含 `session.access` / `session.destroy`） |
| `*-diag` | 探活、Nezha 拉取、数据刷新和订阅更新 |
| `*-admin` | sync / apply / rollback 任务、意图与凭据写入、入站轮换与导出、Nezha 导入、VPS 节点管理 |

#### 仓库目录与边界

| 路径 | 内容 |
|---|---|
| [cmd/](cmd) | 主程序、独立服务和可选接入组件的入口 |
| [internal/](internal) | `surface`、`txn`、`policy`、`compiler`、`intent`、`vault`、`inbound`、`nezha`、`runtime`、`task`、`platform`、`redact`、`serve` |
| [contracts/](contracts/README.md) | 契约 4 JSON Schema、ubus 方法清单与 ACL 组定义 |
| [HomeNet-web](https://github.com/nbsean/HomeNet-web) | 独立离线控制台源码、打包脚本与 UI 测试 |
| [LuCI](https://github.com/nbsean/HomeNet-web/blob/main/luci-app-homenet/README.md) | LuCI 1 / LuCI 2 插件外壳与打包脚本 |
| [packaging](packaging) | 公共载荷、安装与卸载脚本、原生封装和 `keep.d` |
| [openclash/](openclash/README.md) | 编译骨架 `HomeNet-v4.skeleton.yaml` |
| [快照恢复](https://github.com/nbsean/HomeNet-docs/blob/main/docs/troubleshooting.md#snapshot-recovery) | 快照与回滚规范 |
| [security/](security/README.md) | VPS 侧 TLS 证书工具 |
| [vps/](vps) | 仅在 VPS 运行：由 `vps/node-manager/` 生成的 `node-manager.sh`（统一管理 VPS 上的全部节点：Docker、宿主机、第三方，见 [vps-nodes.md](https://github.com/nbsean/HomeNet-docs/blob/main/docs/vps-nodes.md)）、`discover-nodes.sh`（识别已有节点）与 `acme-renew.sh`（证书续期，见 [acme-renew.md](https://github.com/nbsean/HomeNet-docs/blob/main/docs/acme-renew.md)） |
| [scripts/](scripts/README.md) | 发布构建、CI 门禁与 rootfs 冒烟脚本 |
| [tests/](tests) | 仓库级测试。控制台单元测试和浏览器测试见 [HomeNet-web](https://github.com/nbsean/HomeNet-web/tree/main/homenet-web/tests) |
| [HomeNet-docs](https://github.com/nbsean/HomeNet-docs/blob/main/docs/index.md) | 路线图、专题文档与排障手册 |

> README 与 HomeNet-docs 不随路由器包安装。安装内容以包规格和原生管理文件为准。

</details>

---

<a id="升级指南"></a>

## 🔄 升级指南

以下升级步骤适用于同系列配套包。先核对[版本边界](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md#web-package)。

> [!WARNING]
> 需要[独立备份或离线升级](https://github.com/nbsean/HomeNet-docs/blob/main/docs/getting-started.md#独立备份和离线续装)时，可用 `--backup-only` 或 `--offline`。配置备份限已有的 Web UCI、意图和凭据文件。请另行核对并备份 Tailscale 状态和回连启动保护。安装器按指定的发布标签选取修订号 1 的配套包，升级请选更高发布版本，勿强制覆盖。中断后凭首次记录的摘要续装。使用 `--check-only` 核对本机状态，按需另加 `--check-network`。
>
> 升级前建议使用[受保护升级](https://github.com/nbsean/HomeNet-docs/blob/main/docs/getting-started.md#受保护升级)检查空间并保留恢复包。手动安装时请同时升级所有已用组件，**不要**使用任何 `--force-*` 参数。


- **固件升级**。请用 `sysupgrade -l` 核对 `/lib/upgrade/keep.d/homenet` 覆盖的 `/etc/homenet/` 和 Web UCI 配置，另存独立加密备份。跨系统应在干净目标上原生重装、恢复兼容配置，切勿复制旧包数据库。
- 先备份意图和凭据，一并升级已安装的接入组件。升级后重新同步并核对预览。详见[升级指南](https://github.com/nbsean/HomeNet-docs/blob/main/docs/getting-started.md#受保护升级)。
- 推荐使用安装脚本。它会拒绝降级，并在包版本相同但程序文件不同的情况下停止。安装后还会核对程序文件、核心包的 RPC 链接和已安装的 LuCI 资源链接。手动安装时，包管理器提示已是最新并不能证明候选版已被替换。
- **配置回滚**：执行 `homenet rollback [快照文件名]` 原子恢复；若上次 `apply` 残留未完成事务（`pending` / `tx-state.json`），须先回滚后才可再次发布。

---

<a id="安全与备份"></a>

## 🛡️ 安全与备份

| 主题 | 做法 |
|---|---|
| 快照与回滚 | 存放在 `/root/openclash_backups/openclash-backup-<时间>-<pid>-<8hex>.tar.gz`（附 `.sha256`，权限 `0600`，默认保留 2 份），不写 `/tmp`；失败或收到 `SIGINT/SIGTERM` 自动回滚 |
| 凭据与脱敏 | `/etc/homenet`、`sec_providers`、Nezha 缓存为 `0700`，凭据文件 `0600` 原子写入并拒绝软链；秘密绝不经命令行参数传递，读接口与 CLI 输出强制经脱敏校验 |
| 网络边界 | `public` 入站仅允许加密协议并强制三段隔离；`homenet doctor` 检查管理 API 绑定与密钥强度；核心包不修改路由器防火墙，可选接入组件只在确认后管理出口转发（VPS 节点管理仅维护带 `homenet:` 标记的端口规则） |
| 仓库红线 | 严禁提交真实 IP、UUID、私钥、订阅链接、面板密码或 PAT；[.gitignore](.gitignore) 与 [validate.yml](.github/workflows/validate.yml) 仅辅助检查，请在提交前人工复核。详见 [SECURITY.md](SECURITY.md) |

---

## 🤝 分支与贡献

- 文本文件统一 UTF-8（无 BOM）+ LF 换行；提交前请确保全部 CI 检查通过。
- 版本记录与已知问题见 [CHANGELOG.md](CHANGELOG.md)，支持范围与后续计划见 [ROADMAP.md](https://github.com/nbsean/HomeNet-docs/blob/main/docs/ROADMAP.md)。

---

## 📄 许可证与第三方声明

- 本项目源码按 **GPL-3.0-or-later** 许可发布，全文见 [LICENSE](LICENSE)。
- 预编译主程序 `homenet` 静态链接的 Go 标准库（BSD-3-Clause）与 `go.yaml.in/yaml/v3`（MIT AND Apache-2.0）许可与声明全文见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)（随 `homenet` 包安装至 `/usr/share/doc/homenet/`，并随 Release 附带）；`homenet-web` 许可说明见 [NOTICE.md](https://github.com/nbsean/HomeNet-web/blob/main/homenet-web/NOTICE.md)。

## 🙏 致谢

本项目依赖或对接以下开源项目（仅表示感谢，不代表上游背书或合作关系）：

- **运行时与生态**：[OpenWrt](https://openwrt.org/)（rpcd / ubus）、[LuCI](https://github.com/openwrt/luci)、[OpenClash](https://github.com/vernesong/OpenClash)、[Mihomo](https://github.com/MetaCubeX/mihomo)、[meta-rules-dat](https://github.com/MetaCubeX/meta-rules-dat)、[Nezha 哪吒监控](https://github.com/nezhahq/nezha)、[Xray-core](https://github.com/XTLS/Xray-core)、[Go](https://go.dev/)、[go-yaml](https://github.com/yaml/go-yaml)、[GNU Bash](https://www.gnu.org/software/bash/)、[curl](https://curl.se/)。
- **视觉灵感**：感谢 [@hamster1963](https://github.com/hamster1963) 的 [nezha-dash](https://github.com/hamster1963/nezha-dash) 为卡片式仪表盘提供设计灵感；前端以纯 CSS 与原生 JavaScript 独立实现，未复用上游任何源代码或素材。
