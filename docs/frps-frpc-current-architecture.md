# frps / frpc 当前代码架构图

本文根据当前代码实现绘制，不包含尚未实现的设计目标。代码现状以 `2026-11-14` 的工作区为准。

## 1. 总体运行拓扑

当前已完整跑通的主链路是：

```text
Python 外网客户端 <-> frps <-> frpc <-> Python 内网主机
```

```mermaid
flowchart LR
    Web[浏览器 WebUI] -->|HTTP / 可选 HTTPS| API[frps management api]
    API <-->|CRUD proxy_groups / tunnels / rate policies / certificates / settings| DB[(SQLite / MySQL)]

    Frpc[frpc] -->|TCP control connection / 可选全局 TLS| Control[frps control server]
    Control -->|LoadGroupRuntimeByClientID| DB
    Control -->|transport hello / auth.challenge / server.hello / config.push / udp frames| Frpc
    Frpc -->|tcp work pool| WorkPool[frps tcp work registry]

    External[Python 外网客户端] -->|TCP connect remote_start| Public[frps TCP tunnel listener]
    Public -->|public connection| WorkPool
    WorkPool -->|stream.open / stream.opened| Frpc
    Frpc -->|net.Dial local_host:local_start| Internal[Python 内网主机]
    Public <-->|stream.data / stream.close over shared work conn| Frpc
    Internal <-->|stream.data / stream.close over shared work conn| Frpc
    Public -->|response bytes| External
```

核心边界：

- `frps` 同进程内同时运行管理面 HTTP 服务和 `frpc` 控制连接服务。
- `frps` 的公网隧道监听器由控制会话在收到 `config.ack` 后启动；**listener 是否真正 bind 成功是运行态唯一事实来源**，不再有启动期端口矩阵或跨组冲突预判。
- `frpc` 通过 `--server`、`--key` 和可选的 `--tls` 启动，不保存复杂隧道配置。
- TCP 数据面已经从 `control connection` 摘离：
  - `control connection` 只负责登录、心跳、配置同步、UDP 和少量控制消息
  - `tcp work connection` 负责 TCP 建链和后续 `stream.data` / `stream.close` 中继；同一条连接按 `streamId` 并发承载多条流，流结束后只释放该流槽位
  - `frpc` 登录后会按 `server.hello` 预热固定数量的 `tcp work connection`（默认 `32`）
- UDP 当前已经具备 `frps` 公网 listener、控制帧桥接、`frpc` 本地 UDP 转发、`frps` 侧空闲清理，以及 Python happy path / idle cleanup e2e。

## 2. frps 进程内架构

```mermaid
flowchart TB
    Main[cmd/frps/main.go] --> Config[internal/config Load + Validate]
    Main --> Logging[internal/logging New]
    Main --> App[internal/app App.Run]

    App --> DBInit[internal/app database.go openDatabase]
    App --> Schema[internal/dbschema Ensure]
    DBInit --> Store[internal/storage SQL]
    Schema --> Store
    Store --> DB[(SQLite / MySQL)]

    App --> Timeouts[internal/settings/timeouts]
    App --> CertRuntime[internal/certassets Runtime]
    App --> Network[internal/system NetworkSnapshotService]

    App --> API[internal/api Server]
    App --> ControlFacade[internal/control facade]
    ControlFacade --> Control[internal/control/wiring Server]

    API --> WebUI[configured webui.dist_dir static assets]
    API --> GroupConfig[internal/api/groupconfig]
    API --> RatePolicy[internal/api/ratepolicy]
    API --> CertAssetsAPI[internal/api/certassets]
    API --> SettingsAPI[internal/api/settings entry certificates + timeouts]
    API --> DiagnosticsAPI[internal/api/diagnostics]
    GroupConfig --> Store
    RatePolicy --> Store
    CertAssetsAPI --> CertRuntime
    SettingsAPI --> EntryCerts[internal/settings/entrycerts]
    SettingsAPI --> Timeouts
    DiagnosticsAPI --> Diagnostics[internal/diagnostics]

    App --> Diagnostics
    Diagnostics --> Stats[internal/system stats]
    Diagnostics --> Capture[internal/diagnostics capture + records]
    Capture --> Tap[pkg/tap pcap]
    Capture --> Store

    Control --> Repo[control/repo SQLRepository]
    Repo --> Store
    Control --> ControlProtocol[control/protocol handshake / auth / frame / config]
    Control --> Session[control/session supervisor / agent / state machine]
    Control --> Runtime[control/runtime scan / retry / recovery / serve]
    Runtime --> RuntimeState[control/runtime/state ConcreteSessionState]
    Runtime --> Bind[control/bind listener factory]
    Runtime --> Domain[control/domain/runtime snapshot model]

    ControlProtocol --> Protocol[frps/pkg/protocol]
    Runtime --> Protocol
    ControlProtocol --> Transport[frps/pkg/transport]
    Control --> TLSCerts[internal/tlscerts entry certificate selection]
    API --> TLSCerts
    App --> CertRefresh[internal/app cert_refresh.go]
```

