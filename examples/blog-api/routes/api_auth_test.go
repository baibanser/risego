package routes_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/errs"
	apicontroller "github.com/baibanser/risego/v2/examples/blog-api/app/api/controller"
	"github.com/baibanser/risego/v2/examples/blog-api/routes"
)

// 公开只读：GET /api/v1/posts 与 /posts/{id} 不进入 authMW；其余 API 仍先经认证。
func TestPublicBlogReadRoutesSkipAuth(t *testing.T) {
	var authCalls int
	authMW := func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			authCalls++
			return errs.ErrUnauthorized
		}
	}
	app := risego.New()
	// 公开路径会进入 handler（控制器依赖为 nil，故意 panic），用测试中间件吞掉 panic，
	// 只观察 authMW 是否被调用。
	app.Use(func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) (err error) {
			defer func() {
				if recover() != nil {
					err = nil
				}
			}()
			return next(c)
		}
	})
	app.Routes(func(r *risego.Router) {
		routes.Register(r, authMW,
			apicontroller.NewUserController(nil),
			apicontroller.NewPostController(nil))
	})
	h := app.Handler()

	for _, target := range []string{"/api/v1/posts", "/api/v1/posts/1"} {
		authCalls = 0
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		if authCalls != 0 {
			t.Fatalf("GET %s 不应校验 Bearer JWT（authMW 调用 %d 次）", target, authCalls)
		}
	}
	protected := []struct{ method, path string }{
		{http.MethodGet, "/api/v1"},
		{http.MethodGet, "/api/v1/users"},
		{http.MethodGet, "/api/v1/users/1"},
		{http.MethodPost, "/api/v1/users"},
		{http.MethodPut, "/api/v1/users/1"},
		{http.MethodPatch, "/api/v1/users/1"},
		{http.MethodDelete, "/api/v1/users/1"},
		{http.MethodPost, "/api/v1/posts"},
		{http.MethodPut, "/api/v1/posts/1"},
		{http.MethodDelete, "/api/v1/posts/1"},
	}
	for _, tc := range protected {
		authCalls = 0
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		if authCalls != 1 || rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s 应先经 Bearer JWT 认证: authCalls=%d code=%d", tc.method, tc.path, authCalls, rec.Code)
		}
	}
}
