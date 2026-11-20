# 当前 Todo

## 1. 目标要求

按 `docs/development-principles.md` 的 9 条原则整理整个仓库：删除失去调用方的代码与重复实现，把同一事实统一到单一来源，修复失效测试，让文档与当前实现一致。

阶段划分：

1. 格式化与 CI：全仓 gofmt，GitHub 与 GitLab 执行同一组检查。
2. frps 控制面与数据层：删除死代码，合并重复的行解码、端口校验、会话检查和超时设置。
3. frpc 与 WebUI：删除只被测试引用的包装和镜像字段，合并重复认证检查。
4. 测试补充与验证：补 framebuf、`scripts/package` 和诊断页测试，跑全量检查。

完成标准：

- 全仓 gofmt 通过，两个 CI 都执行 gofmt、vet、测试、`-tags testhooks`、`scripts/package` 测试和 WebUI 构建。
- frps 控制面没有失去调用方的导出符号、透传函数和中转层。
- 行解码、端口校验、会话检查、超时设置、配置校验各只有一个定义。
- `-tags testhooks` 全部通过，没有 `t.Skip("obsolete…")`。
- frps / frpc 的 build、vet、测试，`scripts/package` 测试，WebUI 构建全部通过。

本轮不做：

- 目录按语义前缀拆分（`xxx_a` / `xxx_b` 收成 `xxx/`）。
- `ConcreteSessionState` 的镜像字段清理。
- `dbschema` 由 tableSpec 生成 DDL。
- `rate_policy_bindings` 的单一写入者。
- 11-08 遗留的浏览器截图验收与 Windows 主机指标核对。
- 11-15 遗留的 `e2e_tcp_single.py --scenario bad_token` 脚本断言与客户端终态重试不一致。

## 2. 当前现状

按 9 条原则逐项审计后的结论：

- frps 控制面残留 `facade`、`wiring/aliases`、`runtime/supervisor` 透传函数、未使用的 UDP / 排空事件与动作，以及 `app/schema_compat.go`。
- 数据层行解码有 28 份重复实现，时间常量 8 处，端口校验与会话检查分散在不同包。
- certassets 有 11 个零调用函数。
- frpc 残留 `isLoginConflictError`、`observeState` 观察链与镜像字段、只被测试引用的 `replyStreamOpened` / `onClose` / `ComposeKey`。
- WebUI 有 6 处重复认证检查、移动端重复摘要、解释性文案和死代码。
- `-tags testhooks` 有两条按旧「顶号」语义写的用例变红，5 个用例被 `t.Skip("obsolete…")` 跳过。
- GitLab 远端没有流水线；`scripts/package` 没有独立模块与测试；`frps/pkg/framebuf` 缺九档边界与 `release` 幂等测试。
- 文档存在内容错位：`protocol.md` 含宿主实现细节，总览与架构文档重复命令、表名和包结构，子项目文档含前端接口契约。

## 3. 工作内容

