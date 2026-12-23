# frps 管理 API

## 管理会话

业务接口都要求管理会话。

会话传递方式：

- `frps_management_session` Cookie
- `Authorization: Bearer <token>`

## 健康检查

- `GET /healthz`
- `GET /readyz`
- `GET /api/v1/healthz`

## 系统信息

- `GET /api/v1/system/info`（需要管理会话） -> `{pid, version, started_at, uptime_seconds}`

## 认证接口

- `GET /api/v1/auth/state`
- `POST /api/v1/auth/init`
- `POST /api/v1/auth/challenge`
- `POST /api/v1/auth/login`
- `POST /api/v1/auth/takeover`
- `GET /api/v1/auth/session`
- `POST /api/v1/auth/logout`

管理登录接口返回：

- `POST /api/v1/auth/login` 空闲成功 -> `200 {initialized, authenticated, expires_at}`
- `POST /api/v1/auth/login` 占用等待 -> `409 {error, error_code: "management_admin_occupied", details: {pending_login_ticket, observed_generation}}`
- `POST /api/v1/auth/takeover` 顶掉成功 -> `200 {initialized, authenticated, expires_at}`
- `POST /api/v1/auth/takeover` 页面失效 -> `409 {error: "页面已失效，请重新登录", error_code: "management_takeover_stale"}`

