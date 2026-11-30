# 数据模型（本仓库）

所属库：`zebra_gateway`。迁移方式：GORM AutoMigrate（启动自动建表/加列，无版本化回滚）。

## 表

| 表 | 说明 |
|---|---|
| `service_routes` | 动态路由：prefix / target / rewrite / enabled（热更新源） |
| `whitelist_routes` | 免鉴权白名单：method + path |
| `gateway_access_log` | 请求级访问日志（读 30 天 / 写 180 天，分级留存） |

## 要点

- 首次启动表为空时从 `configs.yaml` 的 `services`/`whitelist` 导入；之后以 DB 为准。
- 访问日志异步批量写，请求体按 key 脱敏并截断。


> 平台级数据模型汇总见 `zebra-ops/docs/data-model.md`。
