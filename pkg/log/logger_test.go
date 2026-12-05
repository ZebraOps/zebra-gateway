package log

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ZebraOps/zebra-gateway/internal/types"
	"go.uber.org/zap"
)

func TestInitWithConfigWritesJSONFile(t *testing.T) {
	path := filepath.Join(tempLogDir(t), "gateway.log")
	err := InitWithConfig(types.LoggingConfig{
		Level:            "debug",
		Encoding:         "json",
		OutputPaths:      []string{path},
		ErrorOutputPaths: []string{path},
		MaxSize:          1,
		MaxAge:           1,
		MaxBackups:       1,
	})
	if err != nil {
		t.Fatalf("InitWithConfig 返回错误: %v", err)
	}
	if L() == nil || S() == nil {
		t.Fatal("初始化后 L()/S() 不应为 nil")
	}

	L().Info("unit-test-marker-message", zap.String("suite", "logger_test"))
	Sync()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取日志文件失败: %v", err)
	}
	if !strings.Contains(string(data), "unit-test-marker-message") {
		t.Fatalf("日志内容未落盘: %s", data)
	}
	if !strings.HasPrefix(strings.TrimSpace(string(data)), "{") {
		t.Fatalf("json 编码应以 { 开头: %s", data)
	}
}

func TestInitWithConfigInvalidLevelFallsBackToInfo(t *testing.T) {
	path := filepath.Join(tempLogDir(t), "gateway.log")
	err := InitWithConfig(types.LoggingConfig{
		Level:       "not-a-level",
		Encoding:    "console",
		OutputPaths: []string{path},
		MaxSize:     1,
	})
	if err != nil {
		t.Fatalf("InitWithConfig 返回错误: %v", err)
	}

	L().Info("fallback-level-marker")
	Sync()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取日志文件失败: %v", err)
	}
	if !strings.Contains(string(data), "fallback-level-marker") {
		t.Fatalf("非法 level 应回退为 info 并输出 INFO 日志: %s", data)
	}
}

func TestInitWithConfigStdout(t *testing.T) {
	// stdout 分支不应报错，且不写文件
	if err := InitWithConfig(types.LoggingConfig{
		Level:            "fatal",
		Encoding:         "json",
		OutputPaths:      []string{"stdout"},
		ErrorOutputPaths: []string{"stderr"},
	}); err != nil {
		t.Fatalf("InitWithConfig(stdout) 返回错误: %v", err)
	}
	L().Error("stdout-marker") // level=fatal 时被过滤，避免污染测试输出
	Sync()
}

// tempLogDir 避开 t.TempDir：Windows 上 lumberjack 会持续占用日志文件，
// t.TempDir 的 RemoveAll 清理必然失败。这里只做 best-effort 清理。
func tempLogDir(t *testing.T) string {
	t.Helper()
	base := filepath.Join(os.Getenv("LOCALAPPDATA"), "Temp")
	if _, err := os.Stat(base); err != nil {
		base = os.TempDir()
	}
	dir, err := os.MkdirTemp(base, "zebra-gw-log-test-")
	if err != nil {
		t.Fatalf("创建临时日志目录失败: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestSyncWithoutInit(t *testing.T) {
	// 未初始化时 Sync 不应 panic（main 里 defer log.Sync()）
	saved := logger
	logger = nil
	defer func() { logger = saved }()
	Sync()
}
