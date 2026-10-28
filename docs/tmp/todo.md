# 超时配置与登录防枚举改造 Todo

更新时间：2026-10-24

参考资料：

- 仓库开发原则：`docs/development-principles.md`
- 当前工作流：`docs/workflow.md`
- 进度归档说明：`docs/progress/README.md`
- 防枚举参考实现：`C:\Users\Zightch\Desktop\driver\server`（只读参考，不复制其工程结构）

## 1. 当前现状

### 1.1 超时分散且需要重启

当前 `frps` 的超时值分布在多个位置，没有任何统一配置源：

| 位置 | 当前值 |
|---|---|
| `config.json` | `read_header_timeout=5s`、`shutdown_timeout=10s` |
| `internal/control/wiring/options.go` | `read=5s`、`write=5s`、`control challenge=30s`、`heartbeat=15s`、`runtime scan=5s` |
| `internal/control/wiring/tcp_work_runtime.go` | `tcp work acquire wait=200ms` |
| `internal/control/runtime/serve/udp/udp.go` | `idle=30s`、`idle sweep=1s` |
| `internal/api/server.go` | 管理服务 reload `5s`、非 reload shutdown `10s` |
| `internal/auth/manager.go` | 管理 challenge `2m`、pending `2m`、session `12h`、auth.json 轮询 `1s` |
| `internal/system/network_snapshot.go` | 本机网卡/IP 轮询 `5s` |
| `internal/control/runtime/recovery.go` | 恢复等待 `200ms`、轮询 `5ms` |
| `frpc` | 拨号 `5s`、读 `5s`、重连 `5s`、补池重试 `250ms`、后端拨号 `5s` |

现状问题：

- 修改任何超时都要改代码或重启进程。
- `app.go` 把 `read_header_timeout` 同时传给控制面 `ReadTimeout`，两个不相关的超时被绑定在一起。
- 每个使用点在启动时读取一次 `Options` 的副本，没有运行时刷新入口。
- 没有设置表、没有设置 API、没有设置页。

### 1.2 当前登录流程存在枚举面

当前 `frpc` 首次登录顺序：

```text
transport.client_hello(client_id)
  -> 查分组、判断启用状态、判断 TLS 模式
  -> TLS（可选）
  -> auth.begin
  -> 再查分组
  -> auth.challenge（服务端内存 challenge map）
  -> auth.finish（challenge_id + sha256(secret_hash + nonce)）
  -> 查分组、认领分组槽位
  -> server.hello / config.push / config.ack
```

可枚举点：

- `transport.client_hello` 阶段直接返回不同错误：`1101 client_id not found`、`1103 group disabled`、`1052/1053/1054` TLS 错误。拿到候选 `client_id` 后可以确认存在性和启用状态。
- challenge 只在分组存在且启用后签发；不存在或禁用时不会走到 challenge。
- challenge ID 是全局递增的 `uint32`，`Consume` 只按 ID 查找，不绑定连接或 `client_id`。
- `Consume` 在比对响应之前就把 challenge 标记为已使用，其他连接可以用猜到的 ID 消耗别人的 challenge。
- 失败没有统一错误、没有随机延迟、没有速率限制。
- 当前响应是 `sha256(client_secret_hash + nonce)`，不是 HMAC。
- worker 连接的 `session_id` 从 1 递增，`1108 session not found` 和 `1109 work secret mismatch` 可区分；secret 比较使用普通 `==`。

### 1.3 参考项目的做法

参考项目 `C:\Users\Zightch\Desktop\driver\server` 的关键做法：

- `auth.start` 不查存储，直接签发 challenge。
- challenge 使用服务端随机密钥签名的自包含 token，token 内含连接 ID、过期时间、磁盘 ID、盐，避免全局 challenge map。
- token 校验失败、路由不存在、proof 不匹配都统一返回登录失败。
- 失败路径先随机延迟 2-5 秒，再返回统一错误。
- proof 使用 HMAC 计算，比较使用常量时间比较。
- 只有在 proof 正确之后，才查真实状态并处理禁用、占用、成功。

已确认的关键点：

- 采用 **HMAC-SHA512，proof 为 64 字节**，与参考项目 `internal/auth/claim_code.go` 一致。
- challenge token 只使用本项目已有的标识：连接 ID、`client_id`、salt、过期时间；不引入参考项目的磁盘 ID 或其他外部标识。

## 2. 目标要求

### 2.1 超时配置化

