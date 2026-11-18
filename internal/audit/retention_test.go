package audit

import (
	"testing"
	"time"
)

func TestKeepPolicyNormalize(t *testing.T) {
	cases := []struct {
		in                  KeepPolicy
		wantRead, wantWrite int
		why                 string
	}{
		{KeepPolicy{}, 30, 180, "全空走默认"},
		{KeepPolicy{ReadDays: 7, WriteDays: 365}, 7, 365, "正常值不动"},
		{KeepPolicy{ReadDays: 7, WriteDays: 3}, 7, 7, "写保留短于读保留 → 抬到相同，避免配置变更记录先消失"},
		{KeepPolicy{ReadDays: -1, WriteDays: 0}, 30, 180, "负值/零值当未设置"},
	}
	for _, c := range cases {
		got := c.in.Normalize()
		if got.ReadDays != c.wantRead || got.WriteDays != c.wantWrite {
			t.Errorf("%s: got %+v want (%d,%d)", c.why, got, c.wantRead, c.wantWrite)
		}
	}
}

func TestIsWriteMethod(t *testing.T) {
	writes := []string{"POST", "PUT", "PATCH", "DELETE"}
	reads := []string{"GET", "HEAD", "OPTIONS"}
	for _, m := range writes {
		if !isWriteMethod(m) {
			t.Errorf("%s 应算写操作", m)
		}
	}
	for _, m := range reads {
		if isWriteMethod(m) {
			t.Errorf("%s 不应算写操作", m)
		}
	}
}

func TestCleanupMayRunTwiceADayBoundaries(t *testing.T) {
	// 只验边界换算，不碰数据库：读 30 天前、写 180 天前
	now := time.Date(2026, 11, 18, 15, 0, 0, 0, time.Local)
	p := KeepPolicy{ReadDays: 30, WriteDays: 180}.Normalize()
	readCut := now.AddDate(0, 0, -p.ReadDays)
	writeCut := now.AddDate(0, 0, -p.WriteDays)

	if got := readCut.Format("2006-01-02"); got != "2026-10-19" {
		t.Errorf("读请求截止日算错: %s", got)
	}
	if got := writeCut.Format("2006-01-02"); got != "2026-05-22" {
		t.Errorf("写请求截止日算错: %s", got)
	}
	// 读截止必须晚于写截止，否则就是「更重要的数据先被删」
	if !readCut.After(writeCut) {
		t.Error("读请求截止时间应晚于写请求")
	}
}
