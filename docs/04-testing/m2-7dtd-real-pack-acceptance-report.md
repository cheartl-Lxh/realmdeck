# M2 向导增强与七日杀 3.4 大整合包实机验收报告

- **日期**：2026-12-20
- **基线与收口**：`7ccd5fd`（7dtd 地图扫描 / `serverconfig.xml` 扩展 / 整合包解包）→ 远端实机修复与收口（版本 `0.5.0-m2`）
- **阶段结论**：**`laptop-s0o2ok3i` 隔离目录全链路实测通过（全程零触碰线上 `D:\FWQ\7days\server26` `PID 13528` 与真实存档）**；实测捕获并修复 6 项真实世界兼容性与首启缺陷，双端单文件构建与全量 `16` 个 Go 测试包全绿，临时隔离目录已清理恢复。

## 一、远端测试机免密 SSH 核验

- **目标主机**：`laptop-s0o2ok3i`（Tailscale 内网直连）。
- **公钥与权限**：核验 `C:\ProgramData\ssh\administrators_authorized_keys` 已写入本机公钥 `id_ed25519_hermes.pub`（`hermes-agent@28075`），ACL 为 `NT AUTHORITY\SYSTEM:(F)` 与 `BUILTIN\Administrators:(F)`。
- **免密验证**：`ssh -o BatchMode=yes -i ~/.ssh/id_ed25519_hermes` 一次握手成功返回 `ok`，全过程未将任何口令写入文件或仓库。

## 二、隔离目录代理环境下 SteamCMD 下载七日杀 3.4 实测

- **隔离目录与代理**：`D:\realmdeck-iso-m2`（`127.0.0.1:18090`），配置 `HTTP_PROXY=http://127.0.0.1:7890`、`HTTPS_PROXY=http://127.0.0.1:7890`；自动分配 `TCP 26905 / UDP 26905-26908 / Telnet 8082`，完全避让线上 `PID 13528`（`26900`/`8081`）。
- **发现并修复首启缺陷**：
  - 现象：首次拉起全新的 `steamcmd.exe` 执行 `+app_update 294420 validate +quit` 时，因 `appinfo` 尚未初始化触发 `exit status 7`（`Failed installing AppID 294420 (Missing configuration)`）。
  - 修复：在 `adapters/sevendtd/steamcmd.go`（`SteamCMDInstallArgs`）与 `adapters/sevendtd/install.go`（`buildSteamCMDArgs`）中为 `app_update` 前置 `+app_info_update 1`。
- **实测结果**：
  - RealmDeck 通过代理自动拉取 `steamcmd.zip`（`774,825` B），SteamCMD 完成 `43,472 KB` 自更新（`win32 → win64`）并认证 `AppID 294420` / `Depot 294421`（`TargetBuildID 27247313`、`BytesToDownload 13,995,505,888`、`BytesToStage 17,192,376,389`）；
  - 通过 `127.0.0.1:7890` 建立 10 条 HTTP/2 下载连接，稳定速率 **`35.4–44.8 Mbps`**（已实测拉取 `1.07 GB` / `6.26%`），并在更新后的 `realmdeck.exe` 上验证 `POST /api/instances/iso-7dtd-m2/install`（`source: "auto"`）10 秒内即创建 `state_294420_294421.patch` 进入正常下载。
  - 为避免重复耗时约 45 分钟等待 16 GB 全量拉取，后续启服环节由已停服的 `D:\FWQ\7days\server3.4` 只读复制干净原版核心文件（`17,633` 文件 / `16.712 GiB` / `51s`，排除 `Mods/`、`serverconfig.xml`、`logs/`、`*.pdb`）至隔离目录完成。

## 三、真实 8.77 GiB 整合包（`D:\Downloads\mod.zip`）上传、扫描、配置与启服验证

`D:\Downloads\mod.zip` 实测体量为 **压缩 `9,420,889,957` B（`8.77 GiB`） / 解压 `14,549,084,358` B（`13.55 GiB`） / `24,995` 条目 / `69` 个模组目录**，实测直接暴露并解决了 5 项真实兼容性问题：

