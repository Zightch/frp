# frps/frpc 协议文档

## 1. 文档目标

本文档只定义 `frps` 与 `frpc` 之间的通信协议，分为两层：

- 传输层协议：固定使用 `4` 字节长度前缀加业务帧，用来明确数据包边界。
- 业务协议：所有业务消息都使用二进制编码，用来提高信息密度和有效数据占比。

本文档不定义：

- WebUI 的 REST API / WebSocket 协议。
- `frps` 对公网用户提供的 TCP/UDP/HTTP/HTTPS 转发协议。
- TLS 证书资产、校验策略和绑定管理细节；本文只定义控制连接在长度前缀协议内如何承载 hello、认证和业务帧。

## 2. 术语

- `connection`：`frpc` 与 `frps` 之间的一条底层 TCP 连接，分为承载登录、心跳、配置和 UDP 的 `control connection`，以及承载 TCP 流的 `work connection`。
- `frame`：一条完整的业务帧，对应一个长度前缀包。
- `requestId`：请求响应关联 ID，只在当前 `connection` 内有效。
- `streamId`：TCP 工作流 ID，由 `frps` 分配；在 UDP 相关帧中复用为 `sessionId`。
- `configVersion`：某个 `proxy_group` 的正向代理执行配置版本号。
- `wire tunnel id`：`config.push` 中下发的运行态隧道 ID，只服务于 `frps/frpc` 协议，不要求等同于数据库 ID。

## 3. 传输层协议

## 3.1 分包格式

每一帧都采用下面的格式：

```text
+-------------------+----------------------+
| length (4 bytes)  | business frame bytes |
+-------------------+----------------------+
```

约束如下：

- `length` 为无符号 `uint32`，固定使用小端序。
- `length` 的值等于 `business frame bytes` 长度减一：`0x00000000` 表示 1 字节，`0xFFFFFFFF` 表示 4 GiB（4294967296 字节，不是 4 GiB - 1）。
- 空负载没有合法编码；发送端不得写入 0 字节负载。
- 读取端必须先完整读取 `4` 字节长度，再按 `length + 1` 读取一整帧。
- 单帧负载最大 `65 KiB`（66560 字节）。超过该值直接判定为传输层 framing 错误并立即关闭连接。
- 业务层 body 最大 `64 KiB`（65536 字节）；`12` 字节业务头加业务 body 不超过 `65548` 字节，剩余约 1 KiB 留给后续协议字段。

## 3.2 长度校验

任一端收到帧时，必须严格按下面顺序处理：

```text
read 4-byte length
-> payloadLength = length + 1
-> payloadLength > 65 KiB ? transport fatal error, close connection
-> read full business frame
-> body not fully read due to EOF/timeout ? close connection
-> parse business frame header
-> payloadLength < 12 ? protocol bad body, close connection
```

稳健性规则：

- `length` 非法时，接收端必须立即关闭底层连接，不得按该长度继续读取 body，不得尝试丢弃声称的超长数据再恢复同步。
- 协议没有额外 `magic` 或同步标记；一旦长度前缀失真，后续字节流无法可靠重同步，因此不定义“跳过坏包继续收”的行为。
- `length` 非法时不得发送业务层 `error` 帧，因为此时尚未形成合法业务帧，写回错误帧只会增加资源占用和阻塞风险。
- 只有在 `length` 已通过校验后，接收端才允许为业务帧分配缓冲区或进入业务解析流程。
- 若 `length` 合法，且读取完该帧后底层连接里仍有更多字节，这些字节自然属于下一帧；只要下一帧长度继续合法，就不视为协议错误。
- 读取端应同时给“读取长度前缀”和“读取整帧 body”设置读超时；合法长度但迟迟读不满整帧时，按连接读失败处理并关闭连接。

## 3.3 发送约束

- `control connection` 只承载登录、心跳、配置同步、UDP 帧和少量控制帧。
- `tcp work connection` 承载 `tcp.work.*`、`stream.open`、`stream.opened`、`stream.data`、`stream.close`。建链成功后继续使用业务帧，不再切换到原始字节转发。
- `control connection` 上的控制帧必须优先发送，避免配置同步、心跳和关闭语义被饿死。
- `udp.data` 和 `stream.data` 单帧 body 最大 `64 KiB`。
- 同一条 `tcp work connection` 可以并发承载任意多条 TCP 流，单连接不设并发上限；`frps` 选连接时取活跃流最少的一条。

## 4. 业务帧格式

## 4.1 固定头

`business frame bytes` 的前 `12` 字节固定为业务帧头：

```text
offset  size  field
0       1     version
1       1     type
2       2     flags
4       4     requestId
8       4     streamId
12      N     body
```

约束如下：

- 除传输层最外侧的 `4` 字节长度前缀外，业务帧内部所有多字节整数都使用大端序。
- `version` 当前固定为 `5`；收到其他版本按 `protocol_invalid_version` 拒绝，错误码为 `1003`。
- `type` 表示业务消息类型。
- `flags` 对多数消息必须为 `0`。`stream.close` 允许 bit0（`half=1`）表示半关闭；其他位或其他类型出现非零 `flags` 时返回协议错误并关闭连接。
- `requestId` 为当前 `connection` 内的请求响应关联 ID。
- `streamId` 为逻辑流 ID；非流级消息必须填 `0`。
- `body` 全部使用二进制编码，具体结构由 `type` 决定。

## 4.2 基础类型

