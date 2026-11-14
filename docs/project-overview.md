# 项目概述

## 1. 项目定位

本仓库当前实现的是一个“服务端托管配置”的最小正向代理平台。

- `frps`：服务端，负责管理认证、管理 API、WebUI、`frpc` 控制面和公网 TCP/UDP 入口。
- `frpc`：轻量客户端，只接收 `--server`、`--key` 和显式代理链路 TLS 开关 `--tls`，从 `frps` 领取配置并执行本地转发；默认不承载任何非必要的权威功能。

当前主线只覆盖正向代理，不包含反向代理。

## 2. 当前已实现

- `frps` 零参数启动，固定读取当前工作目录下的 `data/config.json`。
- `frpc` 只接收 `--server`、`--key` 和 `--tls` 三个启动参数。
- `frps/frpc` 协议固定为 `4` 字节长度前缀加二进制业务帧。
- `proxy_group` 登录 `key` 固定为 `32` 位小写 hex `client_id` 加 `64` 位小写 hex `client_secret`。
- `frpc` 登录采用无条件 challenge + HMAC-SHA512 proof；challenge 阶段不查数据库，失败统一返回 `1110 auth_failed` 并在返回前随机延迟。
- 一个 `proxy_group` 固定只允许 `1` 个在线 `frpc`。
- 相同 `client_id` 的 `frpc` 重连会接管尚未完成掉线清理的旧 session；同 `proxy_group` 中不同 `client_id` 的后登录者会收到 `1107 auth_client_limit_reached`，`frpc` 按冲突退避重试，不退出进程。
- 登录成功后由 `frps` 下发首次 `config.push`，`frpc` 回 `config.ack`。
- `server.hello` 当前会同时下发 `tcp work pool` 参数和会话级 `work secret`。
- `frpc` 登录成功后会预热固定数量的 idle `tcp work connection`。
- `frps` 在 `config.ack` 后启动启用状态的 TCP/UDP 公网 listener。
- 管理面命中运行态字段且 `proxy_group` 在线时，会复用现有 `config.push / config.ack` 触发整组热重载。
- 已支持 TCP 单端口和连续端口范围映射。
- 已支持 UDP 单端口和连续端口范围映射。
- TCP 当前固定走“`control connection` 建议配置 + `tcp work connection` 承载数据面”的双连接模型；`control connection` 不再承载 TCP 业务字节。
- 同一条 `tcp work connection` 按 `streamId` 并发承载多条 TCP 流，连接数固定在池大小；单连接并发流不设上限。
- 每个 TCP 流在两个方向各有一个接收缓冲，达到 `512 KiB` 高水位时发 `stream.pause`，排水到 `256 KiB` 低水位时发 `stream.resume`；暂停超过 `5 分钟` 按中止语义关闭该流。
- UDP 生命周期由 `frps` 裁决；任一路径有成功转发都会立即刷新活跃时间，最后一次活动结束后空闲约 `30s` 自动清理并下发 `udp.close`。
- 管理认证固定为本地 `auth.json` 单一管理密钥模型：只初始化一次，不做在线轮换；删除文件后服务端自动回到未初始化态。
- `auth.json` 删除检测已实现：认证管理器会按固定间隔轮询文件是否被删除，并清空旧 challenge 和旧会话。
- WebUI 当前产品交互约定固定为“单管理员浏览器会话”：
  - 管理登录固定先完成 `challenge -> proof` 管理密钥认证。
  - 只有在管理密钥认证通过后，服务端才会在签发管理会话前检查“当前是否已有在线管理员”。
  - 如果当前无人占用，直接签发管理会话并进入管理面。
  - 如果当前已有管理员在线，则本次登录只进入“拒绝登录，可选顶掉”的等待态，不直接签发管理会话。
  - 等待态会绑定一次性的 `pending login ticket` 和当前占用者的 `generation/version`，后续显式顶掉只能针对这一版占用者生效。
  - 等待态页面不感知目标占用者是否已下线；顶掉按钮不会因为目标已下线而自动禁用、自动切换或自动转成功。
  - 如果等待页点击顶掉时，目标占用者已经下线或已经变成别人，则返回“页面已失效，请重新登录”；旧等待页不能顺手抢走空闲管理位。
  - 拒绝登录不形成排队，不保留候补资格，也不自动给等待页面分配管理位。
  - 当前管理员下线后，管理位直接回到空闲；只有重新发起一轮新的有效登录流程，才可能获得新的管理会话。
  - 当前阶段不为多浏览器并发编辑引入协同、合并或冲突消解模型。
