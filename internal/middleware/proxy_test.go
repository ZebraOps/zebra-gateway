package middleware

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// upstreamEcho 假上游服务，记录收到的请求并回显。
type upstreamEcho struct {
	*httptest.Server

	mu     sync.Mutex
	path   string
	query  string
	method string
	host   string
	xfh    string
	userID string
	body   string
}

func newUpstreamEcho(t *testing.T) *upstreamEcho {
	t.Helper()
	e := &upstreamEcho{}
	e.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		e.mu.Lock()
		e.path = r.URL.Path
		e.query = r.URL.RawQuery
		e.method = r.Method
		e.host = r.Host
		e.xfh = r.Header.Get("X-Forwarded-Host")
		e.userID = r.Header.Get("X-User-Id")
		e.body = string(body)
		e.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"path":             r.URL.Path,
			"raw_query":        r.URL.RawQuery,
			"host":             r.Host,
			"x_forwarded_host": r.Header.Get("X-Forwarded-Host"),
			"x_user_id":        r.Header.Get("X-User-Id"),
			"method":           r.Method,
			"body":             string(body),
		})
	}))
	t.Cleanup(e.Server.Close)
	return e
}

func (e *upstreamEcho) snapshot() (path, query, method, xfh, userID, body string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.path, e.query, e.method, e.xfh, e.userID, e.body
}

// upstreamHost 返回上游服务看到的 Host 头（应被改写为目标地址）。
func (e *upstreamEcho) upstreamHost() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.host
}

// newProxyServer 把 gin 引擎挂到真实 httptest.Server 上。
// 必须用真实服务器：httputil.ReverseProxy 会调用 CloseNotifier，
// 而 httptest.ResponseRecorder 不实现该接口（会 panic）。
func newProxyServer(t *testing.T, route ServiceRoute) *httptest.Server {
	t.Helper()
	r := gin.New()
	r.NoRoute(ProxyHandler(route, zap.NewNop()))
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	return srv
}

func doRequest(t *testing.T, srv *httptest.Server, method, path, body string, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, srv.URL+path, reader)
	if err != nil {
		t.Fatalf("构造请求失败: %v", err)
	}
	for k, v := range headers {
		if strings.EqualFold(k, "Host") {
			// net/http 的 Header 里写 "Host" 会被忽略（写请求时排除该键），
			// 只有 Request.Host 字段才会真正发出自定义 Host。
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("读响应失败: %v", err)
	}
	return resp, raw
}

func TestProxyHandlerPrefixRewrite(t *testing.T) {
	up := newUpstreamEcho(t)

	tests := []struct {
		name      string
		route     ServiceRoute
		reqPath   string
		wantPath  string
		wantQuery string
	}{
		{
			name:     "剥离前缀并拼接 rewrite",
			route:    ServiceRoute{Prefix: "/rbac", Target: up.URL, Rewrite: "/api"},
			reqPath:  "/rbac/login/access-token",
			wantPath: "/api/login/access-token",
		},
		{
			name:     "无 rewrite 仅剥离前缀",
			route:    ServiceRoute{Prefix: "/cicd", Target: up.URL},
			reqPath:  "/cicd/applications/1",
			wantPath: "/applications/1",
		},
		{
			name:     "rewrite 后子路径为空补斜杠",
			route:    ServiceRoute{Prefix: "/rbac", Target: up.URL, Rewrite: "/api"},
			reqPath:  "/rbac",
			wantPath: "/api/",
		},
		{
			name:     "无 rewrite 且仅前缀补斜杠",
			route:    ServiceRoute{Prefix: "/cicd", Target: up.URL},
			reqPath:  "/cicd",
			wantPath: "/",
		},
		{
			name:      "保留查询串",
			route:     ServiceRoute{Prefix: "/rbac", Target: up.URL, Rewrite: "/api"},
			reqPath:   "/rbac/users?current=0&size=20",
			wantPath:  "/api/users",
			wantQuery: "current=0&size=20",
		},
		{
			name:     "多级子路径",
			route:    ServiceRoute{Prefix: "/rbac", Target: up.URL, Rewrite: "/api"},
			reqPath:  "/rbac/admin/roles/9",
			wantPath: "/api/admin/roles/9",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := newProxyServer(t, tc.route)
			resp, raw := doRequest(t, srv, http.MethodGet, tc.reqPath, "", nil)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("状态码 = %d, want 200 (body=%s)", resp.StatusCode, raw)
			}
			path, query, _, _, _, _ := up.snapshot()
			if path != tc.wantPath {
				t.Fatalf("上游收到路径 = %q, want %q", path, tc.wantPath)
			}
			if query != tc.wantQuery {
				t.Fatalf("上游收到查询串 = %q, want %q", query, tc.wantQuery)
			}
		})
	}
}

