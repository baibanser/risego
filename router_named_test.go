package risego_test

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/errs"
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
	// 多余参数
	if _, err := app.RouteURL("user.show", map[string]string{"id": "1", "junk": "x"}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("多余参数应报错: %v", err)
	}
	// CORE-001：特殊字符按路径段转义，不破坏 URL 结构；中文百分号编码
	url, err = app.RouteURL("user.show", map[string]string{"id": "a/b?c#d e"})
	if err != nil || url != `/api/v1/users/a%2Fb%3Fc%23d%20e` {
		t.Fatalf("特殊字符应转义: url=%q err=%v", url, err)
	}
	url, err = app.RouteURL("user.show", map[string]string{"id": "中文"})
	if err != nil || url != "/api/v1/users/%E4%B8%AD%E6%96%87" {
		t.Fatalf("中文应百分号编码: url=%q err=%v", url, err)
	}
	// 参数值内嵌占位符形态文本应被编码，不能残留或伪造占位符
	url, err = app.RouteURL("user.show", map[string]string{"id": "1{junk}"})
	if err != nil || !strings.Contains(url, "%7Bjunk%7D") {
		t.Fatalf("占位符形态文本应被编码: url=%q err=%v", url, err)
	}
	// 空参数值允许，生成空段
	url, err = app.RouteURL("user.show", map[string]string{"id": ""})
	if err != nil || url != "/api/v1/users/" {
		t.Fatalf("空参数值应生成空段: url=%q err=%v", url, err)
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

	// 部分实现：只注册存在的方法（v1.4.0 子集注册）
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
	// 未注册的方法 → 405 包络 + Allow 头（修复前 404 或 501 混乱）
	for _, tc := range []struct{ method, path string }{
		{"POST", "/items"}, {"PUT", "/items/1"}, {"DELETE", "/items/1"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rec := httptest.NewRecorder()
		app2.Handler().ServeHTTP(rec, req)
		if rec.Code != 405 {
			t.Fatalf("%s %s 未注册方法应 405: %d body=%s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
		if allow := rec.Header().Get("Allow"); !strings.Contains(allow, "GET") {
			t.Fatalf("405 应带 Allow 头: %q", allow)
		}
	}
	// 已注册方法不受影响
	req = httptest.NewRequest("GET", "/items/1", nil)
	rec = httptest.NewRecorder()
	app2.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("部分实现 Show 应 200: %d", rec.Code)
	}
}

// TestResourceZeroMethodsPanics v1.4.0：零方法集注册期 panic（快速失败）。
func TestResourceZeroMethodsPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("零方法 Resource 应 panic")
		}
	}()
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Resource("/empty", struct{}{})
	})
}

// TestGroupRouteListName v1.4.0：GroupOption.Name 在 RouteList 展示。
func TestGroupRouteListName(t *testing.T) {
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Group("/api/v1", func(g *risego.Group) {
			g.Get("/users", func(c *risego.Context) error { return c.NoContent() })
		}, risego.Name("用户"))
		r.Get("/health", func(c *risego.Context) error { return c.NoContent() })
	})
	list := app.RouteList()
	seen := map[string]string{}
	for _, ri := range list {
		seen[ri.Method+" "+ri.Pattern] = ri.Name
	}
	if seen["GET /api/v1/users"] != "用户" {
		t.Fatalf("分组名未展示: %v", seen)
	}
	if n, ok := seen["GET /health"]; !ok || n != "" {
		t.Fatalf("未分组路由 Name 应为空: %v", seen)
	}
}

// TestMethodNotAllowedEnvelope v1.4.0 A2：路径命中 pattern 但方法不符
// → 405 包络（此前一律 404）。
func TestMethodNotAllowedEnvelope(t *testing.T) {
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Get("/users/{id}", func(c *risego.Context) error { return c.NoContent() })
		r.Post("/users", func(c *risego.Context) error { return c.NoContent() })
	})
	req := httptest.NewRequest("DELETE", "/users/5", nil)
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != 405 {
		t.Fatalf("DELETE /users/5 应 405（修复前 404）: %d body=%s", rec.Code, rec.Body.String())
	}
	if allow := rec.Header().Get("Allow"); allow != "GET, HEAD" {
		t.Fatalf("Allow 头不符: %q", allow)
	}
	if !strings.Contains(rec.Body.String(), "method_not_allowed") {
		t.Fatalf("包络 code 应为 method_not_allowed: %s", rec.Body.String())
	}
	// 路径完全不存在 → 仍 404
	req = httptest.NewRequest("GET", "/nope/nope", nil)
	rec = httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != 404 {
		t.Fatalf("未知路径应 404: %d", rec.Code)
	}
}

// TestTrailingSlashRedirect v1.4.0 A2（审计 F-12）：开启后 /a/ → 301 /a
// 保留 query；默认关闭严格匹配。
func TestTrailingSlashRedirect(t *testing.T) {
	// 默认关闭：/a/ → 404
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Get("/a", func(c *risego.Context) error { return c.NoContent() })
	})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/a/", nil))
	if rec.Code != 404 {
		t.Fatalf("默认关闭时 /a/ 应 404: %d", rec.Code)
	}
	// 开启：301 + query 保留
	app2 := risego.New(risego.WithTrailingSlashRedirect())
	app2.Routes(func(r *risego.Router) {
		r.Get("/a", func(c *risego.Context) error { return c.NoContent() })
	})
	rec = httptest.NewRecorder()
	app2.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/a/?x=1", nil))
	if rec.Code != 301 {
		t.Fatalf("开启后 /a/ 应 301: %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/a?x=1" {
		t.Fatalf("Location 应保留 query: %q", loc)
	}
	// 无尾斜杠不受影响
	rec = httptest.NewRecorder()
	app2.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/a", nil))
	if rec.Code != 204 {
		t.Fatalf("/a 不应受影响: %d", rec.Code)
	}
}

// TestParamUUID v1.4.0 A2（审计 F-10）：合法/非法/缺失三路。
func TestParamUUID(t *testing.T) {
	app := risego.New()
	valid := "123e4567-e89b-12d3-a456-426614174000"
	app.Routes(func(r *risego.Router) {
		r.Get("/u/{id}", func(c *risego.Context) error {
			id, err := c.ParamUUID("id")
			if err != nil {
				return err
			}
			if id != valid {
				t.Fatalf("ParamUUID=%q", id)
			}
			return c.NoContent()
		})
	})
	// 合法
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/u/"+valid, nil))
	if rec.Code != 204 {
		t.Fatalf("合法 UUID 应 204: %d body=%s", rec.Code, rec.Body.String())
	}
	// 非法 → 422
	rec = httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/u/not-a-uuid", nil))
	if rec.Code != 422 {
		t.Fatalf("非法 UUID 应 422: %d body=%s", rec.Code, rec.Body.String())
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

// Store/Update/Destroy 未实现——v1.4.0 子集注册下不注册对应路由，
// 请求命中 405 包络（此前需 501 占位补齐接口）。
