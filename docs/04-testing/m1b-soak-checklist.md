# M1b 收口长跑与剩余外部验收入口清单

> 以下 3 项受**日历时间 / 可选第三方 DLL / 非交互 SSH 令牌**限制，无法在单次会话中自动完成；按本清单执行完毕即可宣布 M1b 正式结项。

## 一、连续 3 天无人干预长跑验证

1. 在测试机交互会话启动（勿用公开公网映射管理端口）：
   ```powershell
   .\deploy\windows\start-realmdeck.ps1 -DataDir D:\RealmDeckData -Listen 127.0.0.1:18080
   ```
   > 备注：7dtd 3.4 在无交互 SSH 令牌下会因 DPAPI 不可用报 EOS `NoLoginTicket`；请在**桌面交互会话**启动，或在非跨平台隔离服中清空 `platform.cfg` 的 `crossplatform=`。
2. 第 4 天只读核对 5 项准出标准：
   - 事件表无非预期 `crash_loop_stopped` / `instance_crashed`；
   - `backups/<id>/` 每 6 小时生成 `scheduled_6h` 快照且按 `keep_count` 自动清理；
   - `output_log_dedi.txt` 中 `Error sending to console server:` 计数 = **`0`**；
   - `realmdeck.exe check-region <RegionDir>` 输出 `bad=0`；
   - 内存 RSS 受阈值守护控制（有人在线阻断并写入事件，无人在线优雅重启）。

## 二、可选 ServerKit 背包联调（仅当需要在线/离线查看背包时）

当前测试机已装 `0_TFP_Harmony`，但**未安装 `ServerKit`**。如需启用：
1. 安装与服务端版本匹配的 `ServerKit` 至实例 `mods/`（启动前自动同步至 `server/Mods/`）；
2. 在实例 `instance.yaml` 配置 `serverkit_url: "http://127.0.0.1:<port>"`；
3. 访问玩家管理页验证 `inventory_available: true` 且 `背包` 按钮正常显示并可读出数据。

## 三、Ubuntu 24.04 WSL2 `0.4.0-m1b` 本机交互复验

在测试机**桌面交互终端**执行（非交互 SSH 下 `wsl.exe` 拒绝访问；GitHub Actions `ubuntu-latest` CI 已全绿）：
```powershell
wsl -d Ubuntu-24.04 -u lxh -- bash -c "mkdir -p /tmp/rd && cp /path/to/realmdeck-linux-amd64 /tmp/rd/realmdeck && chmod +x /tmp/rd/realmdeck && /tmp/rd/realmdeck --data-dir /tmp/rd/data status && rm -rf /tmp/rd"
wsl --shutdown
```
