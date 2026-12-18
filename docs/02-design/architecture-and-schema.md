# 架构与数据契约（M1a）

## 一、仓库目录骨架

```text
cmd/realmdeck/            # CLI 与 HTTP 入口（init-admin / status / check-region / serve）
internal/
  config/                 # instance.yaml 模型、校验、原子写、世界名变更检测、UTC 时间戳
  db/                     # modernc.org/sqlite（WAL）、Schema 迁移、只读索引同步、job/audit/user
  adapter/                # 游戏无关 Adapter 接口与声明式 Capability 结构
  auth/                   # bcrypt 密码哈希、会话管理（后续迭代）
  backup/                 # 全世界快照、prerollback、保留策略（后续迭代）
  guard/                  # 崩溃/定时/内存阈值守护（后续迭代）
  space/                  # 磁盘占用与低空间拒启（后续迭代）
  server/                 # net/http API 与 embed.FS 静态资源（后续迭代）
adapters/
  sevendtd/               # 七日杀实现：spec/runtime/region/logwatch/telnet/steamcmd/items/players
  tshock/                 # 泰拉瑞亚 TShock 实现：spec/config/rest/logwatch/items/runtime
web/                      # Vue 3 + TypeScript + Vite 前端（动态读取 /api/adapters）
docs/                     # 按阶段分类的项目管理与技术文档（00-pm .. 06-archive）
testdata/local/           # .gitignore 忽略的本机/脱敏实机样本
```

## 二、`instance.yaml` Schema（最小基线）

```yaml
schema_version: 1
id: 7dtd-main                    # 不可变短 ID: ^[a-z0-9][a-z0-9_-]{1,39}$
display_name: 主服（红克城）      # 可改名，不影响目录与存档绑定
game: 7dtd
version: public
server_dir: server
save_dir: saves
game_world: Redeker City
game_name: MyRWG08
ports:
  game_tcp: 26900
  game_udp_start: 26900
  game_udp_end: 26903
  telnet_tcp: 8081
  web_dashboard_tcp: 0
backup:
  interval_hours: 6              # 默认每 6 小时
  keep_count: 16
  backup_all_worlds: true        # 覆盖 Saves/ 下全部世界
guard:
  crash_restart: true
  memory_threshold_mb: 6144      # 16GB 主机建议 6GB 水位
  daily_restart_time: "05:10"
  require_empty_server: true     # 有人在线阻断，查询失败降级人工确认
serverkit_url: ""                # 可选，仅启用 ServerKit 背包读取时填写 http(s)://...
mods: []                         # {name, version, enabled, source_file, sha256}
```

校验规则：
- `id` 只允许小写字母、数字、`-`、`_`（防路径穿越与中文/空格兼容问题）；
- 原子写入（写同目录临时文件 → `Sync` → `Close` → `Rename`）；
- `Save()` 前比对旧 `game_world` / `game_name`，若发生变化返回警告标记供 UI 强确认；
- 所有快照时间戳统一 UTC 无冒号格式 `20060102-150405Z`（兼容 Windows NTFS）。

## 三、`state.db` 表结构（SQLite WAL）

启动时自动执行幂等迁移（`CREATE TABLE IF NOT EXISTS`），启用 `PRAGMA journal_mode=WAL; PRAGMA foreign_keys=ON; PRAGMA busy_timeout=5000;`。

| 表 | 权威写入源 | 说明 |
| :--- | :--- | :--- |
| `instance` | 状态列：DB；`*` 配置列：YAML 只读索引 | `id`, `display_name*`, `game*`, `version*`, `server_dir*`, `save_dir*`, `game_world*`, `game_name*`, `ports_json*`, `status`, `pid`, `updated_at` |
| `snapshot` | DB | `id`, `instance_id`, `created_at`, `path`, `size_bytes`, `trigger_reason`, `mod_manifest_hash` |
| `mod` | YAML 只读索引 | `id`, `instance_id`, `name*`, `version*`, `enabled*`, `source_file*`, `sha256*` |
| `job` | DB | `id`, `instance_id`, `job_type`, `status`（`running`/`succeeded`/`failed`/`interrupted`）, `progress`, `error_msg`, `started_at`, `finished_at`；启动时自动将遗留 `running` 标为 `interrupted` |
| `event` | DB | `id`, `instance_id`, `created_at`, `event_type`, `message`, `actor`, `role`, `result` |
| `audit_log` | DB | `id`, `created_at`, `actor`, `role`, `action`, `target`, `params_summary`, `result` |
| `user` | DB | `id`, `username`（唯一）, `password_hash`（bcrypt）, `role`（默认 `admin`）, `created_at` |
| `item_catalog` | DB（可重建缓存） | `id`, `instance_id`, `item_id`, `display_name`, `icon_path`, `mod_source`, `updated_at` |

