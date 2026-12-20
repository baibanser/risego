package risego

import (
	"bytes"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/errs"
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

// 回归 P-05：Context logger 惰性装配——reset 后不构造；首次 Logger() 才附带
// request_id/trace_id；SetTraceID 后缓存失效并在下次 Logger() 重建。
func TestContextLoggerLazyWithRequestAndTraceID(t *testing.T) {
	var buf bytes.Buffer
	app := New()
	app.logger = slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	req := httptest.NewRequest("GET", "/", nil)
	c := &Context{resp: &Response{}}
	c.reset(app, httptest.NewRecorder(), req, "rid-1")
	if c.logger.Load() != nil {
		t.Fatal("reset 后 logger 应保持惰性未构造")
	}
	c.Logger().Info("before-trace")
	out := buf.String()
	if !strings.Contains(out, `"request_id":"rid-1"`) || strings.Contains(out, `"trace_id"`) {
		t.Fatalf("首次 Logger 应仅含 request_id: %s", out)
	}
	buf.Reset()
	c.SetTraceID("trace-1")
	c.Logger().Info("after-trace")
	out = buf.String()
	if !strings.Contains(out, `"request_id":"rid-1"`) || !strings.Contains(out, `"trace_id":"trace-1"`) {
		t.Fatalf("SetTraceID 后 Logger 应含 request_id 与 trace_id: %s", out)
	}
	buf.Reset()
	// 重复 SetTraceID 后重建不重复叠加 trace_id
	c.SetTraceID("trace-1")
	c.Logger().Info("same-trace")
	if n := strings.Count(buf.String(), `"trace_id"`); n != 1 {
		t.Fatalf("trace_id 应恰好出现一次，实际 %d: %s", n, buf.String())
	}
	if c.logger.Load() == nil {
		t.Fatal("Logger() 必须始终返回非 nil logger")
	}
}

// 回归 B-19：JSON body 为 null 时只解析一次（jsonParsed 标记），不因 nil map 反复反序列化。
func TestBodyMapJSONNullParsedOnce(t *testing.T) {
	app := New()
	req := httptest.NewRequest("POST", "/", strings.NewReader("null"))
	req.Header.Set("Content-Type", "application/json")
	c := &Context{resp: &Response{}}
	c.reset(app, httptest.NewRecorder(), req, "")
	if v := c.Post("k"); v != "" {
		t.Fatalf("null body 不应有字段: %q", v)
	}
	if !c.jsonParsed || c.jsonBody != nil || c.jsonErr != nil || c.BodyError() != nil {
		t.Fatalf("null body 解析状态异常: parsed=%v body=%v err=%v bodyErr=%v", c.jsonParsed, c.jsonBody, c.jsonErr, c.BodyError())
	}
	// 篡改原始 body 与缓存字节：若再次解析将得到 jsonErr；因已解析应继续返回缓存结果。
	c.bodyBytes = []byte("{bad")
	c.req.Body = io.NopCloser(strings.NewReader("{bad"))
	if v := c.Post("k"); v != "" || c.BodyError() != nil {
		t.Fatalf("JSON null 不应重复解析: v=%q err=%v", v, c.BodyError())
	}
}
