package middleware

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ZebraOps/zebra-gateway/internal/rbac"
	"github.com/ZebraOps/zebra-gateway/internal/types"
	"github.com/ZebraOps/zebra-gateway/pkg/cache"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"go.uber.org/zap"
)

const authTestSecret = "unit-test-jwt-secret"

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(m.Run())
}

// ─── 纯函数：白名单匹配 ────────────────────────────────────────────────────────

func TestIsWhitelisted(t *testing.T) {
	tests := []struct {
		name   string
		entry  WhitelistEntry
		method string
		path   string
		want   bool
	}{
		{"精确匹配", WhitelistEntry{Method: "POST", Path: "/rbac/login/access-token"}, "POST", "/rbac/login/access-token", true},
		{"方法不匹配", WhitelistEntry{Method: "POST", Path: "/rbac/login/access-token"}, "GET", "/rbac/login/access-token", false},
		{"路径不匹配", WhitelistEntry{Method: "POST", Path: "/rbac/login/access-token"}, "POST", "/rbac/login", false},
		{"方法通配", WhitelistEntry{Method: "*", Path: "/health"}, "DELETE", "/health", true},
		{"方法大小写不敏感", WhitelistEntry{Method: "get", Path: "/health"}, "GET", "/health", true},
		{"前缀通配命中子路径", WhitelistEntry{Method: "GET", Path: "/swagger/*"}, "GET", "/swagger/index.html", true},
		{"前缀通配不命中同名前缀", WhitelistEntry{Method: "GET", Path: "/swagger/*"}, "GET", "/swaggerx", false},
		{"前缀通配不命中裸前缀", WhitelistEntry{Method: "GET", Path: "/swagger/*"}, "GET", "/swagger", false},
		{"空路径不匹配", WhitelistEntry{Method: "*", Path: "/health"}, "GET", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isWhitelisted(tc.entry, tc.method, tc.path); got != tc.want {
				t.Fatalf("isWhitelisted(%+v, %q, %q) = %v, want %v", tc.entry, tc.method, tc.path, got, tc.want)
			}
		})
	}
}

// ─── 纯函数：权限交集判断 ──────────────────────────────────────────────────────

func TestHasPermission(t *testing.T) {
	fn := func(method, uri string) types.RBACFunction { return types.RBACFunction{Method: method, URI: uri} }

	tests := []struct {
		name   string
		funcs  []types.RBACFunction
		method string
		path   string
		want   bool
	}{
		{"空权限列表", nil, "GET", "/rbac/groups", false},
		{"精确方法+路径命中", []types.RBACFunction{fn("GET", "/rbac/groups")}, "GET", "/rbac/groups", true},
		{"方法不符", []types.RBACFunction{fn("POST", "/rbac/groups")}, "GET", "/rbac/groups", false},
		{"方法大小写不敏感", []types.RBACFunction{fn("get", "/rbac/groups")}, "GET", "/rbac/groups", true},
		{"方法为空表示不限方法", []types.RBACFunction{fn("", "/rbac/groups")}, "DELETE", "/rbac/groups", true},
		{"方法为 * 表示不限方法", []types.RBACFunction{fn("*", "/rbac/groups")}, "PATCH", "/rbac/groups", true},
		{"路径前缀不匹配", []types.RBACFunction{fn("GET", "/rbac/groups")}, "GET", "/rbac/groups/1", false},
		{"前缀通配 /rbac/*", []types.RBACFunction{fn("GET", "/rbac/*")}, "GET", "/rbac/organizations/9", true},
		{"前缀通配不跨服务", []types.RBACFunction{fn("GET", "/rbac/*")}, "GET", "/cicd/applications", false},
		{"路径参数命中", []types.RBACFunction{fn("GET", "/rbac/roles/{role_id}")}, "GET", "/rbac/roles/5", true},
		{"路径参数段数不符", []types.RBACFunction{fn("GET", "/rbac/roles/{role_id}")}, "GET", "/rbac/roles/5/perms", false},
		{"路径参数字面段不符", []types.RBACFunction{fn("GET", "/rbac/roles/{role_id}")}, "GET", "/rbac/users/5", false},
		{"多个功能点任一命中", []types.RBACFunction{fn("GET", "/rbac/users"), fn("GET", "/rbac/groups")}, "GET", "/rbac/groups", true},
		{"查询串不属于路径", []types.RBACFunction{fn("GET", "/rbac/groups")}, "GET", "/rbac/groups?current=0", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := hasPermission(tc.funcs, tc.method, tc.path); got != tc.want {
				t.Fatalf("hasPermission(%+v, %q, %q) = %v, want %v", tc.funcs, tc.method, tc.path, got, tc.want)
			}
		})
	}
}