- 新建数据库设置表，保存当前唯一一份超时设置。
- 新建超时历史表，每次修改前把完整旧设置写入历史，按时间生成版本号。
- 当前设置只有一份，是运行时唯一真实来源；历史表只保存修改前的快照。
- 所有超时判断、定时器启动都从当前设置现取值，不复制到各模块的启动参数里。
- WebUI `系统设置` 新增 `超时设置` 子标签，支持查看、修改、一键重置、查看历史版本、恢复历史版本。
- 每个可调项必须有最小值、最大值和跨字段约束；越界在 API 边界拒绝，不写入数据库。
- 固定项不允许修改，只在页面上只读展示，例如管理会话有效期固定 24 小时。
- `config.json` 删除 `read_header_timeout`、`shutdown_timeout`，避免与数据库形成两个来源。
- 修改后，下一个使用该超时的操作立即生效；定时器类配置在下一轮等待时生效。
- 登录失败延迟的上下限可配置，修改后下一次 `frpc` 登录失败立即使用新值。

### 2.2 登录防枚举

- 无论 `client_id` 是否存在、分组是否禁用、是否已有客户端在线，都直接签发 challenge。
- challenge 签发阶段不查数据库，不返回任何与 `client_id` 存在性相关的信息。
- proof 使用 `HMAC-SHA512(key=client_secret_hash, message=salt)`，输出 64 字节，比较使用常量时间比较。
- 只有 proof 正确后，服务端才处理真实状态：
  - 分组不存在：统一登录失败。
  - 分组禁用：返回禁用。
  - 已有其他客户端：返回冲突。
  - 同一客户端重连：保持现有接管语义。
- proof 错误、token 无效、token 过期、分组不存在统一返回“登录失败”，不区分 ID 错误还是密钥错误。
- 所有统一失败路径先等待 `[auth_fail_delay_min, auth_fail_delay_max]` 内的随机时间，再返回错误。
- 随机延迟在失败发生时从当前设置读取，修改后下一次登录立即生效。
- 控制端口 `7000` 使用全局 TLS 模式：全局 `frpc_tls` 入口证书启用时，所有连接在读首帧前完成 TLS；未启用时全部明文。TLS 不依赖 `client_id`，不构成存在性 oracle。
- `frpc --tls` 必须与服务端全局状态一致；不一致时在传输层直接失败，不返回 `1052/1053/1054` 业务错误帧。
- 删除分组级 `control_transport_security`，控制连接和 worker 连接共用端口级模式。
- worker 连接握手统一错误，不再区分 session 不存在和 secret 错误；secret 比较改为常量时间。
- `frpc` 登录阶段的等待时间必须大于服务端允许的最大失败延迟，避免客户端先读超时。

## 3. 工作内容

### 3.1 子步骤

**S1 数据库与设置服务**

- 新增 `timeout_settings` 当前表。
- 新增 `timeout_settings_history` 历史表。
- 新增 `internal/settings/timeouts`：值定义、默认值、范围、校验、SQL 读写、历史、重置、原子快照。
- 补齐 SQLite 和 MySQL 两套 schema，以及严格表结构校验。
- 单元测试覆盖默认值、范围、跨字段、历史、重置。

**S2 超时使用点接线（已完成）**

- 控制面 read/write、challenge TTL、heartbeat、worker acquire wait。
- UDP idle / sweep。
- runtime scan poll、本机网络快照 poll。
- 管理服务 reload、shutdown、HTTP read header。
- 登录失败延迟上下限。
- 删除 `config.json` 中两个超时字段和对应读取方法。
- 所有使用点改为通过 `Provider` 现取值。

**S3 设置 API（已完成）**

- `GET /api/v1/settings/timeouts`
- `PUT /api/v1/settings/timeouts`
- `POST /api/v1/settings/timeouts/reset`
- `GET /api/v1/settings/timeouts/history`
- `GET /api/v1/settings/timeouts/history/{version}`
- `POST /api/v1/settings/timeouts/history/{version}/restore`
- 全部要求现有管理会话认证。
- 返回当前值、默认值、范围、固定项、更新时间、历史版本。

**S4 WebUI 设置页（已完成）**

- `SettingsView.vue` 新增 `超时设置` 标签。
- 新增路由 `settings/timeouts`。
- 新增 `views/settings/Timeouts.vue`：当前值编辑、范围展示、默认值、生效方式、保存、一键重置。
- 新增历史版本列表与恢复操作。
- 按现有移动端模式补齐窄屏展示，不复制业务状态。

**S5 登录协议改造（已完成）**

