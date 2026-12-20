package middleware_test

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/auth"
	"github.com/baibanser/risego/v2/middleware"
	"github.com/baibanser/risego/v2/tenant"
)

func TestTenantFromClaimAndContextIsolation(t *testing.T) {
	issuer := tokenIssuer(t)
	issue := func(extra map[string]any) string {
		t.Helper()
		tok, err := issuer.IssueWithClaims(auth.Claims{Subject: "100", Extra: extra}, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	tokA := issue(map[string]any{"tenant_id": "tenant-a", "role": "editor"})
	tokB := issue(map[string]any{"tenant_id": "tenant-b"})
	tokMissing := issue(nil)
	tokBad := issue(map[string]any{"tenant_id": "bad id"})
	tokNum := issue(map[string]any{"tenant_id": 123})

	app := risego.New()
	app.Use(middleware.TokenAuth(issuer), middleware.TenantFromClaim("tenant_id"), middleware.RequireTenant())
	var seen []string
	var extraRole any
	app.Routes(func(r *risego.Router) {
		r.Get("/me", func(c *risego.Context) error {
			id, ok := tenant.FromContext(c.Context)
			if !ok || id == "" {
				return c.Success("missing", nil)
			}
			seen = append(seen, string(id))
			if string(id) == "tenant-a" {
				if p, ok := c.User().(*auth.Principal); ok {
					extraRole = p.Extra["role"]
				}
			}
			// 请求头伪造不得覆盖已认证 claim
			if c.Request().Header.Get("X-Tenant-ID") != "" && string(c.TenantID()) != "tenant-a" {
				t.Errorf("header 不应覆盖租户: ctx=%s c=%s", id, c.TenantID())
			}
			return c.Success("ok", map[string]any{"tenant": string(id), "ctx_tenant": string(c.TenantID())})
		})
	})
	do := func(tok string, headers map[string]string) int {
		req := httptest.NewRequest("GET", "/me", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, req)
		return rec.Code
	}
	if code := do(tokA, map[string]string{"X-Tenant-ID": "tenant-b"}); code != 200 {
		t.Fatalf("合法租户请求应 200: %d", code)
	}
	if code := do(tokB, nil); code != 200 {
		t.Fatalf("tenant-b 请求应 200: %d", code)
	}
	if len(seen) != 2 || seen[0] != "tenant-a" || seen[1] != "tenant-b" {
		t.Fatalf("租户上下文串用: %v", seen)
	}
	if extraRole != "editor" {
		t.Fatalf("JWT 自定义 claim 应进入 Principal.Extra: %v", extraRole)
	}
	for name, tok := range map[string]string{"missing": tokMissing, "bad": tokBad, "number": tokNum} {
		if code := do(tok, nil); code != 401 {
			t.Fatalf("%s 租户声明应 401，实际 %d", name, code)
		}
	}
}

func TestRequireTenantForCustomAuth(t *testing.T) {
	app := risego.New()
	app.Use(middleware.RequireTenant())
	app.Routes(func(r *risego.Router) {
		r.Get("/x", func(c *risego.Context) error { return c.Success("ok", nil) })
	})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/x", nil))
	if rec.Code != 401 {
		t.Fatalf("缺失租户应 401: %d", rec.Code)
	}

	// 自定义认证中间件写入 tenant.WithID 后 RequireTenant 放行
	app2 := risego.New()
	app2.Use(func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			c.Context = tenant.WithID(c.Context, "tenant-z")
			return next(c)
		}
	}, middleware.RequireTenant())
	app2.Routes(func(r *risego.Router) {
		r.Get("/x", func(c *risego.Context) error {
			if string(c.TenantID()) != "tenant-z" {
				return c.NoContent()
			}
			return c.Success("ok", nil)
		})
	})
	rec2 := httptest.NewRecorder()
	app2.Handler().ServeHTTP(rec2, httptest.NewRequest("GET", "/x", nil))
	if rec2.Code != 200 {
		t.Fatalf("自定义租户 context 应 200: %d", rec2.Code)
	}
	// 空 claim 名称配置错误
	bad := risego.New()
	bad.Use(middleware.TenantFromClaim(""))
	bad.Routes(func(r *risego.Router) { r.Get("/", func(c *risego.Context) error { return c.NoContent() }) })
	rec3 := httptest.NewRecorder()
	bad.Handler().ServeHTTP(rec3, httptest.NewRequest("GET", "/", nil))
	if rec3.Code == 200 {
		t.Fatal("空 claim 名应报错")
	}
	_ = context.Background()
}