func TestMatchPathParams(t *testing.T) {
	tests := []struct {
		pattern, path string
		want          bool
	}{
		{"/rbac/roles/{role_id}", "/rbac/roles/5", true},
		{"/rbac/roles/{role_id}", "/rbac/roles/abc", true},
		{"/rbac/roles/{role_id}", "/rbac/roles", false},
		{"/rbac/{resource}/{id}", "/rbac/users/7", true},
		{"/rbac/{resource}/{id}", "/rbac/users", false},
		{"/rbac/groups", "/rbac/groups", false}, // 无 {} 占位符，交由调用方精确匹配
		{"{a}/{b}", "x/y", true},
		{"{a}/{b}", "x/y/z", false},
	}
	for _, tc := range tests {
		t.Run(tc.pattern+"→"+tc.path, func(t *testing.T) {
			if got := matchPathParams(tc.pattern, tc.path); got != tc.want {
				t.Fatalf("matchPathParams(%q, %q) = %v, want %v", tc.pattern, tc.path, got, tc.want)
			}
		})
	}
}

// ─── Auth 中间件 ──────────────────────────────────────────────────────────────

type fakeRBACServer struct {
	URL   string
	Calls int32

	mu       sync.Mutex
	lastAuth string
}

func newFakeRBACServer(t *testing.T, status int, body string) *fakeRBACServer {
	t.Helper()
	f := &fakeRBACServer{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&f.Calls, 1)
		f.mu.Lock()
		f.lastAuth = r.Header.Get("Authorization")
		f.mu.Unlock()
		if r.URL.Path != "/api/authorization" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if status != 0 {
			w.WriteHeader(status)
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	f.URL = srv.URL
	return f
}

func (f *fakeRBACServer) authHeader() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastAuth
}

func signToken(t *testing.T, secret string, claims jwt.MapClaims) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	s, err := tok.SignedString([]byte(secret))
	if err != nil {
		t.Fatalf("签名 token 失败: %v", err)
	}
	return s
}

func noneAlgToken(t *testing.T, claims jwt.MapClaims) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodNone, claims)
	s, err := tok.SignedString(jwt.UnsafeAllowNoneSignatureType)
	if err != nil {
		t.Fatalf("生成 alg=none token 失败: %v", err)
	}
	return s
}

func tamperPayload(t *testing.T, token string, claims jwt.MapClaims) string {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("token 段数异常: %d", len(parts))
	}
	raw, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("marshal claims 失败: %v", err)
	}
	return parts[0] + "." + base64.RawURLEncoding.EncodeToString(raw) + "." + parts[2]
}

func tamperSignature(t *testing.T, token string) string {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[2] == "" {
		t.Fatalf("token 结构异常: %q", token)
	}
	first := byte('A')
	if parts[2][0] == 'A' {
		first = 'B'
	}
	return parts[0] + "." + parts[1] + "." + string(first) + parts[2][1:]
}

