# HomeNet · 更新记录 / Changelog

## 1.0.0-rc.9

- 锁定并接入全新设计的 [HomeNet-web](https://github.com/nbsean/HomeNet-web) `v1.0.0-rc.8`（Web v2）控制台：基于 Preact + TypeScript 重写，采用暖石色浅/深双主题，恢复 24 个品牌 SVG 与 16 类分类图标，优化 1,439 项服务显示名与克制的产品文案。
- 改进交互与信息架构：分流页改为单任务直接预览/保存并支持显式批量编辑与撤销；VPS 改用对齐的数据清单与 `···` 菜单；入站页拆分为上方双概览卡（含代理入站开关）与独立 2 列卡片网格；系统页收口为单列带箭头清单行。
- 后端 Go 代码、40 个 [RPC 契约](contracts/README.md)、Schema v5 与 12 件发布布局均无变动；安装后 Web 体积降至约 295 KiB（低于 472 KiB 硬上限）。

### English

- Pins and ships the redesigned [HomeNet-web](https://github.com/nbsean/HomeNet-web) `v1.0.0-rc.8` (Web v2) console: rewritten in Preact + TypeScript with Warm Stone light/dark themes, 24 brand SVG logos, 16 category icons, 1,439 polished service display names, and clearer product copy.
- Improves usability and layout: Services now uses direct single-task preview/save plus an explicit batch editing mode with undo; VPS uses an aligned data list with `···` action menus; Inbound splits into two overview cards (including a toggle switch for Proxy Inbound) above an independent 2-column entry grid; System uses a unified single-column chevron link list.
- Zero changes to the Go backend, 40 [RPC contracts](contracts/README.md), Schema v5, or the 12-asset release layout. Installed Web size drops to ~295 KiB, well under the 472 KiB budget.

## 1.0.0-rc.8

- 发布附件从 28 件散包收口为 **12 件**：按包格式与架构合并为 7 个无二次压缩 `.tar` 套装（3 个 APK、4 个 IPK）、1 个审计归档（`audit.tar`）、2 个脚本、公钥与 `sha256sums`。安装器与应用内 `homenet-access` 安装均支持安全验签解包并在写包前删掉临时 `.tar`，同时向下兼容旧版散包（`--offline` / `--previous`）。
- `homenet-serve` 改为按需从源码编译，不再随默认发布分发；精简口语化五仓说明与发布模板，并清理了一批无调用函数、历史移植台账与旧测试/手工 QA 脚本。

### English

- Release attachments are consolidated from 28 loose files into **12**: 7 uncompressed single-architecture `.tar` bundles (3 APK, 4 IPK), 1 audit archive (`audit.tar`), 2 installer scripts, the APK public key, and `sha256sums`. Both `install-openwrt.sh` and the in-app `homenet-access` installer verify and extract archives safely, removing temporary `.tar` files before package installation while remaining backward-compatible with legacy loose packages (`--offline` / `--previous`).
- `homenet-serve` is now built on demand from source instead of bundled in default releases. User guides and release templates are rewritten in plain language, and dead code, legacy shell test branches, and retired manual QA scripts are removed.

## 1.0.0-rc.7

- APK、IPK 核心包及 SDK 构建显式保留 `/etc/homenet` 与 `/etc/homenet/keys.d` 的 `0700` 权限，避免升级覆盖目录权限；`homenet` `postinst` 在 `homenet-media` 未运行时改用 `start` 而非 `restart`，消除旧版 opkg / QWRT 升级时的 `Not found` 输出。
- 前端控制台与 LuCI 1/2 迁至 [HomeNet-web](https://github.com/nbsean/HomeNet-web)，文档站迁至 [HomeNet-docs](https://github.com/nbsean/HomeNet-docs)。主仓通过 `frontend.lock.json` 锁定来源证明与内容摘要消费预构建前端归档，支持前后端独立版本发布；4 个 OpenWrt 软件包、40 个 [RPC 契约](contracts/README.md)、Schema v5 与 28 件统一发布附件保持不变。

### English

- Core APK, IPK, and SDK builds now preserve `0700` permissions on `/etc/homenet` and `/etc/homenet/keys.d` across upgrades. The `homenet` `postinst` hook starts `homenet-media` when inactive instead of restarting it, removing `Not found` output on legacy opkg and QWRT upgrades.
- The Web console and LuCI 1/2 moved to [HomeNet-web](https://github.com/nbsean/HomeNet-web), and documentation moved to [HomeNet-docs](https://github.com/nbsean/HomeNet-docs). The main repository consumes attested frontend archives pinned in `frontend.lock.json` with independent frontend versioning, while keeping all 4 OpenWrt packages, 40 [RPC contracts](contracts/README.md), Schema v5, and 28 release assets unchanged.

## 1.0.0-rc.6

- 仅对 OpenClash 启停子进程设置 `C.UTF-8`，避免外层 `LC_ALL=C` 使 Ruby 3.2+ 按 US-ASCII 解析含中文的脚本而报语法错误。若 `start_fail` 触发自关闭，确认 `enable=0` 后立即回滚，无需等到就绪检查超时。
- Web 控制台在登出和重新登录时重置契约锁存状态，LuCI 1 在权限检查后清除会话令牌引用。全部 40 个 [RPC 方法](contracts/README.md)均有成功与失败响应模型。[Web 和 LuCI](https://github.com/nbsean/HomeNet-web/blob/main/frontend/README.md) 可使用固定的契约导出包离线构建，无需检出主仓。
- `install-openwrt.sh` 和 `bootstrap-openclash.sh` 改为离线生成，纳入发布附件清单和校验和检查。每版共 28 件附件，含 `sha256sums`。补充[旧版 opkg](https://github.com/nbsean/HomeNet-docs/blob/main/docs/legacy-opkg.md) 兼容测试，覆盖基于 OpenWrt 21.02 的 QWRT 和 BusyBox 工具。
- 构建 `vps/node-manager.sh` 时使用 Python `tokenize` 去除注释、合并多余空行，并比对处理前后的抽象语法树（AST），为 128 KiB 上传上限留出余量。
- 前端源码与测试迁至 [HomeNet-web](https://github.com/nbsean/HomeNet-web)，网站迁至 [HomeNet-docs](https://github.com/nbsean/HomeNet-docs)。主仓校验前端发布证明后离线打包。
- [VPS Caddy 构建与发布](https://github.com/nbsean/HomeNet-docs/blob/main/docs/vps-nodes.md)迁至 `HomeNet-vps-caddy`，[公开规则观测](rules/public/README.md)迁至 `HomeNet-rules`。主仓继续锁定所用 Caddy 制品并导出公开规则目录。

### English

- Only OpenClash service subprocesses use `C.UTF-8`. This prevents Ruby 3.2+ from parsing UTF-8 scripts as US-ASCII when the parent sets `LC_ALL=C`. If `start_fail` disables OpenClash, rollback starts as soon as HomeNet confirms `enable=0`, without waiting for the readiness timeout.
- The Web console resets its contract check on logout and sign-in. LuCI 1 clears the session token reference after permission checks. Success and failure response models now cover all 40 [RPC methods](contracts/README.md). [Web and LuCI](https://github.com/nbsean/HomeNet-web/blob/main/frontend/README.md) can build offline from a pinned contract export without a checkout of the main repository.
- Offline builds generate `install-openwrt.sh` and `bootstrap-openclash.sh`. The release checks the exact asset list and both scripts' checksums. Each release has 28 assets including `sha256sums`. New [legacy opkg tests](https://github.com/nbsean/HomeNet-docs/blob/main/docs/legacy-opkg.md) cover QWRT based on OpenWrt 21.02 and its BusyBox tools.
- The `vps/node-manager.sh` build uses Python's `tokenize` to strip comments and collapse extra blank lines. It verifies that the abstract syntax tree (AST) stays identical, leaving more room under the 128 KiB upload limit.
- [HomeNet-web](https://github.com/nbsean/HomeNet-web) owns the console and LuCI sources and tests. [HomeNet-docs](https://github.com/nbsean/HomeNet-docs) hosts the guides. HomeNet verifies frontend attestations before offline packaging.
- [VPS Caddy builds and releases](https://github.com/nbsean/HomeNet-docs/blob/main/docs/vps-nodes.md) moved to `HomeNet-vps-caddy`. [Public rule monitoring](rules/public/README.md) moved to `HomeNet-rules`. The main repository pins the Caddy artifacts it consumes and exports the public rule catalog.

## 1.0.0-rc.5

- 第一阶段（Phase 1）按需编译匹配规则，减少短时 RPC 启动、配置解析和预检的开销。限制控制器请求耗时和响应大小，降低大配置下的内存压力。
- 第二阶段（Phase 2）减少重复轮询，复用已授权的控制器连接，限制热重载后的就绪等待。Web 按需加载编辑器，未变更的静态资源可通过 HTTP 304 复用。Go 构建保留源码行号，主程序硬上限调整为 8 MiB，压缩核心包和安装后 Web 仍分别限 3 MiB 和 472 KiB。
- 适配[哪吒 V2 文件读取权限](https://github.com/nbsean/HomeNet-docs/blob/main/docs/nezha-export.md)。新版面板要求同时授予服务器读、写权限，令牌确有写能力。日常同步仍只读，管理员或超出所需范围的令牌会触发告警。回读失败时可按阶段排查，保留上次可用缓存。
- [Naive 证书续期](https://github.com/nbsean/HomeNet-docs/blob/main/docs/acme-renew.md)分别验证 HTTPS 和 QUIC。仅在确认受管标准 Caddy 仍出示旧证书链时发送一次 `SIGUSR1`，复验后仍为旧链才允许重启回退。升级时请同步更新续期脚本和配套的 `naive-check`。
- [RPC 契约](contracts/README.md)统一生成方法签名、参数表、能力字段与 rpcd 权限清单。CI 自动检查生成结果，保留现有 40 个接口及其权限边界。

### English

- Phase 1 reduces startup work for short RPC calls, cuts parsing and preflight memory use, and bounds controller response sizes and request times.
- Phase 2 reduces polling, reuses authorized controller connections and bounds readiness checks after hot reloads. The Web console loads editors on demand and revalidates unchanged assets with HTTP 304. Go builds retain source line numbers. The core binary limit is now 8 MiB. Compressed core packages and installed Web files remain capped at 3 MiB and 472 KiB.
- Newer [Nezha V2 dashboards](https://github.com/nbsean/HomeNet-docs/blob/main/docs/nezha-export.md) require both server read and write permissions for file reads. The token can write. Routine sync only reads and warns about administrators or excessive permissions. Failed syncs identify the stage and preserve the last usable cache.
- [Naive certificate renewal](https://github.com/nbsean/HomeNet-docs/blob/main/docs/acme-renew.md) checks HTTPS and QUIC separately. Managed standard Caddy receives a single `SIGUSR1` only when it still serves the previous chain. A fallback restart requires a second confirmation of that chain. Update the renewal script and matching `naive-check` together.
- The shared [RPC contracts](contracts/README.md) generate method signatures, input tables, capability fields and rpcd ACLs. CI checks for drift across the same 40 methods and permission boundaries.

## 1.0.0-rc.4

- 新增 Naive 出站、接管和表单。Mihomo 正式版从 v1.19.36 起检查实际能力，Smart 按探针结果放行。支持 HTTPS、QUIC、独立 SNI 与受限 CA，拒绝明文、跳过证书校验或有损转换。
- [受管 Naive 节点](https://github.com/nbsean/HomeNet-docs/blob/main/docs/vps-nodes.md#naive-部署)默认使用 sing-box 1.14.11，可选 HTTPS 或 QUIC 传输。为确保逐目标检查保留地址，受管 sing-box 和标准 Caddy 只代理 TCP，禁止 UoT。自定义制品和外部节点默认关闭 UoT。自定义制品需固定摘要，启用 UoT 还须声明能力并通过 UDP 回显检查。
- 推荐 OpenWrt 25.12.7，主程序、Web、LuCI 和可选接入包提供签名 APK。安装器默认校验并使用同版公钥 `homenet.pub`。[旧系统](https://github.com/nbsean/HomeNet-docs/blob/main/docs/legacy-opkg.md)保留 opkg/IPK 兼容。跨系统请按目标格式重装，降级需恢复与旧程序匹配的配置和凭据。
- 修复旧版 procd 实例状态误判。安装器分别记录 Web 自启动和运行状态，升级时按原状态恢复，并尊重控制台的停用设置。

### English

- Adds Naive profiles, import and capability checks for standard Mihomo from v1.19.36 and compatible Smart builds. TLS verification is required.
- Managed sing-box supports HTTPS or QUIC transport. Both managed sing-box and standard Caddy carry TCP only. UoT defaults to off on custom and external nodes. Custom artifacts require a pinned digest, explicit UDP support and a successful UDP echo test to enable UoT.
- Recommends OpenWrt 25.12.7 with signed APKs and automatic public key verification. Legacy opkg/IPK support remains available. Keep matching backups for rollback.
- Fixes service detection on older procd versions and restores Web startup and runtime settings separately during upgrades.

## 1.0.0-rc.3

- 通用接管根据规则和代理组关系还原业务分流与服务出口，支持可等价重建的直出、中转混合拓扑和 Smart 策略。预览列出已吸收的规则、保留的专属规则、优先级冲突与手动补配项。展开表超限默认阻断，适用时可二次确认按默认分流纯净接管。
- 新接管采用短语义 ID 与简洁的机场风显示名，保留地区和运营商等辨识信息，清除倍率、叠加图标与重复前缀。已有配置和手动固定保持原名。
- 断网检测将短时波动与已确认故障分开，按路径和切换代复核，避免旧连接干扰新判断。诊断按原因汇总，双栈状态仅供观察，不自动换族或解除手动固定。
- 减少接管、控制器响应和预检的内存开销。同稿仅在生效配置、内核和依赖摘要一致且验证未过期时复用，缺少缓存会说明原因并完整重检。预检每 100 毫秒检查内存压力，取消时回收 Linux 预检进程组。
- UPX 与标准内核共用准入条件。部分 ARM64 压缩内核单次启动即占约 60 MiB，运行期间难以回收。等待或触发内存保护时会提示低内存设备在 OpenClash 中换用功能匹配的标准未压缩内核。详见[排障指南](https://github.com/nbsean/HomeNet-docs/blob/main/docs/troubleshooting.md)。
- 修复 OpenWrt 和 LuCI 模式下启动时探测 REST 接口产生的 404。独立部署请同步升级 `homenet-serve` 和 Web 文件。
- 安装后的 Web 文件硬限调整为 472 KiB。主程序和压缩核心包上限分别调整为 7 MiB 和 3 MiB，保留余量告警。

### English

- Import previews show business and service routes, absorbed and retained rules, priority conflicts and manual steps. Compatible mixed relay and Smart groups are supported. Discarding oversized rule tables requires a second confirmation.
- New imports use short IDs and cleaner labels that retain region and provider details. Existing names and manual pins stay intact.
- Outage detection separates transient stalls from confirmed failures by path and switch generation. Diagnostics group failures by cause. Dual-stack observations never trigger automatic address-family changes.
- Import and controller processing use less memory. A recent static check can be reused only while the active configuration, core and dependencies still match. Missing caches trigger a full check. Pressure checks run every 100 ms and cancellation cleans up the Linux precheck process group.
- UPX no longer adds a separate admission threshold. Some packed ARM64 cores use about 60 MiB at startup. On low-memory devices, use a compatible uncompressed core in OpenClash if checks repeatedly wait or stop.
- Fixed the startup 404 in OpenWrt and LuCI RPC mode. Standalone users should update `homenet-serve` and the Web files together.
- The installed Web limit is 472 KiB. Core binaries and compressed core packages are capped at 7 MiB and 3 MiB respectively. Headroom warnings remain enabled.

## 1.0.0-rc.2

- 首次公开预发布，支持 OpenWrt 23.05 和 24.10 的 `opkg`。请按[安装指南](https://github.com/nbsean/HomeNet-docs/blob/main/docs/getting-started.md)指定 `--version v1.0.0-rc.2`。rc.1 仅保留源码标签，未发布附件。
- 修复 GitHub 改写附件名导致下载或校验失败的问题。四个包的文件名统一使用 `1.0.0-rc.2-1`，安装、备份、恢复检查和 Web 下载接入包均使用同一规则。包内版本和 `homenet_version` 保留 `1.0.0~rc2-1`，可按版本顺序升级到 `1.0.0-1`。

### English

- First public prerelease for OpenWrt 23.05 and 24.10 with `opkg`. Follow the [installation guide](https://github.com/nbsean/HomeNet-docs/blob/main/docs/getting-started.md) and specify `--version v1.0.0-rc.2`. Only the source tag is available for rc.1.
- Fixed download and checksum failures caused by GitHub renaming assets. All four packages use `1.0.0-rc.2-1` in filenames, including for backups, recovery checks and Web downloads of the access package. The package metadata and `homenet_version` retain `1.0.0~rc2-1`, which sorts before `1.0.0-1`.

## 1.0.0-rc.1

- 首个候选版，支持在 OpenWrt 23.05 和 24.10 上使用 opkg 安装。仓库尚无稳定版。OpenWrt 25.12 的 apk 支持计划后续提供。
- 在[独立控制台](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md)或 LuCI 2 预览 OpenClash 接管方案，也可以用订阅或自建节点新建配置。保存后可核对各项业务的出口和 DNS，再确认应用。检查失败时尝试恢复原配置。
- 此标签未发布安装包，请使用 rc.2。

### English

- First release candidate for OpenWrt 23.05 and 24.10 with opkg. There is no stable release yet. OpenWrt 25.12 support with apk is planned.
- Preview OpenClash adoption or start with a subscription or self-hosted nodes in the [standalone console](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md) or LuCI 2. Review routing and DNS before applying. HomeNet attempts to restore the previous configuration if checks fail.
- No packages were published for this tag. Use rc.2.
