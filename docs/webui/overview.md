# frps WebUI 当前基线

更新时间：2026-11-20

本文档描述当前 WebUI 的实现状态。

## 1. 技术基线

- WebUI 作为 `frps/webui/` 下的独立前端目录维护。
- 开发和构建环境固定为 `Node.js + npm`。
- 前端框架固定为 `Vue 3`。
- UI 组件库固定为 `Element Plus`。
- 构建产物输出到 `frps/webui/dist/`，由 `frps` 按 `webui.dist_dir` 托管。
- 服务端会在运行时注入 WebUI 基址；默认挂在 `/`，配置 `webui.path_prefix` 后可整体挂到子路径。

## 2. 当前路由

下面这些路由都相对 WebUI 基址生效；默认基址是 `/`，如果配置 `webui.path_prefix=/frps`，则整体变为 `/frps/...`。

| 路由 | 组件 | 说明 |
|------|------|------|
| `/` | - | 重定向到 `GroupConfig` |
| `/init` | `InitView.vue` | 初始化管理密钥；已经初始化则跳转 `/login` |
| `/login` | `LoginView.vue` | challenge 登录；已登录则跳转 `GroupConfig` |
| `/proxy-groups` | `GroupConfigView.vue` | 主管理页；UI 名称为“分组配置” |
| `/rate-policies` | `RatePolicyView.vue` | 限速策略管理页 |
| `/certificate-assets` | `CertificateAssetsView.vue` | 证书资产管理页 |
| `/settings/entry-certificates` | `settings/EntryCertificates.vue` | 入口证书绑定 |
| `/settings/timeouts` | `settings/Timeouts.vue` | 超时设置 |
| `/diagnostics` | `DiagnosticsView.vue` | 运行诊断页 |

补充约定：

- 当前路由名是 `GroupConfig`。
- 认证页使用 `BlankLayout`，主管理页使用 `MainLayout`。
- UI 文案为“分组配置”，路径保持 `/proxy-groups`。

## 3. 页面索引

| 页面 | 路由 | 文档 |
|------|------|------|
| 初始化 | `/init` | 设置管理密钥；已初始化跳转登录 |
| 登录 | `/login` | challenge 登录；已登录跳转分组配置，流程见 §4 |
| 分组配置 | `/proxy-groups` | [proxy-groups.md](./proxy-groups.md) |
| 限速策略 | `/rate-policies` | [rate-policy.md](./rate-policy.md) |
| 证书资产 | `/certificate-assets` | [certificate-assets.md](./certificate-assets.md) |
| 运行诊断 | `/diagnostics` | [diagnostics.md](./diagnostics.md) |
| 系统设置 | `/settings` | 入口证书与超时设置，见 [settings.md](./settings.md) |

页面细节写在各页面文档中，本索引只保留入口和路由。

## 4. 认证会话

- 认证页和主管理页都会先检查 `/auth/state`。
- 未初始化跳转 `/init`；未认证跳转 `/login`；已登录访问认证页时跳转 `GroupConfig`。
- 路由跳转使用 `router.replace`，避免回退到认证页。
- 初始化管理密钥：前端先在浏览器内计算 `SHA-256`，再调用 `/auth/init`。
- challenge 登录：前端先获取 challenge，再以 `sha256(key_hash + salt)` 生成 proof 登录。
- 管理密钥认证通过后，服务端在签发管理会话前检查当前是否已有在线管理员。
- 如果当前已有管理员在线，登录页进入拒绝等待态，显示 `当前已有管理员在线` 的 warning 结果，并提供 `返回` 和 `顶掉并登录` 两个按钮。
- `返回` 清空等待态，回到登录表单。
- `顶掉并登录` 提交本次登录得到的 `pending_login_ticket` 与 `observed_generation`。
- 如果目标占用者已经下线或已经变成别人，页面提示“页面已失效，请重新登录”，并回到登录表单。
- 等待页不实时感知目标占用者下线，不会自动禁用顶掉按钮，也不会自动登录。
- 拒绝结果不形成排队，不保留等待资格；当前管理员下线后，管理位回到空闲，旧等待页必须重新登录。
- 当前阶段按“单管理员浏览器会话”设计，不为多浏览器并发编辑提供协同机制。

## 5. 当前界面结构

- 认证页使用 `BlankLayout`，全屏居中卡片展示。
- 主管理区使用顶部栏 + 侧边栏 + 主内容区布局。
- 当前侧边栏有五个一级入口：“分组配置”、“限速策略”、“证书资产”、“运行诊断”和“系统设置”。
- “分组配置”页由三块组成：
  - 页面标题和刷新按钮
  - 当前选中分组的操作栏
  - 左侧分组列表与右侧隧道列表的双栏内容区
- “限速策略”页由三块组成：
  - 页面标题和刷新按钮
  - 当前选中策略的操作栏
  - 左侧策略列表（带模式筛选）与右侧绑定隧道列表的双栏内容区
- “证书资产”页由三块组成：
  - 页面标题和刷新按钮
  - 筛选栏（资产类型、来源筛选）
  - 资产列表表格
- “系统设置”页由标题、tabs 和子路由内容区组成，tabs 为入口证书和超时设置。
- 列表页都做了纵向撑满适配，底边会跟随浏览器可视高度变化。
- 移动端使用独立的单列展示层：主管理壳层保留抽屉导航，各业务页使用卡片 / 列表和底部抽屉；业务 API、权限和校验规则与桌面端共享。
- 移动端主内容区取消桌面最小宽度，使用可滚动的 `100dvh` 内容区和底部抽屉弹层，避免业务表格在手机端横向滚动。

## 6. 当前边界

- 不改认证算法、Cookie 会话模型、数据库 schema 和控制协议。
- 认证会话的占用判断和顶掉行为见 §4。
- 限速策略页面细节和边界见 [rate-policy.md](./rate-policy.md)。
- 证书资产页面细节见 [certificate-assets.md](./certificate-assets.md)。
- 运行诊断页承载运行时控制（断开连接、抓包），页面细节见 [diagnostics.md](./diagnostics.md)。
- 系统设置页承载入口证书绑定和超时设置，页面细节见 [settings.md](./settings.md)。
- 不单独拆出 `/tunnels` 页面；隧道管理继续放在“分组配置”页内。

## 7. 代码组织

- 当前目录保持最小结构：`src/main.ts`、`src/router`、`src/api`、`src/runtime`、`src/layouts`、`src/views`；移动展示按 `group-config/`、`rate-policy/`、`certificate-assets/`、`diagnostics/` 放在对应业务目录。
- 业务状态集中在页面组件内，子组件只接收数据并上报事件，未引入额外状态管理层或移动端 API 分支。
- API 命名按后端契约保留 `proxyGroupsApi`、`ProxyGroup` 等名称。

## 8. 开发命令

- Node.js 环境建议使用 `20+`，npm 建议使用 `10+`。
- Windows PowerShell 下前端命令优先使用 `npm.cmd`。

```powershell
cd frps/webui
npm.cmd install
npm.cmd run dev
npm.cmd run build
```
