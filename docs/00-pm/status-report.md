# 阶段进度与量化度量报告（Status Report）

## 基线记录（2026-12-18）

### 阶段 0：立项、规划基线与文档分类

- **完成内容**：
  - 完成《多游戏开服器设计方案》从 V1.5 → V1.6 升级（旧版归档至 `docs/06-archive/design-v1.5.md`）；
  - 建立 `docs/00-pm/` ～ `docs/06-archive/` 分阶段文档目录与门禁矩阵；
  - 完成远端 Windows 宿主机 WSL 2（3.0.5.0）+ Ubuntu 24.04.5 LTS（`systemd`、`3GB`/2 核）与最小权限账号（`lxh` / `realmdeck`）及 FHS 目录初始化。
- **基线度量（M1a 编码启动前）**：
  - Go 源码文件：`0` 个（`0` 行 / `0` B）
  - 测试覆盖率：`N/A`
  - 构建产物：无

### 迭代 1：M1a 核心骨架与七日杀底层守护模块（已完成）

- **交付模块**：`internal/adapter`、`internal/config`、`internal/db`、`adapters/sevendtd/{region,logwatch,telnet}`、`cmd/realmdeck`、`.github/workflows/ci.yml`；测试报告见 [m1a-iter1-test-report.md](../04-testing/m1a-iter1-test-report.md)。
- **量化前后对比**：

| 指标 | 基线（阶段 0） | 迭代 1 后 | 变化 |
| :--- | :--- | :--- | :--- |
| Go 源码与测试文件数 | `0` | `13` | `+13` |
| Go 代码总行数 | `0` | `1,832` | `+1,832` |
| Go 源码总字节数 | `0` B | `53,094` B | `+53,094` B |
| 单测覆盖率（各包） | `N/A` | `db 75.3%` / `config 67.7%` / `sevendtd 66.4%` / `cmd 44.1%` | 首次建立 |
| Windows 单文件体积 | — | `16,741,376` B（~16.0 MB） | 首次构建 |
| Linux 单文件体积 | — | `16,658,531` B（~15.9 MB） | 首次构建 |
| Go 版本基线 | `1.23` | `1.26.0` | `modernc.org/sqlite v1.64.0` 自动升级（已同步 CI 与文档） |

- **下一步（迭代 2）**：多实例端口分配器、全世界 6 小时快照/回滚（含 `prerollback_*`）、守护重启（含在线人数校验降级）、HTTP API 与 Vue 3 前端骨架、以及脱敏 `.7rg` 实样验证。

### 迭代 2：M1a 后端核心模块闭环 + 真实 `.7rg` 实样只读验证（已完成）

- **交付模块**：`internal/ports`、`internal/guard`、`internal/backup`、`internal/auth`、`internal/server`、`adapters/sevendtd/spec.go`，升级 `cmd/realmdeck` 至 `0.2.0-m1a` 并补齐 `check-region` CLI 测试；详报见 [m1a-iter2-test-report.md](../04-testing/m1a-iter2-test-report.md)。
- **实机验证**：远端线上存档 **103 个真实 `.7rg` 文件只读体检 `checked=103 bad=0`（0 误报）**；GitHub Actions CI（Win+Linux）`8e30c5b` 全绿。
- **量化前后对比**：

| 指标 | 迭代 1 | 迭代 2 | 变化 |
| :--- | :--- | :--- | :--- |
| Go 文件数 | `13` | `24` | `+11` |
| Go 代码总行数 | `1,832` | `3,119` | `+1,287` |
| Go 源码总字节数 | `53,094` B | `91,132` B | `+38,038` B |
| 单测通过包数 | `4`（含 1 纯接口包） | `9`（含 1 纯接口包） | `+5` |
| `cmd/realmdeck` 覆盖率 | `44.1%` | `63.4%` | `+19.3%` |
| Windows / Linux 体积 | `16.0 MB` / `15.9 MB` | `16.8 MB` / `16.8 MB` | `+0.9 MB` |

- **下一步（迭代 3）**：`internal/space` 低空间拒启、Vue 3 + TypeScript + Vite 前端骨架与 `embed.FS` 内嵌打包、快照/回滚与守护管理 HTTP API。

### 迭代 3：空间管理、完整快照/回滚 API 与内嵌 Vue 3 控制台（已完成）

- **交付模块**：`internal/space/{space,free_windows,free_unix}`、`internal/server/server_ops.go`、`web/`（Vue 3.5 + Vite 6 + TS，原生 `<dialog>`、响应式表格、`light-dark()` 主题与 `embed_ui` 构建标签）、更新 `.github/workflows/ci.yml`（pnpm 12 + Node 22 + `-tags embed_ui`）、修复 `internal/auth/auth_test.go` CI 20ms 抖动；详报见 [m1a-iter3-test-report.md](../04-testing/m1a-iter3-test-report.md)。
- **实机验证**：Ubuntu 24.04 WSL2（`lxh`）启动单文件 `realmdeck-linux-amd64` 实测 `/api/health` 200、`/` 返回内嵌 SPA、未鉴权 `/api/space` 返回 401。
- **量化前后对比**：

