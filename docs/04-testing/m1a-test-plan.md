# M1a 测试计划与验收用例追踪

> 与 [requirements-baseline.md](../01-requirements/requirements-baseline.md) 双向对应；每完成一组测试后在 `docs/04-testing/` 归档测试报告与实测日志摘要。

## 一、单元测试（自动化，迭代 1 必过）

| 用例编号 | 模块 | 验证要点 | 目标状态 |
| :--- | :--- | :--- | :--- |
| UT-CFG | `internal/config` | 合法 `instance.yaml` 往返读写、非法 `id`（含 `../`/中文/空格）拒绝、`GameWorld`/`GameName` 变更检测、UTC 无冒号时间戳、原子写无残留 `.tmp` | ✅ 已通过（67.7%） |
| UT-DB | `internal/db` | WAL 模式启用、8 表幂等迁移、YAML→DB 只读索引同步、`job` 异常中断启动恢复、`audit_log` 写入与时间倒序查询 | ✅ 已通过（75.3%） |
| UT-7RG | `adapters/sevendtd/region.go` | 合法 `.7rg` 通过；坏魔数检出；坏扇区索引（`<3`/越界/缺 `ttc\x00`）检出；优先从合规 `.early.bak` 还原（拒绝体积 <90% 或含坏指针快照）；无可用快照退回 L1 修头且保留 `.broken.bak`；`error_backup_*` 隔离 | ✅ 已通过（66.4% 包均值） |
| UT-LOG | `adapters/sevendtd/logwatch.go` | 增量读偏移推进；`Sector offset < 3` / `Incorrect region file header` 触发快照回调且同区域 60s 去重；`FELLTHROUGHWORLD` 仅生成报告不触发删除；`Failed initializing ModAPI` / `Mod with same name` / `createWorld() done` / `StartGame done` 解析 | ✅ 已通过（66.4% 包均值） |
| UT-TEL | `adapters/sevendtd/telnet.go` | 本地 Mock TCP 服务端：无密码/有密码鉴权、发 `saveworld` / `lpi` / `shutdown`、回执读取、**指令完成即断开连接** | ✅ 已通过（66.4% 包均值） |
| UT-CLI | `cmd/realmdeck` | 默认拒绝非 loopback 监听（未传 `--allow-lan`）；`init-admin` bcrypt 哈希落库不存明文；`check-region` 默认只读 | ✅ 已通过（44.1%） |

## 二、集成与系统验收用例（M1a/M1b 收口必测）

| 编号 | 场景 | 通过标准 | 阶段 |
| :--- | :--- | :--- | :--- |
| TC-01 | 人为破坏 `.7rg` 文件头（按真实样本特征造坏） | 启动前检出、有预警快照则整份还原否则 L1 修头，隔离 `error_backup_*`，回滚成功；**不自动删除 `.7rg`** | M1a |
| TC-02 | 存档不在默认目录（改 `GameName` 或大型模组如 UndeadLegacy） | 快照与体检仍命中实际目录；改名弹出强提示 | M1a |
| TC-03 | 运行中触发热备快照 | 短连接 Telnet `saveworld` → 确认落盘 → 断开 → 打包，还原可进服且无 `Error sending to console server:` 刷屏 | M1a |
| TC-04 | 在线人数查询失败 | 自动重启不执行，弹窗/事件提示人工确认 | M1a |
| TC-05 | 装带 XPath 补丁与新物品模组刷新目录 | 中文名搜到并可刷出 | M1b |
| TC-06 | 执行指令模板 / 高危操作 | `audit_log` 可查操作人、动作、对象、参数摘要与结果 | M1a/M1b |
| TC-07 | 玩家页在线列表与踢出，装 ServerKit 后查看背包 | 能力块正确驱动按钮显隐与功能 | M1b |
| TC-08 | 崩溃自动拉起 + 内存阈值重启 | 崩溃自动拉起；内存超阈值时有人在线阻断、无人在线执行 | M1a |
| TC-09 | 模组上传安全校验 | 拦截 `../` 路径穿越、压缩炸弹与非白名单扩展名 | M1b |
| TC-10 | 低磁盘空间启动保护 | 低于阈值拒绝启动并提示可清理项 | M1a |
| TC-11 | 双开七日杀实例端口分配 | 自动分配不冲突游戏端口与 Telnet 端口 | M1a |
| TC-12 | 无桌面 Linux（Ubuntu 24.04 WSL2）首次启动 | 默认仅监听 `127.0.0.1`，普通运维账号/CLI 完成初始化，`systemd` 托管运行 | M1a |
