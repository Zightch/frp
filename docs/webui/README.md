# WebUI 文档索引

`docs/webui/` 描述 `frps/webui/` 当前的页面实现和视觉规范。

## 当前有效条目

- [当前基线](./overview.md)：技术栈、路由、页面索引、认证会话和界面结构。
- [视觉风格规范](./style-guide.md)：颜色、字体、间距和组件用法。
- [分组配置页](./proxy-groups.md)：`/proxy-groups` 页面行为。
- [证书资产管理页](./certificate-assets.md)：`/certificate-assets` 页面行为。
- [限速策略页](./rate-policy.md)：`/rate-policies` 页面行为。
- [设置页](./settings.md)：入口证书绑定和超时设置。
- [运行诊断页](./diagnostics.md)：`/diagnostics` 页面行为。
- [Element Plus 组件用法提示词](./element-plus-ui-prompt.md)：生成前端代码时的组件用法参考，不属于页面实现说明。

## 约定

- 页面文档只写当前实现，不写尚未进入后端链路的设计。
- 新页面先有后端入口和 API，再补页面文档。
- 页面路由、组件和视觉规则变化时，同步更新本索引和对应页面文档。
