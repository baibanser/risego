package middleware_test

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/auth"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/middleware"
)

func tokenIssuer(t *testing.T) *auth.TokenIssuer {
	t.Helper()
	issuer, err := auth.NewHS256([]byte(strings.Repeat("k", 32)), "test-api")
	if err != nil {
		t.Fatal(err)
	}
	return issuer
}

// TokenAuth：合法 token → ctx.User() 装配；缺失/非法 → 401。
func TestTokenAuth(t *testing.T) {
	issuer := tokenIssuer(t)
	token, err := issuer.Issue("100", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	app := risego.New()
	app.Use(middleware.TokenAuth(issuer))
	app.Routes(func(r *risego.Router) {
		r.Get("/me", func(c *risego.Context) error {
			u, ok := c.User().(*auth.Principal)
			if !ok || u == nil {
				return errs.NewError("internal_error", "user 未装配")
			}
			if u.Username != "100" {
				t.Errorf("Subject 应映射 Username: %+v", u)
			}
			if u.ID != 100 {
				t.Errorf("数字 Subject 应映射 ID: %+v", u)
			}
			return c.Success("ok", nil)
		})
	})
	doWithHeader := func(header string) int {
		req := httptest.NewRequest("GET", "/me", nil)
		if header != "" {
			req.Header.Set("Authorization", header)
		}
		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, req)
		return rec.Code
	}
	if code := doWithHeader("Bearer " + token); code != 200 {
		t.Fatalf("合法 token 应 200: %d", code)
	}
	if code := doWithHeader(""); code != 401 {
		t.Fatalf("缺 Authorization 应 401: %d", code)
	}
	if code := doWithHeader("Bearer garbage"); code != 401 {
		t.Fatalf("非法 token 应 401: %d", code)
	}
	if code := doWithHeader("Basic abc"); code != 401 {
		t.Fatalf("非 Bearer 应 401: %d", code)
	}
}

// RequirePermission：无权限 → 403；有权限/通配 → 放行。
func TestRequirePermission(t *testing.T) {
	issuer := tokenIssuer(t)
	token, _ := issuer.Issue("100", time.Hour)

	app := risego.New()
	app.Use(middleware.TokenAuth(issuer))
	app.Use(middleware.RequirePermission("user.update"))
	app.Routes(func(r *risego.Router) {
		r.Get("/x", func(c *risego.Context) error { return c.Success("ok", nil) })
	})
	do := func() int {
		req := httptest.NewRequest("GET", "/x", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, req)
		return rec.Code
	}
	if code := do(); code != 403 {
		t.Fatalf("无权限应 403: %d", code)
	}
	// 注入权限后放行
	app2 := risego.New()
	app2.Use(middleware.TokenAuth(issuer))
	app2.Use(middleware.RequirePermission("user.update"))
	app2.Routes(func(r *risego.Router) {
		r.Get("/x", func(c *risego.Context) error { return c.Success("ok", nil) })
	})
	// 经 SetCanFunc 注入（Policy 授权 v1 形态）
	auth.SetCanFunc(func(ctx context.Context, action string) bool {
		return action == "user.update" && auth.CurrentUser(ctx) != nil
	})
	t.Cleanup(func() { auth.SetCanFunc(nil) })
	req := httptest.NewRequest("GET", "/x", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	app2.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("自定义策略放行应 200: %d", rec.Code)
	}
}

// LoginRateLimit：IP+用户名组合键。
func TestLoginRateLimit(t *testing.T) {
	app := risego.New()
	app.Use(middleware.LoginRateLimit(2, time.Minute, func(c *risego.Context) string {
		return c.Post("username")
	}))
	app.Routes(func(r *risego.Router) {
		r.Post("/login", func(c *risego.Context) error { return c.NoContent() })
	})
	do := func(user string) int {
		req := httptest.NewRequest("POST", "/login", strings.NewReader("username="+user))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, req)
		return rec.Code
	}
	for i := 0; i < 2; i++ {
		if do("alice") != 204 {
			t.Fatal("同用户前 2 次应通过")
		}
	}
	if do("alice") != 429 {
		t.Fatal("同用户第 3 次应 429")
	}
	if do("bob") != 204 {
		t.Fatal("不同用户不受影响")
	}
}

// v1.7.0（ADR-025）：实例级 Policy 中间件与全局策略隔离。
func TestRequirePermissionWithPolicy(t *testing.T) {
	allowPolicy := auth.PolicyFunc(func(ctx context.Context, action string) bool {
		return action == "post.read"
	})
	denyPolicy := auth.PolicyFunc(func(ctx context.Context, action string) bool { return false })

	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Get("/allow", middleware.RequirePermissionWithPolicy(allowPolicy, "post.read")(func(c *risego.Context) error {
			return c.NoContent()
		}))
		r.Get("/deny", middleware.RequirePermissionWithPolicy(allowPolicy, "post.update")(func(c *risego.Context) error {
			return c.NoContent()
		}))
		r.Get("/nil", middleware.RequirePermissionWithPolicy(nil, "post.read")(func(c *risego.Context) error {
			return c.NoContent()
		}))
	})
	do := func(path string) int {
		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		return rec.Code
	}
	if code := do("/allow"); code != 204 {
		t.Fatalf("授权策略应放行: %d", code)
	}
	if code := do("/deny"); code != 403 {
		t.Fatalf("授权策略应拒绝: %d", code)
	}
	// nil policy 回退全局 auth.Can（无主体 → 403）
	if code := do("/nil"); code != 403 {
		t.Fatalf("nil policy 应回退全局策略并拒绝: %d", code)
	}
	_ = denyPolicy
}

// S-02：LoginRateLimitDual 同时限制账号维度与纯 IP 维度，切换用户名无法绕过 IP 上限。
func TestLoginRateLimitDual(t *testing.T) {
	app := risego.New()
	app.Use(middleware.LoginRateLimitDual(2, 3, time.Minute, func(c *risego.Context) string {
		return c.Post("username")
	}))
	app.Routes(func(r *risego.Router) {
		r.Post("/login", func(c *risego.Context) error { return c.NoContent() })
	})
	do := func(user, ip string) int {
		req := httptest.NewRequest("POST", "/login", strings.NewReader("username="+user))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.RemoteAddr = ip + ":12345"
		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, req)
		return rec.Code
	}
	// 同 IP 同账号：账号维度上限 2（两次独立调用，避免静态检查误判重复表达式）
	for i := 1; i <= 2; i++ {
		if code := do("alice", "198.51.100.1"); code != 204 {
			t.Fatalf("alice 第 %d 次应通过: %d", i, code)
		}
	}
	if do("alice", "198.51.100.1") != 429 {
		t.Fatal("alice 第 3 次应被账号桶 429")
	}
	// 同 IP 换用户：纯 IP 桶总上限 3（前两次 alice 已占用；此前的第 3 次是否消耗 IP 桶取决于实现）
	// 账号桶拒绝时 IP 桶可能已扣减，因此 bob 首次尝试可能即触达 IP 上限或再通过一次。
	// 关键断言：该 IP 无法无限换用户名绕过。
	blocked := 0
	for i := 0; i < 5; i++ {
		u := "spray" + string(rune('a'+i))
		if do(u, "198.51.100.1") == 429 {
			blocked++
		}
	}
	if blocked == 0 {
		t.Fatal("同 IP 变换用户名应触达纯 IP 上限被限流")
	}
	// 不同 IP 互不影响
	if do("alice", "198.51.100.2") != 204 {
		t.Fatal("不同 IP 不应受其他 IP 限流影响")
	}
}
