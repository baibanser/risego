package middleware_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/cli"
	"github.com/baibanser/risego/v2/middleware"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// healthz/readyz：独立于业务路由与鉴权（总纲 §11.4）。
func TestHealthEndpoints(t *testing.T) {
	app := risego.New(risego.WithHealthChecks(map[string]risego.HealthCheck{
		"db":    func(ctx context.Context) error { return nil },
		"redis": func(ctx context.Context) error { return nil },
	}))
	app.Routes(func(r *risego.Router) {
		r.Get("/secret", func(c *risego.Context) error { return c.Success("ok", nil) })
	})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/healthz", nil))
	if rec.Code != 200 {
		t.Fatalf("healthz 应 200: %d", rec.Code)
	}
	rec2 := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec2, httptest.NewRequest("GET", "/readyz", nil))
	if rec2.Code != 200 {
		t.Fatalf("readyz 应 200: %d %s", rec2.Code, rec2.Body.String())
	}
	// readyz 检查失败 → 503 且带原因
	app2 := risego.New(risego.WithHealthChecks(map[string]risego.HealthCheck{
		"db": func(ctx context.Context) error { return errors.New("connection refused") },
	}))
	app2.Routes(func(r *risego.Router) { r.Get("/x", func(c *risego.Context) error { return nil }) })
	rec3 := httptest.NewRecorder()
	app2.Handler().ServeHTTP(rec3, httptest.NewRequest("GET", "/readyz", nil))
	if rec3.Code != http.StatusServiceUnavailable {
		t.Fatalf("readyz 失败应 503: %d", rec3.Code)
	}
	if !strings.Contains(rec3.Body.String(), "db") {
		t.Fatalf("失败原因应带检查名: %s", rec3.Body.String())
	}
	// 未启用健康检查 → 端点不存在（可关闭）
	app3 := risego.New()
	app3.Routes(func(r *risego.Router) { r.Get("/x", func(c *risego.Context) error { return nil }) })
	rec4 := httptest.NewRecorder()
	app3.Handler().ServeHTTP(rec4, httptest.NewRequest("GET", "/healthz", nil))
	if rec4.Code != 404 {
		t.Fatal("未启用时 healthz 应 404（可关闭）")
	}
}

