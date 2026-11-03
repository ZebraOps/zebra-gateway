package router

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ZebraOps/ZebraGateway/internal/model"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// ─── 无外部依赖的假 PostgreSQL 驱动（仅用于 Reload 的 SQL 行为） ─────────────────

const fakeDriverName = "zebra_fake_pg_router"

const (
	fakeModeEmpty int32 = iota
	fakeModeError
	fakeModeNoRows
	fakeModeWhitelistError // service_routes 正常，whitelist_routes 报错
)

var (
	fakeModes   sync.Map // dsn -> *int32
	fakeCounter int32
)

func init() { sql.Register(fakeDriverName, fakeDriver{}) }

type fakeDriver struct{}

func (fakeDriver) Open(dsn string) (driver.Conn, error) { return &fakeConn{dsn: dsn}, nil }

type fakeConn struct{ dsn string }

func (c *fakeConn) Prepare(query string) (driver.Stmt, error) { return &fakeStmt{}, nil }
func (c *fakeConn) Close() error                              { return nil }
func (c *fakeConn) Begin() (driver.Tx, error)                 { return nil, errors.New("transactions not supported") }

func (c *fakeConn) mode() int32 {
	if v, ok := fakeModes.Load(c.dsn); ok {
		return atomic.LoadInt32(v.(*int32))
	}
	return fakeModeEmpty
}

func (c *fakeConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	switch c.mode() {
	case fakeModeError:
		return nil, errors.New("boom: query failed")
	case fakeModeNoRows:
		return nil, sql.ErrNoRows
	case fakeModeWhitelistError:
		if strings.Contains(query, "whitelist_routes") {
			return nil, errors.New("boom: whitelist query failed")
		}
	}
	return &fakeRows{}, nil
}

func (c *fakeConn) ExecContext(_ context.Context, _ string, _ []driver.NamedValue) (driver.Result, error) {
	if c.mode() == fakeModeError {
		return nil, errors.New("boom: exec failed")
	}
	return driver.RowsAffected(1), nil
}

func (c *fakeConn) Ping(_ context.Context) error { return nil }

type fakeStmt struct{}

func (fakeStmt) Close() error                               { return nil }
func (fakeStmt) NumInput() int                              { return -1 }
func (fakeStmt) Exec([]driver.Value) (driver.Result, error) { return driver.RowsAffected(1), nil }
func (fakeStmt) Query([]driver.Value) (driver.Rows, error)  { return &fakeRows{}, nil }

type fakeRows struct{}

func (*fakeRows) Columns() []string              { return []string{"id"} }
func (*fakeRows) Close() error                   { return nil }
func (*fakeRows) Next(dest []driver.Value) error { return io.EOF }

func newFakeDB(t *testing.T) (*gorm.DB, func(int32)) {
	t.Helper()
	id := atomic.AddInt32(&fakeCounter, 1)
	dsn := fmt.Sprintf("fake-router-%d", id)
	mode := new(int32)
	fakeModes.Store(dsn, mode)

	db, err := gorm.Open(postgres.New(postgres.Config{DriverName: fakeDriverName, DSN: dsn}), &gorm.Config{
		DisableAutomaticPing: true,
		Logger:               logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("打开假数据库失败: %v", err)
	}
	return db, func(m int32) { atomic.StoreInt32(mode, m) }
}

// ─── 辅助 ─────────────────────────────────────────────────────────────────────

type echoUpstream struct {
	*httptest.Server
	mu     sync.Mutex
	path   string
	query  string
	method string
	calls  int32
}

func newEchoUpstream(t *testing.T) *echoUpstream {
	t.Helper()
	e := &echoUpstream{}
	e.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&e.calls, 1)
		e.mu.Lock()
		e.path, e.query, e.method = r.URL.Path, r.URL.RawQuery, r.Method
		e.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"path": r.URL.Path, "raw_query": r.URL.RawQuery, "method": r.Method,
		})
	}))
	t.Cleanup(e.Server.Close)
	return e
}

func (e *echoUpstream) snapshot() (path, query, method string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.path, e.query, e.method
}

// newTestManager 直接构造内存快照，避免依赖数据库。
func newTestManager(t *testing.T, routes []model.ServiceRoute, whitelists []model.WhitelistRoute) *Manager {
	t.Helper()
	sorted := append([]model.ServiceRoute(nil), routes...)
	sort.Slice(sorted, func(i, j int) bool { return len(sorted[i].Prefix) > len(sorted[j].Prefix) })

	proxies := map[string]*httputil.ReverseProxy{}
	for _, r := range sorted {
		if _, ok := proxies[r.Target]; ok {
			continue
		}
		u, err := url.Parse(r.Target)
		if err != nil {
			t.Fatalf("解析 target %q 失败: %v", r.Target, err)
		}
		proxies[r.Target] = httputil.NewSingleHostReverseProxy(u)
	}
	return &Manager{routes: sorted, whitelists: whitelists, proxies: proxies, logger: zap.NewNop()}
}

