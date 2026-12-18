# 多游戏开服器（RealmDeck）设计方案（V1.6）

> 本版基于 [design-v1.5.md](../06-archive/design-v1.5.md) 修订，融入真实七日杀线上排障复盘（`session-20261207`）与模组白名单实战结论，是 M1a 开发的正式设计基线。

## 一、目标、痛点与边界

- **目标**：单可执行文件 + 内嵌本地 Web UI 的跨平台（Windows / Linux）多游戏服务端管理工具；内网穿透由用户已有第三方工具负责。
- **目标用户**：个人闲置电脑玩家与自用/固定小圈子多实例托管者（非多租户平台）。
- **核心痛点固化**：
  1. 存档区域文件头损坏（`badMagic` / `Sector offset < 3`）→ 实时日志哨兵预警快照 + 启动前体检/L1 保守修复 + `error_backup_*` 隔离；
  2. 堆内存长期上涨（16GB 机曾达 7–8.6GB / RSS 16.7GB）写坏存档 → 内存阈值与定时重启（有人在线阻断、无人执行）；
  3. 控制台窗口误关或长连接 Telnet 导致关服日志死循环 → 后台托管 + 按需短连接 Telnet；
  4. 单世界写死备份脚本漏备、`GameWorld`/`GameName` 误改 → 默认每 6 小时备份 `Saves/` 下全部世界 + 变更强提醒；
  5. 大型模组客户端同步与白名单踩坑 → 导出客户端清单 + 日志巡检 `Failed initializing ModAPI` / 同名忽略 / 白名单拦截。
- **边界**：不做内网穿透、多租户 SaaS、云端备份、游戏客户端与模组社区；Docker 放 v1.x 可选，多用户与完整 RBAC 放后续版本。

## 二、产品形态、部署与安全

- **形态**：Go 1.26+ 单二进制 + `embed.FS` 内嵌 Vue 3 / TS / Vite；后台守护服务与 Windows 托盘入口进程分离。
- **部署矩阵**：A（Win 10/11 可执行文件+脚本/托盘）、B（Win Server 2016+ 安装包/服务）、C（Ubuntu 22.04/24.04 LTS & Debian 12 systemd 优先、无 systemd 退化）、C1（Linux Docker v1.x 可选）。
- **认证与网络红线**：
  - 默认**仅监听 `127.0.0.1`**，设置页“仅本机访问”开关默认开启；关闭后才监听内网/指定网卡并弹风险提示；
  - 无桌面 Linux 支持 **SSH 端口转发** 或 **CLI `init-admin`** 初始化单管理员密码（`bcrypt` 哈希）；
  - 高危操作（删实例、删/回滚存档、控制台指令、上传删模组、改端口/重启策略、玩家修改/封禁）通过**二次确认 + 审计日志**保护（V1 单管理员不建 RBAC）。
- **宿主防病毒提示**：首次向导提醒用户将 `<数据根>` 与存档目录加入杀毒软件（火绒 / Defender）白名单，且避免置于 OneDrive 同步目录。
- **目录结构**：

```text
<数据根>/
  instances/<instance_id>/   # 不可变短 ID，展示名在 instance.yaml
    server/                  # 服务端程序
    saves/                   # 统一存档根（原生 UserDataFolder/SaveGameFolder 重定向）
    mods/                    # 已启用模组
    mods_disabled/           # 已禁用模组（移出 mods/ 防继续加载）
    cache/item_catalog/      # 物品目录与图标缓存（可重建）
    instance.yaml            # 唯一配置源
  runtimes/                  # 共享运行时（steamcmd、Java、.NET）
  backups/<instance_id>/<YYYYMMDD-HHmmssZ>/
    archive.tar.zst          # 或 .zip（含 Saves/ 下全部世界 + 关键配置 + instance.yaml）
    manifest.json            # 版本、存档映射、模组清单及哈希、schema 版本
  logs/                      # 控制面日志与哨兵事件报告
  state.db                   # SQLite（WAL 模式）
```

## 三、架构与技术栈

- **7 层职责**：控制层、实例层、守护层、存档层、空间层、适配层、指令层。
- **选型**：Go（1.26+）+ Vue 3 / TypeScript / Vite（`embed.FS`）+ `modernc.org/sqlite`（纯 Go 免 CGO，WAL）+ `gopkg.in/yaml.v3` + `golang.org/x/crypto`（`bcrypt`）。适配器采用 **Go 内建接口 + 声明式 YAML**，零外部脚本环境依赖。
- **配置源防双写**：`instance.yaml` 是配置唯一权威源；`state.db` 的 `instance` / `mod` 表配置列仅作从 YAML 重建的只读查询索引，绝不反向回写。
- **适配器核心规范**：保留 `id/name/install/version/server_dir/config/ports/lifecycle/players/admin/saves/mods/commands/items/console/runtimes`，其中：
  - `ports` 含协议、默认端口、多实例偏移步长与 TCP 探测；
  - `lifecycle` 必含 `ready_probe` 与 `save_complete_probe`；
  - `players` 统一 `data_write_safety.method`（`runtime_api` / `console_command` / `file_direct` / `unsupported`），`actions` 覆盖 `give_item/remove_item/modify_attribute/teleport/kick/ban/unban/ban_ip/whitelist/mute/warn/message/broadcast/reset`。