- 新增服务端 challenge token 编解码，使用进程级随机密钥签名。
- token 只绑定当前连接、`client_id`、salt、过期时间，不引入磁盘 ID 等外部标识。
- proof 使用 HMAC-SHA512（64 字节）。
- 修改 `auth.challenge`、`auth.finish` 的 body 结构。
- 控制端口 TLS 提前到登录之前：以全局 `frpc_tls` 入口证书为唯一开关，控制连接和 worker 连接统一处理。
- 删除 `transport.tls_start`、`AuthCapabilityTLS`、`1052/1053/1054` 和分组级 `control_transport_security`。
- 删除旧 challenge map 和旧 `ChallengeResponse`。
- 修改 `frpc` proof 计算、TLS 连接方式和登录读取超时。
- 协议版本升到 `2`。

**S6 认证后状态处理（已完成）**

- 认证前不再查分组。
- proof 正确后再查分组、判断禁用、判断在线槽位。
- 统一失败错误码与随机延迟。
- worker 连接统一错误和常量时间比较。

**S7 文档与回归（已完成）**

- 更新 `docs/protocol.md`、`docs/frps/features/overview.md`、`docs/frps/development/getting-started.md`、`docs/frps-frpc-current-architecture.md`。
- 更新超时配置说明和 WebUI 文档。
- 补充 Go 测试、API 测试、WebUI 构建、必要 e2e 场景。
- 已按 `docs/workflow.md` 归档到 `docs/progress/2026-10-24.md`。

### 3.2 当前唯一下一步

S1-S7 已完成。`frps` / `frpc` 的 `go test ./...`、WebUI 构建、`e2e_tcp_single.py` 的 `happy_path` / `bad_token` / `disabled_group` / `hot_reload` 均通过；结果已归档到 `docs/progress/2026-10-24.md`。

## 4. 实现细节

### 4.1 数据库表

`timeout_settings` 只允许一行，`id = 1`：

```sql
CREATE TABLE timeout_settings (
    id INTEGER PRIMARY KEY,
    control_read_ms INTEGER NOT NULL,
    control_write_ms INTEGER NOT NULL,
    control_challenge_ttl_ms INTEGER NOT NULL,
    heartbeat_interval_ms INTEGER NOT NULL,
    tcp_work_acquire_wait_ms INTEGER NOT NULL,
    udp_idle_ms INTEGER NOT NULL,
    udp_idle_sweep_ms INTEGER NOT NULL,
    runtime_scan_poll_ms INTEGER NOT NULL,
    network_snapshot_poll_ms INTEGER NOT NULL,
    management_reload_ms INTEGER NOT NULL,
    shutdown_ms INTEGER NOT NULL,
    http_read_header_ms INTEGER NOT NULL,
    auth_fail_delay_min_ms INTEGER NOT NULL,
    auth_fail_delay_max_ms INTEGER NOT NULL,
    updated_at TEXT NOT NULL
)
```

`timeout_settings_history` 保存修改前的完整快照：

```sql
CREATE TABLE timeout_settings_history (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    version INTEGER NOT NULL UNIQUE,
    before_json TEXT NOT NULL,
    created_at TEXT NOT NULL
)
```

- `version` 使用 UTC Unix 毫秒；如果同一毫秒内再次修改，取 `max(now_ms, last_version + 1)`。
- `before_json` 保存修改前全部可调项的完整快照，不保存固定项。
- 当前设置不写入历史表；历史表只保存“修改前”，当前表保存“修改后”。
- SQLite 和 MySQL 使用各自建表语句；正式 schema 中同步声明列、类型、非空和唯一索引。
- 启动时如果当前行不存在，不自动写入数据库；读取时返回代码默认值，首次保存时插入。
- 所有写入使用事务：写历史、更新当前、提交；提交成功后再替换内存快照。

### 4.2 设置值、范围与固定项

可调项：

| Key | 默认 | 最小 | 最大 | 跨字段约束 | 生效时机 |
|---|---:|---:|---:|---|---|
| `control_read` | 5s | 1s | 60s | | 新连接、新会话；已有会话不重新计算 |
| `control_write` | 5s | 1s | 60s | `tcp_work_acquire_wait <= control_write` | 下一次写 |
| `control_challenge_ttl` | 30s | 5s | 5m | | 新 challenge |
| `heartbeat_interval` | 15s | 5s | 5m | | 新会话（`server.hello`） |
| `tcp_work_acquire_wait` | 200ms | 50ms | 10s | `<= control_write` | 下一条公网连接 |
| `udp_idle` | 30s | 5s | 1h | | 新 UDP 会话 |
| `udp_idle_sweep` | 1s | 100ms | 30s | `<= udp_idle` | 下一轮清理 |
| `runtime_scan_poll` | 5s | 1s | 5m | | 下一轮扫描 |
| `network_snapshot_poll` | 5s | 1s | 5m | | 下一轮采集 |
| `management_reload` | 5s | 1s | 60s | | 下一次管理服务重载 |
| `shutdown` | 10s | 1s | 5m | | 下一次关闭 |
| `http_read_header` | 5s | 1s | 60s | | 管理 HTTP 服务重建或进程重启 |
| `auth_fail_delay_min` | 2s | 1s | 5s | `max >= min` | 下一次登录失败 |
| `auth_fail_delay_max` | 5s | 2s | 10s | `max >= min` | 下一次登录失败 |