| 指标 | 迭代 2 | 迭代 3 | 变化 |
| :--- | :--- | :--- | :--- |
| Go 文件 / 行数 / 字节 | `24` / `3,119` / `91,132` B | `31` / `3,696` / `109,042` B | `+7` / `+577` / `+17,910` B |
| 前端产物（gzip） | — | `34.47 kB`（HTML 0.33 + CSS 1.57 + JS 32.57 kB） | 首次构建（592ms） |
| Win / Linux 单文件（含前端） | `16.8 MB` / `16.8 MB` | `17.3 MB` / `17.2 MB` | `+0.5 MB` |

- **下一步（迭代 4 / M1a 收口）**：SteamCMD 安装器与进程托管（启停/日志流/崩溃与内存阈值守护/定时 6h 快照）、`systemd` unit 模板与 Windows 启动脚本、M1a 端到端验收报告。

### 迭代 4：M1a 收口（进程托管、SteamCMD/XML/`lpi` 与部署模板）（已完成）

- **交付模块**：`internal/runner`（单测 `81.8%`）、`adapters/sevendtd/{steamcmd,players}.go`（包覆盖率 `67.4%`）、`deploy/systemd/realmdeck.service`、`deploy/windows/start-realmdeck.ps1`；验收报告见 [m1a-iter4-acceptance-report.md](../04-testing/m1a-iter4-acceptance-report.md)。
- **待查检查项闭环**：`7644bc2` CI（Ubuntu+Windows+pnpm 12+`embed_ui`）全绿；远端 `7DTD-log-watch` `Running`、`PID 2236` `StartGame done` 且坏头错误 `0`；`start-realmdeck.ps1` 0 语法错误；`realmdeck.service` `systemd-analyze verify` 0 语法错误（仅提示未安装可执行文件）。
- **量化前后对比（迭代 3 → 迭代 4）**：

| 指标 | 迭代 3 | 迭代 4 | 变化 |
| :--- | :--- | :--- | :--- |
| Go 文件 / 行数 / 字节 | `31` / `3,696` / `109,042` B | `37` / `4,067` / `118,732` B | `+6` / `+371` / `+9,690` B |
| 全绿测试包数 | `10` | `11` | `+1`（`runner 81.8%`） |
| Win / Linux 单文件（含前端） | `18,186,752` / `18,073,503` B | `18,186,752` / `18,073,709` B | 持平（~17.3 / 17.2 MB） |

- **下一阶段建议（新开会话衔接 M1b）**：① 隔离测试目录接 `steamcmd` 实跑 `runner + logwatch + telnet + 6h 定时快照` 闭环并做浏览器人工点测；② 开发 M1b（指令模板、模组校验/`mods_disabled/`/清单导出、物品目录 XPath+散图、玩家管理与可选 ServerKit）。

### 迭代 5：M1b 功能补全、运行时闭环联调与浏览器点测（已完成）

- **交付模块**：`internal/commands`（`96.9%`）、`internal/mods`（`77.7%`）、`internal/players`（`82.2%`）、`adapters/sevendtd/items.go` + 扩展 `players.go`（`75.8%`）、`internal/server/{runtime,server_m1b,mem_windows,mem_unix}.go`（`55.4%`）、`internal/db` 表读写补齐（`71.2%`）、`web/src/{api.ts,components/InstanceOps.vue,App.vue}`；详报见 [m1b-acceptance-report.md](../04-testing/m1b-acceptance-report.md)。
- **隔离联调与浏览器点测**：在 `testdata/local/iso-m1b` 运行 `realmdeck-windows-amd64.exe`（`0.4.0-m1b`）+ Mock `7DaysToDieServer.exe`，全流程 9/9 通过（0 JS 错误），验证 `runner` + `LogWatcher`（含 `.early.bak` 与 `FELLTHROUGHWORLD` 仅报告）+ 短连接 Telnet + `6h` 定时快照（假时钟单测）+ TC-05/06/07/09；修复点测发现的 4 处 UI 换行与弹窗一致性问题。
- **量化前后对比（迭代 4 → 迭代 5 / M1b）**：