## 四、七日杀适配器（M1 实战加固版）

1. **安装与版本**：SteamCMD（appid `294420`）匿名拉公开分支；旧版/实验分支需登录 Steam 账号。
2. **存档重定向**：优先 `serverconfig.xml` 的 `UserDataFolder` / `SaveGameFolder`；兼容大型模组子目录（如 `UndeadLegacy\Saves\<World>\<GameName>`），创建与改配置后立即核对实际目录。变更 `GameWorld` / `GameName` 时强提醒防误开新档。
3. **控制通道（关键修复）**：
   - 无头模式不依赖 `stdin` 管道，默认走内置 **Telnet**（默认 TCP `8081`，密码留空仅监听 `127.0.0.1`，多实例自动错开端口）；
   - **必须按需短连接**（连接 → 鉴权 → 发指令 → 读回执 → 立即断开），避免长期连接在关服时触发 `ERR Error sending to console server:` 日志死循环（曾实测刷 6454 条、卡 2 分钟）；
   - 保存指令为 **`saveworld`（`sa`）**；关闭流程为 `saveworld` → 确认落盘 → `shutdown` → 超时强杀并记录事件。
4. **`.7rg` 校验与三级防护链（实测字节规范）**：
   - 格式：文件大小 ≥ `8192` 且为 `4096` 整数倍；扇区 0 前 4 字节魔数为 `37 72 67 01`（`"7rg\x01"`），其余清零；偏移 `4096` 处为 `1024 × uint32 LE` 索引表，非零项低 24 位为扇区号（`>= 3`），高 8 位为扇区数，目标扇区偏移 `+16..+20` 为 `"ttc\x00"`。
   - **日志哨兵**：每 5 秒增量扫描日志，命中 `Sector offset < 3` / `Incorrect region file header` 时用共享读（`FILE_SHARE_READ|WRITE`）立即拍下 `.early.bak` 预警快照（同区域 60 秒去重，保留最早最干净副本）。
   - **启动前修复顺序**：① 移出 `Region/` 下刷屏的 `error_backup_*` 至隔离目录；② 发现损坏文件时**优先还原可用预警快照**（魔数对、坏指针为 0、体积 ≥ 原文件 90%）；③ 无可用快照时退回 **L1 保守修头**（先备份 `.broken.bak`，重置魔数 `37 72 67 01`、清零扇区 0 其余字节、清空坏指针）；④ **`FELLTHROUGHWORLD` 掉虚空只记录报告，绝不自动删除/重置 `.7rg`**（仅人工确认/白名单允许重置）。
5. **日志健康检查与就绪探测**：
   - 就绪标记：`createWorld() done` → `StartGame done` → `[EOS] Server registered`（Steam 登录超时对直连 IP 非致命）；
   - 告警提取：`Failed initializing ModAPI`、`Mod with same name (...) already loaded, ignoring`、模组白名单拦截提示（提示核对 `Initialized code in mod` 及客户端/服务端白名单与版本一致性，注：白名单只拦 `Mod.InitModCode` 不拦 XML）。
6. **备份与回滚**：默认每 **6 小时**备份 `Saves/` 下**全部世界**（不写死单个世界名），回滚前强制备份 `prerollback_<UTC时间戳>`，校验文件数、`main.ttw` 与 `.7rg` 魔数；备份与存档同物理盘时界面提示异盘拷贝。
7. **模组与物品目录（M1b）**：
   - 通用安全校验（路径穿越/压缩炸弹/大小/扩展名白名单），禁用移至 `mods_disabled/`；**不得把无 `ModInfo.xml` 的目录（如 `ULAutostop` 配置覆盖目录）误判为废目录自动删除**；
   - 物品目录解析应用模组 **XPath 补丁**（`<append>/<set>/<remove>`）+ `extends` 继承 + `Localization.txt`，图标优先读 `Data/ItemIcons/` 与 `Mods/*/ItemIcons/` 散图、图集回退；
   - 玩家背包查看按需接纯服务端 **ServerKit**（依赖 `0_TFP_Harmony` 等组件，关闭 EAC 视版本与模组生态而定）。
8. **端口（多实例自动错开）**：TCP `26900`、UDP `26900–26903`（跨平台联机），可选控制端口 TCP `8080`（WebDashboard）/ `8081`（Telnet）；运行时探测是否真正监听（配置文件开启不等于监听成功）。

## 五、里程碑与变更记录

- **M1a**（当前）：`config`、`db`、`auth`、7dtd `.7rg` 校验/修复/哨兵/短连接 Telnet、多实例端口、备份回滚、守护重启、基础 Web UI；Win10/11 + Ubuntu 24.04（systemd）可跑通。
- **M1b**：指令模板、模组管理、物品目录与刷取、玩家管理 + ServerKit；连续 3 天无人工干预。
- **M1.5 → M2 → M3 → M4**：扩展玩家能力 → TShock → Minecraft Java/基岩 → 安装包/服务自动注册/自动更新/可选 Docker 控制面。
- 完整变更见 [change-log.md](../00-pm/change-log.md)，风险追踪见 [risk-register.md](../00-pm/risk-register.md)。
