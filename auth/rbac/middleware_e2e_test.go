package rbac_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/auth"
	"github.com/baibanser/risego/v2/auth/rbac"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/middleware"
)

// rbac.Middleware + RequirePermission 全链路 e2e（ADR-013 §2 零配置打通）。
func TestRBACMiddlewareE2E(t *testing.T) {
	ctx, _, s := rbacDB(t)

	// 角色/权限/用户角色
	if err := s.GrantPermission(ctx, "editor", "post.create"); err != nil {
		t.Fatal(err)
	}
	if err := s.GrantPermission(ctx, "admin", "*"); err != nil {
		t.Fatal(err)
	}
	if err := s.AssignRole(ctx, 100, "editor"); err != nil {
		t.Fatal(err)
	}
	if err := s.AssignRole(ctx, 200, "admin"); err != nil {
		t.Fatal(err)
	}
	// user 300 无任何角色

	issuer, err := auth.NewHS256([]byte(strings.Repeat("k", 32)), "rbac-test")
	if err != nil {
		t.Fatal(err)
	}
	tokEditor, _ := issuer.Issue("100", time.Hour)
	tokAdmin, _ := issuer.Issue("200", time.Hour)
	tokNobody, _ := issuer.Issue("300", time.Hour)

	app := risego.New()
	app.Use(rbac.Middleware(issuer, s))
	app.Use(middleware.RequirePermission("post.create"))
	app.Routes(func(r *risego.Router) {
		r.Post("/posts", func(c *risego.Context) error {
			return c.Success("created", nil)
		})
	})

	do := func(token string) int {
		rec := newRecorder()
		app.Handler().ServeHTTP(rec, newAuthedRequest("/posts", token))
		return rec.Code
	}
	if code := do(tokEditor); code != 200 {
		t.Fatalf("editor 有 post.create 应 200: %d", code)
	}
	if code := do(tokAdmin); code != 200 {
		t.Fatalf("admin 通配 * 应 200: %d", code)
	}
	if code := do(tokNobody); code != 403 {
		t.Fatalf("无角色应 403: %d", code)
	}
	if code := do("Bearer garbage"); code != 401 {
		t.Fatalf("非法 token 应 401: %d", code)
	}

	// 收权即时生效（实时查 DB 的核心承诺）
	if err := s.RevokePermission(ctx, "editor", "post.create"); err != nil {
		t.Fatal(err)
	}
	if code := do(tokEditor); code != 403 {
		t.Fatalf("收权后应 403: %d", code)
	}

	// 默认 TokenAuth 行为不变（回归锚点）：Principal.Permissions 空 → 403
	app2 := risego.New()
	app2.Use(middleware.TokenAuth(issuer))
	app2.Use(middleware.RequirePermission("post.create"))
	app2.Routes(func(r *risego.Router) {
		r.Post("/posts", func(c *risego.Context) error { return c.Success("ok", nil) })
	})
	rec := newRecorder()
	app2.Handler().ServeHTTP(rec, newAuthedRequest("/posts", tokEditor))
	if rec.Code != 403 {
		t.Fatalf("默认 TokenAuth（无权限来源）应 403: %d", rec.Code)
	}
}

var _ = errs.ErrForbidden

// newAuthedRequest 构造带 Bearer 头的 POST 请求。
func newAuthedRequest(target, token string) *http.Request {
	req := httptest.NewRequest("POST", target, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req
}

func newRecorder() *httptest.ResponseRecorder { return httptest.NewRecorder() }
