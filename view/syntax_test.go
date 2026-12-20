package view_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/baibanser/risego/v2/view"
)

func renderSrc(t *testing.T, files map[string]string, name string, data any, tune func(*view.Config)) (string, error) {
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
	return render(m, name, data)
}

func mustRender(t *testing.T, files map[string]string, name string, data any) string {
	t.Helper()
	out, err := renderSrc(t, files, name, data, nil)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	return out
}

func TestSyntaxBasicVariables(t *testing.T) {
	files := map[string]string{
		"index/index.html": `<h1>{$title}</h1><p>{$user.name}</p><p>{$user.profile.nickname}</p><p>{$list.1}</p><p>{$user.nickname|default="游客"}</p><p>{$missing}</p>`,
	}
	data := map[string]any{
		"title": "RiseGo",
		"user": map[string]any{
			"name":    "Tom",
			"profile": map[string]any{"nickname": "T"},
		},
		"list": []string{"a", "b"},
	}
	out := mustRender(t, files, "index/index", data)
	want := `<h1>RiseGo</h1><p>Tom</p><p>T</p><p>b</p><p>游客</p><p></p>`
	if out != want {
		t.Fatalf("输出 = %q，期望 %q", out, want)
	}
}

func TestSyntaxAutoEscape(t *testing.T) {
	files := map[string]string{
		"a.html": `<div>{$x}</div><a href="{$url}">x</a>`,
	}
	out := mustRender(t, files, "a", map[string]any{
		"x":   `<script>alert(1)</script>`,
		"url": `javascript:alert(1)`,
	})
	if strings.Contains(out, "<script>") || strings.Contains(out, "javascript:") {
		t.Fatalf("未转义: %q", out)
	}
}

func TestSyntaxConditionAndLoop(t *testing.T) {
	files := map[string]string{
		"a.html": `{if condition="$user.id > 0"}<p>欢迎回来</p>{elseif condition="$user.id == 0" /}<p>待完善</p>{else /}<p>请登录</p>{/if}` +
			`{volist name="articles" id="item" key="k"}<article>{$k}:{$item.title}</article>{/volist}` +
			`{empty name="none"}<p>空</p>{/empty}`,
	}
	data := map[string]any{
		"user": map[string]any{"id": 3},
		"articles": []map[string]any{
			{"title": "A"}, {"title": "B"},
		},
	}
	out := mustRender(t, files, "a", data)
	want := `<p>欢迎回来</p><article>1:A</article><article>2:B</article><p>空</p>`
	if out != want {
		t.Fatalf("输出 = %q，期望 %q", out, want)
	}
}

func TestSyntaxIncludeAndLayoutAndExtend(t *testing.T) {
	files := map[string]string{
		"partials/header.html": `<header>{$title}</header>`,
		"index/index.html":     `{include file="partials/header" /}<main>{$body}</main>`,
		"layout/base.html":     `<!doctype html><html><title>{block name="title"}RiseGo{/block}</title><body>{block name="body"}{__CONTENT__}{/block}</body></html>`,
		"page/layout.html":     `{layout name="layout/base" /}<h1>首页</h1>`,
		"page/extend.html":     `{extend name="layout/base" /}{block name="title"}首页{/block}{block name="body"}<p>hi</p>{/block}`,
	}
	if out := mustRender(t, files, "index/index", map[string]any{"title": "T", "body": "B"}); out != `<header>T</header><main>B</main>` {
		t.Fatalf("include 输出 = %q", out)
	}
	if out := mustRender(t, files, "page/layout", nil); !strings.Contains(out, `<h1>首页</h1>`) {
		t.Fatalf("layout 输出 = %q", out)
	}
	if out := mustRender(t, files, "page/extend", nil); !strings.Contains(out, `<title>首页</title>`) {
		t.Fatalf("extend 输出 = %q", out)
	}
}
