# M2 泰拉瑞亚 TShock 适配器与核心解耦验收报告

- **日期**：2026-12-18
- **版本**：`0.5.0-m2`
- **阶段结论**：**M2 核心解耦与 TShock 适配器编码、单测、多游戏 Mock 端到端联调与双端交叉构建已完成**；`internal/server` 生产代码实现零适配器导入，待后续接真实 TShock 5.x 服务端进行实机冒烟（与 M1b 3 天长跑并行推进）。

## 一、核心解耦边界核验

- `internal/adapter/adapter.go` 新增 `InstanceDirs`、`RuntimeEvent`、`OnlinePlayer`、`ItemEntry`、`PlayerActionRequest`、`InventoryStatus` 及 7 个可选接口：`CommandResolver`、`PreStartPreparer`、`ConsoleController`、`LogMonitor`、`PlayerController`、`ItemCatalogProvider`、`InventoryProvider`。
- `internal/server/{server,server_ops,runtime,server_m1b}.go` **0 处**导入 `realmdeck/adapters/*`（仅 `*_test.go` 在测试装配时显式注入）；后续新增 M3（Minecraft 等）只需实现适配器包并在 `cmd/realmdeck/main.go` 注册。
- `adapters/sevendtd/runtime.go` 完整承接原 7dtd 启服配置更新、`mods/` → `server/Mods/` 同步、`.7rg` 体检/隔离/修复、日志哨兵预警快照、短连接 Telnet、`lpi` 玩家解析、XPath 物品目录与可选 ServerKit。

## 二、TShock 适配器能力摘要

| 模块 | 职责与安全要点 |
| :--- | :--- |
| `adapters/tshock/spec.go` | 声明 `tshock`：`game_tcp` `7777` + `web_dashboard_tcp` `7878`（REST 端口，零 Schema 变更）、`.dll`/`.json` 白名单、`rest_api` 玩家通道、禁用 IP 级内置 `whitelist`（遵循不存/不暴露私网 IP 红线） |
| `adapters/tshock/config.go` | 原子更新 `server/tshock/config.json`（`0600`，保留未知键），启用 REST 并生成/复用 32 字节随机 `ApplicationRestTokens`；`SyncPlugins` 仅同步 `mods/*/*.dll` 至 `ServerPlugins/` 并按 `mods_disabled/` 清理，不碰内置 `TShockAPI.dll` |
| `adapters/tshock/rest.go` | 对接 `/v2/server/status`、`/v3/server/rawcmd`（兼容 `[]string`/`string`）、`/v2/server/broadcast`、`/v2/players/list`（剥离 IP）、`/v2/world/save`、`/v2/server/off`；屏蔽 `*url.Error`，严禁 token 出现在错误字符串中 |
| `adapters/tshock/logwatch.go` | 增量追踪最新 `.log` 并兼容截断/轮转，识别 `Server started` / `Listening on port`、`World saved` 与插件加载/异常 |
| `adapters/tshock/items.go` | 内置 21 项常用泰拉瑞亚物品中英文映射，支持叠加 `<instDir>/server/items.json` 或 `<instDir>/cache/items.json`；图标目录严格校验路径穿越 |
| `adapters/tshock/runtime.go` | 组装 `-configpath`/`-worldpath`/`-logpath`/`-port`/`-world`（世界不存在时附 `-autocreate 2`）；`say "..."` 去引号走 `broadcast`，其余命令补前导 `/` 走 `rawcmd`；未实现 `InventoryProvider` 验证可选能力安全降级 |

## 三、测试与构建结果

- **前端构建**：`cd web && pnpm build`（`vue-tsc --noEmit && vite build`）通过（`598ms`，gzip `41.29 kB`）。
- **静态检查**：`go vet ./...` 通过（0 告警）。
- **单元测试与多游戏联调**：`go test -cover ./...` 全绿（15 个测试包全通过）：
  - `adapters/tshock` **`64.3%`**（覆盖 `EnsureConfig` 保键与 token 复用、`SyncPlugins`、`RestClient` 兼容与 token 脱敏、日志轮转、物品目录与图标越界拦截、启动参数与玩家动作映射）；
  - `internal/server` **`58.6%`**（`TestMultiGameServerWithTShockEndToEnd` 验证 `7dtd` + `tshock` 同服共存、`GET /api/adapters` 排序、跨游戏无冲突端口 `26900/8081` & `7777/7878` & `7778/7879`、`.exe` 上传拦截 400 / `.dll` 上传同步、Mock TShock 启停/广播/rawcmd/中文搜`天顶剑`/玩家组 `vip`/不支持的 `whitelist` 返回 400/背包返回 501/`manual_hot` 热备/优雅停服 `forced=false`）；
  - 既有 `adapters/sevendtd` **`57.0%`** 及其余 12 个包全部回归通过。
- **双端交叉编译**：
  - `bin/realmdeck-windows-amd64.exe`：`19,848,704` B（`-tags embed_ui`）
  - `bin/realmdeck-linux-amd64`：`19,705,532` B（`-tags embed_ui`）

## 四、未验证项与风险提示

1. 尚未在真实 `TShock.Server`（5.x / .NET 运行时）上做隔离实机冒烟（`config.json` 首启字段、真实世界 `.wld` 创建与关闭时序）；
2. `EnsureConfig` 当前为自动生成的 token 绑定 `UserGroupName: "superadmin"`，代码中已标注 `shortcut:`，生产多协作者环境可在 `config.json` 收缩为最小权限 REST 分组；
3. 浏览器人工点测尚未针对新动态适配器下拉与 `group`/`mute`/`ban` 按钮执行二次截图验收。
