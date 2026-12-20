package middleware_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/metrics"
	"github.com/baibanser/risego/v2/middleware"
	"io"
)

// v1.7.4：错误映射提前到最内层，AccessLog/Metrics 看到最终状态码。
func TestObservabilitySeesMappedErrorStatus(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	m := metrics.New()
	app := risego.New(risego.WithLogger(logger))
	app.Use(middleware.AccessLog(logger), middleware.Metrics(m))
	app.Routes(func(r *risego.Router) {
		r.Get("/biz", func(c *risego.Context) error { return errs.ErrNotFound })
		r.Get("/ok", func(c *risego.Context) error { return c.Success("ok", nil) })
		r.Post("/ok", func(c *risego.Context) error { return c.Success("ok", nil) })
	})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/biz", nil))
	if rec.Code != 404 {
		t.Fatalf("status=%d", rec.Code)
	}
	logText := buf.String()
	if !strings.Contains(logText, "status=404") || strings.Contains(logText, "status=200") {
		t.Fatalf("access log 应记录映射后的 404: %s", logText)
	}
	if !strings.Contains(logText, "error_code=not_found") {
		t.Fatalf("access log 应保留 error_code: %s", logText)
	}

	// 404 未匹配与 405 固定标签进入指标（防高基数）
	app.Handler().ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/random-unknown-xyz", nil))
	rec405 := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec405, httptest.NewRequest(http.MethodDelete, "/ok", nil))
	if rec405.Code != 405 {
		t.Fatalf("405 expected: %d", rec405.Code)
	}
	var seenErr422, seen404Unmatched, seen405 bool
	mfs, err := m.Registry().Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, mf := range mfs {
		if mf.GetName() != metrics.MetricHTTPRequests {
			continue
		}
		for _, metric := range mf.GetMetric() {
			labels := map[string]string{}
			for _, lp := range metric.GetLabel() {
				labels[lp.GetName()] = lp.GetValue()
			}
			if labels["route"] == "/biz" && labels["status"] == "404" {
				seenErr422 = true
			}
			if labels["status"] == "404" && labels["route"] == "unmatched" {
				seen404Unmatched = true
			}
			if labels["status"] == "405" && labels["route"] == "method_not_allowed" {
				seen405 = true
			}
		}
	}
	if !seenErr422 {
		t.Fatal("Metrics 应记录 /biz 的 404（映射后状态码）")
	}
	if !seen404Unmatched || !seen405 {
		t.Fatalf("404/405 应使用固定 route 标签: unmatched=%v 405=%v", seen404Unmatched, seen405)
	}
}

// v1.7.7 P1-01：全局中间件提前返回错误（RateLimit 429 / CSRF 403）也必须在
// 外层观测中间件读取状态码前完成映射。
func TestObservabilitySeesGlobalMiddlewareErrorStatus(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	m := metrics.New()
	app := risego.New(risego.WithLogger(logger))
	app.Use(middleware.AccessLog(logger), middleware.Metrics(m), middleware.RateLimit(1, time.Hour))
	app.Routes(func(r *risego.Router) {
		r.Get("/limited", func(c *risego.Context) error { return c.Success("ok", nil) })
	})
	// 第一次放行
	rec1 := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec1, httptest.NewRequest(http.MethodGet, "/limited", nil))
	if rec1.Code != http.StatusOK {
		t.Fatalf("首次请求应 200: %d", rec1.Code)
	}
	// 第二次被全局限流短路 → 429
	buf.Reset()
	rec2 := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/limited", nil))
	if rec2.Code != http.StatusTooManyRequests {
		t.Fatalf("全局限流应返回 429: %d", rec2.Code)
	}
	logText := buf.String()
	if !strings.Contains(logText, "status=429") {
		t.Fatalf("AccessLog 应记录最终 429 状态码: %s", logText)
	}
	if !strings.Contains(logText, "error_code=rate_limited") {
		t.Fatalf("AccessLog 应记录 rate_limited 错误码: %s", logText)
	}
	if !metricHasStatus(t, m, metrics.MetricHTTPRequests, "GET", "/limited", "429") {
		t.Fatal("Metrics 应记录全局限流 429")
	}
}

