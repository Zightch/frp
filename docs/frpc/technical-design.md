# frpc 技术设计

## 1. 设计目标

当前 `frpc` 的技术目标只有三条：

- 保持启动和配置面极简。
- 按配置执行 `frps` 下发的 TCP/UDP 转发。
- 在断线后自动恢复，不引入额外状态系统。

## 2. 当前模块设计

### 2.1 `cmd/frpc`

- 读取 `--server`、`--key`、`--version`
- 校验配置
- 初始化日志
- 处理 `Ctrl+C`

### 2.2 `internal/config`

负责：

- 校验 `server`
- 校验 `key` 长度和字符集
- 把 `key` 解析为：
  - `ClientID [16]byte`
  - `ClientSecret [32]byte`

当前 `key` 解析规则固定为：

- 总长度必须是 `96` 个 hex 字符
- 必须全为小写

### 2.3 `internal/client`

当前已按职责拆成：

- `client.go`
  - `Run`
  - `runOnce`
  - `runSession`
  - 通用帧读写
- `login.go`
  - 登录握手
  - 首次 `config.push` 应用
- `session.go`
  - `sessionState`
  - `readLoop`
  - `heartbeatLoop`
- `work_conn.go`
  - `tcp work connection` 建连与握手
- `work_pool.go`
  - work pool 维持与补池
- `tcp_work_pool.go`
  - work conn 连接集合（多流共享，无 idle / busy 之分）
- `tcp_work_runtime.go`
  - work conn 上的 `stream.open` 建链和 `stream.data` / `stream.close` 中继
- `targets.go`
  - tunnel 查找
  - TCP/UDP 共用端口偏移换算
- `tcp_bridge.go`
  - 本地 TCP stream registry 和建链辅助
- `udp_bridge.go`
  - `udp.*`
- `runtime_info.go`
  - 主机名
  - OS
  - 架构

## 3. 控制连接设计

### 3.1 登录

当前登录流程：

```text
connect
opt 带 --tls
   -> TLS client handshake
end
-> transport.client_hello(client_id)
-> auth.begin(client_id, runtime info)
<- auth.challenge(salt, token)
-> auth.finish(token, HMAC-SHA512(client_secret_hash, salt))
<- server.hello
<- config.push
-> config.ack
```

当前关键点：

- `client_secret_hash = sha256(client_secret)`
- challenge proof 通过 `protocol.ComputeAuthProof` 计算，算法为 HMAC-SHA512
- `--tls` 表示客户端按 TLS 连接控制端口，必须与服务端全局 `frpc_tls` 状态一致
- TLS 握手发生在发送任何业务帧之前；控制连接和 worker 连接使用同一模式
- 模式错配在传输层直接失败，不发送 `1053/1054` 业务错误帧；TLS 证书和协议错误保留原始错误
- 登录阶段读取超时固定为 `15s`；其他控制帧仍使用 `5s` 默认读超时
- 登录成功后立刻应用首次配置
- 相同 `client_id` 重连时，`frps` 会在 `auth.finish` 后接管尚未清理的旧 session
- 同 `proxy_group` 如果已有不同 `client_id` 的在线 `frpc`，`frps` 会返回 `1107 auth_client_limit_reached`
- 该错误当前固定 `retryable=false`，并在消息里携带当前在线 `frpc` 的 `ip:port`
- `frpc` 收到这类非重试远端错误后按冲突退避等待 `30s` 到 `60s` 重试，不退出进程

### 3.2 会话状态

当前 `sessionState` 保存：

- 心跳间隔
- 读超时
- 写锁
- request id 计数器
- 已确认配置版本
- 活跃 stream 数
- 活跃 UDP session 数
- 当前配置快照
- 活跃本地 TCP stream 映射
- 活跃 UDP session 映射

当前没有：

- 本地配置持久化
- 复杂状态机
- 独立事件总线

### 3.3 心跳

当前 `heartbeatLoop` 周期发送：

- `clientUnixMs`
- `activeStreams`
- `activeUDPSessions`
- `lastAckedConfigVersion`

读超时使用：

```text
max(3 * heartbeat_interval, 5s)
```

## 4. 配置快照设计

当前 `frpc` 只维护运行时快照，不落盘。

收到 `config.push` 后当前行为：

1. 解析完整快照
2. 对比旧快照和新快照，形成新增 / 删除 / 替换分类，供日志和本地清理使用
3. 关闭当前 `proxy_group` 全部活动本地 TCP stream
4. 关闭当前 `proxy_group` 全部活动本地 UDP session
5. 原子替换 `sessionState.snapshot`
6. 返回 `config.ack`
7. 更新 `lastAckedConfigVersion`

当前边界：

- 配置会在登录阶段和同一控制连接后续在线热重载阶段重复接收，仍只消费整组完整快照
- 服务端会按“整组冻结 + 整组全量重建”推进热重载，因此 `frpc` 首版不要求保留未受影响 tunnel 的活动本地连接
- `config.ack` 只能表示“本地清理和运行态替换已经完成”，不能表示“先答应，后异步切换”
- tunnel 名称和端口映射字段都属于当前执行快照的一部分；它们会参与热重载对比，并直接影响 `frpc` 日志

### 4.1 当前在线整组配置热重载规则

当前已固定为下面的行为：

- `frpc` 登录完成后仍可能再次收到新的 `config.push`；每次仍然是整组完整快照，而不是单 tunnel 增量事件
- `frpc` 会在本地对比旧快照和新快照，识别哪些 tunnel 是新增、删除或替换
- 首版仍按整组冻结处理，不承诺保留旧连接；本地活跃 TCP/UDP 运行态会在返回 `config.ack(status=ok)` 前先全部清理

