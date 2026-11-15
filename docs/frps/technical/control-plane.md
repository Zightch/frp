# frps 控制面技术设计

## 当前包边界

当前控制面只保留一个稳定入口：`frps/internal/control`。这个根包面向
`internal/app` 和 `internal/api`，职责已经收敛到 facade：`Options`、`Server`、
`NewServer`、生命周期方法、运行态刷新、观测查询，以及控制面 TLS 配置入口都通过
type alias / wrapper 暴露。

`frps/internal/controlv2` 已经删除。新增控制面能力必须回到 `control` 这条主线，
通过子包逐层拆分，而不是继续形成双轨实现。

当前包边界如下：

- `control/protocol/*`：frpc 控制连接的 frame IO、错误回复、transport/auth handshake、dispatch、config sync、heartbeat、stream 和 UDP frame 语义。
- `control/session/*`：纯会话状态机、agent、supervisor 和 action executor 接口。
- `control/runtime/*`：具体运行态状态、listener 启停、TCP/UDP 数据面、runtime scan、recovery、conflict、issues 和观测投影。
- `control/domain/*`：`GroupRuntime`、`ConfigSnapshot`、desired/applied snapshot 转换、tunnel helper 和版本语义。
- `control/repo/*`：SQL 查询、row decode、持久化配置到 domain runtime model 的投影。
- `control/wiring/*`：业务拼装层，组合 repo、protocol、session、runtime、observer、scanner，并承载白盒场景测试。
- 根 `control`：只保留 app/api 稳定入口和兼容 alias，不承载业务拼装实现。

根包后续不应直接实现 frame handler、listener serve loop、runtime scan 算法或
recovery 策略。现在根包只有 `facade.go`，实际协议、session、runtime 和拼装逻辑由子包承载。
发现循环依赖时，优先下沉 domain model 或提取更小 capability，不用 `any` 或 placeholder type 扩大边界。

## 状态所有权

当前控制面只有一条会话事实链路：

- `control/runtime/state.ConcreteSessionState` 持有单个 session 的控制状态、desired/applied/pending 配置、恢复模式、listener、TCP stream 和 UDP session。
- `control/session` 只表达纯状态机、事件和 agent 执行，不保存另一份运行态副本。
- `control/session/supervisor` 负责 session agent、group slot、session 注册和事件分发，不再维护独立的 `stateBySession` 投影缓存。
- `control/wiring/sessionState` 只是拼装层薄包装，用于把 `ConcreteSessionState` 接到连接、写锁、frame IO 和 runtime executor。
- 读侧投影统一从状态所有者生成：`ProjectedSessionState` 给 session/supervisor 使用，`RuntimeObservedConfig` 给 runtime snapshot/index 使用。

因此，新增状态字段时应先判断它属于控制状态、配置状态还是具体运行态资源；除非只是适配外部接口，否则不应在 `wiring`、`supervisor` 或 observe 层再建平行字段。

## Runtime Capability 边界

`control/runtime.RuntimeOperator` 聚合接口已经删除。scan、recovery、listener start
和数据面现在通过小能力接口接入 `control/wiring` 拼装层；新增 runtime 依赖必须继续落到小 capability，
不能重新引入跨扫描、恢复、listener、serve、repo、scheduler 的大接口。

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
8. 统一失败路径先随机等待 `[auth_fail_delay_min, auth_fail_delay_max]`，再返回 `1110 auth_failed`
9. proof 正确后判断分组禁用（`1103`）
10. 以 `group_id + client_id + session_id` 认领单 `proxy_group` 单客户端槽位
11. 该分组的槽位已被占用时返回 `1107 auth_client_limit_reached`，错误消息尽量携带当前在线 `frpc` 的 `ip:port`，并立即结束登录；不区分 `client_id`
12. 旧会话退出时释放本组槽位，之后的新登录才能认领；不同 `proxy_group` 的槽位互相独立
13. 返回 `server.hello` 并下发首次 `config.push`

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

使用边界：

- 首次登录与在线热重载复用同一快照路径
- `config.ack` 成功后才启动或重启 listener
- 管理面写库成功且命中运行态字段时，如果 `proxy_group` 在线，会触发整组补推

`repo` 只负责把 SQL row decode 为 domain runtime model；根 `control` 通过
facade 暴露 app/api 需要的稳定 API，`wiring` 通过 alias 连接 repo、bind 和 runtime。
持久化模型、wire snapshot 和 runtime state 的转换不应回流到 app/api 层。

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

当前未监听轮询与刷新路径已经确定为统一恢复编排：

- 运行态问题记录在 `control/runtime.IssueStore`
- 在线 session 和 group slot 由 `control/session/supervisor` 管理
- listener、TCP stream、UDP session 和恢复模式由 `ConcreteSessionState` 管理
- 轮询恢复和 `RefreshGroup()` 共用同一套恢复语义

## 当前 TLS 边界

控制端口 `7000` 只有一个全局传输模式，控制连接和 worker 连接共用。

- 全局 `frpc_tls` 入口证书启用时，`frps` 在接受连接后立即完成 TLS 服务端握手，之后才读取 `transport.client_hello` 或 `tcp.work.hello`
- 未启用时所有连接保持明文
- `frpc --tls` 必须与服务端状态一致；不一致时在传输层直接失败，不发送 `1053` / `1054` 业务错误帧
- 服务端证书来源于 `certificate_asset_usages.frpc_tls`
- TLS 状态变更只影响新建连接，已建立的连接继续使用原传输

相关设计见 [../design/certificate-binding.md](../design/certificate-binding.md)。
