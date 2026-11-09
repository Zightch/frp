# 当前 Todo

## 1. 目标要求

### 总目标

把 TCP 数据面从「每条公网连接新建一条 frpc → frps work 连接，并重新做一次 TLS 握手」改为「固定 work 连接池按需承载隧道流」，消除大量短连接和并发连接造成的端口 / NAT 耗尽风险；复用跑通后，再评估同一分组内多条 work 连接之间的流级负载均衡。

同时保留 4 字节长度字段，把传输层整帧负载上限从 4 MiB 收到 65 KiB：64 KiB 完整留给业务负载，剩余 1 KiB 给 12 字节业务头和后续协议字段。控制连接与 work 连接统一使用同一套定界。

### 阶段划分

- 阶段 1（本轮）：传输层定界替换与快路径 + 协议 v4 帧化 + 单流复用。一条 work 连接同一时刻只承载一条隧道流，流结束后回到 idle 池等待下一条流。
- 阶段 2（本轮不做）：同一 work 连接并发承载多条流、每流窗口、按活跃流数选择连接。
- 阶段 3（本轮不做）：单流 fan-out，把一条流的字节拆到多条 work 连接。

### 完成标准

- 控制连接与 work 连接都使用 4 字节长度字段，字段存 `负载长度 - 1`：`0x00000000` 表示 1 字节负载，`0xFFFFFFFF` 按公式表示 4 GiB 负载；传输层上限 65 KiB，超过 66560 字节的帧在读取时被拒绝，写入时返回错误。
- 业务 body 上限 65536 字节（64 KiB），整帧负载上限 66560 字节（65 KiB），`HeaderLen + MaxDataBodyLen = 65548`，剩余 1012 字节留给后续协议字段。
- 同一会话下打开 N 条公网 TCP 连接，frps 日志 `tcp work connection ready` 的增量稳态不超过 32 条；会话建立时预热 32 条，后续流复用不再新增。
- `test/e2e_tcp_perf.py` 跑 3 次，上行 / 下行中位数相对基线回归不超过 3%。
- `test/e2e_transport_perf.py` 的 TCP proxy 吞吐不低于基线中位数 3107.38 Mbps 的 97%。
- 64 并发短连接稳定性不低于 982 req/s，frps / frpc 日志无新增 WARN / ERROR。
- `test/e2e_tcp_single.py` 与 `test/e2e_tcp_range.py` 的 happy path、负向场景全部通过。
- v3 客户端连接 v4 服务端时收到协议版本错误并退出，不保留 v3 兼容路径。

### 本轮不做

- 同一 work 连接并发多流、每流窗口、单连接流数上限的实际调度。
- 单流 fan-out、字节序号、接收端重排序。
- UDP 数据面协议调整。
- 控制连接登录、心跳、配置下发协议调整。
- 新增第三方依赖。

## 2. 当前现状

### 2.1 协议与连接路径

- 协议版本 `3`，业务帧固定头 12 字节：`version u8 + type u8 + flags u16 + requestId u32 + streamId u32`（`frps/pkg/protocol/protocol.go`）。
- 传输层长度前缀 4 字节小端，`MinFrameSize = 12`，`MaxFrameSize = 4 MiB`；`ReadFrame` 每帧 `make` 一次，`ParseFrame` 再复制一次 body，`WriteFrame` 分两次写长度前缀和帧体（`frps/pkg/transport/transport.go`）。
- 控制连接承载登录、心跳、配置同步、UDP 帧；TCP 数据面走独立 work 连接。
- work 连接建立流程：TCP（可选 TLS）→ `tcp.work.hello` → `tcp.work.register` → `tcp.work.ready` → `stream.open` → `stream.opened`。
- `stream.opened(status=ok)` 之后，work 连接从帧模式切到 raw relay，双方直接双向转发原始 TCP 字节；流结束时关闭整条 work 连接（`docs/protocol.md` 9.5–9.7）。
- 一条 work 连接只承载一条隧道流，busy 结束后不回到 idle 池；frpc 重新补一条新连接。默认池目标 `defaultTCPWorkPoolSize = 32`（`frps/internal/control/wiring/auth.go:19`），单轮并发拨号上限 `maxConcurrentTCPWorkOpens = 64`（`frpc/internal/client/work_pool.go`）。
- `tcpWorkConnPool.Release` 与 `Server.releaseTCPWorkConn` 已实现归池路径，但生产代码没有调用，只有 `work_connection_test.go` 使用。
- 后端拒绝（例如 `127.0.0.1:11010` 未监听）会烧掉当前 work 连接并触发一条新连接和一次新握手，形成 1:1 放大。

