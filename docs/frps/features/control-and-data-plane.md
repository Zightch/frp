# 控制面与数据面

## 启动顺序

当前 `frps` 在开放控制端口和管理端口前只完成证书资产运行时准备。代理端口由 `control_listen_addr` 配置，默认端口是 `7000`。

`frps` 启动时不扫描端口，也不预判端口冲突。没有 `frpc` 在线时，隧道不会尝试监听，`status` 保持 `启用`。

## frpc 登录

控制端口 `7000` 只有一个统一的传输模式：全局 `frpc_tls` 入口证书启用时，所有 `frpc` 连接（控制连接和 worker 连接）在接受后、读取任何业务帧之前完成 TLS 握手；未启用时所有连接保持明文。TLS 不依赖 `client_id` 或分组，`frpc --tls` 必须与服务端状态一致。

TLS 之后的登录流程不查分组，直到 challenge/proof 校验通过才加载 `proxy_group`：

```text
if 控制端口启用 TLS:
    TLS handshake
frpc -> transport.client_hello(client_id)
frpc -> auth.begin(client_id)
frps -> auth.challenge(salt, token)          # 无条件下发
frpc -> auth.finish(token, proof)
frps -> resolve proxy_group + verify proof
frps -> server.hello
frps -> config.push
frpc -> config.ack
frps -> start listeners
```

当前会检查：

- 控制端口启用 TLS 时，TLS 握手是否在首帧之前完成
- `transport.client_hello` 是否先到达
- `auth.begin` 中的 `client_id` 是否与 `transport.client_hello` 一致
- challenge token 的签名、过期、连接绑定和 `client_id` 绑定是否有效
- proof 是否匹配；不匹配时统一返回 `1110 auth_failed`，不暴露 `client_id` 是否存在
- proof 通过后才检查 `proxy_group` 是否存在、是否启用
- 当前 `proxy_group` 单客户端槽位是否已被占用

## 配置快照

当前登录和在线热重载都走同一条 `ConfigSnapshot` 路径。

快照当前包含：

- `configVersion`
- `generatedAtMs`
- `tunnels`

当前 `tunnels` 快照只包含端口映射和本地目标：

- `tunnelName`
- wire tunnel id
- `protocol`
- `tunnelFlags`
- `remoteStart` / `remoteEnd`
- `localHost`
- `localStart` / `localEnd`
- `revision`

当前仍不下发：

- ACL
- 限速策略执行字段
- 抓包控制
- 反向代理配置
- 任何证书或私钥材料

限速策略和抓包都只保留在 `frps` 本地运行态，不进入 `config.push`。

当前限速模型已经收敛为独立 [限速策略设计](../design/rate-policy.md)。当前 `frps` 已在单端口 TCP / UDP 数据面接入令牌桶执行；`frpc` 不执行限速，也不接收限速字段。

## 运行态恢复

启动后后台会固定轮询“当前没有 listener 的启用 tunnel”：

- 对离线 `proxy_group`，只负责写入和清理 runtime issue
- 对在线但只拉起了部分 tunnel 的 `proxy_group`，恢复后会直接在现有 session 上补启动缺失 tunnel
- 如果该 session 之前因 `effective_ip` 失效收到的是空配置，恢复时会先补发完整快照，再等待 `ack`，之后才恢复 listener

## TCP 转发

当前 TCP 行为：

- listener 只在对应 `config.ack` 后启动
- `frps` 为在线 session 维持 `tcp work connection` 池，每条连接可并发承载多条流
- 公网连接进入后，`frps` 选择活跃流最少的连接，再分配 `streamId`；单连接并发流不设上限
- `frps` 在该 work conn 上发送 `stream.open`
- `frpc` 返回 `stream.opened`
- 成功建链后，两个方向用 `stream.data` / `stream.close` 转发
- 接收缓冲跨过水位时，接收方发 `stream.pause` / `stream.resume`，发送方停读该流的源连接，拥塞控制交还 TCP
- 限速只在 `frps` 数据面执行，按 `streamId` 归属
- 两个方向都半关闭后，释放这条流占用的并发槽位，连接继续服务其他流
- 读写失败、reload、重连或 shutdown 时，关闭该 work conn，其上的所有流一起失败

## UDP 转发

当前 UDP 行为：

- 第一次看到某个公网会话时，`frps` 发送 `udp.open`
- 首包和后续包都通过 `udp.data` 转发
- `sessionId` 由 `frps` 分配
- `frps` 按 `tunnelId + remotePort + public client addr` 识别会话
- 限速只在 `frps` 数据面执行，且保持整包等待、不拆 datagram
- `frpc` 不做本地 idle timer
- `frps` 空闲约 `30s` 后删除会话并发送 `udp.close`

## 连接计量

`frps` 在中继读取到数据时累加连接字节数：

- TCP 两个方向各一个计数器：客户端到后端、后端到客户端。
- UDP 按每个数据报的 payload 长度累加。
- 计数器挂在运行时 `Stream` / `UDPSession` 上，只被诊断面读取。
- 诊断面每秒读取一次运行时连接快照，用相邻两次计数差算出每条连接、每条隧道和每个分组的吞吐。
- 诊断面不使用“上行 / 下行”字样：`to_backend`（客户端到后端）显示为“送入后端”，`to_client`（后端到客户端）显示为“送回客户端”。这两个方向与限速策略的 `downlink` / `uplink` 一一对应，定义见 `docs/frps/design/rate-policy.md` §10。

## 抓包

抓包从 `frps` 自己的连接上取数据：

- 中继读取到 payload 时，如果该连接挂了抓包 sink，就复制一份交给 sink。
- sink 把两个方向的 payload 按到达顺序交给 `pkg/tap`，由它序列化成 pcap：链路类型 `101`，IPv4 / IPv6 和 TCP / UDP 头用连接两端地址与端口合成，序号按方向累加。
- 合成的两端固定为公网客户端地址（实际访问 frps 的源地址与端口）和隧道后端目标地址（`local_host` 加映射后的本地端口），不使用 frps 的公网监听地址。
- 写入时套一层 gzip，文件名为 `<id>-<分组>-<隧道>-<时间>.pcap.gz`，放在 `capture.dir`。
- 同一连接同一时间只允许一个抓包；不同连接可以同时抓包。重复启动返回“抓包任务已存在，请直接去抓包页查看”。
- 抓包不引入任何抓包库，也不调用 `tcpdump`；只覆盖 frps 转发的连接，不采集系统其他连接。
