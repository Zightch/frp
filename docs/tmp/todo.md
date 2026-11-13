# 当前 Todo

## 1. 目标要求

让 `docs/` 的说明与当前代码实现一致，代码、测试、构建和配置资产保持冻结。本轮只改文档、文档索引、进度归档和 todo，不改 `*.go`、`*.vue`、`*.ts`、Python 测试脚本、`Makefile` 与运行配置。

完成标准：

- 文档中的协议版本、连接模型、模块清单、测试命令与当前代码一致。
- 规范文档之间不再互相矛盾，文档内相对链接全部可达。
- 每份正式文档都能从 `docs/README.md` 或对应子项目索引进入。
- 文档分类和用词符合 `docs/documentation-rules.md`。

本轮不做：

- 代码重构、协议调整、测试脚本修改。
- 新增功能、性能验证或实现状态变更。

## 2. 当前现状

最近三轮已经把 work 连接改成多流复用（协议 v5、`stream.pause` / `stream.resume`），并取消了单连接并发流上限。最新实现文档已同步这些变化，但文档层仍留有以下问题：

- `docs/documentation-rules.md` 的分类规则描述的是不存在的目录；它与 `docs/development-principles.md` 的互链都是断链。
- `docs/README.md` 与 `docs/workflow.md` 对 `docs/tmp/todo.md` 的规定相反：前者要求只写未完成项和唯一下一步，后者要求保留 `[x]` 和已完成清单。
- `docs/tmp/todo.md` 仍停留在多流设计评估阶段，现状和结论都已过时。
- `docs/frps-frpc-current-architecture.md`、`docs/project-overview.md`、`docs/frpc/project-overview.md` 仍保留单流池语义、旧文件清单或过期日期。
- 测试文档的脚本清单缺 `e2e_tcp_concurrency.py`、`e2e_transport_perf.py`、`e2e_tcp_perf_matrix.py`。
- 多份正式文档没有索引入口；`docs/initial-architecture-refactor-blueprint.md` 作为历史结构说明留在正式目录。
- `docs/frps/development/testing-infrastructure.md` 1034 行，职责是测试基建设计，放在 `development/` 且超过开发原则的文件行数阈值。
- 正式文档中仍有“收口”“口径”“收束”“闸口”等文档规则要求改写的词。

涉及代码位置：`frps/pkg/streamflow`、`frps/pkg/protocol`、`frps/internal/control/wiring`、`frpc/internal/client`、`test/`。本轮只读这些代码，不修改。

## 3. 工作内容

- [x] 修正 `docs/documentation-rules.md` 的分类规则和相对链接，按实际目录重写。
- [x] 修正 `docs/development-principles.md` 指向文档规则的路径。
- [x] 统一 `docs/README.md` 与 `docs/workflow.md` 对 todo 的规定，以 workflow 为准。
- [x] 按本轮目标重写 `docs/tmp/todo.md`。
- [x] 修正 `docs/frps-frpc-current-architecture.md` 的日期、连接释放语义、多流模块和源码清单。
- [x] 修正 `docs/project-overview.md` 的 `--tls`、多流能力、仓库结构和测试基线。
- [x] 修正 `docs/frpc/project-overview.md`、`docs/frpc/technical-design.md` 的文件清单、池语义和测试基线。
- [x] 修正 `docs/protocol.md` 中 `connection` 的定义。
- [x] 修正 `docs/frps/technical/architecture.md` 的启动 / 关闭顺序和共享包说明。
- [x] 补全 `docs/regression-entry.md`、`docs/frps/development/testing-debugging.md`、`docs/frpc/testing-debugging.md` 的测试命令清单。
- [x] 修正 `docs/frps/development/testing-debugging.md` 的断链和固定绝对路径。
- [x] 把 `docs/frps/development/testing-infrastructure.md` 移到 `design/` 并拆成基建设计和覆盖 / 门槛两份文档。
- [x] 建立 `docs/webui/README.md`，补全 WebUI 文档入口。
- [x] 补全 `docs/frps/README.md` 的完整索引。
- [x] 删除 `docs/initial-architecture-refactor-blueprint.md` 及其索引项。
- [x] 按 `docs/documentation-rules.md` 清理正式文档中的“收口”“口径”“收束”“闸口”。
- [x] 更新 `docs/progress/2026-11-14.md` 和 `docs/progress/README.md` 索引。
- [x] 运行链接、路径和代码文件变更检查，提交并推送。

## 4. 实现细节

- 规范文档职责：`docs/workflow.md` 是执行流程唯一来源；`docs/documentation-rules.md` 是文档分类和用词的唯一来源；`docs/README.md` 只做索引和边界说明，不另写一套流程。
- todo 规则统一为：保留已完成项 `[x]` 和已完成清单；不维护“唯一下一步”；不堆积失效的历史过程；下一轮开始或用户明确要求时重写。
- 多流语义统一写成：同一 work connection 按 `streamId` 并发承载多条流；单连接并发流不设上限；流结束时只释放该流槽位，连接保持注册；每流按 512 KiB / 256 KiB 水位收发 `stream.pause` / `stream.resume`，暂停超过 5 分钟按中止关闭。
- 正式文档只描述当前实现；设计演进内容集中到 `docs/frps/design/`。
- 文档相对链接按文件实际位置计算；不写本机绝对路径，需要平台路径的位置使用占位符。

## 5. 测试工作

本轮不改代码，验证以文档一致性为主：

- 用脚本检查 `docs/` 下所有相对 Markdown 链接是否存在。
- 用 `grep` 检查 `Aicksaim`、`MaxStreamsPerWorkConn`、单流基线、`docs/rules/` 等过期引用。
- 用 `git diff --name-only` 确认变更只包含文档文件。
- 用 `git diff --check` 检查空白错误。

## 6. 开发原则

引用 `docs/development-principles.md`，本轮约束：

- 极简核心（§1）：只修文档说明，不顺手扩写新设计。
- 激进更新（§2）：过时的历史蓝图和旧结构说明直接删除，不保留双份说法。
- 单一来源（§3）：流程以 `workflow.md` 为准，文档规则以 `documentation-rules.md` 为准，索引不重复正文。
- 边界检查（§4）：链接、路径和术语在文档入口统一修正，不在多个文档各写一套规则。
- 结构重构（§5）：超过 1000 行的测试基建文档按职责拆分，并移入 `design/`。
- 删除优先（§6）：失去必要性的历史蓝图直接删除。
- 文档跟随实现（§8）：文档只写当前代码事实，不记录本轮之前的中间状态。
- 语言风格（§9）：清理文档规则列出的套话和比喻词。

## 7. 已完成

- [x] 2026-11-14 修正文档规则分类和互链，统一 todo 规定以 `workflow.md` 为准（`5017eb6`）。
- [x] 2026-11-14 同步协议 v5 多流、停走、无单连接上限和测试命令到架构、总览、协议与测试文档（`5017eb6`）。
- [x] 2026-11-14 补全 `frps` 和 WebUI 文档索引，拆分测试基建文档并移入 `design/`，删除历史重构蓝图（`5017eb6`）。
- [x] 2026-11-14 清理正式文档中的“收口”“口径”“收束”“闸口”，相对链接检查为 0 断链（`5017eb6`）。
