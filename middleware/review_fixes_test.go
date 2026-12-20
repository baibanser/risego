package middleware_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/middleware"
	"github.com/baibanser/risego/v2/session"
	"github.com/baibanser/risego/v2/session/memory"
)

// 回归 B-18：请求 ctx 取消（客户端断开/超时）后会话保存仍成功并写入存储。
func TestSessionSaveSurvivesRequestContextCancel(t *testing.T) {
	store := memory.New()
	cfg := session.Config{CookieName: "sid", AllowInsecure: true}
	app := risego.New()
	app.Use(middleware.Session(store, cfg))
	var cancelReq context.CancelFunc
	app.Routes(func(r *risego.Router) {
		r.Post("/set", func(c *risego.Context) error {
			c.Session().Set("k", "v")
			cancelReq() // 模拟客户端断开/请求 ctx 取消
			return c.Success("ok", nil)
		})
		r.Get("/get", func(c *risego.Context) error {
			v, _ := c.Session().Get("k")
			return c.Success("ok", map[string]any{"v": v})
		})
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancelReq = cancel
	req := httptest.NewRequest(http.MethodPost, "/set", nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("请求取消后会话保存不应报错: %d %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("应写出 Set-Cookie")
	}
	req2 := httptest.NewRequest(http.MethodGet, "/get", nil)
	req2.AddCookie(cookies[0])
	rec2 := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("读取会话失败: %d %s", rec2.Code, rec2.Body.String())
	}
	if body := rec2.Body.String(); !containsAll(body, `"v":"v"`) {
		t.Fatalf("会话值未持久化: %s", body)
	}
}

func containsAll(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