1. **流式上传与配额放宽**：`internal/mods/mods.go` 将默认配额提升至压缩 `16 GiB` / 解压 `32 GiB` / 单文件 `2 GiB` / `100,000` 条目；`internal/server/server_m1b.go` 将 `handleUploadMod` 由 `ParseMultipartForm` 改为 `r.MultipartReader()` 流式直写，消除 8.77 GiB 二次落盘开销；
2. **Zip64 `totalDisks=0` 兼容**：实测该整合包由第三方压缩工具生成，Zip64 Locator 末 4 字节为 `0`（非标准 `1`），导致 Go 标准库 `archive/zip.OpenReader` 误报 `zip: not a valid zip file`；新增 `openZipPossiblyZeroDisk64` 仅在内存只读视图中补全 `1` 后交由标准库解析；
3. **GBK（CP936）压缩包条目解码与目录名放行**：整合包未置位 UTF-8 标志（`NonUTF8=true`），接入 `golang.org/x/text/encoding/simplifiedchinese.GBK` 自动转码 UTF-8，并调整 `ValidateFolderName` 支持 `.Whitelist`、`【Alt+H】一键快速收获作物`、`0_塔科夫前置-CustomMuzzleFlash（定制枪口闪光v1.1.4）` 等常见中文标点目录，同时保留路径穿越、绝对路径与 Windows 非法字符拦截；
4. **7dtd 3.4 真实扩展名与高压缩比预制件适配**：`adapters/sevendtd/spec.go` 补充 `.tts`、`.nim`、`.ins`、`.mesh`、`.bin`、`.raw`、`.ttw`、`.webm`、`.webp`；针对空心预制件 `.tts` 实测压缩比达 `335.7x` 的情况，将 `DefaultMaxCompressionRatio` 调至 `500`（仍可稳定拦截 `1025x` 压缩炸弹）；
5. **非白名单附属文件安全跳过选项（`?skip_disallowed=true`）**：默认严格模式保持不变（`BadMod/run.exe` 仍拦截返回 `400`）；针对第三方整合包内残留的作者源码/构建缓存/备份文件（`.cs`、`.csproj`、`.pdb`、`.bak*`、`editbin.exe`、`refl.exe` 等），支持显式开启 `skip_disallowed=true`（前端 `InstanceOps.vue` 提供复选框），**绝不解包非白名单文件**并在模组 warnings 中汇总跳过数量（本次跳过 `833` 项非白名单附属文件）。

### 全链路实测结果

| 验证项 | 结果 | 实测关键证据 |
| :--- | :--- | :--- |
| 整合包 HTTP 流式上传安装 | ✅ `HTTP 201` | `147.7s` 完成上传、SHA-256 校验（`bd894373...`）与解包，成功识别全部 **`69`** 个模组目录（含 `0_TFP_Harmony`、`2_TM_Worlds`、`超越存储3 V3.4.0`、`ZZZZZZZ_FPS界面UI` 等，无 `ModInfo.xml` 目录安全保留） |
| 地图自动扫描 | ✅ 通过 | `GET /settings` 返回 `11` 个可选地图：`7` 个内置地图（`Empty`/`Navezgane`/`Playtesting`/`Pregen06k01-08k02`）+ `3` 个模组地图（`天空之城6K/8K/10K (模组: 2_TM_Worlds)`）+ `RWG` |
| `serverconfig.xml` 与 RWG 配置 | ✅ 通过 | 成功落盘 `天空之城6K` 与 15+ 完整 `serverconfig.xml` 参数（`EACEnabled=false`、`ServerPort=26905`、`TelnetPort=8082`、`UserDataFolder`）；切换 `RWG` 触发 `409` 防误切拦截，确认后正确写入 `GameWorld=RWG`、`WorldGenSize=8192`、`WorldGenSeed=RealmDeckSeed` |
| 真实 69 模组启服与日志哨兵 | ✅ 通过 | 启服前自动同步 `mods_synced synced=69 removed=0`；`91.2s` 达到 `StartGame done`（RSS `2,575 MB`），日志确认 `LoadedMod=68`、`InitCode=45`、`ConsoleErrors=0`、`harmony_installed=true`，捕获白名单补丁生效日志 |
| 物品目录、Telnet、热备与停服 | ✅ 通过 | `items/refresh` 解析原版 + 69 模组共 **`2,269`** 项物品；Telnet `lpi` 返回 `online_error=""`；`manual_hot` 热备快照成功；`POST /stop` 优雅停服 **`forced=false`** |
| 环境清理与线上服核验 | ✅ 通过 | 停止隔离进程并删除 `D:\realmdeck-iso-m2`，`D:` 恢复 **`54.35 GB`** 可用；线上 `D:\FWQ\7days\server26`（`PID 13528`）全程存活未受影响 |

## 四、本地回归测试与双端构建

- **前端构建**：`cd web && pnpm build`（`vue-tsc --noEmit && vite build`）`694ms` 通过（gzip `48.17 kB`）。
- **静态检查与单元测试**：`go vet ./...` 0 告警；`go test -cover ./...` 全绿（16 个测试包全通过，新增 GBK/Zip64 `totalDisks=0`/`SkipDisallowed` 与 `+app_info_update 1` 单测；`internal/mods 76.4%`、`internal/server 62.0%`、`adapters/sevendtd 53.5%`）。
- **双端单文件产物（`-tags embed_ui`）**：
  - `bin/realmdeck-windows-amd64.exe`：`20,275,712` B
  - `bin/realmdeck-linux-amd64`：`20,151,279` B
