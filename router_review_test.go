package risego_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2"
)

func writeStaticFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []struct{ name, body string }{
		{"index.html", "INDEX-HTML"},
		{"style.css", "CSS-BODY"},
		{"sub/deep.txt", "DEEP-FILE"},
	} {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(f.name)), []byte(f.body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func sendReq(h http.Handler, method, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

// 严格尾斜杠与多段通配的 405 判定；静态 /assets/ 索引与深层通配。
func TestRoutingStrictSlashAndWildcard405(t *testing.T) {
	dir := writeStaticFixture(t)
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Get("/a", func(c *risego.Context) error { return c.NoContent() })
		r.Static("/assets", dir)
	})
	h := app.Handler()
	cases := []struct {
		method, path string
		code         int
		allow        string
		body         string
	}{
		{"POST", "/a/", 404, "", `"code":"not_found"`},
		{"POST", "/a", 405, "GET", `"code":"method_not_allowed"`},
		{"GET", "/a/", 404, "", `"code":"not_found"`},
		{"POST", "/assets/style.css", 405, "GET", ""},
		{"POST", "/assets/a/b.css", 405, "GET", ""},
		{"GET", "/assets/", 200, "", "INDEX-HTML"},
		{"GET", "/assets", 200, "", "INDEX-HTML"},
		{"GET", "/assets/style.css", 200, "", "CSS-BODY"},
		{"GET", "/assets/sub/deep.txt", 200, "", "DEEP-FILE"},
		{"GET", "/assets/missing.css", 404, "", ""},
	}
	for _, tc := range cases {
		rec := sendReq(h, tc.method, tc.path)
		if rec.Code != tc.code {
			t.Fatalf("%s %s code=%d want %d body=%s", tc.method, tc.path, rec.Code, tc.code, rec.Body.String())
		}
		if tc.allow != "" && !strings.Contains(rec.Header().Get("Allow"), tc.allow) {
			t.Fatalf("%s %s Allow=%q want %q", tc.method, tc.path, rec.Header().Get("Allow"), tc.allow)
		}
		if tc.body != "" && !strings.Contains(rec.Body.String(), tc.body) {
			t.Fatalf("%s %s body=%q want %q", tc.method, tc.path, rec.Body.String(), tc.body)
		}
	}
}

