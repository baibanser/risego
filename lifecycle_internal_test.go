package risego

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/errs"
)

func internalFreeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return addr
}

func internalLifecycleApp(t *testing.T, opts ...Option) *App {
	t.Helper()
	opts = append([]Option{WithAddr(internalFreeAddr(t))}, opts...)
	app := New(opts...)
	app.Routes(func(r *Router) { r.Get("/ping", func(c *Context) error { return c.Success("pong", nil) }) })
	return app
}

func assertErrCode(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望错误码 %q，得到 nil", want)
	}
	var e *errs.Error
	if !errors.As(err, &e) {
		t.Fatalf("期望 *errs.Error，得到 %T: %v", err, err)
	}
	if e.Code != want {
		t.Fatalf("错误码 = %q，期望 %q (%v)", e.Code, want, err)
	}
}

func TestLifecycleContractPanicsPreserved(t *testing.T) {
	app := New()
	assertPanics := func(name string, fn func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Fatalf("%s 应 panic", name)
			}
		}()
		fn()
	}
	assertPanics("未 Routes 调用 Handler", func() { _ = app.Handler() })
	app.Routes(func(r *Router) {})
	assertPanics("重复 Routes", func() { app.Routes(func(r *Router) {}) })
	assertPanics("构建后 Use", func() { app.Use(func(next Handler) Handler { return next }) })
}

func TestLifecycleRunRequiresRoutes(t *testing.T) {
	app := New(WithAddr(internalFreeAddr(t)))
	err := app.Run()
	assertErrCode(t, err, "invalid_argument")
}

func TestLifecycleSignalGracefulShutdownAndPairing(t *testing.T) {
	app := internalLifecycleApp(t)
	var (
		notifyCalls int32
		stopCalls   int32
		sigCh       = make(chan chan<- os.Signal, 1)
		stoppedCh   = make(chan chan<- os.Signal, 1)
	)
	app.notifySignals = func(ch chan<- os.Signal, _ ...os.Signal) {
		atomic.AddInt32(&notifyCalls, 1)
		sigCh <- ch
	}
	app.stopSignals = func(ch chan<- os.Signal) {
		atomic.AddInt32(&stopCalls, 1)
		stoppedCh <- ch
	}

	done := make(chan error, 1)
	go func() { done <- app.Run() }()
	var ch chan<- os.Signal
	select {
	case ch = <-sigCh:
	case <-time.After(time.Second):
		t.Fatal("Run 未注册信号")
	}

	// 运行中重复 Run 必须返回错误而非 panic。
	err := app.Run()
	assertErrCode(t, err, "invalid_argument")

	ch <- syscall.SIGTERM
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("信号停机应返回 nil: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run 未退出")
	}
	select {
	case got := <-stoppedCh:
		if got != ch {
			t.Fatal("signal.Stop 应作用于同一个 channel")
		}
	default:
		t.Fatal("Run 退出前必须调用 signal.Stop")
	}
	if atomic.LoadInt32(&notifyCalls) != 1 || atomic.LoadInt32(&stopCalls) != 1 {
		t.Fatalf("notify/stop 次数 = %d/%d，期望 1/1", notifyCalls, stopCalls)
	}

	// stopped 后再次 Run 必须返回错误。
	err = app.Run()
	assertErrCode(t, err, "invalid_argument")
}

func TestLifecycleShutdownBeforeRunIsCleanupAndRejectsRun(t *testing.T) {
	app := internalLifecycleApp(t)
	var called int32
	app.OnShutdown(StageClose, "close", func(ctx context.Context) error {
		atomic.AddInt32(&called, 1)
		return nil
	})
	if err := app.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt32(&called) != 1 {
		t.Fatalf("Shutdown 前 Run 场景 hooks 应执行一次: %d", called)
	}
	err := app.Run()
	assertErrCode(t, err, "invalid_argument")
	if atomic.LoadInt32(&called) != 1 {
		t.Fatalf("Run 被拒绝不应再次执行 hooks: %d", called)
	}
}

