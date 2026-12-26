//go:build integration

package risego_test

import (
	"context"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/internal/testpg"
	"github.com/baibanser/risego/v2/queue"
	"github.com/baibanser/risego/v2/schedule"
)

// eventLog 记录跨阶段/真实组件回调的事件顺序（测试只读快照）。
type eventLog struct {
	mu     sync.Mutex
	events []string
	notify chan struct{}
}

func newEventLog() *eventLog {
	return &eventLog{notify: make(chan struct{}, 1)}
}

func (l *eventLog) add(name string) {
	l.mu.Lock()
	l.events = append(l.events, name)
	l.mu.Unlock()
	select {
	case l.notify <- struct{}{}:
	default:
	}
}

func (l *eventLog) snapshot() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.events...)
}

func (l *eventLog) wait(t *testing.T, name string, timeout time.Duration) {
	t.Helper()
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		l.mu.Lock()
		for _, e := range l.events {
			if e == name {
				l.mu.Unlock()
				return
			}
		}
		l.mu.Unlock()
		select {
		case <-l.notify:
		case <-deadline.C:
			t.Fatalf("等待事件 %q 超时，当前事件: %v", name, l.snapshot())
		}
	}
}

func waitSignal(t *testing.T, name string, ch <-chan struct{}, timeout time.Duration) {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-ch:
	case <-timer.C:
		t.Fatalf("等待信号 %q 超时", name)
	}
}

func openLifecycleDB(t *testing.T, ctx context.Context) *database.DB {
	t.Helper()
	pool, err := database.Open(ctx, database.Options{DSN: testpg.DSN(t)})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	db := database.New(pool, database.WithOnCommitConfig(database.OnCommitConfig{Workers: 1, Queue: 8}))
	t.Cleanup(db.Close)
	if err := queue.EnsureTables(ctx, db); err != nil {
		t.Fatalf("queue.EnsureTables: %v", err)
	}
	return db
}

func openLifecycleRedis(t *testing.T, ctx context.Context) *goredis.Client {
	t.Helper()
	addr := os.Getenv("RISEGO_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("未设置 RISEGO_TEST_REDIS_ADDR，跳过生命周期 Redis 集成测试")
	}
	rdb := goredis.NewClient(&goredis.Options{Addr: addr})
	t.Cleanup(func() { _ = rdb.Close() })
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Fatalf("已设置 RISEGO_TEST_REDIS_ADDR 但 Redis 不可达: %v", err)
	}
	return rdb
}

// lifecycleJob 测试用阻塞任务：Dispatch 侧只序列化 ID，Worker 侧通过 HandlerRegistry 重建并注入屏障。
type lifecycleJob struct {
	ID        int64 `json:"id"`
	started   chan struct{}
	release   chan struct{}
	completed *atomic.Bool
	events    *eventLog
}

func (j *lifecycleJob) Name() string { return "lifecycle.block" }

func (j *lifecycleJob) Handle(context.Context) error {
	close(j.started)
	<-j.release
	j.completed.Store(true)
	j.events.add("queue-job-done")
	return nil
}

