package risego_test

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/middleware"
)

// R-12：Recover 写出 500 后仍将错误返回外层，AccessLog 可记录 error_code。
func TestRecoverReturnsErrorToObservability(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	app := risego.New(risego.WithLogger(logger))
	app.Use(middleware.AccessLog(logger), middleware.Recover())
	app.Routes(func(r *risego.Router) {
		r.Get("/panic", func(c *risego.Context) error { panic("boom-secret") })
	})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/panic", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("panic 应映射 500: %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "boom-secret") {
		t.Fatalf("响应不得泄漏 panic 原文: %s", rec.Body.String())
	}
	logs := buf.String()
	for _, want := range []string{"status=500", "error_code=internal_error"} {
		if !strings.Contains(logs, want) {
			t.Fatalf("AccessLog 应收到 panic 返回的错误（缺少 %q）: %s", want, logs)
		}
	}
}