// readyz 单项超时 500ms。
func TestReadyzTimeout(t *testing.T) {
	app := risego.New(risego.WithHealthChecks(map[string]risego.HealthCheck{
		"slow": func(ctx context.Context) error {
			select {
			case <-time.After(2 * time.Second):
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	}))
	app.Routes(func(r *risego.Router) { r.Get("/x", func(c *risego.Context) error { return nil }) })
	start := time.Now()
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/readyz", nil))
	if rec.Code != 503 {
		t.Fatalf("超时应 503: %d", rec.Code)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("readyz 单项超时应为 500ms 级别: %v", time.Since(start))
	}
}

// 总纲 §11.5：优雅停机顺序固定（Run 的信号路径与本测试共用 Shutdown 代码）。
func TestShutdownOrder(t *testing.T) {
	app := risego.New(risego.WithAddr(":0"))
	app.Routes(func(r *risego.Router) {
		r.Get("/x", func(c *risego.Context) error { return c.NoContent() })
	})
	var order []string
	app.OnShutdown(risego.StageAfterRequests, "drain", func(ctx context.Context) error {
		order = append(order, "after-requests")
		return nil
	})
	app.OnShutdown(risego.StageScheduler, "scheduler", func(ctx context.Context) error {
		order = append(order, "scheduler")
		return nil
	})
	app.OnShutdown(risego.StageQueue, "queue", func(ctx context.Context) error {
		time.Sleep(50 * time.Millisecond) // 模拟等待当前任务
		order = append(order, "queue")
		return nil
	})
	app.OnShutdown(risego.StageFlush, "logs", func(ctx context.Context) error {
		order = append(order, "flush")
		return nil
	})
	app.OnShutdown(risego.StageClose, "db", func(ctx context.Context) error {
		order = append(order, "close")
		return nil
	})

	if err := app.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown 不应报错: %v", err)
	}
	want := []string{"after-requests", "scheduler", "queue", "flush", "close"}
	if len(order) != len(want) {
		t.Fatalf("钩子数量不符: %v", order)
	}
	for i, w := range want {
		if order[i] != w {
			t.Fatalf("停机顺序不符（总纲 §11.5）: got %v want %v", order, want)
		}
	}
}

// Trace：X-Trace-Id 响应头 + trace_id 可注入日志（需在 bootstrap 安装 SDK）。
func TestTraceHeader(t *testing.T) {
	// 测试内安装 OTel SDK（生产由 bootstrap 安装；采样率/错误强制采样由 Sampler 决定）
	tp := sdktrace.NewTracerProvider()
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	defer otel.SetTracerProvider(prev)

	app := risego.New()
	app.Use(middleware.Trace())
	app.Routes(func(r *risego.Router) {
		r.Get("/x", func(c *risego.Context) error {
			if c.TraceID() == "" {
				t.Error("TraceID 应注入 Context")
			}
			return c.Success("ok", nil)
		})
	})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/x", nil))
	if rec.Header().Get("X-Trace-Id") == "" {
		t.Fatal("X-Trace-Id 响应头缺失（总纲 §11.3）")
	}
}

// TestTraceLoggerCarriesTraceID v1.4.0 E1：Trace 装配后 c.Logger() 携带
// trace_id（兑现总纲 §11.1/docs/03 §4.2 承诺——此前只带 request_id）。
func TestTraceLoggerCarriesTraceID(t *testing.T) {
	tp := sdktrace.NewTracerProvider()
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	defer otel.SetTracerProvider(prev)

	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	app := risego.New(risego.WithLogger(logger))
	app.Use(middleware.Trace())
	app.Routes(func(r *risego.Router) {
		r.Get("/x", func(c *risego.Context) error {
			c.Logger().Info("inside handler") // 应带 trace_id
			return c.NoContent()
		})
	})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/x", nil))
	tid := rec.Header().Get("X-Trace-Id")
	if tid == "" {
		t.Fatal("X-Trace-Id 缺失")
	}
	if !strings.Contains(buf.String(), "trace_id="+tid) {
		t.Fatalf("c.Logger() 应携带 trace_id=%q: %s", tid, buf.String())
	}
}

// S20：config:check 密钥强度校验。
func TestConfigCheckSecretStrength(t *testing.T) {
	t.Setenv("JWT_SECRET", "short")
	root := cli.NewRootCommand(cli.Options{
		App:       risego.New(),
		SecretEnv: map[string]int{"JWT_SECRET": 32},
	})
	root.SetArgs([]string{"config:check"})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "强度不足") {
		t.Fatalf("S20: 弱密钥必须报错: %v", err)
	}
	t.Setenv("JWT_SECRET", strings.Repeat("k", 32))
	root2 := cli.NewRootCommand(cli.Options{
		App:       risego.New(),
		SecretEnv: map[string]int{"JWT_SECRET": 32},
	})
	root2.SetArgs([]string{"config:check"})
	if err := root2.Execute(); err != nil {
		t.Fatalf("强密钥应通过: %v", err)
	}
}

// v1.7.7 阶段2：Trace 提取上游 W3C traceparent，trace_id 贯穿日志/响应头。
func TestTraceExtractsUpstreamTraceparent(t *testing.T) {
	tp := sdktrace.NewTracerProvider()
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	defer otel.SetTracerProvider(prev)

	app := risego.New()
	app.Use(middleware.Trace())
	var got string
	app.Routes(func(r *risego.Router) {
		r.Get("/echo", func(c *risego.Context) error {
			got = c.TraceID()
			return c.Success("ok", nil)
		})
	})
	const (
		traceID = "4bf92f3577b34da6a3ce929d0e0e4736"
		parent  = "00-" + traceID + "-00f067aa0ba902b7-01"
	)
	req := httptest.NewRequest(http.MethodGet, "/echo", nil)
	req.Header.Set("traceparent", parent)
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	if got != traceID {
		t.Fatalf("Context.TraceID 应继承上游 traceparent: got=%q", got)
	}
	if rec.Header().Get("X-Trace-Id") != traceID {
		t.Fatalf("响应 X-Trace-Id 应为上游 trace id: %q", rec.Header().Get("X-Trace-Id"))
	}
}
