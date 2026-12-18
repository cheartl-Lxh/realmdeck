# M1b 联调与功能验收报告

- **日期**：2026-12-18
- **版本**：`0.4.0-m1b`
- **阶段结论**：**M1b 核心功能、运行时闭环（`runner + logwatch + telnet + 6h 定时快照`）、隔离目录模拟服务端浏览器全流程点测均已完成并全绿**；真实 SteamCMD `294420` 完整下载（约 18 GB）与连续 3 天无人干预长跑验证仍待用户按需在目标主机执行，如实标注不虚报。

## 一、新增与强化模块（`go vet ./... && go test -cover ./...`）

| 包路径 | 覆盖率 | 本轮交付 |
| :--- | :--- | :--- |
| `internal/commands` | **`96.9%`** | 指令模板参数提取与安全渲染（拦截 `\r`/`\n`/`\x00`/`"` 与未加引号参数空格/`;` 注入） |
| `internal/players` | **`82.2%`** | `ServerKit` + `0_TFP_Harmony` 能力探测、可选 HTTP 背包客户端（缺失时安全降级） |
| `internal/mods` | **`77.7%`** | 模组 `.zip` 上传安全校验（路径穿越/绝对路径/符号链接/压缩比与解压总量炸弹/扩展名白名单）、`mods/` ⇄ `mods_disabled/` 启停切换、保留无 `ModInfo.xml` 配置覆盖目录（如 `ULAutostop`）、同名冲突告警、客户端清单与哈希导出 |
| `adapters/sevendtd` | **`75.8%`** | 新增 `items.go`（XPath `<append>/<set>/<remove>` + `Extends` 继承 + `Localization.txt` 中文优先 + 散图优先/图集回退）；扩展 `players.go` 结构化 `ParseOnlinePlayers`（隐藏客户端 IP） |
| `internal/db` | **`71.2%`** | 补齐 `event`、`snapshot`、`item_catalog` 表读写与中文检索接口 |
| `internal/server` | **`55.4%`** | `runtime.go` + 跨平台 `mem_{windows,unix}.go`（串联 `runner`、`LogWatcher` 共享读 `.early.bak`、启服前 `.7rg` 修复/隔离、短连接 Telnet `saveworld`/`lpi`/`shutdown`、`guard` 阈值与崩溃防死循环、`6h` 定时快照）、`server_m1b.go`（指令/模组/物品/玩家与 ServerKit API） |
| 其余包 | 全绿 | `guard 87.5%` / `auth 84.8%` / `runner 81.8%` / `space 77.4%` / `ports 76.9%` / `backup 70.2%` / `config 67.2%` / `cmd 57.8%` |

## 二、隔离目录联调与浏览器人工点测（`127.0.0.1:18089`）

在 `.gitignore` 忽略的 `testdata/local/iso-m1b/` 中运行正式编译单文件 `realmdeck-windows-amd64.exe`（`-tags embed_ui`）+ 独立 Mock `7DaysToDieServer.exe`（读 `serverconfig.xml` Telnet 端口、写 `output_log_dedi.txt`、响应 `saveworld`/`lpi`/`shutdown`），经自动化集成测试与浏览器人工点击验证：