- 管理 API 已具备最小可运行链路，WebUI 当前主线为：
  - `frps` 按 `webui.dist_dir` 托管静态目录
  - 支持按 `webui.path_prefix` 挂到子路径，并同步提供同前缀下的健康检查与管理 API 别名
  - 前端技术栈固定为 `Node.js + Vue 3 + Element Plus`
  - 已实现管理密钥初始化、challenge 登录、`proxy_group` 管理、登录 `key` 重置、隧道管理、限速策略管理和运行诊断
  - 当前主管理页已经接入 `effective_ip` 下拉、`proxy_group` / 隧道状态展示和一次性 `key` 展示弹窗
  - 运行诊断页按系统状态、分组登录、连接管理、抓包四个标签展示运行时数据，并支持断开连接和抓包
- 存储层已支持 SQLite 和 MySQL 两种数据库。
- 启动时会自动建当前必需表，并对现有表结构做严格校验；不做 schema 迁移兼容。
- 字段处理规则：数据库要求 schema 完全匹配；`config.json` 等配置文件和 HTTP JSON 报文只校验并使用我们声明的字段，未知字段直接忽略（不报错、不改写），已知字段类型不符仍然拒绝。
- 限速策略当前已经具备持久化、管理 API 入口和控制面快照投影：
  - 独立资源 `rate_policies`
  - 独立绑定层 `rate_policy_bindings`
  - 单端口 TCP / UDP 隧道绑定约束
  - 隧道删除 / `proxy_group` 删除时的 binding 自动清理
  - `GroupRuntime` / `ConfigSnapshot` 已携带最终执行限速字段
- `frps` 当前已经在单端口 TCP / UDP 数据面执行限速策略：
  - 只在 `frps` 令牌桶执行
  - `frpc` 不执行限速
  - `config.push` 不下发限速字段
- 证书资产当前已覆盖导入、生成、下载、编辑、删除与运行期校验：
  - 导入（上传文件 / 粘贴 PEM）、服务端生成、下载（原始 / 当前节点 / 证书链 / 子树）
  - 名称 / 备注编辑、删除影响分析、签发链关系与绑定复用
  - 运行期证书校验刷新：替换 / 损坏 / 删除 / 过期 / 全部不可用 / 恢复都会反映到资产健康状态
- 全局入口证书当前支持多绑定与按 SNI 选择，覆盖管理面 HTTPS 和控制端口 TLS。
- 超时设置当前已经持久化并提供管理 API / WebUI / 变更历史，控制面、数据面和管理面都从同一份运行时值读取。
- 公网监听以“listener 是否真正启动”为唯一事实来源：
  - 绑定失败直接记录真实 bind 错误，隧道状态只保留 `启用 / 禁用 / 异常`
  - 失败原因带占用端口的进程名与 PID
  - 巡检按 `runtime_scan_poll` 指数退避重试，配置版本变化立即重置
- 运行诊断面按 1 秒采样：系统状态展示 CPU、内存、整机网卡吞吐与 frps 自身转发吞吐，分组登录展示在线分组和分组带宽，连接管理展示每个分组下所有隧道和连接，抓包展示全局抓包记录；支持断开连接和抓包。
- 抓包在 `frps` 进程内完成：中继路径复制 payload，序列化成 pcap 后 gzip 写入 `capture.dir`，抓包记录保存在 `capture_records` 表。

## 3. 当前明确未实现

- 反向代理。
- 隧道入口 ACL 执行。
- WebSocket、日志页。
- 一个 `proxy_group` 多个在线 `frpc`。
- 数据库 schema 迁移兼容层。
当前配置明确分成两层：

- 持久化配置：管理 API / WebUI 写入 SQLite / MySQL 中的 `proxy_groups`、`tunnels`、`rate_policies`、`rate_policy_bindings`。
- 运行时配置：`frpc` 登录或在线热重载时，`frps` 从数据库读取持久化配置并构造内存里的 `GroupRuntime` / `ConfigSnapshot`，后续 listener 启停和实际转发只消费这份运行时快照。

当前已确认的限速业务模型改为独立的 [限速策略设计](frps/design/rate-policy.md)。当前正式 schema 中已经不再保留旧的 `proxy_groups.rate_limit` 字段；限速执行现已固定只在 `frps` 单端口 TCP / UDP 数据面生效，不再把限速配置下发给 `frpc`。

抓包属于运行时控制，不落成 `tunnels` 表字段；当前抓包记录单独存放在 `capture_records` 表，文件写在 `capture.dir`。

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

