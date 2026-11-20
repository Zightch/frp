# frpc 测试与调试文档

## 1. 当前测试目标

`frpc` 当前测试重点是：

- 是否能正确登录 `frps`
- 是否能正确应用当前配置快照
- TCP/UDP 本地转发是否正确
- 控制连接断开后是否能自动恢复

## 2. 当前自动化验证

当前回归命令统一见 [仓库级回归入口](../regression-entry.md)。本节只列测试重点。

### 2.1 Go 测试

当前重点覆盖：

- 参数校验（`server` 的 `host:port` 结构和端口范围）
- key 解析
- 登录逻辑
- `tcp work pool` 维持、补池和跨 session 重建
- work connection 多流复用、按流缓冲和 `stream.pause` / `stream.resume` 停走
- target 解析
- 范围端口换算
- TCP/UDP bridge 关键路径

### 2.2 Python e2e

端到端脚本的完整矩阵见 [仓库级回归入口](../regression-entry.md)。`frpc` 相关覆盖范围：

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
- `server` 是否是合法的 `host:port`，端口是否在 1–65535

### 3.2 无法登录

优先排查：

- 代理端口是否可达（由服务端 `control_listen_addr` 配置，默认 `7000`）
- key 是否正确
- `proxy_group` 是否启用
- 同 `proxy_group` 是否已有在线客户端
- 客户端 `--tls` 是否与服务端全局 `frpc_tls` 状态一致

看到 `1107 auth_client_limit_reached` 时：

- 检查同 `proxy_group` 是否已有在线客户端，包括相同 `client_id` 的旧进程
- 错误消息会带当前在线 `frpc` 的 `ip:port`
- 旧会话退出并释放槽位后，新的登录才能成功
- `frpc` 按固定 `5s` 重试，不退出进程

协议定义见 [协议 §11.3](../protocol.md#113-错误码)，登录时序见 [协议 §6.6](../protocol.md#66-登录时序)。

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

如果看到 `frpc` 自己判断 30 秒超时并清理 session，说明实现不对：当前 `frpc` 不做本地 idle timer，只会在收到 `udp.close`、本地不可恢复错误或控制连接结束时释放本地 UDP session。正常情况下 `udp.close` 来自 `frps`。

协议规则见 [协议 §10.5](../protocol.md#105-udp-生命周期约定)，客户端实现见 [技术设计 §6](technical-design.md#6-udp-设计)。

## 4. 当前常用调试命令

```powershell
Test-NetConnection 127.0.0.1 -Port 7000
Test-NetConnection 127.0.0.1 -Port 8080
```

```powershell
$env:FRPC_LOG_LEVEL="debug"
.\frpc.exe --server 127.0.0.1:7000 --key <key>
```

服务端全局启用 `frpc_tls` 时，在上述命令末尾添加 `--tls`；未启用时不要添加。也可以直接用 `--debug` 打开详细日志。如果证书校验失败，应按原始 TLS/x509 错误排查。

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

范围映射规则见 [协议 §8.4](../protocol.md#84-端口范围执行约定)。

### 5.3 work pool 不稳定

优先排查：

- `frps` 是否在会话替换、reload 或 shutdown 后正确关闭旧 work conn，并让其上的所有流一起失败
- `frpc` 是否在同一轮会话里持续补回目标 idle 数量
- 补池失败时的退避是否符合 `250ms -> 500ms -> 1s -> ... -> 30s`
- 是否把不可自愈的远端错误当成普通补池失败，而不是结束当前会话

### 5.4 UDP 会话没有回收

优先排查：

- `frps` 是否真的发出了 `udp.close`
- `frpc` 是否因为控制连接断开而先退出
- 是否在 `frpc` 侧看到本地超时清理（当前实现没有）

## 6. 回归入口

仓库级命令矩阵见 [../regression-entry.md](../regression-entry.md)。
