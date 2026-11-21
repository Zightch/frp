# frp

`frp` 是一个围绕“服务端统一管理、客户端轻量执行”构建的正向代理平台。

它的目标不是把所有代理形态一次性塞进系统，而是先把一条最常用、最清晰、最容易验证的链路做好：在公网服务器上集中管理分组和隧道，让内网机器上的客户端连接上来，领取配置，并把外部访问稳定转发到内网服务。

## 这个项目解决什么问题

很多内网服务需要临时或长期暴露给外部访问，例如开发环境、测试环境、家庭网络服务、实验性系统、私有工具或某些跨网络调试场景。  
传统做法往往需要在每台客户端上维护配置文件，或者在服务器和客户端之间手工同步端口规则。  
一旦隧道变多、机器变多、端口需要调整，配置就容易分散、过期或互相冲突。

这个项目选择把配置中心放在服务端：

- 管理员在 `frps` 的 WebUI 中创建分组和隧道。
- `frps` 保存配置、维护运行状态。
- `frpc` 只用一个登录 `key` 连接服务端。
- 客户端上线后自动领取它所属分组的完整配置。
- 配置变更后，在线客户端可以跟随服务端热重载。

换句话说，客户端不再是一个需要长期维护复杂配置的节点，而是一个执行器；真正的管理入口、配置来源和运行态判断都收敛到服务端。

## 适合的使用场景

这个项目当前更适合下面这些场景：

- 把内网 TCP 服务映射到公网端口，例如 SSH、数据库测试实例、开发服务器或自建服务。
- 把内网 UDP 服务映射到公网端口，例如需要 UDP 入口的测试服务或局域网应用。
- 用一台公网服务器集中管理多组内网客户端。
- 通过 WebUI 创建、启停、调整隧道，而不是在客户端上手改配置。
- 希望服务端能看见分组和隧道的运行状态，并在绑定失败时给出占用端口的进程 PID 和名称。
- 希望管理面 HTTPS 和控制连接 TLS 的证书材料能由服务端统一管理。

## 项目由哪些部分组成

### frps

`frps` 是服务端，也是整个系统的管理中心。

它负责提供 WebUI 和管理 API，保存分组、隧道和证书资产，接收 `frpc` 的控制连接，并在客户端确认配置后开放公网 TCP/UDP 入口。所有重要决策都尽量放在这里完成，包括登录认证、监听失败原因、运行状态判断、隧道启停和在线热重载。

### frpc

`frpc` 是轻量客户端。

它启动时只需要知道服务端地址和一段登录 `key`。登录成功后，客户端从服务端领取配置，然后按照服务端下发的隧道规则转发本机或内网服务流量。它不提供本地管理页面，也不维护复杂本地配置。

### WebUI

WebUI 是这个项目面向管理员的主要入口。

当前 WebUI 已覆盖初始化、登录、分组管理、隧道管理、证书资产管理、入口证书绑定和基础状态展示。管理员可以通过页面完成大部分日常操作，不需要直接编辑数据库或手写客户端配置。

## 当前已经具备的能力

项目当前已经形成了可运行的最小链路：

- 服务端托管配置，客户端上线后自动领取。
- 管理密钥初始化、登录、会话恢复和认证重置。
- 分组创建、启停、编辑、删除和登录 `key` 重置。
- TCP 单端口映射和连续端口范围映射。
- UDP 单端口映射和连续端口范围映射。
- 在线分组的整组配置热重载。
- 隧道状态展示，包括禁用、异常和启用。
- Windows / Linux 端口占用进程定位。
- SQLite 和 MySQL 存储。
- WebUI 静态资源托管和子路径挂载。
- 证书资产的导入、粘贴、生成、下载、删除影响分析和绑定复用。
- 管理面 HTTPS 和控制连接 TLS 的证书绑定基础能力。
- Go 单元测试、控制面稳定性测试和 Python 端到端回归脚本。

## 一个典型工作流

1. 部署并启动 `frps`。
2. 打开 WebUI，初始化管理密钥。
3. 创建一个代理分组，获得一次性展示的客户端登录 `key`。
4. 在内网机器上启动 `frpc`，使用服务端地址和该 `key` 登录。
5. 在 WebUI 中为这个分组创建 TCP 或 UDP 隧道。
6. `frps` 将配置下发给在线 `frpc`。
7. 外部用户访问公网服务器上的端口，流量被转发到内网目标服务。

这个流程里，客户端只负责“连上来并执行”。后续端口调整、隧道启停、证书绑定和状态查看都回到服务端完成。

## 构建与打包

仓库根目录提供 `Makefile`，在 cmd、PowerShell 5/7、Git Bash 和 WSL 下用法一致：

```powershell
make init
make
make package
make all
make all package
```

可选变量：

- `PLATFORM=windows|linux`
- `ARCH=amd64|arm64|arm_hf|arm`

支持的组合固定为 `windows/amd64`、`linux/amd64`、`linux/arm64`、`linux/arm_hf`、`linux/arm`，其它组合直接报错。`linux/arm_hf` 对应 `GOARCH=arm GOARM=7`，`linux/arm` 对应 `GOARCH=arm GOARM=5`。

