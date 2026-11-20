# 项目概述

## 1. 项目定位

本仓库当前实现的是一个“服务端托管配置”的最小正向代理平台。

- `frps`：服务端，负责管理认证、管理 API、WebUI、`frpc` 控制面和公网 TCP/UDP 入口。
- `frpc`：轻量客户端，接收 `--server`、`--key`、`--tls`、`--debug`、`--version` 五个启动参数，从 `frps` 领取配置并执行本地转发；默认不承载任何非必要的权威功能。

当前主线只覆盖正向代理，不包含反向代理。

## 2. 当前已实现

- `frps` 零参数启动，固定读取当前工作目录下的 `data/config.json`。
- `frpc` 接收 `--server`、`--key`、`--tls`、`--debug`、`--version` 五个启动参数。
- `frps/frpc` 使用长度前缀二进制帧协议；登录采用 challenge + proof 认证，同一 `proxy_group` 同时只允许一个在线 `frpc`，槽位被占用时拒绝后登录。帧格式、认证流程、错误码和超时语义见 [协议文档](protocol.md)。
- 登录成功后 `frps` 下发完整配置快照，`frpc` 确认后由 `frps` 开放公网 listener；在线热重载复用同一 `config.push / config.ack` 流程。
- 已支持 TCP / UDP 单端口和连续端口范围映射。
- TCP 数据面走独立 `tcp work connection` 池，按 `streamId` 并发承载多条流；`control connection` 只承载登录、心跳、配置同步和 UDP。
- UDP 生命周期由 `frps` 裁决；`frpc` 不维护本地 idle timer。
- 管理认证固定为本地 `auth.json` 单一管理密钥模型：只初始化一次，不做在线轮换；删除文件后服务端自动回到未初始化态，并按固定间隔轮询删除。
- WebUI 与管理 API 提供管理密钥初始化、challenge 登录、单管理员会话、`proxy_group` / 隧道 / 限速 / 证书 / 诊断页面和子路径托管；技术栈与页面细节见 [WebUI 概览](webui/overview.md)。
- 存储层支持 SQLite 和 MySQL；启动时自动建当前必需表并严格校验 schema，不做迁移兼容。字段处理规则：`config.json` 等配置文件和 HTTP JSON 报文只校验我们声明的字段，未知字段忽略，已知字段类型不符仍然拒绝。
- 限速策略具备持久化、管理 API 和运行时快照投影，只在 `frps` 单端口 TCP / UDP 数据面执行；`frpc` 不执行限速，`config.push` 不下发限速字段。业务模型见 [限速策略设计](frps/design/rate-policy.md)，数据结构见 [数据模型](frps/technical/data-model.md)。
- 证书资产覆盖导入、生成、下载、编辑、删除和运行期校验刷新；全局入口证书支持多绑定和按 SNI 选择，覆盖管理面 HTTPS 与控制端口 TLS。细节见 [证书资产](frps/features/certificate-assets.md)。
- 超时设置已持久化并提供管理 API / WebUI / 变更历史，控制面、数据面和管理面读取同一份运行时值。
- 公网监听以 listener 是否启动为唯一事实来源：绑定失败记录实际 bind 错误和占用端口的进程名与 PID，隧道状态只保留 `启用 / 禁用 / 异常`；巡检按配置的轮询间隔重试，配置版本变化立即重置。
- 运行诊断面按 1 秒采样系统状态、分组登录、连接管理和抓包记录，支持断开连接和抓包；抓包在 `frps` 进程内完成，pcap 经 gzip 写入 `capture.dir`，抓包记录持久化保存。细节见 [控制面与数据面](frps/features/control-and-data-plane.md)，表结构见 [数据模型](frps/technical/data-model.md)。

## 3. 当前明确未实现

- 反向代理。
- 隧道入口 ACL 执行。
- WebSocket、日志页。
- 一个 `proxy_group` 多个在线 `frpc`。
- 数据库 schema 迁移兼容层。

## 4. 当前运行模型

```text
Browser WebUI
  |
HTTP API
  |
frps management/api/auth
  |
SQLite / MySQL

frpc
  |
TCP control connection
  |
frps control
  |
  +--> config / heartbeat / udp
  |
  +--> tcp work pool
  |
TCP/UDP public listeners
  |
External clients
```

关键约定：

- 配置分为持久化配置和运行时快照两层：管理 API / WebUI 写入数据库，`frpc` 登录或在线热重载时 `frps` 读取并构造运行时快照，后续 listener 启停和实际转发只消费这份快照。表结构和运行时结构见 [数据模型](frps/technical/data-model.md)。
- 配置在首次登录和后续在线热重载阶段都复用整组 `config.push / config.ack` 同步。
- `frps` 只在 `frpc` 确认配置后开放公网 listener。
- `control connection` 只负责登录、心跳、配置同步、UDP 和少量控制消息；TCP 数据面固定走 `tcp work connection + stream.data / stream.close`。
- 同一条 `tcp work connection` 按 `streamId` 并发承载多条流；流结束时只释放该流槽位，连接继续服务其他流。
- TCP/UDP 范围映射规则见 [协议文档](protocol.md)。
- `frpc` 不做本地 UDP idle timer，只接受 `frps` 的 `udp.close`。
- `frpc` 控制会话任何失败后固定 `5s` 重试，不退避：每次失败后起一个一次性定时器。一次断线只输出一行「重连 frps 中...」，后续 attempt 只在 `--debug` 下可见。
- ACL、限速、抓包等权威治理能力默认收敛在 `frps`；`frpc` 只保留转发执行所需最小状态。

## 5. 当前仓库结构

```text
.
├── .github/workflows/        # CI：Go / WebUI / e2e
├── build/                    # 构建产物（不入库）
├── docs/
├── frps/                     # Go 模块：服务端、共享包、WebUI
├── frpc/                     # Go 模块：客户端
├── scripts/
└── test/                     # Python e2e
```

仓库根目录不是统一 Go 模块；`frps/` 和 `frpc/` 各自维护 `go.mod`，`frpc` 通过 `replace` 复用 `frps/pkg` 下的共享包。`frps/go.sum` 与 `frps/webui/package-lock.json` 都已入库，保证 `go test` 与 `npm ci` 可复现。

## 6. 当前验证基线

完整矩阵见 [仓库级回归入口](regression-entry.md)；CI 执行 Go / vet / testhooks、WebUI 构建和 `tcp_single happy_path`、`management_webui` 两条 e2e。

## 7. 参考文档

- [frps/frpc 当前代码架构图](frps-frpc-current-architecture.md)
- [开发原则](development-principles.md)
- [frps/frpc 协议文档](protocol.md)
- [frps 文档索引](frps/README.md)
- [frps WebUI 最小基线](webui/overview.md)
- [frps 架构与模块](frps/technical/architecture.md)
- [frpc 项目概览](frpc/project-overview.md)
- [frpc 技术设计](frpc/technical-design.md)
