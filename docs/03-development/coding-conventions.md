# 开发规范与安全红线

## 一、Go 代码规范

- 目标版本：`go 1.26`（因 `modernc.org/sqlite v1.64.0` 要求；本机 `go1.27.5` 与 CI 保持一致），保持零 CGO（`CGO_ENABLED=0` 可交叉编译 Windows / Linux）。
- 依赖克制：仅引入必要依赖（`gopkg.in/yaml.v3`、`modernc.org/sqlite`、`golang.org/x/crypto`），能用标准库解决的不引第三方包。
- 错误处理：所有 I/O、数据库、协议调用必须返回带上下文的错误（`fmt.Errorf("...: %w", err)`），禁止静默吞错。
- 文件与路径：统一使用 `filepath.Join` / `filepath.Clean`，禁止硬编码 `\` 或 `/` 分隔符；归档解压必须校验路径不越界。
- 安全写入：关键配置（`instance.yaml`）采用写临时文件 + rename 原子替换；损坏文件修改前必须保留备份（`.broken.bak`）。
- 注释原则：只写代码本身无法表达的“为什么”（如业务规则、协议坑），不写复述代码逻辑的废话。

## 二、测试与验证规范

- 每个非平凡模块必须附带 `*_test.go`，使用 `t.TempDir()`，不依赖外部网络或真实线上存档。
- 提交前必须通过：
  1. `go vet ./...`
  2. `go test -cover ./...`
  3. Windows（`GOOS=windows GOARCH=amd64`）与 Linux（`GOOS=linux GOARCH=amd64`）双端 `go build`
- 每次迭代更新 [status-report.md](../00-pm/status-report.md)，记录文件数、代码行数、测试覆盖率与双端产物体积前后对比。

## 三、Git 与文档同步规范

- Commit message 采用 Conventional Commits（`docs:` / `feat:` / `fix:` / `test:` / `ci:` / `chore:`），每阶段/模块独立提交，不把文档与无关代码混塞一团。
- **文档与代码同步**：改 schema、CLI 参数、错误码或行为策略时，同一提交或紧邻提交必须更新 `docs/02-design/` 与 `docs/01-requirements/`。
- **提交身份**：`白知还 <227083807+cheartl-Lxh@users.noreply.github.com>`（公开仓库禁止暴露个人邮箱）。

## 四、脱敏与安全红线

- 禁止提交：密码、SSH 私钥、Token、Tailscale/内网 IP、SteamID、真实玩家存档（`.7rg` / `.ttp` / `main.ttw`）与未脱敏服务端日志。
- 实机样本一律置于 `testdata/local/`（已在 `.gitignore` 中忽略）。
- 远程操作生产/游戏机时严禁硬编码凭据，禁止在日志或响应中打印明文口令。
