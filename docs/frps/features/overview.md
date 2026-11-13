# frps 功能总览

`frps` 当前是仓库里的服务端核心，负责：

- 读取 `data/config.json`
- 打开数据库并校验 schema
- 准备证书资产运行时
- 启动本机网络快照服务
- 托管管理 API 与 WebUI
- 接收 `frpc` 控制连接并下发整组配置
- 维护 TCP/UDP 公网 listener 与数据转发

## 当前已交付范围

- 管理认证：初始化、challenge 登录、会话校验、退出
- WebUI：初始化、登录、`proxy_group` 管理、隧道管理、证书资产管理、运行诊断
- `proxy_group` 管理：`name`、`effective_ip`、`enabled`、登录 `key` 重置
- 隧道管理：TCP/UDP 单端口和范围映射
- TCP 数据面：同一条 work connection 按 `streamId` 并发承载多条流；单连接不设并发上限；每流按水位收发 `stream.pause` / `stream.resume`
- 控制面：`client_id + client_secret` 无条件 challenge + HMAC-SHA512 proof 登录、心跳、`config.push / config.ack`；控制端口是否启用 TLS 由全局 `frpc_tls` 入口证书决定
- 在线热重载：整组冻结、整组快照下发、`ack` 后 listener 重建
- 证书资产：上传、粘贴、生成、编辑名称/备注、删除影响分析、下载选项和下载产物
- 证书绑定：`webui_https`、`frpc_tls`
- 运行诊断：系统状态、分组登录、连接管理、抓包；支持断开连接和抓包

## 当前明确不承诺

- 反向代理
- tunnel 级 ACL 执行
- WebSocket 实时态
- 系统级抓包

## 当前功能文档

- [管理面与 WebUI](./management-surface.md)
- [`proxy_group` 与隧道管理](./group-and-tunnel-management.md)
- [控制面与数据面](./control-and-data-plane.md)
- [证书资产](./certificate-assets.md)
