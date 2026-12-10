package middleware_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/baibanser/risego"
	"github.com/baibanser/risego/middleware"
	"github.com/baibanser/risego/session"
	"github.com/baibanser/risego/session/memory"
)

// csrfApp 组装 Session + CSRF 的写接口（供跨站用例使用）。
func csrfApp(t *testing.T) (*risego.App, func() string) {
	t.Helper()
	var token string
	app := risego.New()
	app.Use(middleware.Session(memory.New(), session.Config{CookieName: "sid"}))
	app.Use(middleware.CSRF())
	app.Routes(func(r *risego.Router) {
		r.Get("/token", func(c *risego.Context) error {
			token = c.Session().CSRFToken() // 捕获令牌（真实项目经模板输出）
			return c.Success("ok", nil)
		})
		r.Post("/transfer", func(c *risego.Context) error {
			return c.Success("转账成功", nil)
		})
	})
	return app, func() string {
		tk := token
		token = ""
		return tk
	}
}

func postForm(app *risego.App, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", path, strings.NewReader("_csrf="+token))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "https://evil.example.net") // 模拟跨站表单提交
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	return rec
}

// S03：跨站表单写请求必须被拒绝。
func TestCSRFCrossSiteFormRejected(t *testing.T) {
	app, _ := csrfApp(t)
	res := postForm(app, "/transfer", "wrong-token-from-evil-site")
	if res.Code != 403 {
		t.Fatalf("S03: 无令牌/错令牌的跨站写请求应 403，实际 %d", res.Code)
	}
	// 完全无令牌
	res2 := postForm(app, "/transfer", "")
	if res2.Code != 403 {
		t.Fatalf("S03: 无令牌应 403，实际 %d", res2.Code)
	}
}

// S03：携带合法令牌（同站）放行。
func TestCSRFLegitFormPasses(t *testing.T) {
	var issuedToken string
	app := risego.New()
	app.Use(middleware.Session(memory.New(), session.Config{CookieName: "sid"}))
	app.Use(middleware.CSRF())
	app.Routes(func(r *risego.Router) {
		r.Get("/token", func(c *risego.Context) error {
			issuedToken = c.Session().CSRFToken()
			return c.Success("ok", nil)
		})
		r.Post("/transfer", func(c *risego.Context) error {
			return c.Success("转账成功", nil)
		})
	})
	// 取令牌（同站请求，获得会话 Cookie）
	req := httptest.NewRequest("GET", "/token", nil)
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	sid := extractCookieValue(rec.Header().Get("Set-Cookie"), "sid")
	if issuedToken == "" || sid == "" {
		t.Fatalf("应取得令牌与会话 Cookie: token=%q cookie=%q", issuedToken, rec.Header().Get("Set-Cookie"))
	}
	// 带会话 Cookie + 令牌的写请求（模拟同站表单）
	req2 := httptest.NewRequest("POST", "/transfer", strings.NewReader("_csrf="+issuedToken))
	req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req2.AddCookie(&http.Cookie{Name: "sid", Value: sid})
	rec2 := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec2, req2)
	if rec2.Code != 200 {
		t.Fatalf("S03: 同站合法令牌应放行，实际 %d %s", rec2.Code, rec2.Body.String())
	}
}

// S03：Bearer Token 认证跳过（不可被第三方页面自动携带）。
func TestCSRFBearerSkipped(t *testing.T) {
	app := risego.New()
	app.Use(middleware.CSRF())
	app.Routes(func(r *risego.Router) {
		r.Post("/api", func(c *risego.Context) error { return c.Success("ok", nil) })
		r.Get("/api", func(c *risego.Context) error { return c.Success("ok", nil) })
	})
	req := httptest.NewRequest("POST", "/api", nil)
	req.Header.Set("Authorization", "Bearer some-token")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("S03: Bearer 请求应跳过 CSRF，实际 %d", rec.Code)
	}
	// GET 亦跳过
	req2 := httptest.NewRequest("GET", "/api", nil)
	rec2 := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec2, req2)
	if rec2.Code != 200 {
		t.Fatalf("安全方法应跳过: %d", rec2.Code)
	}
}
