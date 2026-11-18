package handler

import (
	"os"
	"testing"
	"time"
)

func TestStatusRange(t *testing.T) {
	cases := map[string][2]int{
		"2xx": {200, 299},
		"3xx": {300, 399},
		"4XX": {400, 499},
		"5xx": {500, 599},
	}
	for in, want := range cases {
		lo, hi, ok := statusRange(in)
		if !ok || lo != want[0] || hi != want[1] {
			t.Errorf("statusRange(%q) = %d,%d,%v 期望 %d,%d", in, lo, hi, ok, want[0], want[1])
		}
	}
	if _, _, ok := statusRange("abc"); ok {
		t.Error("非法状态码段应返回 false")
	}
}

func TestParseTimeAcceptsUIShapes(t *testing.T) {
	// 前端日期选择器会给出这两种形状；RFC3339 用于脚本/自动化
	for _, in := range []string{
		"2026-11-18 10:30:00",
		"2026-11-18T10:30:00",
		time.Date(2026, 11, 18, 10, 30, 0, 0, time.Local).Format(time.RFC3339),
	} {
		if _, ok := parseTime(in); !ok {
			t.Errorf("parseTime 应接受 %q", in)
		}
	}
	if _, ok := parseTime("昨天"); ok {
		t.Error("非法时间应返回 false，交给默认窗口兜底")
	}
	if _, ok := parseTime(""); ok {
		t.Error("空串应返回 false")
	}
}

func TestEnvIntDefaultFromEnv(t *testing.T) {
	old, had := os.LookupEnv("ZEBRA_ACCESS_LOG_KEEP_DAYS")
	defer func() {
		if had {
			os.Setenv("ZEBRA_ACCESS_LOG_KEEP_DAYS", old)
		} else {
			os.Unsetenv("ZEBRA_ACCESS_LOG_KEEP_DAYS")
		}
	}()

	os.Unsetenv("ZEBRA_ACCESS_LOG_KEEP_DAYS")
	if got := envIntDefault("ZEBRA_ACCESS_LOG_KEEP_DAYS", 30); got != 30 {
		t.Errorf("默认保留天数应为 30，got %d", got)
	}
	os.Setenv("ZEBRA_ACCESS_LOG_KEEP_DAYS", "7")
	if got := envIntDefault("ZEBRA_ACCESS_LOG_KEEP_DAYS", 30); got != 7 {
		t.Errorf("应读到环境变量 7，got %d", got)
	}
	// 非法值不能让保留策略变成 0 天（那会把日志全删了）
	os.Setenv("ZEBRA_ACCESS_LOG_KEEP_DAYS", "abc")
	if got := envIntDefault("ZEBRA_ACCESS_LOG_KEEP_DAYS", 30); got != 30 {
		t.Errorf("非法值应回落到 30，got %d", got)
	}
}
