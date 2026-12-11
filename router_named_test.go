package risego_test

import (
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/baibanser/risego"
	"github.com/baibanser/risego/errs"
)

// 命名路由注册 + URL 反向生成（文档 03 §7.2.5 P1）。
func TestNamedRouteAndURLReverse(t *testing.T) {
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Named("user.show").Get("/api/v1/users/{id}", func(c *risego.Context) error {
			return c.Success("ok", nil)
		})
		r.Named("user.index").Get("/api/v1/users", func(c *risego.Context) error {
			return c.Success("ok", nil)
		})
	})

	// 反向生成
	url, err := app.RouteURL("user.show", map[string]string{"id": "42"})
	if err != nil || url != "/api/v1/users/42" {
		t.Fatalf("URL 反向生成: url=%q err=%v", url, err)
	}
	url, _ = app.RouteURL("user.index", nil)
	if url != "/api/v1/users" {
		t.Fatalf("无参路由: %q", url)
	}

	// 未知名
	if _, err := app.RouteURL("nope", nil); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("未知名应报错: %v", err)
	}
	// 缺参数
	if _, err := app.RouteURL("user.show", nil); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("缺参数应报错: %v", err)
	}
	// 重复注册应 panic
	defer func() {
		if recover() == nil {
			t.Fatal("命名路由重复应 panic")
		}
	}()
	app.Routes(func(r *risego.Router) {
		r.Named("user.show").Get("/x", func(c *risego.Context) error { return nil })
	})
}

// 资源路由：全五方法 + 部分实现。
func TestResourceRoutes(t *testing.T) {
	full := &fullResource{}
	partial := &partialResource{}

	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Resource("/users", full)
	})

	tests := []struct {
		method, path string
		want         int
	}{
		{"GET", "/users", 200},
		{"POST", "/users", 200},
		{"GET", "/users/1", 200},
		{"PUT", "/users/1", 200},
		{"PATCH", "/users/1", 200},
		{"DELETE", "/users/1", 200},
	}
	for _, tc := range tests {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s %s → %d，期望 %d", tc.method, tc.path, rec.Code, tc.want)
		}
	}

	// 部分实现：只注册存在的方法
	app2 := risego.New()
	app2.Routes(func(r *risego.Router) {
		r.Resource("/items", partial) // 只有 Index/Show
	})
	req := httptest.NewRequest("GET", "/items", nil)
	rec := httptest.NewRecorder()
	app2.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("部分实现 Index 应 200: %d", rec.Code)
	}
}

type fullResource struct{}

func (fullResource) Index(c *risego.Context) error   { return c.Success("index", nil) }
func (fullResource) Store(c *risego.Context) error   { return c.Success("store", nil) }
func (fullResource) Show(c *risego.Context) error    { return c.Success("show", nil) }
func (fullResource) Update(c *risego.Context) error  { return c.Success("update", nil) }
func (fullResource) Destroy(c *risego.Context) error { return c.Success("destroy", nil) }

type partialResource struct{}

func (partialResource) Index(c *risego.Context) error { return c.Success("index", nil) }
func (partialResource) Show(c *risego.Context) error  { return c.Success("show", nil) }

// 部分实现需要空方法补齐接口
func (partialResource) Store(c *risego.Context) error {
	return errs.NewError("not_implemented", "未实现", errs.WithStatus(501))
}
func (partialResource) Update(c *risego.Context) error {
	return errs.NewError("not_implemented", "未实现", errs.WithStatus(501))
}
func (partialResource) Destroy(c *risego.Context) error {
	return errs.NewError("not_implemented", "未实现", errs.WithStatus(501))
}
