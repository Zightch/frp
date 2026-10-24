# frps / frpc 当前代码架构图

本文根据当前代码实现绘制，不包含尚未落地的设计目标。代码现状以 `2026-05-04` 的工作区为准。

## 1. 总体运行拓扑

当前已完整跑通的主链路是：

```text
Python 外网客户端 <-> frps <-> frpc <-> Python 内网主机
```

```mermaid
flowchart LR
    Web[浏览器 WebUI] -->|HTTP| API[frps management api]
    API <-->|CRUD proxy_groups / tunnels| DB[(SQLite / MySQL)]

    Frpc[frpc] -->|TCP control connection| Control[frps control server]
    Control -->|LoadGroupRuntime| DB
    Control -->|transport hello / auth.challenge / server.hello / config.push / udp frames| Frpc
    Frpc -->|tcp work pool| WorkPool[frps tcp work registry]

    External[Python 外网客户端] -->|TCP connect remote_start| Public[frps TCP tunnel listener]
    Public -->|public connection| WorkPool
    WorkPool -->|stream.open / stream.opened| Frpc
    Frpc -->|net.Dial local_host:local_start| Internal[Python 内网主机]
    Public <-->|raw relay over busy work conn| Frpc
    Internal <-->|raw relay over busy work conn| Frpc
    Public -->|response bytes| External
```

核心边界：

- `frps` 同进程内同时运行管理面 HTTP 服务和 `frpc` 控制连接服务。
- `frps` 的公网隧道监听器由控制会话在收到 `config.ack` 后启动。
- `frpc` 通过 `--server`、`--key` 和可选的 `--tls` 启动，不保存复杂隧道配置。
- 当前 TCP 数据面已经从 `control connection` 摘离：
  - `control connection` 只负责登录、心跳、配置同步、UDP 和少量控制消息
  - `tcp work connection` 负责 TCP 建链和后续 raw relay
  - `frpc` 登录后会按 `server.hello` 预热固定数量的 idle `tcp work connection`
- UDP 当前已经具备 `frps` 公网 listener、控制帧桥接、`frpc` 本地 UDP 转发、`frps` 侧空闲 `30s` cleanup，以及 Python happy path / idle cleanup e2e。

## 2. frps 进程内架构

```mermaid
flowchart TB
    Main[cmd/frps/main.go] --> Config[internal/config Load + Validate]
    Main --> Logging[internal/logging New]
    Main --> App[internal/app App.Run]

    App --> DBInit[internal/app database.go openDatabase]
    App --> Schema[internal/app schema.go ensureDatabaseSchema]
    DBInit --> Store[internal/storage SQL]
    Schema --> Store
    Store --> DB[(SQLite / MySQL)]

    App --> API[internal/api Server]
    App --> ControlFacade[internal/control facade]
    ControlFacade --> Control[internal/control/wiring Server]

    API --> WebUI[configured webui.dist_dir static assets]
    API --> Mgmt[managementService]
    Mgmt --> Store

    Control --> Repo[control/repo SQLRepository]
    Repo --> Store
    Control --> ControlProtocol[control/protocol handshake / auth / frame / config]
    Control --> Session[control/session supervisor / agent / state machine]
    Control --> Runtime[control/runtime scan / recovery / data plane]
    Runtime --> RuntimeState[control/runtime/state ConcreteSessionState]
    Runtime --> Bind[control/bind listener factory]
    Runtime --> Domain[control/domain/runtime snapshot model]

    ControlProtocol --> Protocol[frps/pkg/protocol]
    Runtime --> Protocol
    ControlProtocol --> Transport[frps/pkg/transport]
    API --> HTTP[net/http]
```

主要职责：

- `cmd/frps/main.go`：零参数启动，固定读取当前工作目录下的 `data/config.json`，加载配置和日志，启动 `app.App`。
- `internal/app`：打开数据库，执行当前必需表建表 / 校验，并并发启动管理面和控制面。
- `internal/api`：提供内嵌 WebUI、健康检查、`proxy_group` CRUD、隧道 CRUD、登录 `key` 重置。
- `internal/control`：根包只保留 app/api 稳定 facade；实际业务由 `wiring` 拼装 `protocol`、`session`、`runtime`、`domain/runtime`、`repo` 和 `bind` 子包。`ConcreteSessionState` 是单 session 控制状态、desired/applied/pending 配置、listener、TCP stream、UDP session 和恢复模式的状态所有者；`session/supervisor` 只负责 group slot、agent 生命周期和事件分发。
- `internal/storage`：包装已打开的 `*sql.DB` / `*sql.Tx`，提供统一查询、执行、事务接口。
- `pkg/protocol`：定义业务帧、消息类型、错误码、隧道结构和编解码，并承接当前唯一新增的跨端共享纯规则 `ComputeAuthProof`（HMAC-SHA512）。
- `pkg/transport`：定义 4 字节长度前缀帧读写、超时和最大帧限制。

