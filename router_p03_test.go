package risego_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/baibanser/risego/v2"
)

// v1.7.4 P-03：404/405 的 RoutePattern 固定为 unmatched / method_not_allowed（防指标高基数）。
func TestUnknownRoutePatternLabels(t *testing.T) {
	var lastPattern string
	app := risego.New()
	app.Use(func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			err := next(c)
			lastPattern = c.RoutePattern()
			return err
		}
	})
	app.Routes(func(r *risego.Router) {
		r.Get("/exists", func(c *risego.Context) error { return c.Success("ok", nil) })
	})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/no-such-random-path-12345", nil))
	if rec.Code != http.StatusNotFound || lastPattern != "unmatched" {
		t.Fatalf("404 标签应为 unmatched: code=%d pattern=%q", rec.Code, lastPattern)
	}
	rec2 := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec2, httptest.NewRequest(http.MethodPost, "/exists", nil))
	if rec2.Code != http.StatusMethodNotAllowed || lastPattern != "method_not_allowed" {
		t.Fatalf("405 标签应为 method_not_allowed: code=%d pattern=%q", rec2.Code, lastPattern)
	}
}

// v1.7.4 P-02：预编译链保持全局→分组→路由顺序。
func TestMiddlewareChainOrderPreserved(t *testing.T) {
	var order []string
	mw := func(name string) risego.Middleware {
		return func(next risego.Handler) risego.Handler {
			return func(c *risego.Context) error {
				order = append(order, name+":in")
				err := next(c)
				order = append(order, name+":out")
				return err
			}
		}
	}
	app := risego.New()
	app.Use(mw("global"))
	app.Routes(func(r *risego.Router) {
		r.Group("/g", func(g *risego.Group) {
			g.Use(mw("group"))
			g.Get("/x", func(c *risego.Context) error {
				order = append(order, "handler")
				return c.Success("ok", nil)
			})
		})
	})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/g/x", nil))
	want := []string{"global:in", "group:in", "handler", "group:out", "global:out"}
	if len(order) != len(want) {
		t.Fatalf("顺序不符: %v", order)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("顺序不符: got=%v want=%v", order, want)
		}
	}
}
