# frps 测试与调试文档

## 1. 当前测试目标

`frps` 当前测试重点是：

- 启动配置和数据库是否可正常进入运行态
- 管理认证是否符合 `auth.json` 模型
- `frpc` 登录与配置下发是否正确
- TCP/UDP 正向代理链路是否正确
- UDP idle cleanup 语义是否稳定
- 控制面故障注入、竞争窗口、恢复顺序和资源回收是否稳定

## 2. 当前自动化验证

完整命令矩阵见 [regression-entry.md](../../regression-entry.md)。

### 2.1 Go 测试

如果设置了 `FRPS_TEST_MYSQL_DSN`，`frps` 的 Go 测试只能串行执行：

- MySQL 测试复用 DSN 指向的现有数据库，不负责建库，只验表和按当前 schema 建表。
- 不能并发跑多个共享同一 MySQL 库的 `frps` 测试包，否则会因为删表、残留数据或事务竞争导致假失败。
- 只要启用了 `FRPS_TEST_MYSQL_DSN`，无论是模块级 `go test ./...`，还是跨多个包的定向回归，都应显式加上 `-p 1 -parallel 1`。

当前重点覆盖：

- `internal/app`
  - SQLite 数据目录创建
  - MySQL DSN 透传
  - schema bootstrap 与校验
- `internal/auth`
  - 初始化
  - challenge
  - session
  - 删除 `auth.json` 后复位
- `internal/api`
  - 认证接口
  - 管理接口
- `internal/control`
  - transport hello、TLS 协商、key challenge/response
  - group slot 与 session replacement
  - `config.push` / `config.ack`、重复 ack、乱序 ack、旧 session 晚到消息
  - listener 启停、冻结、回滚和 stale attach 防护
  - TCP/UDP 数据面和协议错误路径
  - `effective_ip` 失效/恢复、runtime scan、轮询恢复和资源故障
- `pkg/protocol`
- `pkg/streamflow`
- `pkg/transport`
- `pkg/framebuf`

### 2.2 Python e2e

覆盖范围：

- TCP 单端口主链路和负向场景
- TCP 连续范围映射
- UDP 单端口主链路
- UDP 空闲清理
- UDP 连续范围映射
- 管理认证、`proxy_group` CRUD、登录 `key` 重置、隧道 CRUD
- 最小 TCP 健康压测

### 2.3 Python 平台探针（免编译）

用于快速验证 wildcard 绑定差异和 Linux 本机地址采集行为：

```powershell
python test/wildcard_bind_matrix.py --output test/tmp/wildcard-bind/windows.json
wsl -d ubuntu -u root bash -lc "cd <仓库路径> && python3 test/wildcard_bind_matrix.py --output test/tmp/wildcard-bind/linux.json"
wsl -d ubuntu -u root bash -lc "cd <仓库路径> && python3 test/linux_network_snapshot_probe.py --output test/tmp/wildcard-bind/linux-network-scan.json --expect-ip 192.168.8.2 --expect-ip 192.168.8.130"
```

`<仓库路径>` 替换为仓库在 WSL 下的实际路径，例如 `/mnt/c/Users/<用户名>/Desktop/frp`。

说明：

- `wildcard_bind_matrix.py` 会输出 TCP/UDP 的 `wildcard-wildcard`、`wildcard-specific`、IPv4/IPv6 组合第二次绑定是否成功。
- `linux_network_snapshot_probe.py` 按 `frps/internal/system/network/network_collect.go` 的排序与去重规则产出 Linux 地址快照，并校验关键 IP 是否存在。
- 两个脚本均为 Python，无需临时编译。

### 2.4 可测试基建入口

涉及状态机、并发、热更新、轮询恢复、会话切换和故障注入的测试前置基建，统一到 [可测试基建设计](../design/testing-infrastructure.md)；覆盖表和准入门槛见 [测试覆盖与准入门槛](../design/testing-coverage.md)。

当前已抽离的内容包括：

- 通用做法与禁用项
- 测试钩子骨架
- 可控调度骨架
- listener 故障注入骨架
- 网络快照故障注入骨架
- 控制连接故障注入骨架
- 状态观测、不变量断言和场景编排
- 故障注入覆盖表与稳定性补充层规则

本文件只保留测试目标、覆盖重点、手工调试和日志观察信息；具体场景、命令矩阵和覆盖规则以可测试基建与回归入口文档为准。

### 2.5 测试基建状态与代码位置

当前各层均已有最小实现：

