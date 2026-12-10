package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/metrics"
)

// HandlerRegistry 任务名 → 构造还原函数（payload → Job）。
// 注册发生在 bootstrap（显式，D03/D06——无反射类型还原）。
type HandlerRegistry map[string]func(payload []byte) (Job, error)

// Worker 队列消费进程（`app queue:work` 对应物）：
// 并发认领（SKIP LOCKED）、租约超时重投、指数退避重试、失败入档、优雅停机。
type Worker struct {
	db          *database.DB
	handlers    HandlerRegistry
	concurrency int
	lease       time.Duration // 任务租约（超时视为 worker 死亡，重投）
	pollEvery   time.Duration
	logger      *slog.Logger
	metrics     *metrics.Metrics
}

// WorkerOption Worker 选项。
type WorkerOption func(*Worker)

// WithConcurrency 并发度（默认 4）。
func WithConcurrency(n int) WorkerOption { return func(w *Worker) { w.concurrency = n } }

// WithLease 任务租约时长（默认 5 分钟）。
func WithLease(d time.Duration) WorkerOption { return func(w *Worker) { w.lease = d } }

// WithPollInterval 轮询间隔（默认 500ms）。
func WithPollInterval(d time.Duration) WorkerOption { return func(w *Worker) { w.pollEvery = d } }

// WithLogger 日志。
func WithLogger(l *slog.Logger) WorkerOption { return func(w *Worker) { w.logger = l } }

// WithMetrics 指标接线（risego_queue_jobs_total / risego_queue_lag_seconds）。
func WithMetrics(m *metrics.Metrics) WorkerOption { return func(w *Worker) { w.metrics = m } }

// NewWorker 构造消费进程。
func NewWorker(db *database.DB, handlers HandlerRegistry, opts ...WorkerOption) *Worker {
	w := &Worker{
		db:          db,
		handlers:    handlers,
		concurrency: 4,
		lease:       5 * time.Minute,
		pollEvery:   500 * time.Millisecond,
		logger:      slog.Default(),
	}
	for _, f := range opts {
		f(w)
	}
	return w
}

// Run 主循环：ctx 取消后停止取新任务，等待当前任务完成（优雅停机，
// 总纲 §11.5 顺序的 queue 环节）。
func (w *Worker) Run(ctx context.Context) error {
	var wg sync.WaitGroup
	jobs := make(chan claimed)
	var workerErr error
	var once sync.Once

	// 生产者：认领任务
	go func() {
		defer close(jobs)
		ticker := time.NewTicker(w.pollEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := w.requeueExpired(ctx); err != nil {
					w.logError(err)
					continue
				}
				for i := 0; i < w.concurrency; i++ {
					c, err := w.claim(ctx)
					if err != nil {
						w.logError(err)
						break
					}
					if c == nil {
						break
					}
					select {
					case jobs <- *c:
					case <-ctx.Done():
						return
					}
				}
			}
		}
	}()

	// 消费者：并发执行
	for i := 0; i < w.concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for c := range jobs {
				if err := w.process(ctx, c); err != nil {
					once.Do(func() { workerErr = err })
				}
			}
		}()
	}
	wg.Wait()
	return workerErr
}

func (w *Worker) logError(err error) { w.logger.Error("queue worker", "msg", err.Error()) }

func (w *Worker) claim(ctx context.Context) (*claimed, error) {
	rows, err := w.db.Query(ctx, claimSQL, w.lease.Seconds())
	if err != nil {
		return nil, wrapDB(err)
	}
	defer rows.Close()
	if !rows.Next() {
		if rows.Err() != nil {
			return nil, wrapDB(rows.Err())
		}
		return nil, nil
	}
	var c claimed
	var payload string
	if err := rows.Scan(&c.ID, &c.Name, &payload, &c.Attempts, &c.MaxAttempts); err != nil {
		return nil, wrapDB(err)
	}
	c.Payload = []byte(payload)
	return &c, nil
}

func (w *Worker) requeueExpired(ctx context.Context) error {
	n, err := requeueExpired(ctx, w.db)
	if err == nil && n > 0 {
		w.logger.Warn("租约过期任务重投", "count", n)
	}
	// 队列积压秒数（risego_queue_lag_seconds）
	w.updateLag(ctx)
	return err
}

func (w *Worker) updateLag(ctx context.Context) {
	if w.metrics == nil {
		return
	}
	rows, err := w.db.Query(ctx, `SELECT EXTRACT(EPOCH FROM now() - MIN(created_at))
FROM "rise_jobs" WHERE status = 'pending'`)
	if err != nil {
		return
	}
	defer rows.Close()
	if rows.Next() {
		var lag float64
		if err := rows.Scan(&lag); err == nil {
			w.metrics.SetQueueLag("default", lag)
		}
	}
}

