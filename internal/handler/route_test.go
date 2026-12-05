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
	"time"

	"github.com/ZebraOps/zebra-gateway/internal/router"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	loggerpkg "gorm.io/gorm/logger"
)

// ─── 假 PostgreSQL 驱动：只验证「SQL 出错时映射成哪个状态码」 ───────────────────

const fakeDriverName = "zebra_fake_pg_handler"

const (
	fakeModeEmpty int32 = iota
	fakeModeError
	fakeModeNoRows
	fakeModeZeroAffected    // 写操作影响 0 行（模拟删除不存在的记录）
	fakeModeRow             // 查询返回一条完整记录（模拟记录存在）
	fakeModeRowThenQueryErr // 第 1 条查询返回记录，之后查询报错（模拟写库成功但热重载失败）
)

var (
	fakeModes   sync.Map // dsn -> *int32
	fakeCounts  sync.Map // dsn -> *int32，QueryContext 调用次数
	fakeCounter int32
)

// sampleRouteRows 构造一条完整的 service_routes 记录（旧值），列名与 gorm 默认命名一致。
func sampleRouteRows() *fakeRows {
	now := time.Now()
	return &fakeRows{
		columns: []string{
			"id", "created_at", "updated_at", "deleted_at",
			"prefix", "target", "rewrite", "description", "enabled",
		},
		rows: [][]driver.Value{{
			int64(1), now, now, nil,
			"/old-prefix", "http://old-upstream:4122", "", "旧描述", true,
		}},
	}
}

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

// querySeq 返回该连接的查询计数，用于「第 N 次查询后开始报错」这类场景。
func (c *fakeConn) querySeq() *int32 {
	v, _ := fakeCounts.LoadOrStore(c.dsn, new(int32))
	return v.(*int32)
}

func (c *fakeConn) QueryContext(_ context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
	mode := c.mode()
	if mode == fakeModeRowThenQueryErr {
		if atomic.AddInt32(c.querySeq(), 1) > 1 {
			return nil, errors.New("boom: reload query failed")
		}
		return sampleRouteRows(), nil
	}
	switch mode {
	case fakeModeError:
		return nil, errors.New("boom: query failed")
	case fakeModeNoRows:
		return nil, sql.ErrNoRows
	case fakeModeRow:
		return sampleRouteRows(), nil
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

type fakeRows struct {
	columns []string
	rows    [][]driver.Value
	next    int
}

func (r *fakeRows) Columns() []string {
	if r.columns == nil {
		return []string{"id"}
	}
	return r.columns
}
func (r *fakeRows) Close() error { return nil }
func (r *fakeRows) Next(dest []driver.Value) error {
	if r.next >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.next])
	r.next++
	return nil
}

// newTestServer 返回挂好所有管理接口的 gin 引擎，以及切换假 DB 行为的方法。
func newTestServer(t *testing.T) (*gin.Engine, func(int32)) {
	t.Helper()
	engine, setMode, _ := newTestServerWithLogs(t)
	return engine, setMode
}

