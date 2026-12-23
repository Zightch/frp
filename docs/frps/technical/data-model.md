# frps 数据模型

## 两层配置

当前数据明确分成两层：

- 持久化配置
  - 数据库中的 `proxy_groups`、`tunnels`、`udp_session_limits`、`rate_policies`、`rate_policy_bindings`、`certificate_assets`、`certificate_asset_relations`、`certificate_asset_usages`
- 运行时配置
  - `internal/control/repo` 从 SQL row 投影出来的 `GroupRuntime` / `ConfigSnapshot`
  - `internal/control/domain/runtime` 定义运行时模型和 desired/applied snapshot 转换
  - `internal/certassets` 准备出来的系统 CA 和资产运行时

`capture_records` 不属于上面两层配置：它保存抓包任务元数据，只服务于运行诊断页。

## `proxy_groups`

当前核心字段：

- `id`
- `name`
- `client_id`
- `client_secret_hash`
- `effective_ip`
- `enabled`
- `created_at`
- `updated_at`

服务端只保存 `client_id` 与 `client_secret_hash`，不保存明文登录 `key`。

当前运行时实际消费：

- `id`
- `name`
- `client_secret_hash`
- `effective_ip`
- `enabled`
- `updated_at`

`effective_ip` 为非空字符串。除具体本机地址及 `0.0.0.0`、`::` 外，特殊值 `any` 表示双栈监听；运行时会将其展开为一个 IPv4 wildcard listener 和一个 IPv6 wildcard listener，不依赖单个 IPv6 socket 的 dual-stack 默认行为。

## `tunnels`

当前字段：

- `id`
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
- `created_at`
- `updated_at`

当前运行时实际消费：

- `id`
- `protocol`
- `remote_type`
- `remote_start`
- `remote_end`
- `local_host`
- `local_start`
- `local_end`
- `enabled`
- `updated_at`

补充语义：

- 如果隧道已经绑定限速策略，则当前不允许直接改成 `remote_type=range`；需要先解绑

## `udp_session_limits`

`id` 为主键，`0` 表示当前 frps 实例的全局设置，正数对应 `tunnels.id`。`max_sessions` 保存正整数上限。缺少记录时使用默认值，全局为 16384，单隧道为 4096。旧库启动时自动补建此表。

单隧道设置与隧道在同一事务中写入。转为 TCP、删除隧道或删除分组时同时删除对应记录。全局上限在事务提交后发布，单隧道上限随分组运行时快照生效。

## `rate_policies`

当前字段：

- `id`
- `name`
- `mode`
- `downlink_bps`
- `uplink_bps`
- `created_at`
- `updated_at`

当前语义：

- `name` 全局唯一
- `mode = independent | shared`
- `downlink_bps`、`uplink_bps` 是内部真实来源
- 管理 API 输入时用 `K/M/G`，落库后统一归一为 `bps`
- 当前不保存原始展示单位，不保存 burst

限速策略运行时投影进入 `GroupRuntime / ConfigSnapshot`，只在 `frps` 本地运行态和数据面执行；`frpc` 不执行限速，`config.push` 不下发限速字段。业务模型见 [../design/rate-policy.md](../design/rate-policy.md)。

## `rate_policy_bindings`

当前字段：

- `id`
- `rate_policy_id`
- `tunnel_id`
- `created_at`
- `updated_at`

当前约束：

- `UNIQUE (tunnel_id)`
- `INDEX (rate_policy_id)`
- 一个限速策略可以绑定多条隧道
- 一个隧道最多只能绑定一个限速策略
- 当前只允许绑定单端口 TCP / UDP 隧道
- range 隧道不进入这张绑定表
- 删除隧道时，对应 binding 必须一起删除
- 删除 `proxy_group` 时，其下隧道和对应 binding 一起删除
- 删除仍有 binding 的限速策略时，管理 API 默认拒绝

## `certificate_assets`

当前字段：

- `id`
- `name`
- `remark`
- `source`
- `asset_type`
- `format_type`
- `crt`
- `crt_hash`
- `key`
- `created_at`
- `updated_at`

当前语义：

- `source = upload | generated`
- `asset_type = certificate | ca`
- `format_type` 当前固定为 `pem`
- `crt_hash` 用于快速候选去重
- `source=generated` 时，`crt` 只保存当前节点一张证书
- `source=upload` 时，`crt` 允许保留原始多证书 PEM 结构

## `certificate_asset_relations`

当前字段：

- `id`
- `child_asset_id`
- `parent_asset_id`
- `relation_type`
- `created_at`
- `updated_at`

当前语义：

- `relation_type` 当前固定为 `issued_by`
- `child_asset_id` 唯一，保证只有一个直接上游
- `parent_asset_id` 只允许引用生成 CA
- 上传资产不进入这张关系表

当前模型只支持树状单父关系，不支持：

- 多父
- 交叉签名
- AIA 自动补链入库

## `certificate_asset_usages`

当前用途是全局入口证书绑定层。

当前字段：

- `id`
- `usage_type`
- `asset_id`
- `created_at`
- `updated_at`

当前 `usage_type`：

- `webui_https`
- `frpc_tls`

当前约束：

- `UNIQUE (usage_type, asset_id)`
- 服务端证书用途只允许绑定 `asset_type=certificate` 且带私钥的资产
- `webui_https` 与 `frpc_tls` 允许多条绑定，语义是服务端证书集合
- 多条绑定的顺序由自增 `id` 决定，表里没有额外的排序或默认标记字段

当前运行时边界：

- 控制端口 TLS 由全局 `frpc_tls` 是否存在可用证书决定，不属于 `proxy_groups` 或隧道表字段
- 入口证书集合在握手阶段按客户端 SNI 选择，规则见 [证书绑定设计 §4.1](../design/certificate-binding.md#41-选择规则)
- 入口证书集合按超时设置 `cert_validate_interval_ms` 周期重算，证书过期后不再被优先选择

详见 [../design/certificate-binding.md](../design/certificate-binding.md)。

## `capture_records`

当前字段：

- `id`
- `group_id`
- `group_name`
- `tunnel_id`
- `tunnel_name`
- `protocol`
- `connection_kind`
- `connection_id`
- `client_addr`
- `format`
- `status`
- `file_name`
- `packet_count`
- `byte_count`
- `error`
- `started_at`
- `stopped_at`

当前语义：

- `format` 固定为 `pcap`，文件按 gzip 压缩，扩展名 `.pcap.gz`
- `status = active | stopped | interrupted | failed`
- `group_name`、`tunnel_name` 是开始抓包时的名称快照，后续改名不回写
- `file_name` 是 `capture.dir` 下的文件名，删除记录时连带删除文件
- frps 启动时把上次遗留的 `active` 记录标为 `interrupted`
