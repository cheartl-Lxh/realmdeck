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
