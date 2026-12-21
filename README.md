# RealmDeck（多游戏开服器）

[![CI](https://github.com/cheartl-Lxh/realmdeck/actions/workflows/ci.yml/badge.svg)](https://github.com/cheartl-Lxh/realmdeck/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/cheartl-Lxh/realmdeck)](https://github.com/cheartl-Lxh/realmdeck/releases/latest)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

面向个人闲置电脑与自用多实例服务器的跨平台（Windows / Linux）单文件游戏服务端控制台：**Go + Vue 3 内嵌界面**，目前已内置支持 **七日杀（7DTD）**、**泰拉瑞亚（tModLoader + Steam 创意工坊）** 与 **我的世界（Minecraft + `.mrpack` 客户端整合包转服务端）**。

> 可直接前往 [Releases](https://github.com/cheartl-Lxh/realmdeck/releases/latest) 下载 `realmdeck-windows-amd64.exe` 或 `realmdeck-linux-amd64` 预编译单文件（附 `SHA256SUMS.txt`）。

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

## 快速开始（怎么启动）

RealmDeck 是**单可执行文件 + 内嵌 Web 控制台**（默认仅监听 `127.0.0.1:18080`，切勿直接映射至公网）。

### 方式 A：使用项目根目录一键启动脚本（推荐）

- **Windows**：直接双击 [start.bat](start.bat)（或在 PowerShell 运行 `.\start.ps1`）
- **Linux / macOS**：执行 `chmod +x start.sh && ./start.sh`

脚本会自动完成：检查/编译 `bin/` 单文件 → 首次运行时交互设置管理员密码（>= 8 位）→ 打开浏览器 `http://127.0.0.1:18080` → 启动控制台。

### 方式 B：手动命令启动

```bash
# 如需从源码编译（需要 Node 22 + pnpm 与 Go 1.26+）
cd web && pnpm install --frozen-lockfile && pnpm build && cd ..
CGO_ENABLED=0 go build -tags embed_ui -o bin/realmdeck ./cmd/realmdeck
```

**Windows (PowerShell)**：

```powershell
"YourStrongPass123" | .\bin\realmdeck-windows-amd64.exe --data-dir .\data init-admin --username admin
.\bin\realmdeck-windows-amd64.exe --data-dir .\data serve --listen 127.0.0.1:18080
```

**Linux (Ubuntu 24.04 / Debian)**：

```bash
printf '%s\n' 'YourStrongPass123' | ./bin/realmdeck-linux-amd64 --data-dir ./data init-admin --username admin
./bin/realmdeck-linux-amd64 --data-dir ./data serve --listen 127.0.0.1:18080
```

浏览器打开 `http://127.0.0.1:18080` 登录后按引导开服：
1. 首次登录无实例时自动进入 **「我要开服」引导向导**（也可随时点击顶部 `+ 我要开服`）；
2. **第 1 步 选择游戏**：七日杀（`7dtd`）、泰拉瑞亚 · 模组服（`tmodloader`）或我的世界 · 模组整合包服（`minecraft`）；
3. **第 2 步 选择版本、安装路径与获取方式**：支持**自定义服务端盘符/路径与目录选择器**，可选自动下载（7dtd SteamCMD / tModLoader GitHub Release / Fabric 官方 Meta API + 自动探测/引导 JDK 17/21）、**直接关联本机已有目录（零拷贝免重下）**或复制导入；
4. **第 3–5 步**：服务端就绪后解锁当前游戏的**世界/存档路径设置与服务器设置**（回写 `serverconfig.xml`、`serverconfig.txt` 或 `server.properties` + `eula.txt`）与**模组/创意工坊/整合包导入**（支持 `.mrpack` 自动联网下载远程模组并剔除纯客户端模组），最后**一键开服**（Windows 子进程统一无黑框运行并内置实时控制台日志）。

## 路线图与当前状态

| 阶段 | 内容 | 当前状态 |
| :--- | :--- | :--- |
| **M1a** | 核心骨架、单管理员登录与审计、七日杀 `.7rg` 校验修复/日志哨兵/短连接 Telnet、多实例端口、6h 快照回滚、守护重启、内嵌 UI | ✅ 已完成 |
| **M1b** (`0.4.0-m1b`) | 指令模板、模组安全校验与启服前同步、XPath 物品目录、玩家管理与可选 ServerKit | ⏳ 开发与真实 7dtd 3.4 联调已完成；待 [3 天长跑准出清单](docs/04-testing/m1b-soak-checklist.md) 外部收口 |
| **M2** (`0.5.0-m2`) | 核心层与适配器解耦、**「我要开服」分步引导向导与自动下载器**、TShock 适配器（源码保留但已取消注册） | ✅ 骨架与向导已完成（泰拉瑞亚主适配器已切换为 `tmodloader`） |
| **M2.5** | `tmodloader` 适配器 + Steam 创意工坊（单个/合集/排行/自动重试/速度）、目录选择器、删除实例、多盘符空间、全游戏无黑框运行与控制台日志面板、结构化错误提示 | ✅ 已完成并完成实机验收 |
| **M3** | Minecraft 模组整合包服（Fabric Meta API、JDK 17/21 自动探测/引导、`.zip`/`.mrpack` 转换与 `modrinth.index.json` 远程模组自动下载、SHA-512/SHA-1 校验、崩溃诊断） | ✅ 核心能力已落地并完成实机验收（Paper/Vanilla 引擎与 Modrinth 检索待按需扩展） |
| **M1.5** | 移除物品、离线玩家背包查看/修改、静音/警告、游戏内权限只读展示 | ⬜ 未开始 |
| **M4** | 完整安装包、服务注册自动化、自动更新与可选 Docker 控制面 | ⬜ 未开始 |

## 文档导航（按项目管理阶段分类）

- 项目管理与监控（计划 / 风险 / 变更 / 度量）：[docs/00-pm/](docs/00-pm/project-management-plan.md)
- 启动与需求基线（WBS / RTM）：[docs/01-requirements/requirements-baseline.md](docs/01-requirements/requirements-baseline.md)
- 规划与设计（V1.6 主方案 / 架构与 Schema）：[docs/02-design/design-v1.6.md](docs/02-design/design-v1.6.md)、[architecture-and-schema.md](docs/02-design/architecture-and-schema.md)
- 执行与开发规范：[docs/03-development/coding-conventions.md](docs/03-development/coding-conventions.md)
- 验证与测试计划：[docs/04-testing/m1a-test-plan.md](docs/04-testing/m1a-test-plan.md)
- 部署与环境记录：[docs/05-deployment/ubuntu-wsl-env-setup.md](docs/05-deployment/ubuntu-wsl-env-setup.md)
- 归档（历史基线）：[docs/06-archive/design-v1.5.md](docs/06-archive/design-v1.5.md)

## 状态

- 当前版本基线：**`0.6.0-m3`**（20 个 Go 测试包全绿，Windows / Linux 单二进制交叉构建通过），详报见 [status-report.md](docs/00-pm/status-report.md) 与 [change-log.md](docs/00-pm/change-log.md)。

## License

[MIT](LICENSE)
