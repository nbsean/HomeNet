# HomeNet · 更新记录 / Changelog

## 1.0.0-rc.4

- 新增 Naive 出站、接管和表单。Mihomo 正式版从 v1.19.36 起检查实际能力，Smart 按探针结果放行。支持 HTTPS、QUIC、独立 SNI 与受限 CA，拒绝明文、跳过证书校验或有损转换。
- [受管 Naive 节点](docs/vps-nodes.md#naive-部署)默认使用 sing-box 1.14.11，可选 HTTPS 或 QUIC 传输。为确保逐目标检查保留地址，受管 sing-box 和标准 Caddy 只代理 TCP，禁止 UoT。自定义制品和外部节点默认关闭 UoT。自定义制品需固定摘要，启用 UoT 还须声明能力并通过 UDP 回显检查。
- 推荐 OpenWrt 25.12.7，主程序、Web、LuCI 和可选接入包提供签名 APK。安装器默认校验并使用同版公钥 `homenet.pub`。[旧系统](docs/legacy-opkg.md)保留 opkg/IPK 兼容。跨系统请按目标格式重装，降级需恢复与旧程序匹配的配置和凭据。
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
- UPX 与标准内核共用准入条件。部分 ARM64 压缩内核单次启动即占约 60 MiB，运行期间难以回收。等待或触发内存保护时会提示低内存设备在 OpenClash 中换用功能匹配的标准未压缩内核。详见[排障指南](docs/troubleshooting.md)。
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

- 首次公开预发布，支持 OpenWrt 23.05 和 24.10 的 `opkg`。请按[安装指南](docs/getting-started.md)指定 `--version v1.0.0-rc.2`。rc.1 仅保留源码标签，未发布附件。
- 修复 GitHub 改写附件名导致下载或校验失败的问题。四个包的文件名统一使用 `1.0.0-rc.2-1`，安装、备份、恢复检查和 Web 下载接入包均使用同一规则。包内版本和 `homenet_version` 保留 `1.0.0~rc2-1`，可按版本顺序升级到 `1.0.0-1`。

### English

- First public prerelease for OpenWrt 23.05 and 24.10 with `opkg`. Follow the [installation guide](docs/getting-started.md) and specify `--version v1.0.0-rc.2`. Only the source tag is available for rc.1.
- Fixed download and checksum failures caused by GitHub renaming assets. All four packages use `1.0.0-rc.2-1` in filenames, including for backups, recovery checks and Web downloads of the access package. The package metadata and `homenet_version` retain `1.0.0~rc2-1`, which sorts before `1.0.0-1`.

## 1.0.0-rc.1

- 首个候选版，支持在 OpenWrt 23.05 和 24.10 上使用 opkg 安装。仓库尚无稳定版。OpenWrt 25.12 的 apk 支持计划后续提供。
- 在[独立控制台](docs/homenet-web.md)或 LuCI 2 预览 OpenClash 接管方案，也可以用订阅或自建节点新建配置。保存后可核对各项业务的出口和 DNS，再确认应用。检查失败时尝试恢复原配置。
- 此标签未发布安装包，请使用 rc.2。

### English

- First release candidate for OpenWrt 23.05 and 24.10 with opkg. There is no stable release yet. OpenWrt 25.12 support with apk is planned.
- Preview OpenClash adoption or start with a subscription or self-hosted nodes in the [standalone console](docs/homenet-web.md) or LuCI 2. Review routing and DNS before applying. HomeNet attempts to restore the previous configuration if checks fail.
- No packages were published for this tag. Use rc.2.