| 类型 | 编码 |
| --- | --- |
| `u8` | 1 字节无符号整数 |
| `u16` | 2 字节无符号整数，大端序 |
| `u32` | 4 字节无符号整数，大端序 |
| `u64` | 8 字节无符号整数，大端序 |
| `bool` | `u8`，`0=false`，`1=true` |
| `unixMs` | `u64`，Unix epoch 毫秒 |
| `shortstr` | `u16 byteLen` + UTF-8 bytes，允许 `byteLen=0` |
| `longstr` | `u32 byteLen` + UTF-8 / raw bytes，允许 `byteLen=0` |
| `bytes16` | 固定 16 字节 |
| `bytes32` | 固定 32 字节 |

这里的基础类型只适用于业务帧头和业务 body，不适用于最外层传输长度前缀。

`shortstr` 只用于少量诊断信息、版本号、主机名、域名等低频字段。转发数据不得使用 `shortstr` 包装。

## 4.3 Host 编码

`Host` 用于配置中的本地目标主机，支持 IP 和域名：

```text
hostType u8
payload  variable
```

| hostType | payload |
| --- | --- |
| `1` | IPv4，固定 4 字节 |
| `2` | IPv6，固定 16 字节 |
| `3` | DNS/hostname，`shortstr` |

## 4.4 SockAddr 编码

`SockAddr` 用于公网访问者地址：

```text
ipType u8
ip     4 or 16 bytes
port   u16
```

| ipType | ip 长度 |
| --- | --- |
| `1` | IPv4，固定 4 字节 |
| `2` | IPv6，固定 16 字节 |

## 4.5 通用枚举

协议类型：

| 值 | 含义 |
| --- | --- |
| `1` | TCP |
| `2` | UDP |

状态：

| 值 | 含义 |
| --- | --- |
| `1` | ok |
| `2` | error |

发起方：

| 值 | 含义 |
| --- | --- |
| `1` | frps |
| `2` | frpc |

操作系统：

| 值 | 含义 |
| --- | --- |
| `1` | windows |
| `2` | linux |
| `3` | darwin |
| `255` | unknown |

CPU 架构：

| 值 | 含义 |
| --- | --- |
| `1` | amd64 |
| `2` | arm64 |
| `3` | 386 |
| `4` | arm |
| `255` | unknown |

## 4.6 requestId 规则

- 只有“请求 -> 响应”型消息需要使用非零 `requestId`。
- 响应消息必须回填与请求一致的 `requestId`。
- `udp.data`、单向事件上报这类消息可以使用 `0`。
- 同一条底层连接上，发送方在某个请求尚未完成前，不得复用该请求的 `requestId`。

## 4.7 streamId 规则

- `streamId` 由 `frps` 分配，范围为正整数。
- 对 TCP 工作流，`streamId` 表示一条逻辑 TCP 连接。
- 对 UDP 相关帧，`streamId` 复用为 UDP `sessionId`。
- `auth.*`、`heartbeat.*`、`config.*`、`error` 这类连接级消息必须使用 `streamId = 0`。

## 5. 消息类型总览

| type | 名称 | 方向 | body |
| --- | --- | --- | --- |
| `0x01` | `auth.begin` | `frpc -> frps` | binary |
| `0x02` | `auth.challenge` | `frps -> frpc` | binary |
| `0x03` | `auth.finish` | `frpc -> frps` | binary |
| `0x04` | `server.hello` | `frps -> frpc` | binary |
| `0x05` | `heartbeat.ping` | `frpc -> frps` | binary |
| `0x06` | `heartbeat.pong` | `frps -> frpc` | binary |
| `0x10` | `config.push` | `frps -> frpc` | binary |
| `0x11` | `config.ack` | `frpc -> frps` | binary |
| `0x20` | `stream.open` | `frps -> frpc` | binary |
| `0x21` | `stream.opened` | `frpc -> frps` | binary |
| `0x22` | `stream.data` | 双向 | binary |
| `0x23` | `stream.close` | 双向 | binary |
| `0x24` | `stream.pause` | 双向 | 空 body |
| `0x25` | `stream.resume` | 双向 | 空 body |
| `0x30` | `udp.open` | `frps -> frpc` | binary |
| `0x31` | `udp.data` | 双向 | binary |
| `0x32` | `udp.close` | 双向 | binary |
| `0x40` | `event.report` | `frpc -> frps` | binary |
| `0x41` | `error` | 双向 | binary |
| `0x50` | `transport.client_hello` | `frpc -> frps` | binary |
| `0x52` | `tcp.work.hello` | `frpc -> frps` | binary |
| `0x54` | `tcp.work.register` | `frpc -> frps` | binary |
| `0x55` | `tcp.work.ready` | `frps -> frpc` | binary |

当前消息固定分成两类连接：

- `control connection`：登录、心跳、配置同步、UDP 和少量错误/事件消息。
- `tcp work connection`：先完成 `tcp.work.*` 握手，再用 `stream.open / stream.opened` 完成一次 TCP 配对，随后用 `stream.data` / `stream.close` 承载该流。同一条连接可以并发承载多条流，以 `streamId` 区分。

## 6. 登录与建链协议

## 6.1 `transport.client_hello`

用途：

- `frpc` 在认证前以明文发送 `client_id`。
- `frps` 只记录 `client_id` 并继续读取明文认证帧；此阶段不查分组、不升级 TLS，避免形成 `client_id` 存在性 oracle。

头字段要求：