func newManagerServer(t *testing.T, m *Manager) *httptest.Server {
	t.Helper()
	engine := gin.New()
	engine.NoRoute(m.ServeProxy)
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)
	return srv
}

func doReq(t *testing.T, srv *httptest.Server, method, path string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, srv.URL+path, nil)
	if err != nil {
		t.Fatalf("构造请求失败: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("读取响应失败: %v", err)
	}
	return resp, raw
}

func errResponse(t *testing.T, raw []byte) (int, string) {
	t.Helper()
	var body struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("错误响应不是合法 JSON: %v (%s)", err, raw)
	}
	return body.Code, body.Message
}

// ─── ServeProxy：路由匹配 + 前缀剥离 + 转发 ───────────────────────────────────

func TestServeProxy(t *testing.T) {
	rbacUp := newEchoUpstream(t)
	adminUp := newEchoUpstream(t)
	cicdUp := newEchoUpstream(t)

	routes := []model.ServiceRoute{
		{Prefix: "/rbac", Target: rbacUp.URL, Rewrite: "/api", Enabled: true},
		{Prefix: "/rbac/admin", Target: adminUp.URL, Enabled: true},
		{Prefix: "/cicd", Target: cicdUp.URL, Enabled: true},
	}
	m := newTestManager(t, routes, nil)
	srv := newManagerServer(t, m)

	tests := []struct {
		name       string
		method     string
		path       string
		wantStatus int
		check      func(t *testing.T)
	}{
		{
			name: "最长前缀优先并剥离前缀", method: "GET", path: "/rbac/groups", wantStatus: 200,
			check: func(t *testing.T) {
				if p, _, _ := rbacUp.snapshot(); p != "/api/groups" {
					t.Fatalf("上游路径 = %q, want /api/groups", p)
				}
				if p, _, _ := adminUp.snapshot(); p != "" {
					t.Fatalf("不应命中 /rbac/admin 上游，实际路径 %q", p)
				}
			},
		},
		{
			name: "子前缀路由优先于父前缀", method: "GET", path: "/rbac/admin/users", wantStatus: 200,
			check: func(t *testing.T) {
				if p, _, _ := adminUp.snapshot(); p != "/users" {
					t.Fatalf("/rbac/admin 上游路径 = %q, want /users", p)
				}
			},
		},
		{
			name: "无 rewrite 仅剥离前缀", method: "POST", path: "/cicd/applications/1", wantStatus: 200,
			check: func(t *testing.T) {
				p, _, method := cicdUp.snapshot()
				if p != "/applications/1" {
					t.Fatalf("上游路径 = %q, want /applications/1", p)
				}
				if method != "POST" {
					t.Fatalf("上游方法 = %q, want POST", method)
				}
			},
		},
		{
			name: "保留查询串", method: "GET", path: "/rbac/users?current=0&size=20", wantStatus: 200,
			check: func(t *testing.T) {
				p, q, _ := rbacUp.snapshot()
				if p != "/api/users" || q != "current=0&size=20" {
					t.Fatalf("上游收到 (%q, %q), want (/api/users, current=0&size=20)", p, q)
				}
			},
		},
		{
			name: "仅命中前缀本身", method: "GET", path: "/rbac", wantStatus: 200,
			check: func(t *testing.T) {
				if p, _, _ := rbacUp.snapshot(); p != "/api" {
					t.Fatalf("上游路径 = %q, want /api", p)
				}
			},
		},
		{
			name: "无匹配路由返回 404", method: "GET", path: "/unknown/service", wantStatus: 404,
			check: func(t *testing.T) {
				// 由外层断言 JSON
			},
		},
		{
			// 已知缺陷（见交付报告）：前缀匹配没有边界判断，"/rbacx/users" 命中 "/rbac"，
			// 被转发到上游 "/apix/users"。正确行为应为 404；修复后本用例应改为期望 404。
			name: "前缀无边界匹配（当前实现缺陷）", method: "GET", path: "/rbacx/users", wantStatus: 200,
			check: func(t *testing.T) {
				if p, _, _ := rbacUp.snapshot(); p != "/apix/users" {
					t.Fatalf("上游路径 = %q, 当前实现应转发为 /apix/users（若已修复请改为断言 404）", p)
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rbacUp.mu.Lock()
			rbacUp.path = ""
			rbacUp.mu.Unlock()
			adminUp.mu.Lock()
			adminUp.path = ""
			adminUp.mu.Unlock()

			resp, raw := doReq(t, srv, tc.method, tc.path)
			if resp.StatusCode != tc.wantStatus {
				t.Fatalf("状态码 = %d, want %d (body=%s)", resp.StatusCode, tc.wantStatus, raw)
			}
			if tc.wantStatus == 404 {
				code, msg := errResponse(t, raw)
				if code != 404 || !strings.Contains(msg, "路由不存在") {
					t.Fatalf("404 响应 = {code:%d,message:%q}, want {404, 路由不存在}", code, msg)
				}
			}
			tc.check(t)
		})
	}
}

func TestServeProxyNoProxyForRoute(t *testing.T) {
	m := &Manager{
		routes:  []model.ServiceRoute{{Prefix: "/rbac", Target: "http://127.0.0.1:1"}},
		proxies: map[string]*httputil.ReverseProxy{},
		logger:  zap.NewNop(),
	}
	srv := newManagerServer(t, m)

	resp, raw := doReq(t, srv, "GET", "/rbac/groups")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("状态码 = %d, want 404 (body=%s)", resp.StatusCode, raw)
	}
	if code, _ := errResponse(t, raw); code != 404 {
		t.Fatalf("响应 code = %d, want 404", code)
	}
}

