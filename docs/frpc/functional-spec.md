# frpc 功能文档

## 1. 当前功能范围

`frpc` 当前支持：

- 连接 `frps`
- challenge/response 登录
- 接收配置
- 执行 TCP 转发
- 执行 UDP 转发
- 自动重连

`frpc` 当前不支持：

- 本地 WebUI
- 本地复杂配置
- 反向代理
- 本地 ACL
- 服务端限速感知
- 本地 UDP idle timer

## 2. 启动功能

当前命令：

```text
frpc --server 1.2.3.4:7000 --key <key> [--tls] [--debug]
frpc --version
```

当前要求：

- `server` 必填，必须是合法的 `host:port`，host 非空，端口 1–65535
- `key` 必填，必须是 `96` 位小写 hex
- `--tls` 表示客户端按 TLS 连接控制端口 `7000`；服务端 `frpc_tls` 是否启用必须与之一致
- `--debug` 输出详细运行信息；未指定时日志级别由 `FRPC_LOG_LEVEL` 控制
- `--version` 打印版本后退出，不建立连接

## 3. 登录功能

当前 `frpc` 用 `key` 完成 challenge/response 登录：带 `--tls` 时先在同一 TCP 连接上完成 TLS handshake，再在 TLS 内交换登录帧；登录成功后收到 `server.hello` 和首次 `config.push`。登录协议细节见 [§6.4](../protocol.md#64-authfinish)、[§6.6](../protocol.md#66-登录时序)。

TLS 是控制端口的统一行为：服务端启用 `frpc_tls` 时，所有 `frpc` 连接（控制连接和 worker 连接）都必须在发送任何业务帧之前完成 TLS；未启用时所有连接保持明文。登录阶段读取超时固定为 `15s`，覆盖服务端的失败随机延迟。

模式不匹配时：

- 服务端启用 TLS 而客户端未带 `--tls`：客户端发送的明文帧无法通过服务端 TLS 握手，连接被关闭。
- 服务端未启用 TLS 而客户端带 `--tls`：客户端 TLS 握手失败，`frpc` 输出原始 TLS 错误。
- 两种情况都不发送业务错误帧，也不暴露 `client_id` 是否存在。
- proof 错误、token 无效或分组不存在统一返回 `1110 auth_failed`，`frpc` 不区分具体原因。

当前失败后行为：

- 输出错误
- 登录失败不直接退出，进程保持运行并按固定 `5s` 重试
- 一次断线只输出一行「重连 frps 中...」，重试细节只在 `--debug` 下可见

重试间隔和日志级别的约定见 [技术设计 §1.1](technical-design.md#11-项目原则)。

## 4. 配置接收功能

当前 `frpc` 会接收：

- `configVersion`
- `generatedAtMs`
- `tunnels`

当前处理规则：

- 新快照会先与旧快照对比，形成新增 / 删除 / 替换分类
- 返回 `config.ack` 前，先关闭当前全部活跃 TCP stream 和 UDP session
- 本地资源清理完成后再替换运行态快照，并更新 `lastAckedConfigVersion`
- 同一控制连接后续仍可能再次收到新的整组 `config.push`
- tunnel 名称和端口映射字段属于当前执行快照的一部分，会参与热重载替换判定
- 当前不接收 ACL、限速、抓包等仅在 `frps` 生效的运行时策略

服务端侧的整组热重载规则见 [协议 §8.3.1](../protocol.md#831-在线整组热重载约定)。

## 5. TCP 转发功能

当前 TCP 行为：

1. 登录成功后按 `server.hello` 预热 idle `tcp work connection`
2. 在某条 work conn 上收到 `stream.open`
3. 根据 `tunnelId` 和 `remotePort` 解析本地目标
4. 拨号本地 TCP 服务
5. 成功后回 `stream.opened(status=ok)`
6. 失败后回 `stream.opened(status=error)`
7. 成功建链后，在该 work conn 上用 `stream.data` / `stream.close` 双向转发本地 TCP 字节
8. 接收缓冲跨过高水位时回 `stream.pause`，排水到低水位时回 `stream.resume`；收到 `stream.pause` 时停读该流的本地后端连接
9. 两个方向都半关闭后，回收本地连接，同一 work conn 继续承载其他流
10. 本地读写失败、暂停超时或收到中止帧时，只关闭当前流，其他流继续转发
11. work 连接读写失败、连接级协议错误、reload、重连或服务端关闭时，关闭受影响的 work 连接及其上的所有流

当前要求：

- 一帧只能影响它自己的 `streamId`
- 不得回退到 `control connection` 承载 TCP 业务字节

## 6. UDP 转发功能

当前 UDP 行为：

1. 收到 `udp.open`
2. 根据 `tunnelId` 和 `remotePort` 解析本地目标
3. 建立本地 `UDPConn`
4. 收到 `udp.data` 时把 datagram 原样写给本地服务
5. 本地回包时用同一 `sessionId` 回发给 `frps`
6. 收到 `udp.close` 后释放本地 UDP session

当前行为约束：

- 不做本地 idle timer
- 不主动按本地时间清理空闲 UDP session
- 生命周期由 `frps` 裁决，规则见 [协议 §10.5](../protocol.md#105-udp-生命周期约定)

## 7. 范围映射功能

TCP/UDP 范围映射都按消息里的实际 `remotePort` 计算本地端口，规则见 [协议 §8.4](../protocol.md#84-端口范围执行约定)。

当前要求：

- `remotePort` 必须落在当前 tunnel 范围内
- 计算后的本地端口必须不超出本地范围

## 8. 重连功能

当前触发条件：

- 控制连接断开
- 登录阶段失败
- 读循环或心跳循环退出

当前行为：

- 清理本地 TCP stream
- 清理本地 UDP session
- 固定等待 `5s` 后重新连接，不退避
- 重新登录并重新同步配置

当前例外：

- 同一 `proxy_group` 已有在线 `frpc` 时同样按 `5s` 重试，不直接退出；错误消息会带当前在线 `frpc` 的 `ip:port`。

## 8.1 当前日志摘要

当前启用 tunnel 的启动日志格式：

```text
隧道[<名称>] 已启动 <协议> <远端端口> -> <本地目标>
```

其中：

- `<协议>` 为 `tcp` 或 `udp`
- `<远端端口>` 为单端口或端口范围
- `<本地目标>` 为 `local_host:local_port` 或端口范围

## 9. 当前不实现的能力

下面这些内容当前都不属于 `frpc`：

- 本地缓存复杂配置
- 多服务端接入
- 本地限速
- 本地抓包
- 本地规则系统
- 增量配置协议

新增这些能力时同步更新本文档。
