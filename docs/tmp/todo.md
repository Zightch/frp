# 当前 Todo

## 1. 目标要求

本轮目标：处理第三轮复审提出的问题，收敛单一来源并清理残留。阶段划分：

1. 单一来源：`dbschema` 的 SQLite / MySQL 表定义合并为一份；绑定表读写只留在 `api/ratepolicy`；runtime issue 使用结构化 kind。
2. 删除优先：删除零引用函数、`runtime` 纯别名层、状态常量别名与测试专用生产 API。
3. 结构拆分：`runtime/state` 实现与 `dbschema` 生成、校验按职责拆文件。
4. 测试与 CI：补真实 MySQL 集成、`bad_token` / `disabled_group` e2e，稳定 framebuf 池断言。
5. 文档：同步拆分后的结构路径，明确 `docs/progress/` 的用词边界。

完成标准：

- `dbschema` 只有一份逻辑表定义，SQLite / MySQL 生成 DDL 与重构前逐字一致。
- `rate_policy_bindings` 的读写只出现在 `api/ratepolicy`。
- `runtime` 包不再导出纯类型别名；`RuntimeIssueKind` 只读存储的 kind，不从展示文案反推。
- 零引用死代码与双份状态常量清零；`runtime/state`、`dbschema` 单文件不再接近 1000 行。
- frps / frpc 的 build、vet、全量测试、`-tags testhooks`、关键包 `-race`、四条 e2e、真实 MySQL 集成和 gofmt 全部通过。

本轮不做 / 待定：

- `pkg/protocol/codec`、`wiring` 前缀组、`frpc/client` 前缀组的拆包（依赖先抽接口）。
- 恢复请求每隧道只关闭一个绑定（待定）。
- `abortStream` 两侧保持对称实现，不跨包抽象。

## 2. 当前现状

- `control/runtime` 覆盖率 `84.4%`，`control/runtime/state` 覆盖率 `99.8%`，`dbschema` 有测试且覆盖率 `68.9%`。
- `rate_policy_bindings` 只在 `api/ratepolicy` 写入，删除隧道、删除分组和绑定清理处于同一事务；SQLite / MySQL 建表语句由 `logicalTables` 投影出各方言 `tableSpec` 后生成，手写 `CREATE TABLE` 副本已删除。
- `ConcreteSessionState` 只保存 `Control` 和 `identity`，`DesiredGroup`、`Group`、`Pending`、`Recovery` 镜像字段和死方法 `RefreshPendingConfig` 已删除。
- `internal/system` 已拆成 `network/`、`portowner/`、`stats/`，根包只保留 effective-IP 归一化，两个零引用替身已删除。
- `bad_token` / `disabled_group` e2e 按 info 级日志契约断言，CI 配置覆盖 `happy_path`、`bad_token`、`disabled_group` 和 `management-webui`。
- 构建入口由 Makefile 统一，`make all` 构建全部支持平台并可选打包。
- 本批完成 `dbschema` 单一表定义、`runtime/state` 原 `types.go` 拆分、零引用死代码与 `runtime` 纯别名层删除、管理 API 去重和 runtime issue 结构化 kind。
- 剩余待办：恢复请求每隧道只关闭一个绑定（待定）；`pkg/protocol/codec_*.go`、`wiring` 前缀组、`frpc/client` 前缀组暂不拆包。

## 3. 工作内容

