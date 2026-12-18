# RealmDeck（多游戏开服器）

一个面向个人闲置电脑与自用多实例服务器的跨平台（Windows / Linux）游戏服务端管理工具。

## 为什么要做这个项目

和朋友联机开服（如七日杀、泰拉瑞亚、Minecraft）时，折腾最多的往往不是游戏本身，而是反复踩这些坑：

- 存档区域文件头损坏（如 `badMagic`），建筑或进度直接消失；
- 服务端内存持续上涨，长时间运行后写坏存档；
- 控制台窗口被误关，进程挂死或异常退出；
- 备份脚本漏目录、改完 `GameName` 后找不到存档；
- 大型模组需要人工整理客户端同步清单；
- 管理员不熟英文物品 ID 与控制台指令，查表费时。

RealmDeck 把这些经验固化为开箱即用的工具：**单个可执行程序 + 内嵌本地网页界面**，在同一套界面里完成服务端安装、启停、守护、模组管理、存档体检与回滚、磁盘空间管理、指令模板、物品搜索刷取与玩家管理。

## 项目边界

- **做**：本机多实例托管、适配器驱动的多游戏接入、存档体检/快照/回滚、模组安全校验与客户端清单导出、指令模板、按适配器能力渲染的物品与玩家管理。
- **不做**：内网穿透（由用户已有穿透工具负责）、多租户 SaaS 平台、云端备份、游戏客户端与模组社区。

## 技术选型

| 层级 | 选型 | 原因 |
| :--- | :--- | :--- |
| 后端核心 | Go（1.26+） | 原生交叉编译单可执行文件（Win/Linux）、低内存占用、进程/网络/压缩/XML 生态成熟 |
| 前端界面 | Vue 3 + TypeScript + Vite（`embed.FS` 内嵌） | 表格与表单开发效率高，构建产物打进单个二进制 |
| 本地数据库 | SQLite（`modernc.org/sqlite`，纯 Go 免 CGO）+ WAL | 跨平台交叉编译无需 gcc/MinGW，零运维 |
| 适配器机制 | 声明式 YAML + Go 内建适配器接口 | 干净主机无需预装 Python/Bash/PowerShell，安全可控 |
| 托盘入口 | 与后台服务进程分离（Windows 形态 A 可选独立进程） | 关托盘或浏览器不影响服务端运行 |

## 路线图

- **M1a**：核心框架、单管理员登录与审计、七日杀适配器（SteamCMD 安装、多实例端口分配、Telnet 与 `saveworld`、快照回滚与 `badMagic` 体检、守护重启）及基础 UI（Win / Linux 可运行）。
- **M1b**：指令模板、模组上传校验/禁用/清单导出、物品目录（XPath 合并、散图图标、中文搜索与刷取）、玩家管理（含可选 ServerKit 接入），完成 3 天无人干预验证。
- **M1.5**：移除物品、离线玩家背包查看/修改、静音/警告、游戏内权限只读展示。
- **M2**：泰拉瑞亚（TShock）适配器，验证“新增游戏不改核心”。
- **M3**：Minecraft（Java 版、基岩版）适配器。
- **M4**：完整安装包、服务注册自动化、自动更新与可选 Docker 控制面。

## 文档导航（按项目管理阶段分类）

- 项目管理与监控（计划 / 风险 / 变更 / 度量）：[docs/00-pm/](docs/00-pm/project-management-plan.md)
- 启动与需求基线（WBS / RTM）：[docs/01-requirements/requirements-baseline.md](docs/01-requirements/requirements-baseline.md)
- 规划与设计（V1.6 主方案 / 架构与 Schema）：[docs/02-design/design-v1.6.md](docs/02-design/design-v1.6.md)、[architecture-and-schema.md](docs/02-design/architecture-and-schema.md)
- 执行与开发规范：[docs/03-development/coding-conventions.md](docs/03-development/coding-conventions.md)
- 验证与测试计划：[docs/04-testing/m1a-test-plan.md](docs/04-testing/m1a-test-plan.md)
- 部署与环境记录：[docs/05-deployment/ubuntu-wsl-env-setup.md](docs/05-deployment/ubuntu-wsl-env-setup.md)
- 归档（历史基线）：[docs/06-archive/design-v1.5.md](docs/06-archive/design-v1.5.md)

## 状态

- 已通过单元/模拟/实机冒烟验证，详见 [m1a-iter4-acceptance-report.md](docs/04-testing/m1a-iter4-acceptance-report.md)。

**M1a 核心能力已完成**，即将进入隔离实机联调与 **M1b**（指令模板、模组、物品目录、玩家管理）。

## License

[MIT](LICENSE)
