# 仓库级回归入口

更新时间：2026-11-20

本文档是当前仓库的统一回归入口，只收录已经存在且当前有效的 Go 定向测试、模块级 `go test`、WebUI 构建和 Python e2e 命令矩阵。

边界固定如下：

- CI 自动执行最小矩阵，本地按改动面补跑；不新增自动化脚本。
- 不替代 `docs/frps/development/testing-debugging.md` 与 `docs/frpc/testing-debugging.md` 的细节说明。
- 日常回归以本文为入口；子项目内部测试设计和稳定性补充层细节仍以对应开发文档为准。

## 0. CI 入口

`.github/workflows/ci.yml` 在 push / pull_request 时执行：

- `Go ubuntu-latest / windows-latest`：`go vet ./...`、`go test ./...`、`go test -tags testhooks ./...`（`frps`）、`go test ./...`（`frpc`）。
- `WebUI`：`npm ci` + `npm run build`（含 `vue-tsc -b`），并把 `dist` 作为 e2e 输入。
- `E2E ubuntu-latest`：`e2e_tcp_single.py --scenario happy_path` 与 `e2e_management_webui.py`。

`frps/go.sum` 与 `frps/webui/package-lock.json` 已入库：Go 回归按只读模块模式执行，`npm ci` 依赖锁文件。缺少任一文件时本地与 CI 都会直接失败。

## 1. 使用约定

- Go 命令在对应模块目录内执行。
- Python e2e 命令在仓库根目录执行。
- 每完成一个最小代码步骤，先按改动面跑对应定向 Go 测试；阶段结束或准备归档时，再跑模块级 `go test ./...` 和核心 Python e2e。
- 涉及 `frps/internal/control` 的状态机、故障注入、竞争窗口或稳定性改动时，必须跑 `go test -tags testhooks ./internal/control/...`。
- 如果设置了 `FRPS_TEST_MYSQL_DSN`，`frps` 的 Go 回归只能串行执行，统一显式加 `-p 1 -parallel 1`，避免多个测试包共享同一 MySQL 库时互相删表或污染数据。
- 如果当前改动只是 `docs/`、`todo` 或进度归档文档，可以不额外执行代码回归。

## 2. 当前核心 Go / WebUI 回归

### 2.1 `frps`

常用定向回归入口：

```powershell
cd frps
go test ./internal/app
go test -tags testhooks ./internal/control/...
```

`frps` 模块级总回归：

```powershell
cd frps
go test ./...
go test -tags testhooks ./...
```

如果当前回归切到 MySQL：

```powershell
cd frps
$env:FRPS_TEST_MYSQL_DSN="frps:123456@tcp(127.0.0.1:3306)/frps"
go test -p 1 -parallel 1 ./...
go test -p 1 -parallel 1 -tags testhooks ./...
```

稳定性补充层入口：

```powershell
cd frps
go run ./cmd/stabilitymatrix -list
go run ./cmd/stabilitymatrix -profile platform
go run ./cmd/stabilitymatrix -profile all
```

控制面故障和竞争场景的直接必跑基线仍是 `go test -tags testhooks ./internal/control/...`；`stabilitymatrix` 用于补跑 `race`、多 `GOMAXPROCS`、配置抖动、soak、平台基线和资源压力 profile。

当前 TCP work-data-plane 的定向补充入口：

```powershell
cd frps
go test ./internal/control/wiring -run 'TestServerAcceptsTCPWorkConnection|TestServerShutdownSessionClosesBusyTCPWorkConnection|TestServerClosesPublicTCPConnectionWhenNoIdleWorkConn|TestServerRefreshGroupPushesUpdatedConfigToActiveSession|TestServerRefreshGroupBlocksReplacementSessionUntilRefreshCompletes' -count=1
go test ./internal/control/session ./internal/control/session/executor ./internal/control/runtime/serve/tcp -count=1
```

诊断面定向补充入口：

```powershell
cd frps
go test ./internal/diagnostics/... ./pkg/tap/...
go test ./internal/api -run 'TestDiagnosticsEndpointsRequireSessionAndReturnReadModels'
go test ./internal/control/wiring -run 'TestRelayMuxToPublicWritesPayloadAndHalfCloses'
```

抓包文件写在 `capture.dir`，默认 `./capture`，相对路径按配置文件所在目录解析。

### 2.2 `frpc`

常用定向回归入口：

```powershell
cd frpc
go test ./internal/client
```

`frpc` 模块级总回归：

```powershell
cd frpc
go test ./...
```

当前 TCP work-data-plane 的定向补充入口：

```powershell
cd frpc
go test ./internal/client -run 'TestClientRunSessionMaintainsTCPWorkPool|TestClientRunSessionReplenishesClosedTCPWorkConn|TestClientRunSessionRebuildsTCPWorkPoolAcrossSessions|TestClientHandleWorkStreamOpenUsesSnapshotForFirstStream|TestClientHandleWorkStreamOpenUsesReloadedSnapshotForNewStreams|TestIsTerminalRemoteErrorFollowsRetryableFlag' -count=1
```

