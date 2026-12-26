package middleware_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/middleware"
)

// Trace 替换的请求 context 必须在 next 返回后恢复，外层中间件不应看到 span context 残留（ADR-102）。
func TestReviewTraceRestoresRequestContext(t *testing.T) {
	type ctxKey struct{}
	outer := func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			c.Context = context.WithValue(c.Context, ctxKey{}, "outer")
			err := next(c)
			if v := c.Value(ctxKey{}); v != "outer" {
				t.Errorf("Trace 返回后外层 context value 丢失: %v", v)
			}
			return err
		}
	}
	app := risego.New()
	app.Use(outer, middleware.Trace())
	app.Routes(func(r *risego.Router) {
		r.Get("/ok", func(c *risego.Context) error { return c.Success("ok", nil) })
	})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ok", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d", rec.Code)
	}
}
