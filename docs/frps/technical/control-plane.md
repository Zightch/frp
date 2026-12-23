# frps 控制面技术设计

## 当前包边界

`frps/internal/control` 根目录不提供 Go 入口。`internal/app` 直接 import
`internal/control/wiring`，由 `wiring.NewServer` 组装控制面 server；`internal/api`
通过 app 注入的接口访问运行态。

当前包边界如下：

- `control/protocol/*`：frpc 控制连接的 frame IO、错误回复、transport/auth handshake、dispatch、config sync、heartbeat、stream 和 UDP frame 语义。
- `control/session/*`：纯会话状态机、agent、supervisor 和 action executor 接口。
- `control/runtime/*`：具体运行态状态、listener 启停、TCP/UDP 数据面、runtime scan、recovery、conflict、issues 和观测投影。
- `control/domain/*`：`GroupRuntime`、`ConfigSnapshot`、desired/applied snapshot 转换、tunnel helper 和版本语义。
- `control/repo/*`：SQL 查询、row decode、持久化配置到 domain runtime model 的投影。
- `control/bind/*`：listener 绑定 seam，供 runtime listener 启停和测试脚本共用。
- `control/wiring/*`：业务拼装层，组合 repo、protocol、session、runtime、observer、scanner，并承载白盒场景测试；直接使用 `controlrepo` / `controlbind` 类型。

新增控制面能力放在对应子包。发现循环依赖时，优先下沉 domain model 或提取更小 capability，不用 `any` 或 placeholder type 扩大边界。

## 状态所有权

当前控制面只有一条会话事实链路：

- `control/runtime/state.ConcreteSessionState` 持有单个 session 的控制状态、分组身份、listener、TCP stream 和 UDP session；desired/applied/pending 配置统一存放在 `Control`（配置唯一来源），Group、Pending、Recovery 按需从 `Control` 派生，不另存快照副本。
- `control/session` 只表达纯状态机、事件和 agent 执行，不保存另一份运行态副本。
- `control/session/supervisor` 负责 session agent、group slot、session 注册和事件分发，不维护独立的 `stateBySession` 投影缓存。
- `control/wiring/sessionState` 只是拼装层薄包装，用于把 `ConcreteSessionState` 接到连接、写锁、frame IO 和 runtime executor。
- 读侧投影统一从状态所有者生成：`ProjectedSessionState` 给 session/supervisor 使用，`RuntimeObservedConfig` 给 runtime snapshot/index 使用。

因此，新增状态字段时应先判断它属于控制状态、配置状态还是具体运行态资源；除非只是适配外部接口，否则不应在 `wiring`、`supervisor` 或 observe 层再建平行字段。

## Runtime Capability 边界

scan、recovery、listener start 和数据面通过小能力接口接入 `control/wiring` 拼装层；
新增 runtime 依赖落在小 capability，不引入跨扫描、恢复、listener、serve、repo、scheduler 的大接口。

当前主要 capability 包括：

- `RuntimeReadiness`
- `RuntimeIssueWriter`
- `RuntimeIPResolver`
- `ListenerStarter`
- `RuntimeListenerProbe`
- `RuntimeActiveSessionFinder`
- `RuntimeActiveGroupProvider`
- `RuntimeSnapshotProvider`
- `RuntimeSessionStateProvider`
- `RuntimeSessionEventDispatcher`
- `RuntimeAuditedRecoveryRequester`
- `RuntimeDesiredUpdater`
- `RuntimeExecutorProvider`
- `RuntimeScannedSessionRecoveryDeps`
- `RuntimeAuditedSessionRecoveryDeps`
- `RuntimeScanCoordinator`
- `RuntimeRepositoryProvider`
- `RuntimeLoggerProvider`
- `RuntimeSchedulerProvider`
- `RuntimeClockProvider`
- `RuntimeServeContextFactory`
- `RuntimeDataPlaneServicer`
- `RuntimeStartPlannerDeps`
- `RuntimeStartApplyDeps`
- `RuntimeScannerDeps`
- `RuntimeStartDeps`
- `RuntimeServeDeps`