| 流程 | 结果 | 关键证据 |
| :--- | :--- | :--- |
| 登录与鉴权 | ✅ 通过 | 未登录 `/api/auth/me` 返回 401；登录后正常进入 `M1b` 控制台 |
| 建实例与自动端口 | ✅ 通过 | 创建 `iso-7dtd`，自动分配 `TCP 26900 / UDP 26900-26903 / Telnet 8081` |
| 世界名变更保护（TC-02） | ✅ 通过 | 修改 `GameName` 返回 409 并弹出确认拦截，取消后保持原存档绑定 |
| 进程托管 + 日志哨兵 + `.7rg` 防护（TC-01/08） | ✅ 通过 | 启动后 `starting` → `running`（RSS `6 MB`）；`LogWatcher` 捕获 `game_ready`、`sector_offset_low`、`fell_through_world`（仅报告未删区域）、`mod_api_failed`；生成 `early/iso-7dtd/r.0.0.7rg.early.bak` 与 `quarantine/iso-7dtd/*.broken.bak` |
| 热备快照、回滚与 6h 定时调度（TC-03） | ✅ 通过 | 运行中手动快照触发 `manual_hot`；回滚自动生成 `prerollback_*`；单测推进假时钟 6h 触发 `scheduled_snapshot` |
| 指令模板（TC-06） | ✅ 通过 | 二次确认弹窗后执行 `say "联调测试公告"`，回显 `OK: say "联调测试公告"` 并写入审计日志 |
| 模组管理与安全校验（TC-09） | ✅ 通过 | 保留无 `ModInfo.xml` 的 `ULAutostop` 并标记提示；`mods/` ⇄ `mods_disabled/` 往返切换成功；导出清单含 `manifest_hash`；单测与 API 测试拦截 `../`/绝对路径/符号链接/非白名单扩展名/压缩炸弹 |
| 物品目录 XPath + 散图（TC-05） | ✅ 通过 | 刷新重建 2 项物品；搜索 `光剑` 命中 `modLightSaber`（来源 `DemoSword`）且散图 `saber.png` 返回 HTTP 200 |
| 玩家管理与可选 ServerKit（TC-07） | ✅ 通过 | Telnet `lpi` 解析在线玩家 `Alice`（`id=171`）；未装 ServerKit 时显示说明并隐藏 `背包` 按钮；单测/API 测试覆盖安装 `ServerKit` + `0_TFP_Harmony` 后读取背包 |
| 空间、事件与优雅停服 | ✅ 通过 | 空间分类卡片、事件记录、审计日志完整；停服 `forced=false`、`graceful=true` |
| JS 控制台错误 | ✅ `0` 错误 | 除登录前预期 401 与改世界名预期 409 外无异常 |

**点测发现并已修复且复测通过的 UI/UX 项**（`1280×900` 二次截图验收 4/4 PASS、0 JS 错误）：
1. 实例端口列改紧凑格式显示（`TCP 26900 · UDP 26900-26903 · Telnet 8081`），按钮与状态胶囊加 `white-space: nowrap` 避免竖排换行；
2. 模组表过滤重复的英文 `missing ModInfo.xml` 提示（保留中文胶囊）；
3. 表格首列时间戳/ID 防折行；
4. 改世界名 409 确认由 `window.confirm()` 改为 `worldDialog` 内联确认提示。

## 三、量化前后对比（迭代 4 / M1a → M1b）

| 指标 | M1a（迭代 4） | M1b | 变化 |
| :--- | :--- | :--- | :--- |
| Go 文件 / 行数 / 字节 | `37` / `4,067` / `118,732` B | **`50` / `7,629` / `228,412` B** | `+13` / `+3,562` / `+109,680` B |
| 全绿测试包数 | `11` | **`14`** | `+3`（`commands`/`mods`/`players`） |
| 前端产物（gzip） | `34.47 kB` | **`41.07 kB`**（HTML 0.33 + CSS 1.96 + JS 38.78 kB） | `+6.60 kB`（构建 `599ms`） |
| Win / Linux 单文件（含前端） | `18,186,752` / `18,073,709` B | **`19,687,424` / `19,540,279` B** | `+1.43 MB` / `+1.40 MB` |

## 四、未执行与后续待办

- **未自动执行真实 SteamCMD `294420` 完整服务端拉取**（需约 18 GB 磁盘空间且易受网络波动影响；本轮使用独立目录 Mock `7DaysToDieServer.exe` 完成全链路联调）。
- **已复测闭环**：4 项 UI/UX 样式与内联弹窗修补已通过二次浏览器截图复测（4/4 PASS、0 JS 错误）。
- **待目标主机验证**：在另一台电脑（`LAPTOP-S0O2OK3I`）开启 SSH 后，拉取真实 SteamCMD `294420` 测试服并开展连续 3 天无人工干预稳定性观察。