### 2.2 已完成的补池修复

`113d4f9` 已把 frpc 补池改成单触发 + 退避：连续失败按 `250ms → 500ms → 1s → 2s → 4s → 8s → 16s → 30s` 增长，同一轮并发失败只涨一级，TLS / 认证类错误升级为会话重建。本轮不改这套退避，只改「流结束后连接是否复用」。

### 2.3 端口压力实测

- Windows 动态端口范围 `49152–65535`，共 16384 个。
- 基线压测跑完后本机 `TIME_WAIT` 达 15530 条；第三轮 64 并发短连接出现 `WinError 10048` 5913 次、`WinError 10054` 600 次。
- 当前结构下，每条公网连接都会产生一条新的 frpc → frps 出站连接和一次新的 TLS 握手，端口消耗与公网连接数同阶。

### 2.4 性能基线（2026-11-09，Windows 11 / 16 核 / 本机 loopback / HEAD `1f77ea7`）

`test/e2e_tcp_perf.py`（8MB × 4 并发，64KB chunk，跑 3 次）：

| 轮次 | 上行 Mbps | 下行 Mbps | 稳定性 |
|---|---:|---:|---|
| 1 | 1466.20 | 6150.92 | 5145/5145，1020.36 req/s |
| 2 | 2125.92 | 13265.44 | 4948/4948，981.59 req/s |
| 3 | 1612.41 | 8633.81 | 499/7012，95.78 req/s（本机端口耗尽） |

- 中位数：上行 1612.41 Mbps，下行 8633.81 Mbps。
- 干净运行延迟：p50 55.65–55.80 ms，p95 91.38–117.62 ms，p99 181.31–213.95 ms。
- frps 峰值 RSS 34–37 MB，frpc 21–29 MB；CPU 平均 frps 5.3–7.4%、frpc 6.9–11.7%。

`test/e2e_transport_perf.py`（跑 3 次）：

| 协议 | direct Mbps | proxy Mbps | proxy p50 |
|---|---:|---:|---:|
| TCP | 5458.32 / 5669.36 / 5675.32 | 2935.95 / 3107.38 / 3122.30 | 0.223 ms |
| UDP | 210.74 / 220.31 / 230.25 | 58.07 / 75.49 / 84.35 | 0.314 ms |

`test/e2e_tcp_perf_matrix.py`（4 × 32MB，1 次，proxy 侧上行 / 下行）：tiny 242.81 / 343.27，small 935.59 / 1385.05，page 1290.90 / 4977.12，large 10560.15 / 8576.54，small_fragmented 594.30 / 810.23，large_fragmented 3214.34 / 3693.34 Mbps。direct 侧波动过大，只作趋势参考。

### 2.5 涉及代码

| 位置 | 当前职责 |
|---|---|
| `frps/pkg/transport/transport.go` | 长度前缀、帧读取、帧写入、超时 |
| `frps/pkg/transport/frame_io.go` | `FrameIO` 接口与 `RealFrameIO` |
| `frps/pkg/protocol/protocol.go` | 帧类型、版本、固定头、编解码 |
| `frps/internal/control/wiring/tcp_work_pool.go` | idle / busy 池、`Acquire`、`Release`、`Retire` |
| `frps/internal/control/wiring/work_connection.go` | work 握手、注册、ready |
| `frps/internal/control/wiring/tcp_work_runtime.go` | 公网连接接入、`stream.open`、raw relay |
| `frpc/internal/client/work_pool.go` | 补池驱动、退避、`serveTCPWorkConn` |
| `frpc/internal/client/work_conn.go` | 客户端 work 握手 |
| `frpc/internal/client/tcp_work_runtime.go` | 本地连接建立、raw relay |

## 3. 工作内容

