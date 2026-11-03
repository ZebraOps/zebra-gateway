package rbac

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type capturedRequest struct {
	mu     sync.Mutex
	path   string
	auth   string
	method string
}

func (c *capturedRequest) snapshot() (path, auth, method string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.path, c.auth, c.method
}

func newFakeRBAC(t *testing.T, status int, body string) (*httptest.Server, *capturedRequest) {
	t.Helper()
	captured := &capturedRequest{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured.mu.Lock()
		captured.path, captured.auth, captured.method = r.URL.Path, r.Header.Get("Authorization"), r.Method
		captured.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, captured
}

func TestGetAuthorizationSuccess(t *testing.T) {
	body := `{
		"code": 200,
		"message": "success",
		"data": {
			"userId": 7,
			"userName": "alice",
			"email": "alice@example.com",
			"permissions": {
				"all": false,
				"functions": [{"method":"GET","uri":"/rbac/groups"},{"method":"POST","uri":"/rbac/groups"}],
				"components": {"rbac":true}
			}
		}
	}`
	srv, captured := newFakeRBAC(t, http.StatusOK, body)
	client := New(srv.URL)

	data, err := client.GetAuthorization("jwt-token-abc")
	if err != nil {
		t.Fatalf("GetAuthorization 返回错误: %v", err)
	}
	if data.UserName != "alice" || data.Email != "alice@example.com" {
		t.Fatalf("解析出的用户信息 = %+v", data)
	}
	if data.Permissions.All {
		t.Fatal("permissions.all 应为 false")
	}
	if len(data.Permissions.Functions) != 2 || data.Permissions.Functions[0].URI != "/rbac/groups" {
		t.Fatalf("functions = %+v", data.Permissions.Functions)
	}
	if !data.Permissions.Components["rbac"] {
		t.Fatalf("components = %+v", data.Permissions.Components)
	}

	path, auth, method := captured.snapshot()
	if path != "/api/authorization" {
		t.Fatalf("请求路径 = %q, want /api/authorization", path)
	}
	if method != http.MethodGet {
		t.Fatalf("请求方法 = %q, want GET", method)
	}
	if auth != "Bearer jwt-token-abc" {
		t.Fatalf("Authorization = %q, want Bearer jwt-token-abc", auth)
	}
}

func TestGetAuthorizationErrors(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		wantErr string
	}{
		{"HTTP 500", http.StatusInternalServerError, `{"code":500,"message":"internal"}`, "HTTP 500"},
		{"HTTP 401", http.StatusUnauthorized, `{"code":401,"message":"unauthorized"}`, "HTTP 401"},
		{"业务码非 200", http.StatusOK, `{"code":401,"message":"token expired","data":{}}`, "code=401"},
		{"响应非 JSON", http.StatusOK, `<html>oops</html>`, "unmarshal response"},
		{"空响应体", http.StatusOK, ``, "unmarshal response"},
		{"data 为空对象仍可解析", http.StatusOK, `{"code":200}`, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := newFakeRBAC(t, tc.status, tc.body)
			data, err := New(srv.URL).GetAuthorization("t")
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("不应返回错误: %v", err)
				}
				if data == nil {
					t.Fatal("data 不应为 nil")
				}
				return
			}
			if err == nil {
				t.Fatal("应返回错误")
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("错误信息 = %q, want 包含 %q", err.Error(), tc.wantErr)
			}
		})
	}
}

func TestGetAuthorizationConnectionRefused(t *testing.T) {
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := dead.URL
	dead.Close()

	_, err := New(url).GetAuthorization("t")
	if err == nil {
		t.Fatal("上游不可用时应返回错误")
	}
	if !strings.Contains(err.Error(), "do request") {
		t.Fatalf("错误信息 = %q, want 包含 do request", err.Error())
	}
}

func TestBaseURLUpdate(t *testing.T) {
	first, _ := newFakeRBAC(t, http.StatusOK, `{"code":200,"data":{"userName":"first"}}`)
	second, secondCaptured := newFakeRBAC(t, http.StatusOK, `{"code":200,"data":{"userName":"second"}}`)

	client := New(first.URL)
	if got := client.GetBaseURL(); got != first.URL {
		t.Fatalf("GetBaseURL() = %q, want %q", got, first.URL)
	}

	client.UpdateBaseURL(second.URL)
	if got := client.GetBaseURL(); got != second.URL {
		t.Fatalf("UpdateBaseURL 后 GetBaseURL() = %q, want %q", got, second.URL)
	}

	data, err := client.GetAuthorization("t")
	if err != nil {
		t.Fatalf("GetAuthorization 返回错误: %v", err)
	}
	if data.UserName != "second" {
		t.Fatalf("请求未切换到新地址，userName = %q", data.UserName)
	}
	secondCaptured.mu.Lock()
	defer secondCaptured.mu.Unlock()
	if secondCaptured.path != "/api/authorization" {
		t.Fatalf("新地址未收到请求")
	}
}

func TestGetAuthorizationIgnoresResponseEnvelopeMessage(t *testing.T) {
	// 回归：成功响应中的 message 不影响 data 解析
	srv, _ := newFakeRBAC(t, http.StatusOK, `{"code":200,"message":"ok","data":{"permissions":{"all":true}}}`)
	data, err := New(srv.URL).GetAuthorization("t")
	if err != nil {
		t.Fatalf("不应返回错误: %v", err)
	}
	if !data.Permissions.All {
		t.Fatalf("permissions.all 应为 true: %+v", data.Permissions)
	}
	raw, _ := json.Marshal(data.Permissions)
	if !strings.Contains(string(raw), `"all":true`) {
		t.Fatalf("序列化结果异常: %s", raw)
	}
}
