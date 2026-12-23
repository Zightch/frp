# frps 开发入口

统一开发原则见 [../../development-principles.md](../../development-principles.md)。

## 环境要求

- Go `1.23+`
- Node.js `20+`
- npm `10+`
- SQLite 3 或 MySQL 8

Windows PowerShell 如果受执行策略影响，前端命令优先用 `npm.cmd`。

## 本地运行

```powershell
cd frps
go build -o ./frps.exe ./cmd/frps
.\frps.exe
```

`frps` 不接收启动参数，固定读取：

```text
frps/data/config.json
```

## 当前默认配置

```json
{
  "control_listen_addr": "0.0.0.0:7000",
  "management_listen_addr": "127.0.0.1:7080",
  "database": {
    "type": "sqlite",
    "path": "./frps.db"
  },
  "webui": {
    "dist_dir": "../webui/dist",
    "path_prefix": ""
  },
  "capture": {
    "dir": "./capture"
  },
  "log": {
    "level": "info",
    "format": "text"
  }
}
```

相对路径按 `config.json` 所在目录解析。

`capture.dir` 是抓包文件目录，默认 `./capture`。抓包文件按 `.pcap.gz` 保存，文件名包含记录 id、分组、隧道和时间。

运行时超时不在此文件中配置：它们保存在数据库的 `timeout_settings` 表，由 WebUI「系统设置 → 超时设置」维护并即时生效。

## MySQL

手工运行时将下方占位符替换为运行库的连接信息。Go 测试会删表，使用[联调环境中的专用测试库](../../joint-debugging-environment.md#2-本机-mysql)，测试命令见[MySQL 回归](../../regression-entry.md#mysql)。

```json
{
  "database": {
    "type": "mysql",
    "dsn": "<运行账号>:<口令>@tcp(127.0.0.1:3306)/<运行库>"
  }
}
```

## 常用命令

```powershell
cd frps
go test ./...
go build -o NUL ./cmd/frps
```

```powershell
curl http://127.0.0.1:7080/healthz
curl http://127.0.0.1:7080/api/v1/auth/state
```

## 提交前检查

- 改了 `frps` 后端：`go test ./...`
- 改了控制面或数据面：补跑相关 Python e2e
- 改了管理认证、管理 API 或 WebUI：补跑 `python test/e2e_management_webui.py`
- 改了前端：补跑 `npm.cmd run build`
- 文档要与真实实现同步

更多开发说明见：

- [WebUI 开发](./webui.md)
- [测试与调试](./testing-debugging.md)
