package middleware

import (
	"fmt"
	"net/http"
	pathpkg "path"
	"strconv"
	"strings"

	"github.com/ZebraOps/zebra-gateway/internal/rbac"
	"github.com/ZebraOps/zebra-gateway/internal/types"
	"github.com/ZebraOps/zebra-gateway/pkg/cache"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"go.uber.org/zap"
)

// WhitelistEntry 白名单条目
type WhitelistEntry struct {
	// Method HTTP 方法，"*" 表示任意方法
	Method string
	// Path 完整请求路径（精确匹配）
	Path string
}

// DynamicWhitelistChecker 动态白名单检查接口（由 router.Manager 实现）。
// 用于检查来自数据库的白名单条目，与静态 YAML 白名单互补。
type DynamicWhitelistChecker interface {
	IsWhitelisted(method, path string) bool
}

// PathRewriter 将网关级路径转换为后端服务路径（由 router.Manager 实现）。
// 用于权限校验时将请求路径映射为 RBAC 中存储的接口路径。
type PathRewriter interface {
	RewritePath(path string) string
}

// Auth 网关鉴权中间件
//
// 鉴权流程：
//  1. 路径在静态白名单（YAML）→ 直接放行
//  2. 路径在动态白名单（DB，dynChecker 不为 nil 时检查）→ 直接放行
//  3. 提取 Authorization: Bearer <token>
//  4. 本地 HS256 验证 JWT 签名，取 sub 字段为 userID
//  5. 查权限缓存（TTL 由 authCache 决定），未命中则调用 ZebraRBAC /api/authorization
//  6. permissions.all == true（超级管理员）→ 放行
//  7. 否则检查 request.path 是否在 permissions.functions 列表中（支持 * 通配符）
//  8. 通过后注入 X-User-Id / X-User-Name 到上游请求头
func Auth(
	jwtSecret string,
	rbacClient *rbac.Client,
	authCache *cache.AuthCache,
	whitelist []WhitelistEntry,
	logger *zap.Logger,
	dynChecker DynamicWhitelistChecker,
	pathRewriter PathRewriter,
) gin.HandlerFunc {
	secretKey := []byte(jwtSecret)

	return func(c *gin.Context) {
		rawPath := c.Request.URL.Path
		rawEscaped := strings.ToLower(c.Request.URL.RawPath)
		method := c.Request.Method

		// --- 安全：移除客户端传入的身份与范围头，防止伪造 ---
		c.Request.Header.Del("X-User-Id")
		c.Request.Header.Del("X-User-Name")
		c.Request.Header.Del("X-Allowed-Repos")
		c.Request.Header.Del("X-Allowed-Collections")

		// --- 安全：拦截路径穿越（如 /rbac/users/me/../../users 绕过自助接口/功能点校验） ---
		if hasDotDotSegment(rawPath) || strings.Contains(rawEscaped, "%2e") || strings.Contains(rawPath, "\\") {
			types.Error(c, http.StatusBadRequest, 400, "非法请求路径")
			return
		}
		path := cleanRequestPath(rawPath)
		c.Request.URL.Path = path

		// --- 白名单检查 ---
		for _, entry := range whitelist {
			if isWhitelisted(entry, method, path) {
				c.Next()
				return
			}
		}
		// 动态白名单（DB 来源）
		if dynChecker != nil && dynChecker.IsWhitelisted(method, path) {
			c.Next()
			return
		}

		// --- 提取 Bearer Token ---
		authHeader := c.GetHeader("Authorization")
		tokenStr := ""
		// WebSocket 与浏览器 window.open 带不了自定义头，只能把 token 放 query。
		// 收紧到只对「终端 / 下载」放开，避免整站都能用 URL 里的 token 绕过。
		if authHeader == "" {
			pp := path
			if strings.HasSuffix(pp, "/terminal") || strings.HasSuffix(pp, "/download") || strings.HasSuffix(pp, "/upload") {
				if qt := c.Query("token"); qt != "" {
					authHeader = "Bearer " + qt
				}
			}
		}
		if authHeader != "" {
			parts := strings.SplitN(authHeader, " ", 2)
			if len(parts) != 2 || !strings.EqualFold(parts[0], "bearer") {
				types.Error(c, http.StatusUnauthorized, 401, "Authorization 格式错误，应为 Bearer <token>")
				return
			}
			tokenStr = parts[1]
		}
		// WebSocket 与浏览器 window.open 都带不了自定义头，只能把 token 放 query。
		// 收紧到只对「终端 / 下载」放开，避免整站都能用 URL 里的 token 绕过。
		if authHeader == "" {
			types.Error(c, http.StatusUnauthorized, 401, "缺少 Authorization 请求头")
			return
		}

		// --- 本地 JWT 验证 ---
		token, err := jwt.Parse(tokenStr, func(t *jwt.Token) (interface{}, error) {
			if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
				return nil, fmt.Errorf("不支持的签名算法: %v", t.Header["alg"])
			}
			return secretKey, nil
		})
		if err != nil || !token.Valid {
			logger.Warn("JWT 验证失败",
				zap.String("path", path),
				zap.Error(err),
			)
			types.Error(c, http.StatusUnauthorized, 401, "无效的 Token")
			return
		}

		claims, ok := token.Claims.(jwt.MapClaims)
		if !ok {
			types.Error(c, http.StatusUnauthorized, 401, "Token claims 解析失败")
			return
		}

		userID, ok := claims["sub"].(string)
		if !ok || userID == "" {
			types.Error(c, http.StatusUnauthorized, 401, "Token 中缺少用户标识")
			return
		}

		// --- 获取权限（缓存优先） ---
		authData, found := authCache.Get(userID)
		if !found {
			authData, err = rbacClient.GetAuthorization(tokenStr)
			if err != nil {
				logger.Error("从 RBAC 获取权限失败",
					zap.String("userID", userID),
					zap.Error(err),
				)
				types.Error(c, http.StatusUnauthorized, 401, "权限获取失败，请重新登录")
				return
			}
			authCache.Set(userID, authData)
		}

		// --- 权限校验 ---
		// 自助接口放行：/rbac/users/me/* 只作用于 token 里的 sub，不存在越权。
		// 它们本来就不该要求「功能点授权」——否则普通用户连自己密码都改不了
		// （实测：非管理员改密码直接 403，因为 functions 表里没这条 URI）。
		if isSelfService(path) {
			c.Request.Header.Set("X-User-Id", userID)
			c.Request.Header.Set("X-User-Name", authData.UserName)
			setProjectScope(c, authData)
			setCollectionScope(c, authData)
			c.Set(string(types.ContextUserID), userID)
			c.Set(string(types.ContextUserName), authData.UserName)
			c.Next()
			return
		}

		if !authData.Permissions.All {
			// 直接使用原始请求路径与功能 URI 比对
			// （功能 URI 存储为网关路径，如 /rbac/groups，无需重写）
			if !hasPermission(authData.Permissions.Functions, method, path) {
				logger.Warn("权限不足",
					zap.String("userID", userID),
					zap.String("method", method),
					zap.String("path", path),
				)
				types.Error(c, http.StatusForbidden, 403, "权限不足，无法访问该资源")
				return
			}
		}

		// --- 注入用户信息到请求头（供上游服务使用） ---
		c.Request.Header.Set("X-User-Id", userID)
		c.Request.Header.Set("X-User-Name", authData.UserName)
		setProjectScope(c, authData)
		setCollectionScope(c, authData)

		// 同时写入 gin Context，方便本地 handler 直接读取
		c.Set(string(types.ContextUserID), userID)
		c.Set(string(types.ContextUserName), authData.UserName)

		c.Next()
	}
}