// 尾斜杠重定向：安全站内路径、仅目标存在、GET 301 / 非 GET 308、拒绝反斜杠与协议相对。
func TestTrailingSlashRedirectSafety(t *testing.T) {
	app := risego.New(risego.WithTrailingSlashRedirect())
	app.Routes(func(r *risego.Router) {
		r.Get("/a", func(c *risego.Context) error { return c.NoContent() })
	})
	h := app.Handler()

	rec := sendReq(h, "GET", "/a/?x=1")
	if rec.Code != 301 || rec.Header().Get("Location") != "/a?x=1" {
		t.Fatalf("GET /a/ 应 301 /a?x=1: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	rec = sendReq(h, "POST", "/a/")
	if rec.Code != 308 || rec.Header().Get("Location") != "/a" {
		t.Fatalf("POST /a/ 应 308 /a: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	for _, unsafeTarget := range []string{"/no-such/", "/%5Cevil.com/", "/%2F%2Fevil.com/"} {
		rec = sendReq(h, "GET", unsafeTarget)
		if rec.Code != 404 || rec.Header().Get("Location") != "" {
			t.Fatalf("不安全或不存在目标 %s 应 404 且无 Location: %d %q", unsafeTarget, rec.Code, rec.Header().Get("Location"))
		}
	}
}

// 分组前缀规范化、嵌套分组继承父中间件（父→子→路由）、Group Head/Options/Static。
func TestGroupNestingPrefixAndMethods(t *testing.T) {
	dir := writeStaticFixture(t)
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
	app.Routes(func(r *risego.Router) {
		r.Group("/api/", func(g *risego.Group) {
			g.Use(mw("parent"))
			g.Get("/users", func(c *risego.Context) error { return c.Success("users", nil) })
			g.Head("/ping", func(c *risego.Context) error { return c.NoContent() })
			g.Options("/opt", func(c *risego.Context) error { return c.NoContent() })
			g.Static("/public", dir)
			g.Group("/v1", func(sub *risego.Group) {
				sub.Use(mw("child"))
				sub.Get("/items", func(c *risego.Context) error { return c.Success("items", nil) })
			}, risego.Name("api-v1"))
		})
	})
	h := app.Handler()
	rec := sendReq(h, "GET", "/api/v1/items")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "items") {
		t.Fatalf("嵌套分组路径应命中 /api/v1/items: %d %s", rec.Code, rec.Body.String())
	}
	wantOrder := "parent:in,child:in,child:out,parent:out"
	if got := strings.Join(order, ","); got != wantOrder {
		t.Fatalf("中间件顺序=%s want %s", got, wantOrder)
	}
	// ServeMux 对含双斜杠的路径本身会先做 clean-path 重定向（307/301 到去重路径）
	if rec := sendReq(h, "GET", "/api//v1/items"); (rec.Code != 307 && rec.Code != 301) || rec.Header().Get("Location") != "/api/v1/items" {
		t.Fatalf("双斜杠路径应由 ServeMux clean-path 重定向到 /api/v1/items: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := sendReq(h, "HEAD", "/api/ping"); rec.Code != 204 {
		t.Fatalf("Group.Head 应命中 204: %d", rec.Code)
	}
	if rec := sendReq(h, "OPTIONS", "/api/opt"); rec.Code != 204 {
		t.Fatalf("Group.Options 应命中 204: %d", rec.Code)
	}
	if rec := sendReq(h, "GET", "/api/public/style.css"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "CSS-BODY") {
		t.Fatalf("Group.Static 应挂载 /api/public 且带中间件: %d %s", rec.Code, rec.Body.String())
	}
	if rec := sendReq(h, "GET", "/api/public/"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "INDEX-HTML") {
		t.Fatalf("Group.Static 目录索引: %d %s", rec.Code, rec.Body.String())
	}
	// RouteList 含嵌套路由与分组名，排序稳定
	entries := app.RouteList()
	found := false
	for _, e := range entries {
		if e.Method == "GET" && e.Pattern == "/api/v1/items" && e.Name == "api-v1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("RouteList 缺少嵌套分组/名称: %+v", entries)
	}
	// 非法注册期参数应清晰 panic
	for name, fn := range map[string]func(){
		"group prefix no slash": func() {
			appNew := risego.New()
			appNew.Routes(func(r *risego.Router) { r.Group("api", func(*risego.Group) {}) })
		},
		"group prefix //": func() {
			appNew := risego.New()
			appNew.Routes(func(r *risego.Router) { r.Group("/a//b", func(*risego.Group) {}) })
		},
		"child path no slash": func() {
			appNew := risego.New()
			appNew.Routes(func(r *risego.Router) {
				r.Group("/api", func(g *risego.Group) { g.Get("users", func(*risego.Context) error { return nil }) })
			})
		},
		"static root prefix": func() { appNew := risego.New(); appNew.Routes(func(r *risego.Router) { r.Static("/", dir) }) },
	} {
		expectPanic(t, name, fn)
	}
}

func expectPanic(t *testing.T, name string, fn func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Fatalf("%s 应 panic", name)
		}
	}()
	fn()
}

// 构建后禁止任何路由/中间件/静态/命名注册（只在 App.Routes 阶段允许）。
func TestRouterRejectsRegistrationAfterBuild(t *testing.T) {
	dir := writeStaticFixture(t)
	app := risego.New()
	var r *risego.Router
	var g *risego.Group
	app.Routes(func(rr *risego.Router) {
		r = rr
		rr.Group("/api", func(gg *risego.Group) {
			g = gg
			gg.Get("/ok", func(c *risego.Context) error { return c.NoContent() })
		})
	})
	_ = app.Handler()
	expectPanic(t, "r.Get after build", func() { r.Get("/late", func(*risego.Context) error { return nil }) })
	expectPanic(t, "r.Named after build", func() { r.Named("late").Get("/late", func(*risego.Context) error { return nil }) })
	expectPanic(t, "r.Group after build", func() { r.Group("/late", func(*risego.Group) {}) })
	expectPanic(t, "g.Use after build", func() { g.Use(func(h risego.Handler) risego.Handler { return h }) })
	expectPanic(t, "r.Static after build", func() { r.Static("/late-static", dir) })
	// 只读接口仍可用
	if got := app.RouteList(); len(got) == 0 {
		t.Fatal("构建后 RouteList 仍应可读")
	}
}

// 命名路由支持 {name...} 多段通配反向生成与非法值拒绝。
func TestNamedRouteWildcardURL(t *testing.T) {
	app := risego.New()
	var rt *risego.Router
	app.Routes(func(r *risego.Router) {
		rt = r
		r.Named("files").Get("/files/{path...}", func(c *risego.Context) error { return c.NoContent() })
		r.Named("user").Get("/u/{id}", func(c *risego.Context) error { return c.NoContent() })
	})
	_ = app.Handler()
	if got, err := rt.URL("files", map[string]string{"path": "a/b c.txt"}); err != nil || got != "/files/a/b%20c.txt" {
		t.Fatalf("通配 URL 生成不符: %q err=%v", got, err)
	}
	if got, err := rt.URL("files", map[string]string{"path": ""}); err != nil || got != "/files/" {
		t.Fatalf("空通配值: %q err=%v", got, err)
	}
	for _, bad := range []map[string]string{{}, {"path": "../x"}, {"path": "a//b"}, {"path": "/a"}, {"path": "a/"}} {
		if _, err := rt.URL("files", bad); err == nil {
			t.Fatalf("非法通配/缺失参数应报错: %v", bad)
		}
	}
	if got, err := rt.URL("user", map[string]string{"id": "a b"}); err != nil || got != "/u/a%20b" {
		t.Fatalf("普通命名参数不符: %q err=%v", got, err)
	}
}

// ParamInt64 兼容语义：缺失/非数字返回 0（与合法 0 不同仅能通过 Param 区分）。
func TestParamInt64AmbiguousZero(t *testing.T) {
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Get("/n/{id}", func(c *risego.Context) error {
			return c.Success("ok", map[string]any{
				"raw": c.Param("id"), "n": c.ParamInt64("id"),
			})
		})
	})
	h := app.Handler()
	for _, p := range []string{"/n/0", "/n/abc", "/n/"} {
		rec := sendReq(h, "GET", p)
		var env struct {
			Data map[string]any `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("%s 响应解析失败: %v", p, err)
		}
		if p != "/n/" && env.Data["n"] != float64(0) {
			t.Fatalf("%s ParamInt64 应为 0: %v", p, env.Data)
		}
	}
}
