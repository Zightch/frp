# 当前 Todo

## 1. 目标要求

上一轮目标：修复 work 连接握手风暴，完成协议 v4 帧化单流复用，建立并发与性能基线，并补登录层重连退避。

状态：已完成。当前没有进行中的开发目标。阶段 2 的同连接多流按 256 / 512 并发基线结论暂缓，等目标并发达到数千时再评估。

## 2. 当前现状

- 协议版本 `4`，传输层 4 字节长度字段，字段值为负载长度减一，整帧上限 65 KiB，业务 body 上限 64 KiB。
- TCP 数据面使用 `stream.data` / `stream.close`，work 连接一条流结束后回到 idle 池；raw relay 已删除。
- 256 / 512 条同时在线连接仍按 1:1 增加 work 连接，短连接 churn 已由复用解决。
- 登录失败分类退避：普通 `1s` 到 `60s`，冲突 `30s` 到 `60s`，证书 / 协议 / 终态远端错误 `5min`。
- 小帧写路径：body 不超过 8 KiB 时整帧一次 `Write`。

## 3. 工作内容

- [x] 修复 work 连接补池无节流导致的 TLS 握手风暴，补池改为退避和单次触发。
- [x] 建立端到端、传输层和发送模式性能基线。
- [x] 传输层改为 4 字节长度字段、65 KiB 上限、池化读取和就地解析。
- [x] 协议升到 v4，新增 `stream.data` / `stream.close`。
- [x] work 连接从 raw relay 改为帧化单流复用，流结束后回 idle 池。
- [x] 建立 256 / 512 条同时在线连接基线，确认当前并发模型。
- [x] 登录层重连改为分类退避与 jitter，登录错误不再直接退出进程。
- [x] 小帧合并为单次 `Write`，确认 1 KiB 场景无回退。
- [x] 工作流加入 `[x]` / `[ ]` 完成标记和已完成节。
- [x] 核对开发原则，清理测试专用包装、未使用代码和过期文档说法。
- [x] 按职责拆分 `frps/pkg/protocol/protocol.go`，文件控制在 1000 行以内。
- [x] 删除 Makefile 的 termux 构建平台并同步 README。
- [x] 连接管理表格客户端列置左固定、操作列右固定。
- [x] 修复诊断页网卡速率小于 1 B/s 时显示 `undefined/s`。
- [x] README 增加版本号生成、查看、覆盖和发版说明，并修正过期能力描述。

## 4. 实现细节

- 传输层：`ReadFrameInto`、`WriteFrameVectored`、`ParseFrameInPlace`；长度字段 `0x00000000` 表示 1 字节，`0xFFFFFFFF` 按公式表示 4 GiB，实际超过 66560 字节被拒绝。
- 协议：`stream.data` body 1–65536 字节；`stream.close` body 为 `u16 reason`，`flags` bit0 表示半关闭。
- 复用：frps 流结束 `Release` 回 idle 队尾，frpc `MarkIdle` 后继续等待下一条 `stream.open`；只有错误、会话替换和 shutdown 才 `Retire`。
- 重连：`reconnectBackoff` 区分 transient / conflict / deterministic；登录成功后清零普通失败退避。
- 写路径：前缀和业务头合并为 16 字节头；body ≤ 8 KiB 走池化单缓冲一次写，大帧最多两次写。

## 5. 测试工作

- `go test ./...`：`frps`、`frpc` 全部通过。
- `go test -race`：`internal/control/wiring`、`pkg/transport`、`pkg/protocol`、`frpc/internal/client` 通过。
- `go test -tags testhooks ./internal/control/wiring` 通过。
- e2e：TCP 单端口 happy_path / local_unavailable、TCP range、UDP 单端口、UDP range 全部通过。
- 性能：端到端上行中位数 `2489.37 Mbps`、下行 `14680.64 Mbps`；传输层 TCP proxy 中位数 `3091.62 Mbps`。
- 并发：256 / 512 全部建链成功，work 连接增量等于并发数。

## 6. 开发原则

引用 `docs/development-principles.md`，本轮已按以下约束执行：

- 极简核心（§1）：只做单流复用，没有提前实现多流调度或 fan-out。
- 激进更新（§2）：协议 3 → 4，只保留帧化一种数据面实现，没有兼容分支。
- 单一来源（§3）：work 连接状态只由池和 handle 持有；帧上限和业务 body 上限各只有一个常量来源。
- 边界检查（§4）：长度、类型、flags、`streamId` 和 body 上限只在传输层和协议层校验。
- 删除优先（§6）：删除 raw relay 复制函数、旧测试和对应文档段落。
- 测试覆盖（§7）：补长度边界、半关闭、复用、退避分类、并发和性能验证。
- 文档跟随实现（§8）：协议、架构、技术设计和进度归档与代码同批提交。

## 7. 已完成

- [x] 2026-11-09 修复 work 连接补池风暴，补池退避与会话级重建（`113d4f9`、`1f77ea7`）。
- [x] 2026-11-09 建立端到端、传输层和发送模式性能基线（`5c604a5`）。
- [x] 2026-11-09 协议 v4 与 work 连接帧化单流复用（`69fcd8b`、`dec7715`）。
- [x] 2026-11-10 新增 256 / 512 并发基线（`daa10f1`）。
- [x] 2026-11-10 登录层重连分类退避与 jitter（`c8202ee`）。
- [x] 2026-11-10 小帧写路径合并为单次 Write（`6dd37cc`）。
- [x] 2026-11-10 工作流加入完成标记和已完成节（`1fc2872`）。
- [x] 2026-11-10 代码与文档整理（`26592ea`）。
- [x] 2026-11-10 protocol 包按职责拆分（`d6240ed`）。
- [x] 2026-11-12 删除 termux 构建平台（`c0e47eb`）。
- [x] 2026-11-12 连接管理表格客户端列置左固定、操作列右固定（`ce790c7`）。
- [x] 2026-11-12 修复网卡速率小于 1 B/s 时显示 `undefined/s`（`a96c197`）。
- [x] 2026-11-12 README 增加版本号说明并修正过期能力描述（本次提交）。

参考：`docs/progress/README.md`