- `requestId` 必须非 `0`。
- `streamId` 必须为 `0`。

body：

| 顺序 | 字段 | 类型 | 说明 |
| --- | --- | --- | --- |
| 1 | `clientId` | `bytes16` | `client_id` 的原始 16 字节，不传 32 位 hex 文本 |
| 2 | `capabilityBits` | `u32` | 保留，发送时必须为 `0` |

控制端口 `7000` 只有一个统一的传输模式，由服务端全局 `frpc_tls` 入口证书是否启用决定：

- 启用：`frps` 在接受连接后、读取任何业务帧之前完成 TLS 服务端握手；`transport.client_hello`、登录和 worker 握手全部在 TLS 内进行。
- 未启用：所有连接保持明文，不读取也不发送任何 TLS 记录。

`frpc --tls` 只表达“客户端按 TLS 连接 7000”。两侧模式不一致时在传输层直接失败，不发送 `1053` / `1054` 这类业务错误帧。

## 6.2 `auth.begin`

用途：

- `frpc` 在 transport hello 之后发起认证，只发送公开定位段 `clientId` 与基础环境信息。

头字段要求：

- `requestId` 必须非 `0`。
- `streamId` 必须为 `0`。

body：

| 顺序 | 字段 | 类型 | 说明 |
| --- | --- | --- | --- |
| 1 | `clientId` | `bytes16` | `client_id` 的原始 16 字节，不传 32 位 hex 文本 |
| 2 | `clientVersion` | `shortstr` | 客户端构建标识，仅用于日志和排查 |
| 3 | `hostname` | `shortstr` | 客户端主机名 |
| 4 | `os` | `u8` | 操作系统枚举 |
| 5 | `arch` | `u8` | CPU 架构枚举 |
| 6 | `capabilityBits` | `u32` | 保留，发送时必须为 `0` |

## 6.3 `auth.challenge`

用途：

- `frps` 无条件返回一次性 challenge。
- 签发阶段不查数据库；`client_id` 不存在、分组禁用、已有客户端在线时返回的 challenge 形态完全一致。

头字段要求：

- `requestId` 必须等于触发它的 `auth.begin.requestId`。
- `streamId` 必须为 `0`。

body：

| 顺序 | 字段 | 类型 | 说明 |
| --- | --- | --- | --- |
| 1 | `salt` | `bytes16` | 一次性随机盐 |
| 2 | `expiresInMs` | `u32` | challenge 有效期 |
| 3 | `tokenLen` | `u16` | `token` 字节数 |
| 4 | `token` | `bytes[tokenLen]` | 服务端签名的不透明 token，客户端只原样回传 |

token 由服务端的进程级随机密钥签名，布局如下：

```text
version       u8    = 1
expiresAtMs   u64   big-endian
connectionID  [8]byte
clientID      [16]byte
salt          [16]byte
mac           [32]byte  HMAC-SHA256(serverTokenKey, 前面所有字段)
```

token 绑定当前连接、`client_id` 和过期时间；服务端重启后旧 token 自动失效。

## 6.4 `auth.finish`

用途：

- `frpc` 回传 challenge token 并提交 proof。

头字段要求：

- `requestId` 必须非 `0`。
- `streamId` 必须为 `0`。

body：

| 顺序 | 字段 | 类型 | 说明 |
| --- | --- | --- | --- |
| 1 | `tokenLen` | `u16` | `token` 字节数 |
| 2 | `token` | `bytes[tokenLen]` | `auth.challenge.token` 原样回传 |
| 3 | `proof` | `bytes64` | `HMAC-SHA512(client_secret_hash, salt)` |

服务端先校验 token 的签名、过期、连接绑定和 `client_id` 绑定；校验通过后才加载分组并比较 proof。proof 比较使用常量时间实现。

## 6.5 `server.hello`

用途：

- `frps` 在登录成功后返回连接级运行参数。

头字段要求：

- `requestId` 必须等于触发它的 `auth.finish.requestId`。
- `streamId` 必须为 `0`。

body：

| 顺序 | 字段 | 类型 | 说明 |
| --- | --- | --- | --- |
| 1 | `heartbeatIntervalMs` | `u32` | 心跳间隔 |
| 2 | `sessionId` | `u64` | 当前控制连接运行态 ID |
| 3 | `capabilityBits` | `u32` | 服务端能力位，首版固定为 `0` |
| 4 | `serverVersion` | `shortstr` | 服务端版本 |
| 5 | `tcpWorkPoolSize` | `u16` | 当前会话希望 `frpc` 维持的 idle `tcp work connection` 数量 |
| 6 | `tcpWorkSecret` | `bytes32` | 当前会话专用的 `tcp work connection` 注册密钥 |

登录失败时，`frps` 不发送 `server.hello`，而是发送 `error` 后关闭连接。

当前开发阶段不做 `frps/frpc` 版本兼容协商；`clientVersion` 和 `serverVersion` 只用于诊断，同仓代码按同步升级处理。

## 6.6 登录时序

```text
if 控制端口启用 TLS:
    TLS handshake
frpc -> transport.client_hello
frpc -> auth.begin
frps -> auth.challenge（无条件签发，不查数据库）
frpc -> auth.finish（token + HMAC-SHA512 proof）
frps:  校验 token；查分组；校验 proof
if proof 校验失败 / token 无效 / 分组不存在:
    frps: 随机延迟 2-5 秒
    frps -> error(1110 auth_failed)
if 分组禁用:
    frps -> error(1103 auth_group_disabled)
frps -> server.hello
frps -> config.push
frpc -> config.ack
```

