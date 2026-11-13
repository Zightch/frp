# frps 文档索引

`docs/frps/` 按“设计 / 功能 / 技术 / 开发”拆分。

## 目录职责

- `design/`
  - 设计边界、实现约束、测试基建设计和演进说明。
- `features/`
  - 当前已经进入代码和测试链路的行为说明。
- `technical/`
  - 当前代码结构、数据模型、接口和控制面实现边界。
- `development/`
  - 本地运行、WebUI 开发、测试调试与稳定性入口。

## 推荐阅读顺序

1. [功能总览](./features/overview.md)
2. [管理面与 WebUI](./features/management-surface.md)
3. [`proxy_group` 与隧道管理](./features/group-and-tunnel-management.md)
4. [控制面与数据面](./features/control-and-data-plane.md)
5. [证书资产](./features/certificate-assets.md)
6. [架构与模块](./technical/architecture.md)
7. [数据模型](./technical/data-model.md)
8. [控制面技术设计](./technical/control-plane.md)
9. [开发入口](./development/getting-started.md)

## 完整索引

### 设计

- [设计文档索引](./design/README.md)
- [证书绑定设计：全局入口证书](./design/certificate-binding.md)
- [限速策略设计](./design/rate-policy.md)
- [可测试基建设计](./design/testing-infrastructure.md)
- [测试覆盖与准入门槛](./design/testing-coverage.md)

### 功能

- [功能总览](./features/overview.md)
- [管理面与 WebUI](./features/management-surface.md)
- [`proxy_group` 与隧道管理](./features/group-and-tunnel-management.md)
- [控制面与数据面](./features/control-and-data-plane.md)
- [证书资产](./features/certificate-assets.md)

### 技术

- [架构与模块](./technical/architecture.md)
- [数据模型](./technical/data-model.md)
- [控制面技术设计](./technical/control-plane.md)
- [管理 API](./technical/management-api.md)
- [证书资产技术设计](./technical/certificate-assets.md)

### 开发

- [开发入口](./development/getting-started.md)
- [WebUI 开发](./development/webui.md)
- [测试与调试](./development/testing-debugging.md)
- [稳定性补充层](./development/testing-stability.md)

根目录不再保留旧版平铺文档；请直接从本索引进入。
