package queue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/metrics"
)

// HandlerRegistry 任务名 → 构造还原函数（payload → Job）。
// 注册发生在 bootstrap（显式，D03/D06——无反射类型还原）。
type HandlerRegistry map[string]func(payload []byte) (Job, error)

// Worker 队列消费进程（`app queue:work` 对应物）：
// 并发认领、租约超时重投、指数退避重试、失败入档、优雅停机。
// 经 Backend 抽象支持 PG（D13 默认）与 Redis（v1.1）驱动（ADR-008）。
type Worker struct {
	backend         Backend
	handlers        HandlerRegistry
	concurrency     int
	lease           time.Duration
	pollEvery       time.Duration
	logger          *slog.Logger
	metrics         *metrics.Metrics
	leaseRenewal    bool
	lagEvery        time.Duration
	queueName       string
	shutdownTimeout *time.Duration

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

// WithShutdownTimeout 设置优雅停机时等待在途任务完成的宽限期（默认 30s，与文档 02 §5 对齐）。
// 宽限期满仍有任务未完成时取消任务 ctx 并按失败/重试路径立即重排，不再依赖租约过期；
// d <= 0 时 Worker.Run 启动校验返回 invalid_argument。
func WithShutdownTimeout(d time.Duration) WorkerOption {
	return func(w *Worker) {
		if w == nil {
			return
		}
		v := d
		w.shutdownTimeout = &v
	}
}

const defaultShutdownTimeout = 30 * time.Second

func (w *Worker) shutdownTimeoutValue() time.Duration {
	if w.shutdownTimeout == nil {
		return defaultShutdownTimeout
	}
	return *w.shutdownTimeout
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

// Run 主循环：ctx 取消后停止取新任务，等待在途任务在 shutdownTimeout 宽限期内完成；
// 宽限期满取消在途任务 ctx 并按失败重试路径重排（不再依赖租约过期）。
func (w *Worker) Run(ctx context.Context) error { return w.run(ctx, false) }

// RunOnce 执行一轮认领/消费（含租约过期重投与到期任务处理）后返回；
// 停机仍遵循 shutdownTimeout 与优雅排空语义（v1.7.15 运维补齐，供 queue:work --once 与脚本使用）。
func (w *Worker) RunOnce(ctx context.Context) error { return w.run(ctx, true) }

func (w *Worker) run(ctx context.Context, once bool) error {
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

	// 在途任务生命周期与停机信号解耦（保留调用方 ctx 的值），由宽限期后 cancelJobs 强制取消。
	jobBase := context.WithoutCancel(ctx)
	jobsCtx, cancelJobs := context.WithCancel(jobBase)
	defer cancelJobs()
	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()

	jobs := make(chan Claimed)
	idle := make(chan struct{}, w.concurrency)
	for i := 0; i < w.concurrency; i++ {
		idle <- struct{}{}
	}
	var workerErr error
	var errOnce sync.Once

	var workersWG sync.WaitGroup
	for i := 0; i < w.concurrency; i++ {
		workersWG.Add(1)
		go func() {
			defer workersWG.Done()
			for c := range jobs {
				err := w.process(jobsCtx, c)
				idle <- struct{}{}
				if err != nil {
					errOnce.Do(func() { workerErr = err })
				}
			}
		}()
	}

	var auxWG sync.WaitGroup
	if w.metrics != nil && w.lagEvery > 0 {
		auxWG.Add(1)
		go func() {
			defer auxWG.Done()
			name := w.queueName
			if name == "" {
				name = "default"
			}
			ticker := time.NewTicker(w.lagEvery)
			defer ticker.Stop()
			collect := func() {
				lag, err := w.backend.Lag(runCtx)
				if err != nil {
					w.logError(err)
					return
				}
				w.metrics.SetQueueLag(name, lag)
			}
			collect()
			for {
				select {
				case <-runCtx.Done():
					return
				case <-ticker.C:
					collect()
				}
			}
		}()
	}

	var loopErr error
	loopDone := make(chan struct{})
	go func() {
		defer close(loopDone)
		defer close(jobs)
		// v1.7.4 P-06：空轮询指数退避（pollEvery 起，封顶 5s），有任务立即复位。
		backoff := w.pollEvery
		const maxBackoff = 5 * time.Second
		timer := time.NewTimer(backoff)
		defer timer.Stop()
		for {
			if once {
				// once 模式立即认领并持续排空到无任务为止，不等待 poll/退避周期。
				select {
				case <-runCtx.Done():
					return
				default:
				}
			} else {
				select {
				case <-runCtx.Done():
					return
				case <-timer.C:
				}
			}
			busy := false
			if n, err := w.backend.RequeueExpired(runCtx); err != nil {
				w.logError(err)
				if once {
					loopErr = err
					cancelRun()
					return
				}
			} else if n > 0 {
				busy = true
				w.logger.Warn("租约过期任务重投", "count", n)
			}
			// P-10：后端实现 BatchClaimer 时按空闲 worker 数一次往返批量认领；
			// 未实现的自定义后端保持逐条 Claim 兼容路径。
			usedBatch := false
			if bc, ok := w.backend.(BatchClaimer); ok {
				if free := len(idle); free > 0 {
					items, err := bc.ClaimBatch(runCtx, w.lease, free)
					usedBatch = true
					if err != nil {
						w.logError(err)
						if once {
							loopErr = err
							cancelRun()
							return
						}
					} else if len(items) > 0 {
						busy = true
						for i := range items {
							select {
							case <-idle:
							case <-runCtx.Done():
								w.requeueUnstartedList(items[i:], "shutdown/once cancel before dispatch")
								return
							}
							select {
							case jobs <- items[i]:
								// token 所有权移交给 worker，process 完成后归还
							case <-runCtx.Done():
								idle <- struct{}{}
								w.requeueUnstartedList(items[i:], "shutdown/once cancel before dispatch")
								return
							}
						}
					}
				}
			}
			if !usedBatch {
			claimLoop:
				for i := 0; i < w.concurrency; i++ {
					// 仅在存在空闲 worker 时认领，避免已认领任务在 channel 中排队耗尽租约。
					select {
					case <-idle:
					case <-runCtx.Done():
						return
					default:
						break claimLoop
					}
					c, err := w.backend.Claim(runCtx, w.lease)
					if err != nil {
						idle <- struct{}{}
						w.logError(err)
						if once {
							loopErr = err
							cancelRun()
							return
						}
						break claimLoop
					}
					if c == nil {
						idle <- struct{}{}
						break claimLoop
					}
					busy = true
					select {
					case jobs <- *c:
						// token 所有权移交给 worker，process 完成后归还
					case <-runCtx.Done():
						idle <- struct{}{}
						// 已认领但未派发的任务按原 attempt 立即重排，不消耗尝试次数。
						w.requeueUnstarted(*c, "shutdown/once cancel before dispatch")
						return
					}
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
			if once && !busy && len(idle) == w.concurrency {
				// 本轮无到期任务且全部 worker 空闲：once 排空完成。
				cancelRun()
				return
			}
		}
	}()

	<-runCtx.Done()
	// 宽限期从停机信号开始计时（含等待轮询协程退出与未派发任务重排清理）。
	shutdownTimeout := w.shutdownTimeoutValue()
	timer := time.NewTimer(shutdownTimeout)
	defer timer.Stop()
	// 等待轮询协程退出并关闭 jobs，确保不再认领新任务。
	<-loopDone

	workersDone := make(chan struct{})
	go func() {
		workersWG.Wait()
		close(workersDone)
	}()
	var shutdownErr error
	select {
	case <-workersDone:
	case <-timer.C:
		// 优先判定 worker 是否已在计时器到期前完成，避免双重就绪误报超时。
		select {
		case <-workersDone:
		default:
			w.logger.Warn("queue shutdown timeout: canceling in-flight jobs", "timeout", shutdownTimeout)
			shutdownErr = errs.NewError("timeout", "queue: 停机等待在途任务超时，已取消在途任务")
			cancelJobs()
			// 在途任务必须尊重 ctx；取消后等待其退出以便安全归还/重排。
			<-workersDone
		}
	}
	auxWG.Wait()
	if shutdownErr != nil {
		return shutdownErr
	}
	if workerErr != nil {
		return workerErr
	}
	return loopErr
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
	case w.shutdownTimeoutValue() <= 0:
		return errs.NewError("invalid_argument", "queue: Worker shutdown timeout 必须 > 0")
	case w.logger == nil:
		return errs.NewError("invalid_argument", "queue: Worker logger 不能为 nil")
	}
	return nil
}

func (w *Worker) logError(err error) { w.logger.Error("queue worker", "msg", err.Error()) }

func (w *Worker) process(ctx context.Context, c Claimed) (retErr error) {
	ctx, span := startQueueProcessSpan(ctx, c.Name, c.ID, c.TraceID, c.Attempts)
	defer func() { endQueueSpan(span, retErr) }()
	logger := w.logger
	if c.TraceID != "" {
		logger = w.logger.With("trace_id", c.TraceID)
	}
	build, ok := w.handlers[c.Name]
	if !ok {
		msg := "未注册的任务处理器: " + c.Name
		setQueueSpanResult(span, "failed")
		recordQueueSpanError(span, errors.New(msg))
		w.incQueueJob(c.Name, "failed")
		w.observeQueueJobDuration(c.Name, "failed", 0)
		return w.fail(context.WithoutCancel(ctx), c, c.MaxAttempts, time.Now(), msg)
	}
	job, err := buildJob(logger, c, build)
	if err != nil {
		msg := "payload 还原失败: " + err.Error()
		setQueueSpanResult(span, "failed")
		recordQueueSpanError(span, errors.New(msg))
		w.incQueueJob(c.Name, "failed")
		w.observeQueueJobDuration(c.Name, "failed", 0)
		return w.fail(context.WithoutCancel(ctx), c, c.MaxAttempts, time.Now(), msg)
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
		interval := w.lease / 3
		if interval <= 0 {
			interval = w.lease
		}
		// 续期协程使用独立取消 ctx，并在 process 返回前取消并 join，
		// 保证任务完成/停机时不遗留续期 goroutine 或迟到续期。
		renewCtx, cancelRenew := context.WithCancel(ctx)
		var renewWG sync.WaitGroup
		renewWG.Add(1)
		go func() {
			defer renewWG.Done()
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-renewCtx.Done():
					return
				case <-ticker.C:
					if err := renewer.RenewLease(renewCtx, c, w.lease); err != nil {
						if renewCtx.Err() != nil {
							return
						}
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
		defer func() {
			cancelRenew()
			renewWG.Wait()
		}()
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
		next := c.Attempts + 1
		// 指标 result 语义（docs/observability.md）：达到最大尝试次数归档失败记 failed，
		// 否则进入重试队列记 retry；与 PostgresBackend.Fail 的归档条件一致。
		result := "retry"
		if next >= c.MaxAttempts {
			result = "failed"
		}
		if ctx.Err() != nil {
			// 停机宽限期超时：任务 ctx 被取消，立即按失败重试路径重排，避免依赖租约过期。
			setQueueSpanResult(span, result)
			recordQueueSpanError(span, runErr)
			w.observeQueueJobDuration(c.Name, result, duration)
			w.incQueueJob(c.Name, result)
			logger.Warn("shutdown timeout: requeue interrupted job", "name", c.Name, "id", c.ID, "error", runErr.Error())
			return w.fail(context.WithoutCancel(ctx), c, next, time.Now().UTC(), runErr.Error())
		}
		setQueueSpanResult(span, result)
		recordQueueSpanError(span, runErr)
		w.observeQueueJobDuration(c.Name, result, duration)
		w.incQueueJob(c.Name, result)
		logger.Warn("job failed", "name", c.Name, "id", c.ID, "error", runErr.Error())
		return w.fail(context.WithoutCancel(ctx), c, next, time.Now().UTC().Add(backoff(next)), runErr.Error())
	}
	setQueueSpanResult(span, "done")
	w.observeQueueJobDuration(c.Name, "done", duration)
	w.incQueueJob(c.Name, "done")
	return w.complete(context.WithoutCancel(ctx), c)
}

// buildJob 调用注册的构造器并隔离 panic/nil Job，避免单个坏 payload 击穿 worker 进程。
func buildJob(logger *slog.Logger, c Claimed, build func([]byte) (Job, error)) (job Job, err error) {
	defer func() {
		if r := recover(); r != nil {
			logger.Error("job builder panic", "name", c.Name, "id", c.ID, "panic", r)
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	job, err = build(c.Payload)
	if err == nil && job == nil {
		err = errors.New("handler 返回 nil Job")
	}
	return job, err
}

// requeueUnstarted 对已认领但尚未进入 process 的任务按原 attempt 立即重排（不消耗尝试次数）。
func (w *Worker) requeueUnstarted(c Claimed, reason string) {
	w.requeueUnstartedList([]Claimed{c}, reason)
}

// requeueUnstartedList 以单次 5s 共享预算重排未派发任务，避免停机清理随条数线性拉长；
// 预算耗尽后剩余任务由租约过期重投兜底（至少一次语义）。
func (w *Worker) requeueUnstartedList(items []Claimed, reason string) {
	if len(items) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), workerDBTimeout)
	defer cancel()
	requeued := 0
	for i, c := range items {
		if err := ctx.Err(); err != nil {
			w.logError(errs.Wrap(err, "timeout", fmt.Sprintf(
				"queue: 停机重排未派发任务超时，剩余 %d 条依赖租约过期重投", len(items)-i)))
			break
		}
		if err := w.fail(ctx, c, c.Attempts, time.Now().UTC(), reason); err != nil {
			w.logError(err)
			continue
		}
		requeued++
	}
	if requeued > 0 {
		w.logger.Warn("queue requeued unstarted jobs on shutdown", "count", requeued, "reason", reason)
	}
}

// workerDBTimeout 单次收尾 DB 写（complete/fail）的独立超时预算，避免 DB 卡顿阻塞停机/完成路径。
const workerDBTimeout = 5 * time.Second

// workerDBContext 派生脱离父取消的收尾 ctx：有现有 deadline（如批量重排共享预算）时保留，
// 否则使用独立 5s 超时。
func workerDBContext(ctx context.Context) (context.Context, context.CancelFunc) {
	base := context.WithoutCancel(ctx)
	if dl, ok := ctx.Deadline(); ok {
		return context.WithDeadline(base, dl)
	}
	return context.WithTimeout(base, workerDBTimeout)
}

// complete/fail 在 FencedBackend 上执行带租约 token 的操作，旧 Backend 回退旧方法；
// 收尾操作使用脱离原 ctx 取消的独立超时上下文或保留已有共享预算 deadline。
func (w *Worker) complete(ctx context.Context, c Claimed) error {
	ctx, cancel := workerDBContext(ctx)
	defer cancel()
	var err error
	if fb, ok := w.backend.(FencedBackend); ok {
		err = fb.CompleteClaimed(ctx, c)
	} else {
		err = w.backend.Complete(ctx, c.ID)
	}
	return w.handleLeaseResult("complete", c, err)
}

func (w *Worker) fail(ctx context.Context, c Claimed, nextAttempt int, runAt time.Time, lastErr string) error {
	ctx, cancel := workerDBContext(ctx)
	defer cancel()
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
