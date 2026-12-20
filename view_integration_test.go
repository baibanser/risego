package risego_test

import (
	"fmt"
	"html/template"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/view"
)

func writeViewFile(t *testing.T, root, name, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustPanic(t *testing.T, want string, fn func()) {
	t.Helper()
	defer func() {
		r := recover()
		if r == nil {
			t.Fatalf("期望 panic 包含 %q，实际未 panic", want)
		}
		if !strings.Contains(fmt.Sprint(r), want) {
			t.Fatalf("panic = %v，期望包含 %q", r, want)
		}
	}()
	fn()
}

func viewApp(t *testing.T, cfg view.Config) *risego.App {
	t.Helper()
	app := risego.New(risego.WithViewConfig(cfg))
	app.Routes(func(r *risego.Router) {
		r.Get("/", func(c *risego.Context) error {
			return c.View("index/index", map[string]any{"Title": "RiseGo"})
		})
		r.Get("/legacy", func(c *risego.Context) error {
			return c.View("home.html", nil)
		})
		r.Get("/suffixed", func(c *risego.Context) error {
			return c.View("index/index.html", map[string]any{"Title": "X"})
		})
		r.Get("/xss", func(c *risego.Context) error {
			return c.View("xss", "<script>alert(1)</script>")
		})
		r.Get("/missing", func(c *risego.Context) error {
			return c.View("nope/nope", nil)
		})
	})
	return app
}

func TestViewConfigLoadsSubdirectories(t *testing.T) {
	dir := t.TempDir()
	writeViewFile(t, dir, "index/index.html", "<h1>{{ .Title }}</h1>")
	writeViewFile(t, dir, "home.html", "legacy")
	app := viewApp(t, view.Config{Directory: dir})

	cases := []struct{ path, want string }{
		{"/", "<h1>RiseGo</h1>"},
		{"/legacy", "legacy"},
		{"/suffixed", "<h1>X</h1>"},
	}
	for _, tc := range cases {
		res := run(t, app, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if res.StatusCode != http.StatusOK {
			t.Fatalf("%s 状态码 = %d", tc.path, res.StatusCode)
		}
		if body := readAll(t, res); body != tc.want {
			t.Fatalf("%s body = %q，期望 %q", tc.path, body, tc.want)
		}
	}
}

func TestViewConfigEscapesUserData(t *testing.T) {
	dir := t.TempDir()
	writeViewFile(t, dir, "xss.html", "<div>{{ . }}</div>")
	app := viewApp(t, view.Config{Directory: dir})

	body := readAll(t, run(t, app, httptest.NewRequest(http.MethodGet, "/xss", nil)))
	if strings.Contains(body, "<script>") {
		t.Fatalf("用户数据未转义: %q", body)
	}
	if !strings.Contains(body, "&lt;script&gt;") {
		t.Fatalf("缺少转义后文本: %q", body)
	}
}

func TestViewNotConfigured(t *testing.T) {
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Get("/", func(c *risego.Context) error { return c.View("x", nil) })
	})
	body := readAll(t, run(t, app, httptest.NewRequest(http.MethodGet, "/", nil)))
	if !strings.Contains(body, view.CodeConfigInvalid) {
		t.Fatalf("未配置模板应返回 %s，body = %q", view.CodeConfigInvalid, body)
	}
}

func TestViewMissingTemplate(t *testing.T) {
	dir := t.TempDir()
	writeViewFile(t, dir, "index/index.html", "x")
	app := viewApp(t, view.Config{Directory: dir})
	body := readAll(t, run(t, app, httptest.NewRequest(http.MethodGet, "/missing", nil)))
	if !strings.Contains(body, view.CodeNotFound) {
		t.Fatalf("缺失模板应返回 %s，body = %q", view.CodeNotFound, body)
	}
}

func TestViewFuncsOrderIndependent(t *testing.T) {
	dir := t.TempDir()
	writeViewFile(t, dir, "index/index.html", `{{ shout .Title }}`)
	app := risego.New(
		risego.WithViewFuncs(template.FuncMap{"shout": strings.ToUpper}),
		risego.WithViewConfig(view.Config{Directory: dir}),
	)
	app.Routes(func(r *risego.Router) {
		r.Get("/", func(c *risego.Context) error {
			return c.View("index/index", map[string]any{"Title": "hi"})
		})
	})
	if body := readAll(t, run(t, app, httptest.NewRequest(http.MethodGet, "/", nil))); body != "HI" {
		t.Fatalf("body = %q，期望 HI", body)
	}
}

func TestViewConfigPanics(t *testing.T) {
	dir := t.TempDir()
	writeViewFile(t, dir, "index/index.html", "x")

	t.Run("与 WithTemplates 互斥", func(t *testing.T) {
		tpl := template.Must(template.New("x").Parse("x"))
		mustPanic(t, "不能同时使用", func() {
			risego.New(risego.WithTemplates(tpl), risego.WithViewConfig(view.Config{Directory: dir}))
		})
	})

	t.Run("注册名冲突", func(t *testing.T) {
		conflict := t.TempDir()
		writeViewFile(t, conflict, "x.html", "a")
		writeViewFile(t, conflict, "x.html.html", "b")
		mustPanic(t, view.CodeAmbiguousName, func() {
			risego.New(risego.WithViewConfig(view.Config{Directory: conflict}))
		})
	})

	t.Run("函数重名", func(t *testing.T) {
		mustPanic(t, "模板函数重复注册", func() {
			risego.New(
				risego.WithViewConfig(view.Config{
					Directory: dir,
					Funcs:     map[string]any{"up": strings.ToUpper},
				}),
				risego.WithViewFuncs(template.FuncMap{"up": strings.ToUpper}),
			)
		})
	})

	t.Run("函数名非法", func(t *testing.T) {
		mustPanic(t, view.CodeFuncInvalid, func() {
			risego.New(risego.WithViewConfig(view.Config{Directory: dir}),
				risego.WithViewFuncs(template.FuncMap{"bad name": strings.TrimSpace}))
		})
	})

	t.Run("语法错误带文件定位", func(t *testing.T) {
		broken := t.TempDir()
		writeViewFile(t, broken, "bad.html", "{{ .x ")
		mustPanic(t, "bad.html", func() {
			risego.New(risego.WithViewConfig(view.Config{Directory: broken}))
		})
	})
}