1. 传输层上限收紧与快路径：4 字节长度字段、65 KiB 整帧上限、64 KiB 业务负载、池化读缓冲、就地解析、一次写调用；控制连接与 work 连接一起替换。
2. 协议 v4：新增 `stream.data`、`stream.close`，work 连接建链后保持帧模式。
3. 服务端复用：`stream.opened` 后进入帧化中继，流正常结束调用 `Release` 回池，只有读写错误、会话替换、关闭时才 `Retire`。
4. 客户端复用：`serveTCPWorkConn` 从「处理一条流后关闭连接」改为「循环等待下一条 `stream.open`」，流结束后继续留在池中。
5. 中继语义：双向帧化复制、`tap` 抓包、`ratepolicy` 限速、半关闭和异常中止。
6. 池与均衡：idle 队列 FIFO 取头、`Release` 回队尾；阶段 1 不做活跃流数选择。
7. 删除：删除 raw relay 的复制函数和协议文档中的 raw relay 语义，清理不再使用的测试。
8. 文档与验收：同步协议、frps / frpc 技术设计、测试文档，按第 5 节跑基线与回归。

## 4. 实现细节

### 4.1 协议 v4 帧

- `protocol.Version` 从 `3` 改为 `4`。
- 新增帧类型：

| 类型 | 值 | 方向 | 说明 |
|---|---:|---|---|
| `stream.data` | `0x22` | 双向 | `streamId` 标识流；body 为 1–65536 字节 payload；`requestId` 为 0 |
| `stream.close` | `0x23` | 双向 | `streamId` 标识流；body 为 `reason u16`；`flags` bit0 为 1 表示半关闭，为 0 表示中止 |

- `stream.open` / `stream.opened` 的字段和值保持不变；`stream.opened(status=ok)` 之后不再切换 raw relay。
- 业务负载上限使用 `protocol.MaxDataBodyLen = 64 * 1024 = 65536`；传输层负载上限 66560 字节，其中 65536 字节给业务 body，剩余 1024 字节留给 12 字节业务头和后续协议字段。
- `stream.close(flags=half)` 表示发送方向不再写数据；接收方对本地连接执行 `CloseWrite`，另一方向继续转发。两个方向都收到 half 或任一侧 abort 时回收流。
- 未知类型、非零 `requestId` 的 `stream.data`、body 为空的 `stream.data`、`streamId=0` 的帧按协议错误关闭 work 连接。

### 4.2 传输层定界与快路径

- 定界格式保持 4 字节长度字段（小端）+ 负载，字段存 `负载长度 - 1`：
  - `0x00000000` 表示负载 1 字节；
  - `0xFFFFFFFF` 按公式表示负载 4294967296 字节（4 GiB，不是 4 GiB - 1）；
  - 空负载没有合法编码，写入 0 字节负载返回 `ErrEmptyFrame`。
