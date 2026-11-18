package audit

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func newCtx(method, target, contentType, body string) *gin.Context {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.ContentLength = int64(len(body))
	c.Request = req
	return c
}

func TestCaptureBodyMasksSensitiveJSON(t *testing.T) {
	body := `{"username":"admin","password":"admin123","nested":{"api_key":"sk-xxx","keep":"v"},"list":[{"token":"t"}]}`
	c := newCtx("POST", "/rbac/login/access-token", "application/json", body)

	got, size := CaptureBody(c)
	if size != int64(len(body)) {
		t.Fatalf("字节数错了: %d", size)
	}
	for _, leaked := range []string{"admin123", "sk-xxx", `"t"`} {
		if strings.Contains(got, leaked) {
			t.Fatalf("敏感值没脱敏，出现 %q：%s", leaked, got)
		}
	}
	// 非敏感字段必须原样保留，否则审计就没用了
	if !strings.Contains(got, `"username":"admin"`) || !strings.Contains(got, `"keep":"v"`) {
		t.Fatalf("非敏感字段被误伤: %s", got)
	}
	if strings.Count(got, "[REDACTED]") != 3 {
		t.Fatalf("应脱敏 3 处（password/api_key/token），实际: %s", got)
	}
}

func TestCaptureBodyEmptySecretIsNotMasked(t *testing.T) {
	// 把空口令写成 [REDACTED] 会让人以为「真的传了口令」，读审计时会误判
	got, _ := CaptureBody(newCtx("POST", "/x", "application/json", `{"password":""}`))
	if strings.Contains(got, "[REDACTED]") {
		t.Fatalf("空值不应脱敏: %s", got)
	}
}

func TestCaptureBodyFormAndQuery(t *testing.T) {
	c := newCtx("POST", "/rbac/login/access-token", "application/x-www-form-urlencoded", "username=admin&password=secret123")
	got, _ := CaptureBody(c)
	if strings.Contains(got, "secret123") {
		t.Fatalf("表单口令没脱敏: %s", got)
	}
	if !strings.Contains(got, "username=admin") {
		t.Fatalf("表单用户名应保留: %s", got)
	}

	if got := RedactQuery("page=1&token=abc&size=20"); strings.Contains(got, "abc") {
		t.Fatalf("查询串里的 token 没脱敏: %s", got)
	}
}

func TestCaptureBodySkipsMultipartAndBinary(t *testing.T) {
	c := newCtx("POST", "/upload", "multipart/form-data; boundary=x", "binary-stuff")
	got, _ := CaptureBody(c)
	if strings.Contains(got, "binary-stuff") {
		t.Fatalf("上传内容不应入库: %s", got)
	}
	if !strings.Contains(got, "multipart/form-data") {
		t.Fatalf("应标注类型: %s", got)
	}

	got, _ = CaptureBody(newCtx("POST", "/img", "image/png", "PNGDATA"))
	if strings.Contains(got, "PNGDATA") {
		t.Fatalf("二进制内容不应入库: %s", got)
	}
}

func TestCaptureBodyRestoresRequestBody(t *testing.T) {
	// 这条最要紧：中间件读完 body 不还回去，反代转发会 502（已经踩过一次）
	body := `{"a":1}`
	c := newCtx("POST", "/x", "application/json", body)
	CaptureBody(c)

	buf := make([]byte, len(body))
	n, err := c.Request.Body.Read(buf)
	if err != nil && n != len(body) {
		t.Fatalf("body 没被还回去: n=%d err=%v", n, err)
	}
	if string(buf[:n]) != body {
		t.Fatalf("还回去的内容不一致: %q", string(buf[:n]))
	}
}

func TestCaptureBodyTruncatesHugeBody(t *testing.T) {
	huge := `{"data":"` + strings.Repeat("x", storedLimit*2) + `"}`
	c := newCtx("POST", "/x", "application/json", huge)
	got, size := CaptureBody(c)
	if len(got) > storedLimit+80 {
		t.Fatalf("落库文本过长: %d", len(got))
	}
	if !strings.Contains(got, "已截断") {
		t.Fatalf("截断应留下标记: ...%s", got[len(got)-40:])
	}
	if size != int64(len(huge)) {
		t.Fatalf("字节数应记原始大小: %d", size)
	}
}

func TestCaptureBodyIgnoresGET(t *testing.T) {
	got, size := CaptureBody(newCtx(http.MethodGet, "/rbac/roles", "", ""))
	if got != "" || size != 0 {
		t.Fatalf("GET 不该采集 body: %q %d", got, size)
	}
}
