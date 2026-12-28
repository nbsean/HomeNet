# HomeNet · 更新记录 / Changelog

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
