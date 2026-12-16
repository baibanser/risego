package queue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/metrics"
)

// HandlerRegistry 任务名 → 构造还原函数（payload → Job）。
// 注册发生在 bootstrap（显式，D03/D06——无反射类型还原）。
type HandlerRegistry map[string]func(payload []byte) (Job, error)

// Worker 队列消费进程（`app queue:work` 对应物）：
// 并发认领、租约超时重投、指数退避重试、失败入档、优雅停机。
// 经 Backend 抽象支持 PG（D13 默认）与 Redis（v1.1）驱动（ADR-008）。
type Worker struct {
	backend      Backend
	handlers     HandlerRegistry
	concurrency  int
	lease        time.Duration
	pollEvery    time.Duration
	logger       *slog.Logger
	metrics      *metrics.Metrics
	leaseRenewal bool
	lagEvery     time.Duration
	queueName    string

	runMu   sync.Mutex
	running bool
}

// WorkerOption Worker 选项。
type WorkerOption func(*Worker)

func WithConcurrency(n int) WorkerOption            { return func(w *Worker) { w.concurrency = n } }
func WithLease(d time.Duration) WorkerOption        { return func(w *Worker) { w.lease = d } }
func WithPollInterval(d time.Duration) WorkerOption { return func(w *Worker) { w.pollEvery = d } }
func WithLogger(l *slog.Logger) WorkerOption        { return func(w *Worker) { w.logger = l } }
func WithMetrics(m *metrics.Metrics) WorkerOption   { return func(w *Worker) { w.metrics = m } }

// WithLagMetrics 显式开启队列积压 Lag 周期采集（v1.7.7 阶段2）：Worker.Run 期间
// 按 interval 调用 Backend.Lag 并上报 risego_queue_lag_seconds{queue=queueName}；
// 随 Worker ctx 停止，无全局 goroutine。未配置时不启动采集（保持既有语义）。
func WithLagMetrics(queueName string, interval time.Duration) WorkerOption {
	return func(w *Worker) {
		w.queueName = queueName
		w.lagEvery = interval
	}
}

// WithLeaseRenewal 控制是否对实现了 RenewingBackend 且带 ClaimToken 的后端
// 自动续期（v1.7.0，ADR-025）；默认启用，显式 false 时保留 lease 超时语义。
func WithLeaseRenewal(enabled bool) WorkerOption {
	return func(w *Worker) { w.leaseRenewal = enabled }
}

// NewWorker 构造消费进程（ADR-008：经 Backend 抽象支持 PG/Redis）。
// handlers 在构造时复制快照，调用方后续修改原 map 不影响已创建 Worker。
func NewWorker(backend Backend, handlers HandlerRegistry, opts ...WorkerOption) *Worker {
	hs := make(HandlerRegistry, len(handlers))
	for k, v := range handlers {
		hs[k] = v
	}
	w := &Worker{
		backend:      backend,
		handlers:     hs,
		concurrency:  4,
		lease:        5 * time.Minute,
		pollEvery:    500 * time.Millisecond,
		logger:       slog.Default(),
		leaseRenewal: true,
	}
	for _, f := range opts {
		f(w)
	}
	return w
}

// Run 主循环：ctx 取消后停止取新任务，等待当前任务完成（优雅停机）。
func (w *Worker) Run(ctx context.Context) error {
	if err := w.validate(); err != nil {
		return err
	}
	w.runMu.Lock()
	if w.running {
		w.runMu.Unlock()
		return errs.NewError("conflict", "queue: Worker 已在运行，不能重复启动")
	}
	w.running = true
	w.runMu.Unlock()
	defer func() {
		w.runMu.Lock()
		w.running = false
		w.runMu.Unlock()
	}()

	var wg sync.WaitGroup
	jobs := make(chan Claimed)
	var workerErr error
	var once sync.Once

	go func() {
		defer close(jobs)
		// v1.7.4 P-06：空轮询指数退避（pollEvery 起，封顶 5s），有任务立即复位。
		backoff := w.pollEvery
		const maxBackoff = 5 * time.Second
		timer := time.NewTimer(backoff)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				busy := false
				if n, err := w.backend.RequeueExpired(ctx); err != nil {
					w.logError(err)
				} else if n > 0 {
					busy = true
					w.logger.Warn("租约过期任务重投", "count", n)
				}
				for i := 0; i < w.concurrency; i++ {
					c, err := w.backend.Claim(ctx, w.lease)
					if err != nil {
						w.logError(err)
						break
					}
					if c == nil {
						break
					}
					busy = true
					select {
					case jobs <- *c:
					case <-ctx.Done():
						return
					}
				}
				if busy {
					backoff = w.pollEvery
				} else {
					backoff *= 2
					if backoff > maxBackoff {
						backoff = maxBackoff
					}
				}
				timer.Reset(backoff)
			}
		}
	}()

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
	if w.metrics != nil && w.lagEvery > 0 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			name := w.queueName
			if name == "" {
				name = "default"
			}
			ticker := time.NewTicker(w.lagEvery)
			defer ticker.Stop()
			collect := func() {
				lag, err := w.backend.Lag(ctx)
				if err != nil {
					w.logError(err)
					return
				}
				w.metrics.SetQueueLag(name, lag)
			}
			collect()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					collect()
				}
			}
		}()
	}
	wg.Wait()
	return workerErr
}