## 3. frpc 进程内架构

```mermaid
flowchart TB
    Main[cmd/frpc/main.go] --> Flags[--server / --key / --tls]
    Main --> Config[internal/config Config.Validate]
    Config --> Key[ParseKey client_id + client_secret]
    Main --> Client[internal/client Client.Run]

    Client --> Reconnect[runOnce retry with backoff]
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
    LocalStream --> Relay[raw relay local <-> work conn]

    Login --> Protocol[frps/pkg/protocol]
    ReadLoop --> Protocol
    Heartbeat --> Protocol
    Client --> Transport[frps/pkg/transport]
```

主要职责：

- `cmd/frpc/main.go`：接收 `--server`、`--key` 和可选的 `--tls`，日志级别通过 `FRPC_LOG_LEVEL` 控制。
- `internal/config`：校验 server 地址，按固定长度解析 `key` 为 `client_id` 和 `client_secret`。
- `internal/client.Client`：连接 `frps`、登录、固定 `5s` 断线重连、启动读循环和心跳循环。
- `sessionState`：保存配置快照、活跃本地 TCP/UDP 运行态、心跳间隔、已确认配置版本和写锁。
- `targets.go`：统一 tunnel 查找、本地 target 解析和 range 端口换算。
- `work_conn.go` / `work_pool.go` / `tcp_work_pool.go`：承接 `tcp work connection` 的建连、注册和池化。
- `tcp_work_runtime.go` / `tcp_bridge.go`：承接 `stream.open` 建链和 busy work conn 上的 raw relay。
- `udp_bridge.go`：承接 UDP session 的本地桥接逻辑。
- `runtime_info.go`：提供主机名、OS、架构等登录期运行时信息。

## 4. 登录和配置下发时序

```mermaid
sequenceDiagram
    participant C as frpc
    participant S as frps control.Server
    participant R as SQLRepository
    participant D as Database

    opt 控制端口启用全局 TLS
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
    S->>S: claimGroupSlot(group_id, session_id, client_id)
    alt slot available or same client reconnect
        S->>S: replace stale session when client_id matches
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
- `frpc` 使用 `key` 中的 `client_secret` 计算 proof，`frps` 使用数据库中的 `client_secret_hash` 验证 proof。
- `HMAC-SHA512(client_secret_hash, salt)` 这条跨端共享纯规则固定收口到 `frps/pkg/protocol.ComputeAuthProof`。
- challenge 阶段不查数据库；token 无效、分组不存在和 proof 错误统一返回 `1110 auth_failed`，并在返回前随机延迟。
- 控制端口 TLS 由全局 `frpc_tls` 入口证书决定，握手发生在首帧之前；`frpc --tls` 与服务端状态不一致时在传输层直接失败。
- `frps` 内存中的 `groupSlots` 固定表示每个 `proxy_group` 只有一个已登录客户端槽位；相同 `client_id` 认证后的重连会原子接管残留 session，不同 `client_id` 才收到 `1107 auth_client_limit_reached`。
- 该拒绝错误当前会尽量携带当前在线 `frpc` 的 `ip:port`，便于直接定位占用者。
- 当前配置快照在首次登录和后续在线热重载阶段都会加载并下发；管理面命中运行态字段且 `proxy_group` 在线时，会复用现有 `config.push / config.ack` 主动推进整组热重载。
- 数据库当前只承担持久化配置层；`LoadGroupRuntime` 会在登录时把 `proxy_groups` / `tunnels` 投影成 `GroupRuntime` / `ConfigSnapshot`，之后 `frps` / `frpc` 只消费内存快照。
- 抓包相关控制当前未实现；如果后续引入，应属于运行时配置，不应再作为 `tunnels` 表列。

## 5. TCP 转发时序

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
    S->>W: acquire idle tcp work conn
    W->>C: stream.open(tunnel_id, remote_port)
    C->>C: lookup tunnel snapshot
    C->>I: net.Dial(local_host:local_port)
    C->>W: stream.opened(status)

    par public to local
        E->>L: request bytes
        L->>C: raw bytes over busy work conn
        C->>I: raw bytes
    and local to public
        I->>C: response bytes
        C->>L: raw bytes over busy work conn
        L->>E: response bytes
    end

    E-->>L: EOF or close
    C-->>I: EOF or close
    W-->>W: retire busy work conn
```

当前实际数据面边界：

