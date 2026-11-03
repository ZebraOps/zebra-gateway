package handler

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
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ZebraOps/ZebraGateway/internal/router"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// ─── 假 PostgreSQL 驱动：只验证「SQL 出错时映射成哪个状态码」 ───────────────────

const fakeDriverName = "zebra_fake_pg_handler"

const (
	fakeModeEmpty int32 = iota
	fakeModeError
	fakeModeNoRows
	fakeModeZeroAffected // 写操作影响 0 行（模拟删除不存在的记录）
)

var (
	fakeModes   sync.Map // dsn -> *int32
	fakeCounter int32
)

func init() { sql.Register(fakeDriverName, fakeDriver{}) }

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(m.Run())
}

type fakeDriver struct{}

func (fakeDriver) Open(dsn string) (driver.Conn, error) { return &fakeConn{dsn: dsn}, nil }

type fakeConn struct{ dsn string }

func (c *fakeConn) Prepare(query string) (driver.Stmt, error) { return &fakeStmt{}, nil }
func (c *fakeConn) Close() error                              { return nil }
func (c *fakeConn) Begin() (driver.Tx, error)                 { return fakeTx{}, nil }

type fakeTx struct{}

func (fakeTx) Commit() error   { return nil }
func (fakeTx) Rollback() error { return nil }

func (c *fakeConn) mode() int32 {
	if v, ok := fakeModes.Load(c.dsn); ok {
		return atomic.LoadInt32(v.(*int32))
	}
	return fakeModeEmpty
}

func (c *fakeConn) QueryContext(_ context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
	switch c.mode() {
	case fakeModeError:
		return nil, errors.New("boom: query failed")
	case fakeModeNoRows:
		return nil, sql.ErrNoRows
	}
	return &fakeRows{}, nil
}