- 控制端口启用 TLS 时，`transport.client_hello`、`auth.begin`、`auth.challenge`、`auth.finish` 全部在 TLS 内传输；未启用时全部明文。
- TLS 模式是端口级统一行为，不依赖 `client_id`，`frpc --tls` 与服务端模式不一致时连接在握手阶段直接失败。
- proof 是一次性 HMAC，绑定连接与随机盐；服务端只有 proof 校验通过后才加载分组状态。
- 统一失败 `1110` 的错误消息固定为 `login failed`，内部原因只写日志。

## 7. 心跳协议

## 7.1 `heartbeat.ping`

用途：

- `frpc` 周期性上报在线状态并保活。

头字段要求：

- `requestId` 必须非 `0`。
- `streamId` 必须为 `0`。

body：

| 顺序 | 字段 | 类型 | 说明 |
| --- | --- | --- | --- |
| 1 | `clientUnixMs` | `unixMs` | 客户端当前时间 |
| 2 | `activeStreams` | `u32` | 当前 TCP stream 数 |
| 3 | `activeUdpSessions` | `u32` | 当前 UDP session 数 |
| 4 | `lastAckedConfigVersion` | `u64` | 客户端已确认配置版本 |

## 7.2 `heartbeat.pong`

用途：

- `frps` 响应 `heartbeat.ping`。

头字段要求：

- `requestId` 必须等于 `heartbeat.ping.requestId`。
- `streamId` 必须为 `0`。

body：

| 顺序 | 字段 | 类型 | 说明 |
| --- | --- | --- | --- |
| 1 | `clientUnixMs` | `unixMs` | 回显客户端时间 |
| 2 | `serverUnixMs` | `unixMs` | 服务端当前时间 |

## 7.3 超时规则

- `frpc` 必须按 `server.hello.heartbeatIntervalMs` 发送 `heartbeat.ping`。
- `frps` 连续多个心跳周期未收到 `heartbeat.ping` 时，可判定该客户端离线并关闭连接。
- 心跳超时后，该底层连接上的所有 `streamId` 一并失效。

## 8. 配置同步协议

## 8.1 `config.push`

用途：

- `frps` 下发完整执行快照。

头字段要求：

- `requestId` 必须非 `0`。
- `streamId` 必须为 `0`。

body：

| 顺序 | 字段 | 类型 | 说明 |
| --- | --- | --- | --- |
| 1 | `configVersion` | `u64` | 配置版本 |
| 2 | `generatedAtMs` | `unixMs` | 快照生成时间 |
| 3 | `tunnelCount` | `u16` | 隧道数量 |
| 4 | `tunnels` | `TunnelEntry[tunnelCount]` | 隧道执行配置 |

`TunnelEntry`：

| 顺序 | 字段 | 类型 | 说明 |
| --- | --- | --- | --- |
| 1 | `tunnelName` | `shortstr` | 隧道名称；用于日志和执行快照对比 |
| 2 | `tunnelId` | `u32` | wire tunnel id，`0` 非法 |
| 3 | `protocol` | `u8` | `1=tcp`，`2=udp` |
| 4 | `tunnelFlags` | `u8` | bit0=`enabled`，bit1=`range`，其余位固定为 `0` |
| 5 | `reserved` | `u8` | 固定为 `0` |
| 6 | `remoteStart` | `u16` | 远端起始端口 |
| 7 | `remoteEnd` | `u16` | 远端结束端口；单端口时等于 `remoteStart` |
| 8 | `localHost` | `Host` | 本地目标主机 |
| 9 | `localStart` | `u16` | 本地起始端口 |
| 10 | `localEnd` | `u16` | 本地结束端口；单端口时等于 `localStart` |
| 11 | `revision` | `u64` | 当前 tunnel 执行修订号 |

约束如下：

- `config.push` 始终发送完整快照，不发送增量 patch。
- body 长度上限 `65536` 字节；编码后超过上限时 `frps` 返回 `1201 config_apply_failed`，不发送超长帧。
- body 只包含 `frpc` 执行转发所需字段。
- `client/tunnel` ACL、限速、抓包策略等只在 `frps` 执行的字段，不得下发到 `frpc`；`frpc` 不感知这类权威治理配置。
- `wire tunnel id` 由 `frps` 分配，只要求在当前连接与当前配置快照下稳定。
- 当 `tunnelFlags` 含 `range` 时，`remoteStart..remoteEnd` 与 `localStart..localEnd` 表示连续且跨度一致的一一对应范围。
- `tunnelName` 和端口映射字段都属于当前执行快照的一部分；名称或端口映射变化都应视为 tunnel 执行配置替换。

## 8.2 `config.ack`

用途：

- `frpc` 确认某个配置版本已成功或失败。

头字段要求：

- `requestId` 必须等于对应 `config.push.requestId`。
- `streamId` 必须为 `0`。

body：

| 顺序 | 字段 | 类型 | 说明 |
| --- | --- | --- | --- |
| 1 | `configVersion` | `u64` | 对应配置版本 |
| 2 | `appliedAtMs` | `unixMs` | 应用完成时间 |
| 3 | `status` | `u8` | `1=ok`，`2=error` |
| 4 | `errorCode` | `u16` | 成功时为 `0` |
| 5 | `message` | `shortstr` | 成功时应为空 |

## 8.3 配置同步规则

