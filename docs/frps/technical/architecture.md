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
3. 加载超时设置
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

- 每秒读取宿主指标和运行时连接快照
- 计算连接、隧道、分组的转发速率
- 保留两分钟采样历史
- 管理抓包记录、抓包文件和下载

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

- 证书资产仓储与服务
- PEM 解析
- 上传与生成校验
- 系统 CA 与数据库资产准备
- 下载产物组装

### `internal/storage`

- SQL 抽象
- 事务包装
- SQLite / MySQL 驱动注册
- 行解码与时间解析：`RowString` / `RowInt64` / `ParseTimestamp`

### `pkg/streamflow`

- 单流单方向接收缓冲
- 暂停 / 恢复信号
- 两端 work connection mux 共用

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
