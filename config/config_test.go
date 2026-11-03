package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/spf13/viper"
)

// loadFresh 重置 viper 全局状态后加载配置，避免用例之间互相污染。
func loadFresh() *Config {
	viper.Reset()
	return Load()
}

// tempDir 不用 t.TempDir：当前 CI/开发环境里 TMP 指向一个不存在的目录，
// t.TempDir 会直接失败。这里固定把临时目录建在 %LOCALAPPDATA%\Temp 下。
func tempDir(t *testing.T) string {
	t.Helper()
	base := filepath.Join(os.Getenv("LOCALAPPDATA"), "Temp")
	if _, err := os.Stat(base); err != nil {
		base = os.TempDir()
	}
	dir, err := os.MkdirTemp(base, "zebra-gw-config-test-")
	if err != nil {
		t.Fatalf("创建临时目录失败: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestLoadDefaults(t *testing.T) {
	cfg := loadFresh()

	if cfg.Port != "4121" {
		t.Fatalf("Port = %q, want 4121", cfg.Port)
	}
	if cfg.CacheTTL != 300 {
		t.Fatalf("CacheTTL = %d, want 300", cfg.CacheTTL)
	}
	if cfg.RouteReloadInterval != 30*time.Second {
		t.Fatalf("RouteReloadInterval = %v, want 30s", cfg.RouteReloadInterval)
	}
	if cfg.Logging.Level != "info" || cfg.Logging.Encoding != "json" {
		t.Fatalf("日志默认值 = %+v", cfg.Logging)
	}
	if len(cfg.Logging.OutputPaths) != 1 || cfg.Logging.OutputPaths[0] != "stdout" {
		t.Fatalf("logging.output_paths = %v", cfg.Logging.OutputPaths)
	}
	if len(cfg.Logging.ErrorOutputPaths) != 1 || cfg.Logging.ErrorOutputPaths[0] != "stderr" {
		t.Fatalf("logging.error_output_paths = %v", cfg.Logging.ErrorOutputPaths)
	}
	if cfg.NacosGroup != "DEFAULT_GROUP" || cfg.NacosUsername != "nacos" || cfg.NacosPassword != "nacos" {
		t.Fatalf("Nacos 默认值 = %+v", cfg)
	}
	if cfg.UseServiceDiscovery {
		t.Fatal("nacos.use_service_discovery 默认应为 false")
	}
	if cfg.JWTSecret != "" || cfg.RbacURL != "" || cfg.DatabaseURL != "" {
		t.Fatalf("未配置的字段应为空: jwt=%q rbac=%q db=%q", cfg.JWTSecret, cfg.RbacURL, cfg.DatabaseURL)
	}
	if len(cfg.AllowOrigins) != 0 {
		t.Fatalf("AllowOrigins 默认应为空，实际 %v", cfg.AllowOrigins)
	}
}

func TestLoadFromYAMLFile(t *testing.T) {
	yaml := `
app:
  Port: "5001"
  JWTSecret: "yaml-secret"
  RbacURL: "http://rbac.local:4122"
  CacheTTL: 120
  RouteReloadInterval: "5s"
  DatabaseURL: "postgres://user:pass@db:5432/gw?sslmode=disable"
  AllowOrigins:
    - "https://yaml.example.com"
services:
  - prefix: /rbac
    target: http://127.0.0.1:4122
    rewrite: /api
  - prefix: /cicd
    target: http://127.0.0.1:4123
whitelist:
  - method: POST
    path: /rbac/login/access-token
logging:
  level: debug
  encoding: console
  max_size: 10
  max_age: 3
  max_backups: 5
  compress: true
`
	dir := tempDir(t)
	if err := os.MkdirAll(filepath.Join(dir, "config"), 0o755); err != nil {
		t.Fatalf("创建临时 config 目录失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config", "configs.yaml"), []byte(yaml), 0o644); err != nil {
		t.Fatalf("写入临时配置失败: %v", err)
	}

	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("获取工作目录失败: %v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("切换工作目录失败: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldWD) })

	cfg := loadFresh()

	if cfg.Port != "5001" {
		t.Fatalf("Port = %q, want 5001", cfg.Port)
	}
	if cfg.CacheTTL != 120 || cfg.RouteReloadInterval != 5*time.Second {
		t.Fatalf("CacheTTL=%d Reload=%v", cfg.CacheTTL, cfg.RouteReloadInterval)
	}
	if cfg.JWTSecret != "yaml-secret" || cfg.RbacURL != "http://rbac.local:4122" {
		t.Fatalf("jwt/rbac 未从文件读取: %+v", cfg)
	}
	if cfg.Logging.Level != "debug" || cfg.Logging.Encoding != "console" ||
		cfg.Logging.MaxSize != 10 || cfg.Logging.MaxAge != 3 ||
		cfg.Logging.MaxBackups != 5 || !cfg.Logging.Compress {
		t.Fatalf("logging = %+v", cfg.Logging)
	}
	if len(cfg.AllowOrigins) != 1 || cfg.AllowOrigins[0] != "https://yaml.example.com" {
		t.Fatalf("AllowOrigins = %v", cfg.AllowOrigins)
	}
	if len(cfg.Services) != 2 {
		t.Fatalf("Services 数量 = %d, want 2", len(cfg.Services))
	}
	if cfg.Services[0].Prefix != "/rbac" || cfg.Services[0].Rewrite != "/api" ||
		cfg.Services[0].Target != "http://127.0.0.1:4122" {
		t.Fatalf("Services[0] = %+v", cfg.Services[0])
	}
	if cfg.Services[1].Rewrite != "" {
		t.Fatalf("Services[1].Rewrite = %q, want 空", cfg.Services[1].Rewrite)
	}
	if len(cfg.Whitelist) != 1 || cfg.Whitelist[0].Method != "POST" ||
		cfg.Whitelist[0].Path != "/rbac/login/access-token" {
		t.Fatalf("Whitelist = %+v", cfg.Whitelist)
	}
}

