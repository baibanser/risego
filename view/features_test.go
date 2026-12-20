package view_test

import (
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/view"
)

func TestSyntaxLiteralPassthroughAndCSS(t *testing.T) {
	files := map[string]string{
		"a.html": `<style>.a{color:red}</style><script>var o = {a:1};</script>` +
			`{literal}{$x}{/literal}{{ .X }}<p>{$x}</p>`,
	}
	out := mustRender(t, files, "a", map[string]any{"x": "hi", "X": "go"})
	want := `<style>.a{color:red}</style><script>var o = {a:1};</script>` +
		`{$x}go<p>hi</p>`
	if out != want {
		t.Fatalf("输出 = %q，期望 %q", out, want)
	}
}

func TestSyntaxMissingKeyStrict(t *testing.T) {
	files := map[string]string{"a.html": `<p>{$missing}</p><p>{$user.name}</p>`}
	_, err := renderSrc(t, files, "a", map[string]any{}, func(c *view.Config) {
		c.MissingKey = view.MissingKeyError
	})
	if err == nil {
		t.Fatal("MissingKeyError 应返回错误")
	}
	if code := codeOf(t, err); code != view.CodeMissingKey {
		t.Fatalf("期望 %s，得到 %s (%v)", view.CodeMissingKey, code, err)
	}

	// 默认宽松模式：多层路径中间层 nil 输出空串而不是报错
	out := mustRender(t, files, "a", map[string]any{})
	if out != `<p></p><p></p>` {
		t.Fatalf("宽松模式输出 = %q", out)
	}
}

func TestSyntaxStructDataAndFieldError(t *testing.T) {
	type Profile struct{ Nickname string }
	type User struct {
		ID       int64
		UserName string
		Profile  Profile
	}
	files := map[string]string{
		"a.html": `{$user.id}|{$user.username}|{$user.profile.nickname}`,
	}
	out := mustRender(t, files, "a", map[string]any{
		"user": User{ID: 7, UserName: "tom", Profile: Profile{Nickname: "T"}},
	})
	if out != `7|tom|T` {
		t.Fatalf("输出 = %q", out)
	}

	files = map[string]string{"a.html": `{$user.missingField}`}
	_, err := renderSrc(t, files, "a", map[string]any{"user": User{}}, nil)
	if err == nil || codeOf(t, err) != view.CodeRenderFailed {
		t.Fatalf("struct 缺字段应报 %s，得到 %v", view.CodeRenderFailed, err)
	}
}

func TestSyntaxConditionsMatrix(t *testing.T) {
	files := map[string]string{
		"a.html": `{if condition="$n > 0 && $s != ''"}pos{else /}nonpos{/if}|` +
			`{if condition="!$flag"}off{else /}on{/if}|` +
			`{if condition="$v == nil"}nil{else /}notnil{/if}|` +
			`{if condition="$name == 'tom'"}eq{else /}ne{/if}|` +
			`{if condition="($a > 1 || $b > 5) && $a < 10"}ok{else /}no{/if}|` +
			`{present name="items"}has{/present}{notpresent name="none"}none{/notpresent}|` +
			`{empty name="zero"}empty{/empty}{notempty name="name"}notempty{/notempty}`,
	}
	data := map[string]any{
		"n": 2, "s": "x", "flag": false, "v": nil, "name": "tom",
		"a": 3, "b": 1, "items": []int{1}, "zero": "", "none": nil,
	}
	out := mustRender(t, files, "a", data)
	want := `pos|off|nil|eq|ok|hasnone|emptynotempty`
	if out != want {
		t.Fatalf("输出 = %q，期望 %q", out, want)
	}
}

func TestSyntaxExprTypeError(t *testing.T) {
	files := map[string]string{
		"a.html": `{if condition="$s > 0"}x{/if}`,
	}
	_, err := renderSrc(t, files, "a", map[string]any{"s": "abc"}, nil)
	if err == nil || codeOf(t, err) != view.CodeExprType {
		t.Fatalf("期望 %s，得到 %v", view.CodeExprType, err)
	}
}

func TestSyntaxFunctionCallInCondition(t *testing.T) {
	files := map[string]string{
		"a.html": `{if condition="hasPrefix($user.role, 'admin')"}admin{else /}user{/if}`,
	}
	fn := func(c *view.Config) {
		c.Funcs = map[string]any{"hasPrefix": strings.HasPrefix}
	}
	out, err := renderSrc(t, files, "a", map[string]any{
		"user": map[string]any{"role": "admin-x"},
	}, fn)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if out != "admin" {
		t.Fatalf("输出 = %q", out)
	}

	_, err = renderSrc(t, files, "a", map[string]any{}, nil)
	if err == nil || codeOf(t, err) != view.CodeParseFailed {
		t.Fatalf("未注册函数应报 %s，得到 %v", view.CodeParseFailed, err)
	}
}