- `frpc` 收到新的 `config.push` 后，必须先构造新快照，再原子替换运行态。
- `config.ack.status = ok` 后，表示后续新建工作流必须使用该版本。
- `config.push` 不只用于首次登录；同一控制连接后续也允许再次收到新的整组完整快照。
- 在线热重载继续复用现有 `config.push / config.ack`，不新增单 tunnel `add/remove/rename/replace` 协议事件。
- 同一控制连接在任一时刻只允许存在一个未确认的 `config.push`。
- `frpc` 只有在本地资源清理和快照替换已经完成后，才允许返回 `config.ack(status=ok)`。
- 如果服务端没有主动冻结该 `proxy_group`，已经打开的 TCP `stream` 继续绑定其打开瞬间的隧道快照，不因配置更新被原地改写；但在线整组热重载阶段，`frps` 首版允许先关闭该 `proxy_group` 全部活动 TCP/UDP 运行态，再下发新快照。
- 如果 `config.ack` 超时、返回 `error`，或更新期间底层连接断开，`frps` 可以直接关闭该控制连接，让 `frpc` 重新登录后重新领取完整快照。

### 8.3.1 在线整组热重载约定

下面这些规则已确认，作为当前在线热重载的协议侧约束：

- `proxy_group` 离线时，配置变更只写数据库，不产生协议流量。
- `proxy_group` 在线且发生运行态配置变更时，`frps` 首版按“整组冻结 + 整组全量重建”处理。
- `frps` 下发新快照前，可以先停止该 `proxy_group` 公网 listener，并关闭该 `proxy_group` 当前活动 TCP/UDP 运行态。
- `frps` 只有在收到对应 `config.ack(status=ok)` 后，才重新按新快照开放 listener。
- 登录 `key` 重置和 `proxy_group` 删除不属于热重载路径，继续直接关闭控制连接。

## 8.4 端口范围执行约定

- TCP 与 UDP 范围映射共用同一套固定偏移公式：

```text
offset = remotePort - remoteStart
localPort = localStart + offset
```

- 单端口映射是上述规则的特例：`remoteStart = remoteEnd` 且 `localStart = localEnd`。
- `frps` 在运行态可以把一个 range tunnel 展开为多个真实公网 listener，但协议里仍只使用同一个 `tunnelId`。
- 因此，`stream.open.remotePort` 和 `udp.open.remotePort` 都必须携带“本次实际命中的公网端口”，不能把 range tunnel 固定写回 `remoteStart`。
- `frpc` 不得依赖 listener 创建顺序、配置项顺序或额外分配的子 tunnel id 来推导目标端口；它只依据当前配置快照和消息中的实际 `remotePort` 计算本地目标端口。

### 8.4.1 范围变更在热重载中的判定

- 范围 tunnel 的热重载判定固定按整个 tunnel 进行，不做重叠端口复用优化。
- 只要 `remoteStart / remoteEnd / localStart / localEnd` 之一变化，就视为该 tunnel 的执行配置已经整体替换。
- 例如旧配置 `1000-2000 -> 3000-4000` 改为新配置 `1500-2500 -> 3000-4000` 时，虽然 `1500-2000` 数值上同时落在新旧范围内，但因为 `offset = remotePort - remoteStart` 的基准已经从 `1000` 变成 `1500`，对应的 `localPort` 映射整体变化，因此必须按完整替换处理。

## 9. TCP 工作连接与建链协议

## 9.1 `tcp.work.hello`

用途：

- `frpc` 为某个已登录 `sessionId` 新建一条 `tcp work connection`。

头字段要求：

- `requestId` 必须非 `0`。
- `streamId` 必须为 `0`。

body：

| 顺序 | 字段 | 类型 | 说明 |
| --- | --- | --- | --- |
| 1 | `sessionId` | `u64` | 对应 `server.hello.sessionId` |

`tcp.work.hello` 之后，客户端按 `--tls` 进入 TLS 或直接发送 `tcp.work.register`；服务端按全局 `frpc_tls` 入口证书状态执行相同选择。

## 9.2 `tcp.work.register`

用途：

- `frpc` 用当前控制会话下发的 `tcpWorkSecret` 注册这条工作连接。

头字段要求：

- `requestId` 必须非 `0`。
- `streamId` 必须为 `0`。

body：

| 顺序 | 字段 | 类型 | 说明 |
| --- | --- | --- | --- |
| 1 | `workSecret` | `bytes32` | 必须等于当前 `server.hello.tcpWorkSecret` |

## 9.3 `tcp.work.ready`

用途：

- `frps` 确认这条 `tcp work connection` 已注册到当前会话，可用于承接 TCP 隧道流量。

头字段要求：

- `requestId` 必须等于触发它的 `tcp.work.register.requestId`。
- `streamId` 必须为 `0`。

body：

- 空。

## 9.4 `stream.open`

用途：

- `frps` 在某条 idle `tcp work connection` 上通知 `frpc` 为一个公网 TCP 连接创建对应本地连接。

头字段要求：

- `requestId` 必须非 `0`。
- `streamId` 必须为 `frps` 新分配的正整数。

body：

| 顺序 | 字段 | 类型 | 说明 |
| --- | --- | --- | --- |
| 1 | `tunnelId` | `u32` | 来自当前已确认配置快照的 wire tunnel id |
| 2 | `remotePort` | `u16` | 公网访问的 `frps` 端口 |
| 3 | `clientAddr` | `SockAddr` | 公网访问者地址 |
| 4 | `openedAtMs` | `unixMs` | 服务端接入时间 |

