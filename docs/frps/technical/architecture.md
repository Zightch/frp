# frps 架构与模块

## 进程内分层

```text
cmd/frps
  |
internal/app
  |
+----------------------+----------------------+------------------+-------------------+
|                      |                      |                  |                   |
internal/api           internal/control       internal/auth      internal/certassets internal/diagnostics
  |                      |                      |                  |                   |
WebUI/API              frpc protocol         auth.json          asset runtime       samples / captures
  |                      |                                                              |
internal/storage <------+--------------------------------------------------------------+
  |
SQLite / MySQL
```

## 启动顺序

当前 `app.App.Run()` 固定顺序：

1. 初始化 `auth.Manager`
2. 打开数据库并校验 schema
3. 加载超时设置和全局 UDP 会话上限
4. 准备证书资产运行时
5. 初始化本机网络快照服务
6. 创建 control server
7. 创建 diagnostics service
8. 创建 API server
9. 初始化入口证书绑定
10. 启动证书校验刷新循环
11. 启动 diagnostics 采样
12. 并发启动管理监听器和控制监听器

## 关闭顺序

当前关闭顺序：

1. 管理 API
2. diagnostics
3. 控制监听器与活动连接
4. 本机网络快照服务
5. 证书资产运行时
6. 数据库
7. `auth.Manager`

## 模块 ownership

### `internal/config`

- 默认值
- JSON 配置读取
- 监听地址、日志格式、数据库配置校验
- 不保存运行时超时；超时设置由 `internal/settings/timeouts` 的字段表驱动，从数据库加载
- 相对路径解析

### `internal/auth`

- `auth.json`
- 管理 challenge
- 管理 session
- 删除 `auth.json` 后自动复位

### `internal/api`

- HTTP server
- 路由注册
- 管理会话中间件（`httpx.SessionGuard`）
- `proxy_group` / 隧道 / 证书资产 / 诊断 API
- WebUI 静态资源托管

### `internal/diagnostics`

- `service.go` 管理启停和系统视图，`sampling.go` 每秒采样并保留两分钟宿主指标历史。
- `connections.go` 从同一轮采样读取连接、隧道、分组的转发速率。连接键复用时，用会话 ID、打开时间和隧道 ID 区分新旧连接，首轮速率从零开始。
- `capture_service.go` 负责抓包入口与目标解析，连接列表和抓包使用相同的端口偏移计算。
- `capture.go` 管理抓包任务和文件，`records.go` 持久化记录。连接消失或被替换后，下一次采样结束原连接的抓包。

### `internal/system`

- `system`：`effective_ip` 归一化与监听地址展开
- `system/network`：本机网卡 / IP 快照与平台采集
- `system/portowner`：端口占用进程查询
- `system/stats`：CPU、内存、网卡字节计数采集
- `pkg/tap` 提供连接旁路 sink 和 pcap 序列化

### `internal/control`

- 根目录不提供 Go 入口；`internal/app` 直接使用 `internal/control/wiring` 组装控制面 server
- `protocol` 负责控制连接握手、认证、frame IO、错误回复和配置同步协议语义
- `session` 负责纯会话状态机、agent、supervisor 和 group slot
- `runtime` 负责 listener、TCP/UDP 数据面、runtime scan、恢复、issue 和观测投影
- `domain/runtime` 负责 `GroupRuntime`、`ConfigSnapshot` 和 desired/applied 转换
- `repo` 负责 SQL row 到运行时模型的投影
- `bind` 负责 listener 绑定 seam
- `wiring` 负责业务拼装、work connection 多流复用、运行态刷新和白盒场景测试；直接使用 `control/repo`、`control/bind` 和 `control/domain/runtime` 的类型

### `internal/app`

- 初始化顺序和依赖装配
- 管理面、控制面、诊断服务的启动与关闭

### `internal/certassets`

- `import.go` 解析上传内容，`generate.go` 处理签发参数和证书生成。两条路径共用 `service.go` 的事务、名称与内容查重、资产及签发关系写入。
- `prepare.go` 准备系统 CA 和数据库资产，`describe.go` 计算管理端展示状态。写入响应只计算变更资产的状态，校验证书链时使用同一事务中的资产集合。
- `delete.go` 计算级联删除影响，`download.go` 生成下载选项，`download_artifact.go` 根据选项组装文件。

### `internal/storage`

- SQL 抽象
- 事务包装
- SQLite / MySQL 驱动注册
- 行解码与时间解析：`RowString` / `RowInt64` / `ParseTimestamp`

### `pkg/streamflow`

- 两端共用 `Mux` 处理工作连接读写、流表、控制帧队列和连接关闭。
- `Stream` 维护接收缓冲与暂停闸门，按流进行半关闭或中止。
- `frps` 在 `wiring/tcp_work_mux.go` 校验开流响应并唤醒对应请求，`frpc` 负责本地拨号和结果回报。

### `pkg/transport`

- 4 字节长度前缀的读长度、读帧体、写帧
- 最大帧长校验与读写超时
- 不认识业务头

### `pkg/framebuf`

- 业务 body 九档缓冲池
- 按业务 body 档位取右尺寸缓冲并交出归还动作
- 唯一知道业务头长度和档位策略的包

## 当前扩展边界

- 没有事件总线
- 没有插件化数据面
- 没有统一运行时框架
- 没有独立证书绑定层；该层见 [../design/certificate-binding.md](../design/certificate-binding.md)
