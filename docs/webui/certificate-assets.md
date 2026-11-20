# 证书资产管理页面

更新时间：2026-11-20

本文档描述 `CertificateAssetsView.vue` 的当前实现。

## 1. 路由与入口

| 项目 | 值 | 说明 |
|------|-----|------|
| 路由路径 | `/certificate-assets` | 相对 WebUI 基址生效 |
| 路由名 | `CertificateAssets` | 前端路由标识 |
| 入口位置 | `MainLayout` 侧边栏 | 文案为“证书资产” |
| 视图组件 | `src/views/CertificateAssetsView.vue` | 页面主组件 |

当前页面已经接入：

- 登录态检查
- 侧边栏导航
- PC / 移动端弹层适配

## 2. 数据来源

页面从证书资产列表读取数据，列表、详情和表单直接使用服务端返回的派生字段，不自行解析 PEM。字段与返回结构见 [docs/frps/technical/management-api.md](../frps/technical/management-api.md) 的“证书资产接口”。

生成、下载、删除和资产关系的后端规则见 [docs/frps/features/certificate-assets.md](../frps/features/certificate-assets.md)。

入口证书绑定卡片在系统设置页，见 [settings.md](./settings.md)。

## 3. 页面结构

桌面展示层固定为四段：

1. 页面标题和刷新按钮
2. 筛选栏
3. 资产列表表格
4. 详情 / 导入 / 生成 / 下载等弹层

筛选栏包含：

- 资产类型：`全部类型 / 证书 / CA`
- 来源：`全部来源 / 上传 / 生成`
- 顶部操作：`导入`、`生成`

筛选为前端本地过滤，不额外请求后端。

移动端约定：

- 页面标题旁是圆形刷新按钮，筛选和导入 / 生成按钮放在筛选卡片中。
- 资产列表改为卡片，每张卡片展示名称、类型、来源、状态、颁发者、有效期、备注和操作。
- 导入、生成、编辑和下载弹层在移动端切换为底部 `el-drawer`，表单标签纵向排列。
- 详情使用 `el-drawer`，移动端从底部弹出，桌面端从右侧弹出。
- `CertificateAssetsView.vue` 持有 API、筛选和弹层状态；`certificate-assets/CertificateAssetsMobile.vue` 与 `CertificateAssetCard.vue` 只负责移动展示和事件转发。

## 4. 列表与详情

### 4.1 列表列

| 列名 | 说明 |
|------|------|
| 名称 | 资产名称 |
| 备注 | 无备注时显示 `-` |
| 类型 | `CA` / `证书` |
| 来源 | `上传` / `生成` |
| 颁发者 | 自签显示 `(自签)`；没有颁发者信息时显示 `(无)` |
| 有效期 | 页面按 `YYYY-MM-DD` 显示 |
| 状态 | `有效 / 即将过期 / 已过期 / 未生效 / 未知` |
| 操作 | `查看`、`编辑`、`删除` |

### 4.2 详情抽屉

详情按三组展示：

- 基础字段：名称、类型、来源、备注、上游 CA、创建时间、更新时间
- 证书字段：Common Name、Subject、Issuer、序列号、有效期起止、状态、SAN 域名、SAN IP、自签标记、链长度
- 私钥状态：是否存储、是否可签发

当前详情操作有三个：

- `编辑`
- `下载`
- `删除资产`

当前未实现：

- 复制证书
- 复制私钥
- 在线编辑 PEM

### 4.3 编辑资产

当前只允许编辑两个字段：

- `name`
- `remark`

不允许编辑：

- 证书 / 私钥内容
- 资产类型
- 来源
- 上游关系
- 生成参数

编辑入口当前有两处：

- 列表行操作中的 `编辑`
- 详情抽屉底部的 `编辑`

## 5. 导入

导入弹层包含两个 Tab：

- `上传文件`
- `粘贴 PEM`

### 5.1 上传文件

字段如下：

- `name`
- `remark`
- `crt` 文件
- `key` 文件，可选

当前上传行为：

- 前端直接提交 `multipart/form-data`
- 管理员不手选资产类型，资产类型由后端根据首张证书自动识别

### 5.2 粘贴 PEM

字段如下：

- `name`
- `remark`
- `crt`
- `key`，可选

当前粘贴行为：

- 前端直接提交 JSON
- 资产类型由后端自动识别

### 5.3 错误处理

页面统一用 `ElMessage.error` 直接展示后端错误文案。

## 6. 生成

生成弹层包含两个 Tab：

- `生成 CA`
- `生成证书`

### 6.1 生成 CA

当前字段：

- `name`
- `remark`
- 上游 CA
- `common_name`
- 密钥算法
- 密钥长度
- 有效期（天）

页面行为：

- 上游 CA 下拉只列出可签发的 CA。
- 上游 CA 可以留空，输入框占位文案为“留空则生成自签根 CA”。
- 名称、CN、密钥算法和有效期在提交前校验。

上游 CA 与自签根 CA 的生成语义见 [docs/frps/features/certificate-assets.md](../frps/features/certificate-assets.md) 的“当前上传与生成规则”。

### 6.2 生成证书

当前字段：

- `name`
- `remark`
- 签发 CA
- `common_name`
- 密钥算法
- 密钥长度
- SAN 域名
- SAN IP
- 有效期（天）

页面行为：

- 签发 CA 必填，下拉只列出可签发的 CA。
- `dns_names`、`ip_addresses` 在前端以逗号分隔输入，提交时拆成数组。

### 6.3 算法与长度

页面表单提供三类算法：ECDSA、RSA、Ed25519。算法切换时，长度选项随之更新；RSA 长度使用数字输入框编辑，其他算法从固定选项中选择。具体算法和长度规则见 [docs/frps/features/certificate-assets.md](../frps/features/certificate-assets.md) 的“当前生成算法”。

## 7. 下载

点击下载时，页面先调用 `download-options` 拉取当前资产允许的下载模式，再打开下载弹层。

页面行为：

- 下载模式以单选项展示，默认选中服务端标记为默认的模式。
- `chain` 模式下展示祖先选择器。
- `tree` 模式下展示带复选框的树形选择器。
- 未显式选择祖先或树节点时，不额外传选择参数。
- 点击下载后由浏览器接收文件，页面不解包 ZIP。

下载模式语义、证书链组织和 ZIP 打包规则见 [docs/frps/features/certificate-assets.md](../frps/features/certificate-assets.md) 的“当前下载语义”。

## 8. 删除

删除前，页面先调用 `delete-impact` 获取影响清单。

页面行为：

- 没有影响项时，确认框提示“确定删除‘名称’吗？此操作不可恢复。”
- 有影响项时，确认框列出受影响资产的名称和类型，并说明这些资产会一起删除。
- 有影响项时，确认后以 `cascade=true` 发起删除。
- 删除成功后提示“已删除”；如果详情抽屉正展示被删除资产，则同时关闭抽屉。
- 页面不提供单独的级联删除复选框。

影响范围的判定规则见 [docs/frps/features/certificate-assets.md](../frps/features/certificate-assets.md)。

## 9. 与其他页面的关系

证书资产页只负责管理资产本身，不承载入口证书绑定卡片。入口证书页从证书资产列表中选择候选证书，筛选和交互见 [settings.md](./settings.md)。

## 10. 当前限制

- 不支持在页面手工指定导入资产类型，统一由后端识别。
- 不支持复制证书 / 私钥内容。
- 不支持在线编辑已存在资产。
- 不支持在页面扩展证书用途，用途固定为 `webui_https`、`frpc_tls`。
- 上传资产只允许按原始结构下载。