// isWhitelisted 判断请求是否匹配白名单条目。
//
// 路径匹配规则（优先级从高到低）：
//   - 前缀通配：条目 Path 以 /* 结尾，匹配该前缀下所有子路径（如 "/swagger/*" 匹配 "/swagger/index.html"）
//   - 精确匹配：完整路径相等
func isWhitelisted(entry WhitelistEntry, method, path string) bool {
	methodMatch := entry.Method == "*" || strings.EqualFold(entry.Method, method)
	if !methodMatch {
		return false
	}
	// 前缀通配："/swagger/*" 匹配 "/swagger/任意子路径"
	if strings.HasSuffix(entry.Path, "/*") {
		prefix := strings.TrimSuffix(entry.Path, "*")
		return strings.HasPrefix(path, prefix)
	}
	return entry.Path == path
}

// hasPermission 检查 method + path 是否在权限列表中。
//
// 匹配规则：
//  1. function.method 为空或 "*" 时，仅匹配 path（兼容旧数据）
//  2. 否则同时匹配 method（不区分大小写）和 path
//
// 路径匹配规则（优先级从高到低）：
//   - 精确匹配："/rbac/groups"
//   - 前缀通配："/rbac/applications/*" 匹配 "/rbac/applications/1" 等所有子路径
//   - 路径参数："/rbac/roles/{role_id}" 匹配 "/rbac/roles/5"
func hasPermission(functions []types.RBACFunction, method, path string) bool {
	for _, f := range functions {
		// method 校验：空字符串或 * 表示不限方法
		if f.Method != "" && f.Method != "*" {
			if !strings.EqualFold(f.Method, method) {
				continue
			}
		}
		// path 校验
		if f.URI == path {
			return true
		}
		if strings.HasSuffix(f.URI, "*") {
			prefix := strings.TrimSuffix(f.URI, "*")
			if strings.HasPrefix(path, prefix) {
				return true
			}
		}
		// {xxx} 风格路径参数匹配：/rbac/roles/{role_id} 匹配 /rbac/roles/5
		if matchPathParams(f.URI, path) {
			return true
		}
	}
	return false
}

