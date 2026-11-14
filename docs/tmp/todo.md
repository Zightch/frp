# 当前 Todo

## 1. 目标要求

消除 work 连接接收队列的内存放大：每帧只占用与自身业务 body 档位相符的缓冲，不按最大帧长统一取整。

完成标准：

- 小帧（body 小于 `1 KiB`）在流缓冲里不再各占一块 `65 KiB` 缓冲。
- 大帧（`64 KiB` body）仍走最大档位，不为取整额外复制数据。
- 水位触发时机不变：仍按业务 body 字节计 `512 KiB` 高水位、`256 KiB` 低水位。
- `frps`、`frpc` 全部测试通过。

本轮不做：

- 不按「缓冲容量」或「入队帧数」加第二道界。
- 不改水位参数、暂停超时和线格式。

## 2. 当前现状

多流复用把两端 work 连接读循环改成「从固定 `64 KiB` 池取缓冲 → `ParseFrameInPlace` → 把整块缓冲交给流缓冲」。水位按业务 body 字节计数，缓冲实体按最大帧长取整，两者口径不一致：`1 KiB` body 的帧要累积 512 帧才到高水位，而这 512 帧各占一块 `65 KiB` 缓冲，暂停前实际内存约 `34 MB`，放大 34 倍。帧越小放大越明显，`1 B` body 的帧会放大到 `34.9 GB`。

涉及代码位置：`frps/pkg/transport`、`frps/pkg/framebuf`、`frps/pkg/streamflow`、`frps/internal/control/wiring`、`frpc/internal/client`。

## 3. 工作内容

- [x] `pkg/transport` 退回只做帧定界：拆出 `ReadFrameLength` / `ReadFrameBody`，删除帧读缓冲池和 `protocol` 导入。
- [x] 新增 `pkg/framebuf`：业务 body 九档表、池、`ReadFrameOwned` 和 `ReadFrameFrom`，实际缓冲是档位加 `protocol.HeaderLen`。
- [x] 两端 mux 读循环改用右尺寸缓冲，`stream.data` 连同 `release` 转交流缓冲。
- [x] 删除 `transport.ReadFrameInto`、`SlicedFrameIO`、`OwnedFrameIO`、`ErrBufferTooSmall`、`streamflow.BufferPool`。
- [x] 补缓冲档位和流缓冲实际容量的测试。
- [x] 同步 `docs/protocol.md`、`docs/frps-frpc-current-architecture.md`、`docs/project-overview.md`、`docs/frps/technical/{architecture,control-plane}.md`、测试范围文档和本日进度归档。

## 4. 实现细节

- 档位表固定为 `64 B` / `256 B` / `1 KiB` / `2 KiB` / `4 KiB` / `8 KiB` / `16 KiB` / `32 KiB` / `64 KiB`，只在 `pkg/framebuf` 一处维护；body 决定档位，实际缓冲是档位加 `protocol.HeaderLen`，相邻档位最多差一倍。
- `pkg/transport` 不认识业务头：只提供读长度、读帧体、写帧。写路径的「小头与长度前缀合成一次写」用通用阈值，不再引用业务头长度。
- `ReadFrameOwned` 返回的整帧容量等于「档位 + 业务头长度」，其中 body 子切片的容量正好等于档位；`stream.data` 的 body 是它的子切片，所有权和归还闭包一起进入流缓冲；消费完调用 `release` 归还到原档位，跨档位归还会被丢弃。
- 读循环对未被流接管的帧（`stream.opened`、`stream.close`、`pause` / `resume`、未知流的在途帧）在分发后立即归还缓冲。
- 档位按业务 body 选取，水位按业务 body 字节累计，业务头只占缓冲、不计入水位；超过 `64 KiB` body 的帧按实际长度临时分配。
- 水位语义不变：`streamflow.Buffer` 仍按业务 body 字节累加和扣减。

## 5. 测试工作

- `framebuf.TestReadFrameOwnedSizesBufferToFrame`：小帧缓冲容量小于 `1 KiB`；`64 KiB` body 落到最大档位（`65548` 字节）；超过档位上限的帧按实际长度分配。
- `framebuf.TestReadFrameFromFallsBackForCustomFrameIO`：非真实传输的 `FrameIO` 走自己的 `ReadFrame`。
- `transport.TestReadFrameLengthThenBody`、`TestReadFrameLengthRejectsPayloadAboveMax`：定界拆成读长度、读帧体后行为不变。
- `TestMuxStreamDataKeepsFrameSizedBuffer`：经真实管道读入一条 `stream.data`，流缓冲里取出的数据容量小于 `1 KiB`。
- `TestMuxIgnoresFramesForClosedStream`、`TestMuxRejectsEmptyDataBody` 改用 `release` 参数。
- `go test ./...` 在 `frps`、`frpc` 两个模块下全部通过。

## 6. 开发原则

引用 `docs/development-principles.md`，本轮约束：

- 极简核心（§1）：只改读缓冲取用方式，不顺手改水位、暂停或线格式。
- 激进更新（§2）：旧的 `ReadFrameInto` / `SlicedFrameIO` / `BufferPool` 直接删除，不保留双轨实现。
- 单一来源（§3）：档位表和缓冲池只在 `pkg/framebuf` 维护，传输层不重复业务头长度，两端 mux 不再各持一份池。
- 边界检查（§4）：帧长校验仍在读入处一次完成，超过 `65 KiB` 直接返回 `ErrFrameTooLarge`。
- 结构重构（§5）：按依赖方向拆层。`transport` 只做帧定界，`framebuf` 承接业务头长度和档位策略，两边都只向下依赖；归还动作用闭包随帧流转。
- 删除优先（§6）：删除失去调用方的 `ReadFrameInto`、`SlicedFrameIO`、`OwnedFrameIO`、`ErrBufferTooSmall`、`BufferPool`。
- 测试覆盖（§7）：补缓冲档位与流缓冲实际容量的断言，替换失效的 `ReadFrameInto` 测试。
- 文档跟随实现（§8）：协议文档和架构文档只写当前缓冲取用方式。
- 语言风格（§9）：按文档规则用具体动作和可观察结果描述。

## 7. 已完成

- [x] 2026-11-14 帧读缓冲按业务 body 分档取用，`1 KiB` body 在 `512 KiB` 水位内的实际占用从约 `34 MB` 降到约 `530 KB`，见 `docs/progress/2026-11-14.md`。
- [x] 2026-11-14 修正文档规则分类和互链，统一 todo 规定以 `workflow.md` 为准（`5017eb6`）。
- [x] 2026-11-14 同步协议 v5 多流、停走、无单连接上限和测试命令到架构、总览、协议与测试文档（`5017eb6`）。
- [x] 2026-11-14 补全 `frps` 和 WebUI 文档索引，拆分测试基建文档并移入 `design/`，删除历史重构蓝图（`5017eb6`）。
- [x] 2026-11-14 清理正式文档中的“收口”“口径”“收束”“闸口”，相对链接检查为 0 断链（`5017eb6`）。