| 指标 | 迭代 4（M1a） | 迭代 5（M1b） | 变化 |
| :--- | :--- | :--- | :--- |
| Go 文件 / 行数 / 字节 | `37` / `4,067` / `118,732` B | `50` / `7,629` / `228,412` B | `+13` / `+3,562` / `+109,680` B |
| 全绿测试包数 | `11` | `14` | `+3` |
| 前端产物（gzip） | `34.47 kB` | `41.07 kB`（构建 `599ms`） | `+6.60 kB` |
| Win / Linux 单文件（含前端） | `18,186,752` / `18,073,709` B | `19,687,424` / `19,540,279` B | `+1.43 MB` / `+1.40 MB` |

- **远端实测闭环（`LAPTOP-S0O2OK3I`）**：已配置免密 SSH（微软官方签名 `OpenSSH-Win64-v10.4.0.0.msi`）；`3d80764` / `7d76b86` CI 双端全绿；本机 4 项 UI 修补二次截图复测 4/4 PASS；真实 `7DaysToDieServer.exe`（`V 3.4.0 b10`）全链路实测通过（TC-11/09/05/03/06/08，`Error sending to console server:` = `0`，线上 `PID 2236` 全程存活），修复 `Localization.csv`、`.csv` 白名单、Windows TCP/UDP 端口探测与 `mods/` → `server/Mods/` 启服前自动同步（验证 `mods_synced` 与游戏 `[MODS]` 识别加载）；代理后 SteamCMD 自更新升至 `~140 KB/s`。
- **清理完成**：已停止本机演示进程并删除 `testdata/local/iso-m1b` 与远端 `D:\realmdeck-iso-test`（`D:` 恢复 `63.55 GB` 可用），`sshd` 保持 `Running`。
- **当前阶段与下一步**：**M1a 完成，M1b 功能与实机联调完成（待 3 天无人干预长跑验证正式结项）**；已补齐 `ModInfo.xml` 缺失 `DisplayName` 前置告警、更新 [risk-register.md](risk-register.md) 并沉淀 [m1b-soak-checklist.md](../04-testing/m1b-soak-checklist.md)。

### 迭代 6：M2 核心解耦与泰拉瑞亚 TShock 适配器（已完成，待实机 TShock 复验）

- **交付模块**：
  - 核心解耦：`internal/adapter/adapter.go`（新增 `CommandResolver`、`PreStartPreparer`、`ConsoleController`、`LogMonitor`、`PlayerController`、`ItemCatalogProvider`、`InventoryProvider` 等可选能力接口与 `ModEventTypes`）；迁移 `adapters/sevendtd/runtime.go`（包覆盖率 `57.0%`）；彻底移除 `internal/server/` 生产代码对具体游戏适配器的导入（`internal/server` `58.6%`）；
  - 新增适配器：`adapters/tshock/{spec,config,rest,logwatch,items,runtime}.go` + `tshock_test.go`（`64.3%`）及多游戏联调测试 `internal/server/tshock_integration_test.go`；
  - 前端与入口：`cmd/realmdeck/main.go` 升级至 `0.5.0-m2` 并注册 `7dtd` + `tshock`；`web/src/{App.vue,components/InstanceOps.vue}` 动态拉取 `/api/adapters`、适配无 UDP 端口展示、`REST` 端口与 `group`/`mute`/`ban` 能力按钮。
- **验证证据**：`pnpm build`（`vue-tsc --noEmit && vite build`）`598ms` 通过；`go vet ./...` 0 告警；`go test -cover ./...` 全绿（15 个测试包全通过）；Windows/Linux `-tags embed_ui` 交叉编译通过；详报见 [m2-tshock-acceptance-report.md](../04-testing/m2-tshock-acceptance-report.md)。
- **增量补齐（「我要开服」引导向导与自动下载安装器）**：
  - 新增 `internal/installer`（HTTP 下载进度与 `.zip`/`.tar`/`.tar.gz`/本地目录安全解包复制，单测 `67.8%`）、`internal/db` `job` 进度/查询方法、`internal/server/server_wizard.go`（`/api/adapters/{id}/versions`、`/api/instances/{id}/install`、`/api/instances/{id}/settings`，`internal/server` `60.8%`）；
  - 7dtd 与 TShock 适配器均在 `Spec.Setup` 声明版本选项与世界/服务器配置字段，实现 `ServerInstaller`（7dtd 自动拉取 SteamCMD 并安装 `294420` 或导入本机目录；TShock 自动匹配 GitHub Release `.zip`/内嵌 `.tar` 或导入本机目录）与 `SettingsConfigurator`（分别落盘至 `serverconfig.xml` 与 `tshock/config.json`）；
  - 新增前端 `web/src/components/LaunchWizard.vue`（5 步引导：选游戏 → 选版本并下载/导入服务端 → 解锁世界与服务器设置 → 模组/插件 → 一键开服；无实例时自动进入向导），同步完善 `README.md` 启动指南。
- **量化前后对比（迭代 5 / M1b → 迭代 6 / M2 含开服向导）**：

