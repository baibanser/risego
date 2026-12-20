package risego_test

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2"
)

// 根路由 GET / 必须精确匹配 "/"，不得兜底未匹配路径（ServeMux 尾部斜杠子树语义回归）。
func TestRootRouteExactMatch(t *testing.T) {
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Get("/", func(c *risego.Context) error { return c.Success("web-home", nil) })
		r.Group("/api/v1", func(g *risego.Group) {
			g.Get("/users", func(c *risego.Context) error { return c.Success("api-users", nil) })
		})
		r.Get("/trail/", func(c *risego.Context) error { return c.Success("trail", nil) })
	})
	h := app.Handler()
	cases := []struct {
		method, path string
		wantCode     int
		wantBody     string
	}{
		{"GET", "/", 200, "web-home"},
		{"GET", "/api/v1", 404, `"code":"not_found"`},
		{"GET", "/api/v1/users", 200, "api-users"},
		{"GET", "/no-such-path", 404, `"code":"not_found"`},
		{"POST", "/", 405, `"code":"method_not_allowed"`},
		{"GET", "/trail/", 200, "trail"},
		{"GET", "/trail/extra", 404, `"code":"not_found"`},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		if rec.Code != tc.wantCode || !strings.Contains(rec.Body.String(), tc.wantBody) {
			t.Fatalf("%s %s: got %d %s, want %d containing %q", tc.method, tc.path, rec.Code, rec.Body.String(), tc.wantCode, tc.wantBody)
		}
	}
}