当前时序固定为：

1. 收到新的整组 `config.push`。
2. 对比旧快照和新快照，形成新增 / 删除 / 替换分类，供本地清理和后续日志使用。
3. 关闭当前 `proxy_group` 全部活动本地 TCP stream。
4. 关闭当前 `proxy_group` 全部活动本地 UDP session。
5. 原子替换当前运行态快照。
6. 返回 `config.ack(status=ok)`。

端口范围在 `frpc` 侧的热重载判定固定为“按 tunnel 整体替换”：

- 只要 `remoteStart / remoteEnd / localStart / localEnd` 之一变化，就不能把该 range tunnel 当成“部分不变”。
- 例如旧配置 `1000-2000 -> 3000-4000` 改成新配置 `1500-2500 -> 3000-4000` 时，`1500-2000` 虽然仍位于新旧公网范围交集，但由于 `offset = remotePort - remoteStart` 的基准变化，该交集上的 `localPort` 计算结果也会整体变化，因此必须视为整 tunnel 替换。

## 5. TCP 设计

当前 TCP bridge 设计：

```text
server.hello -> tcp work pool target
-> prewarm tcp work connections
-> tcp.work.* handshake
-> stream.open on one work conn
-> 按 tunnelId + remotePort 解析本地目标
-> net.DialTimeout(local target)
-> stream.opened
-> same work conn carries stream.data / stream.close
-> both directions half-closed, release this stream slot; work conn stays registered
-> work conn closes only on error / reload / reconnect
```

当前错误路径：

- tunnel 不存在
- tunnel 协议不匹配
- tunnel 已禁用
- 本地拨号失败
- 本地读写失败
- work pool 暂时没有可分配的 work conn

每个活跃本地 stream 保存一个 `net.Conn` 和一个流控状态：上行接收缓冲（跨水位回 `stream.pause` / `stream.resume`）和下行暂停闸门（收到 `stream.pause` 时停读本地连接）。数据面承载体是共享的 work conn，按 `streamId` 区分。

### 5.1 work pool 补池节流

`workPoolLoop` 是唯一允许发起 work 连接拨号的驱动，补池遵循三条约束：

- **失败退避**：连续补池失败按 `250ms -> 500ms -> 1s -> ... -> 30s` 退避，同一轮冷却期内的并发失败只让退避上涨一级，避免一次并发补池（最多 64 条）把退避直接推到上限。
- **单次触发**：冷却期内的唤醒信号会被丢弃（`drainWake`），一次失败只允许触发一次重试，不再出现“失败即补池”的零延迟重入。
- **退避清零**：只有一条 work 连接真正成功承载过一条流（对端回 `stream.opened(status=ok)`）才清零退避；握手成功但立刻被对端关闭仍算故障。

补池失败按错误类型分两类：

- 瞬时错误（连接被拒、超时、EOF、reset）：只做退避，继续补池。
- 会话内不可自愈错误（TLS 证书校验失败、`retryable=false` 的远端错误）：`workPoolLoop` 直接返回错误，`runSession` 结束当前会话，由 `Run` 重新登录并重新握手。这条升级路径是必需的：证书轮换后老的控制连接仍然存活，如果只在池内重试，客户端会停在“会话健康 + 全部补池失败”的僵持状态里无限握手。


## 6. UDP 设计

当前 UDP bridge 设计：

```text
udp.open
-> 按 tunnelId + remotePort 解析本地目标
-> net.DialUDP(local target)
-> udp.data 写本地
-> 本地回包后用同一 sessionId 发回 frps
-> udp.close 结束会话
```

当前固定语义：

- `sessionId` 由 `frps` 分配
- `frpc` 不做本地 idle timer
- 只在下面几种情况释放本地 UDP session：
  - 收到 `udp.close`
  - 本地不可恢复读写错误
  - 控制连接结束

## 7. 范围映射设计

TCP/UDP 共用同一套端口换算：

```text
offset = remotePort - remoteStart
localPort = localStart + offset
```

`frpc` 只依赖：

- 当前快照中的 `tunnelId`
- `stream.open.remotePort`
- `udp.open.remotePort`

不依赖 listener 创建顺序，也不依赖额外的子 tunnel id。

## 8. 重连设计

当前重连策略：

- 普通失败从 `1s` 起翻倍，上限 `60s`，每次在 `[delay/2, delay]` 内取 jitter
- 同一分组已有实例在线时等待 `30s` 到 `60s`
- TLS 证书、协议版本和不带 retryable 标记的远端错误等待 `5min` 到 `5min30s`，日志标记需要人工处理
- 登录成功后清零普通失败退避
- 每次 attempt 输出序号、类别、等待时长、下次最早时间和错误；同一轮仍只记录一次“重连 frps 中...”
- 登录错误不再直接退出进程

断线后当前会：

- 关闭控制连接
- 关闭所有本地 TCP stream
- 关闭所有本地 UDP session
- 按失败类别等待后重连

## 9. 当前扩展边界

后续如果继续扩展，必须保持下面边界：

- ACL、限速、抓包仍放在 `frps`，不要下沉到 `frpc`
- 本地配置持久化不是当前默认方向
- 如果以后补在线热更新，应在当前快照替换机制上扩展，而不是新增第二套配置来源
- 如果以后补更复杂 UDP 策略，仍要维持“`frps` 是生命周期裁决方”的主边界