// process 执行单任务：成功 → 删除行；失败 → 重试或入档（至少一次语义）。
func (w *Worker) process(ctx context.Context, c claimed) error {
	build, ok := w.handlers[c.Name]
	if !ok {
		return w.fail(ctx, c, "未注册的任务处理器: "+c.Name)
	}
	job, err := build(c.Payload)
	if err != nil {
		return w.fail(ctx, c, "payload 还原失败: "+err.Error())
	}
	// 任务执行超时受租约约束；panic → 视为任务失败走重试/入档（失败矩阵 #8）
	runCtx, cancel := context.WithTimeout(ctx, w.lease)
	defer cancel()
	runErr := func() (err error) {
		defer func() {
			if r := recover(); r != nil {
				w.logger.Error("job panic", "name", c.Name, "id", c.ID, "panic", r)
				err = errs.Wrap(fmt.Errorf("panic: %v", r), "internal_error", "任务 panic")
			}
		}()
		return job.Handle(runCtx)
	}()
	if runErr != nil {
		if ctx.Err() != nil {
			// 优雅停机：当前任务将因租约到期被重投（至少一次）
			w.logger.Warn("shutdown: 任务将由租约重投", "name", c.Name, "id", c.ID)
			return nil
		}
		w.metrics.IncQueueJob(c.Name, "retry")
		return w.fail(ctx, c, err.Error())
	}
	w.metrics.IncQueueJob(c.Name, "done")
	return w.complete(ctx, c)
}

func (w *Worker) complete(ctx context.Context, c claimed) error {
	_, err := w.db.Raw(ctx, `DELETE FROM "rise_jobs" WHERE id = $1`, c.ID)
	if err != nil {
		return wrapDB(err)
	}
	w.logger.Info("job done", "name", c.Name, "id", c.ID)
	return nil
}

func (w *Worker) fail(ctx context.Context, c claimed, msg string) error {
	next := c.Attempts + 1
	if next >= c.MaxAttempts {
		w.metrics.IncQueueJob(c.Name, "failed")
		// 超过最大次数 → rise_failed_jobs（总纲 §9.2）
		_, err := w.db.Raw(ctx, `INSERT INTO "rise_failed_jobs" (name, payload, error)
SELECT name, payload, $2 FROM "rise_jobs" WHERE id = $1`, c.ID, msg)
		if err != nil {
			return wrapDB(err)
		}
		_, err = w.db.Raw(ctx, `DELETE FROM "rise_jobs" WHERE id = $1`, c.ID)
		if err != nil {
			return wrapDB(err)
		}
		w.logger.Error("job failed permanently", "name", c.Name, "id", c.ID, "error", msg)
		return nil
	}
	// 重试：指数退避
	runAt := time.Now().UTC().Add(backoff(next))
	_, err := w.db.Raw(ctx, `UPDATE "rise_jobs" SET status = 'pending', attempts = $2,
run_at = $3, last_error = $4 WHERE id = $1`, c.ID, next, runAt, msg)
	if err != nil {
		return wrapDB(err)
	}
	w.logger.Warn("job retry scheduled", "name", c.Name, "id", c.ID,
		"attempt", next, "error", msg, "run_at", runAt.Format(time.RFC3339))
	return nil
}

// Failed 列出失败任务（app queue:failed 用）。
func (w *Worker) Failed(ctx context.Context, limit int) ([]map[string]any, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	rows, err := w.db.Query(ctx,
		`SELECT id, name, payload::text AS payload, error, failed_at FROM "rise_failed_jobs" ORDER BY id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, wrapDB(err)
	}
	defer rows.Close()
	out := make([]map[string]any, 0, limit)
	fds := rows.FieldDescriptions()
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			return nil, wrapDB(err)
		}
		m := map[string]any{}
		for i, fd := range fds {
			m[fd.Name] = vals[i]
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// RetryFailed 重投失败任务（app queue:retry 用）。
func (w *Worker) RetryFailed(ctx context.Context, ids []int64) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	var n int64
	for _, id := range ids {
		row, err := w.db.Query(ctx, `SELECT name, payload FROM "rise_failed_jobs" WHERE id = $1`, id)
		if err != nil {
			return n, wrapDB(err)
		}
		if !row.Next() {
			row.Close()
			continue
		}
		var name, payload string
		if err := row.Scan(&name, &payload); err != nil {
			row.Close()
			return n, wrapDB(err)
		}
		row.Close()
		if _, err := w.db.Raw(ctx, `INSERT INTO "rise_jobs" (name, payload) VALUES ($1, $2)
ON CONFLICT DO NOTHING`, name, payload); err != nil {
			return n, wrapDB(err)
		}
		if _, err := w.db.Raw(ctx, `DELETE FROM "rise_failed_jobs" WHERE id = $1`, id); err != nil {
			return n, wrapDB(err)
		}
		n++
	}
	return n, nil
}

// decodePayload 供注册函数使用（payload → 具体任务结构）。
func decodePayload[T any](payload []byte) (T, error) {
	var out T
	if err := json.Unmarshal(payload, &out); err != nil {
		return out, errs.Wrap(err, "invalid_argument", "queue: payload 解析失败")
	}
	return out, nil
}

// Decoder 导出 payload 还原助手（注册函数用）。
func Decoder[T any](payload []byte) (T, error) { return decodePayload[T](payload) }