- [x] 全仓 Go 文件跑 `gofmt -w`；GitHub CI 增加 `gofmt -l frps frpc scripts` 检查；新增 `.gitlab-ci.yml`，执行与 GitHub 相同的检查。
- [x] 删除 `frps/internal/control/bind/manager.go`。
- [x] 删除 session 的 5 个 UDP / 排空事件与动作。
- [x] 删除 `wiring` 的 `pushConfig` / `pushReloadConfig`。
- [x] 删除 `runtime/supervisor.go` 的透传函数和 `SupervisorOperator`。
- [x] 删除 `facade.go`、`wiring/aliases.go`、`app/schema_compat.go`。
- [x] `internal/app` 改为直接 import `internal/control/wiring`。
- [x] 两条按旧「顶号」语义写的 testhooks 用例改为「同组第二条登录被拒绝」；删除 5 个 `t.Skip("obsolete…")`。
- [x] 行解码与时间格式合并到 `internal/storage` 的 `RowString` / `RowTimeString` / `RowInt64` / `RowBool` / `ParseTimestamp`，删除 28 份重复实现和 8 处时间常量。
- [x] `validPort` 改为 `protocol.ValidTunnelPort`。
- [x] `SessionGuard` 改为 `httpx.SessionGuard`。
- [x] 删除 `api/compat_test.go`。
- [x] 超时设置改为 `settings/timeouts` 单表驱动。
- [x] 删除 certassets 的 11 个零调用函数。
- [x] 删除 frpc 的 `isLoginConflictError`、`observeState` 观察链与镜像字段、`replyStreamOpened`、`onClose`、`localUDPSession.open` / `target`、`ComposeKey`。
- [x] `tcp_bridge.go` 改名为 `stream_registry.go`，`closeTCPWrite` 并入 `work_conn_mux.go`。
- [x] frpc 配置校验统一到一个入口，补 server host 与端口范围校验。
- [x] 补连续重连与端口校验测试。
- [x] WebUI 修复证书资产筛选清空后列表变空。
- [x] WebUI 删除移动端重复摘要、解释性文案和死代码。
- [x] WebUI 六处重复认证检查合并为 `useAuthGuard`。
- [x] `frps/pkg/framebuf` 补九档边界与 `release` 幂等测试，`release` 用 `sync.Once`。
- [x] `scripts/package` 补归档权限与目录布局测试，新增独立 `go.mod` 并接入两个 CI。
- [x] 运行诊断页补 `target_addr` 测试。
- [x] 跑 frps / frpc 的 build、vet、全量测试、`-tags testhooks`、`scripts/package` 测试、WebUI 构建和关键包 `-race`。
- [x] `protocol.md` 删除 challenge token 二进制布局、九档缓冲与内存测算、`stream.open` 实现步骤、整节「实现边界建议」、客户端 15s 读取超时、常量时间比较等宿主实现内容；1107 改为「占用即拒绝、不区分 `client_id`」；删除不存在的 1053/1054 引用。
- [x] `project-overview.md` 从 203 行压到 104 行，只保留定位、能力边界和顶层结构；`frps-frpc-current-architecture.md` 从 461 行降到 315 行，登录时序只留代码调用关系，ER 字段改为链接数据模型。
- [x] `docs/frps/` 按 features（可观察行为）与 technical（实现细节）分工整理；design 删除管理 API、JSON 示例、前端接入、购物车模型或改链接；修正「改名不触发热重载」「SNI 规则压缩不一致」「400/422」「时间格式」等事实。
- [x] `docs/frpc/`、`docs/webui/` 删除协议时序、证明算法、端口公式、命令矩阵与 TypeScript 接口契约，统一链接 `protocol.md`、`regression-entry.md`、`management-api.md`；`settings.md` 补超时设置 tab，`diagnostics.md` 补内网目标列与筛选；命令矩阵只留在 `docs/regression-entry.md`，删除 `testing-debugging.md` 的 29 行命令块并保留串行原因与覆盖重点。

## 4. 实现细节

- frps 控制面只保留一层直接依赖：`internal/app` import `internal/control/wiring`，不保留 facade、别名文件或透传函数。
- 数据库行解码只保留 `internal/storage` 的五个函数；时间格式只在该包定义，调用方不再自带常量。
- 端口范围校验只保留 `protocol.ValidTunnelPort`。
- 管理会话检查只保留 `httpx.SessionGuard`。
- 超时设置由 `settings/timeouts` 的一张表驱动，读取与写入都经过同一组函数。
- frpc 配置校验只有一个入口，校验 server host 非空、端口在 `1–65535`。
- `tcp_bridge.go` 改名为 `stream_registry.go`，`closeTCPWrite` 并入 `work_conn_mux.go`。
- WebUI 认证检查统一为 `useAuthGuard`，六个页面调用同一个组合函数。
- `scripts/package` 使用独立 `go.mod`，归档权限和目录布局在包内测试。
- `framebuf` 的 `release` 用 `sync.Once`，重复归还只执行一次。

## 5. 测试工作

- `cd frps && go build ./... && go vet ./... && go test ./...`：通过。
- `cd frps && go test -tags testhooks ./...`：通过，无跳过用例。
- `cd frpc && go build ./... && go vet ./... && go test ./...`：通过。
- `cd scripts/package && go test ./...`：通过。
- `cd frps/webui && npm run build`：通过。
- `gofmt -l frps frpc scripts`：无输出。
- `go test -race` 在 `frps/internal/control/wiring`、`frpc/internal/client`、`frps/pkg/framebuf` 等关键包通过。

## 6. 开发原则

引用 `docs/development-principles.md`，本轮约束：

- 单一来源（§3）：行解码、端口校验、会话检查、超时设置、配置校验各只保留一个定义。
- 边界检查（§4）：配置校验在唯一入口完成，覆盖 server host 与端口范围。
- 删除优先（§6）：删除 facade、别名文件、透传函数、零调用函数和失效测试。
- 文档跟随实现（§8）：归档删除已经失效的设计稿链接和未完成事项。

## 7. 已完成

- [x] 2026-11-20 按 9 条开发原则完成全仓整理，详见 `docs/progress/2026-11-20.md`。本轮尚未提交。
