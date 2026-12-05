package handler

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ZebraOps/zebra-gateway/internal/audit"
	"github.com/ZebraOps/zebra-gateway/internal/model"
	"github.com/ZebraOps/zebra-gateway/internal/types"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// LogHandler 网关访问日志查询（平台审计用）。
//
// 两张审计表的分工要分清，否则做出来会被问「跟操作审计有什么区别」：
//   - `/cicd/api/audit-logs`：业务动作（谁发布了什么、重启了哪个 Pod）
//   - 这里 `/admin/logs`：请求级（谁调了哪个接口、状态码、耗时、IP），
//     包含被权限拦下的 403 —— 业务审计表里是看不到这类请求的
type LogHandler struct {
	db *gorm.DB
}

// NewLogHandler 创建 LogHandler
func NewLogHandler(db *gorm.DB) *LogHandler { return &LogHandler{db: db} }

func parseTime(v string) (time.Time, bool) {
	if v == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, v, time.Local); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// List godoc
// @Summary      查询网关访问日志
// @Description  按时间范围、用户、路径、方法、状态码、耗时过滤，分页返回。默认查最近 24 小时
// @Tags         admin
// @Security     BearerAuth
// @Produce      json
// @Param        from         query  string  false  "起始时间（RFC3339 或 2006-01-02 15:04:05）"
// @Param        to           query  string  false  "结束时间"
// @Param        username     query  string  false  "用户名（模糊）"
// @Param        method       query  string  false  "HTTP 方法"
// @Param        path         query  string  false  "路径（模糊）"
// @Param        keyword      query  string  false  "关键字（同时查 path 与 query）"
// @Param        status       query  int     false  "精确状态码"
// @Param        status_class query  string  false  "状态码段：2xx/3xx/4xx/5xx"
// @Param        only_error   query  bool    false  "只看异常（status >= 400）"
// @Param        trace_id     query  string  false  "链路 ID（精确）"
// @Param        min_latency  query  int     false  "最小耗时（毫秒）"
// @Param        page         query  int     false  "页码，从 1 开始"
// @Param        size         query  int     false  "每页条数，默认 20，最大 200"
// @Success      200  {object}  types.Response{data=logListResult}  "日志列表"
// @Router       /admin/logs [get]
// buildQuery 把列表与导出共用的筛选条件收在一处。
//
// 为什么必须共用：导出和列表如果各写一份筛选，用户「筛出来 37 条、导出来 400 条」
// 会以为导出坏了——而这种不一致只有人工比对才发现。
func (h *LogHandler) buildQuery(c *gin.Context) *gorm.DB {
	q := h.db.Model(&model.AccessLog{})
	from, to := logWindow(c)
	q = q.Where("ts >= ? AND ts <= ?", from, to)

	if v := c.Query("username"); v != "" {
		q = q.Where("username ILIKE ?", "%"+v+"%")
	}
	if v := c.Query("method"); v != "" {
		q = q.Where("method = ?", strings.ToUpper(v))
	}
	if v := c.Query("path"); v != "" {
		q = q.Where("path ILIKE ?", "%"+v+"%")
	}
	if v := c.Query("keyword"); v != "" {
		like := "%" + v + "%"
		q = q.Where("(path ILIKE ? OR query ILIKE ?)", like, like)
	}
	if v := c.Query("status"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			q = q.Where("status = ?", n)
		}
	}
	// 只看异常：日常查日志八成是为了找失败请求，给一个一键筛选比让人拼状态码段强
	if c.Query("only_error") == "true" {
		q = q.Where("status >= 400")
	}
	if v := c.Query("status_class"); v != "" {
		if lo, hi, ok := statusRange(v); ok {
			q = q.Where("status >= ? AND status <= ?", lo, hi)
		}
	}
	if v := c.Query("trace_id"); v != "" {
		q = q.Where("trace_id = ?", v)
	}
	if v := c.Query("min_latency"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			q = q.Where("latency_ms >= ?", n)
		}
	}
	return q
}

