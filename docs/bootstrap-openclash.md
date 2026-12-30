<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
# 干净环境初始化：`bootstrap-openclash.sh`

`bootstrap-openclash.sh` 用于在**刚刷好的干净 OpenWrt** 上检查并按需安装 OpenClash 运行依赖。脚本采用 POSIX sh，兼容 BusyBox ash，不随路由器包安装。从同版发布附件取得，按[安装指南](./getting-started.md)用独立确认的清单摘要校验脚本后，再复制到路由器。

::: warning 仅用于干净环境
- 推荐 OpenWrt 25.12.7 和原生 `apk`。24.10.8 与 23.05 仅作历史兼容测试。
- **不要在已在运行的路由器（尤其是厂商定制固件）上执行。**
- 脚本默认拒绝部分厂商固件。
- 不支持的特定衍生机型会**无条件拒绝**（任何参数均不可越过）。
- 型号按 `/tmp/sysinfo/board_name`、`/tmp/sysinfo/model`、`/proc/device-tree/model` 与 `/etc/board.json`（`model.id` / `model.name`）识别；任一来源命中即拒绝，全部无法读取时按未知型号拒绝（可加 `--force` 越过）。
:::

## 用法

```sh
sh bootstrap-openclash.sh                # 等同 --check：只报告，不改任何东西
sh bootstrap-openclash.sh --apply        # 只安装缺失的依赖
```

默认 `--check` 只报告防火墙类型、包管理器和缺失的包，不修改系统。

## 检查与安装的依赖

与 `homenet doctor --env`（`internal/runtime/envcheck.go`）检查的依赖一致，外加当前防火墙对应的 TPROXY 模块：

| 包 | 用途 |
|---|---|
| `bash`、`curl`、`ca-bundle` | OpenClash 脚本环境及 HTTPS 访问。HomeNet 用 `curl` 探活和调用 Nezha，主包未声明额外 依赖 |
| `ip-full`、`jsonfilter`、`kmod-tun`、`unzip`、`ruby`、`ruby-yaml`、`dnsmasq-full` | OpenClash 运行依赖 |
| `kmod-nft-tproxy`（fw4）或 `iptables-mod-tproxy`（fw3） | 透明代理模块 |

脚本会报告 `luci-app-openclash` 和 Mihomo 内核是否存在。使用 APK 的系统需要自行准备可信的兼容 OpenClash。下载摘要不能取代本机签名信任，未通过验签时请停止。脚本不会安装或替换 Mihomo 内核。

## 安全保证

- 系统依赖仅通过包管理器从已配置的软件源安装。使用 APK 时先检查 `/etc/apk/keys`，缺少受信密钥时拒绝安装。脚本不删除软件包、不绕过依赖检查。
- APK 模式不接受本地 OpenClash 安装包，禁止自动强装、导入未知密钥或将 HomeNet 公钥用于信任第三方包。
- **不改用户配置。** 不修改防火墙区域、网络配置或已有的 OpenClash 配置：`--apply` 前后对 `/etc/config/{firewall,network,openclash,dhcp}` 与 `/etc/openclash/config/` 下的文件做 sha256 快照，原先存在的文件只要有任何变化就报错退出（软件包在原本不存在的位置创建默认配置除外）。
- **不替换 dnsmasq。** 已装 `dnsmasq` 时把 `dnsmasq-full` 报告为 `action_required`，由管理员手动替换（替换需要先删除正在提供 DNS 的软件包）。
- **幂等。** 依赖已齐全时 `--apply` 什么也不装，输出 `dependencies already installed`。
- 系统版本过低、找不到 `/etc/openwrt_release`、或没有 fw3 / fw4 时拒绝执行（`--check` 仍会报告防火墙为 `none`）。

## 测试

- 自动化测试使用 `HOMENET_BOOTSTRAP_ROOT` 和隔离的包管理器替身。
  - 覆盖默认只读检查、fw3 与 fw4、包管理器识别以及多次执行 `--apply`。
  - 检查配置保护、保留原有 `dnsmasq`、软件源校验及本地包拒绝逻辑。
  - 厂商固件与特定衍生机型拒绝规则、未知型号拒绝、旧版 OpenWrt 与非法参数拒绝。
- 同组测试已在纯 BusyBox ash 环境下跑通；**尚未在真实路由器上实机运行**。