// v1.7.7 P1-01：任意全局中间件返回错误（非 handler）均需被映射与观测。
func TestObservabilitySeesGlobalMiddlewareForbidden(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	m := metrics.New()
	deny := func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error { return errs.ErrForbidden }
	}
	app := risego.New(risego.WithLogger(logger))
	app.Use(middleware.AccessLog(logger), middleware.Metrics(m), deny)
	app.Routes(func(r *risego.Router) {
		r.Post("/deny", func(c *risego.Context) error { return c.Success("ok", nil) })
	})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/deny", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("全局中间件拒绝应 403: %d", rec.Code)
	}
	logText := buf.String()
	if !strings.Contains(logText, "status=403") || !strings.Contains(logText, "error_code=forbidden") {
		t.Fatalf("AccessLog 应记录 403/forbidden: %s", logText)
	}
	if !metricHasStatus(t, m, metrics.MetricHTTPRequests, "POST", "/deny", "403") {
		t.Fatal("Metrics 应记录全局中间件拒绝的 403")
	}
}

func metricHasStatus(t *testing.T, m *metrics.Metrics, name, method, route, status string) bool {
	t.Helper()
	mfs, err := m.Registry().Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, mf := range mfs {
		if mf.GetName() != name {
			continue
		}
		for _, metric := range mf.GetMetric() {
			labels := map[string]string{}
			for _, lp := range metric.GetLabel() {
				labels[lp.GetName()] = lp.GetValue()
			}
			if labels["method"] == method && labels["route"] == route && labels["status"] == status {
				return true
			}
		}
	}
	return false
}

// v1.7.4：Metrics inflight 使用 defer，panic 不泄漏计数。
func TestMetricsInflightNoLeakOnPanic(t *testing.T) {
	m := metrics.New()
	app := risego.New()
	app.Use(middleware.Metrics(m))
	app.Routes(func(r *risego.Router) {
		r.Get("/boom", func(c *risego.Context) error { panic("boom") })
	})
	func() {
		defer func() { _ = recover() }()
		app.Handler().ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/boom", nil))
	}()
	mfs, err := m.Registry().Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, mf := range mfs {
		if mf.GetName() != metrics.MetricHTTPInflight {
			continue
		}
		for _, metric := range mf.GetMetric() {
			if v := metric.GetGauge().GetValue(); v != 0 {
				t.Fatalf("panic 后 inflight 应归零: %v", v)
			}
		}
	}
}

// v1.7.4：Recover 对 http.ErrAbortHandler 重新 panic；普通 panic 仍 500。
func TestRecoverAbortHandlerRepanics(t *testing.T) {
	app := risego.New()
	app.Use(middleware.Recover())
	app.Routes(func(r *risego.Router) {
		r.Get("/abort", func(c *risego.Context) error { panic(http.ErrAbortHandler) })
	})
	var got any
	func() {
		defer func() { got = recover() }()
		app.Handler().ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/abort", nil))
	}()
	if got != http.ErrAbortHandler {
		t.Fatalf("Recover 应重新 panic http.ErrAbortHandler，实际 %v", got)
	}
}

// v1.7.4：context.Canceled 映射 499 空响应（不再按 200 写出空体）。
func TestCanceledStatus499Empty(t *testing.T) {
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Get("/cancel", func(c *risego.Context) error { return context.Canceled })
	})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/cancel", nil))
	if rec.Code != 499 || rec.Body.Len() != 0 {
		t.Fatalf("取消应为 499 空响应: code=%d body=%q", rec.Code, rec.Body.String())
	}
}

