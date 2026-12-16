package middleware

import (
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// 网关 RED 指标（Request 量 / 错误 / 延迟）。
//
// 为什么用 c.FullPath() 而不是 c.Request.URL.Path：
// 路径里带 ID（/rbac/users/123）直接当标签会让基数爆炸（每个 ID 一条时间序列），
// 几周就能把存储和查询拖垮。FullPath 给的是路由模板（/rbac/users/:id），
// 既保留「哪个接口」又不带实例 ID。
var (
	httpRequests = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "zebra_gateway_http_requests_total",
		Help: "网关处理的请求数（按方法/路由模板/状态码）",
	}, []string{"method", "route", "status"})

	httpDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "zebra_gateway_http_request_duration_seconds",
		Help:    "网关请求耗时",
		Buckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10},
	}, []string{"method", "route"})

	// 转发类请求（FullPath 为空）单独一组：按路径第一段聚合，避免基数爆炸
	httpProxyRequests = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "zebra_gateway_proxy_requests_total",
		Help: "网关转发请求数（按方法/路径第一段/状态码）",
	}, []string{"method", "group", "status"})
)

func firstSegment(p string) string {
	rest := strings.TrimPrefix(p, "/")
	if rest == "" {
		return "/"
	}
	if i := strings.Index(rest, "/"); i >= 0 {
		rest = rest[:i]
	}
	return "/" + rest + "/*"
}

// Metrics 记录每个请求的计数与耗时。必须挂在最外层（Auth 之前），
// 否则 401/403 的请求不会进指标——而鉴权失败率恰恰是要看的。
func Metrics() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()

		route := c.FullPath()
		if route == "" {
			// 网关的转发路由是任意路径匹配，FullPath 为空；用第一段当「路由组」
			// （/rbac/roles → /rbac/*）。再往下拆到具体接口就又是 ID 级基数了。
			// 同时保留原始路径计数，让「路由组」与「具体接口」都能看。
			route = firstSegment(c.Request.URL.Path)
			httpProxyRequests.WithLabelValues(c.Request.Method, route, strconv.Itoa(c.Writer.Status())).Inc()
		}
		status := strconv.Itoa(c.Writer.Status())
		httpRequests.WithLabelValues(c.Request.Method, route, status).Inc()
		httpDuration.WithLabelValues(c.Request.Method, route).Observe(time.Since(start).Seconds())
	}
}
