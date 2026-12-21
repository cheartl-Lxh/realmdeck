# M3 规划：Minecraft（我的世界）适配器设计方案

> **当前落地状态（2026-12-21）**：核心 MVP 已上线并注册为 `minecraft`（Fabric 官方 Meta API、JDK 17/21 探测与 Temurin 便携 JRE 引导、`server.properties` 保留注释读写、EULA 显式确认、`stdin` 控制台与 `logs/latest.log` 监听、崩溃诊断、服务端 `.zip` 导入与客户端 `.zip`/`.mrpack` 转换剔除纯客户端模组、以及 `.mrpack` `modrinth.index.json` 远程模组自动下载与 SHA-512/SHA-1 校验）。以下 **Paper / Vanilla 引擎切换** 与 **Modrinth v2 检索/排行 UI** 作为后续可选增强保留。

## 1. 目标与定位
在 RealmDeck 现有 `internal/adapter` 合约之上新增 **Minecraft Java 版服务端适配器**（`adapters/minecraft`），复用向导安装、目录选择、跨盘符存储、备份快照、stdin 控制台与日志监听基础设施。

> 默认先落地 Java 版（Vanilla / Paper / Fabric），Bedrock 版（BDS）作为后续独立适配器 `minecraft-bedrock` 拆分，避免把完全不同的配置和插件生态强行混在一起。

## 2. 服务端分支区分
| 类型 | ID / 名称 | 客户端要求 | 扩展方式 | 适用场景 |
| :--- | :--- | :--- | :--- | :--- |
| **Paper（插件服）** | `minecraft-paper` / 我的世界 · 插件服 (Paper) | 原版客户端直连 | `plugins/*.jar`（Modrinth / Hangar） | 好友联机、性能优化、轻量插件 |
| **Fabric（模组服）** | `minecraft-fabric` / 我的世界 · 模组服 (Fabric) | 需安装对应 Fabric 客户端与模组 | `mods/*.jar`（Modrinth） | 现代轻量/大型模组服 |
| **Vanilla（原版服）** | `minecraft` / 我的世界 · 原版服 (Vanilla) | 原版客户端直连 | 无（仅数据包 `datapacks/`） | 纯净原版开荒 |

> 建议首期用一个适配器 `minecraft` 并在安装向导第 2 步提供 `engine` 选择（`paper` / `fabric` / `vanilla`），后续若特征差异显著再拆独立 ID。

## 3. 核心能力与适配器合约映射
- **端口分配**：默认 `game_tcp: 25565`（step 1），可选 `rcon_tcp: 25575`（仅本地回环，不建议公网暴露）。
- **版本列表真实读取**：
  - Paper：`https://api.papermc.io/v2/projects/paper` + `/versions/{v}/builds`
  - Fabric：`https://meta.fabricmc.net/v2/versions/game` & `/loader`
  - Vanilla：`https://launchermeta.mojang.com/mc/game/version_manifest_v2.json`
- **Java 运行时探测与自动引导**：
  - 检测系统 `java -version`；按 MC 版本自动校验最低 JDK（`1.17–1.20.4 → JDK 17`，`1.20.5+ → JDK 21`）。
  - 未安装或版本不匹配时，支持从 Adoptium Temurin API 自动下载便携 JRE 至 `<dataDir>/runtimes/java-<ver>/`（复用 `internal/installer`）。
- **EULA 显式确认**：
  - 向导第 3 步必须展示勾选框「我已阅读并同意 Minecraft EULA」，仅用户显式勾选后才写入 `eula.txt`（`eula=true`）。
- **世界与服务器配置（`server.properties`）**：
  - 复用 `SettingsConfigurator`，隔离专属字段：
    - 世界：`level-name`、`level-seed`、`level-type`、`gamemode`、`difficulty`、`hardcore`
    - 服务器：`motd`、`max-players`、`online-mode`、`white-list`、`pvp`、`view-distance`、`simulation-distance`、`memory_mb`（JVM `-Xmx`/`-Xms` 与 Aikar's flags 可选预设）
- **控制台与玩家管理**：
  - `Console.Method = "stdin"`（复用 `internal/runner` 已完成的 stdin 管道能力，与 `tModLoader` 同源！）。
  - `Lifecycle`：`save-all flush` → 等待 `Saved the game` → `stop`。
  - 玩家动作：`list`（解析在线玩家名）、`kick`、`ban`、`pardon`、`whitelist add/remove`、`op/deop`、`say`。
  - **特征隔离**：不展示 `ItemCatalog`（物品目录）与 `ServerKit`；在 `FeatureSpec` 中按引擎动态启用 `plugins` / `mods` 标签与 **Modrinth** 检索源。
- **模组 / 插件生态（替代 Steam 创意工坊）**：
  - 接入 **Modrinth v2 API**（免 Key、公开高速）：支持搜索、排行、按 MC 版本 + loader 自动筛选兼容 `.jar`、一键下载到 `mods/` 或 `plugins/`，并支持本地 `.jar` 上传与启停（重命名 `.jar.disabled`）。
- **备份与日志监听**：
  - 备份范围：`<level-name>`、`<level-name>_nether`、`<level-name>_the_end`（Paper 拆目录），支持热备（`save-off` → 复制 → `save-on`）。
  - 日志监听：`logs/latest.log` 增量读取，匹配 `Done (`（就绪）、`Saved the game`、`ERROR` / `Exception` / `Failed to bind to port`。

## 4. 预计新增文件清单（MVP）
1. `internal/javaruntime/java.go` — JDK 版本探测与 Temurin 便携 JRE 自动安装
2. `adapters/minecraft/spec.go` — 声明式规范与 `FeatureSpec`（主题 `minecraft`，方正暖绿草地/黑曜石风，可选）
3. `adapters/minecraft/install.go` — Paper / Fabric / Vanilla 版本列表与服务端 JAR 下载、`eula.txt` 写入
4. `adapters/minecraft/properties.go` — `server.properties` 保留注释读写
5. `adapters/minecraft/runtime.go` — JVM 启动参数、stdin 指令、玩家列表解析、启停钩子
6. `adapters/minecraft/logwatch.go` — `logs/latest.log` 增量事件监听
7. `adapters/minecraft/modrinth.go` — Modrinth v2 搜索/排行/安装（复用下载进度条与速度显示框架）
8. `cmd/realmdeck/main.go` — 注册 `minecraft.NewAdapter()`

## 5. 验收标准
- `go test -count=1 ./...` 覆盖：版本列表解析、EULA 未勾选拦截、`server.properties` 保留注释更新、stdin 模拟子进程启停/`list` 解析、Modrinth 兼容版本筛选。
- 实测本机（隔离目录）：Paper 1.21.x 自动拉取、自动匹配 JDK 21、生成 `server.properties`、启动至 `Done (...)`、执行 `save-all` 与 `stop` 正常落盘退出。
