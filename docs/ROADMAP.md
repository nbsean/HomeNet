<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
# 支持范围与后续计划

这是 HomeNet 的首个候选版，仓库尚无稳定版。仅支持 OpenWrt 23.05 / 24.10 的 `opkg`。OpenWrt 25.12 的 `apk` 暂不支持，计划后续适配。

## 选用环境

先核对系统包管理器和处理器架构。安装器和手动步骤都使用 IPK。即使环境检查工具能识别 apk，也不能直接在 apk 系统安装 IPK。详见[安装与快速上手](./getting-started.md)。

## 功能边界

- 路由器上的 OpenClash 和 Mihomo 需单独准备。网络配置与接管结果取决于实际固件、内核和规则。
- 基本分流不要求配置远程服务器。仅在有相应管理权限和独立恢复通道时启用[远程节点管理](./vps-nodes.md)或[Tailscale 出口](./homenet-web.md#dedicated-access)。
- 保存配置、应用配置和更新软件包是独立操作。应用失败后的恢复不会撤销远端变更，也不能代替软件包备份。
