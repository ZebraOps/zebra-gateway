package nacos

import (
	"strings"
	"testing"
)

func TestParseServerAddr(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		wantHost string
		wantPort uint64
		wantErr  string
	}{
		{name: "主机:端口", input: "192.168.192.87:8848", wantHost: "192.168.192.87", wantPort: 8848},
		{name: "缺省端口补 8848", input: "192.168.192.87", wantHost: "192.168.192.87", wantPort: 8848},
		{name: "两侧空白", input: "  nacos.internal:8850  ", wantHost: "nacos.internal", wantPort: 8850},
		{name: "域名缺省端口", input: "nacos.internal", wantHost: "nacos.internal", wantPort: 8848},
		{name: "空字符串", input: "", wantErr: "empty"},
		{name: "全空白", input: "   ", wantErr: "empty"},
		{name: "端口非数字", input: "host:abc", wantErr: "parse nacos port"},
		{name: "端口越界", input: "host:99999999999999999999", wantErr: "parse nacos port"},
		{name: "多冒号", input: "a:b:c", wantErr: "parse nacos server address"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			host, port, err := parseServerAddr(tc.input)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("期望错误，实际 host=%q port=%d", host, port)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("错误信息 = %q, want 包含 %q", err.Error(), tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("不应出错: %v", err)
			}
			if host != tc.wantHost || port != tc.wantPort {
				t.Fatalf("parseServerAddr(%q) = (%q, %d), want (%q, %d)", tc.input, host, port, tc.wantHost, tc.wantPort)
			}
		})
	}
}
