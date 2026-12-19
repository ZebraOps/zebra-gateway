# ZebraGateway

[English](./README.en.md) | 中文

🌐 基于 Go / Gin 实现的轻量级 API 网关，对接 ZebraRBAC 权限系统，在网关层完成 JWT 认证与细粒度权限校验，将合法请求反向代理到后端各微服务。支持通过 PostgreSQL **动态管理路由与白名单**，无需重启即可热更新，并提供管理 REST API 和 CLI 工具。

![Go](https://img.shields.io/badge/Go-1.24-00ADD8?logo=go&logoColor=white)
![Gin](https://img.shields.io/badge/Gin-1.11-00ADD8?logo=gin&logoColor=white)
![PostgreSQL](https://img.shields.io/badge/PostgreSQL-16-4169E1?logo=postgresql&logoColor=white)
![JWT](https://img.shields.io/badge/JWT-HS256-000000?logo=jsonwebtokens&logoColor=white)
![Swagger](https://img.shields.io/badge/Swagger-OpenAPI-85EA2D?logo=swagger&logoColor=black)
![License](https://img.shields.io/badge/License-Apache%202.0-blue)

---

<!-- zebra-platform-map: 各仓库同一份，改一处要跟着改其余 10 个 -->
> **ZebraOps 平台仓库导航（11 个公开仓，Apache-2.0）。** 官网 <https://zops.org.cn> · 系统文档 <https://zops.org.cn/docs> · 一条命令起全套演示见 [zebraops](https://github.com/ZebraOps/zebraops)（源仓 [ZebraDemo](https://github.com/ZebraOps/zebra-demo)）

| 仓库 / 服务 | 职责 | 端口 |
| --- | --- | --- |
| [**ZebraGateway**](https://github.com/ZebraOps/zebra-gateway) | 唯一入口：JWT 认证、动态路由、白名单、访问日志 | 4121 |
| [ZebraRBAC](https://github.com/ZebraOps/zebra-rbac) | 用户 / 部门 / 角色 / 权限点 / 菜单树 | 4122 |
| [ZebraCICD](https://github.com/ZebraOps/zebra-cicd) | 应用、构建、发布、K8s 集群与主机 | 4123 |
| [ZebraRAG](https://github.com/ZebraOps/zebra-rag) | 知识库、切片、检索、评测 | 4124 |
| [ZebraAgent](https://github.com/ZebraOps/zebra-agent) | 智能体控制面、MCP 工具面、小马助手 | 4125 / 4126 |
| [ZebraAlert](https://github.com/ZebraOps/zebra-alert) | 告警接入、归一、降噪、值班、事件 | 4127 |
| [ZebraJob](https://github.com/ZebraOps/zebra-job) | 调度内核、多步编排、审批、重试 | 4128 |
| [ZebraAdmin](https://github.com/ZebraOps/zebra-admin) | 管理控制台（React，唯一前端） | 4120 |
| [ZebraWeb](https://github.com/ZebraOps/zebra-web) | 对外官网与系统文档（静态多页，双语） | — |
| [ZebraDemo](https://github.com/ZebraOps/zebra-demo) | 一键演示栈源仓（13 容器编排、种子、验收） | 8080 (demo) |
| [zebraops](https://github.com/ZebraOps/zebraops) | 项目门面、架构与运维总文档、同步演示栈 | — |

## ✨ 核心特性

- 🔐 **JWT 认证 + RBAC 权限校验** — 网关层统一鉴权，上游服务无需关心认证逻辑
- 🚀 **动态路由热更新** — PostgreSQL 持久化配置，30s 自动同步或 API 实时触发，无需重启
- ⚡ **权限缓存** — 内存缓存用户权限（可配置 TTL），减少 RBAC 服务调用压力
- 🎯 **路径前缀按分段边界匹配** — `/rbac` 只吃 `/rbac` 和 `/rbac/...`，不再吃掉 `/rbacx/users`
- 🧭 **最长前缀优先** — 启动/热加载时按前缀长度排序，`/agent/api` 不会被 `/agent` 抢先匹配
- 📋 **白名单机制** — 静态（YAML）+ 动态（DB）双层白名单，灵活配置免鉴权路径
- 🔄 **反向代理** — 基于 Go 标准库 `httputil.ReverseProxy`，支持路径重写
- 📊 **结构化日志** — Zap + Lumberjack，JSON 格式日志自动轮转
- 📚 **Swagger 文档** — 自动生成 OpenAPI 文档，内置 Swagger UI
- 🛠️ **CLI 工具** — Cobra 驱动的命令行管理工具，支持路由和白名单 CRUD
- 🔗 **多实例一致性** — 定时同步 + 写操作触发，确保多网关实例配置一致

---

## ⚙️ 技术栈

| 类别         | 技术 / 版本                                                                                                          |
| ------------ | -------------------------------------------------------------------------------------------------------------------- |
| **语言**     | Go 1.24                                                                                                              |
| **Web 框架** | [Gin](https://github.com/gin-gonic/gin) v1.11                                                                        |
| **跨域**     | [gin-contrib/cors](https://github.com/gin-contrib/cors) v1.7.6                                                       |
| **JWT 验证** | [golang-jwt/jwt](https://github.com/golang-jwt/jwt) v5.2.1，算法 HS256                                               |
| **权限缓存** | [patrickmn/go-cache](https://github.com/patrickmn/go-cache) v2.1（内存 TTL 缓存）                                    |
| **配置管理** | [Viper](https://github.com/spf13/viper) v1.21（YAML + 环境变量覆盖）                                                 |
| **日志**     | [Zap](https://github.com/uber-go/zap) v1.27 + [Lumberjack](https://github.com/natefinch/lumberjack) v2.2（日志轮转） |
| **反向代理** | Go 标准库 `net/http/httputil.ReverseProxy`                                                                           |
| **动态路由** | [GORM](https://gorm.io) v1.25 + [gorm/driver/postgres](https://github.com/go-gorm/postgres) v1.5（PostgreSQL 16）    |
| **CLI 工具** | [cobra](https://github.com/spf13/cobra) v1.9                                                                         |
| **API 文档** | [swaggo/swag](https://github.com/swaggo/swag) v1.16.6 + [gin-swagger](https://github.com/swaggo/gin-swagger) v1.6.1  |
| **权限服务** | ZebraRBAC（FastAPI，`GET /api/authorization`）                                                                       |

---

## 📐 架构模型

```
                          ┌──────────────────────────────────────┐
  Client                  │            ZebraGateway               │
  ─────                   │               :4121                   │
  Browser / App  ─HTTP──► │                                       │
                          │  ┌─────────────────────────────────┐  │
                          │  │       RequestLogger MW          │  │  记录请求日志
                          │  └──────────────┬──────────────────┘  │
                          │                 ▼                      │
                          │  ┌─────────────────────────────────┐  │
                          │  │           Auth MW               │  │
                          │  │  1. 静态白名单检查（YAML）      │  │
                          │  │  2. 动态白名单检查（DB）        │  │
                          │  │  3. 提取 Bearer Token           │  │
                          │  │  4. 本地 JWT HS256 验证         │  │◄──► ZebraRBAC :4122
                          │  │  5. 查权限缓存(TTL 5m)          │  │    GET /api/authorization
                          │  │  6. 未命中→调用RBAC             │  │
                          │  │  7. 权限列表匹配                │  │
                          │  │  8. 注入 X-User-Id 头           │  │
                          │  └──────────────┬──────────────────┘  │
                          │                 ▼                      │
                          │  ┌─────────────────────────────────┐  │
                          │  │       router.Manager            │  │
                          │  │  最长前缀匹配 + 路径重写 + 转发  │  │◄──► PostgreSQL
                          │  │  （热更新，30s 自动同步 DB）     │  │    路由配置持久化
                          │  └──────────────┬──────────────────┘  │
                          └─────────────────┼──────────────────────┘
                                            │
                       ┌────────────────────┼───────────────────────┐
                       ▼                                             ▼
                ZebraRBAC :4122                         其他后端服务
               /rbac/* → /api/*                      /<service>/* → /*
```

### 鉴权中间件详细流程

**关键更新**：从 v1.1.0 开始，权限检查使用**原始请求路径**（`c.Request.URL.Path`）而非网关内部重写后的路径，确保与数据库中存储的功能权限 URI 精确匹配。支持以下三种匹配模式：

1. **精确匹配** — `/rbac/users` 只匹配该路径
2. **前缀通配** — `/rbac/users/*` 匹配 `/rbac/users/123` 等所有子路径
3. **参数化路径** — `/rbac/roles/{role_id}` 匹配 `/rbac/roles/123`、`/rbac/roles/admin` 等

```
请求到达网关
    │
    ├─[1] 删除客户端伪造的 X-User-Id / X-User-Name 请求头（防注入）
    │
    ├─[2] 路径在静态白名单（YAML）？ ──── YES ──► 直接放行
    │
    ├─[3] 路径在动态白名单（DB）？   ──── YES ──► 直接放行
    │         NO
    ▼
  提取 Authorization: Bearer <token>
    │  无 token ──► 401 缺少认证头
    ▼
  本地 HS256 验证 JWT 签名，取 sub 字段 = userID
    │  签名非法/过期 ──► 401 无效 Token
    ▼
  查内存缓存 cache[userID]
    ├── 命中 ──► 使用缓存的权限数据
    └── 未命中 ──► 调用 ZebraRBAC GET /api/authorization（携带原始 token）
                        │  失败 ──► 401 权限获取失败
                        └─ 成功 ──► 写入缓存（TTL 由配置决定）
    │
    ├─ permissions.all == true（超级管理员）────────────────────► 放行
    │
    └─ 检查 request.path ∈ permissions.functions 列表
           ├── 支持精确匹配："/publish/tasks"
           ├── 支持前缀通配："/publish/tasks/*"
           └── 支持参数化路径："/rbac/roles/{role_id}" 匹配 "/rbac/roles/123"
               │
               ├── 匹配 ──► 放行，注入 X-User-Id / X-User-Name 请求头
               └── 不匹配 ──► 403 权限不足
```

---

## 📁 目录结构

```
ZebraGateway/
├── main.go                          # 入口：初始化配置、DB、路由管理器
├── go.mod
├── cmd/
│   └── cli/
│       └── main.go                  # zebra-gw CLI 工具（Cobra）
├── config/
│   ├── config.go                    # Viper 配置加载结构体
│   └── configs.yaml                 # 默认配置（支持环境变量覆盖）
├── docs/                            # swag 自动生成（swagger.json / swagger.yaml / docs.go）
├── internal/
│   ├── api/
│   │   └── api.go                   # 具名 handler（供 swag 生成文档）
│   ├── handler/
│   │   └── route.go                 # 管理 API：路由 & 白名单 CRUD
│   ├── middleware/
│   │   ├── auth.go                  # JWT 解析 + RBAC 权限校验中间件（核心）
│   │   ├── proxy.go                 # httputil.ReverseProxy 反向代理（静态路由备用）
│   │   └── requestLogger.go         # Zap 结构化请求日志中间件
│   ├── model/
│   │   └── route.go                 # GORM 模型：ServiceRoute、WhitelistRoute
│   ├── rbac/
│   │   └── client.go                # RBAC HTTP 客户端，调用 /api/authorization
│   ├── router/
│   │   └── manager.go               # 动态路由管理器（热更新、最长前缀匹配）
│   ├── store/
│   │   └── store.go                 # PostgreSQL 连接 + AutoMigrate
│   └── types/
│       └── types.go                 # 公共类型：Response、RBACAuthData、ContextKey
├── pkg/
│   ├── cache/
│   │   └── cache.go                 # go-cache 权限缓存封装（TTL 可配置）
│   └── log/
│       └── logger.go                # Zap + Lumberjack 日志初始化
└── logs/
    └── app.log                      # 运行时日志（自动创建）
```

---

## 🧭 在 ZebraOps 中的位置

网关是平台的**唯一入口**，也是**唯一做授权的地方**。它做三件事：验 JWT → 拿 `method + uri` 找 RBAC 判权限 → 反代到后端服务。

```
浏览器 ──▶ Gateway :4121 ──┬── /rbac/*      ──▶ ZebraRBAC   :4122
                          ├── /cicd/*      ──▶ ZebraCICD   :4123
                          ├── /rag/*       ──▶ ZebraRAG    :4124
                          ├── /agent/api/* ──▶ ZebraAgent  :4125
                          ├── /assistant/* ──▶ 小马        :4126
                          ├── /alert/*     ──▶ ZebraAlert  :4127
                          └── /job/*       ──▶ ZebraJob    :4128
```

- 路由表与白名单存 PostgreSQL，**热更新不重启**（`RouteReloadInterval`，默认 30s）。
- 上游请求头会注入用户身份，后端服务据此做二次判断（不是替代鉴权）。
- `{id}` 模板匹配：`GET /cicd/api/k8s/clusters/1/pods` 命中权限点 `GET /cicd/api/k8s/clusters/{id}/pods`。

**AI 层的接入方式**：小马的每一次工具调用都要过网关。授权用 **on-behalf-of JWT**——用「发起人」的权限求交集，不是用一个超管账号跑所有事。这样小马永远不会比操作它的人权限更大。

---

## 🔧 配置说明

配置文件路径：`config/configs.yaml`，所有字段均可通过环境变量 `ZEBRA_GW_APP_<字段名>` 覆盖（Viper 自动绑定）。

```yaml
app:
  Port: "4121" # 网关监听端口
  JWTSecret: "..." # 与 ZebraRBAC SECRET_KEY 保持一致
  RbacURL: "http://..." # ZebraRBAC 服务地址
  CacheTTL: 300 # 权限缓存有效期（秒），设为 0 禁用缓存
  DatabaseURL:
    "postgres://user:pass@host:5432/zebra_gateway?sslmode=disable"
    # PostgreSQL DSN，用于动态路由持久化
  RouteReloadInterval: "30s" # 路由自动热更新间隔（支持 s/m/h）

# 初始静态路由（仅首次启动时导入 DB，之后以 DB 为准）
services:
  - prefix: "/rbac"
    target: "http://..."
    rewrite: "/api"

# 初始静态白名单（仅首次启动时导入 DB，之后以 DB 为准）
whitelist:
  - method: "POST"
    path: "/rbac/login/access-token"
  - method: "GET"
    path: "/swagger/*"
```

> **首次启动自动初始化**：若数据库中路由表为空，网关会将 `services` 和 `whitelist` 中的条目自动导入数据库，后续修改请使用管理 API 或 CLI 工具。

### 路径转发规则

| 客户端请求路径                  | 转发到                                    | 说明                        |
| ------------------------------- | ----------------------------------------- | --------------------------- |
| `POST /rbac/login/access-token` | `http://rbac:4122/api/login/access-token` | 白名单，直接透传            |
| `GET /rbac/users`               | `http://rbac:4122/api/users`              | strip `/rbac` → 拼接 `/api` |

路由采用**最长前缀优先**匹配策略，更精确的前缀优先生效。

---

## 🔄 动态路由管理

路由和白名单数据持久化在 PostgreSQL 中，支持三种管理方式：

### 方式一：REST 管理 API

所有管理接口以 `/admin` 为前缀，需要 JWT 鉴权。

#### 服务路由

| 方法     | 路径                        | 说明                   |
| -------- | --------------------------- | ---------------------- |
| `GET`    | `/admin/routes`             | 列出所有路由           |
| `POST`   | `/admin/routes`             | 新增路由               |
| `PUT`    | `/admin/routes/:id`         | 更新路由               |
| `DELETE` | `/admin/routes/:id`         | 删除路由               |
| `POST`   | `/admin/routes/:id/enable`  | 启用路由               |
| `POST`   | `/admin/routes/:id/disable` | 禁用路由               |
| `POST`   | `/admin/routes/reload`      | 手动触发内存快照热更新 |

新增路由请求体示例：

```json
{
  "prefix": "/api-v2",
  "target": "http://192.168.1.100:9000",
  "rewrite": "",
  "description": "v2 服务",
  "enabled": true
}
```

#### 白名单

| 方法     | 路径                    | 说明           |
| -------- | ----------------------- | -------------- |
| `GET`    | `/admin/whitelists`     | 列出所有白名单 |
| `POST`   | `/admin/whitelists`     | 新增白名单条目 |
| `DELETE` | `/admin/whitelists/:id` | 删除白名单条目 |

新增白名单请求体示例：

```json
{
  "method": "GET",
  "path": "/api-v2/public/*",
  "description": "公开接口，无需鉴权"
}
```

> 路由和白名单的任何写操作都会立即触发内存快照更新，**变更实时生效**，无需重启。

### 方式二：CLI 工具（zebra-gw）

编译 CLI：

```bash
go build -o zebra-gw.exe ./cmd/cli/
```

**路由管理：**

```bash
# 列出所有路由
zebra-gw route list

# 新增路由
zebra-gw route add -p /api-v2 -t http://192.168.1.100:9000 -r "" -d "v2 服务"

# 更新路由
zebra-gw route update 3 --target http://192.168.1.101:9000

# 启用 / 禁用路由
zebra-gw route enable 3
zebra-gw route disable 3

# 删除路由
zebra-gw route delete 3
```

**白名单管理：**

```bash
# 列出所有白名单
zebra-gw whitelist list

# 新增白名单（* 方法匹配任意 HTTP 方法）
zebra-gw whitelist add -m GET -p /api-v2/health -d "健康检查"
zebra-gw whitelist add -p "/api-v2/public/*"      # 默认 method=*

# 删除白名单
zebra-gw whitelist delete 5
```

> CLI 工具直接读取 `config/configs.yaml` 连接数据库，修改**不会**立即反映到运行中的网关实例（等待下一次 `RouteReloadInterval` 自动刷新，或调用 `POST /admin/routes/reload` 主动触发）。

### 方式三：热更新机制

- **写操作触发**：通过管理 API 增删改路由 / 白名单后，内存快照**立即**原子更新
- **定时同步**：每隔 `RouteReloadInterval`（默认 30s）从 DB 全量同步一次，保证多实例一致性
- **手动触发**：`POST /admin/routes/reload`

---

## 📤 上游请求头注入

鉴权通过后，网关会向上游服务注入以下请求头：

| 请求头        | 说明                    |
| ------------- | ----------------------- |
| `X-User-Id`   | JWT sub 字段，即用户 ID |
| `X-User-Name` | RBAC 返回的用户名       |

上游服务可直接读取这两个请求头获取调用方身份，无需再验证 JWT。

---

## 📈 可观测性（Prometheus 指标）

`GET /metrics` 在网关白名单里（只绑 127.0.0.1，由内网监控栈抓取）：

- `zebra_gateway_http_requests_total{method,route,status}` —— 网关自身路由（含鉴权失败 401/403）
- `zebra_gateway_http_request_duration_seconds{method,route}` —— Histogram
- `zebra_gateway_proxy_requests_total{method,group,status}` —— 转发类请求按**路径第一段**聚合
  （`/rbac/*`）；转发路由没有模板，用路径第一段而不是原始路径，否则基数爆炸

`route` 一律是路由模板；未匹配记 `__unmatched__`。

## 🚀 快速启动

### 前置条件

- Go 1.24+
- PostgreSQL 16 实例（用于路由配置持久化），提前创建数据库 `zebra_gateway`
- ZebraRBAC 已启动（默认 `:4122`）
- `JWTSecret` 与 ZebraRBAC `SECRET_KEY` 保持一致

### 本地开发

```bash

# 下载依赖
go mod tidy

# 修改配置（重点设置 DatabaseURL、RbacURL）
vim config/configs.yaml

# 启动网关（首次启动自动建表并导入 YAML 中的初始路由）
go run main.go
```

### 生产部署（环境变量覆盖）

```bash
export ZEBRA_GW_APP_PORT=4121
export ZEBRA_GW_APP_JWTSECRET=<生产密钥>
export ZEBRA_GW_APP_RBACURL=http://zebra-rbac:4122
export ZEBRA_GW_APP_DATABASEURL=postgres://user:pass@pg-host:5432/zebra_gateway?sslmode=disable

go build -o zebra-gateway . && ./zebra-gateway
```

---

## 📋 接口列表

### 网关自身

| 方法  | 路径         | 鉴权 | 说明                            |
| ----- | ------------ | ---- | ------------------------------- |
| `GET` | `/health`    | 无   | 网关自身健康检查                |
| `GET` | `/swagger/*` | 无   | Swagger UI 文档（含 JSON/YAML） |

### 管理 API

| 方法     | 路径                        | 鉴权 | 说明               |
| -------- | --------------------------- | ---- | ------------------ |
| `GET`    | `/admin/routes`             | JWT  | 列出所有服务路由   |
| `POST`   | `/admin/routes`             | JWT  | 新增服务路由       |
| `PUT`    | `/admin/routes/:id`         | JWT  | 更新服务路由       |
| `DELETE` | `/admin/routes/:id`         | JWT  | 删除服务路由       |
| `POST`   | `/admin/routes/:id/enable`  | JWT  | 启用服务路由       |
| `POST`   | `/admin/routes/:id/disable` | JWT  | 禁用服务路由       |
| `POST`   | `/admin/routes/reload`      | JWT  | 手动触发路由热更新 |
| `GET`    | `/admin/whitelists`         | JWT  | 列出所有白名单     |
| `POST`   | `/admin/whitelists`         | JWT  | 新增白名单条目     |
| `DELETE` | `/admin/whitelists/:id`     | JWT  | 删除白名单条目     |

### 代理路由（动态，DB 配置）

| 方法  | 路径      | 鉴权              | 说明             |
| ----- | --------- | ----------------- | ---------------- |
| `ANY` | `/rbac/*` | JWT（白名单除外） | 代理到 ZebraRBAC |

### Swagger UI 访问

启动网关后，浏览器打开：

```
http://localhost:4121/swagger/index.html
```

Swagger UI 完全开放，**无需 JWT 认证**即可查看接口文档。若需在 Swagger UI 中测试受保护接口，点击右上角 **Authorize**，输入 `Bearer <token>` 即可。

> `<token>` 通过 `POST /rbac/login/access-token` 获取。

每次修改接口注释后，在项目根目录运行以下命令重新生成文档：

```bash
swag init --parseDependency --parseInternal
```

---

## 🚨 错误码

| HTTP 状态码 | code | 说明                                           |
| ----------- | ---- | ---------------------------------------------- |
| 200         | 200  | 成功                                           |
| 400         | 400  | 请求参数错误                                   |
| 401         | 401  | 未认证（无 token / token 非法 / 权限获取失败） |
| 403         | 403  | 已认证但无权限                                 |
| 404         | 404  | 路由不存在                                     |
| 500         | 500  | 服务内部错误                                   |
| 502         | 502  | 上游服务不可用                                 |

---

## 🔗 与其他 Zebra 服务的关系

```
ZebraAdmin (React)           ← 前端管理界面，组件级权限控制
    │  HTTP
    ▼
ZebraGateway (本项目)        ← 统一入口，认证 & 动态路由 & 功能权限校验
    ├──► ZebraRBAC (Python/FastAPI)   ← 权限数据来源（用户/角色/菜单/功能/组件）
    ├──► ZebraCICD (Go)               ← CI/CD 流水线管理
    └──► 其他后端服务                  ← 业务服务

PostgreSQL                   ← 共享数据库
    ├── zebra_gateway 库             ← ZebraGateway 路由配置
    └── zebra_rbac 库                ← ZebraRBAC 权限数据
```

**三级权限模型**：

- **功能权限** — 网关层 API 接口级别鉴权（本项目实现）
- **菜单权限** — 前端页面可见性控制（ZebraRBAC 动态菜单）
- **组件权限** — 前端按钮/元素级别控制（ZebraAdmin 组件权限系统）

---

## 📄 License

[Apache-2.0](./LICENSE)，署名见 [NOTICE](./NOTICE)。

## 🧪 测试与质量现状

**Go 单元测试 88 个测试函数 / 17 个测试文件 / 10 个包**，`go test ./...` 全绿。覆盖正/负向鉴权、路由最长前缀匹配与热更新、白名单、权限缓存、访问日志异步写入等。另有三条真实链路验证：① 鉴权（200/401/403）；② 路由热更新（改库→reload 周期→生效，不重启）；③ CORS（白名单内来源通过、其他 403 空 body + `Vary: Origin`）。

## ⚠️ 已知限制

- **无熔断 / 限流 / 重试**：后端慢了就是整体慢。
- **CORS 白名单手工维护**，新域名忘了加就是浏览器侧 403（空 body，很容易误判成鉴权失败）。
- **权限缓存有窗口**：改权限后最多 `CacheTTL` 秒才生效。

---

## 🔐 凭据与配置

本仓库**不含真实凭据**：`config/configs.yaml` 中的 `DatabaseURL`、`JWTSecret` 等敏感字段已清空，由环境变量（前缀 `ZEBRA_GW_APP_`）注入。

| 变量 | 用途 |
|---|---|
| `ZEBRA_GW_APP_JWTSECRET` | JWT 签名密钥，必须与 ZebraRBAC `SECRET_KEY` 一致 |
| `ZEBRA_GW_APP_DATABASEURL` | PostgreSQL 16 连接（`zebra_gateway` 库，存路由配置与访问日志） |
| `ZEBRA_GW_APP_RBACURL` | ZebraRBAC 服务地址 |

## 🔗 相关仓库

全平台共 11 个公开仓库，以 Apache-2.0 协议托管在 GitHub [`ZebraOps`](https://github.com/ZebraOps) 组织：

| 仓库 | 角色 |
|---|---|
| [zebraops](https://github.com/ZebraOps/zebraops) | 项目门面 + 平台总文档 + 同步演示栈 |
| [zebra-demo](https://github.com/ZebraOps/zebra-demo) | 一键演示栈源仓（13 容器编排 / 种子 / 13 段验收） |
| [zebra-admin](https://github.com/ZebraOps/zebra-admin) | 前端控制台 |
| [zebra-gateway](https://github.com/ZebraOps/zebra-gateway) | 网关（鉴权 + 反代，本仓库） |
| [zebra-rbac](https://github.com/ZebraOps/zebra-rbac) | 身份与权限中心 |
| [zebra-cicd](https://github.com/ZebraOps/zebra-cicd) | 发布 / K8s 执行中枢 |
| [zebra-rag](https://github.com/ZebraOps/zebra-rag) | 知识库与检索 |
| [zebra-agent](https://github.com/ZebraOps/zebra-agent) | AI 层：MCP 工具面 + 小马助手 |
| [zebra-alert](https://github.com/ZebraOps/zebra-alert) | 告警接入与响应 |
| [zebra-job](https://github.com/ZebraOps/zebra-job) | 调度与编排 |
| [zebra-web](https://github.com/ZebraOps/zebra-web) | 对外官网与系统文档 |

## 📚 文档

- 平台架构、AI Native 设计、运维手册、路线图：`ZebraAgent/docs/`（ARCHITECTURE / AI-NATIVE / OPERATIONS / ROADMAP）
- 项目门面与一键演示栈：`../zebraops`


---

## 📌 路由示例：接入 RAG

RAG 服务暴露的是 `/api/*`，网关对外用 `/rag/*`，靠 `rewrite` 做映射：

```sql
INSERT INTO service_routes (prefix, target, rewrite, description, enabled, created_at, updated_at)
VALUES ('/rag', 'http://host.docker.internal:4124', '/api', 'RAG 知识库问答', true, now(), now());
```

效果：

```
POST /rag/query  →  http://host.docker.internal:4124/api/query
```

容器访问宿主回环用 `host.docker.internal`，不必让宿主服务绑 `0.0.0.0`。
改完 `docker restart zebra-gateway`（或在 `/route` 页面触发重载）即生效。

---

## 📊 访问日志 / 平台审计

每次请求落 `gateway_access_log` 表，用于回答「谁在什么时候调了哪个接口、结果如何」。
查询接口 `GET /admin/logs`（列表）、`/admin/logs/summary`（统计）、`/admin/logs/retention`（保留情况），
前端在 **平台管理 → 平台治理 → 全局日志**（`/governance/logs`）。

| 列 | 说明 |
|---|---|
| `ts` `user_id` `username` | 谁、什么时候（未登录请求 username 为空） |
| `method` `path` `query` | 调了什么。**path 是客户端原始路径**，不是 rewrite 之后的上游路径 |
| `status` `latency_ms` `bytes` | 结果与耗时 |
| `ip` `user_agent` | 来源 |
| `trace_id` | 网关生成并透传 `X-Request-Id`，可串后端与 AI 工具调用 |
| `hit_prefix` `upstream` | 命中了哪条路由、转发到哪台机器 |

三个刻意的取舍：

1. **不记请求体**。里面有口令、token、配置内容；要查「改了什么」请看业务方审计。
2. **异步写库**：请求路径上只做一次 channel 发送，满了就丢并计数（`dropped`），
   不让审计拖慢业务。丢日志会告警，不会静默。
3. **不记 OPTIONS / `/health` / `/swagger` / `/admin/logs` 自身**。这几类占了量的大头，
   写进去只会把真正的线索淹掉；查日志本身更不能产生日志。

保留策略与容量（启动参数，改完重启容器）：

```bash
ZEBRA_ACCESS_LOG_KEEP_DAYS=30    # 保留天数，每天清理一次，分批删（默认 30）
ZEBRA_ACCESS_LOG_BUFFER=4096     # 内存队列长度
ZEBRA_ACCESS_LOG_BATCH=200       # 单批写库行数
```

> 和 `ZebraCICD` 的 `/cicd/api/audit-logs`（操作审计）互补：那张表记**业务动作**
> （发布了什么、重启了哪个 Pod），这张表记**请求**——被权限拦下的 403 只在这里能看到。

## 🔀 下游路由（alert / job）

网关除原有 rbac / cicd / infra / agent / rag 外，新增两条：

| 前缀 | 目标 | 说明 |
|---|---|---|
| `/alert` | `http://host.docker.internal:4127` | ZebraAlert（告警接入 / 预案 / 映射） |
| `/job` | `http://host.docker.internal:4128` | ZebraJob（任务调度 / 编排 / 审批） |

两条都在 `config/configs.yaml` 的 `service_routes` 与数据库 `zebra_gateway.service_routes` 里各有一份，
改完要等热重载（约 30–40 秒）。白名单同步加了 `/alert/health`。

**CORS 白名单是硬编码的**（`main.go`：4120 / 18080 / zebra.zops.org.cn）。换了前端 dev 端口后
所有 POST 会 403 且响应体为空，GET 却正常——看起来像权限问题，其实是 Origin 不在白名单。