固定项，只读展示：

| Key | 值 | 说明 |
|---|---:|---|
| `management_session_ttl_ms` | 24h | 固定 24h |
| `management_challenge_ttl_ms` | 2m | 不开放 |
| `management_pending_ttl_ms` | 2m | 不开放 |
| `auth_watch_poll_ms` | 1s | `auth.json` 删除检测轮询，不开放 |

`frpc` 的拨号、读、重连、补池重试和后端拨号由客户端硬编码，本轮不纳入服务端设置，也不在设置 API 中展示。

登录失败延迟额外约束：

- `auth_fail_delay_max` 必须小于 `frpc` 登录阶段读取超时。`frpc` 登录期读取超时固定提高到 15s。
- 服务端随机延迟只在失败路径执行，成功路径不延迟。
- 延迟使用 `crypto/rand` 取值，范围包含两端。
- 测试通过注入 `sleep` 和随机函数绕过真实等待。

### 4.3 设置包与 Provider

新增：

```text
frps/internal/settings/timeouts/
├── values.go       // Values、Defaults、Bounds、Validate
├── repository.go   // 当前值、历史、SQL
├── service.go      // Get、Update、Reset、History、Restore
└── provider.go     // atomic.Pointer[Values]、Current()
```

- `Values` 内部使用 `time.Duration`；API 和数据库使用整数毫秒。
- `Provider.Current()` 返回不可变值副本，所有使用点每次调用现取。
- `Service.Update` 和 `Service.Reset` 在提交数据库后调用 `Provider.Store`。
- 服务内部用互斥锁串行化读取当前值、写历史、更新当前，避免并发修改产生错误的历史快照。
- 值未发生变化时不写历史、不更新时间。
- `Provider` 只依赖标准库，`control`、`api`、`system` 依赖 `timeouts.Provider` 接口，避免反向依赖。
- 启动顺序：打开数据库 -> 加载 `timeout_settings` -> 构造 `Provider` -> 启动控制面和管理面。

### 4.4 超时使用点接线

| 使用点 | 当前来源 | 改造后 |
|---|---|---|
| 控制连接首帧、auth.begin、auth.finish、worker hello/register | `options.ReadTimeout` | 每次调用 `Provider.Current().ControlRead` |
| 控制帧写、challenge 写、server.hello、config.push | `options.WriteTimeout` | 每次写取 `ControlWrite` |
| 控制 challenge / token TTL | `ChallengeService.ttl` | 签发时取 `ControlChallengeTTL` |
| 心跳间隔 | `options.HeartbeatInterval` | 新会话 `server.hello` 时取 `HeartbeatInterval` |
| 会话读超时 | 认证时一次计算 | 认证时按当时的 `HeartbeatInterval`、`ControlRead` 计算 `max(3 * 心跳, ControlRead)` 并固定到会话；已有客户端仍按旧心跳发送，不能中途改小 |
| TCP work acquire wait | `maxTCPWorkAcquireWait` | 每条公网连接取 `TCPWorkAcquireWait` |
| UDP idle | `defaultUDPIdleTimeout` | 新建 UDP 会话时取 `UDPIdle` |
| UDP idle sweep | `defaultUDPIdleSweep` | 清理循环每轮取 `UDPIdleSweep` |
| runtime scan poll | `Scheduler.Every` 固定值 | 每轮取 `RuntimeScanPoll` 后重新计时 |
| network snapshot poll | `pollInterval` 固定值 | 每轮取 `NetworkSnapshotPoll` 后重新计时 |
| 管理服务 reload/shutdown | `managementReloadTimeout` / 固定 10s | 每次调用取 `ManagementReload` / `Shutdown` |
| HTTP read header | `config.ReadHeaderTimeout` | 管理 HTTP 服务创建时取 `HTTPReadHeader` |
| 登录失败延迟 | 无 | 失败时取 `AuthFailDelayMin/Max` |

定时器类改造：

