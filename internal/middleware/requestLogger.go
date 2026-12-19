package middleware

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/ZebraOps/zebra-gateway/internal/audit"
	"github.com/ZebraOps/zebra-gateway/internal/model"
	"github.com/ZebraOps/zebra-gateway/internal/types"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// RequestLogger 请求日志中间件。
//
// 两个输出，各管一件事：
//  1. zap 文件日志 —— 排障时看进程在干什么（保留原行为，加了 trace_id）
//  2. gateway_access_log 表 —— 平台审计：「谁在什么时候调了哪个接口、结果如何」
//
// 为什么必须落库而不是只写文件：文件日志在容器里、按大小轮转、跨机器搜不了。
// 审计要回答的是「上周三 10 点谁删了这个配置」，只有能按用户/时间/路径检索才答得了。
// 注意：**不记请求体**（里面是口令和 token），要查改了什么请看业务方自己的审计表。
//
// 跳过的路径：健康检查、swagger、内部接口、OPTIONS 预检。
// 这几类占了请求量的大头，写进去只会把真正的审计线索淹掉。
func RequestLogger(logger *zap.Logger, rec *audit.Writer, routes func() []model.ServiceRoute) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()

		// 网关自己生成链路 ID 并透传给后端：网关日志、后端日志、AI 工具调用 trace
		// 靠这一个字段就能串起来。上游已经带了就沿用（跨网关更省事）。
		rid := strings.TrimSpace(c.GetHeader("X-Request-Id"))
		if rid == "" {
			rid = newTraceID()
		}
		// 必须在 c.Next() 之前取路径：反向代理会改写 c.Request.URL.Path
		// （/rbac/roles → /api/roles），改写之后再读，审计里记的就是上游路径，
		// 「谁调了哪个对外接口」就答不出来了。
		origPath := c.Request.URL.Path

		// 登录失败的审计价值最高（爆破、误操作），但登录发生在鉴权之前，
		// 上下文里没有可信用户。这里**只**对登录路径取一个字段名，
		// 绝不记其它请求的 body（那里面是口令和 token）。
		bodyText, bodySize := audit.CaptureBody(c)

		authNote := ""
		if strings.HasSuffix(origPath, "/login/access-token") && c.Request.Body != nil {
			// 不能用 c.GetRawData()：它读完之后不一定把 body 还回去，
			// 反向代理接着转发就会变成 ContentLength>0 但 Body 长度 0，
			// 表现是登录接口 502（proxy error: ContentLength=45 with Body length 0）。
			// 同时限制最多预读 64KB，防止超大 Body 打爆内存，并用 MultiReader 拼接剩余流。
			origBody := c.Request.Body
			body, readErr := io.ReadAll(io.LimitReader(origBody, 64<<10))
			c.Request.Body = struct {
				io.Reader
				io.Closer
			}{
				Reader: io.MultiReader(bytes.NewReader(body), origBody),
				Closer: origBody,
			}
			if readErr == nil && len(body) > 0 {
				var probe struct {
					Username string `json:"username"`
				}
				if json.Unmarshal(body, &probe) == nil && probe.Username != "" {
					authNote = "login_attempt:" + truncate(probe.Username, 100)
				}
			}
		}

		c.Header("X-Request-Id", rid)
		c.Request.Header.Set("X-Request-Id", rid)
		c.Set("traceID", rid)

		c.Next()

		status := c.Writer.Status()
		latency := time.Since(start)
		method := c.Request.Method
		path := origPath

		fields := []zap.Field{
			zap.Int("status", status),
			zap.String("method", method),
			zap.String("path", path),
			zap.String("query", c.Request.URL.RawQuery),
			zap.String("ip", c.ClientIP()),
			zap.String("user_agent", c.Request.UserAgent()),
			zap.Duration("duration", latency),
			zap.String("trace_id", rid),
		}
		if errMsg := c.Errors.ByType(gin.ErrorTypePrivate).String(); errMsg != "" {
			fields = append(fields, zap.String("error", errMsg))
		}

		switch {
		case status >= 500:
			logger.Error("服务端错误", fields...)
		case status >= 400:
			logger.Warn("客户端错误", fields...)
		default:
			logger.Info("请求处理完成", fields...)
		}

		if rec == nil || skipAudit(method, path) {
			return
		}

		uid, _ := c.Get(string(types.ContextUserID))
		uname, _ := c.Get(string(types.ContextUserName))
		prefix, target := matchRoute(origPath, routes)

		rec.Record(model.AccessLog{
			Ts:               start,
			UserID:           toStr(uid),
			Username:         toStr(uname),
			Method:           method,
			Path:             path,
			Query:            audit.RedactQuery(c.Request.URL.RawQuery),
			Status:           status,
			LatencyMS:        int(latency.Milliseconds()),
			IP:               c.ClientIP(),
			UserAgent:        truncate(c.Request.UserAgent(), 500),
			TraceID:          rid,
			AuthNote:         authNote,
			RequestBody:      bodyText,
			RequestBodyBytes: bodySize,
			HitPrefix:        prefix,
			Upstream:         target,
			Bytes:            int64(c.Writer.Size()),
		})
	}
}

// skipAudit 这些请求不记审计：量大且没有审计价值
func skipAudit(method, path string) bool {
	if method == "OPTIONS" {
		return true
	}
	switch {
	case path == "/health", path == "/favicon.ico":
		return true
	case strings.HasPrefix(path, "/swagger"):
		return true
	case strings.HasPrefix(path, "/__internal"):
		return true
	case strings.HasPrefix(path, "/admin/logs"): // 审计查询自身，避免「看日志产生日志」滚雪球
		return true
	}
	return false
}

// matchRoute 找命中的服务路由（最长前缀），用于审计里回答「到底打到了哪台机器」
func matchRoute(path string, routes func() []model.ServiceRoute) (string, string) {
	if routes == nil {
		return "", ""
	}
	var best model.ServiceRoute
	for _, r := range routes() {
		if r.Prefix == "" || !strings.HasPrefix(path, r.Prefix) {
			continue
		}
		if len(r.Prefix) > len(best.Prefix) {
			best = r
		}
	}
	if best.Prefix == "" {
		return "", ""
	}
	return best.Prefix, best.Target
}

func toStr(v interface{}) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatInt(int64(x), 10)
	case int64:
		return strconv.FormatInt(x, 10)
	case int:
		return strconv.Itoa(x)
	default:
		return ""
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func newTraceID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "req-fallback"
	}
	return hex.EncodeToString(b[:])
}
