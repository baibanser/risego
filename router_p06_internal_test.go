package risego

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// 回归 P-06：多 pattern 匹配 405 时可用方法并集去重并排序；预编译 405 链行为不变。
func TestRouterMethodNotAllowedUnionSorted(t *testing.T) {
	app := New()
	app.Use(func(next Handler) Handler {
		return func(c *Context) error { return next(c) }
	})
	app.Routes(func(r *Router) {
		r.Get("/a/b", func(c *Context) error { return c.Success("ok", nil) })
		r.Post("/a/{x}", func(c *Context) error { return c.Success("ok", nil) })
		r.Delete("/a/{rest...}", func(c *Context) error { return c.Success("ok", nil) })
	})
	// 直接验证匹配器
	methods, ok := app.router.matchMethods("/a/b")
	if !ok {
		t.Fatal("应匹配 /a/b")
	}
	want := []string{"DELETE", "GET", "HEAD", "POST"}
	if len(methods) != len(want) {
		t.Fatalf("方法并集=%v want=%v", methods, want)
	}
	for i := range want {
		if methods[i] != want[i] {
			t.Fatalf("方法排序/去重不符: %v want=%v", methods, want)
		}
	}
	if _, ok := app.router.matchMethods("/nope/404"); ok {
		t.Fatal("无匹配路径应返回 false")
	}

	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPatch, "/a/b", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PATCH /a/b 应 405: %d", rec.Code)
	}
	if got := rec.Header().Get("Allow"); got != "DELETE, GET, HEAD, POST" {
		t.Fatalf("Allow=%q", got)
	}
	// 连续两次 405 互不串扰（预编译 entry 每次注入 allowedMethods）
	rec2 := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec2, httptest.NewRequest(http.MethodPatch, "/a/only-get", nil))
	if rec2.Code != http.StatusMethodNotAllowed {
		t.Fatalf("第二次 405 状态: %d", rec2.Code)
	}
	// 请求结束后 Context 不池化（SEC-004）；直接验证 matchMethods 并发安全
	done := make(chan struct{})
	for i := 0; i < 8; i++ {
		go func() {
			defer func() { done <- struct{}{} }()
			for j := 0; j < 200; j++ {
				_, _ = app.router.matchMethods("/a/b")
				_, _ = app.router.matchMethods("/nope")
			}
		}()
	}
	for i := 0; i < 8; i++ {
		<-done
	}
	_ = context.Background()
}
