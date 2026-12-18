# 需求基线与验收追踪矩阵（RTM）

> 状态图例：`待开发` / `开发中` / `已实现待验收` / `已验收`。本表与 [design-v1.6.md](../02-design/design-v1.6.md) 与 [m1a-test-plan.md](../04-testing/m1a-test-plan.md) 双向追踪。

## 一、范围与 WBS 拆分

- **WBS 1.0 启动与规划**：项目管理计划、风险册、变更日志、需求基线、V1.6 设计与 Schema、测试计划、Linux 环境初始化。
- **WBS 2.0 M1a 核心闭环（MVP）**：
  - 2.1 `config`：`instance.yaml` schema、原子写、不可变 `<instance_id>`、世界名变更防误切提示、UTC 时间戳；
  - 2.2 `db`：纯 Go SQLite（WAL）、8 张表迁移、YAML→DB 只读索引同步、`job` 中断恢复、`audit_log`；
  - 2.3 `auth` & `server`：单管理员 `bcrypt`、`init-admin` CLI、默认 `127.0.0.1`、会话鉴权与审计中间件；
  - 2.4 `adapters/7dtd`（核心链路）：`.7rg` 校验/L1 修复/预警快照优先/禁自动删区域/`error_backup_*` 隔离、日志哨兵、按需短连接 Telnet 客户端、SteamCMD 安装与端口自动分配；
  - 2.5 `backup` & `space`：每 6 小时全世界快照、`prerollback_*` 强制备份、保留策略、低空间拒启、同盘提示；
  - 2.6 `web`：首页、新建实例、实例详情、存档、空间、设置页（Vue 3 + TS + Vite 内嵌）。
- **WBS 3.0 M1b 体验与管理补全**：指令模板、模组安全校验/`mods_disabled/`/清单导出/ModAPI 与白名单检查、物品目录（XPath + `extends` + `Localization.txt` + 散图优先）、玩家管理与可选 ServerKit 接入、3 天无人干预验证。
- **WBS 4.0 M1.5 / M2 / M3 / M4**：离线背包与扩展动作 → 泰拉瑞亚 TShock → Minecraft Java/基岩 → 安装包/服务注册/自动更新/可选 Docker 控制面。

## 二、M1a–M1b 需求追踪矩阵（RTM）

| 需求编号 | 需求描述 | 阶段 | 对应模块/文档 | 验收用例 | 当前状态 |
| :--- | :--- | :--- | :--- | :--- | :--- |
| REQ-001 | `instance.yaml` 唯一配置源，改配置检测 `GameWorld`/`GameName` 变更 | M1a | `internal/config` | TC-02, UT-CFG | 核心已实现（UT 通过） |
| REQ-002 | `state.db`（WAL）存运行时状态、只读索引、`job` 与 `audit_log` | M1a | `internal/db` | TC-06, UT-DB | 核心已实现（UT 通过） |
| REQ-003 | 单管理员登录，默认仅监听 `127.0.0.1`，无桌面 Linux 支持 `init-admin` / SSH 转发 | M1a | `cmd/realmdeck`, `internal/auth` | TC-12, UT-CLI | 核心与会话鉴权已实现（UT 通过） |
| REQ-004 | `.7rg` 字节级校验（`37 72 67 01`、4096 偏移索引、`ttc\x00`），预警快照优先 → L1 修复，隔离 `error_backup_*`，**绝不自动删区域** | M1a | `adapters/sevendtd/region.go` | TC-01, UT-7RG | 已验证（103 个真实 `.7rg` 0 误报） |
| REQ-005 | 日志哨兵增量扫描 `Sector offset < 3` / `Incorrect region file header`（60s 去重共享读快照）、`FELLTHROUGHWORLD` 仅记录报告、`Failed initializing ModAPI` 与 `Mod with same name` 告警、`createWorld() done`/`StartGame done` 就绪探测 | M1a | `adapters/sevendtd/logwatch.go`, `internal/server/runtime.go` | TC-01, UT-LOG | 已实现并完成隔离联调 |
| REQ-006 | 七日杀 Telnet 按需短连接执行 `saveworld`/`lpi`/`shutdown`，防关服日志死循环 | M1a | `adapters/sevendtd/telnet.go` | TC-03, UT-TEL | 已实现并完成隔离联调 |
| REQ-007 | 多实例自动分配无冲突端口（TCP `26900` / UDP `26900–26903` / Telnet `8081`） | M1a | `internal/ports`, `internal/server` | TC-11 | 已实现（UT 与双开 API 测试通过） |
| REQ-008 | 默认每 6 小时备份 `Saves/` 下全部世界；回滚前生成 `prerollback_*`；校验同盘风险 | M1a | `internal/backup`, `internal/server/runtime.go` | TC-03 | 已实现（含定时调度与热备 `saveworld`） |
| REQ-009 | 崩溃重启 + 内存阈值/定时重启（有人阻断、无人执行；在线查询失败降级人工确认） | M1a | `internal/guard`, `internal/server/runtime.go` | TC-04, TC-08 | 已实现（含 RSS 采集与防崩溃死循环） |
| REQ-010 | 低磁盘空间拒绝启动并提示可清理项 + 杀毒白名单提示 | M1a | `internal/space`, `web` | TC-10 | 核心与 UI 已实现（UT `77.4%`） |
| REQ-011 | 模组上传安全校验（路径穿越/压缩炸弹/扩展名白名单），禁用移至 `mods_disabled/`，不误删无 `ModInfo.xml` 配置覆盖目录，导出客户端清单 | M1b | `internal/mods`, `internal/server/server_m1b.go` | TC-09 | 已实现并完成模拟联调（`77.7%`） |
| REQ-012 | 指令模板表单执行与审计 | M1b | `internal/commands`, `internal/server/server_m1b.go` | TC-06 | 已实现并完成浏览器点测（`96.9%`） |
| REQ-013 | 物品目录（XPath + `extends` + `Localization.txt` + 散图优先/图集回退）与刷取 | M1b | `adapters/sevendtd/items.go`, `internal/db` | TC-05 | 已实现并完成浏览器点测 |
| REQ-014 | 玩家管理五层与可选 ServerKit 接入，离线直写强制快照+体检 | M1b | `internal/players`, `adapters/sevendtd/players.go` | TC-07 | 已实现并完成模拟联调（`82.2%`） |
| REQ-015 | Linux Ubuntu 24.04 LTS（systemd）与 Windows 10/11 双平台可运行 | M1a | `.github/workflows/ci.yml`, `docs/05-deployment/` | TC-12 | 开发中 |
| REQ-016 | 核心层通过 `internal/adapter` 可选能力接口调度生命周期/控制台/日志/玩家/物品/背包，新增游戏不改 `internal/server/` | M2 | `internal/adapter`, `internal/server`, `adapters/sevendtd/runtime.go` | UT-M2-E2E | 已实现（Mock 联调通过，生产代码 0 适配器导入） |
| REQ-017 | 泰拉瑞亚 TShock 适配器（自动维护 `config.json` REST 端口与 token、token 脱敏、`.dll` 插件同步、日志监听、物品目录、玩家动作与热备/优雅停服） | M2 | `adapters/tshock`, `web/src` | UT-TSHOCK, UT-M2-E2E | 已实现待实机 TShock 复验 |