主要职责：

- `cmd/frps/main.go`：零参数启动，固定读取当前工作目录下的 `data/config.json`，加载配置和日志，启动 `app.App`。
- `internal/app`：按顺序初始化认证管理器、数据库、超时设置、证书资产运行时、本机网络快照，再并发启动管理面、控制面和证书校验刷新循环。
- `internal/dbschema`：同时提供 SQLite / MySQL 建表语句和严格的表结构校验；启动时只校验当前代码依赖的业务表，额外残留表不参与业务关系，不做 schema 迁移兼容。
- `internal/api`：根包只保留认证、健康检查、系统信息、WebUI 静态托管和子路由装配；业务按 `groupconfig`、`ratepolicy`、`certassets`、`settings`、`diagnostics` 分包。
- `internal/control`：根包只保留 app/api 稳定 facade；实际业务由 `wiring` 拼装 `protocol`、`session`、`runtime`、`domain/runtime`、`repo` 和 `bind` 子包。`ConcreteSessionState` 是单 session 控制状态、desired/applied/pending 配置、listener、TCP stream、UDP session 和恢复模式的状态所有者；`session/supervisor` 只负责 group slot、agent 生命周期和事件分发。
- `internal/control/runtime`：负责监听器启动、失败重试、巡检恢复和数据面 serve；`TunnelRetryTracker` 按隧道做指数退避。
- `internal/settings`：`entrycerts` 管理全局入口证书绑定（WebUI HTTPS、控制端口 TLS），`timeouts` 管理可持久化的超时设置和变更历史。
- `internal/certassets` + `internal/tlscerts`：证书资产生命周期与按 SNI / usage 的证书选择规则。
- `internal/system`：本机网卡 / IP 快照，端口占用进程查询（Windows `iphlpapi`，Linux `/proc`），以及 CPU / 内存 / 网卡字节计数采集（Linux `/proc`，Windows `GetSystemTimes` / `GlobalMemoryStatusEx` / `MibIfRow2`）。
- `internal/diagnostics`：每秒读取一次宿主指标和运行时连接快照，算连接速率与两分钟历史；管理抓包记录和抓包文件。
- `pkg/tap`：连接旁路 sink 和 pcap 序列化；链路类型 `101`，IPv4 / IPv6 与 TCP / UDP 头由连接两端地址合成。
- `internal/storage`：包装已打开的 `*sql.DB` / `*sql.Tx`，提供统一查询、执行、事务接口。
- `pkg/protocol`：定义业务帧、消息类型、错误码、隧道结构和编解码，并承接跨端共享纯规则 `ComputeAuthProof`（HMAC-SHA512）。
- `pkg/streamflow`：提供单流单方向的接收缓冲和暂停闸门，供两端 work connection mux 共用。
- `pkg/transport`：只负责帧定界，定义 4 字节长度前缀的读长度、读帧体、写帧、超时和最大帧限制；不认识业务头。
- `pkg/framebuf`：按业务 body 档位池化读取业务帧（`64 B` 到 `64 KiB` 九档，实际缓冲为档位加 `protocol.HeaderLen`），供两端 work connection mux 共用；传输层与业务格式的分界在这一层。
- `pkg/ratepolicy`：令牌桶实现，供 `frps` 数据面执行限速。
- `pkg/observe`：各层 `ObserveState()` 返回的观测态 DTO，属于生产代码的对外投影。
- `pkg/testsupport`：只保留断言 / 不变量辅助（`InvariantCheckInput`、`InvariantViolation`、`CloneObservedState`），对 `pkg/observe` 做类型别名；`pkg/transport/transporttest` 承接 `ScriptedFrameIO` 假 FrameIO；`internal/control/bind/bindtest` 承接可编排的 `ScriptedListenerFactory` 假 listener 世界；`internal/testhooks` 承接故障注入。三者都只被测试和 `cmd/stabilitymatrix` 调度，不进入 `cmd/frps` / `cmd/frpc` 的依赖图。

