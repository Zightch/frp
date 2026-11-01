# 证书绑定设计：入口证书与 Tunnel TLS

本文档描述 `certificate_assets` 之上的证书绑定层。当前已落地的范围包括：

- 全局入口证书
  - `webui_https`
  - `frpc_tls`
- tunnel 级 TLS
  - `tunnel_listen_server_cert`
  - `tunnel_listen_client_ca`
  - `tunnel_backend_client_cert`
  - `tunnel_backend_ca`

## 1. 目标

- 保持 `certificate_assets` 继续只保存原子证书资产。
- 用一层通用绑定表表达“谁在用哪张证书 / 哪组 CA”。
- 让 `frps` 监听侧和 `frpc` backend 侧都能复用同一套资产体系。
- 明确区分：
  - 入口证书绑定
  - `proxy_group` 控制链路 TLS 策略
  - tunnel 级 TLS 配置

## 2. 非目标

- 不做旧协议兼容层。
- 不做逐域名的独立绑定配置项，也不做证书优先级字段；多证书只按 SNI 自动选择。
- 不做 UDP tunnel TLS。
- 不做 TCP range tunnel TLS；tunnel TLS 只收束在单端口 TCP 隧道。
- 不做 tunnel 级独立资源接口；当前直接复用 `tunnels` 资源承载 TLS 配置。

## 3. 数据模型

### 3.1 `certificate_asset_usages`

当前结构：

- `id`
- `target_type`
- `usage_type`
- `target_id`
- `asset_id`
- `created_at`
- `updated_at`

当前约束：

- `UNIQUE (target_type, target_id, usage_type, asset_id)`
- `target_type=global` 时，`target_id=0`
- `target_type=tunnel` 时，`target_id=tunnels.id`

当前 `target_type`：

- `global`
- `tunnel`

当前 `usage_type`：

- 全局入口
  - `webui_https`
  - `frpc_tls`
- tunnel 监听侧
  - `tunnel_listen_server_cert`
  - `tunnel_listen_client_ca`
- tunnel backend 侧
  - `tunnel_backend_client_cert`
  - `tunnel_backend_ca`

绑定约束：

- 服务端证书 / 客户端证书用途只能绑定 `asset_type=certificate` 且 `key_present=true`
- CA 用途只能绑定 `asset_type=ca`
- `webui_https` 与 `frpc_tls` 允许多条绑定，语义是服务端证书集合，按 SNI 选择
- `tunnel_listen_client_ca` 与 `tunnel_backend_ca` 允许多条绑定，语义是 CA 池
- 多条绑定的顺序由 `id` 决定（自增即绑定先后），不引入额外的排序或默认标记字段
- 同一 usage 下同一资产只能绑定一次，由 `UNIQUE (target_type, target_id, usage_type, asset_id)` 约束

### 3.2 `tunnels`

除原有隧道字段外，当前新增：

- `listen_tls_mode`
- `listen_tls_load_system_ca`
- `backend_tls_mode`
- `backend_tls_server_name`
- `backend_tls_load_system_ca`
- `backend_tls_insecure_skip_verify`

当前模式值：

- `off`
- `tls`
- `mtls`

职责分层：

- `listen_tls_*` 只描述外网客户端到 `frps` 隧道监听器这一侧
- `backend_tls_*` 只描述 `frpc` 到后端目标这一侧
- 证书和 CA 的选择不写进 `tunnels` 表，而是通过 `certificate_asset_usages` 绑定

## 4. 运行时边界

### 4.1 `frps` 监听侧

`frps` 启动 TCP tunnel listener 时：

1. 读取 tunnel 的 `listen_tls_mode` / `listen_tls_load_system_ca`
2. 本地解析 `tunnel_listen_server_cert`
3. 本地解析 `tunnel_listen_client_ca` CA 池
4. 构造 `tls.Config`

当前策略：

- `off`：不套 TLS
- `tls`：`ClientAuth = tls.NoClientCert`
- `mtls`：`ClientAuth = tls.RequireAndVerifyClientCert`

CA 池规则：

- `listen_tls_load_system_ca` 默认关闭
- 可额外叠加多个 `tunnel_listen_client_ca`
- `mtls` 时必须至少存在一种信任来源：
  - 系统 CA
  - 或自定义 CA 池

关键边界：

- `frps` 监听侧私钥材料不会下发给 `frpc`
- 这部分绑定始终只在 `frps` 本地解析

### 4.2 `frpc` backend 侧

`frps` 生成配置快照时，会把 backend TLS 所需材料投影到 `ConfigSnapshot.Tunnels`：

- `backend_tls_mode`
- `backend_tls_server_name`
- `backend_tls_load_system_ca`
- `backend_tls_insecure_skip_verify`
- `backend_tls_ca_pem`
- `backend_tls_client_cert_pem`
- `backend_tls_client_key_pem`

`frpc` 建立本地 backend 连接时按 tunnel 配置拨号：

