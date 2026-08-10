# frpc 功能文档

## 1. 当前功能边界

`frpc` 当前支持：

- 连接 `frps`
- challenge/response 登录
- 接收配置
- 执行 TCP 转发
- 执行 UDP 转发
- 自动重连

`frpc` 当前不支持：

- 本地 WebUI
- 本地复杂配置
- 反向代理
- 本地 ACL
- 服务端限速感知
- 本地 UDP idle timer

## 2. 启动功能

当前命令：

```text
frpc --server 1.2.3.4:7000 --key <key> [--tls]
```

当前要求：

- `server` 必填
- `key` 必填
- `server` 必须能被 `net.SplitHostPort` 解析
- `key` 必须是 `96` 位小写 hex
- `--tls` 表示该分组的代理连接在 hello 后进入 TLS

## 3. 登录功能

当前登录过程：

1. 从 `key` 里截取 `client_id` 和 `client_secret`
2. 明文发送 `transport.client_hello`
3. 如果命令包含 `--tls`，在同一 TCP 连接上完成 TLS handshake
4. 发送 `auth.begin`
5. 接收 `auth.challenge`
6. 本地计算：
   - `client_secret_hash = sha256(client_secret)`
   - `response = sha256(client_secret_hash + nonce)`
7. 发送 `auth.finish`
8. 接收 `server.hello`
9. 接收首次 `config.push`
10. 回 `config.ack`

服务端按 `proxy_group.control_transport_security` 决定 hello 后等待 TLS 还是继续读取明文。两端不再通过明文消息协商 TLS。

模式不匹配时：

- TLS 分组收到未加 `--tls` 的客户端，返回 `1053 transport_tls_required` 后关闭。
- 明文分组收到加了 `--tls` 的客户端，返回 `1054 transport_tls_not_expected` 后关闭。
- `frpc` 对 TLS handshake 的证书或协议错误保留原始 TLS 错误，不归类为模式不匹配。

当前失败后行为：

- 输出明确错误
- 普通可重试失败进入固定 `5s` 重连
- 非重试错误直接退出

## 4. 配置接收功能

当前 `frpc` 会接收：

- `configVersion`
- `generatedAtMs`
- `tunnels`

当前处理规则：

- 新快照会先与旧快照对比，形成新增 / 删除 / 替换分类
- 返回 `config.ack` 前，先关闭当前全部活跃 TCP stream 和 UDP session
- 本地资源清理完成后再替换运行态快照，并更新 `lastAckedConfigVersion`
- 同一控制连接后续仍可能再次收到新的整组 `config.push`
- tunnel 名称、listen TLS 模式和 backend TLS 字段属于当前执行快照的一部分，会参与热重载替换判定
- 当前不接收 ACL、限速、抓包等仅在 `frps` 生效的运行时策略

## 5. TCP 转发功能

当前 TCP 行为：

1. 登录成功后按 `server.hello` 预热 idle `tcp work connection`
2. 在某条 work conn 上收到 `stream.open`
3. 根据 `tunnelId` 和 `remotePort` 解析本地目标
4. 拨号本地 TCP 服务
5. 成功后回 `stream.opened(status=ok)`
6. 失败后回 `stream.opened(status=error)`
7. 成功建链后，把这条 work conn 切到 raw relay，双向转发本地 TCP 字节
8. EOF、读写失败、reload、重连或服务端关闭时，直接收口这条 busy work conn，并回收本地连接

当前要求：

- 只影响当前 busy work conn 绑定的那条 TCP 连接
- 不得回退到 `control connection` 承载 TCP 业务字节

## 6. UDP 转发功能

当前 UDP 行为：

1. 收到 `udp.open`
2. 根据 `tunnelId` 和 `remotePort` 解析本地目标
3. 建立本地 `UDPConn`
4. 收到 `udp.data` 时把 datagram 原样写给本地服务
5. 本地回包时用同一 `sessionId` 回发给 `frps`
6. 收到 `udp.close` 后释放本地 UDP session

当前固定边界：

- 不做本地 idle timer
- 不主动按本地时间清理空闲 UDP session
- 生命周期由 `frps` 裁决

## 7. 范围映射功能

当前 TCP/UDP 范围映射都按固定偏移规则执行：

```text
offset = remotePort - remoteStart
localPort = localStart + offset
```

当前要求：

- `remotePort` 必须落在当前 tunnel 范围内
- 计算后的 `localPort` 必须不超出本地范围

## 8. 重连功能

当前触发条件：

- 控制连接断开
- 登录阶段失败
- 读循环或心跳循环退出

当前行为：

- 清理本地 TCP stream
- 清理本地 UDP session
- `5s` 后重新连接
- 重新登录并重新同步配置

当前例外：

- 如果登录阶段收到非重试远端错误，例如同 `proxy_group` 已有在线 `frpc`，则直接退出，不进入重连；错误消息会带当前在线 `frpc` 的 `ip:port`。

## 8.1 当前日志摘要

当前启用 tunnel 的启动日志会输出统一 TLS 摘要：

```text
tls:listen=<mode>,backend=<mode>
```

其中：

- `listen` 表示 `frps` 监听侧 TLS 模式签名
- `backend` 表示 `frpc` 拨内网目标时使用的 backend TLS 模式

## 9. 当前不实现的能力

下面这些内容当前不能算作 `frpc` 已支持：

- 本地缓存复杂配置
- 多服务端接入
- 本地限速
- 本地抓包
- 本地规则系统
- 增量配置协议

这些能力如果后续开始实现，必须先更新本文档。
