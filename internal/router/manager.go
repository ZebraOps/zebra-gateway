package router

import (
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ZebraOps/zebra-gateway/internal/model"
	"github.com/ZebraOps/zebra-gateway/internal/types"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// Manager 动态路由管理器，线程安全。
// 维护一份从数据库同步的路由快照，支持热更新（API 触发 + 定时自动刷新）。
type Manager struct {
	mu         sync.RWMutex
	routes     []model.ServiceRoute // 按前缀长度降序，最长优先匹配
	whitelists []model.WhitelistRoute
	proxies    map[string]*httputil.ReverseProxy // key: target URL
	db         *gorm.DB
	logger     *zap.Logger
}

// New 创建 Manager 并执行初次加载。
func New(db *gorm.DB, logger *zap.Logger) (*Manager, error) {
	m := &Manager{
		db:      db,
		logger:  logger,
		proxies: make(map[string]*httputil.ReverseProxy),
	}
	if err := m.Reload(); err != nil {
		return nil, fmt.Errorf("初始加载路由失败: %w", err)
	}
	return m, nil
}

// DB 返回底层 *gorm.DB（供 handler 层使用）。
func (m *Manager) DB() *gorm.DB { return m.db }

// Logger 返回管理器持有的日志实例，供 handler 层复用同一份 logger。
func (m *Manager) Logger() *zap.Logger { return m.logger }

// AllRoutes 返回当前内存快照的只读副本（含禁用路由，用于管理接口展示）。
func (m *Manager) AllRoutes() []model.ServiceRoute {
	m.mu.RLock()
	defer m.mu.RUnlock()
	result := make([]model.ServiceRoute, len(m.routes))
	copy(result, m.routes)
	return result
}

// AllWhitelists 返回当前白名单快照的只读副本。
func (m *Manager) AllWhitelists() []model.WhitelistRoute {
	m.mu.RLock()
	defer m.mu.RUnlock()
	result := make([]model.WhitelistRoute, len(m.whitelists))
	copy(result, m.whitelists)
	return result
}

// Reload 从数据库重新加载路由和白名单，原子替换内存快照。
func (m *Manager) Reload() error {
	var routes []model.ServiceRoute
	if err := m.db.Where("enabled = ?", true).Find(&routes).Error; err != nil {
		return fmt.Errorf("查询服务路由失败: %w", err)
	}
	// 最长前缀优先（longest-prefix-match）
	sort.Slice(routes, func(i, j int) bool {
		return len(routes[i].Prefix) > len(routes[j].Prefix)
	})

	var whitelists []model.WhitelistRoute
	if err := m.db.Find(&whitelists).Error; err != nil {
		return fmt.Errorf("查询白名单失败: %w", err)
	}

	// 构建或复用 ReverseProxy 实例（按 target URL 去重）
	newProxies := make(map[string]*httputil.ReverseProxy)
	for _, r := range routes {
		if _, ok := newProxies[r.Target]; ok {
			continue
		}
		targetURL, err := url.Parse(r.Target)
		if err != nil {
			m.logger.Warn("无效的后端地址，跳过该路由",
				zap.String("target", r.Target),
				zap.Error(err),
			)
			continue
		}
		newProxies[r.Target] = httputil.NewSingleHostReverseProxy(targetURL)
	}

	m.mu.Lock()
	m.routes = routes
	m.whitelists = whitelists
	m.proxies = newProxies
	m.mu.Unlock()

	m.logger.Info("路由快照更新完成",
		zap.Int("routes", len(routes)),
		zap.Int("whitelists", len(whitelists)),
	)
	return nil
}


// matchPrefix 判断请求路径是否命中某个前缀，且必须落在路径分段边界上。
// 没有这个判断时 "/rbac" 会吃掉 "/rbacx/users"，请求被转发到错误的上游
// （/rbacx/users → /apix/users），而且返回 200，排查时完全看不出问题。
func matchPrefix(path, prefix string) bool {
	if !strings.HasPrefix(path, prefix) {
		return false
	}
	if len(path) == len(prefix) {
		return true
	}
	// 前缀自身以 "/" 结尾时（如 /api/），后面的任意字符都属于它
	if strings.HasSuffix(prefix, "/") {
		return true
	}
	return path[len(prefix)] == '/'
}

// RewritePath 将网关级路径（如 /rbac/organizations）转换为后端服务路径（如 /api/organizations）。
// 用于权限校验时将请求路径映射为 RBAC 中存储的接口路径。
// 若无匹配路由则原样返回。
func (m *Manager) RewritePath(path string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for i := range m.routes {
		if matchPrefix(path, m.routes[i].Prefix) {
			newPath := strings.TrimPrefix(path, m.routes[i].Prefix)
			if m.routes[i].Rewrite != "" {
				newPath = m.routes[i].Rewrite + newPath
			}
			if newPath == "" {
				newPath = "/"
			}
			return newPath
		}
	}
	return path
}

// IsWhitelisted 检查请求是否命中动态白名单（数据库来源）。
// 实现 middleware.DynamicWhitelistChecker 接口。
func (m *Manager) IsWhitelisted(method, path string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, entry := range m.whitelists {
		if matchWhitelist(entry, method, path) {
			return true
		}
	}
	return false
}

func matchWhitelist(entry model.WhitelistRoute, method, path string) bool {
	methodMatch := entry.Method == "*" || strings.EqualFold(entry.Method, method)
	if !methodMatch {
		return false
	}
	if strings.HasSuffix(entry.Path, "/*") {
		prefix := strings.TrimSuffix(entry.Path, "*")
		return strings.HasPrefix(path, prefix)
	}
	return entry.Path == path
}

// ServeProxy 作为 gin.NoRoute 处理器，按最长前缀匹配转发请求到后端服务。
func (m *Manager) ServeProxy(c *gin.Context) {
	reqPath := c.Request.URL.Path
	method := c.Request.Method

	m.mu.RLock()
	var matched *model.ServiceRoute
	var proxy *httputil.ReverseProxy
	for i := range m.routes {
		if matchPrefix(reqPath, m.routes[i].Prefix) {
			if p, ok := m.proxies[m.routes[i].Target]; ok {
				matched = &m.routes[i]
				proxy = p
				break
			}
		}
	}
	m.mu.RUnlock()

	if matched == nil {
		types.Error(c, http.StatusNotFound, 404, "路由不存在")
		return
	}

	// 路径改写：strip prefix，prepend rewrite
	newPath := strings.TrimPrefix(reqPath, matched.Prefix)
	if matched.Rewrite != "" {
		newPath = matched.Rewrite + newPath
	}
	if newPath == "" {
		newPath = "/"
	}
	c.Request.URL.Path = newPath

	m.logger.Debug("转发请求",
		zap.String("method", method),
		zap.String("original", reqPath),
		zap.String("rewritten", newPath),
		zap.String("target", matched.Target),
	)

	proxy.ServeHTTP(c.Writer, c.Request)
}

// StartAutoReload 启动后台定时重载 goroutine，每隔 interval 从数据库刷新路由。
func (m *Manager) StartAutoReload(interval time.Duration) {
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for range ticker.C {
			if err := m.Reload(); err != nil {
				m.logger.Error("定时重载路由失败", zap.Error(err))
			}
		}
	}()
}
