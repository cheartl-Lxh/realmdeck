# RealmDeck 项目管理计划与阶段文档矩阵

| 属性 | 内容 |
| :--- | :--- |
| 项目名称 | RealmDeck（多游戏开服器） |
| 仓库地址 | `https://github.com/cheartl-Lxh/realmdeck`（Public） |
| 当前阶段 | M1a 完成 · M1b 功能与实机联调完成（待 3 天无人干预长跑准出） |
| 负责人 | 白知还 |
| 方法论 | 五大过程组（启动→规划→执行→监控/验证→收尾）+「审计 → 诊断 → 修复 → 文档 → 提交」闭环 |
| 更新日期 | 2026-12-18 |

## 一、项目章程（摘要）

- **目标**：交付单可执行文件 + 内嵌本地 Web UI 的跨平台（Windows / Linux）多游戏服务端管理工具，把存档体检回滚、内存阈值守护、后台托管、模组校验与指令模板固化为可重复使用的工具。
- **范围边界**：做本机多实例托管与适配器驱动的多游戏接入；不做内网穿透、多租户 SaaS、云端备份、游戏客户端与模组社区。
- **成功判据**：M1a/M1b 在 Windows 10/11 与 Ubuntu 24.04 LTS（systemd）验证通过，连续运行 3 天无人工干预；M2 新增泰拉瑞亚 TShock 适配器不改核心代码。

## 二、阶段与必交文档分类矩阵

严格按阶段归档在 `docs/` 下对应目录；**代码变更必须同步更新同阶段及受影响文档**，不得滞后。

| 过程组 / 阶段 | 分类目录 | 必交文档 | 准出条件（门禁） | 当前状态 |
| :--- | :--- | :--- | :--- | :--- |
| 项目管理与监控（贯穿全程） | `docs/00-pm/` | `project-management-plan.md`、`risk-register.md`、`change-log.md`、`status-report.md` | 每次里程碑/迭代更新量化指标与风险状态 | 已建立 |
| 1. 启动与需求 | `docs/01-requirements/` | `requirements-baseline.md`（范围基线 + WBS + RTM） | 范围与边界锁定，验收编号唯一 | 已建立 |
| 2. 规划与设计 | `docs/02-design/` | `design-v1.6.md`、`architecture-and-schema.md` | 契约、数据结构、安全与防双写规则定稿 | 已建立 |
| 3. 执行与开发 | `docs/03-development/` | `coding-conventions.md`、模块/适配器开发说明 | 代码通过编译、单测及 Win/Linux 交叉构建 | 进行中 |
| 4. 验证与测试 | `docs/04-testing/` | `m1a-test-plan.md`；每阶段结束产出 `m1a-test-report.md` 等 | 必测用例 100% 留证（命令输出/覆盖率） | 计划已建 |
| 5. 部署与运维 | `docs/05-deployment/` | `ubuntu-wsl-env-setup.md`；后续补安装/回滚/运维手册 | 最小权限、端口与备份策略经实机核对 | 环境文档已建 |
| 6. 收尾与归档 | `docs/06-archive/` | 旧版方案（如 `design-v1.5.md`）与结项复盘 | 旧基线只读留痕，经验回流风险册与规范 | 已归档 V1.5 |

## 三、变更与配置管理规则

- **分支策略**：`main` 保持可构建、测试全绿；较大特性可走短生命周期分支后合并。
- **提交规范**：Conventional Commits（`docs:` / `feat:` / `fix:` / `test:` / `ci:` / `chore:`），提交身份固定为 `白知还 <227083807+cheartl-Lxh@users.noreply.github.com>`。
- **文档基线升级**：方案发生结构性变更时，将旧版 `git mv` 入 `docs/06-archive/`，新版递增版本号并在 `docs/00-pm/change-log.md` 记录原因与影响范围。
- **配置与敏感信息红线**：绝不提交密码、Token、Tailscale/内网私网地址、SteamID、真实玩家存档与原始日志；本地测试样本一律放入 `.gitignore` 忽略的 `testdata/local/`。

## 四、量化度量要求

每次阶段/迭代收口均在 `docs/00-pm/status-report.md` 记录前后对比：
- 代码规模（文件数 / 行数 / 字节数）；
- 测试覆盖率（`go test -cover ./...` 百分比）；
- 构建产物大小（Windows `.exe` 与 Linux ELF 字节数）；
- 文档与需求/用例追踪覆盖率（RTM）。

## 五、干系人与职责

| 角色 | 人员 | 职责 |
| :--- | :--- | :--- |
| 项目发起人 / 验收人 | 白知还 | 范围拍板、环境授权、实机游戏验证 |
| 开发与文档执行 | AI 协作代理（Antigravity） | 按阶段产出代码、测试、文档并留痕验证 |
| 玩家反馈源 | 固定联机小圈子 | 实机验证建筑/地形/模组兼容性 |