## 3. frpc 进程内架构

```mermaid
flowchart TB
    Main[cmd/frpc/main.go] --> Flags[--server / --key / --tls / --version]
    Main --> Config[internal/config Config.Validate]
    Config --> Key[ParseKey client_id + client_secret]
    Main --> Client[internal/client Client.Run]

    Client --> Reconnect[runOnce retry with exponential backoff]
    Reconnect --> Dial[dial frps control server]
    Dial --> Login[transport hello / optional TLS / auth]
    Login --> Session[runSession]

    Session --> ReadLoop[readLoop]
    Session --> Heartbeat[heartbeatLoop]
    Session --> WorkPool[maintain tcp work pool]

    ReadLoop --> ConfigPush[applyConfigPush]
    ReadLoop --> UDP[handle udp.*]

    WorkPool --> WorkDial[dial tcp work connection]
    WorkDial --> WorkHello[tcp.work.* handshake]
    WorkHello --> StreamOpen[handle stream.open on work conn]

    ConfigPush --> Snapshot[session snapshot]
    StreamOpen --> Target[localTarget tunnel lookup]
    Target --> LocalDial[net.DialTimeout local target]
    LocalDial --> LocalStream[localStream registry]
    LocalStream --> Relay[stream.data / stream.close local <-> work conn]

    Login --> Protocol[frps/pkg/protocol]
    ReadLoop --> Protocol
    Heartbeat --> Protocol
    Client --> Transport[frps/pkg/transport]
    Client --> Observe[frps/pkg/observe]
```

主要职责：

- `cmd/frpc/main.go`：接收 `--server`、`--key`、`--tls` 和 `--version`，日志级别通过 `FRPC_LOG_LEVEL` 控制。
- `internal/config`：校验 server 地址，按固定长度解析 `key` 为 `client_id` 和 `client_secret`。
- `internal/client.Client`：连接 `frps`、登录、失败后固定 `5s` 重试（一次性定时器，不退避），启动读循环和心跳循环；`ObserveState()` 返回 `pkg/observe` 观测态。
- `sessionState`：保存配置快照、活跃本地 TCP / UDP 运行态、心跳间隔、已确认配置版本、恢复模式和写锁。
- `targets.go`：统一 tunnel 查找、本地 target 解析和 range 端口换算。
- `work_conn.go` / `work_pool.go` / `tcp_work_pool.go`：承接 `tcp work connection` 的建连、注册和池化。
- `work_conn_mux.go` / `tcp_work_runtime.go` / `tcp_bridge.go`：承接连接级读分发、`stream.open` 建链、按 `streamId` 的每流缓冲与 `stream.pause` / `stream.resume` 停走。
- `udp_bridge.go`：承接 UDP session 的本地桥接逻辑。
- `runtime_info.go`：提供主机名、OS、架构等登录期运行时信息。

## 4. 登录和配置下发时序