// Export 导出 CSV（取证用）。
//
// 三条约束：
//  1. 行数上限 EXPORT_LIMIT，避免一条 curl 把库拖成几百万行；
//  2. 导出内容与列表**同一套筛选**（共用 buildQuery），否则两个口径迟早不一致；
//  3. 请求体是网关脱敏后的内容，导出文件里要带一行说明——拿到文件的人
//     不该以为这就是原始请求体。
//
// 为什么用 CSV 而不是 xlsx：值班机器上不一定装了 Excel 组件，CSV 用 pandas/awk 都能开，
// 还能直接 grep 关键字。
func (h *LogHandler) Export(c *gin.Context) {
	const exportLimit = 100000

	var total int64
	if err := h.buildQuery(c).Count(&total).Error; err != nil {
		types.Error(c, http.StatusInternalServerError, 500, err.Error())
		return
	}
	if total > exportLimit {
		types.Error(c, http.StatusBadRequest, 400,
			fmt.Sprintf("匹配 %d 条，超过单次导出上限 %d 条；请缩小时间范围或加筛选条件", total, exportLimit))
		return
	}

	var rows []model.AccessLog
	if err := h.buildQuery(c).Order("ts DESC, id DESC").Limit(exportLimit).Find(&rows).Error; err != nil {
		types.Error(c, http.StatusInternalServerError, 500, err.Error())
		return
	}

	filename := "gateway-logs-" + time.Now().Format("20060102-150405") + ".csv"
	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", "attachment; filename=\""+filename+"\"")
	// Excel 打开 UTF-8 CSV 会串码，BOM 是最省事的修法
	// 用字节字面量而不是字符串转义：写成 "ï»¿" 时一旦被某层再编码一次，
	// 文件开头就会变成「ï»¿」三个可见字符（Excel 照样串码）。
	if _, err := c.Writer.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
		return
	}
	w := csv.NewWriter(c.Writer)
	defer w.Flush()
	_ = w.Write([]string{"时间", "用户", "状态码", "方法", "路径", "耗时ms", "响应字节", "IP",
		"trace_id", "鉴权说明", "请求体（网关已脱敏）"})
	for _, r := range rows {
		_ = w.Write([]string{
			r.Ts.Format("2006-01-02 15:04:05"), r.Username, strconv.Itoa(r.Status), r.Method,
			r.Path, strconv.Itoa(r.LatencyMS), strconv.FormatInt(r.Bytes, 10), r.IP,
			r.TraceID, r.AuthNote, r.RequestBody,
		})
	}
}

// logWindow 时间窗：默认最近 24 小时。不设上限会让「查全部」变成一次全表扫描，
// 审计场景真正需要的是「某个时间窗发生了什么」，不是「把库拖出来」。
func logWindow(c *gin.Context) (time.Time, time.Time) {
	to := time.Now()
	if v, ok := parseTime(c.Query("to")); ok {
		to = v
	}
	from := to.Add(-24 * time.Hour)
	if v, ok := parseTime(c.Query("from")); ok {
		from = v
	}
	return from, to
}

func (h *LogHandler) List(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "20"))
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 200 {
		size = 20
	}

	q := h.buildQuery(c)

	logFrom, logTo := logWindow(c)
	var total int64
	if err := q.Count(&total).Error; err != nil {
		types.Error(c, http.StatusInternalServerError, 500, err.Error())
		return
	}

	var records []model.AccessLog
	if err := q.Order("ts DESC, id DESC").
		Offset((page - 1) * size).Limit(size).
		Find(&records).Error; err != nil {
		types.Error(c, http.StatusInternalServerError, 500, err.Error())
		return
	}

	types.Success(c, gin.H{
		"records": records,
		"total":   total,
		"page":    page,
		"size":    size,
		"from":    logFrom.Format(time.RFC3339),
		"to":      logTo.Format(time.RFC3339),
	})
}

func statusRange(v string) (int, int, bool) {
	switch strings.ToLower(v) {
	case "2xx":
		return 200, 299, true
	case "3xx":
		return 300, 399, true
	case "4xx":
		return 400, 499, true
	case "5xx":
		return 500, 599, true
	}
	return 0, 0, false
}