// TestLifecycleIntegrationRealComponents 验证真实 App + PostgreSQL + Redis + Queue Worker + Scheduler：
// 阶段顺序固定（Scheduler → Queue → OnCommit → Flush → Close）、在途任务排空、资源真实关闭。
func TestLifecycleIntegrationRealComponents(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db := openLifecycleDB(t, ctx)
	rdb := openLifecycleRedis(t, ctx)
	events := newEventLog()

	// Scheduler：任务启动后阻塞，由外部在 StageScheduler 取消信号后放行。
	schedStarted := make(chan struct{})
	schedRelease := make(chan struct{})
	var schedCompleted atomic.Bool
	runner := schedule.New().
		WithTickInterval(5 * time.Millisecond).
		WithShutdownTimeout(150 * time.Millisecond) // < App StageScheduler 预算与 HookTimeout
	if err := runner.Add(schedule.Task{
		Name: "lifecycle.task",
		Fn: func(context.Context) error {
			close(schedStarted)
			<-schedRelease
			schedCompleted.Store(true)
			events.add("scheduler-task-done")
			return nil
		},
		Interval: time.Hour,
	}); err != nil {
		t.Fatalf("Add scheduler task: %v", err)
	}
	schedCtx, cancelSched := context.WithCancel(context.Background())
	schedDone := make(chan error, 1)
	go func() { schedDone <- runner.Run(schedCtx) }()
	waitSignal(t, "scheduler-task-start", schedStarted, 3*time.Second)

	// Queue：先投递任务，再由真实 Worker 认领并在 handler 内阻塞。
	jobStarted := make(chan struct{})
	jobRelease := make(chan struct{})
	var jobCompleted atomic.Bool
	handlers := queue.HandlerRegistry{
		"lifecycle.block": func([]byte) (queue.Job, error) {
			return &lifecycleJob{started: jobStarted, release: jobRelease, completed: &jobCompleted, events: events}, nil
		},
	}
	if err := queue.DispatchDB(ctx, db, &lifecycleJob{ID: 1}); err != nil {
		t.Fatalf("DispatchDB: %v", err)
	}
	worker := queue.NewWorker(queue.NewPostgresBackend(db), handlers,
		queue.WithConcurrency(1),
		queue.WithPollInterval(10*time.Millisecond),
		queue.WithLease(5*time.Second),
		queue.WithShutdownTimeout(250*time.Millisecond), // < App StageQueue 预算与 HookTimeout
	)
	workerCtx, cancelWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- worker.Run(workerCtx) }()
	waitSignal(t, "queue-job-start", jobStarted, 3*time.Second)

	// OnCommit：回调在提交后启动并阻塞，StageFlush 前的自动 WaitOnCommit 必须等待它。
	onCommitStarted := make(chan struct{})
	onCommitRelease := make(chan struct{})
	var onCommitCompleted atomic.Bool
	if err := db.Transaction(ctx, func(_ context.Context, tx *database.Tx) error {
		tx.OnCommit(func() {
			close(onCommitStarted)
			<-onCommitRelease
			onCommitCompleted.Store(true)
			events.add("oncommit-done")
		})
		return nil
	}); err != nil {
		t.Fatalf("Transaction OnCommit: %v", err)
	}
	waitSignal(t, "oncommit-start", onCommitStarted, 3*time.Second)

	// 预算满足严格嵌套：组件超时 150ms/250ms < HookTimeout 450ms < 阶段预算 500ms/600ms < Total 3s。
	app := risego.New(
		risego.WithDB(db),
		risego.WithShutdownConfig(risego.ShutdownConfig{
			TotalTimeout: 3 * time.Second,
			StageTimeout: map[risego.ShutdownStage]time.Duration{
				risego.StageScheduler: 500 * time.Millisecond,
				risego.StageQueue:     600 * time.Millisecond,
				risego.StageFlush:     300 * time.Millisecond,
				risego.StageClose:     500 * time.Millisecond,
			},
			HookTimeout: 450 * time.Millisecond,
		}),
	)
	app.Routes(func(*risego.Router) {})
	var schedErr, workerErr error
	app.OnShutdown(risego.StageScheduler, "scheduler", func(hctx context.Context) error {
		events.add("scheduler-cancel")
		cancelSched()
		select {
		case schedErr = <-schedDone:
			events.add("scheduler-run-done")
			return nil
		case <-hctx.Done():
			return hctx.Err()
		}
	})
	app.OnShutdown(risego.StageQueue, "queue", func(hctx context.Context) error {
		events.add("queue-cancel")
		cancelWorker()
		select {
		case workerErr = <-workerDone:
			events.add("queue-run-done")
			return nil
		case <-hctx.Done():
			return hctx.Err()
		}
	})
	app.OnShutdown(risego.StageFlush, "flush", func(context.Context) error {
		events.add("flush")
		return nil
	})
	app.OnShutdown(risego.StageClose, "record", func(context.Context) error {
		events.add("close")
		return nil
	})
	app.OnShutdown(risego.StageClose, "database", func(context.Context) error {
		db.Close()
		events.add("close-db")
		return nil
	})
	app.OnShutdown(risego.StageClose, "redis", func(context.Context) error {
		if err := rdb.Close(); err != nil {
			return err
		}
		events.add("close-redis")
		return nil
	})

	shutdownDone := make(chan error, 1)
	go func() { shutdownDone <- app.Shutdown(context.Background()) }()

	// 外部按阶段推进：Scheduler 取消后放行在途任务，Queue 取消后放行在途任务，Queue 退出后放行 OnCommit。
	events.wait(t, "scheduler-cancel", 3*time.Second)
	close(schedRelease)
	events.wait(t, "queue-cancel", 3*time.Second)
	close(jobRelease)
	events.wait(t, "queue-run-done", 3*time.Second)
	close(onCommitRelease)

	select {
	case err := <-shutdownDone:
		if err != nil {
			t.Fatalf("Shutdown 返回错误: %v", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("Shutdown 未在预算内完成")
	}
	if schedErr != nil || workerErr != nil {
		t.Fatalf("组件 Run 应正常退出: scheduler=%v worker=%v", schedErr, workerErr)
	}
	got := events.snapshot()
	expected := []string{
		"scheduler-cancel", "scheduler-run-done",
		"queue-cancel", "queue-job-done", "queue-run-done",
		"oncommit-done", "flush", "close", "close-db", "close-redis",
	}
	// scheduler-task-done 在 scheduler-run-done 之前；由于它由任务侧记录，按存在性与相对顺序断言。
	if !schedCompleted.Load() || !jobCompleted.Load() || !onCommitCompleted.Load() {
		t.Fatalf("在途任务/回调未全部完成: scheduler=%v queue=%v oncommit=%v", schedCompleted.Load(), jobCompleted.Load(), onCommitCompleted.Load())
	}
	schedulerTaskIdx, schedulerRunIdx := indexOf(got, "scheduler-task-done"), indexOf(got, "scheduler-run-done")
	if schedulerTaskIdx < 0 || schedulerRunIdx < 0 || schedulerTaskIdx > schedulerRunIdx {
		t.Fatalf("Scheduler 在途任务应在 Run 退出前完成: %v", got)
	}
	// 去除 scheduler-task-done 后与固定阶段序列精确比较。
	withoutTask := make([]string, 0, len(got))
	for _, e := range got {
		if e != "scheduler-task-done" {
			withoutTask = append(withoutTask, e)
		}
	}
	if strings.Join(withoutTask, ",") != strings.Join(expected, ",") {
		t.Fatalf("阶段事件顺序不符:\n got=%v\nwant=%v", withoutTask, expected)
	}
	// 真实资源必须已关闭。
	pingCtx, pingCancel := context.WithTimeout(context.Background(), time.Second)
	defer pingCancel()
	if err := db.Ping(pingCtx); err == nil {
		t.Fatal("Shutdown 后 DB 应已关闭")
	}
	if err := rdb.Ping(pingCtx).Err(); err == nil {
		t.Fatal("Shutdown 后 Redis 应已关闭")
	}
}

func indexOf(items []string, target string) int {
	for i, item := range items {
		if item == target {
			return i
		}
	}
	return -1
}

// TestLifecycleIntegrationTimeoutStillCloses 验证阶段超时错误被汇总后，后续阶段与真实资源关闭仍会执行。
func TestLifecycleIntegrationTimeoutStillCloses(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db := openLifecycleDB(t, ctx)
	rdb := openLifecycleRedis(t, ctx)
	events := newEventLog()

	app := risego.New(
		risego.WithDB(db),
		risego.WithShutdownConfig(risego.ShutdownConfig{
			TotalTimeout: time.Second,
			StageTimeout: map[risego.ShutdownStage]time.Duration{
				risego.StageFlush: 80 * time.Millisecond,
				risego.StageClose: 500 * time.Millisecond,
			},
			HookTimeout: 80 * time.Millisecond,
		}),
	)
	app.Routes(func(*risego.Router) {})
	app.OnShutdown(risego.StageFlush, "blocking", func(hctx context.Context) error {
		events.add("flush-block")
		<-hctx.Done()
		return hctx.Err()
	})
	app.OnShutdown(risego.StageClose, "record", func(context.Context) error {
		events.add("close")
		return nil
	})
	app.OnShutdown(risego.StageClose, "database", func(context.Context) error {
		db.Close()
		events.add("close-db")
		return nil
	})
	app.OnShutdown(risego.StageClose, "redis", func(context.Context) error {
		if err := rdb.Close(); err != nil {
			return err
		}
		events.add("close-redis")
		return nil
	})

	err := app.Shutdown(context.Background())
	if err == nil || !strings.Contains(err.Error(), "flush/blocking") {
		t.Fatalf("阶段超时应汇总 hook 超时错误，实际: %v", err)
	}
	got := events.snapshot()
	expected := []string{"flush-block", "close", "close-db", "close-redis"}
	if strings.Join(got, ",") != strings.Join(expected, ",") {
		t.Fatalf("超时后阶段顺序不符:\n got=%v\nwant=%v", got, expected)
	}
	pingCtx, pingCancel := context.WithTimeout(context.Background(), time.Second)
	defer pingCancel()
	if err := db.Ping(pingCtx); err == nil {
		t.Fatal("阶段超时后 DB 仍应被 StageClose 关闭")
	}
	if err := rdb.Ping(pingCtx).Err(); err == nil {
		t.Fatal("阶段超时后 Redis 仍应被 StageClose 关闭")
	}
}