func TestSyntaxLoops(t *testing.T) {
	files := map[string]string{
		"a.html": `{volist name="items" id="v" key="k"}{$k}:{$v};{/volist}` +
			`|{volist name="m" id="v" key="k"}{$k}={$v};{/volist}` +
			`|{foreach name="items" item="it"}[{$it}]{/foreach}` +
			`|{volist name="none" id="x"}bad{/volist}` +
			`|{volist name="nested" id="row"}{volist name="row.items" id="cell"}{$cell}{/volist};{/volist}`,
	}
	data := map[string]any{
		"items": []string{"a", "b"},
		"m":     map[string]int{"b": 2, "a": 1},
		"none":  nil,
		"nested": []map[string]any{
			{"items": []string{"x", "y"}},
		},
	}
	out := mustRender(t, files, "a", data)
	want := `1:a;2:b;|a=1;b=2;|[a][b]||xy;`
	if out != want {
		t.Fatalf("输出 = %q，期望 %q", out, want)
	}
}

func TestSyntaxIncludeErrorsAndChain(t *testing.T) {
	t.Run("missing", func(t *testing.T) {
		files := map[string]string{"a.html": `{include file="nope" /}`}
		_, err := renderSrc(t, files, "a", nil, nil)
		if err == nil || codeOf(t, err) != view.CodeNotFound {
			t.Fatalf("期望 %s，得到 %v", view.CodeNotFound, err)
		}
	})
	t.Run("cycle", func(t *testing.T) {
		files := map[string]string{
			"a.html": `{include file="b" /}`,
			"b.html": `{include file="a" /}`,
		}
		_, err := renderSrc(t, files, "a", nil, nil)
		if err == nil || codeOf(t, err) != view.CodeCycle {
			t.Fatalf("期望 %s，得到 %v", view.CodeCycle, err)
		}
	})
	t.Run("depth", func(t *testing.T) {
		files := map[string]string{
			"a.html": `{include file="b" /}`,
			"b.html": `{include file="c" /}`,
			"c.html": `x`,
		}
		_, err := renderSrc(t, files, "a", nil, func(c *view.Config) {
			c.MaxIncludeDepth = 1
		})
		if err == nil || codeOf(t, err) != view.CodeDepthExceeded {
			t.Fatalf("期望 %s，得到 %v", view.CodeDepthExceeded, err)
		}
	})
	t.Run("error chain and location", func(t *testing.T) {
		files := map[string]string{
			"a.html":  "line1\n{include file=\"b\" /}\n",
			"b.html":  "b1\n{$x|unknown}\n",
			"b2.html": "ok",
		}
		_, err := renderSrc(t, files, "a", nil, nil)
		if err == nil {
			t.Fatal("期望错误")
		}
		cause := errors.Unwrap(err)
		if cause == nil {
			t.Fatal("缺少 cause")
		}
		msg := cause.Error()
		if !strings.Contains(msg, "b.html") || !strings.Contains(msg, "Line:   2") {
			t.Fatalf("定位信息不正确: %s", msg)
		}
		if !strings.Contains(msg, "Included from:") || !strings.Contains(msg, "a.html") {
			t.Fatalf("缺少 include 调用链: %s", msg)
		}
		var ee *errs.Error
		if errors.As(err, &ee) && len(ee.Meta) != 0 {
			t.Fatalf("定位信息不得进入 Meta: %v", ee.Meta)
		}
	})
	t.Run("include fragment with layout rejected", func(t *testing.T) {
		files := map[string]string{
			"a.html":    `{include file="frag" /}`,
			"frag.html": `{layout name="base" /}x`,
			"base.html": `{__CONTENT__}`,
		}
		_, err := renderSrc(t, files, "a", nil, nil)
		if err == nil || codeOf(t, err) != view.CodeParseFailed {
			t.Fatalf("期望 %s，得到 %v", view.CodeParseFailed, err)
		}
	})
}