这些 capability 已经成为实际业务边界：scan 只依赖 `RuntimeScannerDeps`，listener start
通过 `RuntimeStartDeps` 计划和应用，TCP/UDP 数据面只依赖 `RuntimeServeDeps`，
audited recovery 只依赖 session registry / executor provider 能力。

## Protocol Frame IO

控制连接的帧读写细节已经下沉到 `control/protocol/frameio`：

- 构造服务端 `transport.FrameContext`
- 按 timeout 读取并解析 `protocol.Frame`
- marshal 并写出 `protocol.Frame`
- 通过 `frameio.Writer` 给上层提供最小写帧接口

`control/wiring` 保留 `readFrame` / `writeFrame` 等适配方法来连接握手、auth、
session loop 和 runtime IO。session 写锁仍在 wiring 的 session 适配层持有，锁内
只委托 `frameio.Writer` 写帧；runtime IO 仍先检查 config version 和 runtime 锁，
再委托同一个 writer。

## Protocol Errors

协议错误回复和连接关闭原因映射下沉到 `control/protocol/errors`：

- `ReplyProtocolError`
- `ReplyError`
- `WriteError`
- `ConnectionDetails`
- `IsExpectedConnectionClose`
- `ConnectionReason`

该包只依赖最小 `FrameWriter` 接口，不依赖 `Server` 或 `sessionState`。错误
回复可以复用 control frame 写锁，也能在后续 handshake/auth/dispatch 子包中直接使用。

## 传输层

- `pkg/transport` 负责长度前缀收发
- `pkg/protocol` 负责业务帧解析
- `pkg/framebuf` 负责按业务 body 档位池化读取业务帧
超时不在 `config.json` 中配置，统一来自数据库 `timeout_settings`，由 WebUI「系统设置 → 超时设置」热更新。默认值：

- 读写超时 `5s`
- challenge TTL `30s`
- heartbeat 间隔 `15s`

会话读超时在认证时按当时的值计算一次并固定到会话：

```text
max(3 * heartbeat_interval, control_read)
```

已有会话不会因设置变化而重新计算，因为 `frpc` 仍按登录时下发的间隔发送心跳。

## 当前登录握手

`frpc` 登录监听口是代理端口，由 `control_listen_addr` 配置，默认端口为 `7000`。控制端口只有一个统一的传输模式，由全局 `frpc_tls` 入口证书是否启用决定；启用时 TLS 握手发生在任何业务帧之前：

```text
if 控制端口启用 TLS:
    TLS handshake
frpc -> transport.client_hello(client_id)
frpc -> auth.begin(client_id, metadata)
frps -> auth.challenge(salt, token)          # 不查数据库
frpc -> auth.finish(token, proof)
frps -> resolve proxy_group + verify proof
if failed:
    frps -> error(1110 auth_failed)          # 先随机延迟 2-5 秒
frps -> server.hello
frps -> config.push
frpc -> config.ack
frps -> start listeners
```

服务端登录阶段当前会做：

1. 按全局 `frpc_tls` 状态决定是否在接受连接后立即完成 TLS 服务端握手；未启用时保持明文
2. 读取 `transport.client_hello`，只记录 `client_id`，不查分组
3. 读取 `auth.begin`，并校验其中 `client_id` 与 hello 一致
4. 无条件签发自包含 challenge token；token 绑定连接、`client_id`、salt 和过期时间
5. 读取 `auth.finish`，常量时间校验 token 签名、过期和绑定关系
6. 按 `client_id` 读取 `GroupRuntime`；不存在时统一失败
7. 使用数据库中的 `client_secret_hash` 和 challenge `salt` 计算 HMAC-SHA512，常量时间比较 proof
8. 统一失败路径先随机等待 `[auth_fail_delay_min, auth_fail_delay_max]`，再返回 `1110 auth_failed`，不暴露 `client_id` 是否存在
9. proof 正确后判断分组禁用（`1103`）
10. 以 `group_id + client_id + session_id` 认领单 `proxy_group` 单客户端槽位
11. 该分组的槽位已被占用时返回 `1107 auth_client_limit_reached`，错误消息尽量携带当前在线 `frpc` 的 `ip:port`，并立即结束登录；不区分 `client_id`
12. 旧会话退出时释放本组槽位，之后的新登录才能认领；不同 `proxy_group` 的槽位互相独立
13. 返回 `server.hello` 并下发首次 `config.push`