`frpc` 收到 `stream.open` 后必须：

1. 依据当前已确认的 `configVersion` 查找 `tunnelId`。
2. 结合 `remotePort` 解析本地目标。
3. 拨号本地 TCP 服务。
4. 成功则回复 `stream.opened(status=ok)`。
5. 失败则回复 `stream.opened(status=error)`，并释放这次建链上下文。

补充约定：

- `remotePort` 始终表示公网侧真实命中的 `frps` 监听端口。
- 对单端口 tunnel，`remotePort = remoteStart`。
- 对 range tunnel，`frpc` 必须按 `offset = remotePort - remoteStart` 计算 `localPort = localStart + offset`。

## 9.5 `stream.opened`

用途：

- `frpc` 告知 `frps` 该条工作连接上的本地 TCP 目标是否已准备好。

头字段要求：

- `requestId` 必须等于对应 `stream.open.requestId`。
- `streamId` 必须等于对应 `stream.open.streamId`。

body：

| 顺序 | 字段 | 类型 | 说明 |
| --- | --- | --- | --- |
| 1 | `status` | `u8` | `1=ok`，`2=error` |
| 2 | `errorCode` | `u16` | 成功时为 `0` |
| 3 | `message` | `shortstr` | 成功时应为空 |

## 9.6 `stream.data`

用途：在 `tcp work connection` 上承载一条 TCP 流的 payload。

头字段要求：

- `requestId` 必须为 `0`。
- `streamId` 必须等于当前流的 `stream.open.streamId`。
- `flags` 必须为 `0`。
- body 长度为 `1` 到 `65536` 字节；空 body 按协议错误处理。

约束：

- 同一方向上的 `stream.data` 按发送顺序写入本地连接，不定义跨帧重排。
- 发送端按读取到的 chunk 切帧，chunk 上限 `64 KiB`。

## 9.7 `stream.close`

用途：结束一条 TCP 流的一个方向或中止整条流。

头字段要求：

- `requestId` 必须为 `0`。
- `streamId` 必须等于当前流的 `stream.open.streamId`。
- `flags` bit0 为 `1` 表示半关闭；为 `0` 表示中止。
- body 为 `u16 reason`，取值使用 `CloseReason*` 常量。

语义：

- 收到 `half=1` 时，接收方对本地连接执行 `CloseWrite`，另一方向继续转发。
- 收到 `half=0` 时，双方关闭本地连接，当前 work 连接按错误路径摘除。
- 两个方向都结束后，流结束，`frps` 释放这条流占用的并发槽位。
- 流结束后 work 连接继续留在池中承载其他流。

## 9.8 `stream.pause` / `stream.resume`

用途：按流粒度的接收端背压，避免慢流拖住同一条 work 连接上的其他流。

头字段要求：

- `requestId` 必须为 `0`。
- `streamId` 必须对应已存在的流。
- `flags` 必须为 `0`。
- body 为空。

语义：

- 接收方缓冲达到高水位时发 `stream.pause`。
- 发送方收到 `stream.pause` 后停止读取**该流的源连接**，不是停止读共享 work 连接。源连接停读后 TCP 窗口自然收缩，拥塞控制交还系统。
- 接收方缓冲排空到低水位时发 `stream.resume`，发送方恢复读取。
- `resume` 只表示「可以继续」，不携带可发送字节数。携带额度会退化成窗口机制，等于在 work 连接上再实现一套发送节奏和拥塞控制。
- 暂停期间仍必须处理 `stream.close`、`stream.resume` 和连接级错误。
- 重复 `pause` / `resume` 幂等。
- 收到未知 `streamId` 的 `stream.data` / `stream.close` / `pause` / `resume` 一律忽略：流刚结束时对端可能仍有在途帧，按连接级错误处理会把整条 work 连接打掉。

两个方向对称：

| 方向 | 缓冲在哪 | 谁发 pause | 收到后停读哪条连接 |
|---|---|---|---|
| 上行 公网 → 后端 | `frpc` | `frpc` | `frps` 停读该流公网连接 |
| 下行 后端 → 公网 | `frps` | `frps` | `frpc` 停读该流后端连接 |

参数由 `protocol.FlowHighWatermark` / `FlowLowWatermark` 给出，暂停兜底由 `protocol.FlowPauseTimeout` 给出：一条流暂停超过该时长即按中止语义关闭，防止后端卡死时永久占用缓冲和并发槽位。缓冲本身不设上限：它必须容纳 pause 生效前已经在路上的数据，而这个量由 work 连接 socket 缓冲和 BDP 决定。有界性由停走机制推出——在途排空后不再新增，缓冲停止增长。

接收缓冲按业务 body 分档取用，不按最大帧长统一取整。档位策略在 `pkg/framebuf`，传输层只负责帧定界，不参与缓冲尺寸选择。读一帧时按 body 大小从 `64 B` / `256 B` / `1 KiB` / `2 KiB` / `4 KiB` / `8 KiB` / `16 KiB` / `32 KiB` / `64 KiB` 九档取缓冲，实际缓冲是档位加业务头长度（`protocol.HeaderLen`，当前 `12` 字节）；帧数据消费完再把缓冲还回该档位。水位按业务 body 字节计数。若每条待消费帧都占一块 `65 KiB` 缓冲，`1 KiB` body 的帧要累积 512 帧才触发暂停，实际内存会放大到约 `34 MB` 而不是 `512 KiB`。超过 `64 KiB` body 的帧只可能来自后续协议扩展，按实际长度临时分配，不进入档位池。

