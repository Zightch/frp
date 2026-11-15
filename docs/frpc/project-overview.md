# frpc 项目概览

## 1. 当前定位

`frpc` 当前是一个极简正向代理客户端，只做三件事：

- 连接 `frps`
- 领取配置
- 执行本地 TCP/UDP 转发

当前不承担管理、策略、观测或反向代理职责；默认不承载任何非必要的权威功能。

行为底线见 [technical-design.md](technical-design.md) 的「项目原则」：稳定性（同组第二个登录拒绝）、信息密度（过程信息进 `--debug`）、及时性（控制会话固定 `5s` 重连）。

## 2. 当前已交付范围

当前 `frpc` 已具备：

- CLI 参数：
  - `--server`
  - `--key`
  - `--tls`
  - `--debug`
  - `--version`
- 固定长度 `key` 解析：
  - `client_id`：`32` 位小写 hex
  - `client_secret`：`64` 位小写 hex
- 登录握手：
  - 带 `--tls` 时先在同一 TCP 连接完成 TLS handshake
  - `transport.client_hello`
  - `auth.begin`
  - `auth.challenge`
  - `auth.finish`（token + HMAC-SHA512 proof）
  - `server.hello`
- 首次 `config.push` / `config.ack`
- 同一控制连接上的后续在线 `config.push` / `config.ack`
- 心跳保活
- `tcp work pool` 预热、补池和跨 session 重建
- TCP 单端口转发
- TCP 连续范围映射
- 同一条 work connection 按 `streamId` 并发承载多条 TCP 流；每流按水位收发 `stream.pause` / `stream.resume`
- UDP 单端口转发
- UDP 连续范围映射
- 断线后固定 `5s` 重试：每次失败后起一个一次性定时器，连接成功或进程退出即结束；不做指数退避
- 一次断线只在进入重连状态时输出一行「重连 frps 中...」，后续 attempt 只在 `--debug` 下可见
- 登录冲突按冲突退避重试，不直接退出
- 本地拨号或本地读写失败后的错误回传
- tunnel 启动日志格式为 `隧道[名称] 已启动 <协议> <远端端口> -> <本地目标>`

## 3. 当前边界

下面这些内容当前不属于 `frpc` 的职责：

- 本地管理页面
- 本地复杂配置文件
- 反向代理
- 本地 ACL
- 权威限速策略
- 服务端限速执行
- 服务端抓包执行
- 本地 UDP idle timer
- 多客户端接管和仲裁逻辑

`frpc` 当前只执行来自 `frps` 的指令，不自行决定隧道规则。

## 4. 当前目录

```text
frpc/
├── cmd/frpc/
├── internal/client/
├── internal/config/
└── go.mod
```

`internal/client` 当前文件边界：

- `client.go`
- `login.go`
- `session.go`
- `work_conn.go`
- `work_conn_mux.go`
- `work_pool.go`
- `tcp_work_pool.go`
- `tcp_work_runtime.go`
- `targets.go`
- `tcp_bridge.go`
- `udp_bridge.go`
- `runtime_info.go`
- `reconnect.go`
- `config_push_validation.go`
- `remote_error.go`

共享协议、流控、传输和数据面读缓冲复用 `frps/pkg/protocol`、`frps/pkg/streamflow`、`frps/pkg/transport` 与 `frps/pkg/framebuf`。

## 5. 当前运行方式

```text
frpc --server 1.2.3.4:7000 --key <key> [--tls]
```

日志级别通过环境变量控制：

- `FRPC_LOG_LEVEL=debug|info|warn|error`

## 6. 当前生命周期

当前启动后流程固定为：

1. 校验 `server`
2. 解析 `key`
3. 建立控制连接
4. 登录
5. 接收首次配置
6. 回 `config.ack`
7. 预热 idle `tcp work connection`
8. 启动心跳和读循环
9. 等待后续 `config.push`、`udp.*` 和 work conn 上的 `stream.open`
10. 普通断线后固定 `5s` 后重试，不做指数退避

当前例外：

- 同一 `proxy_group` 已有其他 `frpc` 在线时同样按 `5s` 重试；错误消息会带当前在线 `frpc` 的 `ip:port`。
- 一次断线只输出一行「重连 frps 中...」，后续 attempt 只在 `--debug` 下可见。
- 登录失败不直接退出，进程持续重试。

## 7. 当前验证

`frpc` 当前已通过：

- `go test ./...`（`frpc/`）
- `python test/e2e_tcp_single.py`
- `python test/e2e_tcp_range.py`
- `python test/e2e_udp_single.py`
- `python test/e2e_udp_range.py`
- `python test/e2e_tcp_concurrency.py --concurrency 512`

更细说明见：

- [frpc 技术设计](technical-design.md)
- [frpc 开发文档](development-guide.md)
- [frpc 测试与调试文档](testing-debugging.md)