- `off`：明文 TCP
- `tls`：TLS，默认启用系统 CA，可追加自定义 CA
- `mtls`：在 TLS 基础上额外带客户端证书和私钥

当前规则：

- `backend_tls_load_system_ca` 在启用 backend TLS 时默认开启
- `backend_tls_insecure_skip_verify=true` 时允许测试模式
- `backend_tls_mode=mtls` 时必须存在客户端证书和私钥
- `backend_tls_insecure_skip_verify=false` 时必须至少有一种信任来源：
  - 系统 CA
  - 或自定义 CA 池

关键边界：

- backend TLS 的 CA / client cert 是由 `frps` 下发给 `frpc`
- 监听侧证书绝不会混入控制面下发

### 4.3 全局入口证书集合（`webui_https` / `frpc_tls`）

`webui_https` 与 `frpc_tls` 都允许在同一个 usage 下绑定多张服务端证书，用于一台主机承载多个域名。表结构不变，多条绑定按 `id` 形成隐式顺序。

#### 4.3.1 选择规则

服务端只在 TLS 握手阶段按客户端 SNI 选证书，规则固定为：

1. 只考虑可加载的绑定；`broken` 的绑定保留在列表里，但不加载、不参与选择。
2. 精确匹配优先：证书 SAN 中存在与 SNI 完全相同的 DNS 名（或 IP）时，命中该证书。
3. 通配匹配其次：没有精确命中时，取 `VerifyHostname` 通过的证书（通配符、IP）。
4. 同级比较：无 `warning`（有效期、链路正常）的证书优先于 `warning` 证书。
5. 仍然并列：最近绑定的优先（`id` 最大）。
6. 无 SNI，或没有任何证书匹配：取最近绑定且无 `warning` 的可用证书；全部 `warning` 时取最近绑定的一张。

`frps` 不使用 Go 默认的“按列表顺序取第一张匹配”行为，而是在控制面 TLS 与 WebUI HTTPS 两处共用同一个选择函数，避免精确域名被通配符证书按绑定顺序抢先。

#### 4.3.2 状态与降级

- 每条绑定有独立状态：`enabled` / `warning` / `broken`。
- usage 聚合状态：
  - 无绑定：`unbound`
  - 有可用证书且全部无 warning：`enabled`
  - 有可用证书但存在 warning：`warning`
  - 全部不可用：`broken`
- 部分 `broken`：其余证书照常服务，坏的那条只在 WebUI 标红。
- 全部不可用：`frpc_tls` 控制端口退回明文，`webui_https` 退回 HTTP；启动日志保持静默（沿用现有策略），状态只体现在 WebUI。
- 增加 / 移除证书只替换内存快照，不重启 listener；只有 `0 ↔ N` 变化才触发管理面 reload。

#### 4.3.3 运行期校验刷新

运行时集合是绑定时刻算出的快照，证书在运行期间过期不会自己翻转状态。`frps` 按超时设置 `cert_validate_interval_ms` 周期重算两个全局用途的集合：

- 默认 `10m`，范围 `30s` 到 `1d`，修改后立即按新间隔重新计时。
- 每轮重新执行 `ResolveSet`，逐条比较 `asset_id`、`binding_id`、健康标记和证书内容。
- 集合没有变化：不写运行时、不触发 listener reload。
- 集合有变化：原子替换运行时证书切片，握手时立即生效；`0 ↔ N` 变化仍然走管理面 reload。
- 计算失败（数据库异常、读取超时）：保留上一轮集合，只记 `debug` 日志，不改 TLS 状态。
- 本轮算出的集合为空（全部证书不可加载）：沿用启动期策略，WebUI 退回 HTTP、控制端口退回明文。
- 证书过期属于 `warning`，只影响选择优先级和状态显示，不会让服务停用。

重算入口与管理面的增删绑定共用同一把串行锁，避免“刷新读到旧集合、覆盖刚写入的新绑定”。

## 5. 控制链路关系

控制端口 TLS 由全局入口证书绑定决定：

- `frpc_tls` 至少有一张可用证书：`frps` 在接受连接后、首帧之前完成 TLS 握手，按 SNI 选择证书
- `frpc_tls` 没有任何可用绑定（未绑定或全部 `broken`）：控制端口保持明文

它和 tunnel TLS 的关系是：

- 不强制要求“只要 tunnel TLS 开启，`7000` 控制连接就必须是 TLS”
- 但如果 backend TLS 需要向 `frpc` 下发自定义 CA 或客户端证书，而全局 `frpc_tls` 未启用
  - 保存允许成功
  - 管理 API 返回 `warnings`

当前 warning 语义：

- 提醒管理员：backend TLS 证书或 CA 会通过明文控制连接下发给 `frpc`

## 6. 管理 API

### 6.1 全局入口证书

继续走：