- 新增 `clock.Scheduler.EveryDynamic(ctx, name, interval func() time.Duration, fn)`。
- `realScheduler` 每轮读取 `interval()` 后重建 timer。
- `clock.Manual` 在 `Advance` 调度时读取当前 interval，测试仍可推进时间。
- runtime scan 和 network snapshot 改用 `EveryDynamic`，不通过“保存后重启任务”实现热更新。

`Options` 只保留 `Timeouts *timeouts.Provider` 一个入口，不保留静态超时字段；测试通过注入带测试值的 `Provider` 覆盖。

### 4.5 设置 API

统一响应中的值使用整数毫秒：

```json
{
  "values": {
    "control_read_ms": 5000,
    "control_write_ms": 5000,
    "control_challenge_ttl_ms": 30000,
    "heartbeat_interval_ms": 15000,
    "tcp_work_acquire_wait_ms": 200,
    "udp_idle_ms": 30000,
    "udp_idle_sweep_ms": 1000,
    "runtime_scan_poll_ms": 5000,
    "network_snapshot_poll_ms": 5000,
    "management_reload_ms": 5000,
    "shutdown_ms": 10000,
    "http_read_header_ms": 5000,
    "auth_fail_delay_min_ms": 2000,
    "auth_fail_delay_max_ms": 5000
  },
  "defaults": {},
  "bounds": {},
  "fixed": {},
  "updated_at": "2026-10-24T00:00:00Z"
}
```

- `PUT` 请求体为 `{"values": {...}}`，必须包含全部 14 个字段；缺字段或已知字段类型不符都拒绝，未知字段直接忽略（不报错、不改写）。
- 校验在 API 边界一次完成，返回具体字段名；校验失败不写库、不换快照。
- `reset` 不接受 body，重置为代码默认值。
- `history` 返回版本号、时间、修改前快照；版本按时间倒序。
- `restore` 以历史快照作为新值，走与 `PUT` 相同的校验、历史和快照替换流程。
- 所有接口复用现有管理会话认证。

### 4.6 WebUI

- `SettingsView.vue` 的 tabs 增加 `{ name: 'SettingsTimeouts', label: '超时设置' }`。
- 路由新增 `settings/timeouts`。
- 页面内容：
  - 当前设置表：配置项、值、单位、范围、默认值、生效方式。
  - 可编辑项使用输入框 + 单位选择；固定项禁用或只读展示。
  - 保存、一键重置两个操作。
  - 历史版本表：版本时间、修改前快照、恢复操作。
- 不写解释性文字、不加大段说明和小标题，只展示字段、范围、默认值和操作。
- 窄屏使用卡片或单列表单，复用现有 `useMobile` 和 Element Plus 组件。
- 所有 API 调用集中在现有 `api/index.ts`，页面不直接拼接请求。

### 4.7 登录协议改造

#### 4.7.1 新时序

```text
可选：TLS handshake（全局 frpc_tls 启用时，读首帧前完成）
  -> transport.client_hello(client_id)
  -> 不查分组
  -> auth.begin
  -> 无条件签发 challenge（不查数据库）
  -> auth.finish（token + HMAC-SHA512 proof）
  -> 校验 token 签名/连接/过期
  -> 查分组
  -> 分组不存在：统一失败 + 随机延迟
  -> 计算 HMAC，错误：统一失败 + 随机延迟
  -> proof 正确：禁用 / 冲突 / 成功
  -> server.hello / config.push / config.ack
```

#### 4.7.2 `auth.challenge` body

```text
salt          [16]byte
expiresInMs   u32
tokenLen      u16
token         [tokenLen]byte
```

#### 4.7.3 challenge token

服务端用进程级随机密钥签名，客户端只透传，不解析：

```text
version       u8    = 1
expiresAtMs   u64   big-endian
connectionID  [8]byte
clientID      [16]byte
salt          [16]byte
mac           [32]byte  HMAC-SHA256(serverTokenKey, 前面所有字段)
```

- 服务端启动时生成 32 字节 `serverTokenKey`；进程重启后旧 token 自动失效。
- token 绑定当前 TCP 连接；连接 ID 在 accept 时生成，只保存在该连接的处理上下文中。
- token 绑定 `client_id`；`auth.finish` 时与 `auth.begin` 的 `client_id` 比对。
- token 校验使用 `hmac.Equal`；过期、签名错误、连接不匹配、客户端不匹配都走统一失败。

#### 4.7.4 `auth.finish` body

```text
tokenLen      u16
token         [tokenLen]byte
proof         [64]byte
```

proof 计算：

```text
secretHash = sha256(client_secret)              // 现有值
proof      = HMAC-SHA512(secretHash, salt)      // 新值，64 字节
```