## 9.9 TCP 多流复用时序

```text
frpc login ok
-> frps sends server.hello(tcpWorkPoolSize, tcpWorkSecret)
-> frpc prewarms idle tcp work connections
-> each work conn completes tcp.work.hello / optional TLS / tcp.work.register / tcp.work.ready

public tcp accepted on frps
-> frps picks the work connection with the fewest active streams
-> frps sends stream.open on that work connection
-> frpc dials local tcp target
-> frpc sends stream.opened(status=ok)
-> both sides exchange stream.data for this streamId
-> receiver sends stream.pause / stream.resume when its buffer crosses watermarks
-> each side sends stream.close(half=1) after local EOF
-> both directions closed: frps releases the stream slot, connection stays in the pool
-> the same work connection keeps carrying other streams
```

- 只有读写错误、协议错误、热重载冻结、session replacement 或服务端 shutdown 才摘除 work 连接，此时该连接上的所有流一起失败。
- 本地目标拨号失败时，`frpc` 回复 `stream.opened(status=error)`，只影响这一条流，work 连接继续可用。

## 10. UDP 会话协议

## 10.1 `udp.open`

用途：

- `frps` 在首次看到某个公网 UDP 会话时，通知 `frpc` 建立对应的本地 UDP 会话上下文。

头字段要求：

- `requestId` 必须非 `0`。
- `streamId` 必须为 `frps` 为该 UDP 会话分配的 `sessionId`。

body：

| 顺序 | 字段 | 类型 | 说明 |
| --- | --- | --- | --- |
| 1 | `tunnelId` | `u32` | 来自当前已确认配置快照的 wire tunnel id |
| 2 | `remotePort` | `u16` | 公网访问的 `frps` 端口 |
| 3 | `clientAddr` | `SockAddr` | 公网访问者地址 |
| 4 | `idleTimeoutMs` | `u32` | UDP 会话空闲超时 |

## 10.2 `udp.data`

用途：

- 在某个 UDP 会话上转发单个原始数据报。

头字段要求：

- `requestId` 固定为 `0`。
- `streamId` 填对应 `sessionId`。
- body 为一个完整 datagram 的原始字节。

规则如下：

- 一个 `udp.data` 帧恰好对应一个 UDP datagram。
- 首版不对 datagram 再做额外切片；如果单个数据报超过上限，发送方必须丢弃并记录错误。
- `frpc` 依据 `sessionId` 找到对应的本地 UDP 会话，把 body 原样写给本地目标。

## 10.3 `udp.close`

用途：

- 关闭某个 UDP 会话。

头字段要求：

- `requestId` 固定为 `0`。
- `streamId` 填对应 `sessionId`。

body：

| 顺序 | 字段 | 类型 | 说明 |
| --- | --- | --- | --- |
| 1 | `reasonCode` | `u16` | 关闭原因 |
| 2 | `initiator` | `u8` | `1=frps`，`2=frpc` |
| 3 | `message` | `shortstr` | 可为空 |

## 10.4 UDP 时序

```text
frps receives first public datagram
-> frps allocates sessionId
-> frps sends udp.open
-> frps sends udp.data
-> frpc forwards datagram to local udp target
-> local response returns to frpc
-> frpc sends udp.data back with same sessionId
-> idle timeout or error
-> either side sends udp.close
```

## 10.5 UDP 生命周期约定

- `frps` 是 UDP session 生命周期的唯一裁决方：`sessionId` 由 `frps` 分配，空闲超时也由 `frps` 判断并下发 `udp.close`。
- `frpc` 不做本地 idle timeout 判断；只有在收到 `udp.close`、发生本地不可恢复错误，或底层控制连接结束时才释放本地 UDP session。
- `udp.open.remotePort` 始终表示该 UDP session 首次命中的真实公网端口；对 range tunnel，`frpc` 也按 `offset = remotePort - remoteStart` 计算本地目标端口。
- 对 UDP range，`frps` 必须按 `tunnelId + remotePort + public client addr` 识别 session；单端口只是该规则中 `remotePort` 固定不变的特例。
- `idleTimeoutMs` 的语义是“距离最后一次成功转发 datagram 已经空闲多久”，不是固定 `30s` 轮询窗口。
- 只要该 session 有任一路径的数据成功转发，`frps` 就必须立即刷新该 session 的活跃时间；也就是最新 datagram 发完后重新开始计算空闲时间。
- 实现可以用周期性 sweep 来检查超时，但行为语义必须等价于“按最后一次活动时间计算空闲时长”；因此实际清理可以发生在阈值附近，而不要求精确绑定某个独立定时器。

## 11. 事件与错误协议

## 11.1 `event.report`

用途：

- `frpc` 上报关键运行事件，便于 `frps` 记录日志并在 WebUI 可见。

头字段要求：

- `requestId` 固定为 `0`。
- `streamId` 通常为 `0`；若事件明确归属某个 `streamId`，可以填对应值。

body：