- 配置在首次登录和后续在线热重载阶段都复用整组 `config.push / config.ack` 同步。
- `frps` 只在 `frpc` 确认配置后开放公网 listener。
- `control connection` 只负责登录、心跳、配置同步、UDP 和少量控制消息；TCP 数据面固定走 `tcp work connection + stream.data / stream.close`。
- 同一条 `tcp work connection` 按 `streamId` 并发承载多条流；流结束时只释放该流槽位，连接继续服务其他流。
- TCP/UDP 范围映射都按相同偏移规则计算目标本地端口。
- `frpc` 不做本地 UDP idle timer，只接受 `frps` 的 `udp.close`。
- `frpc` 普通断线从 `1s` 起按倍数退避，上限 `60s`，带 jitter；冲突 `30s` 到 `60s`，证书 / 协议 / 终态远端错误 `5min`。同一轮只输出一次“重连 frps 中...”，每次 attempt 另有一条带等待时长的日志。
- ACL、限速、抓包等权威治理能力默认收敛在 `frps`；`frpc` 只保留转发执行所需最小状态。

## 5. 当前仓库结构

```text
.
├── .github/workflows/        # CI：Go / WebUI / e2e
├── build/                    # 构建产物（不入库）
├── docs/
├── frps/
│   ├── cmd/frps/
│   ├── cmd/perftarget/
│   ├── cmd/stabilitymatrix/
│   ├── internal/api/         # 根包 + groupconfig / ratepolicy / certassets / settings / diagnostics
│   ├── internal/app/
│   ├── internal/auth/
│   ├── internal/certassets/
│   ├── internal/config/
│   ├── internal/control/
│   ├── internal/dbschema/
│   ├── internal/diagnostics/
│   ├── internal/logging/
│   ├── internal/settings/    # entrycerts / timeouts
│   ├── internal/storage/
│   ├── internal/system/
│   ├── internal/tlscerts/
│   ├── pkg/                  # protocol / streamflow / transport / framebuf / ratepolicy / observe / tap / testsupport
│   ├── webui/
│   └── data/                 # 本地运行数据（不入库）
├── frpc/
│   ├── cmd/frpc/
│   └── internal/
├── scripts/
└── test/                     # Python e2e
```

仓库根目录当前不是统一 Go 模块；`frps/` 和 `frpc/` 各自维护 `go.mod`，`frpc` 通过 `replace` 复用 `frps/pkg` 下的协议、流控、传输、观测态和速率包。`frps/go.sum` 与 `frps/webui/package-lock.json` 都已入库，保证 `go test` 与 `npm ci` 可复现。

## 6. 当前验证基线

当前已固定的最小验证包括：

- `go vet ./...`（`frps/`）
- `go test ./...`（`frps/`）
- `go test -tags testhooks ./...`（`frps/`）
- `go test ./...`（`frpc/`）
- `npx vue-tsc -b` + `npm run build`（`frps/webui/`）
- `python test/e2e_tcp_single.py --scenario happy_path`
- `python test/e2e_tcp_single.py --scenario hot_reload`
- `python test/e2e_tcp_single.py --scenario rate_limit_independent`
- `python test/e2e_tcp_single.py --scenario rate_limit_shared`
- `python test/e2e_tcp_single.py --scenario rate_limit_reload`
- `python test/e2e_tcp_range.py`
- `python test/e2e_udp_single.py`
- `python test/e2e_udp_range.py`
- `python test/e2e_management_webui.py`
- `python test/e2e_tcp_perf.py`
- `python test/e2e_tcp_concurrency.py --concurrency 512`
- `python test/e2e_transport_perf.py`
- `python test/e2e_tcp_perf_matrix.py`

CI 会执行 Go 单测 / `testhooks` / WebUI 构建，以及 `tcp_single happy_path` 与 `management_webui` 两条 e2e 冒烟；工作流见 `.github/workflows/ci.yml`。

仓库级回归入口见 [regression-entry.md](regression-entry.md)。

## 7. 参考文档

- [frps/frpc 当前代码架构图](frps-frpc-current-architecture.md)
- [开发原则](development-principles.md)
- [frps/frpc 协议文档](protocol.md)
- [frps 文档索引](frps/README.md)
- [frps WebUI 最小基线](webui/overview.md)
- [frps 架构与模块](frps/technical/architecture.md)
- [frpc 项目概览](frpc/project-overview.md)
- [frpc 技术设计](frpc/technical-design.md)
