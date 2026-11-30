# 错误码（本仓库）

通用约定（HTTP 语义、信封结构、CORS 空 body 403 等）见 `zebra-ops/docs/errors.md`。以下为本仓库特有：


| 场景 | 返回 | 说明 |
|---|---|---|
| 无 token / token 非法 | 401 | 缺认证头或验签失败 |
| 功能点未登记 / 无权限 | 403 | 按 method+uri 判定 |
| **CORS 端口不在白名单** | 403（空 body） | 浏览器非 GET 带 Origin；把端口加入 `main.go` 白名单 |
| 路由未配置 | 404 | 检查 `service_routes` |
| 上游不可达 / 超时 | 502 / 504 | 检查 target 与网络 |
| `/admin/*` 管理接口 | 401/403 | 需 JWT + 管理权限 |

详见 README「错误码」表。

> 平台统一错误约定：`zebra-ops/docs/errors.md`。
