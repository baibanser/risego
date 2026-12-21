package risego_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/errs"
)

func optMW(name string, trace *[]string) risego.Middleware {
	return func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			*trace = append(*trace, name+":in")
			err := next(c)
			*trace = append(*trace, name+":out")
			return err
		}
	}
}

func doServe(app *risego.App, method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec
}

func TestRouteOptionMiddlewareOrder(t *testing.T) {
	var trace []string
	app := risego.New()
	app.Use(optMW("global", &trace))
	app.Routes(func(r *risego.Router) {
		r.Group("/api", func(g *risego.Group) {
			g.Use(optMW("parent", &trace))
			g.Group("/v1", func(sub *risego.Group) {
				sub.Use(optMW("child", &trace))
				sub.Get("/items/{id}", func(c *risego.Context) error {
					trace = append(trace, "handler")
					return c.Success("ok", nil)
				}, risego.Use(optMW("route1", &trace), optMW("route2", &trace)), risego.Where("id", `\d+`))
			})
		})
	})
	rec := doServe(app, http.MethodGet, "/api/v1/items/42")
	if rec.Code != 200 {
		t.Fatalf("合法路由应 200: %d %s", rec.Code, rec.Body.String())
	}
	want := []string{
		"global:in", "parent:in", "child:in", "route1:in", "route2:in",
		"handler",
		"route2:out", "route1:out", "child:out", "parent:out", "global:out",
	}
	if len(trace) != len(want) {
		t.Fatalf("中间件顺序不符: got=%v want=%v", trace, want)
	}
	for i := range want {
		if trace[i] != want[i] {
			t.Fatalf("中间件顺序不符: got=%v want=%v", trace, want)
		}
	}
}

