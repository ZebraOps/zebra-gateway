// 请求体采集：审计要看「改了什么」，光有路径和状态码不够。
//
// 但这东西一旦做错就是安全事故，所以三条硬规矩：
//  1. **按键名脱敏**，不靠人工判断哪些字段敏感：password/token/secret/api_key/
//     authorization/cookie/private_key/kubeconfig… 一律替换成 [REDACTED]。
//     宁可多脱敏（少一条线索）也不能漏一次口令。
//  2. **不读大包、不读文件**：超过 bodyLimit 或 multipart 上传只记字节数，
//     否则一次传镜像/上传 kubeconfig 就能把网关内存吃光。
//  3. **必须把 body 还回去**：中间件读完要重建成可读流，否则反向代理转发时
//     ContentLength 与实际长度不符，请求直接 502（这个坑已经踩过一次）。
package audit

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

// bodyLimit 单个请求最多采集多少字节。超过就不读，只记长度。
const bodyLimit = 64 << 10 // 64KB

// storedLimit 落库字符串上限，防止一个超长 JSON 把审计表撑爆
const storedLimit = 8000

// sensitiveKeys 键名命中即脱敏（大小写不敏感，包含匹配）
var sensitiveKeys = []string{
	"password", "passwd", "pwd",
	"token", "authorization", "cookie", "session", "jwt",
	"secret", "private_key", "privatekey", "ssh_key", "id_rsa",
	"api_key", "apikey", "api-key", "access_key", "credential",
	"kubeconfig", "certificate", "client_secret",
}

func isSensitiveKey(k string) bool {
	low := strings.ToLower(k)
	for _, s := range sensitiveKeys {
		if strings.Contains(low, s) {
			return true
		}
	}
	return false
}

// CaptureBody 采集请求体：返回（脱敏后的文本，原始字节数）。
//
// 调用后 c.Request.Body 会被替换成等价的可读流，后续 handler/反代不受影响。
func CaptureBody(c *gin.Context) (string, int64) {
	if c.Request.Body == nil || c.Request.Method == http.MethodGet || c.Request.Method == http.MethodHead {
		return "", 0
	}

	ct := c.ContentType()
	// 文件上传、二进制流：不读内容，只记大小。审计关心的是「谁调了接口」，
	// 而不是把用户传的镜像存一份到日志表里。
	if strings.HasPrefix(ct, "multipart/") || isBinaryContentType(ct) {
		return "[" + ct + ", 未记录内容]", c.Request.ContentLength
	}

	// 只读前 bodyLimit 字节：超出部分原样接回去，交给下游
	var head []byte
	if c.Request.ContentLength > 0 && c.Request.ContentLength <= bodyLimit {
		head, _ = io.ReadAll(c.Request.Body)
		c.Request.Body = io.NopCloser(bytes.NewReader(head))
	} else {
		head, _ = io.ReadAll(io.LimitReader(c.Request.Body, bodyLimit))
		c.Request.Body = io.NopCloser(io.MultiReader(bytes.NewReader(head), c.Request.Body))
	}
	size := c.Request.ContentLength
	if size <= 0 {
		size = int64(len(head))
	}
	if len(head) == 0 {
		return "", size
	}

	text := renderBody(head, ct)
	if trimmed := strings.TrimSpace(text); trimmed != "" {
		text = trimmed
	}
	if len(text) > storedLimit {
		text = text[:storedLimit] + "…(已截断)"
	}
	if size > bodyLimit {
		text += " …(原始 " + strconv.FormatInt(size, 10) + " 字节，只记录前 64KB)"
	}
	return RedactQuery(text), size
}

// RenderQuery 查询串同样可能带 token（?token=…），落库前统一脱敏
func RedactQuery(s string) string {
	if s == "" {
		return s
	}
	parts := strings.Split(s, "&")
	for i, p := range parts {
		if k, _, ok := strings.Cut(p, "="); ok && isSensitiveKey(k) {
			parts[i] = k + "=[REDACTED]"
		}
	}
	return strings.Join(parts, "&")
}

func renderBody(head []byte, ct string) string {
	mediaType, _, _ := mime.ParseMediaType(ct)
	switch {
	case strings.Contains(mediaType, "json"):
		return redactJSON(head)
	case mediaType == "application/x-www-form-urlencoded":
		return redactForm(string(head))
	case strings.HasPrefix(mediaType, "text/") || mediaType == "":
		return string(head)
	default:
		return "[" + ct + ", " + strconv.Itoa(len(head)) + " 字节, 未记录内容]"
	}
}

// redactJSON 递归脱敏。解析失败就返回原文（原文也可能含敏感信息，
// 所以失败时只保留前 200 字并标注——不把一整段可疑内容拼进日志）。
func redactJSON(raw []byte) string {
	var v interface{}
	if err := json.Unmarshal(raw, &v); err != nil {
		s := string(raw)
		if len(s) > 200 {
			s = s[:200] + "…(非 JSON，已截断)"
		}
		return s
	}
	masked := maskValue(v)
	out, err := json.Marshal(masked)
	if err != nil {
		return string(raw)
	}
	return string(out)
}

func maskValue(v interface{}) interface{} {
	switch x := v.(type) {
	case map[string]interface{}:
		out := make(map[string]interface{}, len(x))
		for k, val := range x {
			if isSensitiveKey(k) && !isZeroish(val) {
				out[k] = "[REDACTED]"
				continue
			}
			out[k] = maskValue(val)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, val := range x {
			out[i] = maskValue(val)
		}
		return out
	default:
		return v
	}
}

// isZeroish 空值不脱敏：把空字符串写成 [REDACTED] 会让人以为「传了口令」
func isZeroish(v interface{}) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case float64:
		return x == 0
	case bool:
		return !x
	}
	return false
}

func redactForm(body string) string {
	vals, err := url.ParseQuery(body)
	if err != nil {
		return RedactQuery(body)
	}
	for k := range vals {
		if isSensitiveKey(k) {
			vals[k] = []string{"[REDACTED]"}
		}
	}
	return vals.Encode()
}

func isBinaryContentType(ct string) bool {
	if ct == "" {
		return false
	}
	for _, p := range []string{"image/", "audio/", "video/", "application/octet-stream",
		"application/zip", "application/gzip", "application/pdf", "application/x-tar"} {
		if strings.HasPrefix(ct, p) {
			return true
		}
	}
	return false
}
