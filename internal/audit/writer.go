// Package audit 负责网关访问日志的异步落库。
//
// 为什么单独一件事：审计日志再重要，也不能让「写日志」拖慢请求。
// 请求路径上只做一次 channel 发送（满了就丢并计数），批量写库交给后台 goroutine。
// 丢掉的行数会被记下来并在下一条成功写入时告警——静默丢日志比丢日志本身更危险。
package audit

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ZebraOps/ZebraGateway/internal/model"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// Writer 异步批量写访问日志
type Writer struct {
	db     *gorm.DB
	logger *zap.Logger
	ch     chan model.AccessLog
	stop   chan struct{}
	once   sync.Once
	wg     sync.WaitGroup

	batch    int
	interval time.Duration
	dropped  atomic.Int64
	written  atomic.Int64
}

// New 创建 writer 并启动后台 goroutine
func New(db *gorm.DB, logger *zap.Logger, buffer, batch int, interval time.Duration) *Writer {
	if buffer <= 0 {
		buffer = 4096
	}
	if batch <= 0 {
		batch = 200
	}
	if interval <= 0 {
		interval = time.Second
	}
	w := &Writer{
		db:       db,
		logger:   logger,
		ch:       make(chan model.AccessLog, buffer),
		stop:     make(chan struct{}),
		batch:    batch,
		interval: interval,
	}
	w.wg.Add(1)
	go w.loop()
	return w
}

// Record 请求路径上调用：只做非阻塞发送，永不等待
func (w *Writer) Record(entry model.AccessLog) {
	select {
	case w.ch <- entry:
	default:
		// 队列满：宁可丢这一条，也不能阻塞请求。丢了多少要能查到。
		w.dropped.Add(1)
	}
}

// Loop 只用于测试：把后台 goroutine 的 handler 暴露出来判断存活
func (w *Writer) Dropped() int64 { return w.dropped.Load() }

// Written 已成功写库的行数
func (w *Writer) Written() int64 { return w.written.Load() }

func (w *Writer) loop() {
	defer w.wg.Done()
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	buf := make([]model.AccessLog, 0, w.batch)

	flush := func() {
		if len(buf) == 0 {
			return
		}
		if err := w.db.CreateInBatches(buf, len(buf)).Error; err != nil {
			w.logger.Error("访问日志写库失败，本批丢弃", zap.Int("rows", len(buf)), zap.Error(err))
		} else {
			w.written.Add(int64(len(buf)))
			if n := w.dropped.Swap(0); n > 0 {
				// 只在真正写成功之后报一次，避免刷屏
				w.logger.Warn("访问日志队列曾满，有记录被丢弃", zap.Int64("dropped", n))
				w.dropped.Store(n) // 保留累计值给 /admin/logs/summary 展示
			}
		}
		buf = buf[:0]
	}

	for {
		select {
		case e := <-w.ch:
			buf = append(buf, e)
			if len(buf) >= w.batch {
				flush()
			}
		case <-ticker.C:
			flush()
		case <-w.stop:
			// 退出前把队列里剩下的排空，别把最后几秒的日志丢了
			for {
				select {
				case e := <-w.ch:
					buf = append(buf, e)
					if len(buf) >= w.batch {
						flush()
					}
				default:
					flush()
					return
				}
			}
		}
	}
}

// Close 停止后台 goroutine 并排空队列（带超时，避免卡住退出）
func (w *Writer) Close(timeout time.Duration) {
	w.once.Do(func() { close(w.stop) })
	done := make(chan struct{})
	go func() { w.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(timeout):
		w.logger.Warn("访问日志 writer 关闭超时，可能有少量日志未落库")
	}
}

// KeepPolicy 保留策略：读请求短、写请求长。
//
// 为什么分级：审计价值集中在写操作——三个月后还要回答「这个配置谁改的」，
// 但不需要知道三个月前谁点开了某个列表页。全量留 90 天的磁盘开销，
// 分级后大约只有三分之一。
type KeepPolicy struct {
	ReadDays  int // GET/HEAD 等读请求保留天数
	WriteDays int // POST/PUT/DELETE/PATCH 等写请求保留天数
}

// normalize 兜底：写操作的保留期不能短于读操作，否则就会出现
// 「配置变更记录比浏览记录还早消失」——那正好把审计最需要的部分先删了。
func (p KeepPolicy) Normalize() KeepPolicy {
	if p.ReadDays <= 0 {
		p.ReadDays = 30
	}
	if p.WriteDays <= 0 {
		p.WriteDays = 180
	}
	if p.WriteDays < p.ReadDays {
		p.WriteDays = p.ReadDays
	}
	return p
}

func isWriteMethod(m string) bool {
	switch m {
	case "POST", "PUT", "PATCH", "DELETE":
		return true
	}
	return false
}

// Cleanup 按保留策略删过期日志。返回（删除的读请求行数，删除的写请求行数）。
//
// 用分批删除：一次性 DELETE 几十万行会长时间持锁，把线上写入卡住。
func Cleanup(ctx context.Context, db *gorm.DB, policy KeepPolicy) (int64, int64, error) {
	policy = policy.Normalize()
	now := time.Now()

	reads, err := deleteOlderThan(ctx, db, now.AddDate(0, 0, -policy.ReadDays), false)
	if err != nil {
		return reads, 0, err
	}
	writes, err := deleteOlderThan(ctx, db, now.AddDate(0, 0, -policy.WriteDays), true)
	if err != nil {
		return reads, writes, err
	}
	return reads, writes, nil
}

// deleteOlderThan writes=true 删写请求，false 删读请求
func deleteOlderThan(ctx context.Context, db *gorm.DB, deadline time.Time, writes bool) (int64, error) {
	var total int64
	cond := "method IN ('GET','HEAD')"
	if writes {
		cond = "method NOT IN ('GET','HEAD')"
	}
	for {
		select {
		case <-ctx.Done():
			return total, ctx.Err()
		default:
		}
		sub := db.Model(&model.AccessLog{}).Select("id").
			Where("ts < ?", deadline).Where(cond).Limit(5000)
		res := db.WithContext(ctx).
			Where("id IN (?)", sub).Delete(&model.AccessLog{})
		if res.Error != nil {
			return total, res.Error
		}
		total += res.RowsAffected
		if res.RowsAffected < 5000 {
			return total, nil
		}
	}
}

// StartRetention 每天跑一次清理
func StartRetention(ctx context.Context, db *gorm.DB, logger *zap.Logger, policy KeepPolicy) {
	policy = policy.Normalize()
	go func() {
		// 启动后先等 10 分钟，避免和开机的其它任务抢
		timer := time.NewTimer(10 * time.Minute)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				reads, writes, err := Cleanup(ctx, db, policy)
				if err != nil {
					logger.Warn("访问日志过期清理失败", zap.Error(err),
						zap.Int("read_days", policy.ReadDays), zap.Int("write_days", policy.WriteDays))
				} else if reads > 0 || writes > 0 {
					logger.Info("访问日志过期清理完成",
						zap.Int64("deleted_reads", reads), zap.Int64("deleted_writes", writes),
						zap.Int("read_days", policy.ReadDays), zap.Int("write_days", policy.WriteDays))
				}
				timer.Reset(24 * time.Hour)
			}
		}
	}()
}