| 指标 | 迭代 5（M1b） | 迭代 6（M2 + 向导 + 7dtd 实测收口） | 变化 |
| :--- | :--- | :--- | :--- |
| Go 文件 / 行数 / 字节 | `50` / `7,629` / `228,412` B | **`65` / `11,291` / `379,648` B** | `+15` / `+3,662` / `+151,236` B |
| 全绿测试包数 | `14` | **`16`** | `+2`（`adapters/tshock` + `internal/installer`） |
| `internal/` 生产代码依赖具体适配器 | `3` 个文件 | **`0` 个文件** | 编译期强制边界 |
| 前端产物（gzip） | `41.07 kB` | **`48.17 kB`**（HTML 0.34 + CSS 2.11 + JS 45.72 kB） | `+7.10 kB` |
| Win / Linux 单文件（含前端） | `19,687,424` / `19,540,279` B | **`20,275,712` / `20,151,279` B** | `+588 KB` / `+611 KB` |

- **7dtd 3.4 代理 SteamCMD 与 8.77 GiB 整合包实测收口（`laptop-s0o2ok3i`，2026-12-20）**：详报见 [m2-7dtd-real-pack-acceptance-report.md](../04-testing/m2-7dtd-real-pack-acceptance-report.md)。
  - **免密 SSH 与环境隔离**：核验 `administrators_authorized_keys` 已含 `id_ed25519_hermes.pub` 且 ACL 为 `SYSTEM`/`Administrators` 完全控制，免密 SSH 一次通过；隔离目录 `D:\realmdeck-iso-m2`（`127.0.0.1:18090`，端口 `26905`/`8082`）全程未触碰线上 `PID 13528`。
  - **代理 SteamCMD 实测与修复**：首次拉起全新 SteamCMD 因缺 `+app_info_update 1` 报 `exit status 7`，修复 `adapters/sevendtd/{steamcmd,install}.go` 后经 `127.0.0.1:7890` 代理稳定 `35.4–44.8 Mbps` 拉取 `AppID 294420`（`TargetBuildID 27247313`）。
  - **8.77 GiB 整合包（`D:\Downloads\mod.zip`）实测与修复**：修复流式 `MultipartReader`、默认配额升至 `16 GiB` 压缩 / `32 GiB` 解压、Zip64 Locator `totalDisks=0` 兼容、GBK 条目转码、中文标点目录名放行、7dtd `.tts/.nim/.ins/.mesh/.bin/.raw/.ttw` 扩展名与 `500x` 压缩比阈值及可选 `?skip_disallowed=true`；实测 `147.7s` HTTP `201` 解包安装全部 `69` 个模组（跳过 `833` 项源码/备份/工具残留），自动扫出 `11` 张地图（含 `天空之城6K/8K/10K` 与 `RWG`），完整生成 `serverconfig.xml` 并 `91.2s` 启服至 `StartGame done`（`LoadedMod=68`、`InitCode=45`、`ConsoleErrors=0`、`2,269` 物品、Telnet `lpi` 与 `manual_hot` 热备及优雅停服 `forced=false` 全通）；完成后已清理 `D:\realmdeck-iso-m2`，`D:` 恢复 `54.35 GB` 可用。
- **当前阶段与下一步（2026-12-21 更新）**：
  - **M2.5（tModLoader + Steam 创意工坊 + 全游戏无黑框控制台 + UI 巡检与结构化报错）**：已注册 `tmodloader` 替代 `tshock`（`tshock` 源码保留未注册），补齐目录选择器、删除实例、多盘符磁盘空间、Steam 创意工坊合集/排行/自动重试/速度显示；导出 `runner.HideConsoleWindow` 覆盖 `runner` / `javaruntime` / `steamcmd` / `7dtd` 全部子进程消除首次启动黑框，并对全游戏统一开启 `console.log` 实时捕获（空文件回退 `output_log_dedi.txt` / `latest.log` / `server.log`）；完成已登录态 UI 巡检修复与 `ApiError`/`describeError` 结构化错误卡片（`1ce8319`）。
  - **M3（Minecraft 模组整合包服核心）**：已注册 `minecraft`（Fabric 官方 Meta API、JDK 17/21 自动探测/引导、服务端 `.zip` 导入与客户端 `.zip`/`.mrpack` 转换剔除纯客户端模组、崩溃诊断），并已补完 `.mrpack` `modrinth.index.json` 远程模组自动下载（跳过 `env.server=unsupported`、路径穿越拦截、SHA-512/SHA-1 校验、4 并发与报告统计）；实机验收通过。
  - **下一步可选**：按需扩展 Minecraft Paper / Vanilla 引擎与 Modrinth v2 检索 UI，以及推进 M1b 3 天长跑准出（见 [m1b-soak-checklist.md](../04-testing/m1b-soak-checklist.md)）与 M1.5 / M4。