func echoAuthHandler(c *gin.Context) {
	uid, _ := c.Get(string(types.ContextUserID))
	uname, _ := c.Get(string(types.ContextUserName))
	c.JSON(http.StatusOK, gin.H{
		"code":    200,
		"message": "success",
		"data": gin.H{
			"handler":       "reached",
			"x_user_id":     c.GetHeader("X-User-Id"),
			"x_user_name":   c.GetHeader("X-User-Name"),
			"ctx_user_id":   uid,
			"ctx_user_name": uname,
		},
	})
}

func newAuthEngine(t *testing.T, rbacURL string, whitelist []WhitelistEntry, dyn DynamicWhitelistChecker, ttl int) *gin.Engine {
	t.Helper()
	r := gin.New()
	r.Use(Auth(authTestSecret, rbac.New(rbacURL), cache.New(ttl), whitelist, zap.NewNop(), dyn, nil))
	r.Any("/*any", echoAuthHandler)
	return r
}

type authResponse struct {
	Code    int            `json:"code"`
	Message string         `json:"message"`
	Data    map[string]any `json:"data"`
}

func doAuthRequest(t *testing.T, engine *gin.Engine, method, path, authHeader string) (int, authResponse, string) {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	// 模拟客户端伪造身份头，Auth 必须清除
	req.Header.Set("X-User-Id", "forged-by-client")
	req.Header.Set("X-User-Name", "forged-by-client")

	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	var resp authResponse
	body := w.Body.String()
	if body != "" {
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("响应体不是合法 JSON: %v (%s)", err, body)
		}
	}
	return w.Code, resp, body
}

