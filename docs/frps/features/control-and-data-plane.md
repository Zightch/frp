# 控制面与数据面

## 启动门闩

当前 `frps` 在真正开放管理面和代理端口前，会先完成两件事。代理端口由 `control_listen_addr` 配置，默认端口是 `7000`：

1. 证书资产运行时准备
2. 首轮“未监听启用 tunnel”运行态扫描

因此外部第一次看到的：

- 管理 API 状态
- 隧道 `status`
- 代理端口可见性

都已经晚于首轮扫描完成。

## frpc 登录

代理连接先用明文 hello 携带 `client_id`，`frps` 据此解析 `proxy_group`。hello 不协商 TLS；客户端是否进入 TLS 由 `frpc --tls` 显式指定，服务端是否等待 TLS 由分组的 `control_transport_security` 决定：

```text
frpc -> transport.client_hello(client_id)
frps -> resolve proxy_group
if frpc --tls and group tls_required:
    TLS handshake
frpc -> auth.begin
frps -> auth.challenge
frpc -> auth.finish
frps -> server.hello
frps -> config.push
frpc -> config.ack
frps -> start listeners
```

当前会检查：

- `transport.client_hello` 是否先到达
- `client_id` 是否存在
- `proxy_group` `control_transport_security` 是否要求把当前连接升级到 TLS
- `proxy_group` 要求 TLS 时，`frpc_tls` 服务端证书当前是否可用
- `proxy_group` 是否启用
- challenge 是否有效且未重放
- challenge 响应是否匹配
- `auth.begin` 中的 `client_id` 是否与 `transport.client_hello` 一致
- 当前 `proxy_group` 单客户端槽位是否已被占用

## 配置快照

当前登录和在线热重载都走同一条 `ConfigSnapshot` 路径。

快照当前包含：

- `configVersion`
- `generatedAtMs`
- `tunnels`

当前 `tunnels` 快照除了基础端口映射，还会按需为单端口 TCP 隧道下发 backend TLS 信息：

- `backend_tls_mode`
- `backend_tls_server_name`
- `backend_tls_load_system_ca`
- `backend_tls_insecure_skip_verify`
- backend TLS 所需 CA PEM
- backend mTLS 所需 client cert / key PEM

当前仍不下发：

- ACL
- 限速策略执行字段
- 抓包控制
- 反向代理配置
- `frps` 监听侧 TLS 私钥材料

其中：

- `frps` 监听侧 TLS 材料由 `frps` 本地按 tunnel id 解析
- `frpc` 只接收完成本地转发必需的 backend TLS 材料
- 限速策略只保留在 `frps` 本地运行态，不进入 `config.push`

当前限速模型已经收口为独立 [限速策略设计](../design/rate-policy.md)。当前 `frps` 已在单端口 TCP / UDP 数据面接入令牌桶执行；`frpc` 不执行限速，也不接收限速字段。

## 运行态恢复

启动后后台会固定轮询“当前没有 listener 的启用 tunnel”：

- 对离线 `proxy_group`，只负责写入和清理 runtime issue
- 对在线但只拉起了部分 tunnel 的 `proxy_group`，恢复后会直接在现有 session 上补启动缺失 tunnel
- 如果该 session 之前因 `effective_ip` 失效收到的是空配置，恢复时会先补发完整快照，再等待 `ack`，之后才恢复 listener

## TCP 转发

当前 TCP 行为：

- listener 只在对应 `config.ack` 后启动
- `frps` 为在线 session 维持 idle / busy `tcp work connection` 池
- 公网连接进入后，`frps` 先申请一条 idle work conn，再分配 `streamId`
- `frps` 在该 work conn 上发送 `stream.open`
- `frpc` 返回 `stream.opened`
- 成功建链后，同一条 busy work conn 直接进入 raw relay
- 限速只在 `frps` 数据面执行
- EOF、读写失败、reload、重连或 shutdown 时，直接关闭当前 busy work conn 收口

## UDP 转发

当前 UDP 行为：

- 第一次看到某个公网会话时，`frps` 发送 `udp.open`
- 首包和后续包都通过 `udp.data` 转发
- `sessionId` 由 `frps` 分配
- `frps` 按 `tunnelId + remotePort + public client addr` 识别会话
- 限速只在 `frps` 数据面执行，且保持整包等待、不拆 datagram
- `frpc` 不做本地 idle timer
- `frps` 空闲约 `30s` 后删除会话并发送 `udp.close`