- 传输层上限：`MaxFramePayload = 65 * 1024 = 66560`。读取时 `length > 66560` 返回 `ErrFrameTooLarge` 并关闭连接；写入时 `len(frame) > 66560` 返回同一错误。4 GiB 只是 4 字节字段的公式上界，实际不被接受。
- 常量：`LengthPrefixSize = 4`，`MaxFramePayload = 66560`；删除 `MinFrameSize` 和原 `MaxFrameSize = 4 MiB`。传输层不再判断 12 字节业务头，`payload < HeaderLen` 由 `protocol.ParseFrame` 拒绝。
- 读取：先读 4 字节长度字段，`length := uint64(binary.LittleEndian.Uint32(prefix)) + 1`，再用 `uint64` 与 66560 比较，避免 32 位平台上 `int` 溢出；随后从 buffer 读满 `length` 字节。
- 写入：`len(frame)` 必须在 1–66560；长度字段写 `uint32(len(frame)-1)`。长度字段和业务头拼进 16 字节栈上数组，body 保持原切片，用 `net.Buffers` 写出。Unix 下走 writev 一次系统调用；Windows 下由标准库按顺序写出，不增加额外复制。
- 新增 `ReadFrameInto(conn, timeout, buffer)`：buffer 由调用方从 `sync.Pool` 获取，容量 66560；读取成功后返回 `buffer[:length]`，容量不足返回 `ErrBufferTooSmall`，不临时分配新 buffer。`ReadFrame` 保留原签名，内部改为同一套定界，供控制面调用。
- 新增 `ParseFrameInPlace(data)`：返回 `Body` 为 `data[HeaderLen:]` 子切片的 `protocol.Frame`，不复制 body；现有 `ParseFrame` 保留给控制面使用，或在所有调用点切换后删除。池化 buffer 必须等这一帧处理完再归还 `sync.Pool`，`Frame.Body` 不跨帧持有。
- 新增 `WriteFrameVectored` 作为写侧入口，所有帧写入经过同一条 work 连接的 `writeMu`。
- 读超时覆盖长度字段和负载两段读取；沿用现有 `setReadDeadline` / `clearReadDeadline` 语义。
- 业务层单独定义 `protocol.MaxDataBodyLen = 64 * 1024 = 65536`。它和 `transport.MaxFramePayload = 66560` 是两个事实：前者限制业务 body，后者限制整帧负载；`HeaderLen + MaxDataBodyLen = 65548`，剩余 1012 字节留给后续协议字段。用单元测试断言这个不等式，不把 64 KiB 写成派生值。
- `stream.data`、`udp.data`、TCP relay 的 chunk 上限都使用 `MaxDataBodyLen`。IPv4 UDP 报文最大 65507 字节，小于 65536，单个 UDP 报文可以完整放进一帧，不需要拆包。
- 配置下发：`config.push` 仍是单帧，body 上限 65536。`configsync` 在写帧前检查编码后长度，超过上限返回 `ErrorCodeConfigApplyFailed` 并记录隧道数；本轮不做配置分片。
- `pkg/tap`、`ratepolicy.ChunkSize`、诊断字节计数保持按 chunk 记录，只把 chunk 的来源从 `io.Copy` 改成帧循环。

### 4.3 work 连接状态机

服务端：

```text
idle（在池中）
  -> Acquire 取出，进入 busy
  -> 写 stream.open，读 stream.opened
  -> 帧化中继
  -> 正常结束：Release 回 idle 队尾
  -> 读写错误 / 会话替换 / 服务端关闭：Retire 并从池中删除
```

客户端：

```text
idle（阻塞读，等待 stream.open）
  -> 收到 stream.open，建立本地 TCP，回 stream.opened
  -> 帧化中继
  -> 正常结束：回到阻塞读，等待下一条 stream.open
  -> 读写错误 / 协议错误 / 会话结束：关闭连接并让补池逻辑补新连接
```

- 阶段 1 每条 work 连接同一时刻只允许一条流；池的 busy 状态就是单流约束，不额外引入流计数。
- `tcpWorkConnHandle` 继续作为连接状态唯一持有者；不把 idle / busy 再复制到 session 的其他字段。
- 会话关闭、热重载冻结、session replacement 时统一 `CloseAll`，正在承载流的连接直接关闭。

### 4.4 中继实现

- 每条 work 连接一个读循环，按 `streamId` 分发帧。阶段 1 只有一条流，读循环只服务当前 `streamId`，收到其他 `streamId` 按协议错误处理。
- 每条 work 连接一个 `writeMu`；两个方向的 `stream.data` / `stream.close` 都通过它整帧写出，避免帧交错。
- frps 方向：
  - 公网 → work：读公网连接，按 `ratepolicy` 限速，`tap` 记录 `tap.ToBackend`，写 `stream.data`；读到 EOF 写 `stream.close(half)`。
  - work → 公网：读 `stream.data` 写公网连接，`tap` 记录 `tap.ToClient`；收到 `stream.close(half)` 对公网连接 `CloseWrite`。
- frpc 方向与 frps 对称：本地连接读到的数据写 `stream.data`，work 收到的数据写本地连接。
- 两个方向都正常结束时，等服务端把流从 session 中移除后再 `Release`；任一侧读写错误直接关闭两端连接并 `Retire`。
- 删除 `frpc/internal/client/tcp_work_runtime.go` 的 `copyTCPRaw`、`copyTCPFast`、`closeTCPWrite`，删除 `frps/internal/control/wiring/tcp_work_runtime.go` 的 `copyTCPRawConn`、`copyTCPRawConnFast`，用帧循环替代。