func TestAuthMiddleware(t *testing.T) {
	future := time.Now().Add(time.Hour).Unix()
	past := time.Now().Add(-2 * time.Hour).Unix()

	const (
		adminBody = `{"code":200,"message":"success","data":{"userId":1,"userName":"alice","permissions":{"all":true}}}`
		grantBody = `{"code":200,"message":"success","data":{"userId":2,"userName":"bob","permissions":{"all":false,"functions":[{"method":"GET","uri":"/rbac/groups"}]}}}`
	)

	validToken := signToken(t, authTestSecret, jwt.MapClaims{"sub": "u-1", "exp": future})

	tests := []struct {
		name         string
		method       string
		path         string
		header       string
		rawToken     string
		claims       jwt.MapClaims
		signWith     string
		whitelist    []WhitelistEntry
		rbacStatus   int
		rbacBody     string
		wantStatus   int
		wantCode     int
		wantMsg      string
		wantReach    bool
		wantUserID   string
		wantUserName string
		omitAuth     bool
		wantCalls    int
	}{
		{
			name: "缺少 Authorization 头", omitAuth: true, wantStatus: 401, wantCode: 401,
			wantMsg: "缺少 Authorization 请求头",
		},
		{
			name: "Authorization 不是 Bearer", header: "Token abc", wantStatus: 401, wantCode: 401,
			wantMsg: "Authorization 格式错误",
		},
		{
			name: "Authorization 缺少 token 部分", header: "Bearer", wantStatus: 401, wantCode: 401,
			wantMsg: "Authorization 格式错误",
		},
		{
			name: "Bearer 大小写不敏感但 token 非法", header: "bearer not-a-jwt", wantStatus: 401, wantCode: 401,
			wantMsg: "无效的 Token",
		},
		{
			name: "JWT 已过期", claims: jwt.MapClaims{"sub": "u-1", "exp": past},
			wantStatus: 401, wantCode: 401, wantMsg: "无效的 Token",
		},
		{
			name: "JWT 签名密钥不匹配", claims: jwt.MapClaims{"sub": "u-1", "exp": future}, signWith: "another-secret",
			wantStatus: 401, wantCode: 401, wantMsg: "无效的 Token",
		},
		{
			name: "JWT 载荷被篡改", rawToken: tamperPayload(t, validToken, jwt.MapClaims{"sub": "admin", "exp": future}),
			wantStatus: 401, wantCode: 401, wantMsg: "无效的 Token",
		},
		{
			name: "JWT 签名被篡改", rawToken: tamperSignature(t, validToken),
			wantStatus: 401, wantCode: 401, wantMsg: "无效的 Token",
		},
		{
			name: "拒绝 alg=none", rawToken: noneAlgToken(t, jwt.MapClaims{"sub": "u-1", "exp": future}),
			wantStatus: 401, wantCode: 401, wantMsg: "无效的 Token",
		},
		{
			name: "claims 缺少 sub", claims: jwt.MapClaims{"exp": future},
			wantStatus: 401, wantCode: 401, wantMsg: "Token 中缺少用户标识",
		},
		{
			name: "sub 不是字符串", claims: jwt.MapClaims{"sub": 123, "exp": future},
			wantStatus: 401, wantCode: 401, wantMsg: "Token 中缺少用户标识",
		},
		{
			name: "sub 为空字符串", claims: jwt.MapClaims{"sub": "", "exp": future},
			wantStatus: 401, wantCode: 401, wantMsg: "Token 中缺少用户标识",
		},
		{
			name: "超级管理员放行并注入身份", claims: jwt.MapClaims{"sub": "u-1", "exp": future},
			rbacBody: adminBody, wantStatus: 200, wantCode: 200, wantMsg: "success",
			wantReach: true, wantUserID: "u-1", wantUserName: "alice", wantCalls: 1,
		},
		{
			name: "精确权限放行", claims: jwt.MapClaims{"sub": "u-1", "exp": future},
			rbacBody: grantBody, wantStatus: 200, wantCode: 200, wantMsg: "success",
			wantReach: true, wantUserID: "u-1", wantUserName: "bob", wantCalls: 1,
		},
		{
			name: "方法不匹配拒绝", method: "POST", claims: jwt.MapClaims{"sub": "u-1", "exp": future},
			rbacBody: grantBody, wantStatus: 403, wantCode: 403, wantMsg: "权限不足", wantCalls: 1,
		},
		{
			name: "路径不匹配拒绝", path: "/rbac/users", claims: jwt.MapClaims{"sub": "u-1", "exp": future},
			rbacBody: grantBody, wantStatus: 403, wantCode: 403, wantMsg: "权限不足", wantCalls: 1,
		},
		{
			name: "前缀通配权限放行", path: "/rbac/organizations/3", claims: jwt.MapClaims{"sub": "u-1", "exp": future},
			rbacBody:   `{"code":200,"data":{"userName":"bob","permissions":{"all":false,"functions":[{"method":"GET","uri":"/rbac/*"}]}}}`,
			wantStatus: 200, wantCode: 200, wantReach: true, wantUserID: "u-1", wantUserName: "bob", wantCalls: 1,
		},
		{
			name: "路径参数权限放行", path: "/rbac/roles/5", claims: jwt.MapClaims{"sub": "u-1", "exp": future},
			rbacBody:   `{"code":200,"data":{"userName":"bob","permissions":{"all":false,"functions":[{"method":"GET","uri":"/rbac/roles/{role_id}"}]}}}`,
			wantStatus: 200, wantCode: 200, wantReach: true, wantUserID: "u-1", wantUserName: "bob", wantCalls: 1,
		},
		{
			name: "静态白名单精确路径放行", path: "/health",
			whitelist:  []WhitelistEntry{{Method: "GET", Path: "/health"}},
			wantStatus: 200, wantCode: 200, wantReach: true, wantCalls: 0,
		},
		{
			name: "静态白名单前缀通配放行", path: "/swagger/index.html",
			whitelist:  []WhitelistEntry{{Method: "GET", Path: "/swagger/*"}},
			wantStatus: 200, wantCode: 200, wantReach: true, wantCalls: 0,
		},
		{
			name: "带空白 token", header: "Bearer ", wantStatus: 401, wantCode: 401,
			wantMsg: "无效的 Token",
		},
		{
			name: "静态白名单方法不匹配", path: "/health", omitAuth: true,
			whitelist:  []WhitelistEntry{{Method: "POST", Path: "/health"}},
			wantStatus: 401, wantCode: 401, wantMsg: "缺少 Authorization 请求头", wantCalls: 0,
		},
		{
			name: "RBAC 返回 HTTP 500", claims: jwt.MapClaims{"sub": "u-1", "exp": future},
			rbacStatus: 500, rbacBody: "internal error",
			wantStatus: 401, wantCode: 401, wantMsg: "权限获取失败，请重新登录", wantCalls: 1,
		},
		{
			name: "RBAC 业务码非 200", claims: jwt.MapClaims{"sub": "u-1", "exp": future},
			rbacBody:   `{"code":500,"message":"internal","data":{}}`,
			wantStatus: 401, wantCode: 401, wantMsg: "权限获取失败，请重新登录", wantCalls: 1,
		},
		{
			name: "RBAC 返回非法 JSON", claims: jwt.MapClaims{"sub": "u-1", "exp": future},
			rbacBody:   `not-json`,
			wantStatus: 401, wantCode: 401, wantMsg: "权限获取失败，请重新登录", wantCalls: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rbacBody := tc.rbacBody
			if rbacBody == "" {
				rbacBody = adminBody
			}
			fake := newFakeRBACServer(t, tc.rbacStatus, rbacBody)
			engine := newAuthEngine(t, fake.URL, tc.whitelist, nil, 300)

			claims := tc.claims
			if claims == nil && tc.rawToken == "" {
				claims = jwt.MapClaims{"sub": "u-1", "exp": future}
			}
			secret := tc.signWith
			if secret == "" {
				secret = authTestSecret
			}
			token := tc.rawToken
			if token == "" {
				token = signToken(t, secret, claims)
			}
			header := tc.header
			if header == "" && !tc.omitAuth {
				header = "Bearer " + token
			}

			method := tc.method
			if method == "" {
				method = "GET"
			}
			path := tc.path
			if path == "" {
				path = "/rbac/groups"
			}

			status, resp, rawBody := doAuthRequest(t, engine, method, path, header)

			if status != tc.wantStatus {
				t.Fatalf("HTTP 状态码 = %d, want %d (body=%s)", status, tc.wantStatus, rawBody)
			}
			if resp.Code != tc.wantCode {
				t.Fatalf("响应 code = %d, want %d (body=%s)", resp.Code, tc.wantCode, rawBody)
			}
			if tc.wantMsg != "" && !strings.Contains(resp.Message, tc.wantMsg) {
				t.Fatalf("响应 message = %q, want 包含 %q", resp.Message, tc.wantMsg)
			}
			reached := resp.Data["handler"] == "reached"
			if reached != tc.wantReach {
				t.Fatalf("handler 被执行 = %v, want %v (body=%s)", reached, tc.wantReach, rawBody)
			}
			if tc.wantUserID != "" {
				if got := resp.Data["x_user_id"]; got != tc.wantUserID {
					t.Fatalf("X-User-Id = %v, want %q（客户端伪造的头必须被清除）", got, tc.wantUserID)
				}
				if got := resp.Data["ctx_user_id"]; got != tc.wantUserID {
					t.Fatalf("gin Context userID = %v, want %q", got, tc.wantUserID)
				}
			}
			if tc.wantUserName != "" {
				if got := resp.Data["x_user_name"]; got != tc.wantUserName {
					t.Fatalf("X-User-Name = %v, want %q", got, tc.wantUserName)
				}
				if got := resp.Data["ctx_user_name"]; got != tc.wantUserName {
					t.Fatalf("gin Context userName = %v, want %q", got, tc.wantUserName)
				}
			}
			if tc.wantCalls >= 0 {
				if got := atomic.LoadInt32(&fake.Calls); int(got) != tc.wantCalls {
					t.Fatalf("RBAC 调用次数 = %d, want %d", got, tc.wantCalls)
				}
			}
		})
	}
}

