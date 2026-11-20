# frpc 项目概览

## 1. 当前定位

`frpc` 当前是一个极简正向代理客户端，只做三件事：

- 连接 `frps`
- 领取配置
- 执行本地 TCP/UDP 转发

当前不承担管理、策略、观测或反向代理职责；默认不承载任何非必要的权威功能。

行为底线见 [technical-design.md](technical-design.md) 的「项目原则」。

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
- 用 `key` 完成 challenge/response 登录（协议见 [§6.4](../protocol.md#64-authfinish)、[§6.6](../protocol.md#66-登录时序)）
- 首次 `config.push` / `config.ack`
- 同一控制连接上的后续在线 `config.push` / `config.ack`
- 心跳保活
- `tcp work pool` 预热、补池和跨 session 重建
- TCP 单端口转发
- TCP 连续范围映射
- 同一条 work connection 按 `streamId` 并发承载多条 TCP 流；每流按水位收发 `stream.pause` / `stream.resume`
- UDP 单端口转发
- UDP 连续范围映射
- 控制连接断开或登录失败后固定 `5s` 重试，不退出进程
- 一次断线只输出一行「重连 frps 中...」，重试细节只在 `--debug` 下可见
- 同一 `proxy_group` 已有在线 `frpc` 时按固定 `5s` 重试，不直接退出
- 本地拨号或本地读写失败后的错误回传
- tunnel 启动日志格式为 `隧道[名称] 已启动 <协议> <远端端口> -> <本地目标>`

## 3. 当前职责范围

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

## 4. 当前运行方式

```text
frpc --server 1.2.3.4:7000 --key <key> [--tls] [--debug]
frpc --version
```

`--debug` 输出详细运行信息，优先于环境变量。日志级别也可以用环境变量控制：

- `FRPC_LOG_LEVEL=debug|info|warn|error`

## 5. 当前生命周期

启动后先完成登录，领取首次配置并回 `config.ack`，然后进入转发和重连循环；控制连接断开后固定等待 `5s` 重新登录。

登录、配置领取和重连的具体行为分别见 [技术设计 §3](technical-design.md#3-控制连接设计) 和 [§8](technical-design.md#8-重连设计)。

## 6. 当前验证

验证命令与回归矩阵见 [仓库级回归入口](../regression-entry.md)。

更细说明见：

- [frpc 技术设计](technical-design.md)
- [frpc 开发文档](development-guide.md)
- [frpc 测试与调试文档](testing-debugging.md)