// Summary godoc
// @Summary      访问日志统计
// @Description  最近 N 小时的请求量、错误率、P95 耗时、Top 路径/用户、状态分布、按小时趋势
// @Tags         admin
// @Security     BearerAuth
// @Produce      json
// @Param        hours query int false "统计窗口（小时），默认 24，最大 720"
// @Success      200  {object}  types.Response{data=logSummaryResult}  "统计结果"
// @Router       /admin/logs/summary [get]
func (h *LogHandler) Summary(c *gin.Context) {
	hours, _ := strconv.Atoi(c.DefaultQuery("hours", "24"))
	if hours < 1 || hours > 720 {
		hours = 24
	}
	since := time.Now().Add(-time.Duration(hours) * time.Hour)

	// 每个字段都显式写 gorm column tag。
	//
	// 踩过的坑：Err4xx 依赖命名策略去匹配 SQL 别名 err_4xx，匹配不上时
	// GORM Scan **不报错、只留零值**——于是「错误率」永远显示 0，
	// 页面看着很正常，实际已经瞎了很久。显式 tag 是唯一能防住这件事的写法。
	type totals struct {
		Total    int64   `json:"total" gorm:"column:total"`
		Err4xx   int64   `json:"err_4xx" gorm:"column:err_4xx"`
		Err5xx   int64   `json:"err_5xx" gorm:"column:err_5xx"`
		P50      float64 `json:"p50_ms" gorm:"column:p50"`
		P95      float64 `json:"p95_ms" gorm:"column:p95"`
		MaxMS    int     `json:"max_ms" gorm:"column:max_ms"`
		AvgMS    float64 `json:"avg_ms" gorm:"column:avg_ms"`
		Distinct int64   `json:"users" gorm:"column:distinct"`
	}
	var t totals
	if err := h.db.Model(&model.AccessLog{}).
		Select(`count(*) AS total,
		        count(*) FILTER (WHERE status BETWEEN 400 AND 499) AS err_4xx,
		        count(*) FILTER (WHERE status >= 500) AS err_5xx,
		        coalesce(percentile_cont(0.5) WITHIN GROUP (ORDER BY latency_ms), 0) AS p50,
		        coalesce(percentile_cont(0.95) WITHIN GROUP (ORDER BY latency_ms), 0) AS p95,
		        coalesce(max(latency_ms), 0) AS max_ms,
		        coalesce(avg(latency_ms), 0) AS avg_ms,
		        count(DISTINCT nullif(username, '')) AS distinct`).
		Where("ts >= ?", since).Scan(&t).Error; err != nil {
		types.Error(c, http.StatusInternalServerError, 500, err.Error())
		return
	}

	type bucket struct {
		Name  string  `json:"name" gorm:"column:name"`
		Count int64   `json:"count" gorm:"column:count"`
		Errs  int64   `json:"errs" gorm:"column:errs"`
		P95   float64 `json:"p95_ms" gorm:"column:p95"`
	}
	var topPaths []bucket
	h.db.Model(&model.AccessLog{}).
		Select(`method || ' ' || path AS name, count(*) AS count,
		        count(*) FILTER (WHERE status >= 400) AS errs,
		        coalesce(percentile_cont(0.95) WITHIN GROUP (ORDER BY latency_ms), 0) AS p95`).
		Where("ts >= ?", since).
		Group("method, path").Order("count DESC").Limit(10).Scan(&topPaths)

	var topUsers []bucket
	h.db.Model(&model.AccessLog{}).
		Select(`coalesce(nullif(username, ''), '(匿名)') AS name, count(*) AS count,
		        count(*) FILTER (WHERE status >= 400) AS errs, 0 AS p95`).
		Where("ts >= ?", since).
		Group("1").Order("count DESC").Limit(10).Scan(&topUsers)

	type statusRow struct {
		Status int   `json:"status" gorm:"column:status"`
		Count  int64 `json:"count" gorm:"column:count"`
	}
	var statuses []statusRow
	h.db.Model(&model.AccessLog{}).
		Select("status, count(*) AS count").
		Where("ts >= ?", since).Group("status").Order("count DESC").Limit(12).Scan(&statuses)

	type hourRow struct {
		Hour  time.Time `json:"hour" gorm:"column:hour"`
		Count int64     `json:"count" gorm:"column:count"`
		Errs  int64     `json:"errs" gorm:"column:errs"`
	}
	var hourly []hourRow
	h.db.Model(&model.AccessLog{}).
		Select(`date_trunc('hour', ts) AS hour, count(*) AS count,
		        count(*) FILTER (WHERE status >= 400) AS errs`).
		Where("ts >= ?", since).Group("1").Order("1").Scan(&hourly)

	errRate := 0.0
	if t.Total > 0 {
		errRate = float64(t.Err4xx+t.Err5xx) / float64(t.Total)
	}
	types.Success(c, gin.H{
		"hours":      hours,
		"total":      t.Total,
		"err_4xx":    t.Err4xx,
		"err_5xx":    t.Err5xx,
		"error_rate": errRate,
		"p50_ms":     t.P50,
		"p95_ms":     t.P95,
		"max_ms":     t.MaxMS,
		"avg_ms":     t.AvgMS,
		"users":      t.Distinct,
		"top_paths":  topPaths,
		"top_users":  topUsers,
		"statuses":   statuses,
		"hourly":     hourly,
	})
}

// Retention godoc
// @Summary      访问日志保留策略
// @Description  返回当前保留天数与表内最早/最新时间、总行数
// @Tags         admin
// @Security     BearerAuth
// @Produce      json
// @Router       /admin/logs/retention [get]
func (h *LogHandler) Retention(c *gin.Context) {
	// 字段名必须和 SQL 别名对得上（min_ts → MinTs）。之前写成 Min/Max，
	// GORM Scan 时不报错、只是留空——查出来「有 144 行但没有时间范围」，很难发现。
	type span struct {
		Rows  int64      `json:"rows"`
		MinTs *time.Time `json:"min_ts"`
		MaxTs *time.Time `json:"max_ts"`
	}
	var s span
	if err := h.db.Model(&model.AccessLog{}).
		Select("count(*) AS rows, min(ts) AS min_ts, max(ts) AS max_ts").Scan(&s).Error; err != nil {
		types.Error(c, http.StatusInternalServerError, 500, err.Error())
		return
	}
	// 分级保留：读请求短、写请求长
	policy := audit.KeepPolicy{
		ReadDays:  envIntDefault("ZEBRA_ACCESS_LOG_KEEP_DAYS", 30),
		WriteDays: envIntDefault("ZEBRA_ACCESS_LOG_KEEP_DAYS_WRITE", 180),
	}.Normalize()
	types.Success(c, gin.H{
		"rows":            s.Rows,
		"min_ts":          s.MinTs,
		"max_ts":          s.MaxTs,
		"keep_days":       policy.ReadDays, // 兼容旧前端
		"keep_days_read":  policy.ReadDays,
		"keep_days_write": policy.WriteDays,
	})
}

func envIntDefault(key string, def int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return def
}
