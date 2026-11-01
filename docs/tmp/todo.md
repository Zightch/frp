# 全局入口证书多绑定 Todo

更新时间：2026-11-01

参考资料：

- 仓库开发原则：`docs/development-principles.md`
- 当前工作流：`docs/workflow.md`
- 进度归档说明：`docs/progress/README.md`
- 设计文档：`docs/frps/design/certificate-binding.md`

## 1. 当前总目标

`webui_https` 与 `frpc_tls` 支持在同一个 usage 下绑定多张服务端证书，按客户端 SNI 选择，适配一台主机承载多个域名的场景。

## 2. 子步骤

1. `entrycerts` 层：多行读取、按资产新增 / 删除、集合解析、逐条状态与 usage 聚合状态、证书选择规则
2. 控制面 TLS：`ControlTLSStore` 改存证书切片，握手时走统一选择函数
3. WebUI HTTPS：证书切片 + `GetCertificate` 使用同一选择函数，明确 reload 触发条件
4. 启动装配：按集合装配两个使用点，部分 `broken` 跳过，全部不可用时退回明文 / HTTP
5. 管理 API：`GET` 返回聚合状态与绑定列表，新增 `POST` / 单项 `DELETE`，删除 `PUT`
6. WebUI 入口证书页：聚合状态、绑定证书列表、添加、单项移除、全部解绑
7. `api/groupconfig/tunnel_tls.go` 的 `frpc_tls` 判定改为「集合中存在可用证书」
8. 文档同步与验证：设计文档、管理 API 文档、WebUI 文档，单测与 e2e

## 3. 当前轮边界

- 不改 `certificate_asset_usages` 表结构与索引，不写迁移脚本，不新增排序 / 默认标记字段
- 不做逐域名独立绑定配置，不做证书优先级字段
- tunnel 级证书用途（单证书 / CA 池）行为不变
- 不保留 `PUT /settings/entry-certificates/{usage_type}` 旧接口
- 允许同一域名被多张证书覆盖；不因重叠拒绝绑定，生效结果由选择规则决定

## 4. 当前唯一下一步

实现 `entrycerts` 层的多绑定读取、集合解析与证书选择规则，并补齐对应单元测试。
