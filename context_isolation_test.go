package risego

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/baibanser/risego/errs"
)

// SEC-004 基准：每请求新建 Context 的成本基线（池化方案已因实测无收益而移除，
// 见 context.go 顶部说明与 docs/RiseGo v1.3.3 专项修复计划 SEC-004）。
func BenchmarkContextPerRequest(b *testing.B) {
	app := New()
	req := httptest.NewRequest("GET", "/", nil)
	w := httptest.NewRecorder()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c := &Context{resp: &Response{}}
		c.reset(app, w, req, "rid")
		_ = c
	}
}

// SEC-004：连续请求不得串用请求级状态（原池化复用隔离测试，
// 取消池化后保留为回归防线——防未来重新引入共享状态）。
func TestContextRequestIsolation(t *testing.T) {
	app := New()
	app.Routes(func(r *Router) {
		r.Post("/one", func(c *Context) error {
			c.SetUser("secret-user")
			c.SetTraceID("trace-one")
			c.SetRoutePattern("/one")
			_ = c.Post("secret") // 填充 jsonBody 缓存
			return c.Success("ok", nil)
		})
		r.Get("/two", func(c *Context) error {
			if c.User() != nil {
				return errs.NewError("internal_error", "请求串用: user")
			}
			if c.TraceID() != "" {
				return errs.NewError("internal_error", "请求串用: traceID")
			}
			if c.RoutePattern() != "/two" {
				return errs.NewError("internal_error", "请求串用: pattern "+c.RoutePattern())
			}
			if v := c.Post("secret"); v != "" {
				return errs.NewError("internal_error", "请求串用: jsonBody")
			}
			return c.Success("ok", nil)
		})
	})
	h := app.Handler()
	rec1 := httptest.NewRecorder()
	req1 := httptest.NewRequest("POST", "/one", strings.NewReader(`{"secret":"one"}`))
	req1.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(rec1, req1)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, httptest.NewRequest("GET", "/two", nil))
	if strings.Contains(rec2.Body.String(), "串用") {
		t.Fatalf("连续请求发生上下文数据串用: %s", rec2.Body.String())
	}
}