challenge token 是自包含的不透明字节串，布局固定为：

| 字段 | 类型 |
| --- | --- |
| version | `u8`，当前为 `1` |
| expiresAtMs | `u64` big-endian |
| connectionID | `[8]byte` |
| clientID | `[16]byte` |
| salt | `[16]byte` |
| mac | HMAC-SHA256（32 字节） |

客户端把 token 当不透明字节串原样回传，不解析字段。proof 和 work secret 的比较都使用常量时间实现。

## 运行态巡检与重试

控制面启动时不扫描端口。隧道监听只在 `config.ack` 后由 `frpc` 会话启动，监听结果只来自真实 `bind`。

`runtime_scan_poll` 每轮检查启用但未监听的隧道：

- 配置快照与当前会话一致时，按隧道退避请求重新绑定。基础等待等于 `runtime_scan_poll`，每次失败翻倍，上限 60 秒。
- 配置快照不一致时立即请求恢复，不受退避限制。
- 监听成功后清除该隧道的退避状态。
- 巡检本身不 `bind` 端口，不预判组内或组间冲突。

`effective_ip` 无法解析时，巡检把原因写入该组所有启用隧道的运行态问题，并让这些隧道下一轮立即可重试。

## `ConfigSnapshot`

当前 `ConfigSnapshot` 定义在 `control/domain/runtime`，由仓储层投影生成：

- `Version`
- `GeneratedAtMs`
- `Tunnels`

`Tunnels` 每项包含：

- `tunnelName`
- wire tunnel id
- `protocol`
- `tunnelFlags`
- `remoteStart` / `remoteEnd`
- `localHost`
- `localStart` / `localEnd`
- `revision`
- `ratePolicy`（本地运行态字段，编码 `config.push` 时剔除）

`config.push` 不下发 ACL、限速策略执行字段、抓包控制、反向代理配置和任何证书或私钥材料。限速策略和抓包只在 `frps` 本地运行态使用。

使用边界：

- 首次登录与在线热重载复用同一快照路径
- `config.ack` 成功后才启动或重启 listener
- 管理面写库成功且命中运行态字段时，如果 `proxy_group` 在线，会触发整组补推

`repo` 只负责把 SQL row decode 为 domain runtime model；`wiring` 直接使用 `controlrepo` / `controlbind` 类型完成拼装。持久化模型、wire snapshot 和 runtime state 的转换不回流到 app/api 层。

## 在线热重载

当前固定采用：

- 整组冻结
- 整组完整快照下发
- `ack` 后整组 listener 重建

关键规则：

- 同一 `proxy_group` 同一时刻只允许一个未确认的在线配置更新
- 如果上一版 `config.push` 仍未确认，又来了下一版变更，直接断开当前控制连接
- `config.ack` 超时或失败，也直接断开连接，交给 `frpc` 重连

## 运行态恢复

未监听轮询与刷新路径使用统一恢复编排：

- 启动后后台按 `runtime_scan_poll` 轮询“当前没有 listener 的启用 tunnel”。
- 对离线 `proxy_group`，只写入和清理 runtime issue。
- 对在线但只拉起部分 tunnel 的 `proxy_group`，在现有 session 上补启动缺失 tunnel。
- session 之前因 `effective_ip` 失效收到空配置时，先补发完整快照，等待 `config.ack`，再恢复 listener。
- 运行态问题记录在 `control/runtime.IssueStore`
- 在线 session 和 group slot 由 `control/session/supervisor` 管理
- listener、TCP stream 和 UDP session 由 `ConcreteSessionState` 管理；分组身份（ID / Name / Enabled / EffectiveIP / ClientSecretHash，不含配置快照）单独保存在 `identity` 中，Group、pending 组视图和恢复模式从 `Control` 的配置快照按需派生
- 轮询恢复和 `RefreshGroup()` 共用同一套恢复语义

## TCP 数据面

