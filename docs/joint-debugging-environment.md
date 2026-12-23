# frp 联调环境

更新于 2026-12-22。本机负责开发、构建和数据库测试，`vm_debian` 用于局域网跨机验证，公网 Linux 服务器用于验证外网访问。自动化测试命令见[仓库级回归入口](regression-entry.md)。

## 1. 机器与入口

| 环境 | MCP 入口 | 地址与目录 | 常用角色 |
| --- | --- | --- | --- |
| 本机 Windows | `localhost`，提权用 `localhost_admin` | 仓库 `C:\Users\Zightch\Desktop\frp`，VMnet1 地址 `192.168.86.1/24` | 构建 Windows 和 Linux 产物，运行 MySQL、`frpc` 和测试后端 |
| `vm_debian` | `vm_debian`，提权用 `vm_debian_root` | Debian 11 amd64，VMnet1 地址 `192.168.86.133`，用户 `user`，主目录 `/home/user` | 运行 Linux 版 `frps` 或 `frpc`，也可作为独立访问端 |
| 公网 Linux 服务器 | `linux_server_root` | Debian 12 amd64，公网域名 `sccd.staticplant.top`，工作目录放在 `/srv` 下 | 运行公网测试实例 `frps`，验证外网到内网的 TCP、UDP 转发 |

表中采用工具命名空间的下划线写法。本机和虚拟机优先使用普通权限。短命令用 `execute_pwsh` 或 `execute_bash`，常驻进程用 `terminal_*` 分开运行，记录终端 ID 和工作目录。公网入口具有 root 权限，操作前确认当前目录和目标实例。

### 按验证目标选择链路

| 目标 | `frps` 所在机器 | `frpc` 和测试后端所在机器 | 从哪里访问隧道 |
| --- | --- | --- | --- |
| 本机排查 | 本机 | 本机 | 本机访问 `127.0.0.1:<隧道端口>` |
| Linux 服务端 | `vm_debian` | 本机 | 本机访问 `192.168.86.133:<隧道端口>` |
| Linux 客户端 | 本机 | `vm_debian` | 虚拟机访问 `192.168.86.1:<隧道端口>` |
| 公网转发 | 公网 Linux 服务器 | 本机 | `vm_debian` 访问 `sccd.staticplant.top:<外部隧道端口>` |

表中假设 `frps` 的隧道监听覆盖相应地址。`frpc --server` 填 `frps` 的控制地址。隧道的远端端口由 `frps` 监听，本地目标由 `frpc` 连接。目标写 `127.0.0.1` 时，后端要运行在 `frpc` 所在机器上。

## 2. 本机 MySQL

本机测试实例为 MySQL 8.4.8，地址 `127.0.0.1:3306`，账号 `user`，专用测试库 `frps_test`。在本机 PowerShell 中执行下面的只读检查，按提示输入口令。

```powershell
mysql.exe --protocol=TCP --host=127.0.0.1 --port=3306 --user=user --password --database=frps_test --execute="SELECT DATABASE(), VERSION();"
```