占用、顶号和等待语义见 [管理面与 WebUI](../features/management-surface.md#管理认证)。

## `proxy_group` 接口

- `GET /api/v1/proxy-groups`
- `POST /api/v1/proxy-groups`
- `PATCH /api/v1/proxy-groups/{id}`
- `DELETE /api/v1/proxy-groups/{id}`
- `POST /api/v1/proxy-groups/{id}/key`
- `GET /api/v1/local-ips`

`GET /api/v1/local-ips` 返回特殊监听选项 `any`、`0.0.0.0`、`::`，以及当前本机 IPv4/IPv6 地址。`any` 是持久化值，表示同时监听 `0.0.0.0` 与 `::`。

## 隧道接口

- `GET /api/v1/tunnels`
- `POST /api/v1/tunnels`
- `PATCH /api/v1/tunnels/{id}`
- `DELETE /api/v1/tunnels/{id}`

隧道接口的通用请求字段为 `group_id`、`name`、`protocol`、`remote_type`、`remote_start`、`remote_end`、`local_host`、`local_start`、`local_end`、`enabled`。

UDP 隧道额外支持 `max_udp_sessions`，取值为 1 到 4294967295 的整数。创建时省略使用 4096，更新时省略保留原值。UDP 隧道的 `TunnelView` 返回配置值。TCP 隧道不接受该字段。修改单隧道上限会触发分组配置刷新。

当前返回：

- `GET /api/v1/tunnels` -> `{items: TunnelView[]}`
- `POST /api/v1/tunnels` -> `{item: TunnelView}`
- `PATCH /api/v1/tunnels/{id}` -> `{item: TunnelView}`

请求中的未知字段忽略，不报错，也不写库。

如果隧道已经绑定限速策略，则当前不允许直接把它改成 `remote_type=range`；应先解绑对应限速策略。

`TunnelView.status` 只有 `启用 / 禁用 / 异常`。`异常` 的 `status_reason` 来自最近一次真实 listener `bind` 失败或 `effective_ip` 不可绑定；端口冲突原因包含占用该端口的进程名与 PID。

## 限速策略接口

- `GET /api/v1/rate-policies`
- `POST /api/v1/rate-policies`
- `PATCH /api/v1/rate-policies/{id}`
- `DELETE /api/v1/rate-policies/{id}`
- `GET /api/v1/rate-policies/{id}/bindings`
- `PUT /api/v1/rate-policies/{id}/bindings`

`POST /api/v1/rate-policies` 与 `PATCH /api/v1/rate-policies/{id}` 当前使用统一请求体：

- `name`
- `mode = independent | shared`
- `downlink = {value, unit}`
- `uplink = {value, unit}`

方向定义与 `docs/frps/design/rate-policy.md` §10 一致：`downlink` 是公网客户端到本地服务，`uplink` 是本地服务到公网客户端。

约束固定为：

- `unit` 只允许 `K / M / G`
- 省略 `unit` 时默认按 `M`
- 速率内部统一归一为 `bps`
- `value` 必须大于 `0`

当前返回：

- `GET /api/v1/rate-policies` -> `{items: RatePolicyView[]}`
- `POST /api/v1/rate-policies` -> `{item: RatePolicyView}`
- `PATCH /api/v1/rate-policies/{id}` -> `{item: RatePolicyView}`
- `GET /api/v1/rate-policies/{id}/bindings` -> `{items: RatePolicyBindingView[]}`
- `PUT /api/v1/rate-policies/{id}/bindings` -> `{items: RatePolicyBindingView[]}`

`PUT /api/v1/rate-policies/{id}/bindings` 当前请求体：

- `tunnel_ids: number[]`

当前 binding 约束固定为：

- 只允许绑定单端口 TCP / UDP 隧道
- range 隧道不可绑定
- 一个隧道最多绑定一个限速策略
- `PUT` 提交的是当前策略最终应持有的完整隧道集合
- 目标集合中的隧道如果已绑定其他策略，会在同一次提交里直接迁移到当前策略
- 不在目标集合中的当前绑定隧道，会在同一次提交里解绑
- 删除隧道时自动删除对应 binding
- 删除 `proxy_group` 时，其下隧道和 binding 一起删除
- 删除仍有 binding 的限速策略会被拒绝

## 证书资产接口

- `GET /api/v1/certificate-assets`
- `POST /api/v1/certificate-assets/upload`
- `POST /api/v1/certificate-assets/paste`
- `POST /api/v1/certificate-assets/generate`
- `PATCH /api/v1/certificate-assets/{id}`
- `GET /api/v1/certificate-assets/{id}/delete-impact`
- `DELETE /api/v1/certificate-assets/{id}`
- `GET /api/v1/certificate-assets/{id}/download-options`
- `GET /api/v1/certificate-assets/{id}/download`

当前 `PATCH` 只允许改：

- `name`
- `remark`

## 入口证书接口

- `GET /api/v1/settings/entry-certificates`：返回每个使用点的聚合状态和绑定证书列表
- `POST /api/v1/settings/entry-certificates/{usage_type}`：新增一张绑定，请求体 `{"asset_id": 3}`
- `DELETE /api/v1/settings/entry-certificates/{usage_type}/{asset_id}`：移除单张绑定
- `DELETE /api/v1/settings/entry-certificates/{usage_type}`：解绑全部

`usage_type` 取值：

- `webui_https`：WebUI HTTPS 服务端证书集合
- `frpc_tls`：frpc 登录监听口 TLS 服务端证书集合

两个使用点都允许多张绑定，服务端在 TLS 握手阶段按客户端 SNI 选择证书，规则见 [证书绑定设计 §4.1](../design/certificate-binding.md#41-选择规则)。

`GET` 返回结构：

```json
{
  "items": [
    {
      "usage_type": "frpc_tls",
      "status": "enabled",
      "bindings": [
        {
          "asset_id": 3,
          "asset_name": "staticplant.top",
          "status": "enabled",
          "is_default": true,
          "effective_names": ["staticplant.top", "www.staticplant.top"],
          "dns_names": ["staticplant.top", "www.staticplant.top"],
          "ip_addresses": [],
          "not_after": "2026-11-07 23:59:59.000000",
          "resolved_chain_length": 1,
          "created_at": "2026-08-10 14:10:25.000000"
        }
      ]
    }
  ]
}
```

字段语义：

- `is_default`：无 SNI 或没有证书匹配时实际使用的证书，同一用途内最多一张
- `effective_names`：按选择规则由这张证书实际承接的域名 / IP；被其他证书覆盖的域名不在这里出现

约束：

- 同一资产在同一使用点下只能绑定一次，重复绑定返回 `409 certificate_usage_exists`
- 绑定前必须能解析出可用的 `tls.Certificate`，否则返回 `422 certificate_usage_validation_failed`
- 移除不存在的绑定返回 `404 certificate_usage_not_found`
- 全部绑定都不可加载时，`frpc_tls` 控制端口退回明文，`webui_https` 退回 HTTP
- 服务端按 `cert_validate_interval_ms` 周期重算两个使用点，集合变化才热替换，集合不变不触发 reload

## UDP 会话设置接口

在 WebUI 的「系统设置 → UDP 会话」修改全局上限。这两个接口均要求管理会话。

- `GET /api/v1/settings/udp-sessions` 返回 `max_udp_sessions`、`default_global` 和 `default_tunnel`。
- `PUT /api/v1/settings/udp-sessions` 接受 `{"max_udp_sessions":16384}`，范围与单隧道上限相同，成功后返回更新后的设置。

全局和隧道上限同时生效。降低全局上限后，新会话准入和周期性空闲清理会按最近活动顺序回收超额会话。上限应按可用内存和套接字资源配置。

## 超时设置接口

- `GET /api/v1/settings/timeouts`
- `PUT /api/v1/settings/timeouts`，请求体 `{"values": {...}}`，必须包含全部可调字段
- `POST /api/v1/settings/timeouts/reset`
- `GET /api/v1/settings/timeouts/history`
- `GET /api/v1/settings/timeouts/history/{version}`
- `POST /api/v1/settings/timeouts/history/{version}/restore`

值统一使用整数毫秒。响应同时返回当前值、默认值、每项范围、固定项和更新时间。所有写操作都要求管理会话，并通过 `timeouts.Service` 更新数据库、历史和运行时 `Provider`。

入口证书校验间隔由 `cert_validate_interval_ms` 控制：默认 `600000`（10 分钟），允许范围 `30000` 到 `86400000`（30 秒到 1 天），修改后刷新循环立即按新间隔计时。

## 路径前缀

`webui.path_prefix` 不只影响前端页面，也会给管理面额外提供同前缀别名：

- `/healthz`
- `/readyz`
- `/api/v1/*`

根路径 API 继续保留。

## 诊断接口

诊断接口都需要管理会话，前缀 `/api/v1/diagnostics`：

- `GET /system`：当前宿主指标和两分钟历史
- `GET /groups`：分组在线表
- `GET /groups/{id}/connections`：隧道汇总与连接列表
- `POST /connections/{key}/close`：断开一条连接
- `POST /connections/{key}/captures`：开始抓包
- `GET /captures`：抓包记录
- `POST /captures/{id}/stop`：停止抓包
- `GET /captures/{id}/download`：下载 `.pcap.gz`
- `DELETE /captures/{id}`：删除记录与文件

连接 key 为 `groupID-kind-connectionID`，`kind` 取 `tcp_stream` 或 `udp_session`。这些 `GET` 请求在管理接口日志中记为 `debug`。

同一连接同一时间只允许一个抓包任务；重复开始返回 `409`，错误信息为“抓包任务已存在，请直接去抓包页查看”。不同连接可以同时抓包，停止后可以重新开始。

## 当前未开放的接口

下面这些资源当前还不存在：

- 分组级批量断开
- 抓包内容在线解析

补充说明：

- 全局入口证书绑定走 `settings/entry-certificates`
- 可选资产列表统一走 `GET /api/v1/certificate-assets`