func TestServeProxyUpstreamDown(t *testing.T) {
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := dead.URL
	dead.Close()

	m := newTestManager(t, []model.ServiceRoute{{Prefix: "/rbac", Target: deadURL}}, nil)
	srv := newManagerServer(t, m)

	resp, raw := doReq(t, srv, "GET", "/rbac/groups")
	// 注意：router 使用 httputil 默认 ErrorHandler，返回 502 但响应体为空；
	// 与 middleware.ProxyHandler 的 JSON 502 不同（见交付报告）。
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("状态码 = %d, want 502 (body=%s)", resp.StatusCode, raw)
	}
	if len(raw) != 0 {
		t.Fatalf("当前实现下 502 响应体应为空，实际 %q", raw)
	}
}

// ─── RewritePath ──────────────────────────────────────────────────────────────

func TestRewritePath(t *testing.T) {
	m := newTestManager(t, []model.ServiceRoute{
		{Prefix: "/rbac", Target: "http://rbac.local", Rewrite: "/api"},
		{Prefix: "/rbac/admin", Target: "http://admin.local"},
		{Prefix: "/cicd", Target: "http://cicd.local"},
	}, nil)

	tests := []struct {
		name string
		path string
		want string
	}{
		{"最长前缀 + rewrite", "/rbac/admin/users", "/users"},
		{"父前缀 + rewrite", "/rbac/organizations", "/api/organizations"},
		{"裸前缀 + rewrite", "/rbac", "/api"},
		{"无 rewrite", "/cicd/applications/1", "/applications/1"},
		{"无匹配路由原样返回", "/other/path", "/other/path"},
		// 已知缺陷（见交付报告）：前缀匹配缺少边界判断，/rbacx 被当成 /rbac 的子路径。
		// 正确行为应为原样返回 "/rbacx"；修复后请把 want 改为 "/rbacx"。
		{"无边界前缀（当前实现缺陷）", "/rbacx", "/apix"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := m.RewritePath(tc.path); got != tc.want {
				t.Fatalf("RewritePath(%q) = %q, want %q", tc.path, got, tc.want)
			}
		})
	}
}

// ─── 动态白名单 ───────────────────────────────────────────────────────────────

func TestIsWhitelisted(t *testing.T) {
	m := newTestManager(t, nil, []model.WhitelistRoute{
		{Method: "POST", Path: "/rbac/login/access-token"},
		{Method: "*", Path: "/swagger/*"},
		{Method: "GET", Path: "/health"},
	})

	tests := []struct {
		method, path string
		want         bool
	}{
		{"POST", "/rbac/login/access-token", true},
		{"GET", "/rbac/login/access-token", false},
		{"POST", "/rbac/login/access-token/x", false},
		{"GET", "/swagger/index.html", true},
		{"DELETE", "/swagger/doc.json", true},
		{"GET", "/swagger", false},
		{"GET", "/health", true},
		{"GET", "/health/live", false},
		{"GET", "/nothing", false},
	}
	for _, tc := range tests {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			if got := m.IsWhitelisted(tc.method, tc.path); got != tc.want {
				t.Fatalf("IsWhitelisted(%q, %q) = %v, want %v", tc.method, tc.path, got, tc.want)
			}
		})
	}
}