func TestSyntaxLayoutNestedAndExtend(t *testing.T) {
	files := map[string]string{
		"base.html":      `<div class="base">{__CONTENT__}</div>`,
		"l1.html":        `{layout name="base" /}<section>{__CONTENT__}</section>`,
		"page.html":      `{layout name="l1" /}<p>hello</p>`,
		"pageoff.html":   `{layout name="" /}<p>raw</p>`,
		"a/base.html":    `<head><title>{block name="title"}Default{/block}</title></head><body>{block name="main"}<p>base</p>{block name="inner"}in{/block}{/block}</body>`,
		"b/mid.html":     `{extend name="a/base" /}{block name="title"}Mid{/block}`,
		"c/leaf.html":    `{extend name="b/mid" /}{block name="main"}<p>leaf</p>{/block}`,
		"b/default.html": `{extend name="a/base" /}{block name="title"}B{/block}{block name="main"}<p>B</p>{/block}`,
	}
	if out := mustRender(t, files, "page", nil); out != `<div class="base"><section><p>hello</p></section></div>` {
		t.Fatalf("嵌套 layout 输出 = %q", out)
	}
	if out := mustRender(t, files, "pageoff", nil); out != `<p>raw</p>` {
		t.Fatalf("关闭 layout 输出 = %q", out)
	}
	out := mustRender(t, files, "c/leaf", nil)
	if !strings.Contains(out, `<title>Mid</title>`) || !strings.Contains(out, `<p>leaf</p>`) {
		t.Fatalf("多级 extend 输出 = %q", out)
	}
	out = mustRender(t, files, "b/default", nil)
	if !strings.Contains(out, `<p>B</p>`) || !strings.Contains(out, `<title>B</title>`) {
		t.Fatalf("extend 默认输出 = %q", out)
	}
	files["b/inner.html"] = `{extend name="a/base" /}{block name="inner"}INNER{/block}`
	out = mustRender(t, files, "b/inner", nil)
	if !strings.Contains(out, `<p>base</p>INNER`) || !strings.Contains(out, `<title>Default</title>`) {
		t.Fatalf("嵌套 block 默认/覆盖输出 = %q", out)
	}
}

func TestSyntaxStructureErrors(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		code  string
	}{
		{
			"duplicate block",
			map[string]string{"a.html": `{block name="x"}1{/block}{block name="x"}2{/block}`},
			view.CodeDuplicateBlock,
		},
		{
			"unknown block",
			map[string]string{
				"a.html":    `{extend name="base" /}{block name="nope"}x{/block}`,
				"base.html": `{block name="ok"}ok{/block}`,
			},
			view.CodeUnknownBlock,
		},
		{
			"extend cycle",
			map[string]string{
				"a.html": `{extend name="b" /}{block name="x"}x{/block}`,
				"b.html": `{extend name="a" /}{block name="x"}x{/block}`,
			},
			view.CodeCycle,
		},
		{
			"layout cycle",
			map[string]string{
				"a.html": `{layout name="b" /}<p>a</p>`,
				"b.html": `{layout name="a" /}<p>b</p>{__CONTENT__}`,
			},
			view.CodeCycle,
		},
		{
			"layout and extend conflict",
			map[string]string{"a.html": `{layout name="base" /}{extend name="base" /}{block name="x"}x{/block}`},
			view.CodeParseFailed,
		},
		{
			"parent missing",
			map[string]string{"a.html": `{extend name="nope" /}`},
			view.CodeNotFound,
		},
		{
			"extend depth",
			map[string]string{
				"a.html": `{extend name="b" /}{block name="x"}x{/block}`,
				"b.html": `{extend name="c" /}{block name="x"}x{/block}`,
				"c.html": `{block name="x"}x{/block}`,
			},
			view.CodeDepthExceeded,
		},
		{
			"unknown filter",
			map[string]string{"a.html": `{$x|raw}`},
			view.CodeParseFailed,
		},
		{
			"unclosed tag",
			map[string]string{"a.html": `{if condition="$x"}x`},
			view.CodeParseFailed,
		},
		{
			"mismatched tag",
			map[string]string{"a.html": `{if condition="$x"}x{/volist}`},
			view.CodeParseFailed,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var tune func(*view.Config)
			if tc.name == "extend depth" {
				tune = func(c *view.Config) { c.MaxExtendDepth = 1 }
			}
			_, err := renderSrc(t, tc.files, "a", nil, tune)
			if err == nil {
				t.Fatalf("期望错误 %s", tc.code)
			}
			if code := codeOf(t, err); code != tc.code {
				t.Fatalf("期望 %s，得到 %s (%v)", tc.code, code, err)
			}
			var ee *errs.Error
			if errors.As(err, &ee) && len(ee.Meta) != 0 {
				t.Fatalf("Meta 应为空: %v", ee.Meta)
			}
		})
	}
}

func TestSyntaxHTMLTemplateParseErrorMappedToInclude(t *testing.T) {
	files := map[string]string{
		"a.html":        "top\n{include file=\"inc/part\" /}\n",
		"inc/part.html": "ok line\n{{ noSuchFunc . }}\n",
	}
	_, err := renderSrc(t, files, "a", nil, nil)
	if err == nil || codeOf(t, err) != view.CodeParseFailed {
		t.Fatalf("期望 %s，得到 %v", view.CodeParseFailed, err)
	}
	cause := errors.Unwrap(err)
	if cause == nil || !strings.Contains(cause.Error(), "inc/part.html") {
		t.Fatalf("应映射回 include 源文件，得到 %v", cause)
	}
	if cause != nil && !strings.Contains(cause.Error(), "Line:   2") {
		t.Fatalf("应定位到源文件第 2 行，得到 %v", cause)
	}
}