// matchPathParams 对包含 {xxx} 占位符的 URI 模板做路径匹配。
func matchPathParams(pattern, path string) bool {
	if !strings.Contains(pattern, "{") {
		return false
	}
	patSegs := strings.Split(pattern, "/")
	pathSegs := strings.Split(path, "/")
	if len(patSegs) != len(pathSegs) {
		return false
	}
	for i, ps := range patSegs {
		if ps == pathSegs[i] {
			continue
		}
		if strings.HasPrefix(ps, "{") && strings.HasSuffix(ps, "}") {
			continue // 路径参数占位符，任意值均可匹配
		}
		return false
	}
	return true
}

// isSelfService 判断是不是「操作自己」的接口。
//
// 只放行 /rbac/users/me/ 前缀：这些 handler 一律用 token 里的当前用户，
// 客户端传什么 id 都不认，因此不需要功能点授权也不会越权。
func isSelfService(path string) bool {
	return strings.HasPrefix(path, "/rbac/users/me/")
}

// hasDotDotSegment 检查原始路径是否包含 "." 或 ".." 穿越段。
func hasDotDotSegment(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." || seg == "." {
			return true
		}
	}
	return false
}

// cleanRequestPath 规范化重复斜杠（如 //rbac/users），同时保留合法尾斜杠。
func cleanRequestPath(p string) string {
	if p == "" {
		return ""
	}
	trailing := len(p) > 1 && strings.HasSuffix(p, "/")
	cleaned := pathpkg.Clean(p)
	if !strings.HasPrefix(cleaned, "/") {
		cleaned = "/" + cleaned
	}
	if trailing && cleaned != "/" {
		cleaned += "/"
	}
	return cleaned
}

// setProjectScope 把「这个人能看哪些项目」传给下游。
//
// 上游服务（CICD）据此过滤项目列表；不传 header 等于不限（老客户端/直连内部端口），
// 所以只有「明确受限」时才写，避免把自己锁在门外。
func setProjectScope(c *gin.Context, data *types.RBACAuthData) {
	if data.Projects.All {
		c.Request.Header.Set("X-Allowed-Repos", "*")
		return
	}
	ids := make([]string, 0, len(data.Projects.Data))
	for _, id := range data.Projects.Data {
		ids = append(ids, strconv.Itoa(id))
	}
	// 空集合也要传一个空串：表示「一个项目都没有」，不能省略 header
	c.Request.Header.Set("X-Allowed-Repos", strings.Join(ids, ","))
}

// setCollectionScope 把「这个人能看哪些知识库集合」传给 RAG。
//
// 与 setProjectScope 同一套语义：All → "*"；受限 → 逗号分隔；空集合传空串（一个都没有）。
// header 缺失视为不限（内部直连/健康检查）。
func setCollectionScope(c *gin.Context, data *types.RBACAuthData) {
	if data.Collections.All {
		c.Request.Header.Set("X-Allowed-Collections", "*")
		return
	}
	ids := make([]string, 0, len(data.Collections.Data))
	for _, id := range data.Collections.Data {
		ids = append(ids, strconv.Itoa(id))
	}
	c.Request.Header.Set("X-Allowed-Collections", strings.Join(ids, ","))
}