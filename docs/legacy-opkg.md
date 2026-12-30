<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
# 旧版 OpenWrt 的 opkg 兼容说明

OpenWrt 24.10.8 与 23.05 仅保留历史兼容测试。建议优先使用 25.12.7 的原生 APK。旧系统即使安装成功，也不能据此认定已修复系统安全问题。厂商分支应另行核查补丁、架构和软件源。

从公开 RC3 升级时请使用目标版本配套的 [经校验的安装器](./getting-started.md) `install-openwrt.sh`。RC3 的旧卸载钩子会停止控制台并关闭自启。安装器在升级前分别记录运行与自启状态，校验安装文件后恢复，显式关闭的控制台保持关闭。手动执行裸包升级会绕过这项保护。若此前是手动安装，请先确认控制台开关与局域网地址，再按原设置恢复服务。

## 核对架构和已安装组件

```sh
opkg print-architecture
opkg list-installed | grep -E '^(homenet|homenet-web|luci-app-homenet|homenet-access) '
```

IPK 支持 `x86_64`、`aarch64_cortex-a53`、`aarch64_generic` 和部分旧固件的 `aarch64_cortex-a53_neon-vfpv4`。以包管理器实际接受的架构为准。Web 和 LuCI 使用 `all`。请从同一发布批次取得原件，按[安装与快速上手](./getting-started.md)使用统一安装器。勿改后缀、混装两种格式、替换包数据库或使用强制覆盖参数。

以候选标签 `v1.0.0-rc.4` 为例，主包文件名是 `homenet_1.0.0-rc.4-1_x86_64.ipk`。control 与状态字段为 `1.0.0~rc4-1`，早于 `1.0.0-1`。安装器使用标签选包。旧版已发布的 RC3 只有 IPK，跨系统请在干净目标上原生重装，再恢复经过验证的兼容配置。回退时保留旧程序能读取的一整套配置和凭据，切勿让旧程序直接加载含 Naive 的新凭据库。

## 旧系统的依赖与恢复

- 软件源应在 `opkg.conf` 启用 `option check_signature`。仅在干净系统上使用[初始化脚本](./bootstrap-openclash.md)。如果需要同时安装已核验的本地 OpenClash IPK，可执行 `sh bootstrap-openclash.sh --apply --openclash-ipk "$OPENCLASH_IPK" --openclash-sha256 "$OPENCLASH_SHA256"`。前者是本地绝对路径，后者为独立获取的 64 位小写 SHA-256。脚本不下载内核。APK 系统不接受此选项。
- 已确认的冲突包应先按[冲突处理](./legacy-migration.md)停服、备份，并从依赖方开始逐个卸载。仅对确认归属的包使用 `opkg remove <包名>`，不要强制卸载、删除共享网络依赖或清空配置。
- 安装器会复核包内容、安装脚本、链接及版本。即使 opkg 提示版本最新，仍须确认实际文件和服务状态。遇到断电、卡锁或空间不足，先留存恢复集，按[受保护升级](./getting-started.md#受保护升级)步骤处理。

## 判读升级提示

旧版主包的 `prerm` 停止 `homenet-media` 后，`postinst` 再执行 `restart`，会再次请求 procd 删除服务。QWRT 21.02 在服务已注销时会打印 `Command failed: Not found`。新钩子在服务处于 inactive 状态时直接启动。其他步骤出现同样的提示时，仍需核对具体命令。

`Collected errors:` 是 opkg 的汇总标题。请保留紧随其后的 `* 函数名` 明细和安装器退出码。

- 若 `resolve_conffiles` 明确提示新配置写入 `/etc/config/homenet_web-opkg`，opkg 保留了现有 Web 配置。即使退出码为 0，也应在本机比较两个文件，按需合并并确认控制台状态。
- 若 `pkg_run_script` 或 `opkg_configure` 报告钩子失败，或安装器非零退出，请保留恢复集并排查失败步骤。不要过滤错误输出或强制覆盖。

## 单包开发构建

需要仓库完整源码、Python 3.9+、GNU tar、gzip、POSIX sh 和 Go 工具链。归档按固定顺序、属主和时间戳生成，使用 `gzip -n -9`。现有四个 `build-ipk.sh` 入口均转发到 `packaging/opkg/build.sh`。

```sh
sh scripts/release/build-core.sh arm64 ./homenet-arm64
sh packaging/homenet/build-ipk.sh aarch64_cortex-a53 ./homenet-arm64 ./ipk
export HN_IPK_DRIVER="$PWD/packaging/opkg/build.sh"
sh luci-app-homenet/build-ipk.sh ./ipk
sh homenet-web/build-ipk.sh ./ipk
sh packaging/homenet-access/build-ipk.sh aarch64_cortex-a53 ./ipk
```

单包开发构建没有接入包绑定，本地接入包默认修订号为 0。需要与发布件一致的绑定时，使用[完整离线构建](https://github.com/nbsean/HomeNet/blob/main/scripts/README.md#离线构建与签名)。