func (c *fakeConn) ExecContext(_ context.Context, _ string, _ []driver.NamedValue) (driver.Result, error) {
	switch c.mode() {
	case fakeModeError:
		return nil, errors.New("boom: exec failed")
	case fakeModeZeroAffected:
		return driver.RowsAffected(0), nil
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

func (*fakeRows) Columns() []string         { return []string{"id"} }
func (*fakeRows) Close() error              { return nil }
func (*fakeRows) Next([]driver.Value) error { return io.EOF }

// newTestServer 返回挂好所有管理接口的 gin 引擎，以及切换假 DB 行为的方法。
func newTestServer(t *testing.T) (*gin.Engine, func(int32)) {
	t.Helper()

	id := atomic.AddInt32(&fakeCounter, 1)
	dsn := fmt.Sprintf("fake-handler-%d", id)
	mode := new(int32)
	fakeModes.Store(dsn, mode)

	db, err := gorm.Open(postgres.New(postgres.Config{DriverName: fakeDriverName, DSN: dsn}), &gorm.Config{
		DisableAutomaticPing: true,
		Logger:               logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("打开假数据库失败: %v", err)
	}
	m, err := router.New(db, zap.NewNop())
	if err != nil {
		t.Fatalf("创建路由管理器失败: %v", err)
	}

	h := NewRouteHandler(m)
	r := gin.New()
	r.GET("/admin/routes", h.ListRoutes)
	r.POST("/admin/routes", h.CreateRoute)
	r.POST("/admin/routes/reload", h.ReloadRoutes)
	r.PUT("/admin/routes/:id", h.UpdateRoute)
	r.DELETE("/admin/routes/:id", h.DeleteRoute)
	r.POST("/admin/routes/:id/enable", h.EnableRoute)
	r.POST("/admin/routes/:id/disable", h.DisableRoute)
	r.GET("/admin/whitelists", h.ListWhitelists)
	r.POST("/admin/whitelists", h.CreateWhitelist)
	r.DELETE("/admin/whitelists/:id", h.DeleteWhitelist)

	return r, func(v int32) { atomic.StoreInt32(mode, v) }
}

type apiResponse struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func call(t *testing.T, engine *gin.Engine, method, path, body string) (int, apiResponse, string) {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	var resp apiResponse
	raw := w.Body.String()
	if raw != "" {
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("响应不是合法 JSON: %v (%s)", err, raw)
		}
	}
	return w.Code, resp, raw
}

func TestRouteHandlerErrorMapping(t *testing.T) {
	tests := []struct {
		name       string
		method     string
		path       string
		body       string
		mode       int32
		wantStatus int
		wantCode   int
		wantMsg    string
	}{
		{
			name: "UpdateRoute 非法 ID → 400", method: "PUT", path: "/admin/routes/abc", body: `{}`,
			mode: fakeModeEmpty, wantStatus: 400, wantCode: 400, wantMsg: "无效的路由 ID",
		},
		{
			name: "DeleteRoute 非法 ID → 400", method: "DELETE", path: "/admin/routes/abc",
			mode: fakeModeEmpty, wantStatus: 400, wantCode: 400, wantMsg: "无效的路由 ID",
		},
		{
			name: "EnableRoute 非法 ID → 400", method: "POST", path: "/admin/routes/abc/enable",
			mode: fakeModeEmpty, wantStatus: 400, wantCode: 400, wantMsg: "无效的路由 ID",
		},
		{
			name: "DisableRoute 非法 ID → 400", method: "POST", path: "/admin/routes/0x10/disable",
			mode: fakeModeEmpty, wantStatus: 400, wantCode: 400, wantMsg: "无效的路由 ID",
		},
		{
			name: "DeleteWhitelist 非法 ID → 400", method: "DELETE", path: "/admin/whitelists/abc",
			mode: fakeModeEmpty, wantStatus: 400, wantCode: 400, wantMsg: "无效的白名单 ID",
		},
		{
			name: "CreateRoute 非法 JSON → 400", method: "POST", path: "/admin/routes", body: `{"prefix":`,
			mode: fakeModeEmpty, wantStatus: 400, wantCode: 400,
		},
		{
			name: "CreateRoute 缺少必填字段 → 400", method: "POST", path: "/admin/routes",
			body: `{"target":"http://127.0.0.1:1"}`,
			mode: fakeModeEmpty, wantStatus: 400, wantCode: 400, wantMsg: "Prefix",
		},
		{
			name: "CreateWhitelist 缺少必填字段 → 400", method: "POST", path: "/admin/whitelists",
			body: `{"path":"/login"}`,
			mode: fakeModeEmpty, wantStatus: 400, wantCode: 400, wantMsg: "Method",
		},
		{
			name: "ListRoutes 数据库错误 → 500", method: "GET", path: "/admin/routes",
			mode: fakeModeError, wantStatus: 500, wantCode: 500, wantMsg: "boom",
		},
		{
			name: "ListWhitelists 数据库错误 → 500", method: "GET", path: "/admin/whitelists",
			mode: fakeModeError, wantStatus: 500, wantCode: 500, wantMsg: "boom",
		},
		{
			name: "DeleteRoute 数据库错误 → 500", method: "DELETE", path: "/admin/routes/1",
			mode: fakeModeError, wantStatus: 500, wantCode: 500, wantMsg: "boom",
		},
		{
			name: "DeleteWhitelist 数据库错误 → 500", method: "DELETE", path: "/admin/whitelists/1",
			mode: fakeModeError, wantStatus: 500, wantCode: 500, wantMsg: "boom",
		},
		{
			name: "ReloadRoutes 数据库错误 → 500", method: "POST", path: "/admin/routes/reload",
			mode: fakeModeError, wantStatus: 500, wantCode: 500, wantMsg: "查询服务路由失败",
		},
		{
			name: "UpdateRoute 数据库错误 → 404（缺陷：应为 500）", method: "PUT", path: "/admin/routes/1", body: `{}`,
			mode: fakeModeError, wantStatus: 404, wantCode: 404, wantMsg: "路由不存在",
		},
		{
			name: "UpdateRoute 路由不存在 → 404", method: "PUT", path: "/admin/routes/1", body: `{}`,
			mode: fakeModeNoRows, wantStatus: 404, wantCode: 404, wantMsg: "路由不存在",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			engine, setMode := newTestServer(t)
			setMode(tc.mode)

			status, resp, raw := call(t, engine, tc.method, tc.path, tc.body)
			if status != tc.wantStatus {
				t.Fatalf("HTTP 状态码 = %d, want %d (body=%s)", status, tc.wantStatus, raw)
			}
			if resp.Code != tc.wantCode {
				t.Fatalf("响应 code = %d, want %d (body=%s)", resp.Code, tc.wantCode, raw)
			}
			if tc.wantMsg != "" && !strings.Contains(resp.Message, tc.wantMsg) {
				t.Fatalf("响应 message = %q, want 包含 %q", resp.Message, tc.wantMsg)
			}
		})
	}
}

func TestRouteHandlerSuccessMapping(t *testing.T) {
	tests := []struct {
		name       string
		method     string
		path       string
		body       string
		wantFields []string
	}{
		{name: "ListRoutes 成功", method: "GET", path: "/admin/routes", wantFields: []string{"code", "message"}},
		{name: "ListWhitelists 成功", method: "GET", path: "/admin/whitelists", wantFields: []string{"code", "message"}},
		{name: "ReloadRoutes 成功", method: "POST", path: "/admin/routes/reload", wantFields: []string{"message"}},
		{name: "DeleteRoute 成功", method: "DELETE", path: "/admin/routes/999"},
		{name: "DeleteWhitelist 成功", method: "DELETE", path: "/admin/whitelists/999"},
		{name: "DisableRoute 成功", method: "POST", path: "/admin/routes/1/disable"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			engine, setMode := newTestServer(t)
			setMode(fakeModeEmpty)

			status, resp, raw := call(t, engine, tc.method, tc.path, tc.body)
			if status != http.StatusOK {
				t.Fatalf("HTTP 状态码 = %d, want 200 (body=%s)", status, raw)
			}
			if resp.Code != 200 {
				t.Fatalf("响应 code = %d, want 200 (body=%s)", resp.Code, raw)
			}
			if resp.Message != "success" {
				t.Fatalf("响应 message = %q, want success", resp.Message)
			}
			for _, field := range tc.wantFields {
				if !strings.Contains(raw, `"`+field+`"`) {
					t.Fatalf("响应缺少字段 %q: %s", field, raw)
				}
			}
		})
	}
}

