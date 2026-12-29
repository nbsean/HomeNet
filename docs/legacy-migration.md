<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
# 冲突包与恢复

全新设备可直接按[安装指南](./getting-started.md)选包。本页适用于设备上已有同名软件、遗留服务或来源不明的管理文件的情况。不要用安装器的 `--protect` 选项转换不兼容的配置。

## 如何识别冲突

先在本机检查是否已装同名组件。在 25.12.7 上，以下命令只读取本地包登记。

```sh
apk --no-network --repositories-file /dev/null query --installed --format json \
  --fields name,version,arch,status homenet homenet-web luci-app-homenet homenet-access
```

对照原安装包、文件清单和当前服务。若是同一项目的兼容版本，请执行[受保护升级](./getting-started.md#受保护升级)。如果包名相同但来源或用途不同，或者同版本已装文件无法验证，请先停止安装。

## 卸载已确认的冲突包

1. 保留独立的本地管理通道。若管理连接依赖即将停用的出口或隧道，请先换用其他通道并验证能重新登录。
2. 在设备外保存可信原包、校验清单、配置、凭据、OpenClash 运行资料和必要的回连状态。核实能用原程序恢复。待处理的保存、接管、回滚和远程任务要先由原程序完成。
3. 按原软件的说明停止相关服务，必要时撤销接管。只用原包管理器逐个卸载已确认冲突的组件。先处理依赖该包的组件，再处理主包。遇到依赖阻止时请检查引用关系，勿强制卸载。不要卸载共用的 OpenClash、Tailscale 或网络依赖。
4. 核实原服务和配置的归属。即使已卸载软件包，修改过的配置文件也可能保留。切勿删除正在使用的 `HomeNet-v4.yaml`、登记记录或事务标记来跳过检查。无法确认归属时，改用干净环境。
5. 按[安装指南](./getting-started.md)安装同批组件，使用 Schema v5 新建配置，或先预览可接管的 OpenClash 配置。验证 DNS、出口和回连后再结束本地维护。

配置回滚不会重新安装软件包。若需要恢复原程序，请核对原始备份与版本，按原程序的恢复说明操作。不要把当前配置直接交给不兼容的程序。

## Package conflicts

Keep an independent local login and verify offline backups of packages, configuration, credentials and access settings. Resolve pending operations with the original software. Stop its services and uninstall only confirmed conflicting packages, dependents first. Do not force removal, delete active files or remove shared network dependencies. If ownership is unclear, use a clean installation. A configuration rollback does not reinstall software.
