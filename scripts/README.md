<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
# 通用脚本

## 入口索引

以下命令从仓库根目录运行。旧版顶层脚本已按用途迁移，文件名和参数保持不变。使用旧标签时请按该标签的说明操作。

| 目录 | 用途与常用入口 |
| --- | --- |
| [ci/](ci/) | `bash scripts/ci/size-gate.sh /tmp/hn-size` 检查双架构体积。`g2-final-gates.sh` 检查行为一致性，`g3-final-gates.sh` 检查包清单和 SDK。 |
| [release/](release/) | `prepare.py` 离线生成载荷，`release-version.py` 统一管理版本、服务快照和安装示例。`release-build.sh` 构建，`audit-release.py` 复核。 |
| [qa/readonly/](qa/readonly/) | 只读 DNS、VPS 传输参数和列表耗时检查。DNS 脚本复用热应用脚本的只读查询函数，复制时保留整个 `qa/` 目录结构。 |
| [qa/write/](qa/write/) | `qa-router-hot-apply.py` 会应用指定配置代，仅在已授权的测试路由器使用。 |
| [tools/](tools/) | `python3 scripts/tools/generate-rpc.py --check` 校验 RPC。另含兼容检查、离线规则转换与内核准备。 |
| [installer/](installer/)、[packages/](packages/)、[public_rules/](public_rules/) | 安装器模板、包驱动和公开规则工具。 |

## 路由器安装与恢复

