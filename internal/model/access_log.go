package model

import "time"

// AccessLog 网关请求级访问日志（DB 表：gateway_access_log）。
//
// 用途是**平台审计**：谁、什么时候、从哪个 IP、调了哪个接口、结果如何、花了多久。
// 和 CICD 的 `/cicd/api/audit-logs`（业务动作审计：发布了什么、重启了哪个 Pod）互补：
// 那张表回答「做了什么业务动作」，这张表回答「调了哪些接口」——包括被权限拦下的请求。
//
// 刻意不记请求体：里面有口令、token、配置内容。要查改了什么，去看业务方的审计表。
type AccessLog struct {
	ID        uint64    `gorm:"primaryKey;autoIncrement" json:"id"`
	Ts        time.Time `gorm:"not null;index:idx_al_ts,sort:desc" json:"ts"`
	UserID    string    `gorm:"size:32;index:idx_al_user" json:"user_id"`
	Username  string    `gorm:"size:64;index:idx_al_username" json:"username"`
	Method    string    `gorm:"size:10;not null" json:"method"`
	Path      string    `gorm:"size:512;not null" json:"path"`
	Query     string    `gorm:"type:text" json:"query"`
	Status    int       `gorm:"not null;index:idx_al_status" json:"status"`
	LatencyMS int       `gorm:"not null" json:"latency_ms"`
	IP        string    `gorm:"size:64" json:"ip"`
	UserAgent string    `gorm:"size:512" json:"user_agent"`
	// TraceID 网关自己生成并透传给后端（X-Request-Id），用于跨服务串联
	TraceID string `gorm:"size:64;index:idx_al_trace" json:"trace_id"`
	// HitPrefix 命中的路由前缀（如 /cicd）；空表示没匹配到路由（NoRoute 兜底也记）
	HitPrefix string `gorm:"size:255" json:"hit_prefix"`
	// Upstream 实际转发到的目标服务地址，排查「到底打到了哪台机器」用
	Upstream string `gorm:"size:255" json:"upstream"`
	// RequestBody 请求体（已按键名脱敏、截断到 8000 字符）。
	// 「审计要能回答改了什么」需要它；所以脱敏是硬要求，不是可选优化。
	RequestBody string `gorm:"type:text" json:"request_body"`
	// RequestBodyBytes 原始请求体字节数（内容可能被截断，用这个看真实大小）
	RequestBodyBytes int64 `gorm:"not null;default:0" json:"request_body_bytes"`
	// AuthNote 认证相关信息。目前只放「未鉴权请求里声称的身份」：
	// 登录请求在鉴权之前，拿不到可信的 username；直接写进 username 等于允许
	// 任何人伪造别人的名字进审计，所以单独放一列，格式 login_attempt:<声称的用户名>。
	AuthNote string `gorm:"size:128" json:"auth_note"`
	// Bytes 响应体字节数
	Bytes int64 `gorm:"not null;default:0" json:"bytes"`
}

// TableName 固定表名，避免 GORM 复数化改动导致历史数据对不上
func (AccessLog) TableName() string { return "gateway_access_log" }
