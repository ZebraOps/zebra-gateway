package middleware

import (
	"testing"

	"github.com/ZebraOps/zebra-gateway/internal/model"
)

func TestSkipAudit(t *testing.T) {
	cases := []struct {
		method, path string
		want         bool
	}{
		{"OPTIONS", "/rbac/users", true},
		{"GET", "/health", true},
		{"GET", "/swagger/index.html", true},
		{"POST", "/__internal/purge-auth-cache", true},
		// 查日志本身不能产生日志，否则「看一眼」就滚雪球
		{"GET", "/admin/logs", true},
		{"GET", "/admin/logs/summary", true},
		// 真正要审的不能跳过
		{"GET", "/rbac/users", false},
		{"DELETE", "/cicd/api/deploys/12", false},
		{"POST", "/rbac/login/access-token", false},
		{"GET", "/admin/routes", false},
	}
	for _, c := range cases {
		if got := skipAudit(c.method, c.path); got != c.want {
			t.Errorf("skipAudit(%q, %q) = %v, 期望 %v", c.method, c.path, got, c.want)
		}
	}
}

func TestMatchRoutePicksLongestPrefix(t *testing.T) {
	routes := func() []model.ServiceRoute {
		return []model.ServiceRoute{
			{Prefix: "/cicd", Target: "http://cicd:4123"},
			{Prefix: "/cicd/api", Target: "http://cicd-api:9999"},
			{Prefix: "/rbac", Target: "http://rbac:4122"},
		}
	}
	prefix, target := matchRoute("/cicd/api/deploys/1", routes)
	if prefix != "/cicd/api" || target != "http://cicd-api:9999" {
		t.Fatalf("最长前缀匹配错了: %q %q", prefix, target)
	}

	// 没命中任何路由时不许瞎编
	prefix, target = matchRoute("/nothing/here", routes)
	if prefix != "" || target != "" {
		t.Fatalf("未命中应返回空，got %q %q", prefix, target)
	}
}

func TestMatchRouteNilProviderIsSafe(t *testing.T) {
	if p, tgt := matchRoute("/rbac/users", nil); p != "" || tgt != "" {
		t.Fatalf("routes 为 nil 时应返回空，got %q %q", p, tgt)
	}
}

func TestToStrHandlesNumberTypes(t *testing.T) {
	// JWT sub 解出来可能是 string，也可能是 float64 —— 审计里记错了就查不到人
	cases := map[string]interface{}{
		"1":   "1",
		"12":  int64(12),
		"7":   int(7),
		"402": float64(402),
		"":    nil,
	}
	for want, in := range cases {
		if got := toStr(in); got != want {
			t.Errorf("toStr(%v) = %q, 期望 %q", in, got, want)
		}
	}
}

func TestNewTraceIDIsUniqueEnough(t *testing.T) {
	seen := make(map[string]bool, 1000)
	for i := 0; i < 1000; i++ {
		id := newTraceID()
		if len(id) != 16 {
			t.Fatalf("trace id 长度应为 16，got %q", id)
		}
		if seen[id] {
			t.Fatalf("trace id 重复: %q", id)
		}
		seen[id] = true
	}
}

func TestTruncate(t *testing.T) {
	if got := truncate("abcdef", 3); got != "abc" {
		t.Errorf("truncate 短截失败: %q", got)
	}
	if got := truncate("ab", 5); got != "ab" {
		t.Errorf("truncate 不应改动短串: %q", got)
	}
}
