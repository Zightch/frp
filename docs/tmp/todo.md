# 当前 Todo

## 1. 目标要求

第二轮目标：先补测试降低重构风险，再处理 5 个遗留项。第三轮处理其中 4 项，恢复请求每隧道只关闭一个绑定待定。阶段划分：

1. 测试补齐：提高 `frps/internal/control/runtime`、`control/runtime/state` 和 `dbschema` 的覆盖率。
2. 单一来源：`rate_policy_bindings` 只保留一个写入者；`dbschema` 只保留一份建表定义。
3. 去镜像：`ConcreteSessionState` 只保留 `Control` 和分组身份，其余视图按需派生。
4. 目录拆分：`internal/system` 按网络、端口、指标拆包；评估三组前缀文件是否可拆。
5. e2e 与归档：`bad_token` / `disabled_group` 改按日志契约断言，同步文档与进度归档。

完成标准：

- `control/runtime`、`control/runtime/state`、`dbschema` 的覆盖率分别达到 `84.4%`、`99.8%`、`68.9%`。
- `rate_policy_bindings` 只在 `api/ratepolicy` 写入，删除路径在同一事务内清理绑定。
- `dbschema` 的 SQLite / MySQL 建表语句都从 `tableSpec` 生成，没有手写副本。
- `ConcreteSessionState` 不再保存 `DesiredGroup`、`Group`、`Pending`、`Recovery` 字段。
- `internal/system` 根包只保留 effective-IP 归一化，网络、端口、指标各自成包。
- frps / frpc 的 build、vet、全量测试、`-tags testhooks`、关键包 `-race` 和两条 e2e 全部通过。

本轮不做：

- `pkg/protocol/codec`、`wiring` 前缀组、`frpc/client` 前缀组的拆包（依赖先抽接口）。
- 恢复请求每隧道只关闭一个绑定（待定）。

## 2. 当前现状

- `control/runtime` 覆盖率 `16.2%`，`control/runtime/state` 覆盖率 `39.5%`，`dbschema` 没有测试。
- `rate_policy_bindings` 有多个写入点，删除隧道和删除分组时绑定清理不完整。
- SQLite / MySQL 各有一份手写 `CREATE TABLE` 副本，和 `tableSpec` 存在漂移风险。
- `ConcreteSessionState` 保存 `DesiredGroup`、`Group`、`Pending`、`Recovery` 镜像字段，与 `Control` 重复；`RefreshPendingConfig` 已无调用方。
- `internal/system` 把网络快照、端口占用和指标采集放在同一个包。
- `internal/system/network_snapshot_fake.go` 有两个零引用替身。
- e2e 的 `bad_token` / `disabled_group` 等待 `frpc` 退出，与当前固定 `5s` 重连行为不一致。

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

- [x] 2026-11-20 第二轮：补测试降低风险并处理 5 个遗留项，详见 `docs/progress/2026-11-20.md` 第二轮一节。本轮尚未提交。
- [x] 2026-11-20 第三轮：`LocalHost` 改用 `protocol.Host`、监听器显式记录 `AttachedConfigVersion`、删除非版本化 Issue 写入，并在 MySQL 8.4.8 真实实例验证生成 DDL；只剩恢复请求单绑定待定，详见 `docs/progress/2026-11-20.md` 第三轮一节。尚未提交。