func TestRouteWherePostMatch(t *testing.T) {
	var trace []string
	handlerCalls := 0
	app := risego.New()
	app.Use(optMW("global", &trace))
	app.Routes(func(r *risego.Router) {
		r.Get("/users/{id}", func(c *risego.Context) error {
			handlerCalls++
			return c.Success("ok", map[string]any{"id": c.Param("id")})
		}, risego.Use(optMW("route", &trace)), risego.Where("id", `\d+`))
		r.Get("/pair/{a}/{b}", func(c *risego.Context) error { return c.NoContent() },
			risego.Where("a", `[a-z]+`), risego.Where("b", `\d+`))
		// 更具体的静态路由仍由 ServeMux 优先匹配；Where 不参与匹配优先级。
		r.Get("/users/special", func(c *risego.Context) error { return c.Success("special", nil) })
	})
	if rec := doServe(app, http.MethodGet, "/users/123"); rec.Code != 200 || handlerCalls != 1 {
		t.Fatalf("Where 通过应进入 Handler: %d calls=%d", rec.Code, handlerCalls)
	}
	trace = nil
	rec := doServe(app, http.MethodGet, "/users/abc")
	if rec.Code != 404 {
		t.Fatalf("Where 不匹配应 404: %d %s", rec.Code, rec.Body.String())
	}
	if handlerCalls != 1 {
		t.Fatalf("Where 不匹配不得执行 Handler: calls=%d", handlerCalls)
	}
	for _, want := range []string{"global:in", "route:in", "route:out", "global:out"} {
		found := false
		for _, got := range trace {
			if got == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("Where 不匹配时中间件仍应执行到校验点，缺少 %q: %v", want, trace)
		}
	}
	var env struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	if env.Code != "not_found" {
		t.Fatalf("Where 不匹配应返回 not_found 包络: %s", rec.Body.String())
	}
	// 多个 Where 全部通过才进入 Handler
	if rec := doServe(app, http.MethodGet, "/pair/abc/123"); rec.Code != 204 {
		t.Fatalf("多 Where 通过: %d", rec.Code)
	}
	if rec := doServe(app, http.MethodGet, "/pair/abc/x"); rec.Code != 404 {
		t.Fatalf("多 Where 第二个失败应 404: %d", rec.Code)
	}
	if rec := doServe(app, http.MethodGet, "/pair/1/123"); rec.Code != 404 {
		t.Fatalf("多 Where 第一个失败应 404: %d", rec.Code)
	}
	// 静态路由优先于带 Where 的占位路由
	rec = doServe(app, http.MethodGet, "/users/special")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"special"`) {
		t.Fatalf("静态路由应保持优先: %d %s", rec.Code, rec.Body.String())
	}
	// 非法正则注册期 panic
	appBad := risego.New()
	defer func() {
		if recover() == nil {
			t.Fatal("Where 非法正则应在注册期 panic")
		}
	}()
	appBad.Routes(func(r *risego.Router) {
		r.Get("/x/{id}", func(c *risego.Context) error { return nil }, risego.Where("id", "["))
	})
}

func TestRouteNameOptionAndURL(t *testing.T) {
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Get("/users/{id}", func(c *risego.Context) error { return c.NoContent() },
			risego.RouteName("users.show"))
		r.Group("/api/v1", func(g *risego.Group) {
			g.Get("/orders/{id}", func(c *risego.Context) error { return c.NoContent() },
				risego.RouteName("orders.show"))
		})
	})
	u, err := app.RouteURL("users.show", map[string]string{"id": "42"})
	if err != nil || u != "/users/42" {
		t.Fatalf("RouteName URL 生成不符: %q err=%v", u, err)
	}
	u, err = app.RouteURL("orders.show", map[string]string{"id": "7"})
	if err != nil || u != "/api/v1/orders/7" {
		t.Fatalf("分组 RouteName URL 生成不符: %q err=%v", u, err)
	}
	// RouteList 携带路由名与中间件数量
	var found bool
	for _, ri := range app.RouteList() {
		if ri.Method == "GET" && ri.Pattern == "/api/v1/orders/{id}" && ri.RouteName == "orders.show" {
			found = true
		}
	}
	if !found {
		t.Fatalf("RouteList 缺少 RouteName: %+v", app.RouteList())
	}
	// 与 Named 共用名称表：重复名称注册期 panic
	for name, fn := range map[string]func(){
		"duplicate RouteName": func() {
			a := risego.New()
			a.Routes(func(r *risego.Router) {
				r.Get("/a", func(c *risego.Context) error { return nil }, risego.RouteName("dup"))
				r.Get("/b", func(c *risego.Context) error { return nil }, risego.RouteName("dup"))
			})
		},
		"RouteName vs Named": func() {
			a := risego.New()
			a.Routes(func(r *risego.Router) {
				r.Named("dup").Get("/a", func(c *risego.Context) error { return nil })
				r.Get("/b", func(c *risego.Context) error { return nil }, risego.RouteName("dup"))
			})
		},
		"empty RouteName": func() {
			a := risego.New()
			a.Routes(func(r *risego.Router) {
				r.Get("/a", func(c *risego.Context) error { return nil }, risego.RouteName(""))
			})
		},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Fatalf("%s 应 panic", name)
				}
			}()
			fn()
		}()
	}
}

func TestRouterFallback(t *testing.T) {
	var trace []string
	fallbackCalls := 0
	handlerCalls := 0
	app := risego.New()
	app.Use(optMW("global", &trace))
	app.Routes(func(r *risego.Router) {
		r.Get("/exists", func(c *risego.Context) error {
			handlerCalls++
			return c.Success("exists", nil)
		})
		r.Fallback(func(c *risego.Context) error {
			fallbackCalls++
			return c.Success("fallback", map[string]any{"path": c.Request().URL.Path})
		}, risego.Use(optMW("fallback", &trace)))
	})
	rec := doServe(app, http.MethodGet, "/no-such-route")
	if rec.Code != 200 || fallbackCalls != 1 || !strings.Contains(rec.Body.String(), "fallback") {
		t.Fatalf("未匹配路径应进入 Fallback: %d calls=%d body=%s", rec.Code, fallbackCalls, rec.Body.String())
	}
	want := []string{"global:in", "fallback:in", "fallback:out", "global:out"}
	if len(trace) != len(want) {
		t.Fatalf("Fallback 中间件顺序不符: %v want=%v", trace, want)
	}
	for i := range want {
		if trace[i] != want[i] {
			t.Fatalf("Fallback 中间件顺序不符: %v want=%v", trace, want)
		}
	}
	// 405 不走 Fallback
	trace = nil
	rec = doServe(app, http.MethodPost, "/exists")
	if rec.Code != 405 || fallbackCalls != 1 || handlerCalls != 0 {
		t.Fatalf("405 不应走 Fallback: code=%d fallback=%d handler=%d", rec.Code, fallbackCalls, handlerCalls)
	}
	if !strings.Contains(rec.Header().Get("Allow"), "GET") {
		t.Fatalf("405 Allow 头缺失: %q", rec.Header().Get("Allow"))
	}
	// Fallback 未设置时保持 404
	app2 := risego.New()
	app2.Routes(func(r *risego.Router) {
		r.Get("/exists", func(c *risego.Context) error { return c.NoContent() })
	})
	if rec := doServe(app2, http.MethodGet, "/none"); rec.Code != 404 {
		t.Fatalf("未设置 Fallback 应保持 404: %d", rec.Code)
	}
	// 重复 Fallback / nil / 不支持的选项注册期 panic
	for name, fn := range map[string]func(){
		"nil fallback": func() {
			a := risego.New()
			a.Routes(func(r *risego.Router) { r.Fallback(nil) })
		},
		"duplicate fallback": func() {
			a := risego.New()
			a.Routes(func(r *risego.Router) {
				h := func(c *risego.Context) error { return nil }
				r.Fallback(h)
				r.Fallback(h)
			})
		},
		"fallback RouteName": func() {
			a := risego.New()
			a.Routes(func(r *risego.Router) {
				r.Fallback(func(c *risego.Context) error { return nil }, risego.RouteName("x"))
			})
		},
		"fallback Where": func() {
			a := risego.New()
			a.Routes(func(r *risego.Router) {
				r.Fallback(func(c *risego.Context) error { return nil }, risego.Where("id", `\d+`))
			})
		},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Fatalf("%s 应 panic", name)
				}
			}()
			fn()
		}()
	}
}

type resourceAll struct {
	hit *string
}

func (r resourceAll) Index(c *risego.Context) error { *r.hit = "index"; return c.Success("index", nil) }
func (r resourceAll) Create(c *risego.Context) error {
	*r.hit = "create"
	return c.Success("create", nil)
}
func (r resourceAll) Store(c *risego.Context) error { *r.hit = "store"; return c.Success("store", nil) }
func (r resourceAll) Show(c *risego.Context) error  { *r.hit = "show"; return c.Success("show", nil) }
func (r resourceAll) Edit(c *risego.Context) error  { *r.hit = "edit"; return c.Success("edit", nil) }
func (r resourceAll) Update(c *risego.Context) error {
	*r.hit = "update"
	return c.Success("update", nil)
}
func (r resourceAll) Patch(c *risego.Context) error { *r.hit = "patch"; return c.Success("patch", nil) }
func (r resourceAll) Destroy(c *risego.Context) error {
	*r.hit = "destroy"
	return c.Success("destroy", nil)
}

func TestResourceExtendedActionsAndOptions(t *testing.T) {
	var hit string
	var trace []string
	ctrl := resourceAll{hit: &hit}
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Resource("/items", ctrl, risego.Use(optMW("resource", &trace)), risego.Where("id", `\d+`))
	})
	cases := []struct {
		method, path string
		wantCode     *int
		wantHit      string
	}{
		{"GET", "/items", nil, "index"},
		{"GET", "/items/create", nil, "create"},
		{"POST", "/items", nil, "store"},
		{"GET", "/items/123", nil, "show"},
		{"GET", "/items/123/edit", nil, "edit"},
		{"PUT", "/items/123", nil, "update"},
		{"PATCH", "/items/123", nil, "patch"},
		{"DELETE", "/items/123", nil, "destroy"},
	}
	for _, tc := range cases {
		hit = ""
		trace = nil
		rec := doServe(app, tc.method, tc.path)
		if rec.Code != 200 {
			t.Fatalf("%s %s 应 200: %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
		if hit != tc.wantHit {
			t.Fatalf("%s %s 命中 %q，期望 %q（body=%s）", tc.method, tc.path, hit, tc.wantHit, rec.Body.String())
		}
		if len(trace) != 2 || trace[0] != "resource:in" || trace[1] != "resource:out" {
			t.Fatalf("%s %s 资源选项中间件未生效: %v", tc.method, tc.path, trace)
		}
	}
	// Where 仅作用于含 {id} 的 item 路由；collection/create 不受影响（上面已断言 200）。
	hit = ""
	trace = nil
	rec := doServe(app, http.MethodGet, "/items/abc")
	if rec.Code != 404 || hit != "" {
		t.Fatalf("Resource Where 应拒绝非法 id: code=%d hit=%q body=%s", rec.Code, hit, rec.Body.String())
	}
	if len(trace) != 2 {
		t.Fatalf("Resource Where 失败前中间件仍应执行: %v", trace)
	}
	// RouteList 包含 8 条路由及中间件数量
	entries := app.RouteList()
	seen := map[string]bool{}
	for _, e := range entries {
		seen[e.Method+" "+e.Pattern] = true
		if e.Pattern == "/items" && e.MiddlewareCount != 1 {
			t.Fatalf("RouteInfo.MiddlewareCount=%d，期望 1", e.MiddlewareCount)
		}
	}
	for _, want := range []string{
		"GET /items", "GET /items/create", "POST /items", "GET /items/{id}",
		"GET /items/{id}/edit", "PUT /items/{id}", "PATCH /items/{id}", "DELETE /items/{id}",
	} {
		if !seen[want] {
			t.Fatalf("Resource 8 动作缺少路由 %q: %+v", want, entries)
		}
	}
	// Resource 不支持 RouteName；非法 Where 正则注册期 panic
	for name, fn := range map[string]func(){
		"resource RouteName": func() {
			a := risego.New()
			a.Routes(func(r *risego.Router) {
				r.Resource("/x", resourceAll{hit: new(string)}, risego.RouteName("x"))
			})
		},
		"resource invalid where": func() {
			a := risego.New()
			a.Routes(func(r *risego.Router) {
				r.Resource("/x", resourceAll{hit: new(string)}, risego.Where("id", "["))
			})
		},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Fatalf("%s 应 panic", name)
				}
			}()
			fn()
		}()
	}
}

type resourceFive struct{ hit *string }

func (r resourceFive) Index(c *risego.Context) error   { *r.hit = "index"; return c.NoContent() }
func (r resourceFive) Store(c *risego.Context) error   { *r.hit = "store"; return c.NoContent() }
func (r resourceFive) Show(c *risego.Context) error    { *r.hit = "show"; return c.NoContent() }
func (r resourceFive) Update(c *risego.Context) error  { *r.hit = "update"; return c.NoContent() }
func (r resourceFive) Destroy(c *risego.Context) error { *r.hit = "destroy"; return c.NoContent() }

func TestResourcePatchFallbackAndPatchOnly(t *testing.T) {
	// 5 方法控制器无 Patch：PATCH 回落 Update
	hit := ""
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Resource("/items", resourceFive{hit: &hit})
	})
	doServe(app, http.MethodPatch, "/items/1")
	if hit != "update" {
		t.Fatalf("无 Patch 控制器 PATCH 应回落 Update，实际 %q", hit)
	}
	// 仅实现 Patch（无 Update）：只注册 PATCH 动作；PUT 落入 405
	hit = ""
	app2 := risego.New()
	app2.Routes(func(r *risego.Router) {
		r.Resource("/patch-only", patchOnly{hit: &hit})
	})
	rec := doServe(app2, http.MethodPatch, "/patch-only/1")
	if rec.Code != 204 || hit != "patch" {
		t.Fatalf("Patch 可选动作应生效: code=%d hit=%q", rec.Code, hit)
	}
	rec = doServe(app2, http.MethodPut, "/patch-only/1")
	if rec.Code != 405 {
		t.Fatalf("仅 Patch 控制器 PUT 应 405: %d", rec.Code)
	}
}

type patchOnly struct{ hit *string }

func (r patchOnly) Patch(c *risego.Context) error { *r.hit = "patch"; return c.NoContent() }

func TestRouteOptionSignatureCompatAndErrors(t *testing.T) {
	// 普通两参数调用保持源码兼容
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Get("/ok", func(c *risego.Context) error { return c.NoContent() })
		r.Group("/g", func(g *risego.Group) {
			g.Post("/p", func(c *risego.Context) error { return c.NoContent() })
		})
	})
	if rec := doServe(app, http.MethodGet, "/ok"); rec.Code != 204 {
		t.Fatalf("既有两参数调用应保持: %d", rec.Code)
	}
	// Where 错误应可识别为 not_found / 404
	app2 := risego.New()
	var hErr error
	app2.Use(func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			hErr = next(c)
			return hErr
		}
	})
	app2.Routes(func(r *risego.Router) {
		r.Get("/n/{id}", func(c *risego.Context) error { return c.NoContent() }, risego.Where("id", `\d+`))
	})
	rec := doServe(app2, http.MethodGet, "/n/x")
	if rec.Code != 404 {
		t.Fatalf("Where 失败应 404: %d", rec.Code)
	}
	var e *errs.Error
	if !errors.As(hErr, &e) || e.Code != "not_found" || e.Status != 404 {
		t.Fatalf("Where 失败错误应 not_found/404: %#v", hErr)
	}
}

// F-04: Where param must exist in normalized route pattern; typos panic at registration.
func TestWhereUnknownParamPanicsAtRegistration(t *testing.T) {
	noop := func(c *risego.Context) error { return c.NoContent() }
	cases := map[string]func(r *risego.Router){
		"get": func(r *risego.Router) {
			r.Get("/users/{id}", noop, risego.Where("idd", `\d+`))
		},
		"group": func(r *risego.Router) {
			r.Group("/api", func(g *risego.Group) {
				g.Get("/users/{id}", noop, risego.Where("idd", `\d+`))
			})
		},
		"wildcard": func(r *risego.Router) {
			r.Get("/files/{path...}", noop, risego.Where("paths", `.+`))
		},
		"resource": func(r *risego.Router) {
			r.Resource("/items", resourceAll{hit: new(string)}, risego.Where("idd", `\d+`))
		},
	}
	for name, register := range cases {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatalf("%s: unknown Where param should panic at registration", name)
				}
			}()
			app := risego.New()
			app.Routes(register)
		})
	}
}

func TestWhereNormalizedAndWildcardParamsWork(t *testing.T) {
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Get("/users/:id", func(c *risego.Context) error { return c.NoContent() }, risego.Where("id", `\d+`))
		r.Get("/files/{path...}", func(c *risego.Context) error { return c.NoContent() }, risego.Where("path", `[a-z/]+`))
	})
	if rec := doServe(app, http.MethodGet, "/users/42"); rec.Code != 204 {
		t.Fatalf("normalized :id Where should pass: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doServe(app, http.MethodGet, "/users/x"); rec.Code != 404 {
		t.Fatalf("normalized :id Where mismatch should 404: %d", rec.Code)
	}
	if rec := doServe(app, http.MethodGet, "/files/a/b"); rec.Code != 204 {
		t.Fatalf("wildcard Where should pass: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doServe(app, http.MethodGet, "/files/a/1"); rec.Code != 404 {
		t.Fatalf("wildcard Where mismatch should 404: %d", rec.Code)
	}
}