- `install-openwrt.sh` 核对路由器架构、包管理器和发布标签。安装时核对清单和原生包，支持 `--dry-run`、`--version`、`--no-luci`、`--proxy` 与 `--with-access`。安装 APK 时自动校验内置公钥，不改动系统信任库，勿强制覆盖。
- [独立备份和离线续装](https://github.com/nbsean/HomeNet-docs/blob/main/docs/getting-started.md#独立备份和离线续装)支持 `--backup-only`、`--offline` 和 `--prepare-only`。单独执行 `--check-only` 复核本机，按需加 `--check-network` 复核 DNS 和 HTTPS。
- [受保护升级](https://github.com/nbsean/HomeNet-docs/blob/main/docs/getting-started.md#受保护升级)使用 `--protect`，可配合 `--previous` 指定已核验的旧包。请在设备外保存目标版本、组件选项、恢复目录和首次打印的摘要。中断后用明确的 `--version vX.Y.Z` 和 `--resume` 续装。同版文件损坏时，只有另行核验更高版本的完整清单摘要后，才能用 `--forward` 向前修复。
- `bootstrap-openclash.sh` 仅用于干净的 OpenWrt 环境，默认只检查依赖。厂商固件受额外限制，APK 系统须另行准备可信的 OpenClash。详见[初始化说明](https://github.com/nbsean/HomeNet-docs/blob/main/docs/bootstrap-openclash.md)。

## 离线筛选大规则集

在断网的 Linux 构建环境中，用独立核验过的 Mihomo 和 Python 3.9 以上版本运行 `offline_mrs.py`。仅输入**同一目标、同一行为**的单个纯文本 provider。原始规则顺序、例外和 DNS 策略留在原配置。禁止合并手写规则、不同目标、正则、禁用项或带 `no-resolve` 的规则。工具不读取项目配置，不下载规则，也不会写入路由器。

```sh
python3 scripts/tools/offline_mrs.py --behavior domain --source ./domains.txt \
  --tool ./mihomo --tool-sha256 "$VERIFIED_MIHOMO_SHA256" --out ./review-domain
```

- `domain` 每行一个 ASCII 域名，接受精确域名、`+.example.test` 和 `*.example.test`。这三种写法分开校验。拒绝尾点、不明确的前导点、重复和无效行，避免转换时被静默舍弃。`ipcidr` 每行一个带数字前缀长度的标准 IPv4 或 IPv6 网络，按地址族比较覆盖范围。不接受 `classical`。
- 源文件最多 4 MiB、20 万行。256 条及以下保留文本。其他文件达到 1 万条或 256 KiB 才调用转换器。原文和反解结果须规范化一致，文件字节数与按 4 KiB 向上取整的占用都至少减少 40%，才输出 `review_mrs` 和 `provider.mrs`。体积达标不能证明加载提速。
- 输出目录必须是新目录。把 `source.txt` 和 `report.json` 留在构建机，后者记录原文、规范化集合与转换制品摘要。转换时还记录工具和反解文本摘要。工具摘要必须来自独立可信来源。`keep_text`、报错、缺少完整报告或摘要不符时沿用原格式、引用和缓存。
- 上线前用实际目标内核分别加载原文与候选文件，抽查后缀根、通配、规则优先级、重叠网段、IPv6 及敏感 DNS。出现差异即弃用。确认无差异后，仅经既有可信 URL 的规则集引用选择 `mrs`，不要覆盖公共缓存目录。保留原引用与缓存以便恢复。低内存环境可能跳过 MRS 反解，检查不完整时不能判定为无冲突。

## 只读检查 VPS 传输参数

在已授权的 Linux 环境运行 `python3 scripts/qa/readonly/vps_transport_check.py --interface eth0 --seconds 5`，把接口名换成实际出口。脚本只读取本网络命名空间的内核参数和 UDP 错误计数，可选用已安装的 `tc` 查看该接口实际队列。它不建立业务连接，不安装工具、不加载模块、不写内核参数。

`rmem_max` 和 `wmem_max` 的参考上限各为 7 MiB。低于参考值只提示进一步测量。Linux 套接字回读值可能包含额外开销，不能直接和上限对比。UDP 错误增量涵盖本命名空间所有业务。可用 TCP 拥塞算法和默认值也不能证明既有连接的实际算法。无权限、缺少读数或计数器重置时显示 `unknown`。模板与宿主机默认配置均保持原值。

## 可选的低峰值内核准备

仅适用于可信、已用 UPX 压缩的 Linux Mihomo 可执行文件。在有 Python 3 和 UPX 的电脑上运行。先用发布方校验和确认输入来源，或用已核实的本机内核摘要确认副本一致。不要对来源不明的文件运行解包工具。

```sh
python3 scripts/tools/prepare-mihomo-core.py ./clash_meta ./mihomo.unpacked --sha256 "$EXPECTED_SHA256"
```

加上 `--report` 可同时输出原始文件大小、解压后大小、替换增量和两份合计字节数。磁盘还要给系统更新、缓存和临时文件留出余量，实际分配块数取决于文件系统。

脚本校验输入摘要和 UPX 完整性，在独立目录解压，检查 ELF 架构，输出新文件的 SHA-256。目标文件须不存在，文件系统要支持硬链接。脚本不安装内核，也不修改路由器配置。内核由 OpenClash 管理，HomeNet 的运行、探测和预检仍使用同一配置路径。

- 适合磁盘空间充足、启动时可用内存紧张的设备。不要把大文件长期存入路由器的内存盘。
- 先在隔离环境核对输出摘要、版本、完整配置静态检查和实际启动。保留可回退的原件。更换内核会改变摘要，原有预检缓存不会跨内核复用。
- 更新 OpenClash 内核时，重新核对文件形式和摘要。解压副本仅用于本地部署，不随 HomeNet 发包。不要把可执行文件、订阅或配置提交到仓库。

## 版本准备

`scripts/release/release_notes.py` 使用版本、更新记录、文档安装示例和已审核的清单生成发布草稿，核对相对链接和标题锚点。发布工作流与本地构建共用 `scripts/release/release-build.sh`。

修改 `VERSION` 后，用 `python3 scripts/release/release-version.py --write` 同步版本引用、安装示例与服务关系。刷新关系需要 Node.js 22。服务分组保存在 `internal/intent/services.json`。通过 `scripts/tools/export-contracts.py --commit <完整提交> <输出.zip>` 导出契约与服务分组，交给 [HomeNet-web](https://github.com/nbsean/HomeNet-web) 构建对应版本。网站与截图由 [HomeNet-docs](https://github.com/nbsean/HomeNet-docs) 维护。

### 离线生成 VPS、安装器和 Web

审阅前端发布工作流、来源提交和归档后更新根目录 `frontend.lock.json`。`manifest_sha256` 对应 `SHA256SUMS`，`inventory_sha256` 对应归档内的 `manifest.json`。使用 Linux、Python 3.9+ 和已登录的 GitHub CLI。先联网下载并核验两个附件的来源证明，之后可以断网。缓存和生成目录均放在源码树外。

```sh
export HN_FRONTEND_CACHE="$(mktemp -d)/verified"
python3 -B scripts/release/frontend.py --fetch "$HN_FRONTEND_CACHE"
export HN_GENERATED_ROOT="$(mktemp -d)"
python3 -B scripts/release/prepare.py --source-root "$PWD" --output-root "$HN_GENERATED_ROOT"
python3 -B scripts/release/release-version.py --check
python3 -B -m unittest discover -s tests -p 'test_vps*.py'
```

准备步骤只写入输出目录。它会核对续证模板和 `vps/caddy.lock.json` 固定的两架构摘要。Caddy 和 naive-check 由 [HomeNet-vps-caddy](https://github.com/nbsean/HomeNet-vps-caddy) 独立发布，下载和来源证明校验见 [VPS 节点指南](https://github.com/nbsean/HomeNet-docs/blob/main/docs/vps-nodes.md#vps-上的准备工作)。修改续证渲染器后运行 `python3 -B vps/node-manager/build.py --write`，只同步 `acme-renew.sh` 的托管段。上传上限为 128 KiB，剩余不足 1 KiB 时在标准错误流预警。暂存目录由调用者管理，使用后取消 `HN_GENERATED_ROOT` 设置。

测试和 SDK 使用同一个绝对路径。单包构建未指定变量时会自动准备所需文件。可用 `--only vps` 或 `--only scripts` 单独生成脚本，无需 Node。两份路由器脚本位于输出目录的 `scripts/`，发布时按原文件名列入 `sha256sums`。取件及旧版恢复见[安装指南](https://github.com/nbsean/HomeNet-docs/blob/main/docs/getting-started.md)。`scripts/packages/assemble.py --check` 核对保留在源码中的两个 Go 注册表文件，`--write` 只更新这两个文件。

单独准备前端可用 `--only web`。两轮独立准备完成后对比全部文件，分别只读挂载到离线构建容器。构建器通过锁定的清单复核所有成员及权限，直接使用安装文件和 hooks，不需要联网、Node 或前端源码。

手动运行跨仓互操作测试时，将 `HN_WEB_SOURCE` 设为独立检出的 HomeNet-web 的绝对路径，并核对提交与锁文件一致。`tests/interop/luci1.py` 从该目录导入模板测试工具，`route-b.cjs` 使用同一目录中的契约校验器。常规打包只需要已核验的归档。

### 离线构建与签名

包规格位于 `packaging/spec/`，公共载荷位于 `packaging/common/`。执行 `python3 scripts/packages/catalog.py matrix` 查看各格式的包名、架构和原生版本。Web 和 LuCI 使用归档中已处理的安装文件，静态文件、RPC 链接、安装脚本和权限由发布审计复核。

1. 准备与标签一致的源码归档、提交时间和按 `go.sum` 验证的只读模块缓存。使用固定的 `golang:1.26.11-bookworm` 镜像摘要。先在具备 GNU tar、zstd 和 curl 的 Linux x86_64 构建机上运行 `sh packaging/apk/fetch.sh /work/tools`，按 `toolchain.lock` 核对 25.12.7 ImageBuilder 及解出的工具。
2. 正式标签使用 GitHub 的 `Release` Environment。将签名私钥配置为机密 `HN_APK_SIGNING_KEY`，用变量 `HN_KEY_SHA256` 固定[公钥文件](../packaging/apk/keys/homenet.pub)的 SHA-256（当前为 `2b9d3ca5296e156fd4d6e2fd977ffc379792f44b249d469995dc0a9ea8c836b3`）。公钥随版本发布为 `homenet.pub`。不要把正式私钥写入源码、日志、缓存或附件。
3. 使用相同的 `SOURCE_DATE_EPOCH`、工具和只读模块缓存，在无网环境下分别解包并使用独立构建缓存和输出目录。先比对两轮未签名的 `homenet-access`，一致后签署接入 APK。两轮主程序都绑定对应接入包最终字节的 SHA-256，再比对其余未签名产物。只有比对通过后才能签署剩余 APK。
4. 复核原生包签名、载荷和清单，保留 `release-proof.json`。本地和 PR 测试使用一次性测试密钥，测试公钥只在隔离的离线环境使用。测试结束后销毁测试私钥，勿将测试包作为正式附件分发。

`homenet-v<版本>-audit.tar` 内含 `release-proof.json`、两份许可文件及 `payloads.tsv`。清单每行包含包文件名、类型、路径或钩子名、四位八进制权限和 SHA-256。链接以无换行的绝对目标文本计算摘要。安装的文件和目录属主均为 root。外层 `sha256sums` 覆盖七个路由器套装、服务端和审计归档、两个脚本及 `homenet.pub`。每个路由器套装和服务端归档另含独立的四行校验清单。发布草稿仍需人工核对。

### 路由器体积预算

两个架构均用 `go build` 直接编译仓库源码，保留原始模块路径和发行堆栈的源码行号。共享预算见 `scripts/ci/size-limits.conf`，各包格式的独立上限见 `scripts/packages/<后端>/limits.conf`。每种架构的静态主程序不超过 8 MiB，每件压缩核心包不超过 3 MiB，实际安装的 Web 文件合计不超过 472 KiB。任一超限均停止。设备内存预检独立执行。

生成目录和实际安装分别计量。`WWW_SOURCE_CAP` 限制生成后、剥离前的 归档 Web 目录，为 480 KiB。达到 480 KiB 仍可通过。`WWW_SHIPPED_CAP` 限制解包后安装到 `/usr/share/homenet/www/` 的文件，为 472 KiB。公共封装读取同一预算，边界值由 `tests/test_size_limits.py` 核对。配置缺项、重名或数字格式有歧义时停止检查并报错。

改动核心、包脚本、预算或相关工作流的 PR 执行双轮离线构建和独立审核。按需维护工具单独构建并比对。`scripts/ci/check-keeper.sh` 在断网、只读根文件系统、无宿主目录挂载的容器中使用实际 x86_64 包和工具运行合成轮换。测试数据通过标准输入传入，写入限临时内存盘。维护工具原始文件达到 4 MiB 时单独提示复评。gzip 字节数仅用于估算传输量。

09f 增加了按生效代复核个人修改的能力。原上限下，带安装校验的 x86_64 主程序超出 8354 B。当时为业务调序、草稿合并及后台任务增加主程序 160 KiB、核心压缩包 64 KiB。R3 本版本按上述总量封顶，预警线内的 32 KiB 不分配给功能开发。后续增量优先复用校验和拆分职责，禁止随批次自动调整。

每次候选构建都要检查实际带接口校验信息的产物。x86_64 主程序超过 6 MiB，或 x86_64、单个压缩核心包 或 Web 剩余不足 32 KiB，或 ARM64 超过增长预警线时，要复查模块增量、同机任务耗时、峰值内存和重复构建。新增规则数据由规则文件和构建流程维护。硬上限不随版本滚动，调整需单独说明收益和代价。

版本准备还会从本地标签选择上一正式版，按该版 ARM64 主程序大小加 32 KiB 更新 `scripts/ci/size-limits.conf` 的预警线，硬上限不变。请先确保本地标签和主线历史完整。切换基线时默认只读取上版通用 ARM64 安装包和校验清单。已有核验产物可用 `python3 scripts/release/release-version.py --write --previous-build /path/to/previous`，避免重复下载。校验失败时停止更新。缺少版本历史时保留原基线。

版本准备会核对 MetaCubeX/meta-rules-dat 的 `release` 和 `meta` 发布标记，再按两个固定提交读取 geosite.dat 和实际可下载的 MRS 目录。新增服务进入“新增服务”分类。移除已支持的服务、目录截断、发布标记不一致或输入校验失败时，停止更新并保留已有文件。仅当目录或服务关系有变化时更新锁定版本。完整包含关系只记录一次，部分重叠另行记录。

版本准备会自动核对 Telegram、OpenAI、Anthropic、Gemini、YouTube、Netflix、Spotify、GitHub、Google、Apple、Microsoft 和 Steam。运行 `--write` 时，有变化的服务会列出新增和移除的完整域名及后缀数量。若上游只改域名、锁定快照未更新，表格会标明“上游预览”。加上 `--service-summary /tmp/homenet-services.md` 可在本地保存最近一次差异。没有差异或内容相同时不改写文件。

需要在「更新影响」核对个人规则时，可运行 `python3 scripts/release/release-version.py --service-preview changes.json --services telegram openai youtube netflix`。该命令只比较公开快照，校验锁定数据的 SHA-256，输出最多 32 个服务、每个方向至多 10 个域名示例。省略 `--services` 默认比较上面的 12 个服务。文件相同则不改写，生成失败保留旧文件。报告可在浏览器中与当前草稿对照，详见[更新影响](https://github.com/nbsean/HomeNet-docs/blob/main/docs/homenet-web.md)。

面向 `main` 的准备 PR 在 `Validate HomeNet` 的 `services` 任务摘要中对照基线与提议的锁定快照。只展示服务名和数量，不上传域名样本或报告附件。脚本不读取路由器或个人规则。需要本地重现时，可用 `--check-services --service-base <基线目录>`。目录中保留同一基线的 `scripts/release/service-families.lock.json` 和 `internal/intent/service_names.txt`，脚本按校验值核对公开数据。

服务目录及包含关系同时打包到 `internal/intent/service_catalog.gz`，供主程序编译时嵌入。请将生成文件和对应源码一起提交。运行 `python3 scripts/release/release-version.py --check-services` 可联网复核锁定的服务关系、编译器声明的五个 Sukka 规则源和 Steam 中国规则集。离线回归可用 `python3 -m unittest discover -s tests -p 'test_service_families.py'`。

使用 `python3 scripts/release/release-version.py --write-docs` 离线刷新中英文 README 中的安装示例与契约版本。生成器仅更新发生变化的文件。后端注册变化时用 `python3 scripts/packages/assemble.py --write` 同步 Go 文件。

## 节点列表短测

复用现有任务结果，运行 `python3 -X utf8 scripts/qa/readonly/review-list-timing.py < pairs.jsonl`。每行为一对同目标、同环境的任务，顺序为旧版和候选版，使用 JSON 数组。每个元素只需保留任务状态中的 `action`、`state`、`result_code`、`list_stage_ms` 和 `result` 中的 `action` 与 `router_synced`。无需保留原始日志或身份信息。

脚本只汇总四个阶段，不访问面板。至少 20 对，失败、未同步和缺项使整组无效。取回阶段中位数至少降低 500 ms 且 P95 不变差才通过耗时检查。性能通过后仍需单独检查权限、摘要和旧缓存。

## 版本验收

- 版本号以 `VERSION` 为准。运行 `python3 scripts/release/release-version.py` 检查版本引用、已锁定的服务关系摘要和离线资源。
- `go test ./internal/compiler -run TestV420RoutingSignatures` 检查十种固定样本的分流、DNS 和分组摘要。参考值来自已冻结的测试夹具，不能直接用候选版结果覆盖。
- `go test ./internal/compiler -run '^$' -bench BenchmarkInspectLarge -benchmem -benchtime=3x -count=3` 输出大型规则体检耗时和分配量。已有 RPC 响应和内存上限检查仍执行。
- `python3 scripts/release/audit-release.py --local 目录` 检查待发布清单、校验和、包内路径、敏感文件、许可证、Web 声明及体积。首版只测本版，后续以本地可复建的上一稳定版为基准。线上发布后仅核查当前标签。

---

本文档以 GPL-3.0-or-later 授权发布。
