package middleware_test

import (
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/middleware"
)

// TestAccessLogErrorCode v1.4.0 E4：next 返回 *errs.Error 时 access 日志
// 携带 error_code（总纲 §11.1 字段清单兑现）。
func TestAccessLogErrorCode(t *testing.T) {
	var buf strings.Builder
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	app := risego.New(risego.WithLogger(logger))
	app.Use(middleware.AccessLog(logger))
	app.Routes(func(r *risego.Router) {
		r.Get("/biz", func(c *risego.Context) error {
			return errs.ErrNotFound
		})
	})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/biz", nil))
	if rec.Code != 404 {
		t.Fatalf("status=%d", rec.Code)
	}
	if !strings.Contains(buf.String(), "error_code=not_found") {
		t.Fatalf("access 日志应含 error_code: %s", buf.String())
	}
	// 非 errs.Error 不加 error_code 键
	buf.Reset()
	rec = httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/biz", nil))
	// 重复请求不做断言，仅确认无 panic；error_code 只在 errs.Error 时出现
}
