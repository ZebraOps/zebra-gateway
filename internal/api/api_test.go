package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func init() { gin.SetMode(gin.TestMode) }

func TestHealth(t *testing.T) {
	r := gin.New()
	r.GET("/health", Health)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/health", nil))

	if w.Code != http.StatusOK {
		t.Fatalf("状态码 = %d, want 200", w.Code)
	}
	var body struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Status  string `json:"status"`
			Service string `json:"service"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应不是合法 JSON: %v (%s)", err, w.Body.String())
	}
	if body.Code != 200 || body.Message != "success" {
		t.Fatalf("响应外层 = {code:%d, message:%q}", body.Code, body.Message)
	}
	if body.Data.Status != "ok" || body.Data.Service != "ZebraGateway" {
		t.Fatalf("data = %+v, want {ok ZebraGateway}", body.Data)
	}
}

func TestLoginStubReturnsOK(t *testing.T) {
	r := gin.New()
	r.POST("/rbac/login/access-token", Login)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/rbac/login/access-token", nil))

	if w.Code != http.StatusOK {
		t.Fatalf("状态码 = %d, want 200", w.Code)
	}
	if got := w.Body.String(); got != "null" {
		t.Fatalf("Login 占位实现 body = %q, want null", got)
	}
}