func TestReloadRoutesResponsePayload(t *testing.T) {
	engine, setMode := newTestServer(t)
	setMode(fakeModeEmpty)

	status, resp, raw := call(t, engine, "POST", "/admin/routes/reload", "")
	if status != 200 {
		t.Fatalf("状态码 = %d (body=%s)", status, raw)
	}
	var data struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		t.Fatalf("data 不是合法 JSON: %v (%s)", err, resp.Data)
	}
	if data.Message != "路由重载成功" {
		t.Fatalf("data.message = %q, want 路由重载成功", data.Message)
	}
}

// 已知缺陷（见交付报告）：Delete/Update 不检查 RowsAffected，
// 删除不存在的记录也返回 200 success。正确行为应为 404。
func TestDeleteMissingRowReturnsOK(t *testing.T) {
	tests := []struct {
		name string
		path string
	}{
		{"DeleteRoute", "/admin/routes/12345"},
		{"DeleteWhitelist", "/admin/whitelists/12345"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			engine, setMode := newTestServer(t)
			setMode(fakeModeZeroAffected)

			status, resp, raw := call(t, engine, "DELETE", tc.path, "")
			if status != http.StatusOK || resp.Code != 200 {
				t.Fatalf("当前实现应返回 200（缺陷），实际 status=%d code=%d body=%s", status, resp.Code, raw)
			}
			if !strings.Contains(raw, `"success"`) {
				t.Fatalf("响应体异常: %s", raw)
			}
		})
	}
}
