// Package thinkphp51 是 ThinkPHP 5.1 语法到 RiseGo 的对照测试集（design.md §16.1）。
package thinkphp51

import (
	"errors"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/view"
)

func renderText(t *testing.T, files map[string]string, name string, data any, tune func(*view.Config)) (string, error) {
	t.Helper()
	fsys := fstest.MapFS{}
	for p, body := range files {
		fsys[p] = &fstest.MapFile{Data: []byte(body)}
	}
	cfg := view.Default()
	cfg.FS = fsys
	if tune != nil {
		tune(&cfg)
	}
	m, err := view.New(cfg)
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	err = m.Render(&sb, name, data)
	return sb.String(), err
}

func TestThinkPHP51Compat(t *testing.T) {
	cases := []struct {
		name       string
		files      map[string]string
		renderName string
		data       any
		want       string
	}{
		{
			// TP: {$title} / {$user.name} / {$list.0} / {$x|default="游客"}
			name:       "变量输出与默认值",
			files:      map[string]string{"index/index.html": `{$title}|{$user.name}|{$list.0}|{$user.nickname|default="游客"}`},
			renderName: "index/index",
			data: map[string]any{
				"title": "RiseGo",
				"user":  map[string]any{"name": "Tom"},
				"list":  []string{"a"},
			},
			want: `RiseGo|Tom|a|游客`,
		},
		{
			// TP: {if condition="$user.id > 0"}...{elseif ... /}...{else /}...{/if}
			name: "条件标签",
			files: map[string]string{
				"a.html": `{if condition="$user.id > 0"}ok{elseif condition="$user.id == 0" /}zero{else /}guest{/if}`,
			},
			data: map[string]any{"user": map[string]any{"id": 5}},
			want: `ok`,
		},
		{
			// TP: {volist name="articles" id="item" key="key"}...{/volist}
			name: "volist 循环",
			files: map[string]string{
				"a.html": `{volist name="articles" id="item" key="key"}{$key}.{$item.title};{/volist}`,
			},
			data: map[string]any{"articles": []map[string]any{
				{"title": "A"}, {"title": "B"},
			}},
			want: `1.A;2.B;`,
		},
		{
			// TP: {foreach name="articles" item="item"}...{/foreach}
			name: "foreach 循环",
			files: map[string]string{
				"a.html": `{foreach name="articles" item="item"}[{$item}] {/foreach}`,
			},
			data: map[string]any{"articles": []string{"a", "b"}},
			want: `[a] [b] `,
		},
		{
			// TP: {include file="partials/header" /}（V2.0 支持 var/value 显式数据传递）
			name: "include 片段",
			files: map[string]string{
				"a.html":               `{include file="partials/header" /}<main>{$body}</main>`,
				"partials/header.html": `<header>{$title}</header>`,
			},
			data: map[string]any{"title": "T", "body": "B"},
			want: `<header>T</header><main>B</main>`,
		},
		{
			// TP: {layout name="layout/base" /} ... {__CONTENT__}
			name: "layout 布局",
			files: map[string]string{
				"a.html":           `{layout name="layout/base" /}<h1>首页</h1>`,
				"layout/base.html": `<!doctype html><body>{__CONTENT__}</body>`,
			},
			want: `<!doctype html><body><h1>首页</h1></body>`,
		},
		{
			// TP: {extend name="layout/base" /}{block name="title"}...{/block}
			name: "extend/block 继承",
			files: map[string]string{
				"a.html":           `{extend name="layout/base" /}{block name="title"}首页{/block}`,
				"layout/base.html": `<title>{block name="title"}RiseGo{/block}</title>`,
			},
			want: `<title>首页</title>`,
		},
		{
			// 原生 Go 模板 {{ }} 与 TP 语法可混用
			name: "两层语法混用",
			files: map[string]string{
				"a.html": `{{ printf "%s!" .Name }} / {$name}`,
			},
			data: map[string]any{"Name": "tom", "name": "tom"},
			want: `tom! / tom`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rn := tc.renderName
			if rn == "" {
				rn = "a"
			}
			got, err := renderText(t, tc.files, rn, tc.data, nil)
			if err != nil {
				t.Fatalf("Render: %v", err)
			}
			if got != tc.want {
				t.Fatalf("输出 = %q，期望 %q", got, tc.want)
			}
		})
	}
}

func mustTime(t *testing.T) time.Time {
	t.Helper()
	return time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
}

func TestThinkPHP51UnsupportedAndBoundaries(t *testing.T) {
	t.Run("不支持 raw 过滤器（S02）", func(t *testing.T) {
		_, err := renderText(t, map[string]string{"a.html": `{$x|raw}`}, "a", map[string]any{"x": "<b>"}, nil)
		if err == nil {
			t.Fatal("raw 过滤器不应存在")
		}
		var ee *errs.Error
		if errors.As(err, &ee) && ee.Code != view.CodeParseFailed {
			t.Fatalf("期望 %s，得到 %s", view.CodeParseFailed, ee.Code)
		}
	})
	t.Run("L2 标签 switch/compare/range 与 volist/include 扩展", func(t *testing.T) {
		files := map[string]string{
			"a.html": `{switch name="status"}{case value="1"}one{case value="2|3"}two-three{default /}other{/switch}|` +
				`{compare name="n" value="5" type="eq"}eq{/compare}|` +
				`{range name="n" value="1,10" type="between"}between{/range}|` +
				`{volist name="xs" id="v" key="k" offset="1" length="2" mod="2"}{$k}:{$v}:{$mod};{/volist}|` +
				`{include file="p" var="title" value="Override" /}`,
			"p.html": `{$title}`,
		}
		got, err := renderText(t, files, "a", map[string]any{
			"status": 2, "n": 5, "xs": []string{"a", "b", "c"}, "title": "Root",
		}, nil)
		if err != nil {
			t.Fatalf("Render: %v", err)
		}
		want := `two-three|eq|between|1:b:0;2:c:1;|Override`
		if got != want {
			t.Fatalf("L2 输出 = %q，期望 %q", got, want)
		}
	})
	t.Run("不支持 {load}（按普通文本处理而非标签）", func(t *testing.T) {
		got, err := renderText(t, map[string]string{"a.html": `{load href="/a.css"}`}, "a", nil, nil)
		if err != nil {
			t.Fatalf("Render: %v", err)
		}
		if got != `{load href="/a.css"}` {
			t.Fatalf("{load} 应按普通文本保留，得到 %q", got)
		}
	})
	t.Run("用户数据默认自动转义", func(t *testing.T) {
		got, err := renderText(t, map[string]string{"a.html": `<p>{$x}</p>`}, "a",
			map[string]any{"x": "<script>alert(1)</script>"}, nil)
		if err != nil {
			t.Fatalf("Render: %v", err)
		}
		if strings.Contains(got, "<script>") || !strings.Contains(got, "&lt;script&gt;") {
			t.Fatalf("输出未转义: %q", got)
		}
	})
}

func TestThinkPHP51FiltersCompat(t *testing.T) {
	files := map[string]string{
		"a.html": `{$name|trim|upper}|{$views|number_format="0"}|{$tags|length}|{$at|date="Y-m-d"}`,
	}
	got, err := renderText(t, files, "a", map[string]any{
		"name":  "  tom ",
		"views": 1234567,
		"tags":  []string{"a", "b"},
		"at":    mustTime(t),
	}, nil)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	want := `TOM|1,234,567|2|2026-12-15`
	if got != want {
		t.Fatalf("输出 = %q，期望 %q", got, want)
	}
}
