# frpc 技术设计

## 1. 项目原则与设计目标

### 1.1 项目原则

`frpc` 的行为由三条底线决定，它们优先于任何「更快、更安静、更省」的优化。三条分别约束：谁能保持在线、日志写什么、断线后多久回来。

#### 稳定性：登录成功后，这条会话就是唯一的事实

规则：同一 `proxy_group` 同时只允许一条在线会话。槽位被占用时，第二条登录——包括相同 `client_id` 的重连——一律拿到 `1107 auth_client_limit_reached`，不顶替、不抢占。

场景：`frpc` A 已经登录，正在把公网流量转发到内网服务；同 key 的 `frpc` B 启动（误部署、双开、旧服务没停）。如果允许 B 顶替 A，A 上所有 TCP 流和 UDP 会话会被立刻掐断，后端看到的是半截连接；紧接着 A 重新登录又顶掉 B，两个实例进入互相踢的循环，每轮断一次流。

原因：`frpc` 一旦登录，就可能有真实业务挂在上面。顶替式设计让「谁在线」变成随机的，故障现象是随机的断流；拒绝第二条登录让结果可预测——先来的继续跑，后来的明确报错，由人决定停哪个。

代价：旧会话掉线后，槽位要等服务端发现连接失效（控制连接关闭或读超时）才释放，这段时间重连会拿到 `1107`。这是用短暂的重连延迟换长期会话稳定。

判断：任何「后来者优先」「按时间戳选新会话」的改动都违反这条。

#### 信息密度：日志回答「现在怎么样」，不回答「试了几次」

规则：常规级别只输出状态变化和需要人处理的事。一次断线只留一行「重连 frps 中...」；重试次数、等待时长、下次时间、单次握手细节、补池失败全部进 `--debug`。

场景：`frps` 维护两小时。按每次重试一条 INFO，日志会涨到上千行，「登录成功」「隧道异常」这些真正要看的内容被淹掉；这些行除了证明客户端还在重试，不提供任何可操作信息。

原因：常驻客户端的日志是给人看的，不是给重试循环看的。进程还在、还在重试，这件事本身不需要每次都说；需要细节的人会加 `--debug`。

判断：新增一条日志前先问——正常运行时它能让读日志的人做什么决定？答不上来就放 `--debug`。

#### 及时性：`frps` 回来之后，第一秒就要连上

规则：控制会话失败后固定 `5s` 重试，不退避、不抖动。每次失败起一个一次性定时器，到期再试；连接成功即结束，下次断线重新从 `5s` 开始。`work` 连接是次等连接，允许退避，失败也不影响控制会话。

场景：`frps` 重启或网络恢复。如果控制连接已经退避到 `60s`，即使服务端早就好了，也要再等一分钟才能恢复转发。`work` 连接只决定新建 TCP 流能不能马上建出来，不影响已经在跑的流，因此退避的代价可以接受。

原因：控制连接是唯一的会话通道，它断着，所有隧道都不工作。重试间隔应该由「服务端多快能恢复」决定，而不是由「失败了几次」决定。固定 `5s` 的代价只是失败期间每 5 秒一次拨号，对被拒绝的连接可以忽略。

判断：任何给控制连接加指数退避、随机抖动或「连续失败后延长间隔」的改动都违反这条；`work` 连接不在约束范围内。

### 1.2 设计目标

当前 `frpc` 的技术目标只有三条：

- 保持启动和配置面极简。
- 按配置执行 `frps` 下发的 TCP/UDP 转发。
- 在断线后自动恢复，不引入额外状态系统。

## 2. 当前模块设计

### 2.1 `cmd/frpc`

- 读取 `--server`、`--key`、`--tls`、`--debug`、`--version`
- 调用 `config.Validate` 校验配置并取得解析后的凭据
- 初始化日志
- 处理 `Ctrl+C`

### 2.2 `internal/config`

负责：

- 校验 `server`：合法 `host:port`，host 非空，端口 1–65535
- 校验 `key` 长度和字符集
- 把 `key` 解析为：
  - `ClientID [16]byte`
  - `ClientSecret [32]byte`

当前 `key` 解析规则固定为：

- 总长度必须是 `96` 个 hex 字符
- 必须全为小写

`Config.Validate` 是配置校验的唯一入口，同时返回解析后的 `Credentials`。`Client.Run` 直接使用这份凭据，不再二次校验或解析 `key`。

### 2.3 `internal/client`

当前已按职责拆成：

- `client.go`
  - `Run`
  - `runOnce`
  - `runSession`
  - 通用帧读写
  - `config.push` 应用与 `config.ack`
- `login.go`
  - 登录握手
  - 首次 `config.push` 应用
- `session.go`
  - `sessionState`
  - `readLoop`
  - `heartbeatLoop`
  - 快照替换与新旧快照对比
- `work_conn.go`
  - `tcp work connection` 建连与握手
- `work_conn_mux.go`
  - 使用共享的 `streamflow.Mux` 管理工作连接和流表
  - 处理 `stream.open`，拨号期间收到中止时取消本地拨号
  - 回报建链结果并执行双向中继，由 `streamflow.Stream.DrainTo` 处理接收方向的半关闭
- `work_pool.go`
  - work pool 维持与补池
- `work_pool_retry.go`
  - 补池失败退避
  - 不可自愈错误判定
- `tcp_work_pool.go`
  - work conn 连接集合（多流共享，无 idle / busy 之分）
- `stream_registry.go`
  - 本地 TCP stream 注册表
  - `prepareLocalTCPStream` 建链辅助
  - 本地 stream 关闭
