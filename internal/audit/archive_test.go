package audit

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ZebraOps/zebra-gateway/internal/model"
)

// 归档必须真的写出可读文件：写不出来就删库，等于定期销毁审计。
func TestAppendArchiveWritesReadableJSONL(t *testing.T) {
	dir := t.TempDir()
	rows := []model.AccessLog{
		{ID: 1, Ts: time.Now(), Username: "admin", Method: "PUT", Path: "/rbac/roles/2", Status: 200},
		{ID: 2, Ts: time.Now(), Username: "tester01", Method: "GET", Path: "/cicd/api/repos", Status: 403},
	}
	n, err := appendArchive(dir, "write", rows)
	if err != nil {
		t.Fatalf("appendArchive: %v", err)
	}
	if n != 2 {
		t.Fatalf("写入行数 %d，期望 2", n)
	}

	files, _ := filepath.Glob(filepath.Join(dir, "*.jsonl.gz"))
	if len(files) != 1 {
		t.Fatalf("期望 1 个归档文件，实际 %d", len(files))
	}
	f, err := os.Open(files[0])
	if err != nil {
		t.Fatalf("打开归档失败: %v", err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatalf("解压失败: %v", err)
	}
	defer zr.Close()

	sc := bufio.NewScanner(zr)
	var got []model.AccessLog
	for sc.Scan() {
		var r model.AccessLog
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatalf("JSONL 行解析失败: %v", err)
		}
		got = append(got, r)
	}
	if len(got) != 2 || got[0].Path != rows[0].Path || got[1].Status != 403 {
		t.Fatalf("归档内容不对: %+v", got)
	}
}

// 目录不可写时必须返回错误（调用方据此「不删除」）
func TestAppendArchiveFailsOnBadDir(t *testing.T) {
	if _, err := appendArchive(filepath.Join(os.TempDir(), "no-such-\x00-dir"), "read",
		[]model.AccessLog{{ID: 1}}); err == nil {
		t.Fatal("非法目录应当报错")
	}
}
