package risego_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/middleware"
)

func benchRouter() http.Handler {
	app := risego.New()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	app.Use(middleware.RequestID(), middleware.AccessLog(logger), middleware.Recover())
	app.Routes(func(r *risego.Router) {
		r.Get("/api/v1/users/{id}", func(c *risego.Context) error {
			return c.Success("ok", map[string]any{"id": c.Param("id")})
		})
	})
	return app.Handler()
}

// 路由分发 + 缓冲响应写出端到端基准。
func BenchmarkHTTPRouterDispatch(b *testing.B) {
	h := benchRouter()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/users/42", nil)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
	}
}

type discardResponseWriter struct {
	header http.Header
}

func (w *discardResponseWriter) Header() http.Header         { return w.header }
func (w *discardResponseWriter) Write(p []byte) (int, error) { return len(p), nil }
func (w *discardResponseWriter) WriteHeader(int)             {}

// 纯路由匹配 + Context 构造/缓冲响应写出基准（隔离 httptest.NewRecorder、
// 日志格式化与 JSON 序列化噪声；ADR-102 路由预算基准）。
func BenchmarkRouteMatchContext(b *testing.B) {
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Get("/api/v1/users/{id}", func(c *risego.Context) error {
			_ = c.Param("id")
			return c.NoContent()
		})
	})
	h := app.Handler()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/users/42", nil)
	w := &discardResponseWriter{header: make(http.Header)}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.ServeHTTP(w, req)
	}
}

// 中间件链开销基线（RequestID + Recover，无 AccessLog 日志 I/O）。
func BenchmarkHTTPMiddlewareChain(b *testing.B) {
	app := risego.New()
	app.Use(middleware.RequestID(), middleware.Recover())
	app.Routes(func(r *risego.Router) {
		r.Get("/ping", func(c *risego.Context) error { return c.Success("ok", nil) })
	})
	h := app.Handler()
	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
	}
}
