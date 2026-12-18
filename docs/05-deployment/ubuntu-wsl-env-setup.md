# Ubuntu 24.04（WSL 2）验收环境配置记录

> 本文件记录 RealmDeck Linux + `systemd` 验收环境的标准化配置；按脱敏红线不包含任何真实密码、内网/Tailscale IP 或个人邮箱。

## 一、环境规格

| 项 | 配置 |
| :--- | :--- |
| 发行版 | Ubuntu 24.04.5 LTS（WSL 2，`WSL 3.0.5.0`，内核 `6.18.58.1-1`） |
| 安装路径 | `<宿主机数据盘>:\WSL\Ubuntu-24.04`（规避系统盘空间压力） |
| 资源上限（`.wslconfig`） | `memory=3GB`、`processors=2`、`swap=1GB` |
| 初始化系统 | `systemd`（`PID 1 = systemd`，`systemctl is-system-running = running`） |
| 空闲策略 | 用完执行 `wsl --shutdown`，避免与宿主机游戏服务端争用内存 |

## 二、最小权限账号设计

遵循生产 Linux 最小权限原则：**禁止日常直接以 `root` 运维或跑业务服务**。

| 账号 | UID/GID | 组与 Shell | 用途与安全策略 |
| :--- | :--- | :--- | :--- |
| `lxh` | `1000` | `lxh`, `sudo`, `realmdeck`；`/bin/bash` | **WSL 默认登录运维账号**。初始化时锁定密码（无硬编码弱口令），首次交互使用前由管理员设置强口令 |
| `realmdeck` | `999`（system） | `realmdeck`；`/usr/sbin/nologin` | **后台守护服务专用账号**，无家目录、禁止交互登录，仅拥有运行与日志目录写权限 |

首次设置运维账号密码（需宿主机管理员按需执行）：

```powershell
wsl -d Ubuntu-24.04 -u root -- passwd lxh
```

若后续在真实 Linux 服务器（非 WSL）部署，额外遵守：禁用 SSH `root` 登录与密码登录，仅启用 SSH 公钥认证。

## 三、FHS 标准目录与权限

```text
drwxr-x--- root      realmdeck  /opt/realmdeck       # 可执行程序与静态只读资源
drwxr-x--- root      realmdeck  /etc/realmdeck       # 配置文件
drwxr-x--- realmdeck realmdeck  /var/lib/realmdeck   # 实例、存档、备份与 state.db
drwxr-x--- realmdeck realmdeck  /var/log/realmdeck   # 日志与哨兵报告
```

## 四、`/etc/wsl.conf` 配置

```ini
[boot]
systemd=true

[user]
default=lxh
```

## 五、已验证项目（2026-12-18）

- 默认进入用户为 `lxh`（`uid=1000`，所属组含 `sudo` 与 `realmdeck`）；
- `realmdeck` 系统账号创建成功，无登录 shell（`/usr/sbin/nologin`）；
- 四处 FHS 目录权限与属主符合 `0750` 最小授权要求；
- `PID1=systemd`、`systemctl is-system-running` 为 `running`；
- 资源限制生效（`nproc=2`、总内存 `2.8Gi`、Swap `1.0Gi`）；
- 验收完毕已执行 `wsl --shutdown` 释放内存。

## 六、服务托管单元（M1a 交付）

- 模板文件：[deploy/systemd/realmdeck.service](../../deploy/systemd/realmdeck.service)（安装至 `/etc/systemd/system/realmdeck.service` 并 `chmod 0644`，配合 `/opt/realmdeck/realmdeck` `chmod 0755`）。
- 已通过 `systemd-analyze verify` 语法校验。