- `GET /api/v1/settings/entry-certificates`
- `POST /api/v1/settings/entry-certificates/{usage_type}`，请求体 `{"asset_id": 3}`，新增一条绑定
- `DELETE /api/v1/settings/entry-certificates/{usage_type}/{asset_id}`，移除一条绑定
- `DELETE /api/v1/settings/entry-certificates/{usage_type}`，解绑全部

当前全局 `usage_type`：

- `webui_https`
- `frpc_tls`

`GET` 返回每个 usage 的聚合状态和绑定列表：

```json
{
  "items": [
    {
      "usage_type": "frpc_tls",
      "status": "warning",
      "bindings": [
        {
          "asset_id": 3,
          "asset_name": "staticplant.top",
          "status": "enabled",
          "status_reason": "",
          "is_default": true,
          "effective_names": ["staticplant.top", "www.staticplant.top"],
          "dns_names": ["staticplant.top", "www.staticplant.top"],
          "ip_addresses": [],
          "not_after": "2026-11-07T23:59:59Z",
          "resolved_chain_length": 1,
          "created_at": "2026-08-10T14:10:25Z"
        }
      ]
    }
  ]
}
```

字段语义：

- `is_default`：无 SNI 或没有任何证书匹配时实际使用的证书，同一 usage 内最多一张
- `effective_names`：按 4.3.1 规则由这张证书实际承接的域名 / IP；被其他证书覆盖的域名不会出现在这里
- 原来的 `PUT {asset_id, enabled}` 删除；`enabled=false` 原本就等价于解绑，多绑定下没有独立语义

### 6.2 Tunnel TLS

直接走：

- `GET /api/v1/tunnels`
- `POST /api/v1/tunnels`
- `PATCH /api/v1/tunnels/{id}`

当前 tunnel 返回 / 请求字段包括：

- `listen_tls_mode`
- `listen_tls_load_system_ca`
- `listen_tls_server_cert_asset_id`
- `listen_tls_client_ca_asset_ids`
- `backend_tls_mode`
- `backend_tls_server_name`
- `backend_tls_load_system_ca`
- `backend_tls_insecure_skip_verify`
- `backend_tls_client_cert_asset_id`
- `backend_tls_ca_asset_ids`

`POST` / `PATCH` 当前响应：

- `{item, warnings}`

## 7. 当前校验规则

### 7.1 监听侧

- 只允许 `protocol=tcp` 且 `remote_type=single`
- `listen_tls_mode != off` 时必须绑定 `tunnel_listen_server_cert`
- `listen_tls_mode = mtls` 时必须有客户端 CA 信任来源

### 7.2 Backend 侧

- 只允许 `protocol=tcp` 且 `remote_type=single`
- `backend_tls_mode = mtls` 时必须绑定 `tunnel_backend_client_cert`
- `backend_tls_mode != off` 且 `backend_tls_insecure_skip_verify=false` 时，必须存在服务端信任来源

### 7.3 资产类型

- 服务端证书 / 客户端证书用途必须是证书资产且带私钥
- CA 用途必须是 CA 资产

### 7.4 全局入口证书多绑定

- 绑定前必须能解析出可用的 `tls.Certificate`，解析失败返回 400，不会写入绑定
- 同一 usage 下重复绑定同一资产返回 409
- 多个证书覆盖同一域名允许存在，不拒绝；最终由 4.3.1 的选择规则决定哪张生效
- 已绑定的资产被删改导致无法解析时，绑定行保留，状态转为 `broken`，不影响其余证书

## 8. 前端接入方式

当前不需要专门的 tunnel 证书接口。

前端直接组合两类接口即可：

- `GET /api/v1/tunnels`
- `POST/PATCH /api/v1/tunnels`
- `GET /api/v1/certificate-assets`

前端筛选规则：

- 服务端证书 / 客户端证书：`asset_type=certificate` 且 `key_present=true`
- CA 池：`asset_type=ca`

### 8.1 全局入口证书页

- 数据只走 `settings/entry-certificates`，资产候选列表复用 `GET /api/v1/certificate-assets`
- 每个使用点渲染为「聚合状态 + 绑定证书列表」，列表项展示证书名、CN、覆盖域名、到期时间、单条状态和 `is_default` 标记
- 增删都是单项操作：`POST .../{usage_type}` 添加，`DELETE .../{usage_type}/{asset_id}` 移除；全部解绑单独确认
- 页面不重复实现选择规则，直接展示服务端返回的 `effective_names`

## 9. 当前边界总结

- 已支持入口证书和 tunnel TLS 复用同一套证书资产体系
- 已支持 `webui_https` / `frpc_tls` 多证书绑定，并按 SNI 做精确优先、最近绑定兜底的选择
- 已支持 tunnel 级多 CA 池
- 已支持 `frps` 监听侧 TLS / mTLS
- 已支持 `frpc` backend 侧 TLS / mTLS / insecure skip verify
- 当前仍不支持 UDP tunnel TLS、TCP range tunnel TLS、逐域名独立绑定配置、证书优先级字段、额外的 tunnel 级独立证书资源接口