- 共享实现放在 `frps/pkg/protocol`，`frps` 和 `frpc` 都调用同一个函数。
- 删除 `protocol.ChallengeResponse` 及旧测试。
- 服务端使用 `hmac.Equal` 比较 proof。
- `client_secret_hash` 数据库列和当前分组创建逻辑不变。

#### 4.7.5 失败语义

- 新增统一错误码 `ErrorCodeAuthFailed`（建议 `1110`），消息固定为 `login failed`。
- 以下路径统一使用该错误，并在写错误前随机延迟：
  - token 签名错误、过期、连接不匹配、客户端不匹配。
  - 分组不存在。
  - proof 不匹配。
- 以下路径只有在 proof 正确后才返回真实状态：
  - 分组禁用：`1103 auth_group_disabled`。
  - 分组槽位被其他 `client_id` 占用：`1107 auth_client_limit_reached`。
  - 同一 `client_id` 重连：保持当前接管语义。
- TLS 不在此阶段判断：全局模式已在传输层生效，模式不一致在握手阶段就失败，不会到达认证。
- `frpc --tls` 只表达客户端按 TLS 连接；与服务端全局状态不一致时连接直接关闭。
- 结构错误、未知消息类型、非法 `requestId` 仍按协议错误处理，不进入随机延迟；这些错误与 `client_id` 存在性无关。
- 失败日志记录内部原因，但响应只暴露统一错误；日志不得写入 secret、proof、token。

#### 4.7.6 随机延迟

- 在认证失败路径读取 `AuthFailDelayMin/Max`，用 `crypto/rand` 取区间内均匀随机值。
- 先延迟，再写错误帧，再关闭连接。
- 延迟期间不持有全局锁；连接被客户端关闭时写错误失败即可返回。
- 延迟函数和随机函数通过 `AuthenticateOptions` 注入，测试使用 0 延迟。
- `frpc` 登录阶段读取超时从 5s 提高到 15s；覆盖最大允许延迟 10s 加 5s 余量。
- 登录成功后不延迟。

### 4.8 控制端口统一 TLS

- 控制端口 `7000` 只有一个传输模式，由全局 `frpc_tls` 入口证书是否启用决定；不再按分组或按 `client_id` 决定。
- 启用时，`frps` 在接受连接后、读取 `transport.client_hello` 或 `tcp.work.hello` 之前完成 TLS 服务端握手；控制连接和 worker 连接使用同一模式。
- 未启用时，所有连接保持明文。
- `frpc --tls` 表示客户端按 TLS 连接控制端口：
  - 服务端启用 TLS 且客户端带 `--tls`：双方完成 TLS 握手，之后进行登录。
  - 服务端未启用 TLS 且客户端不带 `--tls`：保持明文进行登录。
  - 其他情况在传输层直接失败：服务端 TLS 握手失败或客户端 TLS 握手失败，连接关闭。
- 删除 `transport.tls_start`、`AuthCapabilityTLS`、`1053 transport_tls_required`、`1054 transport_tls_not_expected`；模式不一致无法再用业务错误帧表达。
- 全局 `frpc_tls` 的启用状态变更只影响新建连接；已建立连接继续使用原传输。
- TLS 证书使用全局 `certificate_asset_usages.frpc_tls` 绑定；证书缺失或握手失败直接关闭连接，不返回与 `client_id` 相关的信息。
- 删除分组级 `control_transport_security`：数据库列、运行时字段、管理 API 字段、WebUI 表单和校验全部移除。

### 4.9 worker 连接

- `tcp.work.hello` 查不到 session 和 `tcp.work.register` secret 不匹配统一返回 `1111 auth_work_failed`，消息固定为 `tcp work auth failed`。
- secret 比较改为 `subtle.ConstantTimeCompare`。
- 保持现有 `session_id + work secret` 模型，不引入新的 worker 登录流程。
- 不在本轮加入 worker 连接随机延迟；worker 握手依赖控制会话，枚举收益低于控制面登录。

### 4.10 历史、重置与恢复

- 每次 `PUT`/`reset`/`restore` 在事务中执行：
  1. 读取当前值。
  2. 校验新值。
  3. 新值与当前值相同：直接返回，不写历史。
  4. 插入历史：`version`、`before_json=当前值`、`created_at`。
  5. 更新当前行。
  6. 提交。
  7. 原子替换内存快照。
- 一键重置：当前值写入历史，当前行写默认值。
- 恢复历史版本：目标版本快照作为新值，当前值写入历史，走同一写入流程。
- 历史版本号按时间生成；同一毫秒内连续修改保证递增。
- `before_json` 字段顺序固定，便于对比和测试。
- 历史表只增不改；不提供删除历史接口。

