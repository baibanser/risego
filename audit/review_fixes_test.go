package audit_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/audit"
)

// 回归 B-20：WithApp 在构造期显式绑定 App Shutdown，无需首个请求惰性注册。
func TestAuditWithAppDrainsOnShutdown(t *testing.T) {
	sink := &syncMemSink{}
	app := risego.New()
	app.Use(audit.Middleware(sink, audit.WithAsyncBuffer(8), audit.WithApp(app)))
	app.Routes(func(r *risego.Router) {
		r.Get("/a", func(c *risego.Context) error { return c.Success("ok", nil) })
	})
	for i := 0; i < 4; i++ {
		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/a", nil))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := app.Shutdown(ctx); err != nil {
		t.Fatalf("WithApp 绑定后 Shutdown 应排空队列: %v", err)
	}
	if got := sink.count(); got != 4 {
		t.Fatalf("应排空 4 条审计事件，实际 %d", got)
	}
}

// 回归 B-20：WithApp 在无任何请求时也能随 App Shutdown 正常关闭，不泄漏 worker。
func TestAuditWithAppShutdownWithoutRequests(t *testing.T) {
	sink := &syncMemSink{}
	app := risego.New()
	app.Use(audit.Middleware(sink, audit.WithAsyncBuffer(4), audit.WithApp(app)))
	app.Routes(func(r *risego.Router) {
		r.Get("/a", func(c *risego.Context) error { return c.Success("ok", nil) })
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := app.Shutdown(ctx); err != nil {
		t.Fatalf("无请求时 Shutdown 应成功: %v", err)
	}
	// 关闭后请求仍应正常响应（事件安全丢弃）
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/a", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("关闭后请求应正常响应: %d", rec.Code)
	}
	if sink.count() != 0 {
		t.Fatalf("关闭后不应再有审计事件写出: %d", sink.count())
	}
}

// 回归 B-20：多个 App 各自使用独立 middleware + WithApp，各自 Shutdown 均能排空。
func TestAuditWithAppMultipleAppsIndependent(t *testing.T) {
	sink1, sink2 := &syncMemSink{}, &syncMemSink{}
	app1, app2 := risego.New(), risego.New()
	app1.Use(audit.Middleware(sink1, audit.WithAsyncBuffer(4), audit.WithApp(app1)))
	app2.Use(audit.Middleware(sink2, audit.WithAsyncBuffer(4), audit.WithApp(app2)))
	for _, app := range []*risego.App{app1, app2} {
		app.Routes(func(r *risego.Router) {
			r.Get("/x", func(c *risego.Context) error { return c.Success("ok", nil) })
		})
	}
	for _, app := range []*risego.App{app1, app2} {
		app.Handler().ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/x", nil))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := app1.Shutdown(ctx); err != nil {
		t.Fatalf("app1 Shutdown: %v", err)
	}
	if err := app2.Shutdown(ctx); err != nil {
		t.Fatalf("app2 Shutdown: %v", err)
	}
	if sink1.count() != 1 || sink2.count() != 1 {
		t.Fatalf("各 App 应各自排空 1 条审计: %d / %d", sink1.count(), sink2.count())
	}
}