| 顺序 | 字段 | 类型 | 说明 |
| --- | --- | --- | --- |
| 1 | `eventUnixMs` | `unixMs` | 事件时间 |
| 2 | `level` | `u8` | `1=info`，`2=warn`，`3=error` |
| 3 | `category` | `u8` | `1=auth`，`2=config`，`3=stream`，`4=udp`，`5=runtime` |
| 4 | `eventCode` | `u16` | 事件码 |
| 5 | `relatedTunnelId` | `u32` | 无关联时为 `0` |
| 6 | `relatedStreamId` | `u32` | 无关联时为 `0` |
| 7 | `message` | `shortstr` | 可为空 |

## 11.2 `error`

用途：

- 传递通用错误，通常用于连接级协议错误或请求失败。

头字段要求：

- 请求失败时，`requestId` 应尽量回填触发它的请求 ID。
- 若错误与某个逻辑流相关，`streamId` 填对应值；否则填 `0`。

body：

| 顺序 | 字段 | 类型 | 说明 |
| --- | --- | --- | --- |
| 1 | `errorCode` | `u16` | 错误码 |
| 2 | `retryable` | `bool` | 是否建议重试 |
| 3 | `message` | `shortstr` | 可为空 |

## 11.3 错误码

| code | 名称 |
| --- | --- |
| `1001` | `protocol_invalid_length` |
| `1002` | `protocol_unknown_type` |
| `1003` | `protocol_invalid_version` |
| `1004` | `protocol_invalid_flags` |
| `1005` | `protocol_bad_body` |
| `1101` | `auth_invalid_client` |
| `1102` | `auth_denied_by_ip` |
| `1103` | `auth_group_disabled` |
| `1104` | `auth_challenge_expired` |
| `1105` | `auth_challenge_replayed` |
| `1107` | `auth_client_limit_reached` |
| `1108` | `auth_session_not_found` |
| `1110` | `auth_failed` |
| `1111` | `auth_work_failed` |
| `1201` | `config_apply_failed` |
| `1301` | `stream_tunnel_not_found` |
| `1302` | `stream_local_dial_failed` |
| `1303` | `stream_not_found` |
| `1401` | `udp_session_not_found` |

`1001 protocol_invalid_length` 主要用于日志、指标和连接关闭原因归类；当最外层长度前缀非法时，不要求在线上发送 `error` 帧。

`1107 auth_client_limit_reached` 当前固定语义：

- 发生在同一 `proxy_group` 已有不同 `client_id` 的 `frpc` 在线时。
- 相同 `client_id` 完成认证后的重连会原子接管旧 session，不返回 `1107`。
- 服务端返回 `error(retryable=false)` 后立即关闭连接。
- 错误消息应尽量带当前在线 `frpc` 的 `ip:port`，便于诊断。

`1110 auth_failed` 是控制连接登录的统一失败码：

- token 无效、过期、连接或 `client_id` 绑定不匹配、分组不存在、proof 不匹配都返回该码。
- 错误消息固定为 `login failed`；服务端在写错误前随机等待 `[auth_fail_delay_min, auth_fail_delay_max]`。
- 客户端登录阶段读取超时固定为 15 秒，覆盖服务端允许的最大失败延迟。

`1111 auth_work_failed` 是 worker 连接握手的统一失败码：

- `tcp.work.hello` 的 `session_id` 不存在，以及 `tcp.work.register` 的 work secret 不匹配，都返回该码和固定消息 `tcp work auth failed`。
- 不区分两种失败，避免通过 worker 连接枚举控制会话。
- work secret 比较使用常量时间实现。

## 11.4 关闭原因码

| code | 名称 |
| --- | --- |
| `1` | `eof` |
| `2` | `local_dial_failed` |
| `3` | `read_error` |
| `4` | `write_error` |
| `5` | `admin_terminated` |
| `6` | `client_offline` |
| `7` | `server_shutdown` |
| `8` | `idle_timeout` |
| `9` | `protocol_error` |

## 11.5 错误处理规则

- 传输层 framing 错误，例如长度非法、长度前缀读取失败、合法长度但整帧 body 因 EOF/超时未收满，必须立即关闭底层连接，不发送业务层 `error` 帧。
- 业务协议错误，例如头字段非法、未知版本、保留位非零、body 解码失败，发生在完整业务帧已收齐之后；此时应尽量发送 `error`，随后关闭底层连接。若发送 `error` 本身失败，则直接关闭连接。
- 逻辑流错误，例如本地拨号失败、UDP 会话找不到，只关闭对应 `streamId` 或 `sessionId`，不应直接打断整条底层连接。
- 登录阶段的业务错误发送 `error` 后应立即关闭底层连接。

## 12. 并发与顺序语义

- 同一条 `connection` 上允许多个 `streamId` 并发复用。
- 每个 `streamId` 的数据顺序必须在发送侧保持 FIFO。
- 不同 `streamId` 之间的发送顺序不做全局保证。
- `config.push` 与 `stream.open` 可以并发存在，但 `frpc` 在处理某个 `stream.open` 时，必须使用它收到并确认的最新配置快照。
- 发送队列实现上必须保证控制帧优先级高于数据帧。

## 13. 实现边界建议

代码分三层：

- `pkg/transport`：只负责 `[4-byte length][frame]` 的读写、最大长度校验、读超时和非法长度快速断连；不认识业务头，也不决定读缓冲尺寸。
- `pkg/protocol`：负责 `12` 字节业务头、二进制 body 编解码、错误码和时序约束。
- `pkg/framebuf`：按业务 body 档位池化读取业务帧，唯一同时知道业务头长度和读缓冲档位的一层。

这样可以把“包边界”与“业务消息”分开实现，避免未来调整业务协议时把底层分包逻辑一起改坏。
