# `proxy_group` 与隧道管理

## `proxy_group` 管理

当前管理面直接开放的 `proxy_group` 字段只有：

- `name`
- `effective_ip`
- `enabled`

创建 `proxy_group` 时：

- 自动生成完整登录 `key`
- 返回完整明文 `key` 一次
- 服务端只保存登录 `key` 的哈希

当前业务规则：

- `proxy_group` 名全局唯一
- `effective_ip` 只能是本机当前可用 IPv4、IPv6，或特殊值 `any`、`0.0.0.0`、`::`
- `effective_ip=any` 表示每个启用隧道同时监听 IPv4 `0.0.0.0` 和 IPv6 `::`
- `effective_ip` 是 `proxy_group` 级公网绑定地址
- 控制端口 TLS 是全局行为，由 `frpc_tls` 入口证书是否启用决定，不属于 `proxy_group` 字段
- 一个 `proxy_group` 固定只允许一个在线 `frpc`
- 禁用 `proxy_group` 后，新登录必须被拒绝

当前 `proxy_group` 返回还会附带运行态派生字段：

- `status`
- `status_reason`

语义固定为：

- `禁用`
- `启用`
- `异常`

## 隧道管理

当前只支持：

- `protocol = tcp | udp`
- `remote_type = single | range`

当前字段：

- `group_id`
- `name`
- `protocol`
- `remote_type`
- `remote_start`
- `remote_end`
- `local_host`
- `local_start`
- `local_end`
- `enabled`

当前校验：

- 端口必须在 `1..65535`
- `single` 模式要求本地和远端都为单端口
- `range` 模式要求本地和远端跨度一致
- `local_host` 必须是合法 IP 或 hostname

## 端口占用

管理面写库不检查端口冲突，也不预判组内或组间占用。一个端口能否使用只由运行时 `bind` 结果决定。

监听失败时，`status_reason` 记录协议、监听地址和失败原因。端口冲突原因同时携带占用进程的进程名与 PID；能解析且 PID 等于本进程时，原因标记 `（本进程）`。WebUI header 展示本进程 PID，用于直接比较。

## 隧道状态

当前管理 API 会返回隧道运行态派生状态：

- `禁用`
- `异常`
- `启用`

优先级固定为：

1. `proxy_group` 或隧道禁用
2. listener `bind` 失败或 `effective_ip` 当前不可绑定
3. 其余情况

`status_reason` 用于承接：

- 外部端口占用，包含占用进程名与 PID
- listener `bind` 失败
- `effective_ip` 当前不可绑定

## 在线热重载

`proxy_group` 在线时，管理面更新该组或名下隧道后会调用 `refreshGroups`。下列变更会让快照版本变化并触发整组热重载：

- `proxy_group` `name`、`enabled`、`effective_ip`
- 隧道新增 / 删除
- 隧道 `name`、监听空间、本地目标和 `enabled` 相关字段

快照版本取自该组及其隧道、限速绑定的 `updated_at` 最大值。快照比较包含隧道名，所以修改 `proxy_group` 名称或隧道名称也会让版本变化，触发整组完整快照下发，并在 `config.ack` 后重建 listener。

控制端口 TLS 不是分组字段，行为见 [证书绑定设计 §5](../design/certificate-binding.md#5-控制链路关系)。

在线热重载固定为：先写库成功，再冻结该 `proxy_group` 旧 listener 与活动 TCP/UDP 运行态，下发整组完整快照，等待 `frpc config.ack(status=ok)` 后按新快照重建 listener。实现见 [控制面技术设计 §在线热重载](../technical/control-plane.md#在线热重载)。
