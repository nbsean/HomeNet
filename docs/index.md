---
layout: home

hero:
  name: HomeNet
  text: OpenWrt 声明式 OpenClash 运维工具
  tagline: 声明式编译校验 · 事务化自动回滚 · 独立控制台 · VPS 统一节点管理
  actions:
    - theme: brand
      text: 快速上手 →
      link: /getting-started
    - theme: alt
      text: 控制台指南
      link: /homenet-web
    - theme: alt
      text: 分流与 DNS
      link: /homenet-web#按需启用规则
    - theme: alt
      text: 查看候选版本
      link: https://github.com/nbsean/HomeNet/releases

features:
  - icon: 🧩
    title: 零手改 YAML · 声明式编译
    details: 只维护 intent.json 与 secrets.yaml，编译前执行无环、拨号约束与敏感组隔离校验，生成带版本摘要的暂存代际。
  - icon: 🛡️
    title: 事务发布 · 自动回滚与热重载
    details: 应用前保留快照，发布后检查连接与 DNS。日常改订阅与规则优先热重载，检查失败时尝试回滚。
  - icon: 🖥️
    title: 轻量独立控制台 homenet-web
    details: 预先打包的离线单页应用，专用 uhttpd 仅监听 LAN，无需 Python / Node.js / bash，支持浅色/深色主题与中英双语。
  - icon: ☁️
    title: VPS 统一节点管理
    details: 对接 Nezha V2，支持 Docker 托管（443 共享端口只读 SNI 分流）、宿主机 systemd 全六种协议部署（无需 Docker）与已有第三方节点识别接管。
---

<!-- release:version -->

**文档版本 v1.0.0-rc.2** · [功能版本](./homenet-web.md#feature-versions)

<!-- /release:version -->

[设置流媒体出口与自动复测](./homenet-web.md#media-exits) · 可选订阅地区或落地池，分别指定断联时回落或拒绝。

## 控制台预览

下图使用合成数据。当前为 HomeNet 预发布版本，仓库尚无稳定版。仅支持 OpenWrt 23.05 / 24.10 的 `opkg`。OpenWrt 25.12 的 `apk` 暂不支持，计划后续适配。请核对[版本边界和配套安装](./homenet-web.md#web-package)。

### 总览与查询

<img class="hn-light-only" alt="HomeNet 控制台总览（浅色）" src="./assets/console-overview.png" />
<img class="hn-dark-only" alt="HomeNet 控制台总览（深色）" src="./assets/console-overview-dark.png" />

### 业务分流

进入「常用服务」选择业务预设，在「个人业务」设置游戏、通话或支付。检查流量与 DNS 的首条命中。[服务出口及断联说明](./homenet-web.md#service-routing)

![业务分流（预设与常用服务）](./assets/console-biz.png)

### 出口与线路

查看前置、落地池和出口的关联。使用[组合出口](./homenet-web.md#path-groups)排列备用路径。

![出口与线路（出口策略与资源池）](./assets/console-routes.png)

### 更新与体检

在「规则更新 → 本机复核」[查看候选影响](./homenet-web.md#local-review)，核对个人设置与两路命中。

![更新与体检（本机复核与节点维护）](./assets/console-maintenance.png)

### 系统与回连

![系统与回连（版本历史、连接与协议入口）](./assets/console-inbound.png)

<style>
.hn-dark-only { display: none; }
.dark .hn-light-only { display: none; }
.dark .hn-dark-only { display: block; }
</style>
