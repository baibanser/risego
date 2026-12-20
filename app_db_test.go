package risego_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/baibanser/risego/v2"
)

type fakePinger struct{ err error }

func (p fakePinger) Ping(ctx context.Context) error { return p.err }

func TestWithDBReadyz(t *testing.T) {
	app := risego.New(risego.WithDB(fakePinger{}))
	app.Routes(func(r *risego.Router) {})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("WithDB 正常 Ping 应 readyz 200: %d %s", rec.Code, rec.Body.String())
	}

	app2 := risego.New(risego.WithDB(fakePinger{err: errors.New("db down")}))
	app2.Routes(func(r *risego.Router) {})
	rec2 := httptest.NewRecorder()
	app2.Handler().ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec2.Code != http.StatusServiceUnavailable {
		t.Fatalf("WithDB Ping 失败应 readyz 503: %d", rec2.Code)
	}
	if !strings.Contains(rec2.Body.String(), "database") {
		t.Fatalf("失败项名称应含 database: %s", rec2.Body.String())
	}
	if strings.Contains(rec2.Body.String(), "db down") {
		t.Fatalf("readyz 响应不得泄露底层错误文本: %s", rec2.Body.String())
	}

	// 自定义同名 health check 优先于内置 database 检查
	app3 := risego.New(
		risego.WithDB(fakePinger{err: errors.New("builtin down")}),
		risego.WithHealthChecks(map[string]risego.HealthCheck{
			"database": func(ctx context.Context) error { return nil },
		}),
	)
	app3.Routes(func(r *risego.Router) {})
	rec3 := httptest.NewRecorder()
	app3.Handler().ServeHTTP(rec3, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec3.Code != http.StatusOK {
		t.Fatalf("自定义同名检查应优先: %d %s", rec3.Code, rec3.Body.String())
	}
}

// v1.7.1（ADR-026）：Shutdown 在 StageFlush 前自动排空 WithDB 句柄的 OnCommit 回调。
type waitDB struct {
	mu      sync.Mutex
	order   *[]string
	waitErr error
	block   bool
}

func (w *waitDB) Ping(ctx context.Context) error { return nil }
func (w *waitDB) WaitOnCommit(ctx context.Context) error {
	if w.block {
		<-ctx.Done()
		return ctx.Err()
	}
	w.mu.Lock()
	*w.order = append(*w.order, "wait-on-commit")
	w.mu.Unlock()
	return w.waitErr
}

func TestWithDBWaitsOnCommitDuringShutdown(t *testing.T) {
	var order []string
	db := &waitDB{order: &order}
	app := risego.New(risego.WithDB(db))
	app.Routes(func(r *risego.Router) {})
	app.OnShutdown(risego.StageFlush, "flush", func(ctx context.Context) error {
		order = append(order, "flush-hook")
		return nil
	})
	app.OnShutdown(risego.StageClose, "close", func(ctx context.Context) error {
		order = append(order, "close-hook")
		return nil
	})
	if err := app.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	want := []string{"wait-on-commit", "flush-hook", "close-hook"}
	if len(order) != len(want) {
		t.Fatalf("顺序=%v want %v", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("顺序=%v want %v", order, want)
		}
	}
}

func TestWithDBWaitOnCommitErrorAggregated(t *testing.T) {
	var order []string
	db := &waitDB{order: &order, waitErr: errors.New("oncommit drain timeout")}
	app := risego.New(risego.WithDB(db))
	app.Routes(func(r *risego.Router) {})
	closed := false
	app.OnShutdown(risego.StageClose, "close", func(ctx context.Context) error {
		closed = true
		return nil
	})
	err := app.Shutdown(context.Background())
	if err == nil || !strings.Contains(err.Error(), "oncommit drain timeout") {
		t.Fatalf("应汇总 OnCommit 排空错误: %v", err)
	}
	if !closed {
		t.Fatal("等待 OnCommit 失败不应阻断 StageClose hook")
	}
}

func TestWithDBWaitOnCommitHonorsTotalBudget(t *testing.T) {
	var order []string
	db := &waitDB{order: &order, block: true}
	app := risego.New(
		risego.WithDB(db),
		risego.WithShutdownConfig(risego.ShutdownConfig{TotalTimeout: 40 * time.Millisecond}),
	)
	app.Routes(func(r *risego.Router) {})
	start := time.Now()
	err := app.Shutdown(context.Background())
	if err == nil {
		t.Fatal("OnCommit 等待超预算应汇总错误")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Shutdown 未受总预算约束: %v", elapsed)
	}
}

// v1.7.3 S-03：readyz 并行执行健康检查，失败响应脱敏（仅 status + 失败项名称）。
func TestReadyzParallelAndSanitized(t *testing.T) {
	app := risego.New(risego.WithHealthChecks(map[string]risego.HealthCheck{
		"a": func(ctx context.Context) error {
			select {
			case <-time.After(150 * time.Millisecond):
				return errors.New("secret backend dial tcp 10.0.0.1:5432 refused")
			case <-ctx.Done():
				return ctx.Err()
			}
		},
		"b": func(ctx context.Context) error {
			select {
			case <-time.After(150 * time.Millisecond):
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	}))
	app.Routes(func(r *risego.Router) {})
	req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	start := time.Now()
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	elapsed := time.Since(start)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("应返回 503: %d %s", rec.Code, rec.Body.String())
	}
	if elapsed > 280*time.Millisecond {
		t.Fatalf("健康检查应并行执行，耗时 %v 过长", elapsed)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"unavailable"`) || !strings.Contains(body, `"a"`) || strings.Contains(body, `"b"`) {
		t.Fatalf("响应应含 status=unavailable 与失败项名称: %s", body)
	}
	for _, leak := range []string{"secret backend", "dial tcp", "10.0.0.1"} {
		if strings.Contains(body, leak) {
			t.Fatalf("readyz 响应不得泄露底层错误 %q: %s", leak, body)
		}
	}
}

// v1.7.9：健康检查忽略 ctx 时，readyz 仍按整体 1s 预算返回 503，不得永久挂起。
func TestReadyzHangingCheckHonorsOverallTimeout(t *testing.T) {
	block := make(chan struct{})
	defer close(block)
	app := risego.New(risego.WithHealthChecks(map[string]risego.HealthCheck{
		"hang": func(ctx context.Context) error {
			<-block // 故意忽略 ctx
			return nil
		},
	}))
	app.Routes(func(r *risego.Router) {})
	rec := httptest.NewRecorder()
	start := time.Now()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	elapsed := time.Since(start)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("超时应返回 503: %d %s", rec.Code, rec.Body.String())
	}
	if elapsed > 1500*time.Millisecond {
		t.Fatalf("readyz 未受整体超时约束，耗时 %v", elapsed)
	}
	if !strings.Contains(rec.Body.String(), `"hang"`) || !strings.Contains(rec.Body.String(), `"unavailable"`) {
		t.Fatalf("超时应列出失败项名称: %s", rec.Body.String())
	}
}

// v1.7.9：健康检查 panic 不应导致进程崩溃，映射为该项失败。
func TestReadyzCheckPanicIsolated(t *testing.T) {
	app := risego.New(risego.WithHealthChecks(map[string]risego.HealthCheck{
		"panic": func(ctx context.Context) error { panic("boom-health") },
		"ok":    func(ctx context.Context) error { return nil },
	}))
	app.Routes(func(r *risego.Router) {})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("panic 检查应使 readyz 返回 503: %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"panic"`) || strings.Contains(body, "boom-health") {
		t.Fatalf("应返回失败项名且不泄露 panic 文本: %s", body)
	}
}