```mermaid
sequenceDiagram
    participant C as frpc
    participant S as frps control.Server
    participant R as SQLRepository
    participant D as Database

    opt 控制端口启用全局 TLS（frpc_tls 入口证书）
        C->>S: TLS handshake
    end
    C->>S: transport.client_hello(client_id)
    C->>S: auth.begin(client_id, client metadata)
    S->>C: auth.challenge(salt, token)   # 无条件下发，不查数据库
    C->>C: client_secret_hash = sha256(client_secret)
    C->>C: proof = HMAC-SHA512(client_secret_hash, salt)
    C->>S: auth.finish(token, proof)
    S->>S: verify token
    S->>R: LoadGroupRuntimeByClientID(client_id)
    R->>D: SELECT proxy_groups
    R->>D: SELECT tunnels
    S->>S: verify proof; 失败则随机延迟后返回 1110
    S->>S: ClaimAuthenticatedGroupSlot(group_id, session_id, client_id)
    alt slot available or same client_id reconnect
        S->>S: replace stale session when client_id matches
        S->>S: AttachSession(desired runtime)
        S->>C: server.hello(session_id, heartbeat interval, tcp work config)
        S->>C: config.push(config_version, tunnels)
        C->>C: replace runtime snapshot
        C->>S: config.ack(config_version)
        C->>S: prewarm tcp work pool
        S->>S: ensureTunnelListeners
    else occupied by another client_id
        S->>C: error(1107, retryable=false, current online frpc ip:port)
    end
```

实际代码约束：

- 数据库保存的是 `client_id` 和 `client_secret_hash`，不会保存 `key` 原文。
- `transport.client_hello` 必须在 `auth.begin` 前到达；服务端只记录 `client_id`，此阶段不查分组、不升级 TLS。
- challenge 阶段不查数据库；token 无效、分组不存在和 proof 错误统一返回 `1110 auth_failed`，并在 `auth_fail_delay_min_ms .. auth_fail_delay_max_ms` 间随机延迟。
- 控制端口 TLS 由全局 `frpc_tls` 入口证书决定，握手发生在首帧之前；`frpc --tls` 与服务端状态不一致时在传输层直接失败。
- `frps` 内存中的 `groupSlots` 固定表示每个 `proxy_group` 只有一个已登录客户端槽位；槽位被占用时第二条登录一律收到 `1107 auth_client_limit_reached`，相同 `client_id` 也不例外。
- `ClaimAuthenticatedGroupSlot` 先于 `AttachSession`，`AttachSession` 只接受已持有槽位的 session；旧会话退出时 `ReleaseGroupSlot` 释放槽位，之后重连才能登录。
- 该拒绝错误当前会尽量携带当前在线 `frpc` 的 `ip:port`，便于直接定位占用者。
- 槽位判定只发生在 proof 校验通过之后：key 错误一律按 `1110 auth_failed` 拒绝，不会进入槽位检查，因此也无法用错误 key 探测某个分组是否在线。
- 管理面命中运行态字段且 `proxy_group` 在线时，会复用现有 `config.push / config.ack` 主动推进整组热重载。
- 数据库当前只承担持久化配置层；`LoadGroupRuntime` 会在登录时把 `proxy_groups` / `tunnels` / 限速绑定投影成 `GroupRuntime` / `ConfigSnapshot`，之后 `frps` / `frpc` 只消费内存快照。

## 5. 公网监听与数据面

```mermaid
sequenceDiagram
    participant E as Python 外网客户端
    participant L as frps TCP listener
    participant S as frps session
    participant W as frps tcp work pool
    participant C as frpc work conn
    participant I as Python 内网主机

    E->>L: connect(remote_start)
    L->>S: preparePublicStreamOpen
    S->>W: acquire tcp work conn with fewest active streams (tcp_work_acquire_wait)
    W->>C: stream.open(tunnel_id, remote_port)
    C->>C: lookup tunnel snapshot
    C->>I: net.Dial(local_host:local_port)
    C->>W: stream.opened(status)

    par public to local
        E->>L: request bytes
        L->>C: stream.data
        C->>I: raw bytes
    and local to public
        I->>C: response bytes
        C->>L: stream.data
        L->>E: response bytes
    end

    E-->>L: EOF or close
    L->>C: stream.close(half)
    C-->>I: CloseWrite
    I-->>C: EOF or close
    C->>L: stream.close(half)
    W-->>W: release stream slot; work conn stays registered
```

当前实际数据面边界：