## 四、HTTP 与 CLI 契约（M1a 起点）

- **CLI 子命令**：
  - `realmdeck --data-dir <dir> init-admin --username <name>`：交互或 stdin 读取密码，bcrypt 写入 `user` 表；
  - `realmdeck --data-dir <dir> status`：输出 DB、实例数、中断任务数、待检查状态；
  - `realmdeck --data-dir <dir> check-region <region-dir> [--repair --early-dir <dir> --quarantine-dir <dir>]`：离线/启服前体检 `.7rg` 文件头与索引表，按需隔离 `error_backup_*` 并执行「预警快照还原 → L1 修复」（默认只读 dry-run）；
  - `realmdeck --data-dir <dir> serve [--listen 127.0.0.1:18080] [--allow-lan]`：未显式传 `--allow-lan` 时强制拒绝非 loopback 监听地址。
- **最小健康探针**：`GET /api/health` → `{"status":"ok","version":"0.5.0-m2","bind":"127.0.0.1:18080"}`。
- **适配器可选运行时接口（`internal/adapter`）**：`internal/server` 生产代码不导入任何具体适配器，由 `cmd/realmdeck` 通过 `server.New(..., adapters...)` 显式注入；可选能力接口包括 `CommandResolver`、`PreStartPreparer`、`ConsoleController`、`LogMonitor`、`PlayerController`、`ItemCatalogProvider`、`InventoryProvider`、`ServerInstaller` 与 `SettingsConfigurator`，另于 `ModsSpec` 声明 `mod_event_types`、于 `Spec.Setup` 声明版本与世界/服务器表单字段。
- **开服引导向导 API**：`GET /api/adapters/{id}/versions`、`GET/POST /api/instances/{id}/install`（依托 `job` 表跟踪异步下载/导入进度，Steam 凭据仅驻留内存不落盘不入审计）、`GET/PUT /api/instances/{id}/settings`（按适配器表单读写 `instance.yaml` 与游戏原生配置，响应剥离密码字段）。
- **TShock 端口映射**：复用 `ports.game_tcp`（默认 `7777`，步长 `1`）与 `ports.web_dashboard_tcp`（作为 TShock REST API 端口，默认 `7878`，步长 `1`），无需改动 `instance.yaml` 或 `state.db` Schema。
- **M1b 运行时与管理 API**（均需会话鉴权，高危操作强校验 `confirm=true` 并写 `audit_log`）：
  - 生命周期与事件：`POST /api/instances/{id}/{start|stop|restart}`、`GET /api/instances/{id}/runtime`、`GET /api/instances/{id}/events`、`GET /api/events`；
  - 指令模板：`GET /api/instances/{id}/commands`、`POST /api/instances/{id}/commands/exec`；
  - 模组管理：`GET /api/instances/{id}/mods`、`POST /api/instances/{id}/mods/upload`、`POST /api/instances/{id}/mods/{folder}/toggle`、`DELETE /api/instances/{id}/mods/{folder}?confirm=true`、`GET /api/instances/{id}/mods/manifest`；
  - 物品目录：`POST /api/instances/{id}/items/refresh`、`GET /api/instances/{id}/items?q=...`、`GET /api/instances/{id}/items/icon/{filename}`；
  - 玩家与 ServerKit：`GET /api/instances/{id}/players`、`POST /api/instances/{id}/players/action`、`GET /api/instances/{id}/players/{playerId}/inventory`。