func TestAuthSendsTokenToRBAC(t *testing.T) {
	future := time.Now().Add(time.Hour).Unix()
	token := signToken(t, authTestSecret, jwt.MapClaims{"sub": "u-9", "exp": future})
	fake := newFakeRBACServer(t, 0, `{"code":200,"data":{"userName":"carol","permissions":{"all":true}}}`)
	engine := newAuthEngine(t, fake.URL, nil, nil, 300)

	status, _, body := doAuthRequest(t, engine, "GET", "/rbac/groups", "Bearer "+token)
	if status != 200 {
		t.Fatalf("状态码 = %d, want 200 (body=%s)", status, body)
	}
	if got, want := fake.authHeader(), "Bearer "+token; got != want {
		t.Fatalf("转发给 RBAC 的 Authorization = %q, want %q", got, want)
	}
}

func TestAuthPermissionCacheHit(t *testing.T) {
	future := time.Now().Add(time.Hour).Unix()
	token := signToken(t, authTestSecret, jwt.MapClaims{"sub": "u-cache", "exp": future})
	fake := newFakeRBACServer(t, 0, `{"code":200,"data":{"userName":"dave","permissions":{"all":true}}}`)
	engine := newAuthEngine(t, fake.URL, nil, nil, 300)

	for i := 0; i < 3; i++ {
		status, _, body := doAuthRequest(t, engine, "GET", "/rbac/groups", "Bearer "+token)
		if status != 200 {
			t.Fatalf("第 %d 次请求状态码 = %d, want 200 (body=%s)", i+1, status, body)
		}
	}
	if got := atomic.LoadInt32(&fake.Calls); got != 1 {
		t.Fatalf("权限缓存生效后 RBAC 调用次数 = %d, want 1", got)
	}
}