- `frps` 会为 `enabled` 的 TCP 单端口 / range 隧道，以及 `enabled` 的 UDP 单端口 / range 隧道启动公网 listener；`config.ack` 之后才启动。
- listener 绑定失败直接记录真实 bind 错误，隧道状态只保留 `启用 / 禁用 / 异常`；异常原因会带上占用端口的进程名和 PID，同 PID 标注“本进程”。
- 巡检 `runtime_scan_poll` 到达时对未监听隧道重新绑定；`TunnelRetryTracker` 以 `runtime_scan_poll` 为基准做指数退避，上限 1 分钟；配置版本变化立即重置退避。
- `frps` 当前不会再把 TCP 业务字节写回 `control connection`；`control connection` 上只剩 `config.push/config.ack`、heartbeat、UDP 和少量错误帧。
- `frps` 为每个在线 session 维护 `tcp work connection` 连接集合；公网 TCP accept 先选一条活跃流最少的连接，拿不到就直接关闭该公网连接，不保留悬挂 stream。单连接并发流不设上限。
- 每条流在两个方向各有一个接收缓冲；达到 `512 KiB` 高水位时发 `stream.pause`，排水到 `256 KiB` 低水位时发 `stream.resume`；暂停超过 `5 分钟` 按中止语义关闭该流。
- 单端口 TCP / UDP 隧道在 `frps` 数据面执行限速策略，`frpc` 不执行限速，`config.push` 不下发限速字段。
- `frps` 在中继路径上按方向累加连接字节数：TCP 两个方向各一个计数器，UDP 按数据报 payload 长度累加；计数只用于管理面展示，不参与转发判定。
- 诊断面按 1 秒读取一次运行时连接快照，用相邻两次计数差计算每条连接、每条隧道和每个分组的吞吐。
- 抓包只在 `frps` 进程内完成：中继读取到的 payload 复制给挂在该连接上的 sink，由 `pkg/tap` 序列化成 pcap 后经 gzip 写入 `capture.dir`；不引入抓包库，也不调用 `tcpdump`。
- `frps` 能把公网 UDP datagram 按 `tunnelId + remotePort + 公网客户端地址` 绑定到 `sessionId`，并向 `frpc` 顺序发送 `udp.open` / `udp.data`，同时接收 `udp.data` 回写公网客户端。
- `frps` 是 UDP session 生命周期的唯一裁决方；按 `udp_idle_ms` 和 `udp_idle_sweep_ms` 清理空闲会话并下发 `udp.close`。
- TCP / UDP range 都按 `offset = remotePort - remoteStart` 计算目标本地端口。

## 6. 数据库模型关系

```mermaid
erDiagram
    proxy_groups ||--o{ tunnels : owns
    tunnels ||--o| rate_policy_bindings : binds
    rate_policies ||--o{ rate_policy_bindings : applies
    certificate_assets ||--o{ certificate_asset_relations : parent_of
    certificate_assets ||--o{ certificate_asset_usages : bound_as

    proxy_groups {
        integer id
        text name
        text client_id
        text client_secret_hash
        text effective_ip
        integer enabled
        text created_at
        text updated_at
    }

    tunnels {
        integer id
        integer group_id
        text name
        text protocol
        text remote_type
        integer remote_start
        integer remote_end
        text local_host
        integer local_start
        integer local_end
        integer enabled
        text created_at
        text updated_at
    }

    rate_policies {
        integer id
        text name
        text mode
        integer downlink_bps
        integer uplink_bps
        text created_at
        text updated_at
    }

    rate_policy_bindings {
        integer id
        integer rate_policy_id
        integer tunnel_id
        text created_at
        text updated_at
    }

    certificate_assets {
        integer id
        text name
        text remark
        text source
        text asset_type
        text format_type
        text crt
        text crt_hash
        text key
        text created_at
        text updated_at
    }

    certificate_asset_relations {
        integer id
        integer child_asset_id
        integer parent_asset_id
        text relation_type
        text created_at
        text updated_at
    }

    certificate_asset_usages {
        integer id
        text usage_type
        integer asset_id
        text created_at
        text updated_at
    }

    timeout_settings {
        integer id
        integer control_read_ms
        integer control_write_ms
        integer control_challenge_ttl_ms
        integer heartbeat_interval_ms
        integer tcp_work_acquire_wait_ms
        integer udp_idle_ms
        integer udp_idle_sweep_ms
        integer runtime_scan_poll_ms
        integer network_snapshot_poll_ms
        integer cert_validate_interval_ms
        integer management_reload_ms
        integer shutdown_ms
        integer http_read_header_ms
        integer auth_fail_delay_min_ms
        integer auth_fail_delay_max_ms
    }

    timeout_settings_history {
        integer id
        integer version
        text before_json
        text created_at
    }

    capture_records {
        integer id
        integer group_id
        text group_name
        integer tunnel_id
        text tunnel_name
        text protocol
        text connection_kind
        integer connection_id
        text client_addr
        text format
        text status
        text file_name
        integer packet_count
        integer byte_count
        text error
        text started_at
        text stopped_at
    }
```