### 2.3 WebUI

```powershell
cd frps/webui
npm ci
npx vue-tsc -b
npm run build
```

`npm run build` 已包含 `vue-tsc -b`；`dist` 是 Python e2e 和 `make package` 的共同输入。

## 3. 当前核心 Python e2e 矩阵

以下命令组成当前必须守住的最小端到端链路：

```powershell
python test/e2e_tcp_single.py --scenario happy_path
python test/e2e_tcp_single.py --scenario hot_reload
python test/e2e_tcp_single.py --scenario rate_limit_independent
python test/e2e_tcp_single.py --scenario rate_limit_shared
python test/e2e_tcp_single.py --scenario rate_limit_reload
python test/e2e_tcp_range.py
python test/e2e_tcp_range.py --scenario hot_reload
python test/e2e_udp_single.py --scenario happy_path
python test/e2e_udp_single.py --scenario idle_cleanup
python test/e2e_udp_range.py
python test/e2e_management_webui.py
python test/e2e_management_webui.py --webui-prefix /frps
```

对应覆盖边界如下：

- `e2e_tcp_single.py --scenario happy_path`：TCP 单端口最小正向链路。
- `e2e_tcp_single.py --scenario hot_reload`：在线整组热重载后，旧 TCP 运行态被关闭，新快照继续接流。
- `e2e_tcp_single.py --scenario rate_limit_independent`：独享限速策略按 tunnel 各自持有令牌桶。
- `e2e_tcp_single.py --scenario rate_limit_shared`：共享限速策略下多条单端口 TCP 隧道竞争同一对令牌桶。
- `e2e_tcp_single.py --scenario rate_limit_reload`：在线策略更新后，新速率立即进入实际 TCP 数据面。
- `e2e_tcp_range.py`：TCP range 偏移映射，并同轮确认 TCP single 不回退。
- `e2e_tcp_range.py --scenario hot_reload`：range tunnel 在线热重载后按新偏移规则继续生效。
- `e2e_udp_single.py --scenario happy_path`：UDP 单端口最小正向链路。
- `e2e_udp_single.py --scenario idle_cleanup`：`frps` 侧空闲约 `30s` 后清理 UDP 会话，并向 `frpc` 下发 `udp.close`。
- `e2e_udp_range.py`：UDP range 偏移映射，并同轮确认 UDP single 不回退。
- `e2e_management_webui.py`：管理密钥初始化、challenge 登录、会话恢复、`auth.json` 删除重置、最小管理 CRUD 和 WebUI 子路径别名。

## 4. 扩展回归入口

以下命令不是每次最小步骤都必须执行，但在对应改动面上应作为补充回归入口：

```powershell
python test/e2e_tcp_single.py --scenario bad_token
python test/e2e_tcp_single.py --scenario disabled_group
python test/e2e_tcp_single.py --scenario disabled_tunnel
python test/e2e_tcp_single.py --scenario local_unavailable
python test/e2e_tcp_perf.py
python test/e2e_tcp_perf.py --stability-concurrency 128 --stability-duration 30
python test/e2e_tcp_perf.py --transfer-concurrency 8 --transfer-bytes-per-connection 67108864
python test/e2e_tcp_concurrency.py --concurrency 512
python test/e2e_transport_perf.py
python test/e2e_tcp_perf_matrix.py
```

当前规则固定如下：

- TCP 单端口负向场景只在改动登录、`proxy_group` 启停、隧道启停或本地目标失败路径时重点补跑。
- `e2e_tcp_perf.py` 属于 TCP 数据面性能回归基线；在 work-connection、`stream.data` / `stream.close` 中继或限速执行路径改动时应补跑。
- `e2e_tcp_concurrency.py` 用于确认并发流不再按流增加 work connection；当前基线是并发流任意增长时 work 连接数保持在池大小。
- `e2e_transport_perf.py` 和 `e2e_tcp_perf_matrix.py` 用于传输层直连 / 代理对比和发送模式矩阵；改动 mux、流控或零拷贝路径时补跑。

## 5. 当前建议执行顺序

1. 先按改动面跑对应 Go 定向测试。
2. 控制面改动必须补跑 `go test -tags testhooks ./internal/control/...`。
3. 当前子步骤结束后，跑受影响模块的 `go test ./...`；发布前再跑 `go test -tags testhooks ./...`。
4. WebUI 改动跑 `npx vue-tsc -b` 与 `npm run build`。
5. 准备归档或关闭当前轮时，跑一遍核心 Python e2e 矩阵。
6. 涉及并发、恢复、资源或平台稳定性风险时，再跑 `go run ./cmd/stabilitymatrix -profile all`。
7. CI 是上述矩阵的兜底：push 后在 Actions 中确认 `Go`、`WebUI`、`E2E` 三个 job 全绿。
