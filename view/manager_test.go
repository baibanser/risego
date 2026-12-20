package view_test

import (
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/view"
)

func codeOf(t *testing.T, err error) string {
	t.Helper()
	var e *errs.Error
	if !errors.As(err, &e) {
		t.Fatalf("期望 *errs.Error，得到 %T: %v", err, err)
	}
	return e.Code
}

func newManager(t *testing.T, files map[string]string, tune func(*view.Config)) *view.Manager {
	t.Helper()
	fsys := fstest.MapFS{}
	for name, body := range files {
		fsys[name] = &fstest.MapFile{Data: []byte(body)}
	}
	cfg := view.Default()
	cfg.FS = fsys
	if tune != nil {
		tune(&cfg)
	}
	m, err := view.New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return m
}

func render(m *view.Manager, name string, data any) (string, error) {
	var sb strings.Builder
	err := m.Render(&sb, name, data)
	return sb.String(), err
}

func TestRenderAutoEscapes(t *testing.T) {
	m := newManager(t, map[string]string{
		"index/index.html": "<p>{{ .Name }}</p>",
	}, nil)
	out, err := render(m, "index/index", map[string]any{"Name": "<script>alert(1)</script>"})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if strings.Contains(out, "<script>") {
		t.Fatalf("输出未被转义: %q", out)
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Fatalf("缺少转义后的文本: %q", out)
	}
}

func TestRenderDualNames(t *testing.T) {
	m := newManager(t, map[string]string{"index/index.html": "hi {{ .X }}"}, nil)
	for _, name := range []string{"index/index", "index/index.html"} {
		out, err := render(m, name, map[string]any{"X": 1})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if out != "hi 1" {
			t.Fatalf("%s 输出 %q", name, out)
		}
	}
}

func TestRenderStructData(t *testing.T) {
	type article struct{ Title string }
	m := newManager(t, map[string]string{"a.html": "{{ .Title }}"}, nil)
	out, err := render(m, "a", article{Title: "hello"})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if out != "hello" {
		t.Fatalf("struct data 未透传: %q", out)
	}
}

func TestRenderUsesFuncs(t *testing.T) {
	m := newManager(t, map[string]string{"a.html": `{{ upper . }}`}, func(c *view.Config) {
		c.Funcs = map[string]any{"upper": strings.ToUpper}
	})
	out, err := render(m, "a", "ok")
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if out != "OK" {
		t.Fatalf("函数未生效: %q", out)
	}
}

func TestRenderNotFound(t *testing.T) {
	m := newManager(t, map[string]string{"a.html": "x"}, nil)
	for _, name := range []string{"missing", "../etc/passwd", "/abs", ""} {
		_, err := render(m, name, nil)
		if code := codeOf(t, err); code != view.CodeNotFound {
			t.Fatalf("%q 期望 %s，得到 %s", name, view.CodeNotFound, code)
		}
	}
}

func TestMissingKeyPolicies(t *testing.T) {
	tpl := map[string]string{"a.html": "{{ .missing }}"}

	m := newManager(t, tpl, func(c *view.Config) { c.MissingKey = view.MissingKeyEmpty })
	out, err := render(m, "a", map[string]any{})
	if err != nil {
		t.Fatalf("MissingKeyEmpty 不应报错: %v", err)
	}
	// html/template 在 missingkey=zero 下把缺失键渲染为空串（text/template 才会输出
	// "<no value>"）。多层路径（.user.name 且 user 缺失）仍会执行报错，由语法层
	// 的 __rgDig 补齐（设计文档 §6.5）。
	if out != "" {
		t.Fatalf("缺失键应输出空串，得到 %q", out)
	}

	m = newManager(t, tpl, func(c *view.Config) { c.MissingKey = view.MissingKeyError })
	if _, err := render(m, "a", map[string]any{}); err == nil {
		t.Fatal("MissingKeyError 应返回渲染错误")
	} else if code := codeOf(t, err); code != view.CodeRenderFailed {
		t.Fatalf("期望 %s，得到 %s", view.CodeRenderFailed, code)
	}
}

func TestConfigValidation(t *testing.T) {
	cases := []struct {
		name string
		tune func(*view.Config)
		code string
	}{
		{"后缀缺点", func(c *view.Config) { c.Suffix = "html" }, view.CodeConfigInvalid},
		{"后缀含分隔符", func(c *view.Config) { c.Suffix = ".h/tml" }, view.CodeConfigInvalid},
		{"MissingKey 越界", func(c *view.Config) { c.MissingKey = 99 }, view.CodeConfigInvalid},
		{"函数名非法", func(c *view.Config) { c.Funcs = map[string]any{"bad name": strings.TrimSpace} }, view.CodeFuncInvalid},
		{"保留前缀", func(c *view.Config) { c.Funcs = map[string]any{"__rgValue": strings.TrimSpace} }, view.CodeFuncInvalid},
		{"函数值非函数", func(c *view.Config) { c.Funcs = map[string]any{"x": 1} }, view.CodeFuncInvalid},
		{"函数签名非法", func(c *view.Config) { c.Funcs = map[string]any{"x": func() {}} }, view.CodeFuncInvalid},
	}
	for _, tc := range cases {
		cfg := view.Default()
		cfg.FS = fstest.MapFS{"a.html": {Data: []byte("x")}}
		tc.tune(&cfg)
		_, err := view.New(cfg)
		if err == nil {
			t.Fatalf("%s: 期望错误", tc.name)
		}
		if code := codeOf(t, err); code != tc.code {
			t.Fatalf("%s: 期望 %s，得到 %s", tc.name, tc.code, code)
		}
	}
}

func TestParseErrorCarriesPosition(t *testing.T) {
	cfg := view.Default()
	cfg.FS = fstest.MapFS{"bad.html": {Data: []byte("{{ .x ")}}
	_, err := view.New(cfg)
	if code := codeOf(t, err); code != view.CodeParseFailed {
		t.Fatalf("期望 %s，得到 %s", view.CodeParseFailed, code)
	}
	cause := errors.Unwrap(err)
	if cause == nil || !strings.Contains(cause.Error(), "bad.html") {
		t.Fatalf("cause 应包含文件定位信息，得到 %v", cause)
	}
}

func TestAmbiguousNameThroughNew(t *testing.T) {
	cfg := view.Default()
	cfg.FS = fstest.MapFS{
		"x.html":      {Data: []byte("a")},
		"x.html.html": {Data: []byte("b")},
	}
	_, err := view.New(cfg)
	if code := codeOf(t, err); code != view.CodeAmbiguousName {
		t.Fatalf("期望 %s，得到 %s", view.CodeAmbiguousName, code)
	}
}

func TestMissingDirectory(t *testing.T) {
	cfg := view.Default()
	cfg.Directory = t.TempDir() + "/nope"
	_, err := view.New(cfg)
	if code := codeOf(t, err); code != view.CodeConfigInvalid {
		t.Fatalf("期望 %s，得到 %s", view.CodeConfigInvalid, code)
	}
}
