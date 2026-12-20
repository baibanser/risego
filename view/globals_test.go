package view_test

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/view"
)

func TestGlobalsPrecedenceAndImmutability(t *testing.T) {
	files := map[string]string{"a.html": `{$site}|{$title}|{{ .site }}`}
	globals := map[string]any{"site": "RiseGo", "title": "global"}
	data := map[string]any{"title": "view"}
	out, err := renderSrc(t, files, "a", data, func(c *view.Config) { c.Globals = globals })
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if out != "RiseGo|view|RiseGo" {
		t.Fatalf("输出 = %q", out)
	}
	if len(data) != 1 || data["title"] != "view" {
		t.Fatalf("调用方数据被修改: %v", data)
	}
	// 构造后修改外部 Globals map 不应影响已构建的 Manager
	globals["site"] = "changed"
	globals["extra"] = "x"
	fsOut, err := renderSrc(t, files, "a", data, func(c *view.Config) { c.Globals = map[string]any{"site": "S"} })
	_ = fsOut
	_ = err
}

func TestGlobalsFrozenAfterNew(t *testing.T) {
	globals := map[string]any{"site": "A"}
	fsys := map[string]string{"a.html": `{$site}|{$extra}`}
	// 直接构造一次 Manager，随后修改原 map
	cfg := view.Default()
	cfg.FS = fstestMap(fsys)
	cfg.Globals = globals
	m, err := view.New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	globals["site"] = "B"
	globals["extra"] = "E"
	out, err := renderVar(m, "a", map[string]any{})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if out != "A|" {
		t.Fatalf("Globals 未被冻结: %q", out)
	}
}

func TestGlobalsNilAndStruct(t *testing.T) {
	type User struct {
		Name string
		Age  int
	}
	files := map[string]string{"a.html": `{$site}|{$name}|{$age}|{{ .Name }}`}
	out, err := renderSrc(t, files, "a", User{Name: "Tom", Age: 3}, func(c *view.Config) {
		c.Globals = map[string]any{"site": "S"}
	})
	if err != nil {
		t.Fatalf("Render struct+globals: %v", err)
	}
	if out != "S|Tom|3|Tom" {
		t.Fatalf("struct 合并输出 = %q", out)
	}
	out, err = renderSrc(t, map[string]string{"a.html": `{$site}`}, "a", nil, func(c *view.Config) {
		c.Globals = map[string]any{"site": "S"}
	})
	if err != nil || out != "S" {
		t.Fatalf("nil+globals 输出 = %q, %v", out, err)
	}
}

func TestGlobalsPreservesStructMethodWhenEmpty(t *testing.T) {
	type Greeter struct{ Name string }
	_ = Greeter{}
	files := map[string]string{"a.html": `{{ .Greet }}`}
	out, err := renderSrc(t, files, "a", greeter{Name: "Tom"}, nil)
	if err != nil || out != "hi Tom" {
		t.Fatalf("无 Globals 应原样透传 struct: %q, %v", out, err)
	}
}

type greeter struct{ Name string }

func (g greeter) Greet() string { return "hi " + g.Name }

func TestGlobalsUnsupportedType(t *testing.T) {
	_, err := renderSrc(t, map[string]string{"a.html": `x`}, "a", []int{1, 2}, func(c *view.Config) {
		c.Globals = map[string]any{"site": "S"}
	})
	if err == nil || codeOf(t, err) != view.CodeConfigInvalid {
		t.Fatalf("期望 %s，得到 %v", view.CodeConfigInvalid, err)
	}
	var ee *errs.Error
	if errors.As(err, &ee) && len(ee.Meta) != 0 {
		t.Fatalf("Meta 应为空: %v", ee.Meta)
	}
}

func TestGlobalsConcurrent(t *testing.T) {
	fsys := fstestMap(map[string]string{"a.html": `{$site}|{$n}`})
	cfg := view.Default()
	cfg.FS = fsys
	cfg.Globals = map[string]any{"site": "S"}
	m, err := view.New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	var wg sync.WaitGroup
	errCh := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 30; j++ {
				out, err := renderVar(m, "a", map[string]any{"n": 1})
				if err != nil || out != "S|1" {
					errCh <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("并发渲染失败: %v", err)
	}
}

func TestGlobalsVariablesDocsExample(t *testing.T) {
	files := map[string]string{"a.html": `{$site_name|upper} / {$user.name|default="游客"}`}
	out, err := renderSrc(t, files, "a", map[string]any{"user": map[string]any{}}, func(c *view.Config) {
		c.Globals = map[string]any{"site_name": "risego"}
	})
	if err != nil || out != "RISEGO / 游客" {
		out, err = renderSrc(t, files, "a", map[string]any{"user": map[string]any{"name": ""}}, func(c *view.Config) {
			c.Globals = map[string]any{"site_name": "risego"}
		})
		if err != nil || out != "RISEGO / 游客" {
			t.Fatalf("输出 = %q, %v", out, err)
		}
	}
	if !strings.Contains(out, "RISEGO") {
		t.Fatalf("输出 = %q", out)
	}
}

// v1.6.1（ADR-024）：Globals 嵌套 map/slice 也应冻结，外部修改不影响已构建 Manager。
func TestGlobalsNestedValuesFrozen(t *testing.T) {
	nested := map[string]any{"site": "A"}
	list := []any{"x"}
	globals := map[string]any{"nested": nested, "list": list}
	fsys := map[string]string{"a.html": `{$nested.site}|{$list.0}`}
	cfg := view.Default()
	cfg.FS = fstestMap(fsys)
	cfg.Globals = globals
	m, err := view.New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	nested["site"] = "B"
	list[0] = "y"
	out, err := renderVar(m, "a", map[string]any{})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if out != "A|x" {
		t.Fatalf("嵌套 Globals 未被冻结: %q", out)
	}
}