- [x] 补 `control/runtime` 的 `convert`、`index`、`issues`、`model`、`plan`、`project`、`recovery`、`scan` 测试，覆盖率从 `16.2%` 升到 `84.4%`。
- [x] 补 `control/runtime/state` 测试，覆盖率从 `39.5%` 升到 `99.8%`。
- [x] 补 `dbschema` 测试，覆盖率 `68.9%`。
- [x] `api/groupconfig` 通过注入的 `BindingCleaner` 清理 `rate_policy_bindings`，实现放在 `api/ratepolicy`。
- [x] 补删除隧道、删除分组和回滚测试。
- [x] `dbschema` 改为由 `tableSpec` 生成 DDL，删除 SQLite / MySQL 手写 `CREATE TABLE` 副本。
- [x] 验证旧 SQLite 库升级校验通过。
- [x] `bad_token` / `disabled_group` 改为按 info 级日志契约断言（`重连 frps 中...`），不再等待 `frpc` 退出；仅在显式 `--frpc-log-level debug` 时断言错误文本。
- [x] `ConcreteSessionState` 删除 `DesiredGroup`、`Group`、`Pending`、`Recovery` 字段和死方法 `RefreshPendingConfig`。
- [x] 镜像字段特征测试改为派生访问器断言。
- [x] `internal/system` 拆成 `network/`、`portowner/`、`stats/`，根包只保留 effective-IP 归一化。
- [x] 删除 `network_snapshot_fake.go` 中两个零引用替身，`ScriptedCollector` 移到 `network/collector_fake_test.go`。
- [x] 评估 `pkg/protocol/codec_*.go`、`wiring` 前缀组和 `frpc/client` 前缀组，记录暂不拆分的理由。
- [x] 同步控制面、架构、测试基建和进度归档文档。
- [x] 跑 frps / frpc build、vet、全量测试、`-tags testhooks`、关键包 `-race` 和两条 e2e。
- [x] `DesiredTunnelRuntime.LocalHost` 从 `string` 改为 `protocol.Host`，删除 `Host.String()` → `ParseHost` 往返与忽略错误的写法，快照相等比较改用 Host 语义比较。
- [x] `RuntimeState` 新增 `AttachedConfigVersion`：监听器挂载时写入，空闲重置和冻结时清零；`RuntimeSnapshotIndex` 不再借用 `Runtime.Generation`。
- [x] 删除无生产调用方的 `IssueStore.Record` 与 `wiring.recordTunnelRuntimeIssue`，保留 `RecordForConfig`。
- [x] 用 `FRPS_TEST_MYSQL_DSN` 在 MySQL 8.4.8 真实实例验证生成 DDL：清表、`Ensure` 幂等、逐表 `validateTable`、断言 10 张表存在。
- [x] `dbschema` 的 10 张表合并到 `spec.go` 的唯一 `logicalTables`，SQLite / MySQL 只在类型与方言选项上分支；拆成 `spec.go`、`generate.go`、`validate.go`、`load.go`、`load_sqlite.go`、`load_mysql.go`，删除 `schema.go`，生成 DDL 与重构前逐字一致。
- [x] `api/groupconfig` 读路径改走 `BindingChecker.HasTunnelBindings`，绑定表读写只保留在 `api/ratepolicy`。
- [x] `runtime/state` 的原 `types.go` 拆成 `types.go`、`observe.go`、`stream.go`、`runtime.go`、`config.go`、`accessors.go`；过期“镜像字段”注释与测试文件名改为“派生字段”。
- [x] 删除 frps 侧 `wiring` 的 `writeFrame`、`writeError`、`writeFramesWithSession`、`replyTCPWorkRegisterError`、`cloneUDPAddr`、`sockAddrFromNetAddr`、`sockAddrString`，`protocol` 的 `longstr`，`ratepolicy.NormalizeMode`；删除 frpc 侧 `sessionState.stream`，`setSnapshot`、`currentState` 移到 `_test.go`。
- [x] 管理 API 去重：`httpx.Error` 成为唯一错误类型，`GroupRuntimeRefresher`、`TunnelRuntimeStatusReader` 收进 `httpx`，`RefreshGroups`、`RequireService` 各一份，`storage.RowTime` 取代 4 份 `rowTime`，`protocol.StreamCloseResult` 取代两份 `closeResult`。
- [x] runtime issue 带结构化 kind：`IssueStore` 保存 `{Reason, Kind}`，`RuntimeIssueKind` 直接读 kind；三处端口冲突判定收成 `listener.IsListenPortConflictError`；`TunnelIDForBinding` 移到 `session` 包。
- [x] 删除 `runtime` 纯别名层：删除 `control/runtime` 顶层类型别名文件与 `interface.go` 中的 10 个纯别名，调用方直接引用 `session`、`repo`、`listener`、`bind`、`runtime/state`。
- [x] 删除 `api/groupconfig` 状态常量的导出与私有别名双份定义，`ProxyGroupStatusReasonSnapshotUnavailable` 改为私有。
- [x] 两处 `abortStream` 保留对称实现并注明不跨包抽象的原因。
- [x] `framebuf` 两个依赖 `sync.Pool` 内部身份的测试改为只断言可观察结果，删除 race 辅助文件；连续 50 次非 race、5 次 race 稳定。
- [x] GitHub e2e 增加 `bad_token`、`disabled_group`，GitLab 增加 e2e job；文档规则明确 `docs/progress/` 归档豁免当前用词规则。
- [x] 跑 frps / frpc build、vet、全量测试、`-tags testhooks`、`runtime` / `wiring` / `session` 的 `-race`、MySQL 集成、`happy_path` / `hot_reload` / `bad_token` / `disabled_group` 四条 e2e 和 gofmt。

## 4. 实现细节

