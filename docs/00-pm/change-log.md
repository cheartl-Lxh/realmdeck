# 变更与决策记录（Change Log / ADR）

| 日期 | 版本/编号 | 类型 | 变更摘要 | 原因与影响 |
| :--- | :--- | :--- | :--- | :--- |
| 2026-12-18 | V1.4 → V1.5 | 设计基线 | 修复 7dtd 控制通道（Telnet/`saveworld`）、端口（UDP `26900–26903`）、XPath+散图、默认 `127.0.0.1`、目录结构（`saves/`/`runtimes/`/`mods_disabled/`/UTC 时间戳）、`state.db` 只读索引+`job` 表、技术栈定型（Go+Vue3+纯 Go SQLite）、拆分 M1a/M1b | 消除方案自相矛盾与跨平台/7dtd 落地大坑；原 V1.5 已归档至 `docs/06-archive/design-v1.5.md` |
| 2026-12-18 | V1.5 → V1.6 | 设计基线 | 吸收 `session-20261207` 实盘复盘与模组白名单笔记：① 固化 `.7rg` 字节级校验规则（`37 72 67 01`、4096 偏移索引表、`ttc\x00` 记录头）；② **严禁因 `FELLTHROUGHWORLD` 自动删区域**，仅人工确认/白名单；③ 新增日志哨兵（5s 扫 `Sector offset < 3` 共享读拍预警快照）+ `error_backup_*` 隔离；④ Telnet 强制按需短连接防关服日志死循环；⑤ 默认备份改为每 6 小时并覆盖 `Saves/` 下全部世界 + 同盘风险提示 + 杀毒白名单提示；⑥ 增日志健康检查（`Failed initializing ModAPI`、`Mod with same name`、白名单拦截、`createWorld() done` / `StartGame done`）且不误删无 `ModInfo.xml` 配置覆盖目录 | 所有关键修复均有真实线上故障证据支撑 |
| 2026-12-18 | ADR-001 | 架构决策 | Go 1.23+ 单可执行文件 + `embed.FS` Vue 3/TS/Vite + `modernc.org/sqlite`（WAL）+ Go 内建适配器接口与声明式 YAML | 零 CGO 交叉编译 Win/Linux，干净主机零外部脚本运行时依赖 |
| 2026-12-18 | ADR-002 | 环境决策 | 本机 Go 缓存迁至 `D:\apps\go`；Linux 验收环境部署在远端 `D:\WSL\Ubuntu-24.04`（WSL 3.0.5，3GB/2 核，`systemd=true`），并按最小权限创建普通运维账号 `lxh`（默认登录、`sudo`、未设弱密码）与无登录服务账号 `realmdeck` | 规避本机 `C:` 盘低空间与远端 16GB 内存争用，符合生产最小权限规范 |
| 2026-12-18 | ADR-003 | 流程决策 | 建立 `docs/00-pm/` 至 `docs/06-archive/` 分类目录，严格执行阶段文档门禁与量化度量记录 | 响应项目管理规范要求，保证文档与代码同步演进 |
| 2026-12-18 | M1b（`0.4.0-m1b`） | 功能与契约 | ① 接入运行时监管（`runner` + `LogWatcher` 共享读预警快照 + 短连接 Telnet + `guard` RSS 评估 + 6h 定时快照 + 崩溃防死循环）；② `instance.yaml` 增加可选 `serverkit_url`；③ 交付指令模板、模组安全校验/`mods_disabled/`/清单导出、物品目录（XPath+散图）、玩家管理与可选 ServerKit HTTP API 及内嵌前端 | 完成 M1b 核心交付并经隔离 Mock 服务端与浏览器点测验证（详见 `m1b-acceptance-report.md`） |
| 2026-12-18 | M1b 加固 | 缺陷修复 | 远端测试机真实 7dtd `3.4` 隔离实测抓出并修复 4 项真实缺陷：① 支持 `Localization.csv`（兼容 `.txt`）；② 模组白名单补充 `.csv`；③ `DefaultTCPProbe` 改 `Dial`+通配+回环三重探测并移除 `server.New` 覆盖；④ `defaultUDPProbe` 显式探测 `udp4` 避开 Windows 双栈漏判 | 实测 TC-11/09/05/03/06 与崩溃防死循环全部通过，`Error sending to console server:` = `0` |
| 2026-12-18 | M1b 收口 | 缺陷修复与清理 | 新增 `mods.SyncToServerDir` 在 `preStartCheck` 将 `mods/` 同步至 `server/Mods/` 并清理 `mods_disabled/` 对应目录（保留第三方未纳管目录与无 `ModInfo.xml` 配置目录）；完成双端临时隔离目录清理 | 真实 7dtd 3.4 日志验证 `[MODS]` 已从 `server/Mods/` 识别 `RealCsvMod`；远端 `D:` 恢复 `63.55 GB` 可用 |
