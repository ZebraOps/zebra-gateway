package types

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func init() { gin.SetMode(gin.TestMode) }

func doRequest(t *testing.T, handler gin.HandlerFunc, method, path string) (int, map[string]any) {
	t.Helper()
	r := gin.New()
	r.Any("/*any", handler)
	req := httptest.NewRequest(method, path, nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应不是合法 JSON: %v (%s)", err, w.Body.String())
	}
	return w.Code, body
}

func TestSuccess(t *testing.T) {
	status, body := doRequest(t, func(c *gin.Context) {
		Success(c, gin.H{"id": 1})
	}, http.MethodGet, "/")

	if status != http.StatusOK {
		t.Fatalf("状态码 = %d, want 200", status)
	}
	if body["code"] != float64(200) {
		t.Fatalf("code = %v, want 200", body["code"])
	}
	if body["message"] != "success" {
		t.Fatalf("message = %v, want success", body["message"])
	}
	data, ok := body["data"].(map[string]any)
	if !ok || data["id"] != float64(1) {
		t.Fatalf("data = %v", body["data"])
	}
}

func TestErrorMapping(t *testing.T) {
	tests := []struct {
		name     string
		httpCode int
		code     int
		message  string
	}{
		{"400 参数错误", http.StatusBadRequest, 400, "参数错误"},
		{"401 未认证", http.StatusUnauthorized, 401, "无效的 Token"},
		{"403 权限不足", http.StatusForbidden, 403, "权限不足，无法访问该资源"},
		{"404 路由不存在", http.StatusNotFound, 404, "路由不存在"},
		{"500 服务器错误", http.StatusInternalServerError, 500, "boom"},
		{"502 上游不可用", http.StatusBadGateway, 502, "上游服务暂时不可用，请稍后重试"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			status, body := doRequest(t, func(c *gin.Context) {
				Error(c, tc.httpCode, tc.code, tc.message)
			}, http.MethodGet, "/")

			if status != tc.httpCode {
				t.Fatalf("HTTP 状态码 = %d, want %d", status, tc.httpCode)
			}
			if body["code"] != float64(tc.code) {
				t.Fatalf("响应 code = %v, want %d", body["code"], tc.code)
			}
			if body["message"] != tc.message {
				t.Fatalf("响应 message = %v, want %q", body["message"], tc.message)
			}
			if _, exists := body["data"]; exists {
				t.Fatalf("错误响应不应包含 data 字段: %v", body)
			}
		})
	}
}

func TestErrorAbortsChain(t *testing.T) {
	r := gin.New()
	reached := false
	r.GET("/x", func(c *gin.Context) {
		Error(c, http.StatusUnauthorized, 401, "stop")
	}, func(c *gin.Context) {
		reached = true
		c.JSON(http.StatusOK, gin.H{"code": 200})
	})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/x", nil))

	if w.Code != http.StatusUnauthorized {
		t.Fatalf("状态码 = %d, want 401", w.Code)
	}
	if reached {
		t.Fatal("Error 之后不应继续执行后续 handler（必须 Abort）")
	}
}

func TestContextKeys(t *testing.T) {
	if ContextUserID != ContextKey("userID") {
		t.Fatalf("ContextUserID = %q", string(ContextUserID))
	}
	if ContextUserName != ContextKey("userName") {
		t.Fatalf("ContextUserName = %q", string(ContextUserName))
	}
	if ContextUserID == ContextUserName {
		t.Fatal("Context 键不能重复")
	}
}