func TestAuthPermissionCacheExpiry(t *testing.T) {
	future := time.Now().Add(time.Hour).Unix()
	token := signToken(t, authTestSecret, jwt.MapClaims{"sub": "u-expire", "exp": future})
	fake := newFakeRBACServer(t, 0, `{"code":200,"data":{"userName":"erin","permissions":{"all":true}}}`)
	engine := newAuthEngine(t, fake.URL, nil, nil, 1) // TTL 1 秒

	if status, _, body := doAuthRequest(t, engine, "GET", "/rbac/groups", "Bearer "+token); status != 200 {
		t.Fatalf("首次请求状态码 = %d (body=%s)", status, body)
	}
	time.Sleep(1100 * time.Millisecond)
	if status, _, body := doAuthRequest(t, engine, "GET", "/rbac/groups", "Bearer "+token); status != 200 {
		t.Fatalf("缓存过期后请求状态码 = %d (body=%s)", status, body)
	}
	if got := atomic.LoadInt32(&fake.Calls); got != 2 {
		t.Fatalf("缓存过期后 RBAC 调用次数 = %d, want 2", got)
	}
}

// ─── 动态白名单 ───────────────────────────────────────────────────────────────

type fakeDynWhitelist struct {
	allow  bool
	called int32
	mu     sync.Mutex
	method string
	path   string
}

func (f *fakeDynWhitelist) IsWhitelisted(method, path string) bool {
	atomic.AddInt32(&f.called, 1)
	f.mu.Lock()
	f.method, f.path = method, path
	f.mu.Unlock()
	return f.allow
}