- `frps` 会为 `enabled` 的 TCP 单端口 / range 隧道，以及 `enabled` 的 UDP 单端口 / range 隧道启动公网 listener。
- `frps` 当前不会再把 TCP 业务字节写回 `control connection`；`control connection` 上只剩 `config.push/config.ack`、heartbeat、UDP 和少量错误帧。
- `frps` 当前会为每个在线 session 维护 idle / busy `tcp work connection` 池；公网 TCP accept 时必须先拿到一条 idle work conn，拿不到就直接关闭该公网连接，不保留悬挂 stream。
- `frps` 当前已经能把公网 UDP datagram 按 `tunnelId + remotePort + 公网客户端地址` 绑定到 `sessionId`，并向 `frpc` 顺序发送 `udp.open` / `udp.data`，同时接收来自 `frpc` 的 `udp.data` 回写公网客户端。
- `frps` 是 UDP session 生命周期的唯一裁决方；当前会在公网收包和 `frpc` 回包时立即刷新 UDP session 活跃时间，并由后台短周期 sweep 按 `lastActive + timeout` 裁决空闲会话，在“最后一次成功双向转发后空闲约 `30s`”时删除本地 session、向 `frpc` 发送 `udp.close`。
- `frpc` 当前会在收到 `udp.open` 后按 `sessionId` 建立真实本地 `UDPConn`，收到 `udp.data` 后把 datagram 写到本地 UDP 服务，并由后台读循环把本地响应按同一 `sessionId` 回发给 `frps`。
- `frpc` 当前不做本地 idle timer；只有在收到 `udp.close`、发生本地不可恢复读写错误，或控制会话结束时才释放本地 UDP session。
- TCP/UDP range 当前都已经完成最小闭环：`config.ack` 后 `frps` 会按 `remoteStart..remoteEnd` 展开 TCP/UDP listener，并把实际命中的公网端口写入 `stream.open.remotePort` / `udp.open.remotePort`；`frpc` 则统一按 `offset = remotePort - remoteStart` 计算目标 `localPort`。`test/e2e_tcp_range.py`、`test/e2e_udp_range.py` 和 `test/e2e_udp_single.py` 持续覆盖 range 偏移、单端口不回退和 UDP idle cleanup。当前单端口 TCP / UDP 限速已经进入 `frps` 真实执行链路；隧道入口 ACL、抓包、在线观测等能力仍未进入真实执行链路。

## 6. 数据库模型关系

```mermaid
erDiagram
    proxy_groups ||--o{ tunnels : owns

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
```

说明：

- 关系图表达的是当前代码中的逻辑关联，schema 中未声明外键约束。
- `proxy_groups` 和 `tunnels` 是当前 WebUI 和控制面共同使用的核心表。
- 当前已确认的后续限速模型见 [限速策略设计](frps/design/rate-policy.md)；旧的 `proxy_groups.rate_limit` 字段已经从正式 schema 中移除。
- 抓包控制如果后续引入，应放在运行时配置层而不是关系图里的持久化表。
- 当前代码不维护 `schema_migrations` 或独立 schema 版本记录；启动时只校验当前代码依赖的业务表，额外残留表不参与业务关系图。

## 7. 源码依据

- `frps/cmd/frps/main.go`
- `frps/internal/app/app.go`
- `frps/internal/app/database.go`
- `frps/internal/app/schema.go`
- `frps/internal/api/server.go`
- `frps/internal/api/management.go`
- `frps/internal/api/webui.go`
- `frps/internal/control/facade.go`
- `frps/internal/control/wiring/server.go`
- `frps/internal/control/wiring/connection.go`
- `frps/internal/control/wiring/auth.go`
- `frps/internal/control/wiring/configsync_adapter.go`
- `frps/internal/control/wiring/refresh.go`
- `frps/internal/control/wiring/runtime_executor.go`
- `frps/internal/control/wiring/data_plane_adapter.go`
- `frps/internal/control/protocol/`
- `frps/internal/control/session/`
- `frps/internal/control/runtime/`
- `frps/internal/control/runtime/state/types.go`
- `frps/internal/control/repo/`
- `frps/internal/control/bind/`
- `frps/internal/storage/sql.go`
- `frps/pkg/protocol/protocol.go`
- `frps/pkg/transport/transport.go`
- `frpc/cmd/frpc/main.go`
- `frpc/internal/config/config.go`
- `frpc/internal/client/client.go`
- `frpc/internal/client/login.go`
- `frpc/internal/client/session.go`
- `frpc/internal/client/targets.go`
- `frpc/internal/client/tcp_bridge.go`
- `frpc/internal/client/udp_bridge.go`
- `frpc/internal/client/runtime_info.go`
