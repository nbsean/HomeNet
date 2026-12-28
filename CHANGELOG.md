# HomeNet · 更新记录 / Changelog

## 1.0.0-rc.1

- 首个候选版，支持在 OpenWrt 23.05 和 24.10 上使用 opkg 安装。仓库尚无稳定版。OpenWrt 25.12 的 apk 支持计划后续提供。
- 在[独立控制台](docs/homenet-web.md)或 LuCI 2 预览 OpenClash 接管方案，也可以用订阅或自建节点新建配置。保存后可核对各项业务的出口和 DNS，再确认应用。检查失败时尝试恢复原配置。
- 参阅[安装指南](docs/getting-started.md)。安装器指定 `--version v1.0.0-rc.1`，IPK 版本为 `1.0.0~rc1-1`。请使用同批组件，先处理冲突包。

### English

- First release candidate for OpenWrt 23.05 and 24.10 with opkg. There is no stable release yet. OpenWrt 25.12 support with apk is planned.
- Preview OpenClash adoption or start with a subscription or self-hosted nodes in the [standalone console](docs/homenet-web.md) or LuCI 2. Review routing and DNS before applying. HomeNet attempts to restore the previous configuration if checks fail.
- Follow the [installation guide](docs/getting-started.md). Use `--version v1.0.0-rc.1` with the installer. The IPK version is `1.0.0~rc1-1`. Resolve package conflicts first and install matching components together.