func TestAuthDynamicWhitelist(t *testing.T) {
	tests := []struct {
		name       string
		allow      bool
		header     string
		wantStatus int
		wantReach  bool
	}{
		{name: "动态白名单命中直接放行", allow: true, wantStatus: 200, wantReach: true},
		{name: "动态白名单未命中继续鉴权", allow: false, wantStatus: 401},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fake := newFakeRBACServer(t, 0, `{"code":200,"data":{"permissions":{"all":true}}}`)
			dyn := &fakeDynWhitelist{allow: tc.allow}
			engine := newAuthEngine(t, fake.URL, nil, dyn, 300)

			status, resp, body := doAuthRequest(t, engine, "POST", "/rbac/login/access-token", tc.header)
			if status != tc.wantStatus {
				t.Fatalf("状态码 = %d, want %d (body=%s)", status, tc.wantStatus, body)
			}
			if reached := resp.Data["handler"] == "reached"; reached != tc.wantReach {
				t.Fatalf("handler 执行 = %v, want %v", reached, tc.wantReach)
			}
			if got := atomic.LoadInt32(&dyn.called); got != 1 {
				t.Fatalf("动态白名单检查次数 = %d, want 1", got)
			}
			dyn.mu.Lock()
			defer dyn.mu.Unlock()
			if dyn.method != "POST" || dyn.path != "/rbac/login/access-token" {
				t.Fatalf("动态白名单收到 (%s, %s), want (POST, /rbac/login/access-token)", dyn.method, dyn.path)
			}
		})
	}
}

func TestAuthDynamicWhitelistNotConsultedWhenStaticHit(t *testing.T) {
	dyn := &fakeDynWhitelist{allow: true}
	fake := newFakeRBACServer(t, 0, `{"code":200,"data":{"permissions":{"all":true}}}`)
	engine := newAuthEngine(t, fake.URL, []WhitelistEntry{{Method: "GET", Path: "/health"}}, dyn, 300)

	if status, _, body := doAuthRequest(t, engine, "GET", "/health", ""); status != 200 {
		t.Fatalf("状态码 = %d, want 200 (body=%s)", status, body)
	}
	if got := atomic.LoadInt32(&dyn.called); got != 0 {
		t.Fatalf("静态白名单命中后不应再查动态白名单，实际调用 %d 次", got)
	}
}

func TestAuthBlocksPathTraversalAndStripsScopeHeaders(t *testing.T) {
	future := time.Now().Add(time.Hour).Unix()
	token := signToken(t, authTestSecret, jwt.MapClaims{"sub": "u-low", "exp": future})
	fake := newFakeRBACServer(t, 0, `{"code":200,"data":{"userName":"low","permissions":{"all":false,"functions":[]}}}`)
	whitelist := []WhitelistEntry{{Method: "GET", Path: "/health"}}
	r := gin.New()
	r.Use(Auth(authTestSecret, rbac.New(fake.URL), cache.New(300), whitelist, zap.NewNop(), nil, nil))
	r.Any("/*any", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"code": 200,
			"data": gin.H{
				"handler":     "reached",
				"repos":       c.GetHeader("X-Allowed-Repos"),
				"collections": c.GetHeader("X-Allowed-Collections"),
			},
		})
	})

	// 1. 路径穿越绕过 /rbac/users/me/ 必须被拦截
	for _, bad := range []string{
		"/rbac/users/me/../../users",
		"/rbac/users/me/%2e%2e/%2e%2e/users",
		"/swagger/../admin/routes",
	} {
		req := httptest.NewRequest("GET", bad, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("穿越路径 %q 应返回 400，实际 %d (%s)", bad, w.Code, w.Body.String())
		}
	}

	// 2. 白名单请求中客户端伪造的 X-Allowed-Repos / X-Allowed-Collections 必须被清洗
	req := httptest.NewRequest("GET", "/health", nil)
	req.Header.Set("X-Allowed-Repos", "*")
	req.Header.Set("X-Allowed-Collections", "*")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("/health 应返回 200，实际 %d", w.Code)
	}
	var resp authResponse
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Data["repos"] != "" || resp.Data["collections"] != "" {
		t.Fatalf("伪造的范围头未被清除: %+v", resp.Data)
	}
}
