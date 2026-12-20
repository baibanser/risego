package middleware_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/middleware"
	"github.com/baibanser/risego/v2/session"
	"github.com/baibanser/risego/v2/session/memory"
)

func sessApp(t *testing.T, cfg session.Config, handler risego.Handler) *risego.App {
	t.Helper()
	app := risego.New()
	app.Use(middleware.Session(memory.New(), cfg), middleware.Recover())
	app.Routes(func(r *risego.Router) {
		r.Post("/login", handler)
		r.Get("/me", handler)
	})
	return app
}

func do(t *testing.T, app *risego.App, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	return rec
}

// S04：Cookie 安全属性检查。
func TestSessionCookieSecurityAttrs(t *testing.T) {
	cfg := session.Config{Secure: true}
	app := sessApp(t, cfg, func(c *risego.Context) error {
		c.Session().Set("k", 1)
		return c.Success("ok", nil)
	})
	req := httptest.NewRequest("POST", "/login", nil)
	rec := do(t, app, req)
	sc := rec.Header().Get("Set-Cookie")
	for _, want := range []string{
		"__Host-session=", "HttpOnly", "Secure", "SameSite=Lax", "Path=/",
	} {
		if !strings.Contains(sc, want) {
			t.Fatalf("S04: Set-Cookie 缺少 %q: %q", want, sc)
		}
	}
	if strings.Contains(sc, "Domain=") {
		t.Fatal("__Host- 前缀禁止 Domain 属性")
	}
}

// S05：会话固定攻击——登录后 Regenerate 更换 ID 并销毁攻击者预置 ID。
func TestSessionFixationRegenerated(t *testing.T) {
	store := memory.New()
	cfg := session.Config{CookieName: "sid", AllowInsecure: true}
	app := risego.New()
	app.Use(middleware.Session(store, cfg))
	app.Routes(func(r *risego.Router) {
		r.Post("/login", func(c *risego.Context) error {
			// 登录成功：写会话并轮换 ID
			c.Session().Set("user_id", int64(1))
			c.Session().Regenerate()
			return c.Success("ok", nil)
		})
		r.Get("/me", func(c *risego.Context) error {
			if c.Session().GetInt64("user_id") == 1 {
				return c.Success("authed", nil)
			}
			return c.NoContent()
		})
	})
	// 攻击者预置的会话 ID（受害者的浏览器将携带它）
	fixedID := "attacker-fixed-id"
	// 先让该 ID 在 store 中有效（模拟攻击者创建的会话）
	probe := httptest.NewRequest("GET", "/me", nil)
	probe.AddCookie(&http.Cookie{Name: "sid", Value: fixedID})
	do(t, app, probe) // 触发保存，使 fixedID 成为有效会话

	req := httptest.NewRequest("POST", "/login", nil)
	req.AddCookie(&http.Cookie{Name: "sid", Value: fixedID})
	rec := do(t, app, req)
	newCookie := rec.Header().Get("Set-Cookie")
	if !strings.Contains(newCookie, "sid=") {
		t.Fatalf("应下发新 Cookie: %q", newCookie)
	}
	newID := extractCookieValue(newCookie, "sid")
	if newID == fixedID {
		t.Fatal("S05: 登录后必须轮换会话 ID")
	}
	// 旧 ID 失效
	check := httptest.NewRequest("GET", "/me", nil)
	check.AddCookie(&http.Cookie{Name: "sid", Value: fixedID})
	rec2 := do(t, app, check)
	if strings.Contains(rec2.Body.String(), "authed") {
		t.Fatal("S05: 旧（固定）ID 必须失效")
	}
	// 新 ID 有效
	check2 := httptest.NewRequest("GET", "/me", nil)
	check2.AddCookie(&http.Cookie{Name: "sid", Value: newID})
	rec3 := do(t, app, check2)
	if !strings.Contains(rec3.Body.String(), "authed") {
		t.Fatal("新 ID 应认证有效")
	}
}

func extractCookieValue(setCookie, name string) string {
	for _, part := range strings.Split(setCookie, ";") {
		kv := strings.TrimSpace(part)
		if strings.HasPrefix(kv, name+"=") {
			return strings.TrimPrefix(kv, name+"=")
		}
	}
	return ""
}

// 双超时：空闲超时后会话数据不再可见（session.Load 校验 LastSeen）。
func TestSessionIdleExpiry(t *testing.T) {
	store := memory.New()
	cfg := session.Config{CookieName: "sid", IdleTimeout: 10 * time.Millisecond, AllowInsecure: true}
	app := risego.New()
	app.Use(middleware.Session(store, cfg))
	app.Routes(func(r *risego.Router) {
		r.Get("/me", func(c *risego.Context) error {
			c.Session().Set("k", 1)
			return c.Success("ok", nil)
		})
	})
	req := httptest.NewRequest("GET", "/me", nil)
	rec := do(t, app, req)
	id := extractCookieValue(rec.Header().Get("Set-Cookie"), "sid")

	// 将 LastSeen 拨回超过 IdleTimeout
	d, _, _ := store.Load(context.Background(), id)
	d.LastSeen = time.Now().UTC().Add(-time.Minute)
	_ = store.Save(context.Background(), id, d)

	req2 := httptest.NewRequest("GET", "/me", nil)
	req2.AddCookie(&http.Cookie{Name: "sid", Value: id})
	rec2 := do(t, app, req2)
	// 超时会话被丢弃：读到的是全新会话（k 不存在），且下发新 Cookie
	if strings.Contains(rec2.Body.String(), `"k":1`) {
		t.Fatalf("空闲超时会话数据应不可见: %s", rec2.Body.String())
	}
	if !strings.Contains(rec2.Header().Get("Set-Cookie"), "sid=") {
		t.Fatal("过期后应重新下发会话 Cookie")
	}
}

// SEC-002：非法 Cookie 配置必须在启动阶段快速失败，不静默生成无效 Cookie。
func TestSessionInvalidConfigPanics(t *testing.T) {
	cases := []session.Config{
		{CookieName: "__Host-session", Secure: false, SameSite: "Lax"}, // 显式 __Host- 缺 Secure
		{Secure: true, SameSite: "Lax", Path: "/app"},                  // __Host- 非法 Path
		{Secure: true, SameSite: "Lax", Domain: "example.com"},         // __Host- 带 Domain
		{CookieName: "sid", Secure: false, SameSite: "None"},           // None 缺 Secure
		{CookieName: "sid", Secure: true, SameSite: "bogus"},           // SameSite 白名单外
	}
	for i, cfg := range cases {
		func() {
			defer func() {
				if recover() == nil {
					t.Fatalf("case %d: 非法配置应 panic", i)
				}
			}()
			middleware.Session(memory.New(), cfg)
		}()
	}
}