func TestLoadEnvOverrides(t *testing.T) {
	t.Setenv("ZEBRA_GW_APP_PORT", "8080")
	t.Setenv("ZEBRA_GW_APP_CACHETTL", "45")
	t.Setenv("ZEBRA_GW_APP_ROUTERELOADINTERVAL", "7s")
	t.Setenv("ZEBRA_GW_APP_JWTSECRET", "env-secret")
	t.Setenv("ZEBRA_GW_APP_RBACURL", "http://env-rbac:4122")
	t.Setenv("ZEBRA_GW_APP_ALLOWORIGINS", "https://a.example.com, https://b.example.com ,")
	t.Setenv("ZEBRA_GW_NACOS_USE_SERVICE_DISCOVERY", "true")

	cfg := loadFresh()

	if cfg.Port != "8080" {
		t.Fatalf("Port = %q, want 8080", cfg.Port)
	}
	if cfg.CacheTTL != 45 {
		t.Fatalf("CacheTTL = %d, want 45", cfg.CacheTTL)
	}
	if cfg.RouteReloadInterval != 7*time.Second {
		t.Fatalf("RouteReloadInterval = %v, want 7s", cfg.RouteReloadInterval)
	}
	if cfg.JWTSecret != "env-secret" || cfg.RbacURL != "http://env-rbac:4122" {
		t.Fatalf("jwt/rbac 未从环境变量读取: %+v", cfg)
	}
	want := []string{"https://a.example.com", "https://b.example.com"}
	if len(cfg.AllowOrigins) != len(want) {
		t.Fatalf("AllowOrigins = %v, want %v", cfg.AllowOrigins, want)
	}
	for i := range want {
		if cfg.AllowOrigins[i] != want[i] {
			t.Fatalf("AllowOrigins = %v, want %v", cfg.AllowOrigins, want)
		}
	}
	if !cfg.UseServiceDiscovery {
		t.Fatal("UseServiceDiscovery 应为 true")
	}
}

func TestInvalidReloadIntervalFallsBack(t *testing.T) {
	t.Setenv("ZEBRA_GW_APP_ROUTERELOADINTERVAL", "not-a-duration")
	cfg := loadFresh()
	if cfg.RouteReloadInterval != 30*time.Second {
		t.Fatalf("非法间隔应回退为 30s，实际 %v", cfg.RouteReloadInterval)
	}
}

func TestLoadAllowOrigins(t *testing.T) {
	tests := []struct {
		name string
		set  interface{}
		want []string
	}{
		{"空配置", nil, nil},
		{"单个地址", []string{"https://a.com"}, []string{"https://a.com"}},
		{"逗号分隔 + 空白", []string{" https://a.com , https://b.com ", ""}, []string{"https://a.com", "https://b.com"}},
		{"多个元素", []string{"a.com", "b.com"}, []string{"a.com", "b.com"}},
		{"全空白", []string{" ", ","}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			viper.Reset()
			if tc.set != nil {
				viper.Set("app.AllowOrigins", tc.set)
			}
			got := loadAllowOrigins()
			if len(got) != len(tc.want) {
				t.Fatalf("loadAllowOrigins() = %v, want %v", got, tc.want)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Fatalf("loadAllowOrigins() = %v, want %v", got, tc.want)
				}
			}
		})
	}
}

func TestServiceConfigStruct(t *testing.T) {
	// 架构约束：配置结构体字段被 main.go 使用，改名会破坏启动流程
	svc := ServiceConfig{Prefix: "/rbac", Target: "http://x", Rewrite: "/api"}
	if svc.Prefix != "/rbac" || svc.Target != "http://x" || svc.Rewrite != "/api" {
		t.Fatalf("ServiceConfig = %+v", svc)
	}
	w := WhitelistConfig{Method: "GET", Path: "/health"}
	if w.Method != "GET" || w.Path != "/health" {
		t.Fatalf("WhitelistConfig = %+v", w)
	}
	_ = Config{}
}
