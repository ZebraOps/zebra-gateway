package nacos

import (
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
)

// newTestLoader 直接构造 ConfigLoader，避免连接真实 Nacos。
func newTestLoader(cfg *GatewayConfig) *ConfigLoader {
	return &ConfigLoader{logger: zap.NewNop(), config: cfg}
}

func sampleGatewayConfig() *GatewayConfig {
	var c GatewayConfig
	c.Database.URL = "postgres://nacos:pass@db:5432/gw"
	c.JWT.Secret = "nacos-secret"
	c.Cache.TTL = 600
	c.Route.ReloadInterval = "45s"
	return &c
}

// W6：Nacos 未初始化（client 为 nil）时不能 panic，要返回明确错误交给调用方降级。
func TestDiscoverRBACServiceNilClient(t *testing.T) {
	loader := newTestLoader(nil)

	var (
		got string
		err error
	)
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("client 为 nil 时不应 panic，实际 panic: %v", r)
			}
		}()
		got, err = loader.DiscoverRBACService()
	}()

	if err == nil {
		t.Fatal("client 为 nil 时应返回错误")
	}
	if got != "" {
		t.Fatalf("失败时不应返回地址，实际 %q", got)
	}
	if !strings.Contains(err.Error(), "未初始化") {
		t.Fatalf("错误信息应说明 client 未初始化，实际 %q", err.Error())
	}
}

func TestLoadDatabaseURL(t *testing.T) {
	if got := newTestLoader(nil).LoadDatabaseURL("fallback"); got != "fallback" {
		t.Fatalf("无配置时应返回默认值，实际 %q", got)
	}
	if got := newTestLoader(&GatewayConfig{}).LoadDatabaseURL("fallback"); got != "fallback" {
		t.Fatalf("URL 为空时应返回默认值，实际 %q", got)
	}
	if got := newTestLoader(sampleGatewayConfig()).LoadDatabaseURL("fallback"); got != "postgres://nacos:pass@db:5432/gw" {
		t.Fatalf("应从 Nacos 配置取值，实际 %q", got)
	}
}

func TestLoadJWTSecret(t *testing.T) {
	if got := newTestLoader(nil).LoadJWTSecret("fallback"); got != "fallback" {
		t.Fatalf("无配置时应返回默认值，实际 %q", got)
	}
	if got := newTestLoader(&GatewayConfig{}).LoadJWTSecret("fallback"); got != "fallback" {
		t.Fatalf("secret 为空时应返回默认值，实际 %q", got)
	}
	if got := newTestLoader(sampleGatewayConfig()).LoadJWTSecret("fallback"); got != "nacos-secret" {
		t.Fatalf("应从 Nacos 配置取值，实际 %q", got)
	}
}

func TestLoadCacheTTL(t *testing.T) {
	if got := newTestLoader(nil).LoadCacheTTL(300); got != 300 {
		t.Fatalf("无配置时应返回默认值，实际 %d", got)
	}
	if got := newTestLoader(&GatewayConfig{}).LoadCacheTTL(300); got != 300 {
		t.Fatalf("TTL<=0 时应返回默认值，实际 %d", got)
	}
	if got := newTestLoader(sampleGatewayConfig()).LoadCacheTTL(300); got != 600 {
		t.Fatalf("应从 Nacos 配置取值，实际 %d", got)
	}
}

func TestLoadRouteReloadInterval(t *testing.T) {
	def := 30 * time.Second
	if got := newTestLoader(nil).LoadRouteReloadInterval(def); got != def {
		t.Fatalf("无配置时应返回默认值，实际 %v", got)
	}
	bad := sampleGatewayConfig()
	bad.Route.ReloadInterval = "not-a-duration"
	if got := newTestLoader(bad).LoadRouteReloadInterval(def); got != def {
		t.Fatalf("非法间隔应返回默认值，实际 %v", got)
	}
	if got := newTestLoader(sampleGatewayConfig()).LoadRouteReloadInterval(def); got != 45*time.Second {
		t.Fatalf("应从 Nacos 配置取值，实际 %v", got)
	}
}