### 4.5 池与均衡

- `acquireLocked` 保持从 `idleOrder` 队头取出；`Release` 把连接追加到队尾，各连接按取出顺序轮转。
- 阶段 1 不按活跃流数选择，不引入权重、最少连接数或哈希。
- 阶段 2 再在 `tcpWorkConnHandle` 上增加活跃流计数和单连接流数上限；本轮不预留空接口、不写未使用的调度分支。

### 4.6 删除项

- `docs/protocol.md` 3.2–3.3 的 `MaxFrameSize = 4 MiB` 和非法 length 处理规则改写为 65 KiB 上限；4 字节长度字段保留，字段值仍表示 `负载长度 - 1`；业务 body 上限写为 64 KiB，剩余约 1 KiB 为协议字段预算。
- `docs/protocol.md` 9.5–9.7 的 raw relay 语义改为帧化语义；删除「busy work connection 结束后不得回到 idle 池」的表述。
- 删除 `docs/protocol.md` 3.3 中「建链成功后立刻切到原始 TCP 字节转发」的约束。
- 删除 raw relay 相关测试：`frpc/internal/client/tcp_work_runtime_test.go` 中只验证 `io.Copy` 的用例，`frps` 侧对应 raw copy 用例。
- 删除 `Release` 只被测试调用的说明；归池路径成为生产路径。

## 5. 测试工作

### 5.1 单元测试

| 范围 | 用例 |
|---|---|
| `pkg/transport` | 长度字段 `0x00000000` 读出 1 字节负载，`0xFFFFFFFF` 按公式为 4 GiB 但被 65 KiB 上限拒绝；66560 字节负载通过，66561 字节被拒绝；写入 0 字节被拒绝；长度字段按小端解析；读到一半断开；`ReadFrameInto` 复用 buffer 后内容不串帧；`ParseFrameInPlace` 的 `Body` 指向原 buffer；`WriteFrameVectored` 与 `WriteFrame` 写出的字节一致 |
| `pkg/protocol` | v4 帧编解码；`stream.data` body 上限 65536；`HeaderLen + MaxDataBodyLen ≤ transport.MaxFramePayload`；负载小于 12 字节被 `ParseFrame` 拒绝；空 body、`streamId=0`、非零 `requestId` 被拒绝；`stream.close` half / abort 标志解析；`config.push` 编码后超过 65536 字节返回错误 |
| `tcpWorkConnPool` | `Acquire` 取队头、`Release` 回队尾；同一连接可再次 `Acquire`；`Retire` 后不可再取；池关闭后 `Acquire` / `Release` 的行为 |
| `frps` work 连接 | 正常流结束后连接回到 idle；读写错误后连接被 `Retire`；会话关闭时 `CloseAll` |
| `frpc` work 池 | 一条流结束后 `serveTCPWorkConn` 继续等待下一条 `stream.open`；连续两条流复用同一连接；只有承载流量后补池退避才清零；TLS 失败仍触发会话重建 |

### 5.2 集成测试

- `test/e2e_tcp_single.py --scenario happy_path`：单端口正常转发。
- `test/e2e_tcp_single.py --scenario local_unavailable`：后端拒绝时返回错误，work 连接不进入无限重拨。
- `test/e2e_tcp_range.py`：端口范围场景。
- 新增复用场景：固定池 32，连续打开 100 条公网连接，统计 frps 日志 `tcp work connection ready` 增量不超过 32；每条连接的数据校验和与顺序不变。
- 半关闭场景：客户端先 `CloseWrite`，服务端继续回传剩余数据，最后两端正常结束并复用连接。
- 异常场景：中继途中关闭 frpc、关闭 frps、替换 session；连接被 `Retire`，不回到池中。
- 版本场景：v3 frpc 连接 v4 frps，收到协议版本错误并退出。
- 配置超限：构造超过 65536 字节的 `config.push`，返回 `ErrorCodeConfigApplyFailed`，不发送超长帧，连接保持可用。
- UDP 边界：`udp.data` body 65536 字节转发成功，65537 字节返回协议错误；65507 字节的 IPv4 最大报文走单帧。