// newTestServerWithLogs 额外返回捕获到的日志，用于断言「失败必须留痕」。
func newTestServerWithLogs(t *testing.T) (*gin.Engine, func(int32), *observer.ObservedLogs) {
	t.Helper()

	core, logs := observer.New(zapcore.DebugLevel)
	logger := zap.New(core)

	id := atomic.AddInt32(&fakeCounter, 1)
	dsn := fmt.Sprintf("fake-handler-%d", id)
	mode := new(int32)
	fakeModes.Store(dsn, mode)

	db, err := gorm.Open(postgres.New(postgres.Config{DriverName: fakeDriverName, DSN: dsn}), &gorm.Config{
		DisableAutomaticPing: true,
		Logger:               loggerpkg.Default.LogMode(loggerpkg.Silent),
	})
	if err != nil {
		t.Fatalf("打开假数据库失败: %v", err)
	}
	m, err := router.New(db, logger)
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

	return r, func(v int32) { atomic.StoreInt32(mode, v) }, logs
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
			name: "UpdateRoute 数据库错误 → 500（W3：DB 故障不能被伪装成 404）", method: "PUT", path: "/admin/routes/1", body: `{}`,
			mode: fakeModeError, wantStatus: 500, wantCode: 500, wantMsg: "boom",
		},
		{
			// W8：给不存在的路由改启用状态时，gorm 的 Update 只影响 0 行、不报错；
			// 只看 Error 会把「改了个不存在的路由」伪装成 success。
			name: "EnableRoute 路由不存在 → 404", method: "POST", path: "/admin/routes/12345/enable",
			mode: fakeModeZeroAffected, wantStatus: 404, wantCode: 404, wantMsg: "路由不存在",
		},
		{
			name: "DisableRoute 路由不存在 → 404", method: "POST", path: "/admin/routes/12345/disable",
			mode: fakeModeZeroAffected, wantStatus: 404, wantCode: 404, wantMsg: "路由不存在",
		},
		{
			// gorm 的「记录不存在」是「查询成功但 0 行」，由 gorm 转成 ErrRecordNotFound；
			// fakeModeEmpty 正是这种情形。
			name: "UpdateRoute 路由不存在 → 404", method: "PUT", path: "/admin/routes/1", body: `{}`,
			mode: fakeModeEmpty, wantStatus: 404, wantCode: 404, wantMsg: "路由不存在",
		},
		{
			// 驱动直接把 no rows 当错误抛出（不是 gorm.ErrRecordNotFound）时属于 DB 异常，
			// 不能被当成 404 掩盖掉。
			name: "UpdateRoute 驱动返回 no rows 错误 → 500", method: "PUT", path: "/admin/routes/1", body: `{}`,
			mode: fakeModeNoRows, wantStatus: 500, wantCode: 500, wantMsg: "no rows",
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
		{name: "EnableRoute 成功", method: "POST", path: "/admin/routes/1/enable"},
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

// W3：DB 故障（连接断/超时等）必须是 5xx，且必须留日志；
// 只有 gorm.ErrRecordNotFound 才是 404。
func TestUpdateRouteDBErrorMapsTo500AndLogs(t *testing.T) {
	engine, setMode, logs := newTestServerWithLogs(t)
	setMode(fakeModeError)

	status, resp, raw := call(t, engine, "PUT", "/admin/routes/1", `{"prefix":"/x"}`)
	if status != http.StatusInternalServerError || resp.Code != 500 {
		t.Fatalf("DB 故障应返回 500，实际 status=%d code=%d body=%s", status, resp.Code, raw)
	}
	if !strings.Contains(resp.Message, "boom") {
		t.Fatalf("响应 message 应带上真实错误，实际 %q", resp.Message)
	}
	if logs.FilterMessage("查询服务路由失败").Len() == 0 {
		t.Fatalf("DB 故障必须记录日志，实际日志: %v", logs.All())
	}
}

// W4：Updates(map) 不回填结构体，响应必须是更新后的值而不是旧值。
func TestUpdateRouteReturnsUpdatedFields(t *testing.T) {
	engine, setMode := newTestServer(t)
	setMode(fakeModeRow) // 库里已有 id=1 的旧记录

	body := `{"prefix":"/new-prefix","target":"http://new-upstream:9000","rewrite":"/api2","description":"新描述","enabled":false}`
	status, resp, raw := call(t, engine, "PUT", "/admin/routes/1", body)
	if status != http.StatusOK {
		t.Fatalf("状态码 = %d, want 200 (body=%s)", status, raw)
	}

	var got struct {
		ID          uint   `json:"ID"`
		Prefix      string `json:"prefix"`
		Target      string `json:"target"`
		Rewrite     string `json:"rewrite"`
		Description string `json:"description"`
		Enabled     bool   `json:"enabled"`
	}
	if err := json.Unmarshal(resp.Data, &got); err != nil {
		t.Fatalf("data 不是合法 JSON: %v (%s)", err, resp.Data)
	}

	if got.ID != 1 {
		t.Fatalf("响应 ID = %d, want 1（主键不能被清零）", got.ID)
	}
	if got.Prefix != "/new-prefix" {
		t.Fatalf("响应 prefix = %q, want /new-prefix（不能返回旧值 /old-prefix）", got.Prefix)
	}
	if got.Target != "http://new-upstream:9000" {
		t.Fatalf("响应 target = %q, want http://new-upstream:9000", got.Target)
	}
	if got.Rewrite != "/api2" {
		t.Fatalf("响应 rewrite = %q, want /api2", got.Rewrite)
	}
	if got.Description != "新描述" {
		t.Fatalf("响应 description = %q, want 新描述", got.Description)
	}
	if got.Enabled {
		t.Fatal("响应 enabled = true, want false（map 更新能写入零值，响应也要跟着变）")
	}
}

// W4：写库成功但热重载失败时，错误不能被吞掉——既要打日志，也要让调用方看到
// 「改了但没生效」，否则运维会以为路由已经切换。
func TestUpdateRouteReloadFailureSurfaced(t *testing.T) {
	engine, setMode, logs := newTestServerWithLogs(t)
	setMode(fakeModeRowThenQueryErr) // First 成功，随后 Reload 的查询报错

	status, resp, raw := call(t, engine, "PUT", "/admin/routes/1", `{"prefix":"/new-prefix"}`)
	if status != http.StatusInternalServerError || resp.Code != 500 {
		t.Fatalf("热重载失败应返回 500，实际 status=%d code=%d body=%s", status, resp.Code, raw)
	}
	if !strings.Contains(resp.Message, "热重载失败") {
		t.Fatalf("响应 message 应说明热重载失败，实际 %q", resp.Message)
	}
	if !strings.Contains(resp.Message, "boom: reload query failed") {
		t.Fatalf("响应 message 应带底层错误，实际 %q", resp.Message)
	}
	if logs.FilterMessage("路由热重载失败").Len() == 0 {
		t.Fatalf("热重载失败必须记录日志，实际日志: %v", logs.All())
	}
}

// W5：删除不存在的记录时 gorm 返回影响 0 行且无错误，应映射成 404 而不是 200 success。
func TestDeleteMissingRowReturnsNotFound(t *testing.T) {
	tests := []struct {
		name    string
		path    string
		wantMsg string
	}{
		{"DeleteRoute", "/admin/routes/12345", "路由不存在"},
		{"DeleteWhitelist", "/admin/whitelists/12345", "白名单不存在"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			engine, setMode := newTestServer(t)
			setMode(fakeModeZeroAffected)

			status, resp, raw := call(t, engine, "DELETE", tc.path, "")
			if status != http.StatusNotFound || resp.Code != 404 {
				t.Fatalf("删除不存在的记录应返回 404，实际 status=%d code=%d body=%s", status, resp.Code, raw)
			}
			if !strings.Contains(resp.Message, tc.wantMsg) {
				t.Fatalf("响应 message = %q, want 包含 %q", resp.Message, tc.wantMsg)
			}
			if strings.Contains(raw, `"success"`) {
				t.Fatalf("不应返回 success: %s", raw)
			}
		})
	}
}

// W8：启用/停用不存在的路由时，gorm 的 Update 只影响 0 行且不报错；
// 只看 Error 会把「改了个不存在的路由」伪装成 200 success，必须映射成 404。
func TestSetEnabledMissingRowReturnsNotFound(t *testing.T) {
	tests := []struct {
		name string
		path string
	}{
		{"EnableRoute", "/admin/routes/12345/enable"},
		{"DisableRoute", "/admin/routes/12345/disable"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			engine, setMode := newTestServer(t)
			setMode(fakeModeZeroAffected)

			status, resp, raw := call(t, engine, "POST", tc.path, "")
			if status != http.StatusNotFound || resp.Code != 404 {
				t.Fatalf("路由不存在应返回 404，实际 status=%d code=%d body=%s", status, resp.Code, raw)
			}
			if !strings.Contains(resp.Message, "路由不存在") {
				t.Fatalf("响应 message = %q, want 包含 路由不存在", resp.Message)
			}
			if strings.Contains(raw, `"success"`) {
				t.Fatalf("不应返回 success: %s", raw)
			}
		})
	}
}
