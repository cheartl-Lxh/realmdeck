# M1a 迭代 1 测试与验证报告

- **日期**：2026-12-18
- **执行环境**：开发机 Windows 10（`go1.27.5 windows/amd64`，`CGO_ENABLED=0`）+ 远端验收机 Ubuntu 24.04.5 LTS（WSL 2，默认非 root 账号 `lxh`）
- **结论**：**通过**（静态检查 0 告警、全部单元测试通过、双端零 CGO 交叉构建成功、Linux 实机冒烟通过）

## 一、自动化测试结果（`go vet ./... && go test -cover ./...`）

| 包路径 | 状态 | 语句覆盖率 | 耗时 |
| :--- | :--- | :--- | :--- |
| `adapters/sevendtd` | PASS | `66.4%` | `2.078s` |
| `cmd/realmdeck` | PASS | `44.1%` | `2.225s` |
| `internal/adapter` | 无测试（纯接口/结构体定义） | — | — |
| `internal/config` | PASS | `67.7%` | `0.991s` |
| `internal/db` | PASS | `75.3%` | `1.134s` |

## 二、交叉构建产物

| 产物 | 字节数 | CGO |
| :--- | :--- | :--- |
| `bin/realmdeck-windows-amd64.exe` | `16,741,376` B（~16.0 MB） | `0` |
| `bin/realmdeck-linux-amd64` | `16,658,531` B（~15.9 MB） | `0` |

## 三、Ubuntu 24.04 实机冒烟验证（`lxh` 非 root）

- `init-admin --username lxh`（经 stdin 传口令）→ 成功创建 `bcrypt` 管理员记录并写入 `audit_log`；
- `status` → `journal=wal instances=0 users=1 interrupted_jobs=0 recovered_now=0 audits=1`；
- `serve --listen 0.0.0.0:18080`（未传 `--allow-lan`）→ 按预期拒绝并提示 `refusing to bind non-loopback address`；
- 验证后已清理 `/tmp` 临时文件与远端暂存目录，并执行 `wsl --shutdown` 释放内存。

## 四、已知缺口（留待后续迭代）

- 尚未用真实七日杀 `.7rg` 样本文件跑 `check-region`（当前为按 Hermes 实测字节规范构造的合成样本单测）；
- `cmd/realmdeck` 中 `check-region` CLI 路径与 `serve` 启动路径尚未补全端到端单测（覆盖率 `44.1%`）；
- 尚未实现 SteamCMD 安装器、多实例端口自动分配器、备份/回滚调度、守护重启与 Vue 3 前端界面。