默认规则：

- `make` / `make build` 只构建当前平台，产物输出到 `build/frp-<PLATFORM>-<ARCH>/`
- `make all` 构建全部 5 个支持组合（`windows/amd64`、`linux/amd64`、`linux/arm64`、`linux/arm_hf`、`linux/arm`），只构建、不生成归档；WebUI 只构建一次，再复制到各目标目录
- `make all package` 构建并打包全部支持组合，每个目标生成对应归档
- `make package` 额外生成当前平台归档，Windows 为 `.zip`，其他平台为 `.tar.gz`
- 归档由 `scripts/package/main.go` 生成，不依赖构建主机的 `zip`、`tar`、`xcopy` 或 `Compress-Archive`
- 归档内只有 `frps`、`frpc` 是 `755`，目录 `755`，其他文件 `644`；Windows 解压工具通常忽略权限位
- `PLATFORM` 不传时取 `go env GOHOSTOS`
- `ARCH` 不传时取 `go env GOARCH`；`GOARCH=arm` 时按 `GOARM` 选 `arm_hf`（7）或 `arm`（非 7）
- `make clean` 只清理当前目标，`make distclean` 清空 `build/`

归档工具的测试见 `scripts/package`。

## 版本号

`frps` 和 `frpc` 的版本号由构建时注入，源码默认值是 `dev`。

`Makefile` 使用：

```make
GIT_DESCRIBE := $(shell git describe --tags --always --dirty)
APP_VERSION := $(if $(strip $(VERSION)),$(strip $(VERSION)),$(if $(strip $(GIT_DESCRIBE)),$(strip $(GIT_DESCRIBE)),dev))
GO_LDFLAGS := -X main.version=$(APP_VERSION)
```

生成规则：

- 当前提交正好在标签上：版本号就是标签名。
- 标签之后还有提交：版本号是 `标签名-提交数-g短哈希`。
- 工作区有未提交改动：追加 `-dirty`。
- 没有可用标签：使用短哈希。
- 直接 `go build` 不带 `-ldflags`：显示 `dev`。

查看当前构建版本：

```powershell
make print-target
```

`frpc` 还可以直接查看：

```powershell
.\build\frp-<PLATFORM>-<ARCH>\frpc.exe --version
```

`frps` 的版本会写入启动日志的 `version` 字段，也可以通过 `GET /api/v1/system/info` 读取。

单次构建指定版本：

```powershell
make VERSION=v1.2.3
make package VERSION=v1.2.3
```

正式发版时创建并推送标签：

```powershell
git tag -a release-2026-11-12 -m "release-2026-11-12"
git push origin release-2026-11-12
```

之后的 `make` 会自动使用标签名；标签后的新提交会带提交数和短哈希。语义化标签（例如 `v1.2.3`）同样适用。

不要在日常发版里改 `frps/cmd/frps/main.go` 和 `frpc/cmd/frpc/main.go` 的 `var version = "dev"`。这两个默认值只用于没有 `-ldflags` 的直接编译。

## 快速体验

服务端：

```powershell
make
.\build\frp-<PLATFORM>-<ARCH>\frps.exe
```

`frps` 默认读取当前工作目录下的 `data/config.json`。默认管理入口为：

```text
http://127.0.0.1:7080
```

客户端连接代理端口。代理端口由服务端 `control_listen_addr` 配置，默认是 `7000`：

```powershell
.\build\frp-<PLATFORM>-<ARCH>\frpc.exe --server <frps-host>:7000 --key <proxy-group-key>
```

如果服务端启用了全局 `frpc_tls` 入口证书，客户端必须显式添加 `--tls`：

```powershell
.\build\frp-<PLATFORM>-<ARCH>\frpc.exe --server <frps-host>:7000 --key <proxy-group-key> --tls
```

其中 `<proxy-group-key>` 来自 WebUI 创建或重置分组时的一次性展示。

排查问题时加 `--debug` 输出详细运行信息（补池阶段、退避原因、后端拨号细节等）；不加时补池失败按软错误静默重试。

更完整的本地运行、配置和测试说明请看文档入口。

## 文档入口

- [总体项目概述](docs/project-overview.md)
- [文档索引](docs/README.md)
- [frps 功能总览](docs/frps/features/overview.md)
- [frps 开发入口](docs/frps/development/getting-started.md)
- [frpc 项目概览](docs/frpc/project-overview.md)
- [仓库级回归入口](docs/regression-entry.md)

## 项目状态

当前仓库已经进入实现阶段，主线围绕服务端托管配置的正向代理平台推进。`frps` 和 `frpc` 各自作为独立 Go 模块维护，WebUI 位于 `frps/webui`。代码、测试和文档会围绕当前实现持续更新。

如果你想理解系统整体，建议先读这份 README，再进入 [docs/project-overview.md](docs/project-overview.md)。如果你要参与开发，建议继续阅读 [docs/development-principles.md](docs/development-principles.md) 和 [docs/regression-entry.md](docs/regression-entry.md)。
