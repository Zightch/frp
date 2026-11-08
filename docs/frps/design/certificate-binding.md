# 证书绑定设计：全局入口证书

本文档描述 `certificate_assets` 之上的全局入口证书绑定层，覆盖 `webui_https` 和 `frpc_tls` 两个用途。

## 1. 目标

- 保持 `certificate_assets` 只保存原子证书资产。
- 用一层绑定表表达“哪个入口用途在用哪张证书”。
- 让管理面 HTTPS 和控制端口 TLS 复用同一套资产体系。
- 区分证书资产本身和入口用途绑定，避免把证书材料写进业务表。

## 2. 非目标

- 不做旧协议兼容层。
- 不做逐域名的独立绑定配置项，也不做证书优先级字段；多证书只按 SNI 自动选择。
- 不做 tunnel 级 TLS 配置，不把证书绑定到 `tunnels`。
- 不做独立的证书用途资源接口，用途固定为两个全局值。

## 3. 数据模型

### 3.1 `certificate_asset_usages`

当前结构：

- `id`
- `usage_type`
- `asset_id`
- `created_at`
- `updated_at`

当前约束：

- `UNIQUE (usage_type, asset_id)`

当前 `usage_type`：

- `webui_https`
- `frpc_tls`

绑定约束：

- 只允许绑定 `asset_type=certificate` 且带私钥的资产
- 两个用途都允许多条绑定，语义是服务端证书集合，按 SNI 选择
- 多条绑定的顺序由 `id` 决定（自增即绑定先后），不引入额外的排序或默认标记字段
- 同一用途下同一资产只能绑定一次，由 `UNIQUE (usage_type, asset_id)` 约束

### 3.2 与隧道的关系

隧道不携带证书字段。`tunnels` 只保存端口映射和本地目标，TLS 材料只出现在控制端口和管理面 HTTPS 两个入口用途上。

## 4. 全局入口证书集合

`webui_https` 与 `frpc_tls` 都允许在同一个用途下绑定多张服务端证书，用于一台主机承载多个域名。

### 4.1 选择规则

服务端只在 TLS 握手阶段按客户端 SNI 选证书，规则固定为：

1. 只考虑可加载的绑定；`broken` 的绑定保留在列表里，但不加载、不参与选择。
2. 精确匹配优先：证书 SAN 中存在与 SNI 完全相同的 DNS 名（或 IP）时，命中该证书。
3. 通配匹配其次：没有精确命中时，取 `VerifyHostname` 通过的证书（通配符、IP）。
4. 同级比较：无 `warning`（有效期、链路正常）的证书优先于 `warning` 证书。
5. 仍然并列：最近绑定的优先（`id` 最大）。
6. 无 SNI，或没有任何证书匹配：取最近绑定且无 `warning` 的可用证书；全部 `warning` 时取最近绑定的一张。

`frps` 不使用 Go 默认的“按列表顺序取第一张匹配”行为，而是在控制面 TLS 与 WebUI HTTPS 两处共用同一个选择函数，避免精确域名被通配符证书按绑定顺序抢先。

### 4.2 状态与降级

- 每条绑定有独立状态：`enabled` / `warning` / `broken`。
- 用途聚合状态：
  - 无绑定：`unbound`
  - 有可用证书且全部无 warning：`enabled`
  - 有可用证书但存在 warning：`warning`
  - 全部不可用：`broken`
- 部分 `broken`：其余证书照常服务，坏的那条只在 WebUI 标红。
- 全部不可用：`frpc_tls` 控制端口退回明文，`webui_https` 退回 HTTP；启动日志保持静默（沿用现有策略），状态只体现在 WebUI。
- 增加 / 移除证书只替换内存快照，不重启 listener；只有 `0 ↔ N` 变化才触发管理面 reload。

### 4.3 运行期校验刷新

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

`frpc --tls` 必须与服务端当前状态一致；不一致时连接在传输层直接失败，不发送业务错误帧。

## 6. 管理 API

### 6.1 全局入口证书

- `GET /api/v1/settings/entry-certificates`
- `POST /api/v1/settings/entry-certificates/{usage_type}`，请求体 `{"asset_id": 3}`，新增一条绑定
- `DELETE /api/v1/settings/entry-certificates/{usage_type}/{asset_id}`，移除一条绑定
- `DELETE /api/v1/settings/entry-certificates/{usage_type}`，解绑全部

`GET` 返回每个用途的聚合状态和绑定列表：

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

- `is_default`：无 SNI 或没有任何证书匹配时实际使用的证书，同一用途内最多一张
- `effective_names`：按 4.1 规则由这张证书实际承接的域名 / IP；被其他证书覆盖的域名不会出现在这里
- 原来的 `PUT {asset_id, enabled}` 删除；`enabled=false` 原本就等价于解绑，多绑定下没有独立语义

### 6.2 隧道接口

`GET /api/v1/tunnels`、`POST /api/v1/tunnels`、`PATCH /api/v1/tunnels/{id}` 只处理端口映射和本地目标，不接收也不返回证书字段。

## 7. 当前校验规则

- 绑定前必须能解析出可用的 `tls.Certificate`，解析失败返回 400，不会写入绑定
- 同一用途下重复绑定同一资产返回 409
- 多个证书覆盖同一域名允许存在，不拒绝；最终由 4.1 的选择规则决定哪张生效
- 已绑定的资产被删改导致无法解析时，绑定行保留，状态转为 `broken`，不影响其余证书
- 绑定对象必须是证书资产且带私钥

## 8. 前端接入

全局入口证书页：

- 数据只走 `settings/entry-certificates`，资产候选列表复用 `GET /api/v1/certificate-assets`
- 每个使用点渲染为「聚合状态 + 绑定证书列表」，列表项展示证书名、CN、覆盖域名、到期时间、单条状态和 `is_default` 标记
- 增删都是单项操作：`POST .../{usage_type}` 添加，`DELETE .../{usage_type}/{asset_id}` 移除；全部解绑单独确认
- 页面不重复实现选择规则，直接展示服务端返回的 `effective_names`

## 9. 当前边界

- 已支持 `webui_https` / `frpc_tls` 多证书绑定，并按 SNI 做精确优先、最近绑定兜底的选择
- 已支持运行期按 `cert_validate_interval_ms` 重算集合
- 当前不支持隧道级 TLS、逐域名独立绑定配置、证书优先级字段