### 4.11 删除清单

- 删除 `config.Config` 的 `ReadHeaderTimeout`、`ShutdownTimeout` 字段、默认值和读取方法。
- 删除 `config.json` 中的 `read_header_timeout`、`shutdown_timeout`。
- 删除 `internal/control/protocol/auth/challenge.go` 的全局 challenge map 和顺序 ID。
- 删除 `protocol.AuthChallenge.ChallengeID/Nonce`、`protocol.AuthFinish.ChallengeID/Response`。
- 删除 `protocol.ChallengeResponse`。
- 删除认证前的 `1101`/`1103`/TLS 错误区分逻辑。
- 删除 `frpc` transport hello 之后的 TLS 升级路径；带 `--tls` 时在首帧之前完成握手。
- 删除分组级 `control_transport_security`、`transport.tls_start`、`AuthCapabilityTLS` 和 `1052/1053/1054` 错误码。
- 删除 `1109 auth_work_secret_mismatch`，worker 握手统一为 `1111 auth_work_failed`。
- 删除各模块启动时复制的固定超时常量；只保留默认值和范围定义在 `settings/timeouts`。
- 删除与旧行为绑定的旧测试，改为新语义测试。
- 文档中删除“认证前查分组”“challenge ID”“sha256(secret_hash+nonce)”等旧描述。

### 4.12 待确认项

1. **HMAC 算法**：已确认使用 HMAC-SHA512（64 字节 proof），与参考项目一致。
2. **协议版本**：`auth.challenge` / `auth.finish` 结构不兼容，建议帧头 `Version` 从 1 升到 2；如果保持 1，旧客户端只会得到解析错误，版本字段失去区分作用。
3. **同 client_id 重连**：当前是接管旧会话。需求描述“已登录就返回冲突”，需要确认是保留接管，还是同 ID 也返回冲突。建议保留接管。
4. **TLS 策略**：已确认改为控制端口全局模式——全局 `frpc_tls` 启用则所有连接先 TLS，未启用则全部明文；`frpc --tls` 必须与服务端一致。
5. **一键重置**：建议重置为代码默认值；历史版本另提供“恢复”操作。如果“一键重置”指恢复到某个历史版本，需要明确入口。
6. **失败延迟范围**：建议默认 2s-5s，允许范围 1s-10s；`frpc` 登录读取超时固定 15s。
7. **HTTP read header**：本轮按“管理 HTTP 服务重建或进程重启生效”处理；如果要保存即生效，需要重建管理监听器，复杂度更高。
8. **速率限制**：本轮参考项目只做统一延迟，不做 IP 速率限制、连接上限、失败退避。是否同轮加入需要单独确认。

## 5. 测试

### 5.1 设置层

- `Values` 默认值全部通过校验。
- 每个字段的最小值、最大值、越界值分别测试。
- 跨字段约束：`tcp_work_acquire_wait <= control_write`、`udp_idle_sweep <= udp_idle`、`auth_fail_delay_max >= auth_fail_delay_min`。
- 更新写入历史，当前值更新，历史中的 `before_json` 是旧值。
- 无变化更新不写历史。
- 同一毫秒连续更新版本号递增。
- 一键重置写入历史并恢复默认值。
- 恢复历史版本写入新历史并恢复目标值。
- SQLite 和 MySQL 的建表、读写、严格 schema 校验。
- 并发更新下历史链完整，当前值只有一份。

### 5.2 Provider 与热更新

- 更新后 `Provider.Current()` 立即返回新值。
- 控制面下一次读/写使用新 read/write。
- 下一条公网连接使用新 `tcp_work_acquire_wait`。
- 新 UDP 会话使用新 `udp_idle`，清理循环下一轮使用新 `udp_idle_sweep`。
- runtime scan 和 network poll 下一轮使用新间隔，手动时钟可验证。
- 管理 reload / shutdown 下一次使用新值。
- 心跳和 challenge TTL 对新会话/新 challenge 生效。

### 5.3 登录与防枚举

认证矩阵，以下输入都必须先拿到 challenge：

| `client_id` | 分组状态 | proof | 期望 |
|---|---|---|---|
| 不存在 | - | 任意 | 统一登录失败 + 延迟 |
| 存在 | 禁用 | 错误 | 统一登录失败 + 延迟 |
| 存在 | 禁用 | 正确 | 禁用错误，不延迟 |
| 存在 | 启用、无在线 | 错误 | 统一登录失败 + 延迟 |
| 存在 | 启用、无在线 | 正确 | 登录成功 |
| 存在 | 启用、其他 ID 在线 | 正确 | 冲突 |
| 存在 | 启用、同 ID 在线 | 正确 | 按确认后的接管/冲突语义 |