// ─── 快照读写 / Reload ────────────────────────────────────────────────────────

func TestAllRoutesReturnsCopy(t *testing.T) {
	m := newTestManager(t, []model.ServiceRoute{{Prefix: "/rbac", Target: "http://rbac.local"}}, nil)
	got := m.AllRoutes()
	if len(got) != 1 || got[0].Prefix != "/rbac" {
		t.Fatalf("AllRoutes() = %+v", got)
	}
	got[0].Prefix = "/mutated"
	if again := m.AllRoutes(); again[0].Prefix != "/rbac" {
		t.Fatalf("AllRoutes 返回的切片修改影响了内部快照: %q", again[0].Prefix)
	}
}

func TestAllWhitelistsReturnsCopy(t *testing.T) {
	m := newTestManager(t, nil, []model.WhitelistRoute{{Method: "GET", Path: "/health"}})
	got := m.AllWhitelists()
	if len(got) != 1 {
		t.Fatalf("AllWhitelists() = %+v", got)
	}
	got[0].Path = "/mutated"
	if again := m.AllWhitelists(); again[0].Path != "/health" {
		t.Fatalf("AllWhitelists 返回的切片修改影响了内部快照: %q", again[0].Path)
	}
}

func TestReloadFromEmptyDB(t *testing.T) {
	db, _ := newFakeDB(t)
	m := &Manager{
		db:         db,
		logger:     zap.NewNop(),
		proxies:    map[string]*httputil.ReverseProxy{},
		routes:     []model.ServiceRoute{{Prefix: "/stale", Target: "http://stale"}},
		whitelists: []model.WhitelistRoute{{Method: "GET", Path: "/stale"}},
	}
	if err := m.Reload(); err != nil {
		t.Fatalf("Reload() 返回错误: %v", err)
	}
	if len(m.AllRoutes()) != 0 {
		t.Fatalf("Reload 后路由快照应为空，实际 %+v", m.AllRoutes())
	}
	if len(m.AllWhitelists()) != 0 {
		t.Fatalf("Reload 后白名单快照应为空，实际 %+v", m.AllWhitelists())
	}
}

func TestReloadKeepsSnapshotOnRouteQueryError(t *testing.T) {
	db, setMode := newFakeDB(t)
	setMode(fakeModeError)
	m := &Manager{
		db:         db,
		logger:     zap.NewNop(),
		proxies:    map[string]*httputil.ReverseProxy{},
		routes:     []model.ServiceRoute{{Prefix: "/keep", Target: "http://keep"}},
		whitelists: []model.WhitelistRoute{{Method: "GET", Path: "/keep"}},
	}

	err := m.Reload()
	if err == nil {
		t.Fatal("数据库查询失败时 Reload 应返回错误")
	}
	if !strings.Contains(err.Error(), "查询服务路由失败") {
		t.Fatalf("错误信息 = %q, want 包含 查询服务路由失败", err.Error())
	}
	if got := m.AllRoutes(); len(got) != 1 || got[0].Prefix != "/keep" {
		t.Fatalf("Reload 失败后不应破坏旧快照，实际 %+v", got)
	}
}

func TestReloadReportsWhitelistQueryError(t *testing.T) {
	db, setMode := newFakeDB(t)
	setMode(fakeModeWhitelistError)
	m := &Manager{db: db, logger: zap.NewNop(), proxies: map[string]*httputil.ReverseProxy{}}

	err := m.Reload()
	if err == nil {
		t.Fatal("白名单查询失败时 Reload 应返回错误")
	}
	if !strings.Contains(err.Error(), "查询白名单失败") {
		t.Fatalf("错误信息 = %q, want 包含 查询白名单失败", err.Error())
	}
}

func TestNewReturnsErrorWhenInitialReloadFails(t *testing.T) {
	db, setMode := newFakeDB(t)
	setMode(fakeModeError)
	if _, err := New(db, zap.NewNop()); err == nil {
		t.Fatal("初始加载失败时 New 应返回错误")
	} else if !strings.Contains(err.Error(), "初始加载路由失败") {
		t.Fatalf("错误信息 = %q", err.Error())
	}
}

func TestManagerDB(t *testing.T) {
	db, _ := newFakeDB(t)
	m := &Manager{db: db, logger: zap.NewNop()}
	if m.DB() != db {
		t.Fatal("DB() 应返回底层 *gorm.DB")
	}
}
