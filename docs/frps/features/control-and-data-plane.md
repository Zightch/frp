# 控制面与数据面

## 当前能力

- 控制端口 `7000` 提供统一的明文 / TLS 传输；TLS 由全局 `frpc_tls` 入口证书是否启用决定，控制连接和 work 连接共用同一模式。`frpc --tls` 需与服务端一致，不一致时在传输层直接失败。
- `frpc` 使用 `client_id + client_secret` 通过 challenge / proof 登录；同一 `proxy_group` 同时只允许一个在线客户端。
- 登录成功后下发整组 `config.push`，`frpc` 返回 `config.ack` 后启动 listener。
- 在线热重载：整组冻结、整组完整快照下发、`ack` 后 listener 重建。
- TCP / UDP 单端口与范围映射，端口范围 `1..65535`。
- TCP 多流复用：一条 work connection 可并发承载多条流，单连接不设并发上限；接收方按水位发送 `stream.pause` / `stream.resume`。
- UDP 会话按公网客户端地址和端口区分，同一 UDP 隧道可承载多个并发会话。
- 限速只在 `frps` 单端口 TCP / UDP 数据面执行，`frpc` 不执行限速，也不接收限速字段。
- 诊断面可查看连接速率、断开连接并抓包；抓包产物为 `.pcap.gz`。

`frps` 启动时不扫描代理端口，也不预判端口冲突；没有 `frpc` 在线时，隧道不会尝试监听，状态保持 `启用`。

实现细节见 [控制面技术设计](../technical/control-plane.md)，协议语义见 [协议文档](../../protocol.md)，限速模型见 [限速策略设计](../design/rate-policy.md)。
