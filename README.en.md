# ZebraGateway

> Part of [ZebraOps](https://github.com/ZebraOps/zebraops) — an AI-native intelligent operations platform.

[中文](./README.md) | English

🌐 A lightweight API gateway built with Go / Gin, integrating with ZebraRBAC for permission management. Performs JWT authentication and fine-grained permission validation at the gateway layer, and reverse-proxies legitimate requests to backend microservices. Supports **dynamic management of routes and whitelists** via PostgreSQL with hot-reload without restart. Provides management REST API and CLI tools.

![Go](https://img.shields.io/badge/Go-1.24-00ADD8?logo=go&logoColor=white)
![Gin](https://img.shields.io/badge/Gin-1.11-00ADD8?logo=gin&logoColor=white)
![PostgreSQL](https://img.shields.io/badge/PostgreSQL-16-4169E1?logo=postgresql&logoColor=white)
![JWT](https://img.shields.io/badge/JWT-HS256-000000?logo=jsonwebtokens&logoColor=white)
![Swagger](https://img.shields.io/badge/Swagger-OpenAPI-85EA2D?logo=swagger&logoColor=black)
![License](https://img.shields.io/badge/License-Apache%202.0-blue)

---

<!-- zebra-platform-map: identical in all 11 repos; change one, change them all -->
> **ZebraOps platform map (11 public repos, Apache-2.0).** Website <https://zops.org.cn> · Docs <https://zops.org.cn/docs> · One-command full demo: [zebraops](https://github.com/ZebraOps/zebraops) (source: [ZebraDemo](https://github.com/ZebraOps/zebra-demo))

| Repo / Service | Responsibility | Port |
| --- | --- | --- |
| [**ZebraGateway**](https://github.com/ZebraOps/zebra-gateway) | Single entry: JWT auth, dynamic routes, allowlist, access log | 4121 |
| [ZebraRBAC](https://github.com/ZebraOps/zebra-rbac) | Users, departments, roles, permission points, menu tree | 4122 |
| [ZebraCICD](https://github.com/ZebraOps/zebra-cicd) | Applications, builds, releases, K8s clusters and hosts | 4123 |
| [ZebraRAG](https://github.com/ZebraOps/zebra-rag) | Knowledge base, chunking, retrieval, evaluation | 4124 |
| [ZebraAgent](https://github.com/ZebraOps/zebra-agent) | Agent control plane, MCP tool surface, XiaoMa assistant | 4125 / 4126 |
| [ZebraAlert](https://github.com/ZebraOps/zebra-alert) | Alert ingest, normalize, noise control, on-call, incidents | 4127 |
| [ZebraJob](https://github.com/ZebraOps/zebra-job) | Scheduler kernel, multi-step orchestration, approvals, retries | 4128 |
| [ZebraAdmin](https://github.com/ZebraOps/zebra-admin) | Web console (React, the only frontend) | 4120 |
| [ZebraWeb](https://github.com/ZebraOps/zebra-web) | Public website & system docs (static multi-page, bilingual) | — |
| [ZebraDemo](https://github.com/ZebraOps/zebra-demo) | One-command demo stack source (13 containers, seed, acceptance) | 8080 (demo) |
| [zebraops](https://github.com/ZebraOps/zebraops) | Project front door, operations & governance docs, synced demo stack | — |

## ✨ Core Features

- 🔐 **JWT Auth + RBAC Permission Check** — Unified authentication at gateway layer (`method + path`), upstream services don't need to handle auth logic
- 🚀 **Dynamic Route Hot-Reload** — PostgreSQL-persisted config, auto-sync every 30s or real-time API trigger, no restart needed
- ⚡ **Permission Caching & Instant Purge** — In-memory cache for user permissions (configurable TTL) plus internal cache-purge hook (`POST /__internal/purge-auth-cache`)
- 🎯 **Segment-Boundary Prefix Matching** — `/rbac` matches `/rbac` and `/rbac/...` without accidentally matching `/rbacx/users`, plus exact, `/*` wildcard, and `{param}` permission templates
- 🧭 **Longest Prefix First** — Routes are sorted by prefix length on startup and hot-reload so `/agent/api` is never shadowed by `/agent`
- 📋 **Whitelist Mechanism** — Static (YAML) + Dynamic (DB) dual-layer whitelist, flexible auth-free path config
- 🔄 **Reverse Proxy** — Based on Go stdlib `httputil.ReverseProxy`, supports path rewrite
- 🕵️ **Platform Access Audit** — Asynchronous PostgreSQL access logging (`gateway_access_log`) with 64 KB request-body capture, automatic sensitive-key redaction, tiered read/write retention, and `.jsonl.gz` archiving
- 📊 **Structured Logging & Metrics** — Zap + Lumberjack JSON log rotation and Prometheus RED metrics (`GET /metrics`)
- 📚 **Swagger Docs** — Auto-generated OpenAPI documentation with built-in Swagger UI
- 🛠️ **CLI Tool** — Cobra-powered command-line management tool for route & whitelist CRUD
- 🔗 **Multi-instance Consistency** — Periodic sync + write-triggered updates ensure config consistency across gateway instances

---

## ⚙️ Tech Stack

| Category             | Tech / Version                                                                                                          |
| -------------------- | ----------------------------------------------------------------------------------------------------------------------- |
| **Language**         | Go 1.24                                                                                                                 |
| **Web Framework**    | [Gin](https://github.com/gin-gonic/gin) v1.11                                                                           |
| **CORS**             | [gin-contrib/cors](https://github.com/gin-contrib/cors) v1.7.6                                                          |
| **JWT Verify**       | [golang-jwt/jwt](https://github.com/golang-jwt/jwt) v5.2.1, HS256 algorithm                                             |
| **Permission Cache** | [patrickmn/go-cache](https://github.com/patrickmn/go-cache) v2.1 (in-memory TTL cache)                                  |
| **Config Mgmt**      | [Viper](https://github.com/spf13/viper) v1.21 (YAML + environment variable override)                                    |
| **Logging**          | [Zap](https://github.com/uber-go/zap) v1.27 + [Lumberjack](https://github.com/natefinch/lumberjack) v2.2 (log rotation) |
| **Reverse Proxy**    | Go standard library `net/http/httputil.ReverseProxy`                                                                    |
| **Dynamic Routes**   | [GORM](https://gorm.io) v1.25 + [gorm/driver/postgres](https://github.com/go-gorm/postgres) v1.5 (PostgreSQL 16)        |
| **CLI Tool**         | [cobra](https://github.com/spf13/cobra) v1.9                                                                            |
| **API Docs**         | [swaggo/swag](https://github.com/swaggo/swag) v1.16.6 + [gin-swagger](https://github.com/swaggo/gin-swagger) v1.6.1     |
| **Auth Service**     | ZebraRBAC (FastAPI, `GET /api/authorization`)                                                                           |

---

## 📐 Architecture Model

```
                          ┌──────────────────────────────────────┐
  Client                  │            ZebraGateway               │
  ─────                   │               :4121                   │
  Browser / App  ─HTTP──► │                                       │
                          │  ┌─────────────────────────────────┐  │
                          │  │       RequestLogger MW          │  │  Log requests
                          │  └──────────────┬──────────────────┘  │
                          │                 ▼                      │
                          │  ┌─────────────────────────────────┐  │
                          │  │           Auth MW               │  │
                          │  │  1. Static whitelist check      │  │
                          │  │  2. Dynamic whitelist check (DB)│  │
                          │  │  3. Extract Bearer Token        │  │
                          │  │  4. Local JWT HS256 verify      │  │◄──► ZebraRBAC :4122
                          │  │  5. Check permission cache      │  │    GET /api/authorization
                          │  │  6. Cache miss → call RBAC      │  │
                          │  │  7. Permission matching         │  │
                          │  │  8. Inject X-User-Id header     │  │
                          │  └──────────────┬──────────────────┘  │
                          │                 ▼                      │
                          │  ┌─────────────────────────────────┐  │
                          │  │       router.Manager            │  │
                          │  │  Longest prefix matching        │  │◄──► PostgreSQL
                          │  │  Path rewrite + proxy           │  │    Route persistence
                          │  │  (Hot reload, 30s DB sync)      │  │
                          │  └──────────────┬──────────────────┘  │
                          └─────────────────┼──────────────────────┘
                                            │
                       ┌────────────────────┼───────────────────────┐
                       ▼                                             ▼
                ZebraRBAC :4122                         Other backend services
               /rbac/* → /api/*                      /<service>/* → /*
```

### Auth Middleware Detailed Flow

**Key Update**: Starting from v1.1.0, permission check uses the **original request path** (`c.Request.URL.Path`) together with the HTTP method (`method + path`) instead of the gateway-rewritten path, ensuring precise matching with function permission URIs stored in the database. Supports three path matching modes:

1. **Exact match** — `/rbac/users` only matches that exact path
2. **Prefix wildcard** — `/rbac/users/*` matches `/rbac/users/123` and all sub-paths
3. **Parameterized paths** — `/rbac/roles/{role_id}` matches `/rbac/roles/123`, `/rbac/roles/admin`, etc.

```
Request arrives at gateway
    │
    ├─[1] Strip spoofed X-User-Id / X-User-Name / X-Allowed-Repos / X-Allowed-Collections headers
    │     Reject path traversal (.. / . / %2e / \ → 400); generate or propagate X-Request-Id
    │
    ├─[2] Path in static whitelist (YAML + /__internal/purge-auth-cache)? ── YES ──► Allow directly
    │
    ├─[3] Path in dynamic whitelist (DB)?                                 ── YES ──► Allow directly
    │         NO
    ▼
  Extract Authorization: Bearer <token>
  (Query fallback ?token=<jwt> accepted ONLY on /terminal, /download, /upload suffixes)
    │  No token ──► 401 Missing auth header
    ▼
  Local HS256 verify JWT signature, extract sub field = userID
    │  Invalid/expired signature ──► 401 Invalid Token
    ▼
  Check in-memory cache cache[userID]
    ├── Hit ──► Use cached permission data
    └── Miss ──► Call ZebraRBAC GET /api/authorization (with original token)
                        │  Failed ──► 401 Permission fetch failed
                        └─ Success ──► Write to cache (TTL configurable)
    │
    ├─ Self-service path /rbac/users/me/* (acts on caller's own sub only) ──► Allow & inject headers
    │
    ├─ permissions.all == true (super admin) ───────────────────────────────► Allow & inject headers
    │
    └─ Check (request.method + request.path) ∈ permissions.functions list
           ├── Exact match:        "GET /publish/tasks"
           ├── Prefix wildcard:    "* /publish/tasks/*"
           └── Parameterized path: "PUT /rbac/roles/{role_id}" matches "PUT /rbac/roles/123"
               │
               ├── Matched ──► Allow, inject X-User-Id / X-User-Name / X-Allowed-Repos / X-Allowed-Collections
               └── Not matched ──► 403 Permission denied
```

---

## 📁 Directory Structure

```
ZebraGateway/
├── main.go                          # Entry point: config, Nacos, DB, audit, route manager & Gin
├── start.sh                         # Startup helper script (exports Nacos defaults & runs gateway)
├── go.mod
├── cmd/
│   ├── cli/
│   │   └── main.go                  # zebra-gw CLI tool (Cobra: route & whitelist CRUD)
│   └── purge-once/
│       └── main.go                  # One-off access-log archive & retention cleanup CLI
├── config/
│   ├── config.go                    # Viper config struct (incl. CORS AllowOrigins & Nacos)
│   └── configs.yaml                 # Default config (supports ZEBRA_GW_ env var overrides)
├── docs/                            # Local docs (configuration/errors/schema.md) + swag output
├── internal/
│   ├── api/
│   │   └── api.go                   # Named handler (/health, for swag doc generation)
│   ├── audit/
│   │   ├── body.go                  # Request-body capture (64 KB cap), recursive key redaction & truncation
│   │   └── writer.go                # Async batched DB writer, tiered retention & .jsonl.gz archiving
│   ├── handler/
│   │   ├── log.go                   # Management API: access-log list / summary / retention / CSV export
│   │   └── route.go                 # Management API: route & whitelist CRUD + hot reload
│   ├── middleware/
│   │   ├── auth.go                  # JWT parse + RBAC check + identity/scope header injection (core)
│   │   ├── metrics.go               # Prometheus RED metrics middleware
│   │   ├── proxy.go                 # httputil.ReverseProxy reverse proxy (fallback)
│   │   └── requestLogger.go         # Zap structured logging + gateway_access_log audit capture
│   ├── model/
│   │   ├── access_log.go            # GORM model: AccessLog (gateway_access_log)
│   │   └── route.go                 # GORM models: ServiceRoute, WhitelistRoute
│   ├── rbac/
│   │   └── client.go                # RBAC HTTP client, calls GET /api/authorization
│   ├── router/
│   │   └── manager.go               # Dynamic route manager (hot reload, segment-boundary longest prefix)
│   ├── store/
│   │   └── store.go                 # PostgreSQL connection + AutoMigrate
│   └── types/
│       └── types.go                 # Common types: Response, RBACAuthData, ContextKey
├── pkg/
│   ├── cache/
│   │   └── cache.go                 # go-cache permission cache wrapper (configurable TTL + FlushAll)
│   ├── log/
│   │   └── logger.go                # Zap + Lumberjack logger initialization
│   └── nacos/
│       ├── client.go                # Nacos client wrapper (register/deregister/service discovery)
│       └── config.go                # Nacos config loader
└── logs/
    └── app.log                      # Runtime logs (auto-created)
```

---

## 🧭 Position in ZebraOps

The gateway is the platform's **single entry point** and **the only place where API authorization is enforced**. It performs three steps on every request: verify JWT → evaluate `method + uri` against ZebraRBAC permissions → reverse-proxy to the upstream service.

```
Browser ──▶ Gateway :4121 ──┬── /rbac/*      ──▶ ZebraRBAC   :4122
                            ├── /cicd/*      ──▶ ZebraCICD   :4123
                            ├── /rag/*       ──▶ ZebraRAG    :4124
                            ├── /agent/api/* ──▶ ZebraAgent  :4125
                            ├── /assistant/* ──▶ XiaoMa      :4126
                            ├── /alert/*     ──▶ ZebraAlert  :4127
                            └── /job/*       ──▶ ZebraJob    :4128
```

- Routes and whitelists live in PostgreSQL and **hot-reload without restart** (`RouteReloadInterval`, default `30s`).
- Upstream requests receive verified identity and resource-scope headers so backend services can filter data (complementing, not replacing, gateway authorization).
- `{id}` template matching: `GET /cicd/api/k8s/clusters/1/pods` matches permission point `GET /cicd/api/k8s/clusters/{id}/pods`.

**How the AI layer connects**: every tool call from XiaoMa goes through the gateway using an **on-behalf-of JWT** — permissions are intersected with the initiating human operator rather than running under an all-powerful superuser account, so the assistant never has more privilege than the person driving it.

---

## 🔧 Configuration

Config file path: `config/configs.yaml`. All fields can be overridden via environment variables with prefix `ZEBRA_GW_` (dots replaced by underscores, e.g. `ZEBRA_GW_APP_PORT`, `ZEBRA_GW_NACOS_SERVER_ADDR`).

```yaml
app:
  Port: "4121" # Gateway listen port (binds :4121 across all interfaces)
  JWTSecret: "..." # Must match ZebraRBAC SECRET_KEY
  RbacURL: "http://127.0.0.1:4122" # ZebraRBAC service URL
  CacheTTL: 300 # Permission cache TTL (seconds), 0 to disable
  DatabaseURL:
    "postgres://user:pass@host:5432/zebra_gateway?sslmode=disable"
    # PostgreSQL DSN for route persistence and access logs
  RouteReloadInterval: "30s" # Route auto-reload interval (supports s/m/h)
  AllowOrigins: [] # Extra CORS origins (also accepts comma-separated ZEBRA_GW_APP_ALLOWORIGINS)

# Optional: Nacos config center & service discovery
# Note: config/configs.yaml defaults server_addr to "localhost:8848"; for local runs without Nacos,
# set server_addr: "" or export ZEBRA_GW_NACOS_SERVER_ADDR="" so startup skips Nacos cleanly.
nacos:
  server_addr: ""
  namespace: ""
  username: "nacos"
  password: "nacos"
  group: "DEFAULT_GROUP"
  use_service_discovery: false

# Initial static routes (seeded into service_routes table on first startup when DB is empty)
services:
  - prefix: "/rbac"
    target: "http://127.0.0.1:4122"
    rewrite: "/api"
  - prefix: "/cicd"
    target: "http://127.0.0.1:4123"
    rewrite: ""
  - prefix: "/alert"
    target: "http://127.0.0.1:4127"
    rewrite: "/alert"

# Initial static whitelist (enforced in-memory and seeded into whitelist_routes on first startup)
whitelist:
  - method: "POST"
    path: "/rbac/login/access-token"
  - method: "GET"
    path: "/swagger/*"
```

> **Auto-init on first startup**: If the route table is empty in DB, the gateway auto-imports entries from `services` and `whitelist` into PostgreSQL. Subsequent changes should use the management API or CLI tool.

### Route Forwarding Rules

| Client Request Path             | Forward To                                | Description                   |
| ------------------------------- | ----------------------------------------- | ----------------------------- |
| `POST /rbac/login/access-token` | `http://rbac:4122/api/login/access-token` | Whitelist, pass through       |
| `GET /rbac/users`               | `http://rbac:4122/api/users`              | Strip `/rbac` → append `/api` |

Routes use **longest prefix first** matching strategy. More precise prefixes take precedence.

---

## 🔄 Dynamic Route Management

Routes and whitelists are persisted in PostgreSQL. Three management methods supported:

### Method 1: REST Management API

All management endpoints prefixed with `/admin` and require JWT authentication.

#### Service Routes

| Method   | Path                        | Description               |
| -------- | --------------------------- | ------------------------- |
| `GET`    | `/admin/routes`             | List all routes           |
| `POST`   | `/admin/routes`             | Create new route          |
| `PUT`    | `/admin/routes/:id`         | Update route              |
| `DELETE` | `/admin/routes/:id`         | Delete route              |
| `POST`   | `/admin/routes/:id/enable`  | Enable route              |
| `POST`   | `/admin/routes/:id/disable` | Disable route             |
| `POST`   | `/admin/routes/reload`      | Trigger manual hot reload |

Create route request body example:

```json
{
  "prefix": "/api-v2",
  "target": "http://192.168.1.100:9000",
  "rewrite": "",
  "description": "v2 service",
  "enabled": true
}
```

#### Whitelist

| Method   | Path                    | Description      |
| -------- | ----------------------- | ---------------- |
| `GET`    | `/admin/whitelists`     | List all entries |
| `POST`   | `/admin/whitelists`     | Create entry     |
| `DELETE` | `/admin/whitelists/:id` | Delete entry     |

Create whitelist entry request body example:

```json
{
  "method": "GET",
  "path": "/api-v2/public/*",
  "description": "Public API, no auth required"
}
```

> Any write operation on routes/whitelists immediately triggers memory snapshot update. **Changes take effect in real-time**, no restart needed.

### Method 2: CLI Tool (zebra-gw)

Build CLI (use `-o zebra-gw.exe` on Windows):

```bash
go build -o zebra-gw ./cmd/cli/
# Windows: go build -o zebra-gw.exe ./cmd/cli/
```

**Route Management:**

```bash
# List all routes
zebra-gw route list

# Add route
zebra-gw route add -p /api-v2 -t http://192.168.1.100:9000 -r "" -d "v2 service"

# Update route
zebra-gw route update 3 --target http://192.168.1.101:9000

# Enable / disable route
zebra-gw route enable 3
zebra-gw route disable 3

# Delete route
zebra-gw route delete 3
```

**Whitelist Management:**

```bash
# List all whitelists
zebra-gw whitelist list

# Add whitelist (* method matches any HTTP method)
zebra-gw whitelist add -m GET -p /api-v2/health -d "Health check"
zebra-gw whitelist add -p "/api-v2/public/*"      # Default method=*

# Delete whitelist
zebra-gw whitelist delete 5
```

> CLI tool directly reads `config/configs.yaml` to connect to database. Changes **won't** immediately reflect to running gateway instance (wait for next `RouteReloadInterval` auto-refresh, or call `POST /admin/routes/reload` to trigger manually).

### Method 3: Hot-reload Mechanism

- **Write-triggered**: After adding/updating/deleting routes/whitelists via management API, memory snapshot updates **immediately** and atomically
- **Periodic sync**: Every `RouteReloadInterval` (default 30s) fully sync from DB to ensure multi-instance consistency
- **Manual trigger**: `POST /admin/routes/reload`

---

## 📤 Upstream Request Header Injection

Before checking permissions, the gateway **strips any client-supplied identity and scope headers** to prevent spoofing. After authentication and authorization pass, it injects:

| Header                  | Description                                                                                              |
| ----------------------- | -------------------------------------------------------------------------------------------------------- |
| `X-Request-Id`          | Trace ID (preserved from incoming header or generated by the gateway; also logged as `trace_id`)         |
| `X-User-Id`             | JWT `sub` field (`userID`)                                                                               |
| `X-User-Name`           | Username returned by ZebraRBAC                                                                           |
| `X-Allowed-Repos`       | Project scope: `*` for super admin, comma-separated `repo_id`s (e.g. `3,5`), or `""` when none assigned  |
| `X-Allowed-Collections` | Knowledge-base collection scope: `*` for super admin, comma-separated `collection_id`s, or `""` when empty |

Upstream services can read these headers directly to identify the caller and enforce resource-level filtering without re-verifying the JWT.

---

## 📈 Observability (Prometheus Metrics)

`GET /metrics` is in the gateway's static whitelist. **Note: `main.go` listens on `:4121` across all interfaces (not `127.0.0.1` only)** — block `/metrics` at your edge Nginx / Ingress so only your internal monitoring stack can scrape it:

- `zebra_gateway_http_requests_total{method,route,status}` — **All** requests handled by the gateway (including 401/403 auth failures). Gateway-native routes use Gin's `FullPath()` template (e.g. `/admin/routes/:id`); proxied / unmatched paths (`FullPath() == ""`) aggregate by **first path segment** (e.g. `/rbac/*`). There is **no** `__unmatched__` label value in `ZebraGateway`.
- `zebra_gateway_http_request_duration_seconds{method,route}` — Request latency Histogram (same `route` semantics).
- `zebra_gateway_proxy_requests_total{method,group,status}` — Counter dedicated to proxied / `NoRoute` traffic aggregated by first path segment (`group`, e.g. `/rbac/*`) to prevent label cardinality explosion.

---

## 🚀 Quick Start

### Prerequisites

- Go 1.24+
- PostgreSQL 16 instance (for route persistence), pre-create database `zebra_gateway`
- ZebraRBAC running (default `:4122`)
- `JWTSecret` must match ZebraRBAC `SECRET_KEY`

### Local Development

```bash
# Download dependencies
go mod tidy

# Edit config (set DatabaseURL, RbacURL; if Nacos is not running locally, clear nacos.server_addr or export ZEBRA_GW_NACOS_SERVER_ADDR="")
export ZEBRA_GW_NACOS_SERVER_ADDR=""
vim config/configs.yaml

# Start gateway (first startup auto-creates tables and seeds initial routes from YAML)
go run main.go
```

### Production Deployment (Environment Variable Override)

```bash
export ZEBRA_GW_APP_PORT=4121
export ZEBRA_GW_APP_JWTSECRET=<prod-secret>
export ZEBRA_GW_APP_RBACURL=http://zebra-rbac:4122
export ZEBRA_GW_APP_DATABASEURL=postgres://user:pass@pg-host:5432/zebra_gateway?sslmode=disable
export ZEBRA_GW_NACOS_SERVER_ADDR=""
export ZEBRA_INTERNAL_TOKEN=<shared-internal-token>

go build -o zebra-gateway . && ./zebra-gateway
```

---

## 📋 Endpoint List

### Gateway Self & Internal

| Method | Path                           | Auth               | Description                                                               |
| ------ | ------------------------------ | ------------------ | ------------------------------------------------------------------------- |
| `GET`  | `/health`                      | None               | Gateway health check                                                      |
| `GET`  | `/metrics`                     | None (whitelisted) | Prometheus metrics (block external access at edge Nginx / Ingress)        |
| `GET`  | `/swagger/*`                   | None               | Swagger UI docs (JSON/YAML)                                               |
| `POST` | `/__internal/purge-auth-cache` | `X-Internal-Token` | Internal hook called by ZebraRBAC to flush cached permissions after writes|

### Management API

| Method   | Path                        | Auth       | Description                                               |
| -------- | --------------------------- | ---------- | --------------------------------------------------------- |
| `GET`    | `/admin/routes`             | JWT + RBAC | List all service routes                                   |
| `POST`   | `/admin/routes`             | JWT + RBAC | Create service route                                      |
| `PUT`    | `/admin/routes/:id`         | JWT + RBAC | Update service route                                      |
| `DELETE` | `/admin/routes/:id`         | JWT + RBAC | Delete service route                                      |
| `POST`   | `/admin/routes/:id/enable`  | JWT + RBAC | Enable service route                                      |
| `POST`   | `/admin/routes/:id/disable` | JWT + RBAC | Disable service route                                     |
| `POST`   | `/admin/routes/reload`      | JWT + RBAC | Trigger manual hot reload                                 |
| `GET`    | `/admin/whitelists`         | JWT + RBAC | List all whitelists                                       |
| `POST`   | `/admin/whitelists`         | JWT + RBAC | Create whitelist entry                                    |
| `DELETE` | `/admin/whitelists/:id`     | JWT + RBAC | Delete whitelist entry                                    |
| `GET`    | `/admin/logs`               | JWT + RBAC | Query paginated access logs (defaults to last 24 hours)   |
| `GET`    | `/admin/logs/summary`       | JWT + RBAC | Aggregated traffic stats (error rate, P50/P95, top lists) |
| `GET`    | `/admin/logs/retention`     | JWT + RBAC | Current tiered retention days, row count & timestamp span |
| `GET`    | `/admin/logs/export`        | JWT + RBAC | Export filtered access logs as UTF-8 BOM CSV (100k cap)   |

### Proxy Routes (Dynamic, DB-configured)

| Method | Path      | Auth                   | Description        |
| ------ | --------- | ---------------------- | ------------------ |
| `ANY`  | `/rbac/*` | JWT (whitelist except) | Proxy to ZebraRBAC |

### Swagger UI Access

After starting the gateway, open in browser:

```
http://localhost:4121/swagger/index.html
```

Swagger UI is fully open and **requires no JWT** for viewing docs. To test protected endpoints in Swagger UI, click **Authorize** in the top-right corner and input `Bearer <token>`.

> `<token>` is obtained via `POST /rbac/login/access-token`.

After modifying endpoint comments, regenerate docs by running in project root:

```bash
swag init --parseDependency --parseInternal
```

---

## 🚨 HTTP Status Codes

| HTTP Status | Code | Description                                   |
| ----------- | ---- | --------------------------------------------- |
| 200         | 200  | Success                                       |
| 400         | 400  | Bad request (invalid parameters)              |
| 401         | 401  | Unauthorized (no token / invalid / auth fail) |
| 403         | 403  | Forbidden (authenticated but no permission)   |
| 404         | 404  | Route not found                               |
| 500         | 500  | Internal server error                         |
| 502         | 502  | Bad gateway (upstream unavailable)            |

---

## 🔗 Relationship with Other Zebra Services

```
ZebraAdmin (React)           ← Frontend interface with component-level permissions
    │  HTTP
    ▼
ZebraGateway (This Project)  ← Unified entry, auth & dynamic routing & function permission check
    ├──► ZebraRBAC (Python/FastAPI)   ← Permission data source (users/roles/menus/functions/components)
    ├──► ZebraCICD (Go)               ← CI/CD pipeline management
    └──► Other backend services        ← Business services

PostgreSQL                   ← Shared database
    ├── zebra_gateway db             ← ZebraGateway route config
    └── zebra_rbac db                ← ZebraRBAC permission data
```

**Three-Level Permission Model**:

- **Function Permission** — Gateway-layer API endpoint authorization (implemented in this project)
- **Menu Permission** — Frontend page visibility control (ZebraRBAC dynamic menu)
- **Component Permission** — Frontend button/element level control (ZebraAdmin component permission system)

---

## 🧪 Testing & Quality

**90 Go unit test functions across 17 test files and 11 packages** (`go test ./...` all green), covering positive/negative auth, path-traversal blocking, segment-boundary longest-prefix matching and hot-reload, whitelists, permission caching, request-body redaction, and asynchronous access-log batching, archiving, and retention cleanup. Three live chains are also verified: ① authorization (`200`/`401`/`403`); ② route hot-reload (DB update → reload cycle → live without restart); ③ CORS (allowed origins pass; unlisted origins get an empty-body `403` + `Vary: Origin`).

## ⚠️ Known Limitations

- **No circuit breaking, rate limiting or retries**: if a backend is slow, everything behind the gateway is slow.
- **CORS origins must be explicitly listed**: built-in local/demo origins (`4120`, `18080`, `https://zebra.zops.org.cn`) can be extended via `app.AllowOrigins` or `ZEBRA_GW_APP_ALLOWORIGINS`; if a custom frontend origin is omitted, non-GET browser requests fail with an empty-body `403` (easy to misread as an auth failure).
- **Permission cache window**: unless `ZEBRA_INTERNAL_TOKEN` is configured on both ZebraRBAC and ZebraGateway for active cache purge, permission edits take up to `CacheTTL` seconds (default `300`) to expire.
- **`/metrics` has no built-in IP filter**: the server binds `:4121` on all interfaces and `/metrics` is whitelisted, so edge Nginx / Ingress must block external access to `/metrics`.
- **`rewrite` replaces the stripped `prefix`**: the gateway strips `prefix` from the request path and prepends `rewrite` (e.g. `prefix=/rag` + `rewrite=/api` turns `/rag/query` into `/api/query`). For upstreams whose own routes already start with their service prefix (`ZebraAlert` `/alert/...`, `ZebraJob` `/job/...`), set `rewrite` to `/alert` or `/job` so the upstream receives `/alert/api/...` instead of `/api/...`.

---

## 📌 Route Example: Wiring RAG

ZebraRAG exposes `/api/*` while the gateway exposes `/rag/*` externally, mapped via `rewrite`:

```sql
INSERT INTO service_routes (prefix, target, rewrite, description, enabled, created_at, updated_at)
VALUES ('/rag', 'http://host.docker.internal:4124', '/api', 'RAG knowledge-base Q&A', true, now(), now());
```

Result:

```
POST /rag/query  →  http://host.docker.internal:4124/api/query
```

Containers reach the Docker host loopback via `host.docker.internal` without requiring host services to bind `0.0.0.0`. Trigger `POST /admin/routes/reload` (or wait up to 30s for auto-reload) for the new route to take effect.

---

## 📊 Access Log / Platform Audit

Every audited request is persisted to `gateway_access_log` to answer *"who called which API, when, with what parameters, and what happened"*.
Query endpoints: `GET /admin/logs` (paginated list), `GET /admin/logs/summary` (aggregates), `GET /admin/logs/retention` (retention status), and `GET /admin/logs/export` (CSV export), surfaced in **Platform Governance → Global Logs** (`/governance/logs`).

| Column | Description |
|---|---|
| `ts` `user_id` `username` | Timestamp and authenticated caller (`username` is empty for unauthenticated calls) |
| `method` `path` `query` | Request target. **`path` is the original client path** before rewrite; sensitive keys in `query` are redacted to `[REDACTED]` |
| `status` `latency_ms` `bytes` | HTTP status, duration in ms, and response size |
| `ip` `user_agent` | Client origin |
| `trace_id` | Generated or propagated `X-Request-Id` correlating gateway, backend, and AI tool logs |
| `hit_prefix` `upstream` | Matched route prefix and upstream target URL |
| `request_body` `request_body_bytes` | Redacted request-body excerpt (truncated at 8,000 chars) and raw body byte count |
| `auth_note` | Claimed identity on unauthenticated login attempts (e.g. `login_attempt:<username>`), kept separate from trusted `username` |

Three deliberate design choices:

1. **Bounded body capture & automatic redaction** (`internal/audit/body.go`): non-`GET`/`HEAD`, non-binary (`multipart/*` and binary media types are skipped, recording only Content-Type placeholder + byte size) request bodies are read up to **64 KB** (and the body stream is reconstructed so reverse proxying is unaffected). Sensitive keys (`password`, `token`, `secret`, `api_key`, `authorization`, `cookie`, `private_key`, `kubeconfig`, etc.) in JSON, form bodies, and query strings are recursively masked to `[REDACTED]` and truncated at **8,000 characters**.
2. **Asynchronous batched writes**: the request hot path performs a single non-blocking channel send; if the buffer is full, overflow rows are dropped and counted (`dropped`) with a warning logged on the next flush rather than slowing down traffic.
3. **Noise filtering**: skips `OPTIONS` preflights, `/health`, `/favicon.ico`, `/swagger*`, `/__internal*`, and `/admin/logs*` itself (preventing log queries from generating new audit rows).

Tiered retention, archiving, and queue tuning (startup env vars):

```bash
ZEBRA_ACCESS_LOG_KEEP_DAYS=30        # Retention days for GET/HEAD read requests (default 30, purged daily in batches)
ZEBRA_ACCESS_LOG_KEEP_DAYS_WRITE=180 # Retention days for POST/PUT/PATCH/DELETE writes (default 180; auto-raised if < read days)
ZEBRA_ACCESS_LOG_ARCHIVE_DIR=""      # Optional: archive expired rows to access-log-<ts>-<read|write>.jsonl.gz before DELETE (aborts delete on archive failure)
ZEBRA_ACCESS_LOG_BUFFER=4096         # In-memory async queue capacity
ZEBRA_ACCESS_LOG_BATCH=200           # Batch insert row count
```

> Run `go run ./cmd/purge-once` for an on-demand archive + cleanup pass. This table complements ZebraCICD's `/cicd/api/audit-logs` (which records business actions like deployments or Pod restarts): `gateway_access_log` records gateway-level requests, including `401`/`403` requests rejected before reaching any upstream.

---

## 🔀 Downstream Routes (alert / job) & CORS

 alongside `rbac`, `cicd`, `agent`, and `rag`, downstream alerting and job orchestration routes use:

| Prefix | Target (container-to-host example) | `rewrite` | Description |
|---|---|---|---|
| `/alert` | `http://host.docker.internal:4127` | `/alert` | ZebraAlert (alert ingest / runbooks / mappings) |
| `/job` | `http://host.docker.internal:4128` | `/job` | ZebraJob (scheduler / orchestration / approvals) |

- **`rewrite` behavior**: because `ZebraAlert` and `ZebraJob` mount their own routes under `/alert/...` and `/job/...`, `rewrite` must be `"/alert"` and `"/job"` so the service prefix is preserved after stripping.
- **Where routes live**: initial seed routes live under `services:` in `config/configs.yaml` (imported into `zebra_gateway.service_routes` only when the table is empty); update running databases via `/admin/routes`, `zebra-gw`, or SQL + reload (~30s). The whitelist includes `/alert/health` and `POST /alert/api/ingest/*`.
- **Dynamic CORS origins**: `main.go` includes built-in defaults (`4120`, `18080`, `https://zebra.zops.org.cn`) and appends any origins configured in `app.AllowOrigins` or comma-separated `ZEBRA_GW_APP_ALLOWORIGINS="https://your-domain.example.com"`.

## 🔗 Related Repositories

ZebraOps is open-sourced across 11 public repositories under the GitHub [`ZebraOps`](https://github.com/ZebraOps) organization (Apache-2.0):

| Repo | Role |
|---|---|
| [zebraops](https://github.com/ZebraOps/zebraops) | Project front door, platform docs & synced demo stack |
| [zebra-demo](https://github.com/ZebraOps/zebra-demo) | One-command demo stack source (13 containers / seed / 13-section acceptance) |
| [zebra-admin](https://github.com/ZebraOps/zebra-admin) | Frontend console (includes Gateway routes/whitelist UI & `/governance/logs` access-log viewer) |
| [zebra-gateway](https://github.com/ZebraOps/zebra-gateway) | Gateway (auth + reverse proxy, this repo) |
| [zebra-rbac](https://github.com/ZebraOps/zebra-rbac) | Identity and permission centre |
| [zebra-cicd](https://github.com/ZebraOps/zebra-cicd) | Release / Kubernetes execution hub |
| [zebra-rag](https://github.com/ZebraOps/zebra-rag) | Knowledge base and retrieval |
| [zebra-agent](https://github.com/ZebraOps/zebra-agent) | AI layer: MCP tool surface + assistant |
| [zebra-alert](https://github.com/ZebraOps/zebra-alert) | Alert intake and response |
| [zebra-job](https://github.com/ZebraOps/zebra-job) | Scheduler and orchestration |
| [zebra-web](https://github.com/ZebraOps/zebra-web) | Public website & system docs |

## 🔐 Credentials & Configuration

This repo **contains no real credentials**: sensitive fields in `config/configs.yaml` (`DatabaseURL`, `JWTSecret`, etc.) are blanked and injected via environment variables.

| Variable | Purpose |
|---|---|
| `ZEBRA_GW_APP_JWTSECRET` | JWT signing key, must match ZebraRBAC `SECRET_KEY` |
| `ZEBRA_GW_APP_DATABASEURL` | PostgreSQL 16 connection (`zebra_gateway` db: routes + access log) |
| `ZEBRA_GW_APP_RBACURL` | ZebraRBAC service address |
| `ZEBRA_GW_APP_ALLOWORIGINS` | Additional allowed CORS origins (comma-separated) |
| `ZEBRA_GW_NACOS_SERVER_ADDR` | Nacos server address (set to `""` to skip Nacos locally) |
| `ZEBRA_INTERNAL_TOKEN` | Shared internal token authenticating `POST /__internal/purge-auth-cache` |
| `ZEBRA_ACCESS_LOG_KEEP_DAYS` / `ZEBRA_ACCESS_LOG_KEEP_DAYS_WRITE` | Tiered access-log retention days (default `30` for reads, `180` for writes) |
| `ZEBRA_ACCESS_LOG_ARCHIVE_DIR` | Optional directory for `.jsonl.gz` archiving before expired log deletion |

## 📚 Documentation

- Repo reference docs: [docs/configuration.md](./docs/configuration.md), [docs/errors.md](./docs/errors.md), [docs/schema.md](./docs/schema.md)
- Platform architecture, AI-native design, operations manual, roadmap: [ZebraAgent/docs](https://github.com/ZebraOps/zebra-agent/tree/main/docs) (ARCHITECTURE / AI-NATIVE / OPERATIONS / ROADMAP)
- Project front door and one-command demo stack: [zebraops](https://github.com/ZebraOps/zebraops)

## 📄 License

[Apache-2.0](./LICENSE) and [NOTICE](./NOTICE)