**Go 测试会删除并重建项目表。** 仅对专用测试库设置 `FRPS_TEST_MYSQL_DSN`，不要让运行中的 `frps` 或其他测试进程共用这个库。串行测试命令见[MySQL 回归](regression-entry.md#mysql)。

`FRPS_TEST_MYSQL_DSN` 只供测试使用。手工启动的 `frps` 从 `data/config.json` 读取 `database` 配置，默认使用 SQLite。若要验证 MySQL 存储，在本机运行 `frps` 并单独配置运行库。在虚拟机或公网服务器上，`127.0.0.1` 指向运行程序的那台 Linux 机器。

## 3. 构建与分发

在 Windows 仓库根目录构建。`make package` 会从 `frps/data/config.json` 生成包内配置，打包前检查配置和已有构建目录，避免把口令、运行数据库、`auth.json` 或抓包文件带入归档。

```powershell
make PLATFORM=windows ARCH=amd64
make package PLATFORM=linux ARCH=amd64
$archive = '.\build\frp-linux-amd64.tar.gz'
tar -tf $archive
Get-Item -LiteralPath $archive | Select-Object Name, Length
Get-FileHash -LiteralPath $archive -Algorithm SHA256
```

Windows 产物在 `build\frp-windows-amd64\`。Linux 归档包含顶层目录 `frp-linux-amd64/`，内有 `frps`、`frpc`、`data/config.json` 和 `webui/`。构建参数见[仓库说明](../README.md#构建与打包)。

### 本机与 vm_debian

VMware 共享目录在两端的路径如下。Windows 路径中的 `debian13` 是目录名，虚拟机系统为 Debian 11。

| Windows | Debian |
| --- | --- |
| `C:\Users\Zightch\Desktop\VM\debian13\share` | `/home/user/vm-share` |

本机将归档复制到共享目录。虚拟机核对字节数和 SHA-256 后，解压到本轮独立目录运行。共享目录只用于交换文件。

```powershell
Copy-Item -LiteralPath $archive -Destination 'C:\Users\Zightch\Desktop\VM\debian13\share\'
```

```bash
archive="$HOME/vm-share/frp-linux-amd64.tar.gz"
stat -c '%s %n' "$archive"
sha256sum "$archive"
```

### 本机与公网 Linux 服务器

公网联调端口范围为 `10741–10749`。`10741` 原用于 WebDAV 文件交换，先保留。`10742–10749` 用作临时联调候选端口。使用前按本轮部署确认端口占用、外部端口与容器端口的对应关系，以及映射支持 TCP 还是 UDP。

本次核对时，公网机上没有原 WebDAV 共享目录。传输前先确认可用的上传入口和服务器落盘路径。若启用 WebDAV，核对服务地址、共享目录和认证方式。通过 HTTP 传输的 Basic Auth 凭据没有加密保护，配置、密钥和抓包文件应走受保护的通道。

在服务器上用 `stat -c '%s %n'` 和 `sha256sum` 核对归档。将 `archive` 设为服务器上归档的绝对路径，运行目录与文件交换目录分开。

### Linux 解压与版本检查

在核对归档的 Bash 终端中继续执行。虚拟机在 `$HOME` 下解压，公网服务器将第一行改为 `base=/srv`。

```bash
base="$HOME"
run_dir=$(mktemp -d "$base/frp-test.XXXXXXXX") || exit 1
tar -xzf "$archive" -C "$run_dir" || exit 1
cd "$run_dir/frp-linux-amd64" || exit 1
pwd
./frpc --version
```

## 4. 连接与验证

1. **启动服务端。** 在 Linux 解压目录检查 `data/config.json` 后运行 `./frps`。Windows 在构建目录检查同一配置文件后运行 `.\frps.exe`。程序按当前工作目录寻找配置文件，配置中的相对路径按配置文件所在目录解析。打包版 `webui.dist_dir` 为 `../webui`。
2. **确认管理入口。** 默认管理地址为 `127.0.0.1:7080`。在服务端所在机器访问 `http://127.0.0.1:7080/readyz`，启用 HTTPS 后使用匹配证书的地址。从其他机器管理时，通过已有的受保护通道转发到服务端回环地址。初始化管理密钥后，在 WebUI 创建测试分组，保存一次性展示的登录 `key`。
3. **启动客户端。** 默认控制端口为 `7000/TCP`。在 `frpc` 所在机器的构建或解压目录执行对应示例。启用 `frpc_tls` 后添加 `--tls`，详细日志用 `--debug`。分组登录 `key` 与 WebUI 管理密钥用途不同。

   本机连接虚拟机上的 `frps`，在 PowerShell 7.1 及以上版本中执行。

   ```powershell
   .\frpc.exe --server 192.168.86.133:7000 --key (Read-Host -MaskInput '分组 key')
   ```

   虚拟机连接本机上的 `frps`，在 Bash 中执行。

   ```bash
   read -rsp '分组 key: ' group_key
   echo
   ./frpc --server 192.168.86.1:7000 --key "$group_key"
   unset group_key
   ```

4. **验证转发。** 在客户端侧启动 TCP 或 UDP 测试后端。创建并启用隧道，核对客户端领取的配置版本、服务端的 `config acknowledged` 日志和隧道监听状态。按第 1 节的链路发送测试数据，核对后端收到的内容和访问端的响应。UDP 需要实际收发数据报。
5. **验证变更。** 修改隧道目标，确认新连接到达新后端。禁用隧道后确认旧入口停止接流。涉及重连时，核对会话 ID、配置版本和监听恢复情况。

公网示例可选 `10742/TCP` 作为控制入口，`10743/TCP` 和 `10744/UDP` 作为两条隧道入口。这里假设三个端口都已按同号映射，且未被占用。若存在端口转换，`frps` 配置容器内监听端口，`frpc` 和外部访问端使用各自的公网映射端口。管理端口独立于控制端口和隧道端口。

## 5. 观察与清理

- **按连接查看转发内容。** 在 `frps` WebUI 的「运行诊断」页面选择测试连接，开始抓包、复现、停止并下载 `.pcap.gz`。默认保存目录为配置文件所在目录下的 `capture/`。接口见[管理 API](frps/technical/management-api.md)。
- **查看网络时序。** 本机装有 Npcap 和 Wireshark 时，用 `dumpcap.exe -D` 确认接口。同机回环选择 `\Device\NPF_Loopback`，虚拟机链路选择 VMnet1，公网链路选择实际出口网卡。按本轮端口过滤，将 `.pcapng` 保存到仓库外。启用 TLS 后，网卡抓包可观察握手、时序和断连，业务内容结合两端日志或诊断抓包判断。
- **区分控制与业务流量。** 控制连接与 TCP work 连接共用控制监听端口。UDP 隧道数据经控制连接传输。排查单条 TCP 流时结合 `streamId` 和两端日志，协议细节见[协议文档](protocol.md)。
- **结束联调。** 停止本轮抓包和测试进程，关闭对应终端，撤销临时映射，清理本轮交换文件和临时凭据。按终端 ID、PID 和工作目录核对归属，保留 MCP、文件交换服务和其他实例。