func TestProxyHandlerForwardsMethodBodyAndHeaders(t *testing.T) {
	up := newUpstreamEcho(t)
	srv := newProxyServer(t, ServiceRoute{Prefix: "/rbac", Target: up.URL, Rewrite: "/api"})

	body := `{"username":"admin","password":"x"}`
	resp, raw := doRequest(t, srv, http.MethodPost, "/rbac/login/access-token", body, map[string]string{
		"Content-Type": "application/json",
		"X-User-Id":    "u-1",
		"Host":         "gateway.example.com",
	})

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("状态码 = %d, want 200 (body=%s)", resp.StatusCode, raw)
	}
	path, _, method, xfh, userID, gotBody := up.snapshot()
	if path != "/api/login/access-token" {
		t.Fatalf("上游路径 = %q", path)
	}
	if method != http.MethodPost {
		t.Fatalf("上游方法 = %q, want POST", method)
	}
	if gotBody != body {
		t.Fatalf("上游 body = %q, want %q", gotBody, body)
	}
	if userID != "u-1" {
		t.Fatalf("上游 X-User-Id = %q, want u-1（鉴权中间件注入的头应被保留）", userID)
	}
	// W2：X-Forwarded-Host 必须是客户端真实 Host，而不是被改写后的上游地址。
	// 上游据此拼回调地址/绝对 URL，写成上游 host 会把请求打回自己。
	if xfh != "gateway.example.com" {
		t.Fatalf("X-Forwarded-Host = %q, want gateway.example.com（客户端原始 Host）", xfh)
	}
	// req.Host 仍应被改写为上游地址，否则上游虚拟主机路由会失效。
	wantUpstreamHost := strings.TrimPrefix(up.URL, "http://")
	if got := up.upstreamHost(); got != wantUpstreamHost {
		t.Fatalf("上游 Host = %q, want %q", got, wantUpstreamHost)
	}
}

// W2 补充：客户端已经带了 X-Forwarded-Host（例如前面还有一层 SLB）时必须保留，
// 不能再覆盖成客户端 Host，否则链路信息丢失。
func TestProxyHandlerKeepsClientForwardedHost(t *testing.T) {
	up := newUpstreamEcho(t)
	srv := newProxyServer(t, ServiceRoute{Prefix: "/rbac", Target: up.URL, Rewrite: "/api"})

	resp, raw := doRequest(t, srv, http.MethodGet, "/rbac/users", "", map[string]string{
		"Host":             "gateway.example.com",
		"X-Forwarded-Host": "edge.example.com",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("状态码 = %d, want 200 (body=%s)", resp.StatusCode, raw)
	}
	_, _, _, xfh, _, _ := up.snapshot()
	if xfh != "edge.example.com" {
		t.Fatalf("X-Forwarded-Host = %q, want edge.example.com（已有值不应被覆盖）", xfh)
	}
}

func TestProxyHandlerUpstreamDown(t *testing.T) {
	// 先启动再关闭，拿到一个必然拒绝连接的地址
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := dead.URL
	dead.Close()

	srv := newProxyServer(t, ServiceRoute{Prefix: "/rbac", Target: deadURL, Rewrite: "/api"})
	resp, raw := doRequest(t, srv, http.MethodGet, "/rbac/groups", "", nil)

	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("状态码 = %d, want 502 (body=%s)", resp.StatusCode, raw)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
	var body struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("响应体不是合法 JSON: %v (%s)", err, raw)
	}
	if body.Code != 502 {
		t.Fatalf("响应 code = %d, want 502", body.Code)
	}
	if !strings.Contains(body.Message, "上游服务暂时不可用") {
		t.Fatalf("响应 message = %q", body.Message)
	}
}

func TestProxyHandlerInvalidTargetPanics(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("非法 target URL 应当 panic")
		}
	}()
	ProxyHandler(ServiceRoute{Prefix: "/x", Target: "://bad-url"}, zap.NewNop())
}
