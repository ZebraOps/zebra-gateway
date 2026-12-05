// purge-once：手动执行一次访问日志清理（先归档再删除）。
//
// 为什么需要单独一个命令：
//   · 定时清理每天只跑一次，想验证「归档真的落地了」不用等到第二天；
//   · 磁盘告急时要能立刻按当前策略清一次，而不是改系统时间去等定时器；
//   · 它是**唯一**能在不动服务的情况下核对「归档文件 + 删除行数」的入口。
//
// 用法：
//   ZEBRA_APP_DATABASEURL=... ZEBRA_ACCESS_LOG_ARCHIVE_DIR=F:/backups/access-log \
//     ZEBRA_ACCESS_LOG_KEEP_DAYS=30 ZEBRA_ACCESS_LOG_KEEP_DAYS_WRITE=180 \
//     go run ./cmd/purge-once
//
// 不带 ZEBRA_ACCESS_LOG_ARCHIVE_DIR 时会退化成「直接删」——那正是要避免的，
// 所以本命令在缺该变量时直接拒绝执行，要求显式传 `--no-archive` 才允许删。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/ZebraOps/zebra-gateway/internal/audit"
	"github.com/ZebraOps/zebra-gateway/internal/model"
	"go.uber.org/zap"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func envInt(k string, def int) int {
	if v := os.Getenv(k); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return def
}

func main() {
	noArchive := flag.Bool("no-archive", false, "允许不归档直接删除（默认拒绝）")
	flag.Parse()

	dsn := os.Getenv("ZEBRA_APP_DATABASEURL")
	if dsn == "" {
		fmt.Println("❌ 需要 ZEBRA_APP_DATABASEURL")
		os.Exit(2)
	}
	dir := os.Getenv("ZEBRA_ACCESS_LOG_ARCHIVE_DIR")
	if dir == "" && !*noArchive {
		fmt.Println("❌ 没有 ZEBRA_ACCESS_LOG_ARCHIVE_DIR：删除不可恢复。确实要裸删请加 --no-archive")
		os.Exit(2)
	}

	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		fmt.Println("❌ 连接数据库失败：", err)
		os.Exit(2)
	}
	policy := audit.KeepPolicy{
		ReadDays:  envInt("ZEBRA_ACCESS_LOG_KEEP_DAYS", 30),
		WriteDays: envInt("ZEBRA_ACCESS_LOG_KEEP_DAYS_WRITE", 180),
	}.Normalize()

	before := time.Now()
	reads, writes, err := audit.CleanupWithArchive(context.Background(), db, policy, dir, zap.NewNop())
	if err != nil {
		fmt.Println("❌ 清理失败（已归档的部分仍在文件里）：", err)
		os.Exit(1)
	}
	var left int64
	db.Model(&model.AccessLog{}).Count(&left)
	fmt.Printf("策略：读 %d 天 / 写 %d 天，归档目录 %s\n", policy.ReadDays, policy.WriteDays, dir)
	fmt.Printf("删除：读 %d 行 / 写 %d 行，耗时 %s，剩余 %d 行\n",
		reads, writes, time.Since(before).Round(time.Millisecond), left)
}