// v1.7.4：非流式缓冲响应写入 Content-Length；流式不写。
func TestBufferedContentLength(t *testing.T) {
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Get("/big", func(c *risego.Context) error {
			return c.JSON(map[string]string{"data": strings.Repeat("x", 4096)})
		})
		r.Get("/stream", func(c *risego.Context) error {
			return c.Stream("text/plain", func(w io.Writer) error { _, err := w.Write([]byte("hi")); return err })
		})
	})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/big", nil))
	if rec.Header().Get("Content-Length") == "" || rec.Body.Len() == 0 {
		t.Fatalf("非流式响应应设置 Content-Length: %v", rec.Header())
	}
}

// v1.7.7 P2-10：Context.ServeHTTP / WrapHTTP 直写保留缓冲 Header、同步状态码与 HEAD 语义。
func TestServeHTTPPreservesBufferedHeadersAndStatus(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	m := metrics.New()
	app := risego.New(risego.WithLogger(logger))
	app.Use(middleware.SecurityHeaders(), middleware.AccessLog(logger), middleware.Metrics(m))
	app.Routes(func(r *risego.Router) {
		r.Get("/raw", func(c *risego.Context) error {
			c.Response().Header().Set("X-From-Buffer", "1")
			c.ServeHTTP(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				w.Header().Set("Content-Type", "text/plain")
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte("down"))
			}))
			return nil
		})
	})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/raw", nil))
	if rec.Code != http.StatusServiceUnavailable || rec.Body.String() != "down" {
		t.Fatalf("直写响应不符: code=%d body=%q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-From-Buffer") != "1" {
		t.Fatal("缓冲 Header 应复制到底层响应")
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("安全头应保留在直写响应")
	}
	if !strings.Contains(buf.String(), "status=503") {
		t.Fatalf("AccessLog 应记录直写状态码 503: %s", buf.String())
	}
	if !metricHasStatus(t, m, metrics.MetricHTTPRequests, "GET", "/raw", "503") {
		t.Fatal("Metrics 应记录直写状态码 503")
	}
	// HEAD 请求：状态码保留、body 丢弃
	recHead := httptest.NewRecorder()
	app.Handler().ServeHTTP(recHead, httptest.NewRequest(http.MethodHead, "/raw", nil))
	if recHead.Code != http.StatusServiceUnavailable || recHead.Body.Len() != 0 {
		t.Fatalf("HEAD 应无 body 且保留状态码: code=%d body=%q", recHead.Code, recHead.Body.String())
	}
}

// v1.7.7 P2-10：WrapHTTP 经 ServeHTTP 直写，不绕过缓冲 Header、不重复写出。
func TestWrapHTTPDirectWrite(t *testing.T) {
	raw := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("raw-body"))
	})
	app := risego.New()
	app.Use(middleware.SecurityHeaders(), middleware.WrapHTTP(raw))
	app.Routes(func(r *risego.Router) {
		r.Get("/wrapped", func(c *risego.Context) error { return c.Success("should-not-run", nil) })
	})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/wrapped", nil))
	if rec.Code != http.StatusCreated || rec.Body.String() != "raw-body" {
		t.Fatalf("WrapHTTP 直写响应不符: code=%d body=%q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("WrapHTTP 应保留外层中间件缓冲 Header")
	}
}

// v1.7.7 P3-5：Recover 位于观测中间件内侧时，panic 请求仍记录 AccessLog/Metrics 500。
func TestPanicStillObservedWithRecoverInner(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	m := metrics.New()
	app := risego.New(risego.WithLogger(logger))
	app.Use(
		middleware.RequestID(),
		middleware.AccessLog(logger),
		middleware.Metrics(m),
		middleware.Trace(),
		middleware.Recover(),
	)
	app.Routes(func(r *risego.Router) {
		r.Get("/boom", func(c *risego.Context) error { panic("boom") })
	})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/boom", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("panic 应映射 500: %d", rec.Code)
	}
	if !strings.Contains(buf.String(), "status=500") {
		t.Fatalf("AccessLog 应记录 panic 500: %s", buf.String())
	}
	if !metricHasStatus(t, m, metrics.MetricHTTPRequests, "GET", "/boom", "500") {
		t.Fatal("Metrics 应记录 panic 500")
	}
}