- `targets.go`
  - tunnel 查找
  - 本地目标解析
- `udp_bridge.go`
  - `udp.*`
- `config_push_validation.go`
  - `config.push` 结构与字段校验
- `remote_error.go`
  - 远端 `error` 帧解析
  - 是否可重试的判定
- `reconnect.go`
  - 固定 `5s` 重连间隔
- `runtime_info.go`
  - 主机名
  - OS
  - 架构
- `logging.go`
  - 日志输出
  - 重连状态记录

共享协议、流控、传输和数据面读缓冲复用 `frps/pkg/protocol`、`frps/pkg/streamflow`、`frps/pkg/transport` 与 `frps/pkg/framebuf`。

## 3. 控制连接设计

### 3.1 登录

登录报文与时序见 [协议 §6.4](../protocol.md#64-authfinish)、[§6.6](../protocol.md#66-登录时序)。`frpc` 侧的职责是：

- 从 `key` 取得 `client_id` 和 `client_secret`
- 计算 `client_secret_hash = sha256(client_secret)`
- 通过 `protocol.ComputeAuthProof` 计算 challenge proof，算法为 HMAC-SHA512
- 带 `--tls` 时，TLS handshake 在 `transport.client_hello` 之前完成；work 连接同样在 `tcp.work.hello` 之前完成 TLS
- 控制连接和 worker 连接使用同一 TLS 模式；模式错配在传输层直接失败，不发送业务错误帧；TLS 证书和协议错误保留原始错误
- 登录阶段读取超时固定为 `15s`；其他控制帧使用 `5s` 默认读超时
- 收到 `server.hello` 后创建 `sessionState`，写入 `sessionID`、心跳间隔和 TCP work pool 参数
- 随后应用首次 `config.push` 并回 `config.ack`
- 同一 `proxy_group` 同时只允许一条在线会话：槽位被占用时，第二条登录（包括相同 `client_id` 的重连）一律返回 `1107 auth_client_limit_reached`
- 该错误固定 `retryable=false`，消息携带当前在线 `frpc` 的 `ip:port`；`frpc` 收到后不退出进程
- 任何控制会话失败（含 `1107`）后固定 `5s` 重试，不退避、不抖动
- 旧会话退出时释放槽位，之后重连才能登录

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

当前约束：

- 配置会在登录阶段和同一控制连接后续在线热重载阶段重复接收，每次都只消费整组完整快照
- 本地清理和运行态替换完成后才返回 `config.ack(status=ok)`，不会先答应再异步切换
- tunnel 名称和端口映射字段都属于当前执行快照的一部分；它们会参与热重载对比，并直接影响 `frpc` 日志
- 服务端侧的整组热重载规则和范围变更判定见 [协议 §8.3.1](../protocol.md#831-在线整组热重载约定)、[§8.4.1](../protocol.md#841-范围变更在热重载中的判定)

## 5. TCP 设计

当前 TCP bridge 设计：

```text
server.hello -> tcp work pool target
-> prewarm tcp work connections
-> tcp.work.* handshake
-> stream.open on one work conn
-> 按 tunnelId + remotePort 解析本地目标
-> DialContext(local target)，流中止时取消拨号
-> stream.opened
-> same work conn carries stream.data / stream.close
-> both directions half-closed, release this stream slot; work conn stays registered
-> work conn closes on connection failure / reload / reconnect
```

当前错误路径：

- tunnel 不存在
- tunnel 协议不匹配
- tunnel 已禁用
- 本地拨号失败
- 本地读写失败或暂停超时，只中止当前流
- work pool 暂时没有可分配的 work conn

每个活跃本地 stream 保存一个 `net.Conn` 和一个流控状态：下行接收缓冲（跨水位回 `stream.pause` / `stream.resume`）和上行暂停判断（收到 `stream.pause` 时停读本地连接）。数据面承载体是共享的 work conn，按 `streamId` 区分。方向定义与 `docs/frps/design/rate-policy.md` §10 一致：下行 = 公网客户端 → 本地服务，上行 = 本地服务 → 公网客户端。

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

生命周期规则见 [协议 §10.5](../protocol.md#105-udp-生命周期约定)。

## 7. 范围映射设计

TCP/UDP 共用同一套端口换算，规则见 [协议 §8.4](../protocol.md#84-端口范围执行约定)。

`frpc` 只依赖：

- 当前快照中的 `tunnelId`
- `stream.open.remotePort`
- `udp.open.remotePort`

它按消息里的实际 `remotePort` 计算本地端口，不依赖 listener 创建顺序，也不依赖额外的子 tunnel id。

## 8. 重连设计

当前重连策略（控制会话按项目原则的「及时性」处理，`work` 连接按次等连接处理）：

- 失败后固定等待 `5s`：每次失败起一个一次性定时器，触发后重试，失败再起一个；不退避、不并发
- 一次断线只输出一行「重连 frps 中...」；attempt 序号、等待时长、下次最早时间和错误都只在 `--debug` 下输出
- 连接成功后状态复位，下次断线重新输出一行
- 登录错误不直接退出进程

断线后当前会：

- 关闭控制连接
- 关闭所有本地 TCP stream
- 关闭所有本地 UDP session
- 固定等待 `5s` 后重连

## 9. 当前职责范围

- ACL、限速、抓包都在 `frps` 执行，`frpc` 不实现。
- `frpc` 不做本地配置持久化，只有当前运行时快照一套配置来源。
- 在线热更新只使用当前整组快照替换机制，没有第二套配置来源。
- UDP 会话生命周期由 `frps` 裁决，`frpc` 不做本地 idle timer。