// validate 启动前校验配置，避免运行期 panic/空消费者。
func (w *Worker) validate() error {
	switch {
	case w.backend == nil:
		return errs.NewError("invalid_argument", "queue: Worker backend 不能为 nil")
	case w.concurrency <= 0:
		return errs.NewError("invalid_argument", "queue: Worker concurrency 必须 > 0")
	case w.lease <= 0:
		return errs.NewError("invalid_argument", "queue: Worker lease 必须 > 0")
	case w.pollEvery <= 0:
		return errs.NewError("invalid_argument", "queue: Worker poll interval 必须 > 0")
	}
	return nil
}

func (w *Worker) logError(err error) { w.logger.Error("queue worker", "msg", err.Error()) }

func (w *Worker) process(ctx context.Context, c Claimed) error {
	logger := w.logger
	if c.TraceID != "" {
		logger = w.logger.With("trace_id", c.TraceID)
	}
	build, ok := w.handlers[c.Name]
	if !ok {
		w.incQueueJob(c.Name, "failed")
		return w.fail(context.WithoutCancel(ctx), c, c.MaxAttempts, time.Now(), "未注册的任务处理器: "+c.Name)
	}
	job, err := build(c.Payload)
	if err != nil {
		w.incQueueJob(c.Name, "failed")
		return w.fail(context.WithoutCancel(ctx), c, c.MaxAttempts, time.Now(), "payload 还原失败: "+err.Error())
	}
	baseCtx := WithTraceIDValue(ctx, c.TraceID)
	renewer, canRenew := w.backend.(RenewingBackend)
	renewActive := w.leaseRenewal && canRenew && c.ClaimToken != ""
	var runCtx context.Context
	var cancel context.CancelFunc
	if renewActive {
		runCtx, cancel = context.WithCancel(baseCtx)
	} else {
		runCtx, cancel = context.WithTimeout(baseCtx, w.lease)
	}
	defer cancel()
	var leaseLost atomic.Bool
	if renewActive {
		done := make(chan struct{})
		interval := w.lease / 3
		if interval <= 0 {
			interval = w.lease
		}
		go func() {
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-done:
					return
				case <-ctx.Done():
					return
				case <-ticker.C:
					if err := renewer.RenewLease(ctx, c, w.lease); err != nil {
						if errors.Is(err, errs.ErrConflict) {
							logger.Warn("queue lease lost during handling", "name", c.Name, "id", c.ID, "msg", err.Error())
							leaseLost.Store(true)
							cancel()
							return
						}
						logger.Warn("queue lease renew failed", "name", c.Name, "id", c.ID, "msg", err.Error())
					}
				}
			}
		}()
		defer close(done)
	}
	started := time.Now()
	runErr := func() (err error) {
		defer func() {
			if r := recover(); r != nil {
				logger.Error("job panic", "name", c.Name, "id", c.ID, "panic", r)
				err = errs.Wrap(fmt.Errorf("panic: %v", r), "internal_error", "任务 panic")
			}
		}()
		return job.Handle(runCtx)
	}()
	duration := time.Since(started)
	if leaseLost.Load() {
		logger.Warn("queue lease lost: 放弃本次处理结果", "name", c.Name, "id", c.ID)
		return nil
	}
	if runErr != nil {
		if ctx.Err() != nil {
			logger.Warn("shutdown: 任务将由租约重投", "name", c.Name, "id", c.ID)
			return nil
		}
		w.observeQueueJobDuration(c.Name, "retry", duration)
		w.incQueueJob(c.Name, "retry")
		next := c.Attempts + 1
		logger.Warn("job failed", "name", c.Name, "id", c.ID, "error", runErr.Error())
		return w.fail(ctx, c, next, time.Now().UTC().Add(backoff(next)), runErr.Error())
	}
	w.observeQueueJobDuration(c.Name, "done", duration)
	w.incQueueJob(c.Name, "done")
	return w.complete(ctx, c)
}

// complete/fail 在 FencedBackend 上执行带租约 token 的操作，旧 Backend 回退旧方法。
func (w *Worker) complete(ctx context.Context, c Claimed) error {
	var err error
	if fb, ok := w.backend.(FencedBackend); ok {
		err = fb.CompleteClaimed(ctx, c)
	} else {
		err = w.backend.Complete(ctx, c.ID)
	}
	return w.handleLeaseResult("complete", c, err)
}

func (w *Worker) fail(ctx context.Context, c Claimed, nextAttempt int, runAt time.Time, lastErr string) error {
	var err error
	if fb, ok := w.backend.(FencedBackend); ok {
		err = fb.FailClaimed(ctx, c, nextAttempt, runAt, lastErr)
	} else {
		err = w.backend.Fail(ctx, c, nextAttempt, runAt, lastErr)
	}
	return w.handleLeaseResult("fail", c, err)
}

// handleLeaseResult 租约失效属于可预期竞态（旧 Worker 已被重投接管），
// 记 warn 并视为已处理，不中断 Worker 主循环。
func (w *Worker) handleLeaseResult(op string, c Claimed, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, errs.ErrConflict) {
		w.logger.Warn("queue lease lost", "op", op, "name", c.Name, "id", c.ID, "msg", err.Error())
		return nil
	}
	return err
}

func (w *Worker) incQueueJob(queueName, result string) {
	if w.metrics != nil {
		w.metrics.IncQueueJob(queueName, result)
	}
}

func (w *Worker) observeQueueJobDuration(queueName, result string, d time.Duration) {
	if w.metrics != nil {
		w.metrics.ObserveQueueJobDuration(queueName, result, d)
	}
}

// Failed 列出失败任务。
func (w *Worker) Failed(ctx context.Context, limit int) ([]FailedJob, error) {
	return w.backend.Failed(ctx, limit)
}

// RetryFailed 重投失败任务。
func (w *Worker) RetryFailed(ctx context.Context, ids []string) (int64, error) {
	return w.backend.RetryFailed(ctx, ids)
}
