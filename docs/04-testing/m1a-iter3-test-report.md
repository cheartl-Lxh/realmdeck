# M1a 迭代 3 测试与验证报告

- **日期**：2026-12-18
- **版本**：`0.3.0-m1a`
- **结论**：**通过**（修复 `auth_test.go` CI 过期抖动；新增 `internal/space`、完整实例/快照/回滚/空间 HTTP API、Vue 3 + TS + Vite 前端与 `-tags embed_ui` 单文件内嵌打包）

## 一、前端构建（`pnpm build`）

- 工具链：`vue 3.5.47`、`vite 6.4.6`、`typescript 5.9.3`、`vue-tsc 2.2.12`（零重型 UI 组件库；`web/pnpm-workspace.yaml` 显式授权 `esbuild` 构建脚本）
- 耗时：`592ms`
- 产物：`index.html` `0.48 kB`（gzip `0.33 kB`）、CSS `4.62 kB`（gzip `1.57 kB`）、JS `83.99 kB`（gzip `32.57 kB`）

## 二、Go 自动化测试（`go vet ./... && go test -cover ./...`）

| 包路径 | 迭代 2 覆盖率 | 迭代 3 覆盖率 | 说明 |
| :--- | :--- | :--- | :--- |
| `adapters/sevendtd` | `65.8%` | `65.8%` | 持平（缓存） |
| `cmd/realmdeck` | `63.4%` | `62.9%` | 接入 `web.DistFS()` |
| `internal/auth` | `84.8%` | `84.8%` | 修复 20ms TTL 在慢速 CI VM 上的抖动 |
| `internal/backup` | `70.2%` | `70.2%` | 持平（缓存） |
| `internal/config` | `67.7%` | `67.7%` | 持平（缓存） |
| `internal/db` | `64.8%` | `64.8%` | 持平（缓存） |
| `internal/guard` | `87.5%` | `87.5%` | 持平（缓存） |
| `internal/ports` | `76.9%` | `76.9%` | 持平（缓存） |
| `internal/server` | `53.3%` | `50.2%` | 新增空间/世界变更 409/快照/回滚/SPA 回退测试 |
| `internal/space` | — | `77.4%` | 新增（跨平台磁盘余量 + 低空间拒启） |

## 三、量化规模与单二进制产物体积

| 指标 | 迭代 2 | 迭代 3 | 变化 |
| :--- | :--- | :--- | :--- |
| Go 文件 / 行数 / 字节 | `24` / `3,119` / `91,132` B | `31` / `3,696` / `109,042` B | `+7` / `+577` / `+17,910` B |
| Windows 单文件（含前端） | `17,655,296` B | `18,186,752` B | `+531,456` B（+3.0%） |
| Linux 单文件（含前端） | `17,569,291` B | `18,073,503` B | `+504,212` B（+2.9%） |

## 四、Ubuntu 24.04 实机单二进制内嵌 UI 冒烟验证

在远端 Ubuntu 24.04 WSL2（非 root 账号 `lxh`）启动 `realmdeck-linux-amd64 serve --listen 127.0.0.1:18089`：
- `GET /api/health` → `{"bind":"127.0.0.1:18089","status":"ok","version":"0.3.0-m1a"}`
- `GET /` → 返回内嵌 `index.html`（含 `<title>RealmDeck · 多游戏开服控制台</title>`）
- `GET /api/space`（未登录）→ `401`
- 测毕已清理 `/tmp` 与远端暂存目录并执行 `wsl --shutdown`。
