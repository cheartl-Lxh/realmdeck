# M1a 迭代 4 与阶段验收报告

- **日期**：2026-12-18
- **版本**：`0.3.0-m1a`
- **阶段结论**：**M1a 核心能力模块与单文件交付达成（可进入 M1a → M1b 衔接与实机长跑验收）**；剩余需真实浏览器与新装 SteamCMD 实例联调项已在下表如实标注，不虚报为已完成。

## 一、待查检查项核对结果

| 检查项 | 结果 | 证据 |
| :--- | :--- | :--- |
| `7644bc2` GitHub Actions CI（Ubuntu + Windows + pnpm 12 + `-tags embed_ui`） | ✅ 通过 | `conclusion: success` |
| 远端 `7DTD-log-watch` 计划任务 | ✅ 运行中 | `State: Running` |
| 远端七日杀服务端健康状态 | ✅ 运行中 | `PID: 2236`，`StartGame done`，`Incorrect region file header` = `0`，`Sector offset < 3` = `0` |
| 103 个真实 `.7rg` 存档只读体检（迭代 2） | ✅ 0 误报 | `checked=103 bad=0 repair=false` |
| `deploy/windows/start-realmdeck.ps1` 语法检查 | ✅ 通过 | PowerShell AST 解析 `PS1 parse errors: 0` |
| `deploy/systemd/realmdeck.service` 语法检查 | ✅ 通过（0 语法错） | `systemd-analyze verify` 仅提示 `/opt/realmdeck/realmdeck` 尚未安装（部署时注意 `chmod 0644`） |
| `zhishiku` 私有知识库改动状态 | ⚠️ 仅本地未推送 | 待用户确认是否 commit/push |

## 二、迭代 4 新增模块与单测（`go vet ./... && go test -cover ./...`）

| 包路径 | 覆盖率 | 本轮新增 |
| :--- | :--- | :--- |
| `internal/runner` | **`81.8%`** | 跨平台进程托管、`EnsureCanStart` 低空间拒启、`PreStart` 钩子、优雅停服超时强杀 |
| `adapters/sevendtd` | **`67.4%`** | `steamcmd.go`（匿名安装参数 + 保留注释更新 `serverconfig.xml`）、`players.go`（`lpi` 在线人数解析，异常返回 error 供降级） |
| 其余 9 个包 | 全绿 | `guard 87.5%` / `auth 84.8%` / `space 77.4%` / `ports 76.9%` / `backup 70.2%` / `config 67.7%` / `db 64.8%` / `cmd 62.9%` / `server 50.2%` |

## 三、M1a 全周期量化总览

| 指标 | 基线（阶段 0） | 迭代 1 | 迭代 2 | 迭代 3 | 迭代 4 |
| :--- | :--- | :--- | :--- | :--- | :--- |
| Go 文件数 | `0` | `13` | `24` | `31` | **`37`** |
| Go 代码行数 | `0` | `1,832` | `3,119` | `3,696` | **`4,067`** |
| Go 源码字节数 | `0` B | `53,094` B | `91,132` B | `109,042` B | **`118,732` B** |
| 有测试且全绿的包 | `0` | `4` | `9` | `10` | **`11`** |
| Windows 单文件（含前端） | — | `16.0 MB` | `16.8 MB` | `17.3 MB` | **`17.3 MB`**（`18,186,752` B） |
| Linux 单文件（含前端） | — | `15.9 MB` | `16.8 MB` | `17.2 MB` | **`17.2 MB`**（`18,073,709` B） |

## 四、M1a → M1b 验收用例（TC-01..TC-12）如实状态

- **已通过单元/模拟/实机冒烟验证**：TC-01（103 真实 `.7rg` 0 误报 + 合成坏头还原/L1 单测）、TC-02（`ApplyServerConfig` + 世界变更 409 单测）、TC-03（Mock Telnet 短连接 + 远端真实停服验证 + 快照/回滚单测）、TC-04（`guard 87.5%` + `ParsePlayerCount`）、TC-06（`audit_log` 写入与查询）、TC-08（`guard` 策略与 `runner` 进程测试）、TC-10（`space` + `runner` 低空间拒启）、TC-11（`ports` + 双开 API 测试）、TC-12（Ubuntu 24.04 WSL2 `lxh` 单文件冒烟 + `systemd` 单元验证）。
- **待新开会话 / 真实环境联调收尾**：
  1. 在隔离测试目录用本机 `D:\steamcmd\steamcmd\steamcmd.exe` 拉取一份独立测试服务端，串联 `runner` + `logwatch` + `telnet` + 定时 6h 备份任务；
  2. 在真实浏览器打开控制台点按核对登录、建实例、改世界名 409 提示、快照与回滚弹窗；
  3. 进入 **M1b**：指令模板执行页、模组上传安全校验（TC-09）/`mods_disabled/`/清单导出、物品目录 XPath+散图（TC-05）、玩家管理与可选 ServerKit（TC-07）。