func TestLifecycleShutdownIdempotentAndConcurrent(t *testing.T) {
	app := internalLifecycleApp(t)
	var called int32
	app.OnShutdown(StageAfterRequests, "d1", func(ctx context.Context) error {
		atomic.AddInt32(&called, 1)
		return nil
	})
	app.OnShutdown(StageClose, "d2", func(ctx context.Context) error {
		atomic.AddInt32(&called, 1)
		return errors.New("close failed")
	})

	first := app.Shutdown(context.Background())
	if first == nil {
		t.Fatal("失败 hook 应返回错误")
	}
	second := app.Shutdown(context.Background())
	if second == nil || second.Error() != first.Error() {
		t.Fatalf("重复 Shutdown 应返回同一结果: %v vs %v", first, second)
	}
	if atomic.LoadInt32(&called) != 2 {
		t.Fatalf("hooks 应只执行一次: %d", called)
	}

	// 并发调用：只执行一个关闭流程，所有调用者得到相同结果。
	app2 := internalLifecycleApp(t)
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	var c2 int32
	app2.OnShutdown(StageClose, "block", func(ctx context.Context) error {
		atomic.AddInt32(&c2, 1)
		once.Do(func() { close(started) })
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	done1 := make(chan error, 1)
	go func() { done1 <- app2.Shutdown(context.Background()) }()
	<-started
	done2 := make(chan error, 1)
	go func() { done2 <- app2.Shutdown(context.Background()) }()
	// 调用方 ctx 取消时提前返回，但不影响正在进行的关闭流程。
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := app2.Shutdown(cctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("等待者 ctx 取消应提前返回 context.Canceled: %v", err)
	}
	close(release)
	for i, ch := range []chan error{done1, done2} {
		select {
		case err := <-ch:
			if err != nil {
				t.Fatalf("并发 Shutdown #%d: %v", i, err)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("并发 Shutdown #%d 未返回", i)
		}
	}
	if atomic.LoadInt32(&c2) != 1 {
		t.Fatalf("并发 Shutdown hooks 应执行一次: %d", c2)
	}
}

func TestLifecycleHookContextIndependentOfCallerCancel(t *testing.T) {
	app := internalLifecycleApp(t)
	var deadlineOK, canceled int32
	app.OnShutdown(StageClose, "check", func(ctx context.Context) error {
		_, hasDeadline := ctx.Deadline()
		if hasDeadline {
			atomic.StoreInt32(&deadlineOK, 1)
		}
		if ctx.Err() != nil {
			atomic.StoreInt32(&canceled, 1)
		}
		return nil
	})
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := app.Shutdown(canceledCtx); err != nil {
		t.Fatalf("无 srv 时调用方 ctx 不应截断 hooks: %v", err)
	}
	if atomic.LoadInt32(&deadlineOK) != 1 || atomic.LoadInt32(&canceled) != 0 {
		t.Fatalf("hook ctx 应带独立超时且未被调用方取消: deadline=%d canceled=%d", deadlineOK, canceled)
	}
}

func TestLifecycleRunFailureCleanup(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()

	app := New(WithAddr(ln.Addr().String()))
	app.Routes(func(r *Router) {})
	var (
		hookCalls int32
		stopCalls int32
	)
	app.OnShutdown(StageClose, "cleanup", func(ctx context.Context) error {
		atomic.AddInt32(&hookCalls, 1)
		return errors.New("cleanup hook failed")
	})
	app.notifySignals = func(ch chan<- os.Signal, _ ...os.Signal) {}
	app.stopSignals = func(ch chan<- os.Signal) { atomic.AddInt32(&stopCalls, 1) }

	err = app.Run()
	if err == nil {
		t.Fatal("端口占用时 Run 应返回监听错误")
	}
	if !strings.Contains(err.Error(), "cleanup hook failed") || !strings.Contains(err.Error(), "listen tcp") {
		t.Fatalf("Run 错误应合并监听错误与 cleanup hook 错误: %v", err)
	}
	if atomic.LoadInt32(&hookCalls) != 1 {
		t.Fatalf("启动失败应执行 cleanup hooks 一次: %d", hookCalls)
	}
	if atomic.LoadInt32(&stopCalls) != 1 {
		t.Fatalf("启动失败也应配对 signal.Stop: %d", stopCalls)
	}
	// 失败后状态为 stopped，再次 Run 被拒绝。
	assertErrCode(t, app.Run(), "invalid_argument")
}

func TestLifecycleShutdownFinishJoinErrors(t *testing.T) {
	app := internalLifecycleApp(t)
	app.OnShutdown(StageAfterRequests, "a", func(ctx context.Context) error { return errors.New("err-a") })
	app.OnShutdown(StageClose, "b", func(ctx context.Context) error { return errors.New("err-b") })
	err := app.Shutdown(context.Background())
	if err == nil {
		t.Fatal("应返回汇总错误")
	}
	msg := fmt.Sprint(err)
	if !strings.Contains(msg, "err-a") || !strings.Contains(msg, "err-b") {
		t.Fatalf("汇总错误应包含两阶段错误: %v", err)
	}
}

// v1.7.9：停机 hook panic 必须被隔离为错误，不得崩溃进程，后续 hook 仍执行。
func TestLifecycleShutdownHookPanicIsolated(t *testing.T) {
	app := internalLifecycleApp(t)
	var after int32
	app.OnShutdown(StageAfterRequests, "boom", func(ctx context.Context) error {
		panic("shutdown-hook-boom")
	})
	app.OnShutdown(StageClose, "after", func(ctx context.Context) error {
		atomic.AddInt32(&after, 1)
		return nil
	})
	err := app.Shutdown(context.Background())
	if err == nil || !strings.Contains(err.Error(), "shutdown hook panic") {
		t.Fatalf("panic hook 应汇总为错误: %v", err)
	}
	if atomic.LoadInt32(&after) != 1 {
		t.Fatalf("后续 hook 应继续执行: %d", atomic.LoadInt32(&after))
	}
}

// v1.7.0（ADR-025）：ShutdownConfig 总/阶段/hook 预算：忽略 ctx 的 hook 不阻塞停机。
func TestLifecycleShutdownConfigBudget(t *testing.T) {
	app := New(WithShutdownConfig(ShutdownConfig{
		TotalTimeout: 120 * time.Millisecond,
		StageTimeout: map[ShutdownStage]time.Duration{
			StageAfterRequests: 40 * time.Millisecond,
			StageClose:         40 * time.Millisecond,
		},
		HookTimeout: 35 * time.Millisecond,
	}))
	app.Routes(func(r *Router) {})
	block := make(chan struct{})
	defer close(block)
	app.OnShutdown(StageAfterRequests, "ignore-ctx", func(ctx context.Context) error {
		<-block // 故意不尊重 ctx
		return nil
	})
	app.OnShutdown(StageClose, "second", func(ctx context.Context) error {
		select {
		case <-block:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	start := time.Now()
	err := app.Shutdown(context.Background())
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("超时 hook 应汇总错误")
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("Shutdown 超过总预算: %v", elapsed)
	}
	if !strings.Contains(err.Error(), "ignore-ctx") {
		t.Fatalf("错误应包含超时 hook 名: %v", err)
	}
}

// v1.7.3 S-01：WithServerConfig 应用于 http.Server，ErrorLog 桥接 slog。
func TestLifecycleServerConfigApplied(t *testing.T) {
	cfg := ServerConfig{
		ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout:       4 * time.Second,
		WriteTimeout:      5 * time.Second,
		IdleTimeout:       6 * time.Second,
		MaxHeaderBytes:    8192,
	}
	app := internalLifecycleApp(t, WithServerConfig(cfg))
	sigCh := make(chan chan<- os.Signal, 1)
	app.notifySignals = func(ch chan<- os.Signal, _ ...os.Signal) { sigCh <- ch }
	app.stopSignals = func(ch chan<- os.Signal) {}
	done := make(chan error, 1)
	go func() { done <- app.Run() }()
	var ch chan<- os.Signal
	select {
	case ch = <-sigCh:
	case <-time.After(time.Second):
		t.Fatal("Run 未启动")
	}
	app.mu.Lock()
	srv := app.srv
	app.mu.Unlock()
	if srv == nil {
		t.Fatal("srv 未创建")
	}
	if srv.ReadHeaderTimeout != cfg.ReadHeaderTimeout || srv.ReadTimeout != cfg.ReadTimeout ||
		srv.WriteTimeout != cfg.WriteTimeout || srv.IdleTimeout != cfg.IdleTimeout ||
		srv.MaxHeaderBytes != cfg.MaxHeaderBytes {
		t.Fatalf("ServerConfig 未生效: %+v", srv)
	}
	if srv.ErrorLog == nil {
		t.Fatal("ErrorLog 应桥接 slog")
	}
	ch <- syscall.SIGTERM
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("停机失败: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run 未退出")
	}

	// 零值默认：ReadHeaderTimeout 10s / ReadTimeout 30s / IdleTimeout 60s / MaxHeaderBytes 1MB / WriteTimeout 0
	def := ServerConfig{}.withDefaults()
	if def.ReadHeaderTimeout != 10*time.Second || def.ReadTimeout != 30*time.Second ||
		def.IdleTimeout != 60*time.Second || def.MaxHeaderBytes != 1<<20 || def.WriteTimeout != 0 {
		t.Fatalf("默认 ServerConfig 不符: %+v", def)
	}
	// 负数禁用
	off := ServerConfig{ReadTimeout: -1, WriteTimeout: -1, IdleTimeout: -1}.withDefaults()
	if off.ReadTimeout != 0 || off.WriteTimeout != 0 || off.IdleTimeout != 0 {
		t.Fatalf("负数应禁用超时: %+v", off)
	}
}

// v1.7.5：RunContext + WithListener（随机端口）优雅停机。
func TestLifecycleRunContextWithListener(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	app := New(WithListener(ln))
	app.Routes(func(r *Router) {
		r.Get("/ping", func(c *Context) error { return c.Success("pong", nil) })
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.RunContext(ctx) }()

	url := "http://" + ln.Addr().String() + "/ping"
	deadline := time.Now().Add(2 * time.Second)
	var resp *http.Response
	for time.Now().Before(deadline) {
		resp, err = http.Get(url)
		if err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		cancel()
		t.Fatalf("RunContext 未开始监听: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("handler 应返回 200: %d", resp.StatusCode)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunContext 取消应优雅返回 nil: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("RunContext 未退出")
	}
}

// v1.7.7 P3-9：Shutdown 在 Run 之前调用也必须关闭注入的 WithListener 监听器。
func TestLifecycleShutdownBeforeRunClosesListener(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	app := New(WithListener(ln))
	app.Routes(func(r *Router) {
		r.Get("/ping", func(c *Context) error { return c.Success("pong", nil) })
	})
	if err := app.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if conn, err := ln.Accept(); err == nil {
		_ = conn.Close()
		t.Fatal("Shutdown 后注入监听器应已关闭")
	}
}

type orderWaitDB struct {
	mu    sync.Mutex
	order *[]string
}

func (d *orderWaitDB) Ping(context.Context) error { return nil }
func (d *orderWaitDB) WaitOnCommit(context.Context) error {
	d.mu.Lock()
	*d.order = append(*d.order, "wait-on-commit")
	d.mu.Unlock()
	return nil
}

// v1.8.0（ADR-066）：App.Shutdown 仅执行已完成注册的阶段 hook 顺序；WithDB 的 WaitOnCommit 在 StageFlush hook 前自动执行。
func TestLifecycleShutdownStageOrderAndWaitOnCommit(t *testing.T) {
	var mu sync.Mutex
	var order []string
	record := func(name string) func(context.Context) error {
		return func(context.Context) error {
			mu.Lock()
			order = append(order, name)
			mu.Unlock()
			return nil
		}
	}
	db := &orderWaitDB{order: &order}
	app := New(WithDB(db))
	app.Routes(func(r *Router) {})
	app.OnShutdown(StageAfterRequests, "after", record("after-requests"))
	app.OnShutdown(StageScheduler, "scheduler", record("scheduler"))
	app.OnShutdown(StageQueue, "queue", record("queue"))
	app.OnShutdown(StageFlush, "flush", record("flush"))
	app.OnShutdown(StageClose, "close", record("close"))
	if err := app.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	want := []string{"after-requests", "scheduler", "queue", "wait-on-commit", "flush", "close"}
	if len(order) != len(want) {
		t.Fatalf("阶段执行顺序 = %v，期望 %v", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("阶段执行顺序 = %v，期望 %v", order, want)
		}
	}
}
