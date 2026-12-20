package middleware_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/middleware"
	"github.com/baibanser/risego/v2/session"
	"github.com/baibanser/risego/v2/session/memory"
)

// RG20-043/045：Session 中间件将 Set-Cookie 写入缓冲 Response.Header：
// 错误响应保留 Cookie；外层中间件可见缓冲头；流式 commit 后不再写 Cookie 头。
func TestSessionMiddlewareBufferedCookieHeader(t *testing.T) {
	cfg := session.Config{CookieName: "sid", AllowInsecure: true}
	store := memory.New()
	app := risego.New()
	var seenCookie string
	app.Use(
		func(next risego.Handler) risego.Handler {
			return func(c *risego.Context) error {
				err := next(c)
				seenCookie = c.Response().Header().Get("Set-Cookie")
				return err
			}
		},
		middleware.Session(store, cfg),
	)
	app.Routes(func(r *risego.Router) {
		r.Post("/err", func(c *risego.Context) error {
			c.Session().Set("user", "x")
			return errs.ErrInvalid
		})
	})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/err", nil))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("错误响应状态码不符: %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "invalid_argument") {
		t.Fatalf("错误响应包络不符: %s", rec.Body.String())
	}
	sc := rec.Header().Get("Set-Cookie")
	if !strings.Contains(sc, "sid=") || !strings.Contains(sc, "Path=/") ||
		!strings.Contains(sc, "HttpOnly") || !strings.Contains(sc, "SameSite=Lax") {
		t.Fatalf("错误响应 Set-Cookie 属性不符: %q", sc)
	}
	if seenCookie == "" || !strings.Contains(seenCookie, "sid=") {
		t.Fatalf("Session Save 应写入缓冲 Response.Header（外层中间件应可见）: %q", seenCookie)
	}

	// 流式响应已 commit：仅保存会话数据，不把 Set-Cookie 写入缓冲 Header/响应头。
	app2 := risego.New()
	app2.Use(middleware.Session(memory.New(), cfg))
	app2.Routes(func(r *risego.Router) {
		r.Get("/stream", func(c *risego.Context) error {
			c.Session().Set("k", "v")
			return c.Stream("text/plain", func(w io.Writer) error {
				_, err := w.Write([]byte("ok"))
				return err
			})
		})
	})
	rec2 := httptest.NewRecorder()
	app2.Handler().ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/stream", nil))
	if rec2.Code != http.StatusOK || rec2.Body.String() != "ok" {
		t.Fatalf("流式响应异常: status=%d body=%q", rec2.Code, rec2.Body.String())
	}
	if got := rec2.Header().Get("Set-Cookie"); got != "" {
		t.Fatalf("流式 commit 后不应写 Set-Cookie 头: %q", got)
	}
}