func TestSyntaxCrossContextInclude(t *testing.T) {
	files := map[string]string{
		"partials/u.html": `{$url}`,
		"a.html":          `<a href="{include file="partials/u" /}">link</a><p>{include file="partials/u" /}</p>`,
	}
	out := mustRender(t, files, "a", map[string]any{"url": `a&b"c`})
	if strings.Contains(out, `href="a&b"c"`) {
		t.Fatalf("href 上下文未转义: %q", out)
	}
	if !strings.Contains(out, `&amp;`) {
		t.Fatalf("输出缺少转义: %q", out)
	}
}

func TestSyntaxConfigDepthDefaults(t *testing.T) {
	cfg := view.Default()
	if err := func() error {
		cfg.FS = fstest.MapFS{"a.html": {Data: []byte("x")}}
		_, err := view.New(cfg)
		return err
	}(); err != nil {
		t.Fatalf("默认配置应可用: %v", err)
	}
}

func TestSyntaxDefaultFilterOnMissingAndQuotes(t *testing.T) {
	files := map[string]string{
		"a.html": `{$missing|default="d"}|{$x|default='a"b'}`,
	}
	out := mustRender(t, files, "a", map[string]any{"x": ""})
	if out != `d|a&#34;b` {
		t.Fatalf("输出 = %q", out)
	}
}

func TestSyntaxSelfIncludeCycle(t *testing.T) {
	files := map[string]string{"a.html": `{include file="a" /}`}
	_, err := renderSrc(t, files, "a", nil, nil)
	if err == nil || codeOf(t, err) != view.CodeCycle {
		t.Fatalf("期望 %s，得到 %v", view.CodeCycle, err)
	}
}

func TestSyntaxCompileErrorPositionAndMeta(t *testing.T) {
	files := map[string]string{
		"a.html": "line1\n{if condition=\"$x >\"}x{/if}\n",
	}
	_, err := renderSrc(t, files, "a", nil, nil)
	if err == nil || codeOf(t, err) != view.CodeParseFailed {
		t.Fatalf("期望 %s，得到 %v", view.CodeParseFailed, err)
	}
	cause := errors.Unwrap(err)
	if cause == nil || !strings.Contains(cause.Error(), "a.html") ||
		!strings.Contains(cause.Error(), "Line:   2") {
		t.Fatalf("错误定位不正确: %v", cause)
	}
	var ee *errs.Error
	if !errors.As(err, &ee) {
		t.Fatalf("应为 *errs.Error，得到 %T", err)
	}
	if len(ee.Meta) != 0 {
		t.Fatalf("定位信息不得放进 Meta: %v", ee.Meta)
	}
}

func TestSyntaxConcurrentRender(t *testing.T) {
	files := map[string]string{
		"a.html": `{volist name="items" id="it" key="k"}{$k}:{$it};{/volist}{if condition="$n > 0"}ok{/if}`,
	}
	fsys := fstest.MapFS{"a.html": {Data: []byte(files["a.html"])}}
	cfg := view.Default()
	cfg.FS = fsys
	m, err := view.New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	const workers = 8
	done := make(chan error, workers)
	for i := 0; i < workers; i++ {
		go func() {
			for j := 0; j < 30; j++ {
				data := map[string]any{"items": []string{"a", "b"}, "n": 1}
				var sb strings.Builder
				if err := m.Render(&sb, "a", data); err != nil {
					done <- err
					return
				}
				if sb.String() != "1:a;2:b;ok" {
					done <- errors.New("unexpected output: " + sb.String())
					return
				}
				if len(data) != 2 {
					done <- errors.New("request data mutated")
					return
				}
			}
			done <- nil
		}()
	}
	for i := 0; i < workers; i++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}

func TestSyntaxRootDataInsideLoop(t *testing.T) {
	files := map[string]string{
		"a.html": `{volist name="items" id="it" key="k"}{$site}:{$k}:{$it};{$title|upper}|{if condition="$flag"}Y{else /}N{/if}{/volist}`,
	}
	data := map[string]any{
		"site":  "S",
		"title": "t",
		"flag":  true,
		"items": []string{"a", "b"},
	}
	out := mustRender(t, files, "a", data)
	want := `S:1:a;T|YS:2:b;T|Y`
	if out != want {
		t.Fatalf("循环内访问数据根输出 = %q，期望 %q", out, want)
	}
}
