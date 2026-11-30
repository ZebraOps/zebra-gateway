# 配置参考（本仓库）

来源：`config/configs.yaml` 或环境变量（前缀 `ZEBRA_GW_APP_`）。改完需重启。

| 变量 | 默认 | 说明 |
|---|---|---|
| `ZEBRA_GW_APP_PORT` | 4121 | 监听端口 |
| `ZEBRA_GW_APP_JWTSECRET` | — | 必须与 RBAC `SECRET_KEY` 一致 |
| `ZEBRA_GW_APP_RBACURL` | — | ZebraRBAC 地址 |
| `ZEBRA_GW_APP_DATABASEURL` | — | PostgreSQL（`zebra_gateway`） |
| `ZEBRA_GW_APP_CACHETTL` | 300 | 权限缓存秒数，0 禁用 |
| `ZEBRA_GW_APP_ROUTERELOADINTERVAL` | 30s | 路由热更新间隔 |
| `ZEBRA_ACCESS_LOG_KEEP_DAYS` | 30 | 访问日志留存天数 |
| `ZEBRA_ACCESS_LOG_BUFFER` / `BATCH` | 4096 / 200 | 异步日志队列 / 批大小 |

> CORS 白名单在 `main.go` 硬编码，换前端端口需改代码。
