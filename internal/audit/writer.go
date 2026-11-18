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

// Cleanup 删除超过 keepDays 的日志。返回删除行数。
//
// 用分批删除：一次性 DELETE 几十万行会长时间持锁，把线上写入卡住。
func Cleanup(ctx context.Context, db *gorm.DB, keepDays int) (int64, error) {
	if keepDays <= 0 {
		keepDays = 30
	}
	deadline := time.Now().Add(-time.Duration(keepDays) * 24 * time.Hour)
	var total int64
	for {
		select {
		case <-ctx.Done():
			return total, ctx.Err()
		default:
		}
		res := db.WithContext(ctx).
			Where("id IN (?)", db.Model(&model.AccessLog{}).
				Select("id").Where("ts < ?", deadline).Limit(5000)).
			Delete(&model.AccessLog{})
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
func StartRetention(ctx context.Context, db *gorm.DB, logger *zap.Logger, keepDays int) {
	if keepDays <= 0 {
		return
	}
	go func() {
		// 启动后先等 10 分钟，避免和开机的其它任务抢
		timer := time.NewTimer(10 * time.Minute)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				n, err := Cleanup(ctx, db, keepDays)
				if err != nil {
					logger.Warn("访问日志过期清理失败", zap.Error(err))
				} else if n > 0 {
					logger.Info("访问日志过期清理完成", zap.Int64("deleted", n), zap.Int("keep_days", keepDays))
				}
				timer.Reset(24 * time.Hour)
			}
		}
	}()
}
