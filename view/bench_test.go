package view_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/baibanser/risego/v2/view"
)

func benchManager(b *testing.B, files map[string]string, tune func(*view.Config)) *view.Manager {
	b.Helper()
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
		b.Fatalf("New: %v", err)
	}
	return m
}

func BenchmarkNewCompile(b *testing.B) {
	files := map[string]string{
		"index/index.html": "{layout name=\"layout/base\" /}<h1>{$title|upper}</h1>{volist name=\"items\" id=\"it\"}{$it}{/volist}",
		"layout/base.html": "<body>{__CONTENT__}</body>",
		"partials/h.html":  "<header>{$title}</header>",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		benchManager(b, files, nil)
	}
}

func BenchmarkRenderSimpleMap(b *testing.B) {
	m := benchManager(b, map[string]string{
		"index/index.html": `<h1>{$title}</h1><p>{$user.name}</p><p>{$user.profile.nickname}</p>`,
	}, nil)
	data := map[string]any{
		"title": "RiseGo",
		"user": map[string]any{
			"name":    "Tom",
			"profile": map[string]any{"nickname": "T"},
		},
	}
	var sb strings.Builder
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sb.Reset()
		if err := m.Render(&sb, "index/index", data); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRenderConditionLoop(b *testing.B) {
	m := benchManager(b, map[string]string{
		"index/index.html": `{if condition="$n > 0 && $flag"}{volist name="items" id="it" key="k"}{$k}:{$it};{/volist}{else /}none{/if}`,
	}, nil)
	data := map[string]any{"n": 3, "flag": true, "items": []string{"a", "b", "c"}}
	var sb strings.Builder
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sb.Reset()
		if err := m.Render(&sb, "index/index", data); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRenderInclude(b *testing.B) {
	m := benchManager(b, map[string]string{
		"index/index.html": `{include file="partials/a" /}<main>{$title}</main>`,
		"partials/a.html":  `{include file="partials/b" /}<header>{$title}</header>`,
		"partials/b.html":  `<nav>{$title}</nav>`,
	}, nil)
	data := map[string]any{"title": "T"}
	var sb strings.Builder
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sb.Reset()
		if err := m.Render(&sb, "index/index", data); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRenderExtend(b *testing.B) {
	m := benchManager(b, map[string]string{
		"index/index.html": `{extend name="layout/base" /}{block name="title"}{$title}{/block}{block name="body"}<p>{$body}</p>{/block}`,
		"layout/base.html": `<title>{block name="title"}RiseGo{/block}</title><body>{block name="body"}{/block}</body>`,
	}, nil)
	data := map[string]any{"title": "T", "body": "B"}
	var sb strings.Builder
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sb.Reset()
		if err := m.Render(&sb, "index/index", data); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRenderGlobals(b *testing.B) {
	m := benchManager(b, map[string]string{
		"index/index.html": `{$site}|{$title}`,
	}, func(c *view.Config) {
		c.Globals = map[string]any{"site": "RiseGo"}
	})
	data := map[string]any{"title": "T"}
	var sb strings.Builder
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sb.Reset()
		if err := m.Render(&sb, "index/index", data); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRenderParallel(b *testing.B) {
	m := benchManager(b, map[string]string{
		"index/index.html": `{volist name="items" id="it" key="k"}{$k}:{$it};{/volist}`,
	}, nil)
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		data := map[string]any{"items": []string{"a", "b", "c"}}
		var sb strings.Builder
		for pb.Next() {
			sb.Reset()
			if err := m.Render(&sb, "index/index", data); err != nil {
				b.Fatal(err)
			}
		}
	})
}