### 5.3 性能与验收

- `python test/e2e_tcp_perf.py` 跑 3 次，取中位数，对比第 2.4 节基线。
- `python test/e2e_transport_perf.py` 跑 3 次，对比 TCP proxy 中位数。
- `python test/e2e_tcp_perf_matrix.py` 跑 1 次，观察 tiny / small / fragment 场景是否出现明显回退。
- `go test -race ./internal/control/... ./internal/client/... ./pkg/transport/... ./pkg/protocol/...`。
- `go vet ./...`（frps、frpc 分别执行）。

### 5.4 验收口径

| 项目 | 门槛 |
|---|---|
| 上行吞吐 | 3 次中位数 ≥ 1564 Mbps（基线 1612.41 的 97%） |
| 下行吞吐 | 3 次中位数 ≥ 8375 Mbps（基线 8633.81 的 97%） |
| TCP proxy 吞吐 | 3 次中位数 ≥ 3014 Mbps（基线 3107.38 的 97%） |
| 短连接稳定性 | ≥ 982 req/s，64 并发，失败数为 0 |
| 帧定界 | 控制连接与 work 连接都使用 4 字节长度字段；`0x00000000` 读 1 字节、`0xFFFFFFFF` 被 65 KiB 上限拒绝、66560 / 66561 边界用例通过；写入空帧返回错误 |
| work 连接增量 | 100 条公网连接下 ≤ 32 条 |
| 日志 | frps / frpc 无新增 WARN / ERROR |

## 6. 开发原则

本节引用 `docs/development-principles.md`，只写本轮的具体约束，不另立原则。

- 极简核心（§1）：只实现阶段 1 的单流复用。不写多流调度、每流窗口、fan-out、权重、哈希；不新增抽象层；直接复用现有 `tcpWorkConnPool`、`Release`、`Retire`。传输层保留 4 字节长度字段一种实现，只收紧上限，不保留新旧两套定界和格式开关。
- 激进更新（§2）：协议版本 3 → 4，只保留帧化这一种数据面实现。不保留 raw relay 开关，不做 v3 / v4 双协议，不写兼容桥。
- 单一来源（§3）：work 连接的 idle / busy 状态只由 `tcpWorkConnPool` 和 `tcpWorkConnHandle` 持有；不在 session、relay、诊断代码里复制一份连接状态。整帧负载上限只由 `transport.MaxFramePayload` 持有，业务 body 上限只由 `protocol.MaxDataBodyLen` 持有；两处都用常量名引用，不在调用点写字面量。
- 边界检查（§4）：长度字段编码和 1–66560 负载范围只在 `pkg/transport` 校验一次；业务头最小长度、`streamId`、`requestId`、body 上限只在 `pkg/protocol` 校验一次；`config.push` 的 65536 字节上限只在 `configsync` 写帧前检查一次。relay 循环不重复做入口校验。配置和 HTTP 报文规则不变：未知字段忽略，已知字段类型错误拒绝。
- 结构重构（§5）：新代码按职责放在现有包内，不新增中转层；单个文件接近 1000 行或职责混杂时，按 `docs/development-principles.md` 的目录规则拆成子目录。Go 包依赖保持无环。
- 删除优先（§6）：raw relay 复制函数、协议文档中的 raw relay 段落、只验证 `io.Copy` 的测试随实现一起删除；不保留「以后可能有用」的旧分支。
- 测试覆盖（§7）：覆盖流结束回收、半关闭、异常中止、会话替换、连接关闭、连续复用、版本拒绝；删除失效的 raw relay 测试。
- 文档跟随实现（§8）：`docs/protocol.md`、`docs/frps/technical-design.md`、`docs/frpc/technical-design.md`、测试文档与代码同一批提交，描述只保留帧化后的行为。
- 语言风格（§9）：沿用 `work 连接`、`stream`、`idle`、`busy`、`pool`、`session` 等项目术语；不引入比喻词和自造术语。

## 7. 当前进度

- 性能基线已完成并归档到 `docs/progress/2026-11-09.md`。
- 本轮代码尚未开始。

参考：`docs/progress/README.md`