- listener 只在对应 `config.ack` 后启动。
- `frps` 为在线 session 维持 `tcp work connection` 池，每条连接可并发承载多条流。
- 公网连接进入后，`frps` 选择活跃流最少的连接，再分配 `streamId`；单连接并发流不设上限。
- `frps` 在该 work conn 上发送 `stream.open`，`frpc` 返回 `stream.opened`。
- 成功建链后，两个方向用 `stream.data` / `stream.close` 转发。
- 接收缓冲跨过水位时，接收方发 `stream.pause` / `stream.resume`，发送方停读该流的源连接，拥塞控制交还 TCP。
- 限速只在 `frps` 数据面执行，按 `streamId` 归属。
- 两个方向都正常半关闭后，释放这条流占用的并发槽位。
- 单流打开超时、中止、暂停超时或本地读写失败时，只关闭并释放当前流。共享 work 连接继续服务其他流。
- work 连接读写失败、连接级协议错误、reload、重连或 shutdown 时，摘除受影响的 work 连接并关闭其上的所有流。

## UDP 数据面

- 第一次看到某个公网会话时，`frps` 发送 `udp.open`；首包和后续包都通过 `udp.data` 转发。
- `sessionId` 由 `frps` 分配；会话按 `tunnelId + remotePort + public client addr` 识别。
- `frps` 按 `udp_idle_ms` 判断空闲、按 `udp_idle_sweep_ms` 周期 sweep，超时后删除会话并发送 `udp.close`。
- 每个 frps 进程用两级 LRU 分别跟踪全局及各隧道的活动顺序。范围隧道的所有端口共用一个会话上限。满载时先在达到上限的隧道中淘汰，再按需在全局淘汰。跳过传输中的会话，无法腾出位置时丢弃新来源的数据报。
- 回收时解除限速绑定，释放准入锁后经原控制连接通知 frpc 关闭本地会话。会话上限只在 frps 执行，不写入 `config.push`。
- 限速只在 `frps` 数据面执行，保持整包等待、不拆 datagram。数据体容量保持 64 KiB。
- 会话生命周期语义见 [协议文档 §10](../../protocol.md#10-udp-会话协议)。

## 连接计量

`frps` 在中继读取到数据时累加连接字节数：

- TCP 两个方向各一个计数器：客户端到后端、后端到客户端。
- UDP 按每个数据报的 payload 长度累加。
- 计数器挂在运行时 `Stream` / `UDPSession` 上，只被诊断面读取。
- 诊断面每秒读取一次运行时连接快照，用相邻两次计数差算出每条连接、每条隧道和每个分组的吞吐。
- 诊断面不使用“上行 / 下行”字样：`to_backend`（客户端到后端）显示为“送入后端”，`to_client`（后端到客户端）显示为“送回客户端”。方向定义见 [限速策略设计 §10](../design/rate-policy.md#10-上下行语义)。

## 抓包实现

抓包从 `frps` 自己的连接上取数据：

- 中继读取到 payload 时，如果该连接挂了抓包 sink，就复制一份交给 sink。
- sink 把两个方向的 payload 按到达顺序交给 `pkg/tap`，由它序列化成 pcap：链路类型 `101`，IPv4 / IPv6 和 TCP / UDP 头用连接两端地址与端口合成，序号按方向累加。
- 合成的两端固定为公网客户端地址（实际访问 `frps` 的源地址与端口）和隧道后端目标地址（`local_host` 加映射后的本地端口），不使用 `frps` 的公网监听地址。
- 写入时套一层 gzip，文件名为 `<id>-<分组>-<隧道>-<时间>.pcap.gz`，放在 `capture.dir`。
- 抓包不引入任何抓包库，也不调用 `tcpdump`；只覆盖 `frps` 转发的连接，不采集系统其他连接。

## 当前 TLS 边界

控制端口 `7000` 只有一个全局传输模式，控制连接和 worker 连接共用。

- 全局 `frpc_tls` 入口证书启用时，`frps` 在接受连接后立即完成 TLS 服务端握手，之后才读取 `transport.client_hello` 或 `tcp.work.hello`
- 未启用时所有连接保持明文
- `frpc --tls` 必须与服务端状态一致；不一致时在传输层直接失败，不发送 `1053` / `1054` 业务错误帧
- 服务端证书来源于 `certificate_asset_usages.frpc_tls`
- TLS 状态变更只影响新建连接，已建立的连接继续使用原传输

相关设计见 [../design/certificate-binding.md](../design/certificate-binding.md)。