其他测试：

- challenge 签发阶段不调用分组仓库（使用 spy 仓库断言调用次数为 0）。
- token 过期、签名错误、连接 ID 不匹配、client_id 不匹配都统一失败。
- token 不能跨连接使用。
- proof 比较使用常量时间实现；错误 proof 与正确 proof 的错误码一致。
- 失败延迟在配置范围内；修改设置后下一次失败立即使用新范围。
- 服务端延迟上限与 `frpc` 登录读取超时的关系测试。
- 未知 `client_id` 在 TLS 和明文两种分支下都不返回存在性错误。
- 全局 `frpc_tls` 启用时，明文连接在 TLS 握手阶段失败；未启用时，带 `--tls` 的客户端握手失败。两种模式都不影响 challenge 的无条件签发。
- worker 连接：session 不存在和 secret 错误都返回 `1111 auth_work_failed`。
- 日志不包含 secret、proof、token。

### 5.4 API 与 WebUI

- 未登录访问设置 API 返回认证错误。
- GET 返回当前值、默认值、范围、固定项。
- PUT 非法字段、缺字段、越界、跨字段冲突全部拒绝，数据库和内存值不变。
- PUT 成功后历史多一条，当前值变化。
- reset、history、restore 的权限和返回结构。
- `npm.cmd run build` 通过。
- 桌面和窄屏页面能完成保存、重置、查看历史、恢复。

### 5.5 回归命令

```powershell
cd frps
go test ./...
go test -tags testhooks ./internal/control/...
go test -tags testhooks ./...

cd ../frpc
go test ./...

cd ../frps/webui
npm.cmd run build

cd ../..
python test/e2e_tcp_single.py --scenario happy_path
python test/e2e_tcp_single.py --scenario hot_reload
python test/e2e_management_webui.py
```

新增或调整的 e2e 场景：

- 通过管理 API 修改失败延迟，下一次 `frpc` 登录失败按新范围等待并返回统一错误。
- 修改 `tcp_work_acquire_wait` 后，下一次公网连接按新值等待。
- 设置历史、一键重置、恢复历史版本。
- 旧协议版本客户端被明确拒绝。

## 6. 开发原则

以下全部来自 `docs/development-principles.md`，本改造不新增另一套原则。

| 原则 | 在本改造中的落法 |
|---|---|
| 1. 极简核心 | 只做一张当前表、一张历史表和一张设置页；不做通用 KV 设置平台；不提前做多租户、设置分组、热插拔扩展。 |
| 2. 激进更新 | 登录协议直接替换旧 challenge 流程，不保留新旧双流程；`config.json` 的两个超时字段直接删除，不做兼容读取；旧 challenge service 和旧 proof 函数删除。 |
| 3. 单一来源 | 当前设置只有数据库一行；历史只存修改前快照；内存 `Provider` 是运行态唯一读取入口；`config.json` 不再保存超时；不在各模块复制超时字段。 |
| 4. 边界检查 | 所有范围、跨字段约束集中在设置 API 和 `Values.Validate`；认证 token 的签名、连接、过期、客户端绑定在认证边界一次校验；运行时代码只处理合法值。 |
| 5. 结构重构与层次依赖 | `settings/timeouts` 只依赖存储和标准库；`control`、`api`、`system` 依赖窄接口，不反向依赖上层；认证 token 编解码放在控制面认证子包，共享 proof 放在 `pkg/protocol`；按 `Go` 无环依赖组织。 |
| 6. 删除优先 | 先删除旧 challenge map、顺序 ID、旧错误区分、旧配置字段和旧测试，再写新实现；不保留兼容桥、过渡层、旧入口。 |
| 7. 测试覆盖 | 覆盖状态竞争、超时窗口、失败路径、token 过期/跨连接、热更新、历史链和重置；不只测 happy path；删除验证旧行为的失效测试。 |
| 8. 文档跟随实现 | 同步改写协议文档、配置说明、架构文档和 WebUI 文档；不保留旧的“认证前查分组”“challenge ID”“sha256(secret_hash+nonce)”描述。 |
| 9. 语言风格 | 文档、注释和界面文案沿用项目术语：challenge、proof、token、Provider、current settings；每句话写清执行者、动作、对象和可观察结果；不写解释性 UI 文案。 |

参考：`docs/development-principles.md` 第 1-9 节；轮换、归档和提交流程参考 `docs/workflow.md` 与 `docs/progress/README.md`。