- `BindingCleaner` 由 `api/groupconfig` 定义接口，`api/ratepolicy` 提供实现；删除隧道、删除分组和绑定清理在同一事务内完成。
- `dbschema` 以 `tableSpec` 为唯一事实来源生成建表和索引语句，SQLite 与 MySQL 只在类型映射和语句格式上分支。
- `bad_token` / `disabled_group` 的 e2e 只等待 `frpc` 输出 info 级 `重连 frps 中...`，错误文本只在 debug 级别下断言。
- `ConcreteSessionState` 的 `Control` 保存 desired/applied/pending 配置，`identity` 保存 ID / Name / Enabled / EffectiveIP / ClientSecretHash；Group、Pending、Recovery 从 `Control` 按需派生。
- `internal/system` 根包保留 `effective_ip` 归一化与监听地址展开；网络快照、端口占用、指标采集分别放在 `network/`、`portowner/`、`stats/`。
- 暂不拆分的三组：`pkg/protocol/codec_*.go` 的 `Marshal` / `Unmarshal` 是公开 API，约 267 处调用，拆包会形成 `protocol -> codec -> protocol` 反向依赖；`wiring` 的 `runtime_*` / `tcp_*` / `rate_*` / `session_*` 和 `frpc/client` 的 `work_*` 都是 `*Server` / `*Client` / `*sessionState` 方法分片，拆包需要导出内部状态或大量窄接口。

## 5. 测试工作

- `cd frps && go build ./... && go vet ./... && go test ./...`：通过。
- `cd frps && go test -tags testhooks ./...`：通过。
- `cd frpc && go build ./... && go vet ./... && go test ./...`：通过。
- `cd frps && go test -race ./internal/control/runtime/state ./internal/control/wiring`：通过。
- `python test/e2e_tcp_single.py --scenario bad_token`：通过。
- `python test/e2e_tcp_single.py --scenario disabled_group`：通过。
- 覆盖率：`control/runtime` `84.4%`，`control/runtime/state` `99.8%`，`dbschema` `68.9%`。
- MySQL 实跑：设置 `FRPS_TEST_MYSQL_DSN` 后运行 `go test ./internal/dbschema -run TestGeneratedMySQLSchemaBootstrapsAndValidates`：通过。

## 6. 开发原则

引用 `docs/development-principles.md`，本轮约束：

- 单一来源（§3）：`dbschema` 只有 `tableSpec` 一份建表定义，`rate_policy_bindings` 只有 `api/ratepolicy` 一个写入者，配置快照只有 `Control` 一份。
- 边界检查（§4）：绑定清理和业务删除处于同一事务，回滚测试覆盖清理失败。
- 删除优先（§6）：删除镜像字段、死方法和零引用替身。
- 文档跟随实现（§8）：控制面、架构、测试基建和进度归档同步到拆分后的路径与状态所有权。

## 7. 已完成

- [x] 2026-11-20 第二轮：补测试降低风险并处理 5 个遗留项，`7afbb56`，详见 `docs/progress/2026-11-20.md` 第二轮一节。
- [x] 2026-11-20 第三轮：`LocalHost` 改用 `protocol.Host`、监听器显式记录 `AttachedConfigVersion`、删除非版本化 Issue 写入，并在 MySQL 8.4.8 真实实例验证生成 DDL，`5957a11`，详见 `docs/progress/2026-11-20.md` 第三轮一节；只剩恢复请求单绑定待定。
- [x] 2026-11-21 构建入口：`make all` 构建全部支持平台并可选打包，`88784f2`。
- [x] 2026-11-21 第三轮复审整理：`dbschema` 单一 `logicalTables` 与文件拆分、`rate_policy_bindings` 读路径注入 seam、`runtime/state/types.go` 拆分、零引用死代码与 `runtime` 纯别名层删除、管理 API 去重、runtime issue 结构化 kind、`framebuf` 测试稳定化、CI 补 e2e，`fbe4a72`，详见 `docs/progress/2026-11-21.md`。
- [x] 2026-11-21 复审补充：阻塞原因统一走 `IssueKindForError`、删除私有转发与 5 个零引用函数、`dbschema` 删除未赋值字段、归档豁免句只留一处、`.gitattributes` 固定 Go 源文件 LF，`f4be950`（`.gitattributes` 为 `fb07bd1`），详见 `docs/progress/2026-11-21.md`。
- [x] 2026-11-21 只写状态清理：删除 `SQL.objectID`、`Tx.parent`、`SQL.Ping`/`PingContext`、`Runtime.Assets`，测试专用计数访问器移到测试文件，`0bb53c8`。
- [x] 2026-11-21 客户端观测清理：删除 `observe.ClientObservedState`、`ReloadSummaryObservedState`、`ObservedState.Client` 与 `testsupport` 别名，文档改为只描述服务端观测，`4905a6f`。