说明：

- 关系图表达的是当前代码中的逻辑关联，schema 中未声明外键约束。
- `proxy_groups`、`tunnels`、`rate_policies`、`rate_policy_bindings`、`certificate_assets`、`certificate_asset_relations`、`certificate_asset_usages`、`timeout_settings`、`timeout_settings_history`、`capture_records` 是当前正式 schema 的全部业务表。
- 证书资产通过 `certificate_asset_usages` 绑定到全局入口用途（`webui_https`、`frpc_tls`），通过 `certificate_asset_relations` 表达签发链。
- `capture_records` 只保存抓包任务元数据；抓包文件写在 `capture.dir`，删除记录时连带删除文件。
- 启动时只校验这些表的列 / 类型 / 可空性 / 主键 / 索引签名；任何不一致直接拒绝启动，不做迁移兼容。
- `frps/data/config.json` 等配置文件与 HTTP / 控制面报文只使用已声明字段，未知字段忽略；已知字段类型不符仍然拒绝。

## 7. 源码依据

- `frps/cmd/frps/main.go`
- `frps/internal/app/{app,database,network,observe,timeouts,cert_refresh,entry_certificates}.go`
- `frps/internal/dbschema/schema.go`
- `frps/internal/api/{server,webui,auth,system}.go`
- `frps/internal/api/groupconfig/`
- `frps/internal/api/ratepolicy/`
- `frps/internal/api/certassets/`
- `frps/internal/api/settings/{entry_certificates,timeouts}.go`
- `frps/internal/api/diagnostics/`
- `frps/internal/diagnostics/`
- `frps/internal/control/facade.go`
- `frps/internal/control/wiring/{server,auth,refresh,runtime_executor,data_plane_adapter,diagnostics}.go`
- `frps/internal/control/protocol/`
- `frps/internal/control/session/`
- `frps/internal/control/session/supervisor/supervisor.go`
- `frps/internal/control/runtime/{scan,retry,recovery}.go`
- `frps/internal/control/runtime/listener/`
- `frps/internal/control/runtime/serve/{tcp,udp}/`
- `frps/internal/control/runtime/state/types.go`
- `frps/internal/control/bind/`
- `frps/internal/control/repo/`
- `frps/internal/certassets/`
- `frps/internal/tlscerts/select.go`
- `frps/internal/settings/entrycerts/`
- `frps/internal/settings/timeouts/`
- `frps/internal/system/{network_snapshot,port_owner,stats_linux,stats_windows}.go`
- `frps/pkg/protocol/{protocol,messages,codec*}.go`
- `frps/pkg/streamflow/`
- `frps/pkg/transport/transport.go`
- `frps/pkg/framebuf/`
- `frps/pkg/ratepolicy/`
- `frps/pkg/observe/types.go`
- `frps/pkg/tap/`
- `frps/pkg/testsupport/invariants.go`
- `frps/pkg/transport/transporttest/scripted_frame_io.go`
- `frps/internal/control/bind/bindtest/`
- `frpc/cmd/frpc/main.go`
- `frpc/internal/config/config.go`
- `frpc/internal/client/{client,login,session,targets}.go`
- `frpc/internal/client/{tcp_bridge,udp_bridge,work_conn_mux}.go`
- `frpc/internal/client/{reconnect,config_push_validation,remote_error}.go`
