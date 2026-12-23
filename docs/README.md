# 文档索引

## 1. 阅读顺序

建议按下面顺序阅读：

1. [总体项目概述](project-overview.md)
2. [开发原则](development-principles.md)
3. [文档规则](documentation-rules.md)
4. [工作流](workflow.md)
5. [进度归档](progress/README.md)
6. [仓库级回归入口](regression-entry.md)
7. [联调环境](joint-debugging-environment.md)
8. [frps/frpc 当前代码架构图](frps-frpc-current-architecture.md)
9. [frps/frpc 协议文档](protocol.md)
10. `frps` 子项目文档
11. `frpc` 子项目文档
12. `WebUI` 文档
13. [当前轮 Todo](tmp/todo.md)

## 2. 平台级文档

- [总体项目概述](project-overview.md)
- [开发原则](development-principles.md)
- [文档规则](documentation-rules.md)
- [工作流](workflow.md)
- [进度归档](progress/README.md)
- [仓库级回归入口](regression-entry.md)
- [联调环境](joint-debugging-environment.md)
- [frps/frpc 当前代码架构图](frps-frpc-current-architecture.md)
- [frps/frpc 协议文档](protocol.md)

## 3. 当前轮执行文档

- [当前轮 Todo](tmp/todo.md)

## 4. 子项目文档

### 4.1 frps

- [文档索引](frps/README.md)
- [设计文档](frps/design/README.md)
- [功能总览](frps/features/overview.md)
- [技术文档](frps/technical/architecture.md)
- [开发文档](frps/development/getting-started.md)

### 4.2 frpc

- [项目概览](frpc/project-overview.md)
- [技术设计](frpc/technical-design.md)
- [开发文档](frpc/development-guide.md)
- [功能文档](frpc/functional-spec.md)
- [测试与调试文档](frpc/testing-debugging.md)

### 4.3 WebUI

- [文档索引](webui/README.md)

## 5. 文档边界

- 总体项目概述负责描述平台级目标、统一术语和核心边界。
- `development-principles.md` 负责定义仓库级统一开发原则，包括极简核心、激进更新、结构重构、测试和文档跟随约束。
- `documentation-rules.md` 负责定义文档分类、写作规则和用词对照。
- `workflow.md` 负责定义统一执行流程、`todo` 轮换、归档时机和 `.gitignore` / 提交约定。
- `joint-debugging-environment.md` 记录本机、Debian 虚拟机和公网 Linux 服务器的联调入口、产物分发及验证方法。
- `regression-entry.md` 负责定义仓库级最小 Go / Python 回归入口，不展开子项目内部测试设计细节。
- `progress/README.md` 负责说明进度归档目录和索引；`progress/*.md` 负责记录跨轮历史进度、当前停止线和已经确认的边界。
- `tmp/todo.md` 按 `workflow.md` 第 2 节组织，只承接当前轮执行计划；已完成项保留 `[x]` 和已完成清单，不堆积失效的历史过程；需要追溯历史时引用 `progress/README.md` 和对应日期归档。
- 协议文档负责定义 `frps/frpc` 之间的传输层分包格式和业务消息语义。
- `frps` 文档按 `design/`、`features/`、`technical/`、`development/` 四类组织，统一从 `docs/frps/README.md` 进入。
- `docs/webui/` 目录负责固定 `frps` WebUI 的当前页面实现和视觉规范，统一从 `docs/webui/README.md` 进入。
- `frpc` 文档负责定义客户端连接、配置领取、工作流量转发与重连机制。
- 具体代码实现时，如果设计有变化，应优先同步更新对应子项目文档，而不是只修改总体概览。

## 6. 当前阶段

当前仓库已经进入实现阶段，统一执行流程见 [工作流](workflow.md)，跨轮进度和停止线统一记录在 [进度归档](progress/README.md)，当前轮执行任务统一记录在 [当前轮 Todo](tmp/todo.md)。

设计文档继续定义中长期设计边界，避免后续开发时职责漂移。
