# frpc 测试与调试文档

## 1. 当前测试目标

`frpc` 当前测试重点是：

- 是否能正确登录 `frps`
- 是否能正确应用当前配置快照
- TCP/UDP 本地转发是否正确
- 控制连接断开后是否能自动恢复

## 2. 当前自动化验证

### 2.1 Go 测试

```powershell
cd frpc
go test ./...
```

当前重点覆盖：

- 参数校验
- key 解析
- 登录逻辑
- `tcp work pool` 维持、补池和跨 session 重建
- work connection 多流复用、按流缓冲和 `stream.pause` / `stream.resume` 停走
- target 解析
- 范围端口换算
- TCP/UDP bridge 关键路径

### 2.2 Python e2e

当前 `frpc` 依赖仓库级端到端脚本验证：

```powershell
python test/e2e_tcp_single.py --scenario happy_path
python test/e2e_tcp_single.py --scenario bad_token
python test/e2e_tcp_single.py --scenario disabled_group
python test/e2e_tcp_single.py --scenario disabled_tunnel
python test/e2e_tcp_single.py --scenario local_unavailable
python test/e2e_tcp_single.py --scenario hot_reload
python test/e2e_tcp_single.py --scenario rate_limit_independent
python test/e2e_tcp_single.py --scenario rate_limit_shared
python test/e2e_tcp_single.py --scenario rate_limit_reload
python test/e2e_tcp_range.py
python test/e2e_udp_single.py --scenario happy_path
python test/e2e_udp_single.py --scenario idle_cleanup
python test/e2e_udp_range.py
python test/e2e_tcp_concurrency.py --concurrency 512
python test/e2e_transport_perf.py
python test/e2e_tcp_perf_matrix.py
```

覆盖范围：

- 登录成功和失败
- TCP 单端口与范围
- `tcp work pool`、热重载和限速回归
- 多流并发下 work 连接数保持池大小
- 传输层直连 / 代理对比和发送模式矩阵
- UDP 单端口与范围
- UDP idle cleanup
- 本地目标不可达

## 3. 当前手工调试

### 3.1 启动失败

优先排查：

- `server` 是否为空
- `key` 是否为空
- `key` 是否为 `96` 位小写 hex

### 3.2 无法登录

优先排查：

- 代理端口是否可达（由服务端 `control_listen_addr` 配置，默认 `7000`）
- key 是否正确
- `proxy_group` 是否启用
- 同 `proxy_group` 是否已有在线客户端
- 客户端 `--tls` 是否与服务端全局 `frpc_tls` 状态一致

当前固定语义：

- 相同 `client_id` 重连会接管服务端尚未清理的旧 session
- 如果同 `proxy_group` 已有不同 `client_id` 的在线 `frpc`，后登录客户端会被 `frps` 直接拒绝
- 错误消息会带当前在线 `frpc` 的 `ip:port`
- 该场景下 `frpc` 按 `30s` 到 `60s` 冲突退避重试，不退出进程

### 3.3 TCP 已登录但无转发

优先排查：

- `server.hello` 是否下发了非零 `tcp work pool` 参数
- `frpc` 是否已经完成 work conn 预热
- `frps` 当前是否还有可分配的 work conn
- 本地目标是否真的在监听
### 3.4 已登录但无转发

优先排查：

- 是否已经收到首次 `config.push`
- 是否已经回 `config.ack`
- 本地目标是否真的在监听
- `remotePort` 是否命中了预期 tunnel

### 3.5 UDP 行为异常

当前应按下面规则判断：

- `frpc` 不做本地 idle timer
- `udp.close` 应来自 `frps`
- 本地 UDP session 只在收到 `udp.close`、本地不可恢复错误或控制连接结束时释放

如果看到“`frpc` 自己判断 30 秒超时”，那不是当前实现。

## 4. 当前常用调试命令

```powershell
Test-NetConnection 127.0.0.1 -Port 7000
Test-NetConnection 127.0.0.1 -Port 8080
```

```powershell
$env:FRPC_LOG_LEVEL="debug"
.\frpc.exe --server 127.0.0.1:7000 --key <key>
```

服务端全局启用 `frpc_tls` 时，在上述命令末尾添加 `--tls`；未启用时不要添加。如果证书校验失败，应按原始 TLS/x509 错误排查。

## 5. 常见故障

### 5.1 频繁重连

优先排查：

- `frps` 是否在线
- 控制连接是否被服务端关闭
- 协议解析是否报错
- 心跳是否超时

当前日志语义：

- 进入一轮重连时只会打印一次 `重连 frps 中...`
- 同一轮重连中的中间失败不会持续刷日志
- tunnel 启动日志格式为 `隧道[名称] 已启动 <协议> <远端端口> -> <本地目标>`

### 5.2 TCP 范围映射错误

优先排查：

- `stream.open.remotePort` 是否是实际命中的公网端口
- tunnel 的 `remoteStart/remoteEnd` 与 `localStart/localEnd` 是否对齐

### 5.3 work pool 不稳定

优先排查：

- `frps` 是否在会话替换、reload 或 shutdown 后正确关闭旧 work conn，并让其上的所有流一起失败
- `frpc` 是否在同一轮会话里持续补回目标 idle 数量
- 是否把登录冲突或非重试远端错误误判成普通失败退避
### 5.4 UDP 会话没有回收

优先排查：

- `frps` 是否真的发出了 `udp.close`
- `frpc` 是否因为控制连接断开而先退出

## 6. 回归入口

仓库级命令矩阵见 [../regression-entry.md](../regression-entry.md)。
