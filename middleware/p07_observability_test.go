package middleware_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/baibanser/risego"
	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/metrics"
	"github.com/baibanser/risego/middleware"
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