| 基建 | 状态 | 主要代码位置 |
| --- | --- | --- |
| 测试钩子 / barrier | 已可用 | `frps/internal/testhooks` |
| 可控时钟 / 调度 | 已可用 | `frps/internal/clock` |
| listener 故障注入 | 已可用 | `frps/internal/control/bind`、`frps/internal/control/runtime/listener` |
| 网络快照故障注入 | 已可用 | `frps/internal/system/network/network_snapshot.go`、`frps/internal/system/network/network_collect.go` |
| 控制连接故障注入 | 已可用 | `frps/internal/control/protocol/frameio`、`frps/internal/control/wiring` |
| 状态观测 | 已可用 | `frps/pkg/observe`、`frps/internal/app/observe.go`、`frps/internal/control/runtime/observe` |
| 不变量断言 | 已可用 | 由 `frps/internal/testsupport` 和场景测试复用 |
| 场景编排 | 已可用 | `frps/internal/testsupport` |

关键落点：

- runtime scan：`frps/internal/control/runtime/scan.go`、`frps/internal/control/wiring/runtime_scan_adapter.go`
- 本机网络快照：`frps/internal/system/network/network_snapshot.go`
- 客户端重连：`frpc/internal/client/client.go` 的固定 5s 重连等待；`frpc/internal/client/session.go` 的 heartbeat
- TCP / UDP 数据面：`frps/internal/control/runtime/serve/tcp/tcp.go`、`frps/internal/control/runtime/serve/udp/udp.go`、`frps/internal/control/wiring/data_plane_adapter.go`
- 配置版本与快照：`frps/internal/control/repo/runtime.go`、`frps/internal/control/wiring/server.go`、`frps/internal/system/network/network_collect.go`
- session / pending：`frps/internal/control/wiring/session_state.go`、`frps/internal/control/session/supervisor`
- 观测：`frps/internal/control/wiring/observe.go`、`frps/internal/app/observe.go`

`frpc` 的控制连接重连固定等待 5s；work pool 补池属于次等连接，保留指数退避。

当前未接入 manual clock 的路径：

- `frps/pkg/transport/transport.go` 的读写 deadline 依赖底层 `net.Conn`，需要 fake conn / fake transport。
- `frps/internal/control/wiring/configsync_adapter.go`、`frps/internal/control/wiring/refresh.go`、`frps/internal/app/app.go` 的 `context.WithTimeout` 和 HTTP shutdown timeout 属于第二批接入点。

## 3. 当前手工调试入口

### 3.1 服务是否启动

```powershell
curl http://127.0.0.1:7080/healthz
curl http://127.0.0.1:7080/api/v1/auth/state
Test-NetConnection 127.0.0.1 -Port 7000
```

如果配置了 `webui.path_prefix=/frps`，也可以直接检查 `http://127.0.0.1:7080/frps/healthz` 和 `http://127.0.0.1:7080/frps/api/v1/auth/state`。

### 3.2 管理认证

优先检查：

- `frps/data/auth.json` 是否存在
- `key_hash` 是否为 `64` 位小写 hex
- 删除 `auth.json` 后 `/api/v1/auth/state` 是否回到 `initialized=false`

### 3.3 `frpc` 无法登录

优先检查：

- `proxy_group` 是否启用
- key 是否正确
- 同 `proxy_group` 是否已有在线客户端占用槽位

### 3.4 公网端口不可用

优先检查：

- `frpc` 是否已经完成登录并返回 `config.ack`
- 目标 tunnel 是否启用
- 端口是否真的被监听
- 本地目标是否可达

当前一个常见原因是：`config.ack` 之前 listener 不会启动。

### 3.5 UDP 行为

UDP 会话生命周期语义见 [协议文档 §10](../../protocol.md#10-udp-会话协议)。排查时看日志：

- `udp session opened`：`frps` 建立了 UDP 会话。
- `udp session closed for idle timeout`：`frps` 判定空闲并发送了 `udp.close`。
- `udp session idle cleanup failed`：空闲清理执行失败，检查控制连接和运行时状态。
- `udp tunnel read failed`：UDP listener 读取失败，检查监听地址和端口占用。

## 4. 当前最小测试环境

最小本地联调通常需要：

- 一个 `frps`
- 一个 `frpc`
- 一个本地 TCP echo server
- 一个本地 UDP echo server
- 一个外网侧 TCP/UDP 测试客户端

脚本默认会创建隔离工作目录和临时 SQLite 数据库，优先用脚本复现。

## 5. 常见故障

### 5.1 启动即退出

优先排查：

- `data/config.json` 是否合法
- SQLite 路径或 MySQL DSN 是否正确
- 现有库结构是否和内嵌 schema 一致

当前代码不会自动迁移旧 schema。

### 5.2 管理 API 返回 `409`

常见原因：

- 管理密钥未初始化
- challenge 已过期或已重放
- 重复初始化

### 5.3 MySQL 无法连接

优先排查：

- DSN 是否为驱动标准格式
- 数据库是否可达
- 用户是否有建表权限

当前不再支持 DSN 地址简写兼容。

## 6. 回归入口

仓库级命令矩阵见 [../../regression-entry.md](../../regression-entry.md)。
